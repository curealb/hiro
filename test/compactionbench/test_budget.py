# SPDX-License-Identifier: MIT
import asyncio
import os
import tempfile
import unittest
from pathlib import Path

from aiohttp import web
from budget import Budget, CNY, MAX_OUTPUT, DEFAULT_MODEL, charge, payload, reservation


MODEL = DEFAULT_MODEL.split("/")[1]
RESERVE = reservation(DEFAULT_MODEL)


class BudgetTests(unittest.IsolatedAsyncioTestCase):
    def test_peak_prices_and_limits(self):
        pro = "deepseek/deepseek-v4-pro"
        self.assertEqual(MODEL, "deepseek-flash")
        self.assertEqual(RESERVE, 2_621_440)
        self.assertEqual(reservation(pro), 11_206_656)
        sample = dict(prompt_tokens=10, prompt_cache_hit_tokens=4, completion_tokens=2)
        self.assertEqual(charge(sample), 29)
        self.assertEqual(charge(sample, pro), 110)
        self.assertEqual(charge(dict(prompt_tokens=10, completion_tokens=2)), 36)
        self.assertEqual(charge(dict(prompt_tokens=10, completion_tokens=2), pro), 144)
        with self.assertRaises(web.HTTPBadRequest):
            payload(dict(model="deepseek-v4-pro", stream=True))
        with self.assertRaises(ValueError):
            charge(dict(prompt_tokens=1, prompt_cache_hit_tokens=2, completion_tokens=1))
        self.assertEqual(payload(dict(model=MODEL, stream=True, max_tokens=999999))["max_tokens"], MAX_OUTPUT)
        for changes in [dict(model="other"), dict(stream=False), dict(n=2), dict(tools=[dict(type="web_search")])]:
            with self.assertRaises(web.HTTPBadRequest):
                payload(dict(dict(model=MODEL, stream=True), **changes))

    async def test_parallel_and_uncertain_usage(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "ledger"
            b = Budget(path, 2 * RESERVE + 100)
            a, c = await asyncio.gather(b.reserve("full-summary"), b.reserve("multi-tier"))
            self.assertEqual(b.pending, RESERVE * 2)
            task = asyncio.create_task(b.reserve("memory"))
            await asyncio.sleep(0)
            self.assertFalse(task.done())
            await b.settle(a, dict(prompt_tokens=100, completion_tokens=1))
            await b.settle(c, None)
            with self.assertRaises(web.HTTPBadRequest):
                await task
            self.assertEqual(b.spent, RESERVE + 208)
            with self.assertRaises(FileExistsError):
                Budget(path, 20 * CNY)

    async def test_disconnected_waiter(self):
        from types import SimpleNamespace
        with tempfile.TemporaryDirectory() as tmp:
            b = Budget(Path(tmp) / "ledger", RESERVE)
            first = await b.reserve("first")
            client = SimpleNamespace(transport=SimpleNamespace(is_closing=lambda: False))
            queued = asyncio.create_task(b.reserve("second", client))
            await asyncio.sleep(0)
            self.assertFalse(queued.done())
            client.transport = None
            await b.settle(first, dict(prompt_tokens=10, completion_tokens=2))
            with self.assertRaises(web.HTTPBadRequest):
                await queued
            self.assertEqual((b.requests, b.spent, b.pending), (1, 36, 0))

    async def test_carry(self):
        from campaign import previous_spend
        from report import read
        import json
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            limit = 20 * CNY
            b = Budget(root / "ledger.jsonl", limit)
            (root / "status.json").write_text(json.dumps(dict(state="error")))
            req = await b.reserve("trial")
            with self.assertRaises(ValueError):
                previous_spend(root, limit)
            await b.settle(req, dict(prompt_tokens=100, completion_tokens=1))
            spent = previous_spend(root, limit)
            self.assertEqual(spent, 208)
            with self.assertRaises(ValueError):
                previous_spend(root, limit + 1)
            next_budget = Budget(root / "retry", limit, spent)
            self.assertEqual(read(root / "retry")["spent"], spent)
            self.assertEqual(next_budget.spent, spent)

    async def test_exhaustion(self):
        with tempfile.TemporaryDirectory() as tmp:
            b = Budget(Path(tmp) / "ledger", RESERVE)
            req = await b.reserve("first")
            await b.settle(req, dict(prompt_tokens=100, completion_tokens=1))
            with self.assertRaises(web.HTTPBadRequest):
                await b.reserve("retry")
            self.assertEqual(b.stop, "budget")

    @unittest.skipUnless(os.getenv("PIG_BENCH_RUNNER"), "requires Docker")
    async def test_single_step_over_docker_socket(self):
        from aiohttp.test_utils import TestServer
        from unittest.mock import patch
        from harbor.models.task.task import Task
        from budget import gateway
        from evodev import job_config, validate_results
        from test_harbor import options, run_job
        from report import collect

        async def model(request):
            self.assertEqual(request.headers["Authorization"], "Bearer mock-key")
            body = await request.json()
            self.assertEqual(body["model"], "deepseek-flash")
            self.assertLessEqual(body["max_tokens"], MAX_OUTPUT)
            return web.Response(content_type="text/event-stream", text=(
                'data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},'
                '"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,'
                '"total_tokens":12}}\n\ndata: [DONE]\n\n'
            ))

        app = web.Application()
        app.router.add_post("/chat/completions", model)
        async with TestServer(app) as server:
            with tempfile.TemporaryDirectory() as tmp, patch(
                    "budget.ENDPOINT", str(server.make_url("/chat/completions"))):
                root = Path(tmp)
                task = root / "single"
                (task / "environment").mkdir(parents=True)
                (task / "tests").mkdir()
                (task / "environment/Dockerfile").write_text("FROM ubuntu:22.04\nWORKDIR /app\n")
                (task / "task.toml").write_text('schema_version = "1.1"\n[task]\nname = "swe-bench/single"\n')
                (task / "instruction.md").write_text("answer briefly")
                (task / "tests/test.sh").write_text("#!/bin/bash\necho 1 > /logs/verifier/reward.txt\n")
                args = options(root)
                args.model = "deepseek/" + MODEL
                args.snapshots = True
                b = Budget(root / "ledger", 20 * CNY)
                tasks = [Task(task)]
                async with gateway(b, "single", "mock-key") as directory:
                    config = job_config(tasks, args, "full-summary", 0, directory)
                    self.assertFalse(config.agents[0].resume_trajectory)
                    result = await run_job(config)
                    validate_results(config, result, tasks)
                    rows, analysis = collect(args.jobs_dir)
                    self.assertEqual(analysis["incomplete"], [])
                    self.assertEqual(rows[0]["suite"], "swebench-verified")
                    self.assertEqual(b.spent, 36)
                    self.assertEqual(result.trial_results[0].verifier_result.rewards, {"reward": 1.0})

    @unittest.skipUnless(os.getenv("PIG_BENCH_RUNNER"), "requires the Linux runner")
    async def test_replay_budget(self):
        import json
        from unittest.mock import patch
        from aiohttp.test_utils import TestServer
        from campaign import replay_snapshots
        from report import summarize_replays
        from test_harbor import options

        # Build an actual pre-edit snapshot without a provider. Route the two
        # summary variants through the same fake API and shared ledger.
        async def model(request):
            self.assertEqual(request.headers["Authorization"], "Bearer mock-key")
            return web.Response(content_type="text/event-stream", text=(
                'data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"goal"},'
                '"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,'
                '"total_tokens":12}}\n\ndata: [DONE]\n\n'
            ))

        app = web.Application()
        app.router.add_post("/chat/completions", model)
        async with TestServer(app) as server:
            with tempfile.TemporaryDirectory() as tmp, patch(
                    "budget.ENDPOINT", str(server.make_url("/chat/completions"))):
                root = Path(tmp)
                args = options(root)
                args.model = "deepseek/" + MODEL
                last = args.jobs_dir / "job/trial/steps/round-5/agent"
                last.mkdir(parents=True)
                (root / "parity-read-target.txt").write_text(("a" * 109 + "\n") * 400)
                proc = await asyncio.create_subprocess_exec(
                    str(args.runner.resolve()), "-snapshot-dir", str(last / "snapshots"),
                    "-model", "test-faux/faux-1", "-cwd", str(root), "-window", "65536",
                    env={"PIG_TEST_FAUX": "1", "PIG_TEST_FAUX_SCENARIO": "parity-basic", "HOME": tmp},
                    stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.DEVNULL,
                )
                await proc.communicate(b'{"prompt":"Run: read parity-read-target.txt"}\n' * 5)
                self.assertEqual(proc.returncode, 0)
                snapshot = last / "snapshots/0001.json"
                data = json.loads(snapshot.read_text())
                data.update(model=args.model, reason="overflow", will_retry=True, session_notes="## Goal\nKeep state.")
                snapshot.write_text(json.dumps(data))
                b = Budget(root / "ledger", 20 * CNY)
                await replay_snapshots(args, dict(job="job", steps=5, suite="evodev"), b, "mock-key")
                group, = summarize_replays(args.jobs_dir)["groups"]
                # A split turn bills history and turn prefix separately for both variants.
                self.assertEqual(b.requests, 4)
                self.assertEqual(b.spent, 144)
                self.assertEqual(group["variants"]["multi-tier-frozen-notes"]["notes_hits"], 1)
                self.assertEqual(group["variants"]["full-summary"]["mean_billed_tokens"], 24)
