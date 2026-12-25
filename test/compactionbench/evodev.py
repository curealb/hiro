# SPDX-License-Identifier: MIT
"""Validate EvoDev-Bench and launch separate Harbor jobs per strategy and window."""

import argparse
import asyncio
import json
import math
import os
from pathlib import Path

from harbor.job import Job
from harbor.models.job.config import JobConfig
from harbor.models.task.task import Task
from harbor.models.trial.paths import TrialPaths

from budget import DEFAULT_MODEL
from harbor_agent import PiG


DATASETS = json.loads(Path(__file__).with_name("datasets.lock.json").read_text())


def verify_tasks(suite, tasks):
    expected = DATASETS[suite]["tasks"]
    if set(expected) != {task.task_dir.name for task in tasks}:
        raise ValueError(f"{suite}: task names differ from datasets.lock.json")
    for task in tasks:
        item = expected[task.task_dir.name]
        if (task.checksum != item["checksum"]
                or (len(task.config.steps or []) or 1) != item.get("steps", 1)):
            raise ValueError(f"{task.name}: task content differs from datasets.lock.json")


def load_tasks(root: Path, selected: list[str]) -> list[Task]:
    tasks = [Task(p.parent) for p in sorted(root.glob("*/task.toml"))]
    count = sum(len(task.config.steps or []) for task in tasks)
    if (len(tasks), count) != (26, 227):
        raise ValueError(f"expected 26 tasks / 227 steps, got {len(tasks)} / {count} in {root}")
    for task in tasks:
        if not task.has_steps or task.config.multi_step_reward_strategy.value != "mean":
            raise ValueError(f"{task.name}: expected multi-step mean reward")
        for step in task.config.steps:
            if not task.step_instruction(step.name).strip():
                raise ValueError(f"{task.name}/{step.name}: empty instruction")
    verify_tasks("evodev", tasks)
    missing = set(selected) - {t.task_dir.name for t in tasks}
    if missing:
        raise ValueError(f"unknown tasks: {sorted(missing)}")
    return [t for t in tasks if not selected or t.task_dir.name in selected]


def load_swe(root: Path) -> list[Task]:
    tasks = [Task(p.parent) for p in sorted(root.glob("*/task.toml"))]
    if len(tasks) != 500:
        raise ValueError(f"expected 500 SWE-bench Verified tasks, got {len(tasks)} in {root}")
    for task in tasks:
        if task.has_steps or not task.instruction.strip() or task.name != "swe-bench/" + task.task_dir.name:
            raise ValueError(f"{task.name}: invalid SWE-bench Verified task")
    verify_tasks("swebench-verified", tasks)
    return tasks


def job_config(tasks, args, strategy, window, socket_dir=None):
    environment = {"type": "docker"}
    if socket_dir:
        environment["mounts"] = [{"type": "bind", "source": socket_dir,
                                  "target": "/run/pig-budget", "read_only": True}]
    return JobConfig(
        schema_version=2,
        job_name=f"{strategy}-{window or 'native'}",
        jobs_dir=args.jobs_dir.resolve(),
        n_samples=args.samples,
        n_concurrent_trials=args.concurrency,
        environment_build_timeout_multiplier=args.build_timeout_multiplier,
        tasks=[{"path": task.task_dir} for task in tasks],
        agents=[{
            "import_path": PiG.import_path(),
            "model_name": args.model,
            "skip_model_parsing": True,
            "resume_trajectory": tasks[0].has_steps,
            "kwargs": {
                "runner": str(args.runner.resolve()),
                "strategy": strategy,
                "window": window,
                "key_env": args.key_env,
                "budgeted": bool(socket_dir),
                "snapshots": getattr(args, "snapshots", False),
            },
        }],
        environment=environment,
    )


