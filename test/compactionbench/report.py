# SPDX-License-Identifier: MIT
"""Read local Harbor jobs, report coverage and compare matched tasks."""

import argparse
import csv
import json
import math
import random
from collections import Counter, defaultdict
from pathlib import Path
from statistics import fmean

STRATEGIES = ("full-summary", "multi-tier", "full")
DIMENSIONS = ("suite", "model", "window", "context_window", "thinking_level")
SCORES = ("reward", "perfect", "final", "total_tokens", "total_usd", "summary_usd",
          "session_memory_usd", "project_memory_usd", "subagent_usd", "turn_ms", "compression_ms", "tool_errors")


def read(path):
    return json.loads(path.read_text())


def trial_row(path, plan):
    result = read(path)
    steps = result.get("step_results") or []
    outcomes = steps or [result]
    agent = result["config"]["agent"]
    settings = agent["kwargs"]
    suite = "evodev" if steps else "swebench-verified"
    if result.get("exception_info") or any(s.get("exception_info") for s in outcomes):
        raise ValueError("Harbor exception")
    folder = path.parent
    if steps:
        names = [s["step_name"] for s in steps]
        if names != [f"round-{i + 1}" for i in range(len(steps))]:
            raise ValueError("invalid step sequence")
        folder = folder / "steps" / names[-1]
    metrics_path = folder / "agent/metrics.json"
    if metrics_path.is_symlink():
        raise ValueError("invalid metrics file")
    m = read(metrics_path)
    identity = {k: m[k] for k in ("session_id", "strategy", "model", "context_window", "thinking_level")}
    contexts = [s["agent_result"] for s in outcomes]
    if (m["status"] != "ok" or not m["session_id"] or len(m["turns"]) != len(outcomes)
            or any(t["status"] != "ok" for t in m["turns"])
            or m["strategy"] not in STRATEGIES or m["strategy"] != settings["strategy"]
            or m["model"] != agent["model_name"] or not result["task_checksum"]
            or settings["window"] not in (0, m["context_window"])
            or any(any(c["metadata"].get(k) != v for k, v in identity.items()) for c in contexts)):
        raise ValueError("session, configuration or turn mismatch")
    row = dict(**identity, suite=suite, task=result["task_name"], checksum=result["task_checksum"],
               sample=None, window=settings["window"], turns=len(outcomes), trial=result["trial_name"])
    if plan:
        if (any(row[k] != plan[k] for k in ("suite", "task", "window", "strategy"))
                or row["turns"] != plan["steps"]):
            raise ValueError("trial differs from plan")
        row["sample"] = plan["sample"]
    rewards = [s["verifier_result"]["rewards"]["reward"] for s in outcomes]
    if (any(r not in (0, 1) for r in rewards)
            or not math.isclose(fmean(rewards), result["verifier_result"]["rewards"]["reward"])):
        raise ValueError("incomplete or inconsistent reward")
    total = m["usage"]["total"]
    if (sum(c["n_input_tokens"] + c["n_output_tokens"] for c in contexts) != total["total_tokens"]
            or not math.isclose(sum(c["cost_usd"] for c in contexts), total["cost_usd"], abs_tol=1e-9)):
        raise ValueError("usage mismatch")
    row.update(reward=fmean(rewards), perfect=int(all(rewards)), final=rewards[-1],
               turn_ms=sum(t["duration_ms"] for t in m["turns"]))
    for key in ("tool_calls", "tool_errors", "auto_retries", "summary_retries", "breaker_skips",
                "memory_wait_ms", "memory_busy_skips"):
        row[key] = m[key]
    for key in ("main", "summary", "session_memory", "project_memory", "other", "total"):
        row[key + "_tokens"] = m["usage"][key]["total_tokens"]
        row[key + "_usd"] = m["usage"][key]["cost_usd"]
    child = m["usage"].get("subagent", {})
    mechanisms = m.get("mechanisms", {})
    if row["strategy"] == "full" and (not child or not mechanisms):
        raise ValueError("missing full runner metrics")
    decisions = mechanisms.get("decisions") or []
    plans = mechanisms.get("plans_approved") or []
    row.update(subagent_tokens=child.get("total_tokens", 0), subagent_usd=child.get("cost_usd", 0),
               prompts=sum(d["source"].startswith("prompt_") for d in decisions),
               blocked=sum(d["blocked"] for d in decisions),
               guard_blocks=sum(d["source"] == "edit_guard" and d["blocked"] for d in decisions),
               plans_approved=sum(plans), plans_rejected=len(plans) - sum(plans),
               background_tasks=len(mechanisms.get("background_tasks") or []))
    for key in ("sandbox_spawns", "proxy_blocks", "edit_checkpoints"):
        row[key] = mechanisms.get(key, 0)
    for kind in ("session_memory", "project_memory"):
        counts = Counter(e["status"] for e in m["memory_jobs"] if e["kind"] == kind)
        for status in ("updated", "skipped", "failed", "cancelled"):
            row[kind + "_" + status] = counts[status]
    events = m["compactions"]
    success = [e for e in events if e["status"] == "ok"]
    full = [e for e in success if e["method"] in ("session_memory", "llm_summary")]
    after = rewards[success[0]["turn"]:] if success else []
    row.update(compression_ms=sum(e["duration_ms"] for e in events),
               compression_failures=len(events) - len(success), full=len(full),
               repeated_full=max(0, len(full) - 1), overflow=sum(e["reason"] == "overflow" for e in events),
               micro_saved=sum(e.get("estimated_tokens_saved", 0) for e in success),
               after_turns=len(after), after_passed=sum(after))
    for method in ("micro", "session_memory", "llm_summary"):
        row[method] = sum(e["method"] == method for e in success)
    return row


