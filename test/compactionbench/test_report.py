# SPDX-License-Identifier: MIT
import os
import unittest
from collections import Counter, defaultdict
from pathlib import Path
from types import SimpleNamespace

from campaign import plan
from evodev import load_swe
from report import compare, markdown


def trial(name, strategy, score, sample=1, **fields):
    row = defaultdict(int, task=name, checksum=name, strategy=strategy, suite="evodev",
                      model="fixed", window=65536, context_window=65536, sample=sample,
                      thinking_level="off", reward=score)
    row.update(fields)
    return row


class ReportTests(unittest.TestCase):
    def test_task_pairing(self):
        rows = [trial("A", "full-summary", 0), trial("A", "multi-tier", 1),
                trial("A", "full-summary", 1, 2), trial("A", "multi-tier", 1, 2),
                trial("B", "full-summary", 1), trial("B", "multi-tier", 0),
                trial("C", "full-summary", 0), trial("C", "multi-tier", 1, 2),
                trial("D", "full-summary", 0), trial("D", "multi-tier", 1, checksum="changed")]
        group, = compare(rows)
        self.assertEqual(group["paired_tasks"], 2)
        self.assertEqual(group["unmatched_trials"], 4)
        self.assertEqual(group["paired"]["reward"], dict(delta=-0.25, ci95=[-1.0, 0.5]))
        self.assertEqual([group], compare(list(reversed(rows))))
        self.assertIn("-0.250", markdown(dict(completed=10, incomplete=[], groups=[group])))

    def test_isolate_suites_windows_and_incomplete_arms(self):
        rows = [trial("A", "full-summary", 1), trial("A", "multi-tier", 0),
                trial("A", "multi-tier", 0, window=0), trial("A", "full-summary", 1, suite="swebench-verified")]
        groups = compare(rows)
        self.assertEqual(len(groups), 3)
        self.assertEqual(sum(g["paired_tasks"] for g in groups), 1)
        paired, = [g for g in groups if g["paired_tasks"]]
        self.assertIsNone(paired["paired"]["reward"]["ci95"])

    def test_full_comparison(self):
        rows = [trial("A", "full-summary", 0), trial("A", "multi-tier", 0), trial("A", "full", 1)]
        groups = compare(rows)
        self.assertEqual({g["candidate"]: g["paired"]["reward"]["delta"] for g in groups},
                         {"multi-tier": 0, "full": 1})
        self.assertIn("full 减 full-summary", markdown(dict(completed=3, incomplete=[], groups=groups)))
        self.assertEqual([r["strategy"] for r in plan([], ["test"], "full")],
                         ["full-summary", "full"] * 2)

    def test_schedule(self):
        tasks = [SimpleNamespace(name="A", config=SimpleNamespace(steps=[1, 2])),
                 SimpleNamespace(name="B", config=SimpleNamespace(steps=[1]))]
        jobs = list(plan(tasks, ["swe-bench/C"]))
        self.assertEqual(Counter(j["suite"] for j in jobs), {"evodev": 24, "swebench-verified": 4})
        self.assertEqual(len({r["job"] for r in jobs}), 28)
        self.assertEqual(jobs[0]["task"], "B")
        for left, right in zip(jobs[::2], jobs[1::2]):
            for key in ("suite", "window", "sample", "task"):
                self.assertEqual(left[key], right[key])
            self.assertEqual((left["strategy"], right["strategy"]), ("full-summary", "multi-tier"))

    @unittest.skipUnless(os.getenv("PIG_SWE_TASKS"), "set PIG_SWE_TASKS to validate 500 tasks")
    def test_control(self):
        tasks = load_swe(Path(os.environ["PIG_SWE_TASKS"]))
        self.assertEqual(len({t.name for t in tasks}), 500)

    def test_snapshot_attribution(self):
        import json
        import tempfile
        from report import summarize_replays
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "job/trial/agent/snapshots"
            path.mkdir(parents=True)
            items = []
            for i, name in enumerate(("full-summary", "multi-tier-without-notes", "multi-tier-frozen-notes")):
                items.append(dict(variant=name, context_window=65536, snapshot_id="frozen", model="M",
                                  estimated_tokens_before=60000, estimated_tokens_after=10000 + i,
                                  incremental_usage=dict(total_tokens=10 if i < 2 else 0),
                                  compactions=[dict(method="session_memory" if i == 2 else "llm_summary")]))
            (path / "0001.replay.jsonl").write_text("\n".join(map(json.dumps, items)))
            (path / "0002.replay.jsonl").write_text(json.dumps(items[0]))
            summary = summarize_replays(Path(tmp))
            self.assertEqual(summary["incomplete"], 1)
            group, = summary["groups"]
            self.assertEqual(group["snapshots"], 1)
            self.assertEqual(group["variants"]["multi-tier-frozen-notes"]["notes_hits"], 1)
            self.assertEqual(group["variants"]["multi-tier-frozen-notes"]["mean_billed_tokens"], 0)
