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
    def test_v2_checks_corrections_before_grading(self):
        answer = dict(file_type="unknown", encoded_strings=False, techniques=["test label"],
                      anti_analysis=[], injection_details=None)
        fixed = json.dumps(answer)
        wrong = json.dumps(dict(answer, encoded_strings="false"))
        base = dict(answer=fixed, first_answer=wrong, requests=3, verified=3, tokens=77,
                    tools={"file_info": 1}, toolset="f" * 64, tool_errors=0, error="",
                    control=dict(requested=1, admitted=1, rejected=0, executed=1,
                                 failed=0, closed_turns=1, repairs=1))
        for changes, outcome in [
            ({}, ""),
            (dict(answer=wrong), "schema"),
            (dict(first_answer=fixed), "protocol"),
            (dict(first_answer=json.dumps(dict(answer, techniques=["没有 test label"]))), "changed_fields"),
            (dict(answer=json.dumps(dict(answer, techniques=["PRIVATE"]))), "changed_fields"),
            (dict(answer=json.dumps(dict(answer, encoded_strings=True))), "changed_fields"),
            (dict(control=dict(base["control"], repairs=2, closed_turns=2)), "protocol"),
            (dict(verified=2), "unverified"),
            (dict(requests=25, verified=25), "protocol"),
            (dict(tools={"file_info": 25}, control=dict(base["control"], requested=25)), "budget"),
            (dict(error="timeout"), "timeout"),
        ]:
            with self.subTest(outcome=outcome), patch.object(run, "grade", return_value={}) as grade:
                record = {}
                self.assertEqual(run.evaluate(record, dict(base, **changes), None, {}, "", True), outcome)
                self.assertEqual(grade.call_count, int(not outcome))
                self.assertNotIn("PRIVATE", json.dumps(record))
                self.assertNotIn("answer", record)
                self.assertNotIn("first_answer", record)
                if not outcome:
                    self.assertEqual(record["first_format"], "encoded_strings.invalid_type")
                    self.assertEqual(record["final_format"], "ok")
                    self.assertEqual(record["tokens"], 77)

    def test_v2_explicit_and_redacted(self):
        def submit(argv, **opts):
            self.assertIn("--v2", argv)
            value = self.simulate(argv, **opts)
            reply = json.loads(value.stdout)
            reply["control"] = dict(requested=1, admitted=1, rejected=0, executed=1,
                                    failed=0, closed_turns=0, repairs=0)
            value.stdout = json.dumps(reply).encode()
            return value

        with patch.object(subprocess, "run", side_effect=submit), patch.object(run, "grade", return_value={}):
            task = dict(task_id="case", display_name="first", ground_truth="dummy.json")
            row = run.episode("hiro", sys.executable, task, b"data", None, {}, v2=True)
            self.assertEqual((row["error"], row["first_format"], row["final_format"]), ("", "ok", "ok"))
            self.assertNotIn("PRIVATE", json.dumps(row))

    def test_flash_isolates_credentials_and_template(self):
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, DEEPSEEK_API_KEY="test-key"):
            self.assertNotIn("DEEPSEEK_API_KEY", run.environment(Path(tmp)))
            template = (Path(run.__file__).resolve().parents[2] / "examples/purge/code-re.md").read_bytes()
            self.assertEqual(hashlib.sha256(template).hexdigest(), run.TEMPLATE)
            task = dict(task_id="case", display_name="third", ground_truth="dummy.json")

            def inspect(argv, **opts):
                self.assertIn("--flash", argv)
                self.assertNotIn("CODEX_HOME", opts["env"])
                self.assertEqual(opts["env"]["DEEPSEEK_API_KEY"], "test-key")
                local = opts["cwd"] / "code-re.md"
                if argv[2] == "purge":
                    self.assertEqual(local.read_bytes(), template)
                else:
                    self.assertFalse(local.exists())
                return self.simulate(argv, **opts)

            with patch.object(subprocess, "run", side_effect=inspect):
                for arm in ("hiro", "pig", "purge"):
                    row = run.episode(arm, sys.executable, task, b"test", None, {}, template)
                    self.assertEqual(row["model"], "deepseek-flash")
                    self.assertEqual("template_sha256" in row, arm == "purge")
                    self.assertNotIn("test-key", json.dumps(row))
                    self.assertEqual(row["error"], "protocol")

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
