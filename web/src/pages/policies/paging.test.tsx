import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { listAgents } from "@/api/agents";
import { request } from "@/api/client";
import { listDatasources } from "@/api/datasources";
import { listPolicies } from "@/api/policies";
import type { PageResp, PolicyView, ResourcePageQuery } from "@/api/types";

import { checkPolicyScope, createPager } from "./paging";
import type { PageState } from "./paging";
import { PageControls, PageError } from "./ResourcePicker";

vi.mock("@/api/client", () => ({ request: vi.fn() }));

type Item = { id: string };
const requestMock = vi.mocked(request);
const scope = { agentID: "a", datasourceID: "d" };
const params = { agent_id: scope.agentID, datasource_id: scope.datasourceID };
const page = (number: number, total: number): PageResp<Item> => ({
  page: number, page_size: 100, total,
  list: Array.from({ length: Math.max(0, Math.min(100, total - (number - 1) * 100)) },
    (_, i) => ({ id: String((number - 1) * 100 + i + 1) })),
});
const policy: PolicyView = { ...params, id: "p", revision: 1, object_type: "table", action: "allow",
  object_name: "analytics.events", created_at: "t1", updated_at: "t2" };

function capture(fetchPage: (query: ResourcePageQuery, signal: AbortSignal) => Promise<PageResp<Item>>) {
  const states: PageState<Item>[] = [];
  const pager = createPager(fetchPage, state => states.push(state));
  return { pager, states, last: () => states[states.length - 1] };
}

afterEach(() => {
  vi.useRealTimers();
  vi.resetAllMocks();
});

