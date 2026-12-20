import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { request, requestWithRevision } from "@/api/client";
import type { PolicyView } from "@/api/types";

import { removePending, removesDenial, submitPolicyChanges } from "./commit";
import type { PolicyChange } from "./commit";
import { SubmissionResult, submissionError } from "./SubmissionResult";

vi.mock("@/api/client", () => ({ request: vi.fn(), requestWithRevision: vi.fn() }));

const scope = { agentID: "a", datasourceID: "d" };
const row = (id: string): PolicyView => ({
  id, agent_id: scope.agentID, datasource_id: scope.datasourceID,
  object_type: "table", object_name: "public." + id, action: "allow",
  revision: 3, created_at: "t0", updated_at: "t1",
});
const revision = (id: string) => ({ data: row(id), revision: '"policy-' + btoa(id) + '-r3"' });
const deletion = (id: string): PolicyChange => ({ kind: "delete", id, before: row(id) });
const creation = (id: string): PolicyChange => ({ kind: "create", id, after: row(id) });
const submit = (...items: PolicyChange[]) => submitPolicyChanges(items, scope, () => true);
const read = vi.mocked(requestWithRevision);
const write = vi.mocked(request);

beforeEach(() => {
  vi.resetAllMocks();
  read.mockResolvedValue(revision("one"));
  write.mockResolvedValue({ deleted: true });
});

