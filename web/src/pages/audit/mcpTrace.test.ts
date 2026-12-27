import { describe, expect, it } from "vitest";

import { parseTrace, tracePattern } from "./mcpTrace";

describe("MCP audit receipts", () => {
  const traceID = "mct_" + "a".repeat(32);
  const callID = "mct_" + "b".repeat(32);

  it("reads issue and query receipts without forwarding adjacent details", () => {
    expect(parseTrace(JSON.stringify({ mcp_trace_id: traceID }))).toEqual({ traceID });
    expect(parseTrace(JSON.stringify({ mcp_trace_id: traceID, mcp_call_id: callID, message: "private" })))
      .toEqual({ traceID, callID });
  });

  it("ignores old and malformed receipts", () => {
    for (const item of [undefined, null, "", "{}", "bad", "null", "[]", JSON.stringify({ mcp_call_id: callID })]) {
      expect(parseTrace(item)).toBeUndefined();
    }
    for (const invalid of ["", traceID + "c", traceID + "\n", traceID.slice(2), "Bearer private", traceID.toUpperCase()]) {
      expect(tracePattern.test(invalid)).toBe(false);
      expect(parseTrace(JSON.stringify({ mcp_trace_id: invalid }))).toBeUndefined();
      expect(parseTrace(JSON.stringify({ mcp_trace_id: traceID, mcp_call_id: invalid }))).toBeUndefined();
    }
  });
});
