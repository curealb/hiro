# SPDX-License-Identifier: MIT
"""Paired runner tests without provider calls or external benchmark files."""

import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

if __package__:
    from . import run
else:
    import run


class PairedTest(unittest.TestCase):
    def simulate(self, argv, **opts):
        self.assertIs(opts["stderr"], subprocess.DEVNULL)
        name = json.loads(opts["input"])["file"]
        samples = opts["cwd"] / "samples"
        self.assertEqual(list(samples.iterdir()), [samples / name])
        self.assertEqual((samples / name).stat().st_mode & 0o777, 0o400)
        reply = dict(answer=json.dumps(dict(file_type="PE32+", encoded_strings=False,
                                           techniques=["PRIVATE"], anti_analysis=[], injection_details=None)),
                     requests=2, verified=2, tokens=44, tools={"hex_view": 1},
                     toolset="f" * 64, tool_errors=0, error="")
        if name == "second":
            reply["tools"]["hex_view"] = 25
        if name == "third":
            reply["error"] = "PRIVATE"
        return subprocess.CompletedProcess(argv, 0, json.dumps(reply).encode())

    def test_zero_scores_remain_in_denominator(self):
        self.addCleanup(os.umask, os.umask(0o077))
        with tempfile.TemporaryDirectory() as tmp:
            samples = Path(tmp) / "version3/binaries"
            samples.mkdir(parents=True)
            (Path(tmp) / "dummy.json").write_text("{}")
            tasks = []
            for name in ("first", "second", "third"):
                (samples / name).write_bytes(b"synthetic")
                tasks.append(dict(task_id=name, binary_name=name, display_name=name, ground_truth="dummy.json"))
            out = Path(tmp) / "results"
            digest = hashlib.sha256(b"".join(hashlib.sha256(v).digest() for v in (b"synthetic", b"{}")) * 3)
            args = ["run.py", "--consent", "--out", str(out), "--upstream", tmp,
                    "--hiro", sys.executable, "--pig", sys.executable]
            with (
                patch.object(sys, "argv", args),
                patch.object(run, "DATASET", digest.hexdigest()),
                patch.object(run, "pinned", side_effect=[json.dumps({"tasks": tasks}), b""]),
                patch.object(run, "grade", return_value={"full": 30, "triage": 60}) as grade,
                patch.object(subprocess, "run", side_effect=self.simulate),
                patch.object(sys, "stdout", new_callable=io.StringIO) as console,
            ):
                run.main()
            self.assertEqual(grade.call_count, 2)
            self.assertNotIn("PRIVATE", console.getvalue())
            self.assertEqual(console.getvalue().count("3 valid 1 mean full / triage 10.0 20.0"), 2)
            for arm in ("hiro", "pig"):
                for name, error in [("first", ""), ("second", "budget"), ("third", "protocol")]:
                    raw = (out / f"{arm}-{name}.json").read_text()
                    self.assertNotIn("PRIVATE", raw)
                    row = json.loads(raw)
                    self.assertEqual(row["error"], error)
                    if error:
                        self.assertEqual((row["full"], row["triage"]), (0, 0))
