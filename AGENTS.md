# Development Rules (hiro - Go / PiG)

## Learning & Secondary Development Workflow (hiro)

This repository (`hiro`, based on `Pi-in-Go/PiG`) is used to learn coding agent mechanisms by comparing `PiG` (Go) with `../claude-code-source-code/` (Claude Code v2.1.88 TypeScript) and implementing selected mechanisms in Go. Focus on agent internals only (ignore TUI / CLI / frontend unless asked).

For every mechanism topic, follow this order strictly:

1. **Always ground explanations in real code**: cite exact files/symbols; if a file is long, show only the core excerpt.
2. **Explain `PiG` (Go) first**: walk through how `PiG` currently implements the mechanism (or explicitly note what is missing).
3. **Explain Claude Code second**: walk through how `../claude-code-source-code/` implements the same mechanism and highlight the key design differences.
4. **Split implementation into small steps**: before writing code in `PiG`, break the implementation into small, digestible milestones so each step is easy to read and understand.
5. **Implement one step at a time**: the agent writes the code directly, one step per turn/cycle; after finishing a step, pause to explain the changes and wait for the user to confirm they understand before starting the next step.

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

## Verification, cleanup and commits

- Verify each completed feature or independent fix as a unit. Group small edits together and skip separate verification and commits for intermediate changes.
- For documentation, copy or comment changes alone, review the diff. Rebuild or restart services only when the task requires it.
- Run the smallest check that covers the changed behavior. Prefer a single existing test, such as `GOTOOLCHAIN=local go test ./path/to/package -run '^TestName$'`. Avoid duplicate tests and repeated runs of passing checks.
- Expand checks only when the user requests it or a specific risk or failure in the changed behavior warrants it. This applies to broader suites, `go vet`, race checks and benchmarks. Report unrelated failures without pursuing them.
- Keep temporary outputs in a task-specific directory. After verification, including failure or cancellation, delete the temporary binaries, build caches, test directories, logs, screenshots and other validation data created for this task. Do not back them up. Preserve shared caches, dependencies, user data, running services and required deliverables.
- Commit only when requested. Group related changes into one commit per completed feature or independent fix. Each push requires separate explicit approval.
