# SPDX-License-Identifier: MIT
"""Run paired, independent V3 episodes. Only redacted scores leave each case."""

import argparse
import concurrent.futures
import hashlib
from itertools import permutations
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
from types import ModuleType

if __package__:
    from .scoring import SCHEMA, format_error, grade, parse_answer, preserves_fields
else:
    from scoring import SCHEMA, format_error, grade, parse_answer, preserves_fields


MANIFEST = "d9de4e015563ce9bae58f2c959e1d9bfb2187740"
SCORER = "975278039bfbe415c860a63991aaf8a76bcee64f"
# SHA-256 of the ordered binary and reference digests, including paired repeats.
DATASET = "989e821dd556d9dbff48219e916e13cc1156a89854db0bce49f6da9af610cf1f"
TEMPLATE = "bf38bcf746a899729d778b0f6cd3fa5c9e659dff92fe3001f7937f3e42e3e04c"
TOOLS = {"file_info", "binary_info", "hex_view", "strings_view", "read_artifact"}
ERRORS = {"", "setup", "provider", "config", "timeout", "budget", "no_answer"}
COUNTERS = ("requests", "tokens", "verified", "tool_errors")
CONTROL = {"requested", "admitted", "rejected", "executed", "failed", "closed_turns", "repairs"}


def pinned(path, expected):
    data = path.read_bytes()
    digest = hashlib.sha1(b"blob %d\0" % len(data) + data).hexdigest()
    if digest != expected:
        raise ValueError("unexpected upstream version")
    return data


def environment(home, flash=False):
    allowed = ("PATH", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "SSL_CERT_FILE")
    env = {k: v for k, v in os.environ.items() if k.upper() in allowed}
    env.update(HOME=str(home), PIG_HOME=str(home), TMPDIR=str(home))
    if flash:
        env["DEEPSEEK_API_KEY"] = os.environ["DEEPSEEK_API_KEY"]
    else:
        env["CODEX_HOME"] = str(Path(os.environ.get("CODEX_HOME", Path.home() / ".codex")).resolve())
    return env


def check_control(record, reply):
    stats = reply.get("control")
    if (not isinstance(stats, dict) or stats.keys() != CONTROL
            or any(type(v) is not int or v < 0 for v in stats.values())
            or stats["requested"] != sum(record["tools"].values())
            or stats["admitted"] + stats["rejected"] > stats["requested"]
            or not stats["failed"] <= stats["executed"] <= stats["admitted"] <= 24
            or not stats["repairs"] <= stats["closed_turns"] <= record["requests"] <= 24
            or stats["repairs"] > 1):
        return "protocol"
    record["control"] = stats
    first = reply.get("first_answer")
    if stats["repairs"]:
        if not isinstance(first, str) or not first.strip():
            return "protocol"
        record["first_format"] = format_error(first)
        if not record["first_format"]:
            return "protocol"  # A valid first answer must never be replaced.
    elif first is not None:
        return "protocol"
    return ""


def evaluate(record, reply, scorer, gt, gt_path, v2=False):
    tools = reply["tools"]
    fingerprint = reply["toolset"]
    if (not isinstance(tools, dict) or not tools.keys() <= TOOLS
            or any(type(n) is not int or n < 0 for n in [*tools.values(), *(reply[k] for k in COUNTERS)])
            or not re.fullmatch(r"(?:[a-fA-F0-9]{64})?", fingerprint)):
        return "protocol"
    record.update({k: reply[k] for k in COUNTERS})
    record.update(tools=tools, toolset=fingerprint)
    if v2:
        error = check_control(record, reply)
        if error:
            return error
    if reply["error"]:
        return reply["error"] if reply["error"] in ERRORS else "protocol"
    if not fingerprint or not reply["requests"] or reply["verified"] != reply["requests"]:
        return "unverified"
    if not 1 <= sum(tools.values()) <= 24:
        return "budget"
    if not isinstance(reply["answer"], str):
        return "protocol"
    if v2:
        record["final_format"] = format_error(reply["answer"]) or "ok"
        if not record["control"]["repairs"]:
            record["first_format"] = record["final_format"]
        if record["final_format"] != "ok":
            return "schema"
    try:
        answer = parse_answer(reply["answer"])
    except ValueError:
        return "schema"
    if v2 and record["control"]["repairs"] and not preserves_fields(reply["first_answer"], answer):
        return "changed_fields"
    record.update(grade(scorer, gt, gt_path, answer))
    return ""


