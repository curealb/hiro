// SPDX-License-Identifier: MIT
// Reference registration for the Go factory and standalone fixtures.
export default function (pi: any) {
  let events = 0;
  pi.registerTool({
    name: "bench_tool_02",
    label: "Bench tool 02",
    description: "Return a fixed string.",
    parameters: { type: "object", properties: { value: { type: "string" } }, additionalProperties: false },
    async execute() {
      return { content: [{ type: "text", text: "bench 02 ok" }], details: { events } };
    },
  });
  pi.registerCommand("bench-02", {
    description: "Bench command 02",
    handler: async () => {},
  });
  for (const name of ["session_start", "before_agent_start", "tool_call", "turn_end"]) {
    pi.on(name, async () => {
      events += 1;
    });
  }
}
