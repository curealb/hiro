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

## Go Development & Verification

- Read target files before making broad changes
- Keep Go code idiomatic, simple, and maintainable; avoid unnecessary abstractions
- Run targeted tests for modified packages after every code change:
  - Example: `GOTOOLCHAIN=local go test ./internal/codingagent/compaction/...`
  - Example: `GOTOOLCHAIN=local go test ./agent/... ./coding/...`
- Run `GOTOOLCHAIN=local go vet ./...` or targeted `go vet` on modified packages to catch static issues
- Never commit or push unless the user asks