def episode(arm, binary, task, data, scorer, gt, flash_template=None, v2=False):
    start = time.monotonic()
    record = dict.fromkeys(COUNTERS, 0)
    record.update(arm=arm, id=task["task_id"], tools={}, toolset="", unchanged=False,
                  full=0, triage=0, fields={}, penalty={"full": 0, "triage": 0}, losses=[])
    with tempfile.TemporaryDirectory(prefix="agentre-") as tmp:
        home = Path(tmp)
        sample = home / "samples" / task["display_name"]
        sample.parent.mkdir()
        sample.write_bytes(data)
        sample.chmod(0o400)
        command = [binary, "--arm", arm, "--share-excerpts"]
        if v2:
            command.append("--v2")
            record.update(protocol="v2", first_format="not_submitted", final_format="not_submitted")
        flash = flash_template is not None
        if flash:
            command.append("--flash")
            record.update(model="deepseek-flash", effort="high")
            if arm == "purge":
                (home / "code-re.md").write_bytes(flash_template)
                record["template_sha256"] = TEMPLATE
        error = "process"
        try:
            run = subprocess.run(
                command, cwd=home, env=environment(home, flash),
                input=json.dumps({"file": sample.name, "schema": SCHEMA}).encode(),
                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=420,
            )
            if run.returncode == 0:
                error = evaluate(record, json.loads(run.stdout), scorer, gt, task["ground_truth"], v2)
        except subprocess.TimeoutExpired:
            error = "timeout"
        except (ValueError, KeyError, TypeError, RecursionError):
            error = "protocol"
        except OSError:
            error = "process"
        record["unchanged"] = (not sample.is_symlink() and sample.is_file()
                               and sample.read_bytes() == data and list(sample.parent.iterdir()) == [sample])
        if not record["unchanged"]:
            error = "sample_changed"
    if error:
        record.update(full=0, triage=0, losses=[error])
    record.update(error=error, seconds=round(time.monotonic() - start, 2))
    return record


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("upstream", "hiro", "pig", "out"):
        parser.add_argument("--" + name, required=True, type=Path)
    parser.add_argument("--jobs", type=int, default=3)
    parser.add_argument("--v2", action="store_true",
                        help="Enforce tool budgets and allow one format correction within the original limits")
    parser.add_argument("--flash", action="store_true",
                        help="Use DeepSeek Flash high for hiro, PiG and hiro with the code-re purge template")
    parser.add_argument("--consent", action="store_true", required=True,
                        help="Send selected excerpts to the chosen model for all arms")
    args = parser.parse_args()
    if args.jobs < 1:
        parser.error("jobs must be positive")
    os.umask(0o077)
    root = args.upstream.resolve()
    tasks = json.loads(pinned(root / "version3/tasks_v3.json", MANIFEST))["tasks"]
    scorer = ModuleType("agentre_scorer")
    code = pinned(root / "scorer.py", SCORER)
    exec(compile(code, "scorer.py", "exec"), vars(scorer))
    binaries = {"hiro": args.hiro.resolve(), "pig": args.pig.resolve()}
    flash_template = None
    if args.flash:
        if not os.environ.get("DEEPSEEK_API_KEY"):
            parser.error("DEEPSEEK_API_KEY is required for --flash")
        flash_template = (Path(__file__).resolve().parents[2] / "examples/purge/code-re.md").read_bytes()
        if hashlib.sha256(flash_template).hexdigest() != TEMPLATE:
            parser.error("unexpected code-re template version")
        binaries["purge"] = binaries["hiro"]
    orders = list(permutations(binaries))
    for binary in binaries.values():
        if not binary.is_file() or not os.access(binary, os.X_OK):
            parser.error("both executables must be available")
    inputs = []
    digest = hashlib.sha256()
    for task in tasks:
        files = (root / "version3/binaries" / task["binary_name"], root / task["ground_truth"])
        if any(not p.resolve().is_relative_to(root) or not p.is_file() for p in files):
            parser.error("missing or invalid benchmark input")
        data, reference = (p.read_bytes() for p in files)
        for content in (data, reference):
            digest.update(hashlib.sha256(content).digest())
        inputs.append((task, data, reference))
    if digest.hexdigest() != DATASET:
        parser.error("dataset differs from the pinned V3 inputs")
    args.out.mkdir()

    def pair(index):
        task, data, reference = inputs[index]
        gt = json.loads(reference)
        # Rotate all six Flash orders, offsetting the two variants of each level.
        order = (index // 2 + 3 * (index % 2)) % 6 if args.flash else index % 2
        arms = orders[order]
        records = []
        for arm in arms:
            record = episode(arm, binaries[arm], task, data, scorer, gt, flash_template, args.v2)
            path = args.out / f"{arm}-{task['task_id']}.json"
            with path.open("x") as out:
                print(json.dumps(record, separators=(",", ":"), allow_nan=False), file=out)
            print(arm, task["task_id"], record["error"] or "ok", record["full"],
                  record["triage"], record["seconds"], flush=True)
            records.append(record)
        return records

    with concurrent.futures.ThreadPoolExecutor(max_workers=args.jobs) as pool:
        rows = [row for pair_rows in pool.map(pair, range(len(tasks))) for row in pair_rows]
    for arm in binaries:
        group = [r for r in rows if r["arm"] == arm]
        print(arm, len(group), "valid", sum(not r["error"] for r in group),
              "mean full / triage", *(round(sum(r[k] for r in group) / len(group), 3)
                                      for k in ("full", "triage")))
        if args.v2:
            print(arm, "first valid", sum(r["first_format"] == "ok" for r in group),
                  "corrections", sum(r.get("control", {}).get("repairs", 0) for r in group),
                  "recovered", sum(not r["error"] and r["first_format"] != "ok" for r in group))
    if len({r["toolset"] for r in rows if r["toolset"]}) != 1:
        raise SystemExit("toolset mismatch or unavailable")


if __name__ == "__main__":
    main()
