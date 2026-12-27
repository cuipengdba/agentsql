export const tracePattern = /^mct_[0-9a-f]{32}$/;

export interface TraceReceipt {
  traceID: string;
  callID?: string;
}

// Display only gateway receipts. Never show an arbitrary details payload or
// derive a trace from an employee, session, token or user-entered SQL.
export function parseTrace(encoded: string | null | undefined): TraceReceipt | undefined {
  if (!encoded) return undefined;
  try {
    const value: unknown = JSON.parse(encoded);
    if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
    const { mcp_trace_id: traceID, mcp_call_id: callID } = value as Record<string, unknown>;
    if (typeof traceID !== "string" || !tracePattern.test(traceID)) return undefined;
    if (callID === undefined) return { traceID };
    if (typeof callID !== "string" || !tracePattern.test(callID)) return undefined;
    return { traceID, callID };
  } catch {
    return undefined;
  }
}
