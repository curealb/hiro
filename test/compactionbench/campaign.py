# SPDX-License-Identifier: MIT
"""Schedule paired Harbor trials under one DeepSeek budget."""

import argparse
import asyncio
import json
import os
import tempfile
from pathlib import Path

from budget import Budget, CNY, DEFAULT_MODEL, MAX_OUTPUT, RATES, gateway, reservation
from evodev import execute, job_config, load_swe, load_tasks
from report import read, write_report


def plan(evo, swe_names, candidate="multi-tier"):
    # Run both strategies together. Prioritize the shortest multi-step tasks
    # and the reduced window when the budget can cover only a prefix.
    ordered = sorted(evo, key=lambda t: (len(t.config.steps), t.name))
    tasks = [(t.name, len(t.config.steps)) for t in ordered]
    control = [(n, 1) for n in sorted(swe_names)]
    for suite, dataset, samples in [("evodev", tasks, 3), ("swebench-verified", control, 1)]:
        for sample in range(1, samples + 1):
            for i, (name, steps) in enumerate(dataset):
                for window in (65536, 0):
                    for strategy in ("full-summary", candidate):
                        yield dict(suite=suite, task=name, steps=steps, sample=sample, window=window,
                                   strategy=strategy,
                                   job=f"{suite}-{i:03d}-r{sample}-{window or 'native'}-{strategy}")


def write_json(path, data):
    temp = path.with_suffix(".tmp")
    temp.write_text(json.dumps(data, indent=2) + "\n")
    temp.replace(path)


def previous_spend(root, limit, model=DEFAULT_MODEL):
    if root is None:
        return 0
    last = json.loads((root / "ledger.jsonl").read_text().splitlines()[-1])
    if (read(root / "status.json")["state"] != "error" or last["reserved"]
            or last["limit"] != limit or not 0 <= last["spent"] <= limit - reservation(model)):
        raise ValueError("previous run must be stopped with settled usage and sufficient credit")
    return last["spent"]


async def replay_snapshots(args, row, budget, key):
    # Harbor may copy earlier logs forward. Read the final step exactly once.
    job = args.jobs_dir / row["job"]
    last = f"steps/round-{row['steps']}/" if row["suite"] == "evodev" else ""
    for source in sorted(job.glob(f"*/{last}agent/snapshots/*.json")):
        if budget.stop:
            return
        if not source.is_file() or not source.resolve().is_relative_to(job.resolve()):
            raise ValueError("invalid snapshot path")
        async with gateway(budget, row["job"] + "-replay", key) as directory:
            with tempfile.TemporaryDirectory() as work, source.with_suffix(".replay.jsonl").open("xb") as out:
                proc = await asyncio.create_subprocess_exec(
                    str(args.runner.resolve()), "-model", args.model, "-replay", str(source.resolve()),
                    "-gateway-socket", str(Path(directory) / "api.sock"),
                    cwd=work, stdin=asyncio.subprocess.DEVNULL, stdout=out,
                    env={"HOME": work, args.key_env: "host-gateway"},
                )
                if await proc.wait() and not budget.stop:
                    raise RuntimeError(f"snapshot replay failed: {source}")


async def run(args, jobs, tasks):
    key = os.environ.pop(args.key_env)
    root = args.jobs_dir
    budget = Budget(root / "ledger.jsonl", args.budget_cny * CNY, args.spent, args.model)
    if args.carry_from:
        with (args.carry_from / "successor").open("x") as successor:
            successor.write(str(root.resolve()) + "\n")
    complete = 0
    active = []

    def status(state):
        write_json(root / "status.json", dict(state=state, complete=complete, planned=len(jobs),
                                              active=active, requests=budget.requests,
                                              spent_micro_cny=budget.spent, reserved_micro_cny=budget.pending))

    async def trial(row):
        task = tasks[row["task"]]
        async with gateway(budget, row["job"], key) as directory:
            config = job_config([task], args, row["strategy"], row["window"], directory)
            config.job_name = row["job"]
            await execute([config], [task])

    status("running")
    write_report(root)
    try:
        for i in range(0, len(jobs), 2):
            pair = jobs[i:i + 2]
            if budget.stop:
                break
            active = [r["job"] for r in pair]
            status("running")
            print(active, pair[0]["task"], flush=True)
            results = await asyncio.gather(*(trial(row) for row in pair), return_exceptions=True)
            complete += results.count(None)
            active = []
            status("running")
            write_report(root)
            if not budget.stop:
                for result in results:
                    if isinstance(result, BaseException):
                        raise result
            if args.replay and not budget.stop:
                active = [pair[1]["job"] + "-replay"]
                status("running")
                await replay_snapshots(args, pair[1], budget, key)
                active = []
    except BaseException:
        active = []
        status("error")
        write_report(root)
        raise
    status(budget.stop or "complete")
    write_report(root)
    if budget.stop == "unconfirmed_usage":
        raise RuntimeError("unknown provider cost, full request reservation retained")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("tasks-dir", "swe-dir", "jobs-dir", "runner"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--carry-from", type=Path, help="charge an earlier failed run against the same cap")
    parser.add_argument("--candidate", choices=["multi-tier", "full"], default="multi-tier")
    parser.add_argument("--model", choices=sorted(RATES), default=DEFAULT_MODEL)
    parser.add_argument("--budget-cny", type=int, required=True)
    parser.add_argument("--snapshots", action="store_true", help="save raw session data locally")
    parser.add_argument("--replay", action="store_true", help="capture and replay candidate snapshots after each pair")
    parser.add_argument("--run", action="store_true", help="spend model budget (default: dry run)")
    args = parser.parse_args()
    args.snapshots = args.snapshots or args.replay
    args.key_env = "DEEPSEEK_API_KEY"
    args.samples = args.concurrency = 1
    args.build_timeout_multiplier = 3.0
    if not args.runner.is_file() or not os.access(args.runner, os.X_OK):
        parser.error("runner must be an executable file")
    if args.budget_cny * CNY < reservation(args.model):
        parser.error("insufficient budget for a full request reservation")
    args.spent = previous_spend(args.carry_from, args.budget_cny * CNY, args.model)
    evo = load_tasks(args.tasks_dir, [])
    control = {t.name: t for t in load_swe(args.swe_dir)}
    jobs = list(plan(evo, control, args.candidate))
    print(f"model={args.model} prior CNY {args.spent / CNY:.6f} {len(jobs)} trials, {sum(j['steps'] for j in jobs)} turns, limit CNY {args.budget_cny}",
          flush=True)
    if args.run:
        if not os.getenv(args.key_env):
            parser.error("missing DEEPSEEK_API_KEY")
        args.jobs_dir.mkdir(mode=0o700, parents=True, exist_ok=False)
        write_json(args.jobs_dir / "plan.json", dict(model=args.model, max_output=MAX_OUTPUT,
                   budget_cny=args.budget_cny, snapshots=args.snapshots, replay=args.replay, prior_micro_cny=args.spent, jobs=jobs))
        asyncio.run(run(args, jobs, {t.name: t for t in evo} | control))


if __name__ == "__main__":
    main()
