# SPDX-License-Identifier: MIT
"""Run the local mechanism gate and measure a cold JSONL turn with a mock model."""

import argparse
import json
import math
import os
import socketserver
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "test/evals"))
from pigeval import mockllm

# A valid empty extraction is also the fixed reply to the main request.
MOCK_REPLY = '{"memories":[]}'
GO = dict(os.environ, GOTOOLCHAIN="local", PIG_REQUIRE_BWRAP="1", GOPROXY="off")
MECHANISMS = ("memory", "subagent", "sandbox", "permissions", "planmode", "editguard")
CODING = ("^Test(SessionSandbox|SessionSubagent|SessionPlanMode|SessionPermissions|SessionEditGuard"
          "|PostTurnMemory|SessionMemoryCompaction|MultiTierCompaction)")


def tests(*args):
    run = subprocess.run(["go", "test", "-json", "-count=1", "-timeout=120s", *args],
                         cwd=ROOT, env=GO, stdout=subprocess.PIPE, text=True)
    events = [json.loads(line) for line in run.stdout.splitlines()]
    skipped = [e["Test"] for e in events if e["Action"] == "skip" and "Test" in e]
    if run.returncode or skipped:
        failed = {e.get("Test") for e in events if e["Action"] in ("fail", "skip")}
        for e in events:
            if e["Action"] == "output" and e.get("Test") in failed:
                print(e["Output"], end="", file=sys.stderr)
        raise SystemExit(f"offline checks failed or skipped: {skipped}")
    passed = [f"{e['Package'].split('/')[-1]}/{e['Test']}" for e in events
              if e["Action"] == "pass" and "Test" in e and "/" not in e["Test"]]
    if not passed:
        raise SystemExit("no tests ran")
    return passed


def sample(binary, socket, recorder, strategy):
    with tempfile.TemporaryDirectory() as work:
        metrics = Path(work) / "metrics.json"
        # No inherited credentials or remote URL. The runner's gateway forwards
        # only to the local Unix socket serving the shared pigeval handler.
        env = dict(PATH=os.environ["PATH"], HOME=work, DEEPSEEK_API_KEY="mock-only")
        cmd = [binary, "-gateway-socket", socket, "-model", "deepseek/deepseek-flash",
               "-strategy", strategy, "-metrics", metrics, "-timeout", "10s", "-cwd", "."]
        start = time.perf_counter()
        out = subprocess.check_output(cmd, cwd=work, env=env, timeout=20, text=True,
                                      input='{"prompt":"Say hello."}\n')
        elapsed = (time.perf_counter() - start) * 1000
        report = json.loads(metrics.read_text())
        requests = recorder.take()
        expected_calls = 2 if strategy == "full" else 1
        if (len(requests) != expected_calls or any(r["path"] != "/chat/completions" for r in requests)
                or any(job["status"] != "skipped" for job in report["memory_jobs"])):
            raise RuntimeError(f"unexpected mock traffic for {strategy}: {len(requests)} calls, {report['memory_jobs']}")
        usage = report["usage"]
        if ((usage["project_memory"]["total_tokens"] > 0) != (strategy == "full")
                or usage["total"]["total_tokens"] != usage["main"]["total_tokens"] + usage["project_memory"]["total_tokens"]):
            raise RuntimeError(f"unexpected mock accounting for {strategy}: {usage}")
        request = requests[0]
        names = [tool["function"]["name"] for tool in request["body"]["tools"]]
        expected = ["read", "bash", "edit", "write"]
        if strategy == "full":
            expected.extend(["subagent", "enter_plan_mode", "exit_plan_mode"])
        if (names != expected or json.loads(out)["text"] != MOCK_REPLY
                or report["status"] != "ok" or report["strategy"] != strategy):
            raise RuntimeError(f"invalid mock round trip: {strategy}, {names}")
        return dict(process_ms=round(elapsed, 3), turn_ms=report["turns"][0]["duration_ms"],
                    requests=len(requests), request_bytes=sum(r["bytes"] for r in requests), tools=names)


def overhead(runs):
    samples = {"full-summary": [], "full": []}
    recorder = mockllm.Recorder()
    with tempfile.TemporaryDirectory() as work:
        binary = Path(work) / "runner"
        socket = str(Path(work) / "mock.sock")
        subprocess.run(["go", "build", "-o", binary, "./test/compactionbench"],
                       cwd=ROOT, env=GO, check=True)
        with socketserver.UnixStreamServer(socket, mockllm.handler(recorder, MOCK_REPLY)) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                for i in range(runs):
                    for strategy in (reversed(samples) if i % 2 else samples):
                        samples[strategy].append(sample(binary, socket, recorder, strategy))
            finally:
                server.shutdown()
                thread.join()
    for strategy, rows in samples.items():
        ms = sorted(row["process_ms"] for row in rows)
        samples[strategy] = dict(samples=rows, median_process_ms=round(statistics.median(ms), 3),
                                 p90_process_ms=ms[math.ceil(.9 * runs) - 1])
    return samples


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--runs", type=int, default=10)
    args = parser.parse_args()
    if args.runs < 1:
        parser.error("--runs must be positive")
    passed = tests("./test/compactionbench", *(f"./internal/codingagent/{m}" for m in MECHANISMS))
    # Only the Go compaction paths. The separate TypeScript oracle suite
    # needs an installed copy of the upstream Pi SDK.
    passed += tests("./internal/codingagent/compaction", "-run", "^Test(MicroCompact|SessionContextEdit)")
    passed += tests("./coding", "-run", CODING)
    result = dict(provider="pigeval mock over Unix socket", tests_passed=len(passed),
                  tests=sorted(passed), overhead=overhead(args.runs))
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
