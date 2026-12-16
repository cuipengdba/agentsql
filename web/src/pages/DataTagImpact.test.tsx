import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { request } from "@/api/client";
import { createImpactReader, type ImpactState, type TagImpact } from "@/api/dataTagImpact";
import { ImpactResult } from "./DataTagImpact";

vi.mock("@/api/client", () => ({ request: vi.fn() }));
vi.mock("@/store/authStore", () => ({ useAuthStore: vi.fn() }));

const http = vi.mocked(request);
const group = {
  policy_id: "orders-visible", agent_id: "agent-a", datasource_id: "source", object_name: "public.orders", policy_revision: 8,
  columns: [
    { column_ordinal: 2, column_name: "account", enrolled_revision: 8, metadata_current: true },
    { column_ordinal: 3, column_name: "phone", enrolled_revision: 7, metadata_current: false },
  ],
};
const report: TagImpact = { tag_key: "contact", display_name: "Customer contact",
  policies: [group, { ...group, policy_id: "orders-review", agent_id: "agent-b" }] };

function fixture() {
  const states: ImpactState[] = [];
  const reader = createImpactReader(state => states.push(state));
  const last = () => states[states.length - 1];
  return { reader, states, last };
}

afterEach(() => {
  vi.useRealTimers();
  vi.resetAllMocks();
});

describe("read-only data tag impact", () => {
  it("groups enrolled and stale columns and expires the local snapshot", async () => {
    vi.useFakeTimers();
    const { reader, last } = fixture();
    http.mockResolvedValue(report);
    await reader.load("contact");
    expect(http).toHaveBeenCalledTimes(1);
    expect(http).toHaveBeenCalledWith(expect.objectContaining({ method: "GET", url: "/data-tags/contact/impact",
      headers: { "Cache-Control": "no-store" } }));
    const markup = renderToStaticMarkup(<ImpactResult state={last()} locale="zh-CN" />);
    for (const text of ["orders-visible", "orders-review", "agent-b", "当前登记", "需重新核对", "登记修订"]) {
      expect(markup).toContain(text);
    }
    expect(renderToStaticMarkup(<ImpactResult state={last()} locale="en-US" />)).toContain("Review needed");
    vi.advanceTimersByTime(60_000);
    expect(last()).toEqual({ status: "expired" });
    expect(http).toHaveBeenCalledTimes(1);
  });

  it("drops late replies, a previous workspace report and a cancelled request", async () => {
    let finish!: (value: TagImpact) => void;
    const { reader, states, last } = fixture();
    http.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }))
      .mockResolvedValueOnce({ ...report, tag_key: "public", policies: [] });
    const pending = reader.load("contact");
    await reader.load("public");
    finish(report);
    await pending;
    expect(http.mock.calls[0][0].signal?.aborted).toBe(true);
    expect(JSON.stringify(last())).not.toContain("orders-visible");
    expect(last().status).toBe("ready");
    http.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    const sameKey = reader.load("public");
    expect(last()).toEqual({ status: "loading" });
    reader.cancel();
    const count = states.length;
    finish({ ...report, tag_key: "public" });
    await sameKey;
    expect(states).toHaveLength(count);
  });

  it("never presents limits, failed or malformed responses as empty results", async () => {
    const { reader, last } = fixture();
    await reader.load("contact/other");
    expect(last().status).toBe("invalid");
    expect(http).not.toHaveBeenCalled();
    http.mockRejectedValueOnce({ response: { status: 422 } })
      .mockRejectedValueOnce({ response: { status: 404 } })
      .mockRejectedValueOnce({ response: { status: 403 } })
      .mockResolvedValueOnce({ ...report, tag_key: "different" })
      .mockResolvedValueOnce({ ...report, policies: [group, group] })
      .mockResolvedValueOnce({ ...report, policies: [{ ...group, policy_revision: 9 }] })
      .mockResolvedValueOnce({ ...report, policies: [{ ...group, columns: Array.from({ length: 257 },
        (_, i) => ({ ...group.columns[0], column_ordinal: i + 1 })) }] });
    for (const status of ["limit", "missing", "failed", "failed", "failed", "failed", "limit"]) {
      await reader.load("contact");
      expect(last()).toEqual({ status });
    }
  });
});
