# Session runtime reliability

## Read first

- `../docs/project/CONTEXT.md`
- `../.upstream/current/packages/coding-agent/src/core/agent-session.ts`
- `../.upstream/current/packages/coding-agent/src/core/model-runtime.ts`
- `../docs/typescript-to-go-porting.md`

## Contract

One Session owns one Model Runtime. TUI, print, JSON, and RPC use that runtime. Session replacement cancels and drains prior work. Persistence, paging, compaction, and reconciliation preserve order and identity.

## Failure modes

| Failure | Detection | Required result |
|---|---|---|
| A mode uses a different model path | Run one request in every mode | Match request, events, and result |
| Session replacement leaks prior work | Replace an active Session | Cancel and drain the prior runtime |
| Paging loses or duplicates an append | Append during page transfer | Deliver each entry once, in order |
| Resume scans or copies full history on input | Measure editor and command paths on a large Session | Keep work bounded |
| Compaction races with queued input | Queue input during compaction | Preserve Pi ordering |
| Poisoned history breaks a later turn | Load aborted, errored, empty, and orphaned entries | Recover or fail at the owning boundary |
| Shutdown leaves work or files open | Cancel during provider, tool, and extension activity | Drain owned work and close resources |

## Evidence

Follow the verification and cleanup rules in [the root AGENTS.md](../AGENTS.md). Select the smallest case for the affected state transition or ordering guarantee. Prefer isolated tests for parsers, paging and reconciliation. Exercise the affected mode for runtime ownership, replacement, compaction or resume. Use large Sessions and performance measurements only for relevant scale or performance questions.