describe("serial policy submission", () => {
  it("acknowledges a create, a conditional update and a conditional delete in order", async () => {
    const after = { ...row("one"), action: "deny" };
    read.mockResolvedValueOnce(revision("one")).mockResolvedValueOnce(revision("two"));
    write.mockResolvedValueOnce(row("new")).mockResolvedValueOnce({ ...after, revision: 4 });
    const result = await submit(creation("new"), { kind: "update", id: "one", before: row("one"), after }, deletion("two"));
    expect(result?.receipts.map(item => item.state)).toEqual(["submitted", "submitted", "submitted"]);
    expect(result?.pending).toEqual([]);
    expect(write.mock.calls.map(([request]) => request.method)).toEqual(["POST", "PUT", "DELETE"]);
    expect(write).toHaveBeenNthCalledWith(2, expect.objectContaining({ headers: { "If-Match": revision("one").revision } }));
    expect(write).toHaveBeenNthCalledWith(3, expect.objectContaining({ headers: { "If-Match": revision("two").revision } }));
    expect(read).toHaveBeenCalledTimes(2);
    expect(submissionError(result!.receipts, "zh-CN")).toBeNull();
  });

  it("stops before a changed policy and leaves only unstarted items for manual review", async () => {
    read.mockResolvedValueOnce(revision("one")).mockResolvedValueOnce({ ...revision("two"), data: { ...row("two"), revision: 4 } });
    const result = await submit(deletion("one"), deletion("two"), deletion("three"), creation("four"));
    expect(result?.receipts.map(item => item.state)).toEqual(["submitted", "conflict", "unstarted", "unstarted"]);
    expect(result?.pending).toEqual([deletion("three"), creation("four")]);
    expect(removePending(result!.pending, "three")).toEqual([creation("four")]);
    expect(read).toHaveBeenCalledTimes(2);
    expect(write).toHaveBeenCalledTimes(1);
    expect(submissionError(result!.receipts, "zh-CN")).toContain("提交在第 2 项停止，已成功 1 项：策略已变化");
  });

  it.each([
    [412, "conflict"], [404, "conflict"], [409, "conflict"], [428, "rejected"],
    [403, "rejected"], [422, "rejected"], [502, "unknown"], [504, "unknown"],
  ] as const)("classifies HTTP %d and never retries", async (status, state) => {
    write.mockRejectedValueOnce({ response: { status, data: { msg: "private diagnostics" } } });
    const result = await submit(deletion("one"), deletion("two"));
    expect(result?.receipts[0]).toMatchObject({ state, status });
    expect(result?.pending).toEqual([deletion("two")]);
    expect(JSON.stringify(result)).not.toContain("private diagnostics");
    expect(read).toHaveBeenCalledTimes(1);
    expect(write).toHaveBeenCalledTimes(1);
  });

  it("stops serial deletion before using a response tag from a different policy", async () => {
    read.mockResolvedValueOnce(revision("one")).mockResolvedValueOnce({ ...revision("two"), revision: revision("one").revision });
    const result = await submit(deletion("one"), deletion("two"), deletion("three"));
    expect(result?.receipts.map(item => item.state)).toEqual(["submitted", "blocked", "unstarted"]);
    expect(result?.pending).toEqual([deletion("three")]);
    expect(read).toHaveBeenCalledTimes(2);
    expect(write).toHaveBeenCalledTimes(1);
    expect(submissionError(result!.receipts, "zh-CN")).toContain("ETag");
  });

  it("distinguishes a failed version read from a lost write acknowledgement", async () => {
    const failure = new Error("timeout");
    read.mockRejectedValueOnce(failure);
    expect((await submit(deletion("one")))?.receipts[0].state).toBe("blocked");
    expect(write).not.toHaveBeenCalled();
    write.mockRejectedValueOnce(failure);
    const result = await submit(creation("new"), deletion("one"));
    expect(result?.receipts[0].state).toBe("unknown");
    expect(result?.pending).toEqual([deletion("one")]);
    expect(write).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenCalledTimes(1);
  });

  it("never treats an invalid acknowledgement as success or resubmits it", async () => {
    write.mockResolvedValueOnce({ deleted: false }).mockResolvedValueOnce(row("wrong"));
    expect((await submit(deletion("one")))?.receipts[0].state).toBe("unknown");
    expect((await submit(creation("new")))?.receipts[0].state).toBe("unknown");
    expect(write).toHaveBeenCalledTimes(2);
  });

  it("fails before writing for a weak revision, a protected grant or a scope mismatch", async () => {
    const bound = { ...row("one"), relation_binding_id: "binding" };
    read.mockResolvedValueOnce({ data: row("one"), revision: 'W/"weak"' })
      .mockResolvedValueOnce({ data: bound, revision: revision("one").revision });
    expect((await submit(deletion("one")))?.receipts[0].state).toBe("blocked");
    expect((await submit({ kind: "update", id: "one", before: bound, after: row("one") }))?.receipts[0].state).toBe("blocked");
    const foreign = { ...row("one"), agent_id: "other" };
    expect((await submit({ kind: "create", id: "one", after: foreign }))?.receipts[0].state).toBe("blocked");
    expect(read).toHaveBeenCalledTimes(2);
    expect(write).not.toHaveBeenCalled();
  });

  it("discards stale reads and stops a serial submission after leaving its scope", async () => {
    let active = true;
    read.mockImplementationOnce(async () => { active = false; return revision("one"); });
    const items = [deletion("one"), deletion("two")];
    expect(await submitPolicyChanges(items, scope, () => active)).toBeNull();
    expect(write).not.toHaveBeenCalled();
    active = true;
    write.mockImplementationOnce(async () => { active = false; return { deleted: true }; });
    expect(await submitPolicyChanges(items, scope, () => active)).toBeNull();
    expect(write).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenCalledTimes(2);
  });

  it("flags deletion, replacement and movement of a deny rule", () => {
    const before = { ...row("one"), action: "deny" };
    expect(removesDenial({ kind: "delete", id: "one", before })).toBe(true);
    expect(removesDenial({ kind: "update", id: "one", before, after: row("one") })).toBe(true);
    expect(removesDenial({ kind: "update", id: "one", before, after: { ...before, object_name: "public.other" } })).toBe(true);
    expect(removesDenial(deletion("one"))).toBe(false);
    expect(removesDenial(creation("one"))).toBe(false);
  });

  it("renders localized receipts without retaining filters, credentials or retry actions", async () => {
    const after = { ...row("new"), row_filter: "internal predicate" };
    write.mockRejectedValueOnce(new Error("internal diagnostics"));
    const result = await submit({ kind: "create", id: "new", after }, deletion("one"));
    const render = (locale: "zh-CN" | "en-US") => renderToStaticMarkup(
      <SubmissionResult receipts={result!.receipts} locale={locale} refresh={() => undefined} loading={false} disabled={false} />,
    );
    expect(render("zh-CN")).toContain("结果未知");
    const html = render("en-US");
    expect(html).toContain("Outcome unknown");
    expect(html).toContain("Not attempted");
    expect(html).toContain("Refresh policies");
    expect(html).toContain("public.new");
    expect(html).not.toContain("internal predicate");
    expect(html).not.toContain("internal diagnostics");
    expect(html).not.toContain("Retry");
    expect(submissionError(result!.receipts, "en-US")).toContain("The write may have taken effect");
  });
});
