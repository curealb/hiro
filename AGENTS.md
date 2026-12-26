# Development Rules (hiro - Go / PiG)

These rules apply throughout hiro. Read any more specific `AGENTS.md` on the path to the files you change. Use the [acceptance guide](docs/development/acceptance.md) to select checks and judge results. Keep run reports, temporary workarounds and machine-specific paths out of these rules.

## Learning & Secondary Development Workflow (hiro)

This repository (`hiro`, based on `Pi-in-Go/PiG`) is used to learn coding agent mechanisms by comparing `PiG` (Go) with `../claude-code-source-code/` (Claude Code v2.1.88 TypeScript) and implementing selected mechanisms in Go. Focus on agent internals only (ignore TUI / CLI / frontend unless asked).

For every mechanism topic, follow this order.

1. Ground explanations in real code. Cite exact files and symbols. Quote only the relevant excerpt.
2. Explain how PiG currently implements the mechanism in Go, including any gaps.
3. Explain the corresponding Claude Code implementation and the key design differences.
4. Break the implementation into small milestones before writing code.
5. Implement one step at a time. In guided work, explain each step and wait for the user to confirm they understand before continuing. When the user explicitly requests end-to-end execution, work through the milestones directly and summarize the result.

For a scoped fix, review or documentation task, start from the requested outcome and the affected hiro entry point. Preserve unrelated work, public contracts and existing defaults. Identify any missing reference explicitly and use available code and tests for the claims you can verify.

## Conversational Style

- Keep answers short and concise
- No emojis in commits, issues, PR comments, or code
- No fluff or cheerful filler text
- Technical prose only, be direct
- Use concise, clear, simple language; define unavoidable jargon before using it
- Explain non-trivial designs as: problem, concrete example or short trace, then solution
- When the user asks a question, answer it first before making edits or running implementation commands

## Go Development

- Read target files before making broad changes
- Keep Go code idiomatic, simple, and maintainable. Avoid unnecessary abstractions.

## Agent behavior and trust boundaries

- Trace the failing case from the user's entry point through session configuration, the actual model request, tool dispatch, approval, execution and the visible result. Fix the first broken rule where it is owned. Keep fixture names, fixed task sequences and model-specific test answers out of production paths.
- Equivalent operations share validation, permissions and state across the CLI, Web and tools. Preserve the distinct capabilities of ordinary coding and read-only analysis. Check effective tools after session overrides, resume and delegation. Enforce permissions in the runtime even when the UI, model or a Skill requests an operation.
- Bind authorization to the actual target and final arguments. After a refusal, do not carry out the same change via another tool, shell command or delegate without new authorization. Keep analyzer isolation, Bash isolation and consent to share data with a model separate.
- Distinguish acceptance of a request, progress, completion, cancellation and unknown outcomes. Reconcile uncertain work with the existing call or task before retrying. Check current state before applying a delayed result so it cannot silently overwrite user changes.
- Use stable session, call, member and task IDs to reconcile events with the owning runtime or store. Preserve the distinction between current work, retained in-memory state and durable history. Report actionable errors without exposing credentials or private content.

## Verification, cleanup and commits

- Define the expected effect and prohibited side effects before changing behavior. Verify through the affected entry point and inspect the actual result. A model's reply, a successful tool return or a green process exit alone cannot establish completion.
- For shared Agent behavior, reproduce the reported failure when available. Cover two materially different valid paths and one rejected or unsupported path. Reuse existing coverage. Check that rejection leaves protected state unchanged.
- Verify each completed feature or independent fix as a unit. Group small edits together and skip separate verification and commits for intermediate changes.
- For documentation, copy or comment changes alone, review the diff. Rebuild or restart services only when the task requires it.
- Run the smallest check that covers the changed behavior. Prefer a single existing test, such as `GOTOOLCHAIN=local go test ./path/to/package -run '^TestName$'`. Avoid duplicate tests and repeated runs of passing checks.
- Expand checks only when the user requests it or a specific risk or failure in the changed behavior warrants it. This applies to broader suites, `go vet`, race checks and benchmarks. Report unrelated failures without pursuing them.
- Separate simulated responses, real local execution, browser interaction and live model results. Use isolated fixtures and stay within authorized data, network and cost limits. For sensitive or cross-layer changes, prefer an independent reviewer of the same revision. Report self-review honestly when working alone.
- State the verified scope, observed evidence, failures, skipped checks and remaining uncertainty. Reserve `PASS` for claims supported by evidence. Use `FAIL` for a demonstrated violation and `HUMAN_REVIEW_NEEDED` for missing required evidence. Keep routine reports concise.
- Keep temporary outputs in a task-specific directory. After verification, including failure or cancellation, delete the temporary binaries, build caches, test directories, logs, screenshots and other validation data created for this task. Do not back them up. Preserve shared caches, dependencies, user data, running services and required deliverables.
- Commit only when requested. Group related changes into one commit per completed feature or independent fix. Each push requires separate explicit approval.
