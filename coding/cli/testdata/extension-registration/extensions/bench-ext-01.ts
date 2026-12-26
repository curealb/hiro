// SPDX-License-Identifier: MIT
// Reference registration for the Go factory and standalone fixtures.
export default function (pi: any) {
  let events = 0;
  pi.registerTool({
    name: "bench_tool_01",
    label: "Bench tool 01",
    description: "Return a fixed string.",
    parameters: { type: "object", properties: { value: { type: "string" } }, additionalProperties: false },
    async execute() {
      return { content: [{ type: "text", text: "bench 01 ok" }], details: { events } };
    },
  });
  pi.registerCommand("bench-01", {
    description: "Bench command 01",
    handler: async () => {},
  });
  for (const name of ["session_start", "before_agent_start", "tool_call", "turn_end"]) {
    pi.on(name, async () => {
      events += 1;
    });
  }
}