def intervals(values):
    """Bootstrap whole tasks, never individual steps or repeated trials."""
    mean = fmean(values)
    if len(values) < 2:
        return dict(delta=mean, ci95=None)
    values = sorted(values)
    rng = random.Random(42)
    draws = sorted(fmean(rng.choices(values, k=len(values))) for _ in range(2000))
    return dict(delta=mean, ci95=[draws[49], draws[1949]])


def compare(rows):
    groups = defaultdict(list)
    for row in rows:
        groups[tuple(row[k] for k in DIMENSIONS)].append(row)
    results = []
    for dims, members in sorted(groups.items()):
        candidates = {r["strategy"] for r in members} - {"full-summary"}
        for candidate in sorted(candidates or {"multi-tier"}):
            pair = [r for r in members if r["strategy"] in ("full-summary", candidate)]
            results.append(compare_pair(dims, pair, candidate))
    return results


def compare_pair(dims, members, candidate):
    group = dict(zip(DIMENSIONS, dims), candidate=candidate)
    by_task = defaultdict(lambda: defaultdict(list))
    group["arms"] = {}
    for row in members:
        by_task[row["task"], row["checksum"]][row["strategy"]].append(row)
    for strategy in STRATEGIES:
        arm = [r for r in members if r["strategy"] == strategy]
        if not arm:
            continue
        def total(k):
            return sum(r[k] for r in arm)
        def ratio(num, den):
            return total(num) / total(den) if total(den) else None
        group["arms"][strategy] = dict(
            trials=len(arm), means={k: fmean(r[k] for r in arm) for k in SCORES},
            note_hit_rate=ratio("session_memory", "full"),
            post_compaction_reward=ratio("after_passed", "after_turns"),
            micro=total("micro"), full=total("full"), repeated_full=total("repeated_full"),
            llm_compactions=total("llm_summary"), overflow=total("overflow"),
            micro_tokens_saved=total("micro_saved"), failures=total("compression_failures"),
            **{kind + "_" + status: total(kind + "_" + status)
               for kind in ("project_memory", "session_memory")
               for status in ("updated", "skipped", "failed", "cancelled")})
    diffs = defaultdict(list)
    matches = 0
    for pair in by_task.values():
        a, b = pair["full-summary"], pair[candidate]
        # Ordinary Harbor jobs have no stable sample IDs. Compare equal
        # repeat counts by task mean. Campaigns also require matching IDs.
        if not a or Counter(r["sample"] for r in a) != Counter(r["sample"] for r in b):
            continue
        matches += len(a)
        for key in SCORES:
            diffs[key].append(fmean(r[key] for r in b) - fmean(r[key] for r in a))
    group.update(paired_tasks=len(diffs["reward"]), paired_trials_per_arm=matches,
                 unmatched_trials=len(members) - matches * 2,
                 paired={k: intervals(v) for k, v in diffs.items() if v})
    return group


def summarize_replays(root):
    variants = ("full-summary", "multi-tier-without-notes", "multi-tier-frozen-notes")
    groups = defaultdict(list)
    incomplete = 0
    for path in root.glob("*/*/**/agent/snapshots/*.replay.jsonl"):
        try:
            records = [json.loads(line) for line in path.read_text().splitlines()]
            if tuple(r["variant"] for r in records) != variants or len({
                (r["snapshot_id"], r["model"], r["context_window"], r["estimated_tokens_before"])
                for r in records
            }) != 1:
                raise ValueError("incomplete or unpaired replay")
            values = [(r["incremental_usage"]["total_tokens"], r["estimated_tokens_after"],
                       any(e["method"] == "session_memory" for e in r["compactions"])) for r in records]
            suite = "evodev" if "steps" in path.relative_to(root).parts else "swebench-verified"
            groups[suite, records[0]["model"], records[0]["context_window"]].append(values)
        except (KeyError, OSError, ValueError, TypeError):
            incomplete += 1
    results = []
    for (suite, model, window), rows in sorted(groups.items()):
        summary = {}
        for index, variant in enumerate(variants):
            usage, after, hits = zip(*(r[index] for r in rows))
            summary[variant] = dict(mean_billed_tokens=fmean(usage), mean_context_after=fmean(after),
                                    notes_hits=sum(hits))
        results.append(dict(suite=suite, model=model, window=window, snapshots=len(rows), variants=summary))
    return dict(incomplete=incomplete, groups=results)