describe("permission inventory pages", () => {
  it.each(["agents", "datasources", "policies"] as const)("reaches item 101 in %s and searches only one requested page", async resource => {
    const { pager, last } = capture((query, signal) => {
      if (resource === "policies") return listPolicies({ ...query, ...params }, signal);
      return resource === "agents" ? listAgents(query, signal) : listDatasources(query, signal);
    });
    requestMock.mockResolvedValueOnce(page(1, 101)).mockResolvedValueOnce(page(2, 101))
      .mockResolvedValueOnce({ ...page(1, 1), list: [{ id: "101" }] });
    await pager.refresh();
    expect(requestMock).toHaveBeenCalledTimes(1);
    expect(last().data?.total).toBe(101);
    await pager.goTo(2);
    expect(last().data?.list).toEqual([{ id: "101" }]);
    await pager.search(" 101 ", true);
    expect(last().data?.total).toBe(1);
    const extra = resource === "policies" ? params : {};
    expect(requestMock.mock.calls.map(([call]) => [call.url, call.params])).toEqual([
      ["/" + resource, { ...extra, page: 1, page_size: 100 }],
      ["/" + resource, { ...extra, page: 2, page_size: 100 }],
      ["/" + resource, { ...extra, page: 1, page_size: 100, q: "101" }],
    ]);
  });

  it("preserves the search on paging and refresh, then clears it without walking all results", async () => {
    const read = vi.fn(async ({ page: number = 1 }: ResourcePageQuery) => page(number, 500_000));
    const { pager } = capture(read);
    await pager.search("sales_%", true);
    await pager.goTo(4321);
    await pager.refresh();
    await pager.search("   ");
    expect(read.mock.calls.map(([query]) => query)).toEqual([
      { page: 1, page_size: 100, q: "sales_%" },
      { page: 4321, page_size: 100, q: "sales_%" },
      { page: 4321, page_size: 100, q: "sales_%" },
      { page: 1, page_size: 100 },
    ]);
  });

  it("abandons superseded pages before debounce, even if transport ignores cancellation", async () => {
    vi.useFakeTimers();
    let release!: (value: PageResp<Item>) => void;
    const read = vi.fn((_query: ResourcePageQuery, _signal: AbortSignal) => Promise.resolve(page(1, 1)));
    read.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    const { pager, last, states } = capture(read);
    const initial = pager.refresh();
    void pager.search("sal");
    void pager.search("sales");
    expect(read.mock.calls[0][1].aborted).toBe(true);
    release(page(1, 100));
    await initial;
    expect(last()).toEqual({ text: "sales", status: "loading" });
    await vi.advanceTimersByTimeAsync(300);
    expect(read).toHaveBeenCalledTimes(2);
    expect(states.filter(state => state.status === "ready")).toHaveLength(1);
    expect(last().data?.total).toBe(1);
    void pager.search("abandoned");
    pager.cancel();
    await vi.runAllTimersAsync();
    expect(read).toHaveBeenCalledTimes(2);
  });

  it("ignores late errors after a new page, and responses from a previous scope", async () => {
    let reject!: (error: Error) => void;
    let finish!: (value: PageResp<Item>) => void;
    const read = vi.fn(async () => page(2, 101));
    read.mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail; }));
    const { pager, last, states } = capture(read);
    const first = pager.refresh();
    await pager.goTo(2);
    reject(new Error("stale request"));
    await first;
    expect(last().data?.page).toBe(2);
    read.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    const pending = pager.refresh();
    pager.cancel();
    const count = states.length;
    finish(page(2, 101));
    await pending;
    expect(states).toHaveLength(count);
    expect(() => checkPolicyScope({ ...page(1, 1), list: [{ ...policy, agent_id: "other" }] }, scope)).toThrow();
    expect(() => checkPolicyScope({ ...page(1, 1), list: [{ ...policy, datasource_id: "other" }] }, scope)).toThrow();
    expect(checkPolicyScope({ ...page(1, 1), list: [policy] }, scope).total).toBe(1);
  });

  it("blocks overlong Unicode searches before sending a request and keeps errors distinct from empty", async () => {
    const read = vi.fn(async () => page(1, 0));
    const { pager, last } = capture(read);
    await pager.search("🧭".repeat(129), true);
    expect(read).not.toHaveBeenCalled();
    expect(last().status).toBe("tooLong");
    expect(last().data).toBeUndefined();
    const error = renderToStaticMarkup(<PageError resource={{ ...pager, state: last() }} disabled={false} failure="failed" />);
    expect(error).toContain("128");
    read.mockRejectedValueOnce(new Error("unavailable"));
    await pager.search("🧭".repeat(128), true);
    expect(last().status).toBe("failed");
    expect(last().data).toBeUndefined();
    expect(renderToStaticMarkup(<PageControls resource={{ ...pager, state: last() }} disabled={false} />)).toBe("");
    await pager.refresh();
    expect(last().status).toBe("ready");
    expect(last().data?.total).toBe(0);
  });

  it("fails closed on truncated, oversized, duplicated and malformed responses", async () => {
    for (const invalid of [
      page(2, 101), { ...page(1, 100), total: -1 }, { ...page(1, 1), page_size: 101 },
      { ...page(1, 2), list: [] }, { ...page(1, 0), list: null },
      { ...page(1, 2), list: [{ id: "x" }, { id: "x" }] },
      { ...page(1, 0), total: Number.MAX_SAFE_INTEGER + 1 },
    ]) {
      const { pager, last } = capture(async () => invalid as PageResp<Item>);
      await pager.refresh();
      expect(last().status).toBe("failed");
      expect(last().data).toBeUndefined();
    }
  });

  it("returns to the last remaining page once after a deletion and stops on further drift", async () => {
    const read = vi.fn(async ({ page: number = 1 }: ResourcePageQuery) => page(number, 100));
    const { pager, last } = capture(read);
    await pager.goTo(2);
    expect(read.mock.calls.map(([query]) => query.page)).toEqual([2, 1]);
    expect(last().data?.list).toHaveLength(100);
    read.mockResolvedValueOnce(page(3, 200));
    await pager.goTo(3);
    expect(read.mock.calls.map(([query]) => query.page)).toEqual([2, 1, 3, 2]);
    expect(last().status).toBe("failed");
  });
});
