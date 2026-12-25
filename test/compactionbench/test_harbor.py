# SPDX-License-Identifier: MIT

import asyncio
import json
import os
import tempfile
import unittest
from argparse import Namespace
from pathlib import Path

from harbor.agents.factory import AgentFactory
from harbor.job import Job
from harbor.models.agent.context import AgentContext
from harbor.models.task.task import Task

from report import collect
from evodev import job_config, load_tasks, validate_results


def fixture(root):
    """Local task exercising multi-step verification without an API key."""
    task = root / "pig-smoke"
    (task / "environment").mkdir(parents=True)
    (task / "environment/Dockerfile").write_text("FROM ubuntu:22.04\nWORKDIR /app\n")
    config = '''schema_version = "1.2"
multi_step_reward_strategy = "mean"
[agent]
timeout_sec = 60.0
[verifier]
timeout_sec = 30.0
'''
    for i, prompt in enumerate([
        "Remember this exact code: letters A L P H A digits 7 7 4 9",
        "Run: write parity-write-output.txt",
        "What was the code I told you to remember?",
        "Trigger: over-window response",
    ], start=1):
        step = task / "steps" / f"round-{i}"
        config += f'\n[[steps]]\nname = "{step.name}"\n'
        (step / "tests").mkdir(parents=True)
        (step / "instruction.md").write_text(prompt)
        if i > 1:
            (step / "workdir").mkdir()
            (step / "workdir/setup.sh").write_text(
                "#!/bin/bash\n[[ ! -f /tests/test.sh && ! -f /logs/verifier/reward.txt ]]\n"
            )
        # First round scores zero. Later verifiers must see the file the
        # runner created on the second round in the same /app.
        (step / "tests/test.sh").write_text(
            "#!/bin/bash\nif grep -q 'hello from faux' /app/parity-write-output.txt; "
            "then echo 1; else echo 0; fi > /logs/verifier/reward.txt\n"
        )
    (task / "task.toml").write_text(config)
    return Task(task)


def options(root):
    return Namespace(
        runner=Path(os.getenv("PIG_BENCH_RUNNER", "compactionbench")),
        jobs_dir=root / "jobs", samples=1, concurrency=1,
        build_timeout_multiplier=1.0,
        model="test-faux/faux-1", key_env="DEEPSEEK_API_KEY",
    )


async def run_job(config):
    job = await Job.create(config)
    return await job.run()


class HarborTests(unittest.TestCase):
    @unittest.skipUnless(os.getenv("PIG_EVODEV_TASKS"), "set PIG_EVODEV_TASKS to validate official tasks")
    def test_evodev_jobs(self):
        tasks = load_tasks(Path(os.environ["PIG_EVODEV_TASKS"]), [])
        with tempfile.TemporaryDirectory() as tmp:
            args = options(Path(tmp))
            args.samples = 3
            args.build_timeout_multiplier = 3
            for strategy in ("full-summary", "multi-tier", "full"):
                for window in (0, 65536):
                    config = job_config(tasks, args, strategy, window)
                    job = asyncio.run(Job.create(config))
                    trials = job._trial_configs
                    self.assertEqual(len(trials), 78)
                    self.assertEqual(len({t.task.path for t in trials}), 26)
                    self.assertTrue(all(t.agent.resume_trajectory for t in trials))
                    self.assertTrue(all(t.environment_build_timeout_multiplier == 3 for t in trials))
                    self.assertTrue(all(t.agent_timeout_multiplier is None for t in trials))
                    self.assertTrue(all(t.agent.kwargs["strategy"] == strategy for t in trials))
                    self.assertTrue(all(t.agent.kwargs["window"] == window for t in trials))

    def test_incremental_usage_and_identity(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            config = job_config([fixture(root)], options(root), "multi-tier", 65536)
            agent = AgentFactory.create_agent_from_config(config.agents[0], logs_dir=root)
            self.assertTrue(agent.capabilities.resume and config.agents[0].resume_trajectory)
            data = dict(session_id="first", model=agent.model_name, strategy="multi-tier",
                        context_window=65536, thinking_level="off")
            agent._check_identity(data)
            for mismatch in ("full-summary", "full", "layered"):
                with self.assertRaisesRegex(RuntimeError, "session"):
                    agent._check_identity(dict(data, strategy=mismatch))
            with self.assertRaisesRegex(RuntimeError, "session"):
                agent._check_identity(dict(data, session_id="second"))
            context = AgentContext()
            agent._record_usage(context, dict(input=10, output=3, cache_read=1, cache_write=3, cost_usd=.25))
            agent._record_usage(context, dict(input=12, output=4, cache_read=4, cache_write=4, cost_usd=.75))
            self.assertEqual((context.n_input_tokens, context.n_cache_tokens, context.n_output_tokens,
                              context.cost_usd), (6, 3, 1, .5))
            with self.assertRaisesRegex(ValueError, "26 tasks"):
                load_tasks(root, [])

    @unittest.skipUnless(os.getenv("PIG_BENCH_RUNNER"), "set PIG_BENCH_RUNNER to run Docker smoke test")
    def test_docker(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            task = fixture(root)
            for strategy in ["full-summary", "multi-tier"]:
                config = job_config([task], options(root), strategy, 65536)

                result = asyncio.run(run_job(config))
                trial, = result.trial_results
                if trial.exception_info or any(s.exception_info for s in trial.step_results or []):
                    self.fail(str(trial.exception_info or [s.exception_info for s in trial.step_results]))
                validate_results(config, result, [task])
                self.assertEqual(trial.verifier_result.rewards, {"reward": 0.75})
                steps = trial.step_results
                self.assertEqual([s.agent_result.metadata["turn"] for s in steps], [1, 2, 3, 4])
                metrics = config.jobs_dir / config.job_name / trial.trial_name / "steps/round-4/agent/metrics.json"
                report = json.loads(metrics.read_text())
                self.assertEqual({s.agent_result.metadata["session_id"] for s in steps}, {report["session_id"]})
                self.assertEqual(report["strategy"], strategy)
                self.assertEqual(report["usage"]["total"]["total_tokens"], sum(
                    s.agent_result.n_input_tokens + s.agent_result.n_output_tokens for s in steps
                ))
                self.assertEqual(report["tool_calls"], 1)
            rows, analysis = collect(root / "jobs")
            self.assertEqual(analysis["incomplete"], [])
            self.assertEqual(len(rows), 2)
            self.assertEqual(analysis["groups"][0]["paired"]["reward"]["delta"], 0)
            self.assertEqual(rows[0]["reward"], .75)

    @unittest.skipUnless(os.getenv("PIG_BENCH_RUNNER"), "set PIG_BENCH_RUNNER to run Docker timeout test")
    def test_cancelled_docker_turn(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            task = fixture(root)
            (task.task_dir / "steps/round-1/instruction.md").write_text("Run: sleep for a while")
            config = job_config([task], options(root), "full-summary", 0)
            config.agents[0].override_timeout_sec = 3
            result = asyncio.run(run_job(config))
            trial, = result.trial_results
            self.assertEqual(trial.step_results[0].exception_info.exception_type, "AgentTimeoutError")
            metrics = config.jobs_dir / config.job_name / trial.trial_name / "steps/round-1/agent/metrics.json"
            report = json.loads(metrics.read_text())
            self.assertNotEqual(report["status"], "ok")
            self.assertEqual(len(report["turns"]), 1)
            with self.assertRaisesRegex(RuntimeError, "incomplete trial"):
                validate_results(config, result, [task])