def validate_results(config, result, tasks):
    # Harbor can report a trial reward over the available verifiers even when
    # some steps failed. Never treat that partial run as a completed sample.
    expected = {t.name: [s.name for s in t.config.steps or []] for t in tasks}
    remaining = {name: config.n_samples for name in expected}
    sessions = set()
    for trial in result.trial_results:
        steps = trial.step_results or []
        outcomes = steps or [trial]
        if (
            trial.exception_info or not trial.verifier_result
            or [s.step_name for s in steps] != expected.get(trial.task_name)
            or any(
                s.exception_info or not s.agent_result or not s.verifier_result
                or (s.verifier_result.rewards or {}).get("reward") not in (0, 1)
                for s in outcomes
            )
        ):
            raise RuntimeError(f"incomplete trial: {trial.trial_name} (see Harbor result.json)")
        paths = TrialPaths(config.jobs_dir / config.job_name / trial.trial_name)
        metrics = (paths.step_agent_dir(steps[-1].step_name) if steps else paths.agent_dir) / "metrics.json"
        if not metrics.is_file() or metrics.is_symlink():
            raise RuntimeError(f"missing or invalid PiG metrics: {metrics}")
        report = json.loads(metrics.read_text())
        session = report["session_id"]
        if session in sessions or any(
            (step.agent_result.metadata or {}).get("session_id") != session for step in outcomes
        ):
            raise RuntimeError(f"unexpected session reuse or reset: {trial.trial_name}")
        sessions.add(session)
        tokens_in, _, tokens_out, cost = trial.compute_token_cost_totals()
        total = report["usage"]["total"]
        if (
            report["status"] != "ok" or len(report["turns"]) != len(outcomes)
            or tokens_in is None or tokens_out is None or cost is None
            or tokens_in + tokens_out != total["total_tokens"]
            or not math.isclose(cost, total["cost_usd"], abs_tol=1e-9)
        ):
            raise RuntimeError(f"inconsistent PiG accounting: {trial.trial_name}")
        remaining[trial.task_name] -= 1
    if any(remaining.values()):
        raise RuntimeError(f"unexpected sample counts: {remaining}")


async def execute(configs, tasks):
    for config in configs:
        job = await Job.create(config)
        result = await job.run()
        validate_results(config, result, tasks)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--suite", choices=["evodev", "swebench-verified"], default="evodev")
    parser.add_argument("--snapshots", action="store_true", help="save private pre-compaction snapshots")
    parser.add_argument("--tasks-dir", type=Path, required=True)
    parser.add_argument("--task", action="append", default=[], help="task directory name (repeatable)")
    parser.add_argument("--runner", type=Path, required=True)
    parser.add_argument("--jobs-dir", type=Path, required=True)
    parser.add_argument("--model", default=DEFAULT_MODEL)
    parser.add_argument("--key-env", default="DEEPSEEK_API_KEY", help="credential variable name only")
    parser.add_argument("--strategy", choices=["full-summary", "multi-tier", "full"])
    parser.add_argument("--window", type=int, help="0 = native; omit to run native and 65536")
    parser.add_argument("--samples", type=int)
    parser.add_argument("--concurrency", type=int, default=1)
    parser.add_argument("--build-timeout-multiplier", type=float, default=1.0,
                        help="scale only Docker environment setup time")
    parser.add_argument("--run", action="store_true", help="execute the jobs (default: validate and print plan)")
    args = parser.parse_args()
    if args.samples is None:
        args.samples = 3 if args.suite == "evodev" else 1
    if args.window is not None and args.window < 0:
        parser.error("--window must be nonnegative")
    if not math.isfinite(args.build_timeout_multiplier) or args.build_timeout_multiplier <= 0:
        parser.error("--build-timeout-multiplier must be finite and positive")
    if not args.runner.is_file():
        parser.error(f"runner binary not found: {args.runner}")
    try:
        if args.suite == "evodev":
            tasks = load_tasks(args.tasks_dir, args.task)
        else:
            tasks = load_swe(args.tasks_dir)
            if args.task:
                tasks = [t for t in tasks if t.task_dir.name in args.task]
                if len(tasks) != len(set(args.task)):
                    raise ValueError("unknown SWE-bench Verified task")
        configs = [
            job_config(tasks, args, strategy, window)
            for strategy in ([args.strategy] if args.strategy else ["full-summary", "multi-tier"])
            for window in ([args.window] if args.window is not None else [0, 65536])
        ]
    except ValueError as exc:
        parser.error(str(exc))
    trials = len(tasks) * args.samples
    steps = sum(len(t.config.steps or []) or 1 for t in tasks) * args.samples
    for config in configs:
        target = config.jobs_dir / config.job_name
        print(f"{target}  model={args.model}  trials={trials}  steps={steps}", flush=True)
        if args.run and target.exists():
            parser.error(f"job directory already exists: {target}")
    if args.run:
        if args.model != "test-faux/faux-1" and not os.getenv(args.key_env):
            parser.error(f"missing credential variable {args.key_env}")
        asyncio.run(execute(configs, tasks))


if __name__ == "__main__":
    main()