def collect(root):
    plan_path = root / "plan.json"
    jobs = read(plan_path)["jobs"] if plan_path.is_file() else []
    plan = {job["job"]: job for job in jobs}
    rows, incomplete, seen = [], [], set()
    for path in sorted(root.glob("*/*/result.json")):
        name = path.parent.parent.name
        try:
            if plan and name not in plan:
                raise ValueError("unknown job")
            row = trial_row(path, plan.get(name))
            if row["session_id"] in seen:
                raise ValueError("duplicate session")
            seen.add(row["session_id"])
            rows.append(row)
        except (KeyError, TypeError, ValueError, OSError) as exc:
            incomplete.append(dict(path=str(path.relative_to(root)), reason=str(exc)))
    report = dict(completed=len(rows), incomplete=incomplete, groups=compare(rows),
                  replays=summarize_replays(root))
    if plan:
        report.update(planned=len(plan), pending=len(plan) - len(rows) - len(incomplete))
        status = root / "status.json"
        report["state"] = read(status)["state"] if status.is_file() else "preparing"
        ledger = root / "ledger.jsonl"
        if ledger.is_file():
            with ledger.open() as stream:
                records = [json.loads(line) for line in stream if line.endswith("\n")]
            if records:
                last = records[-1]
                report["budget"] = dict(limit_cny=last["limit"] / 1e6, peak_cny=last["spent"] / 1e6,
                                        reserved_cny=last["reserved"] / 1e6,
                                        requests=sum(r["event"] == "reserve" for r in records))
    return rows, report


def markdown(report):
    lines = ["# PiG 压缩评测", "", f"完成 {report['completed']} 次，异常或缺失指标 {len(report['incomplete'])} 次。"]
    if "planned" in report:
        lines.append(f"计划 {report['planned']} 次，进行中或待运行 {report['pending']} 次。状态为 {report['state']}。")
    if b := report.get("budget"):
        lines.append(f"总限额 ¥{b['limit_cny']:.2f}，已按峰值计入 ¥{b['peak_cny']:.6f}，在途预留 ¥{b['reserved_cny']:.6f}。")
    for g in report["groups"]:
        window = g["window"] or f"原生 {g['context_window']}"
        lines.extend(["", f"## {g['suite']} · {g['model']} · {window} · {g['thinking_level']}", "",
                      "| 策略 | 完成 | 平均奖励 | 全通过 | 末轮通过 | 平均 token | 平均 USD | 会话笔记 USD | 项目记忆 USD | 子代理 USD |",
                      "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"])
        for name, arm in g["arms"].items():
            m = arm["means"]
            lines.append(f"| {name} | {arm['trials']} | {m['reward']:.3f} | {m['perfect']:.3f} | "
                         f"{m['final']:.3f} | {m['total_tokens']:.0f} | {m['total_usd']:.5f} | "
                         f"{m['session_memory_usd']:.5f} | {m['project_memory_usd']:.5f} | {m['subagent_usd']:.5f} |")
        lines.extend(["", f"配对 {g['paired_tasks']} 个任务，每组 {g['paired_trials_per_arm']} 次，未配对 {g['unmatched_trials']} 次。"])
        if scores := g["paired"].get("reward"):
            ci = scores["ci95"]
            uncertainty = f"95% 区间 [{ci[0]:+.3f}, {ci[1]:+.3f}]" if ci else "仅一项任务，无法估计区间"
            lines.append(f"任务等权奖励差（{g['candidate']} 减 full-summary）为 {scores['delta']:+.3f}，{uncertainty}。")
    for group in report.get("replays", {}).get("groups", []):
        lines.extend(["", f"## 固定快照 · {group['suite']} · {group['model']} · {group['window']}",
                      "", f"配对快照 {group['snapshots']} 份。", "",
                      "| 变体 | 平均调用 token | 压缩后估计 token | 笔记命中 |",
                      "| --- | ---: | ---: | ---: |"])
        for name, row in group["variants"].items():
            lines.append(f"| {name} | {row['mean_billed_tokens']:.0f} | "
                         f"{row['mean_context_after']:.0f} | {row['notes_hits']} |")
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("jobs_dir", type=Path)
    args = parser.parse_args()
    root = args.jobs_dir
    print(write_report(root), end="")


def write_report(root):
    rows, report = collect(root)
    (root / "report.json").write_text(json.dumps(report, indent=2) + "\n")
    with (root / "trials.csv").open("w", newline="") as f:
        if rows:
            writer = csv.DictWriter(f, fieldnames=rows[0].keys())
            writer.writeheader()
            writer.writerows(rows)
    text = markdown(report)
    (root / "report.md").write_text(text)
    return text


if __name__ == "__main__":
    main()
