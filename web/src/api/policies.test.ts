import { beforeEach, describe, expect, it, vi } from "vitest";

import { request, requestWithRevision } from "./client";
import { confirmedPolicyRevision, deletePolicy, updatePolicy } from "./policies";
import type { PolicyView } from "./types";

vi.mock("./client", () => ({ request: vi.fn(), requestWithRevision: vi.fn() }));

const before: PolicyView = {
  id: "p1", agent_id: "agent1", datasource_id: "db1", object_type: "table",
  object_name: "app.orders", action: "allow", revision: 7, created_at: "t0", updated_at: "t1",
};
const etag = '"policy-cDE-r7"';

describe("serial policy writes", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(requestWithRevision).mockResolvedValue({ data: before, revision: etag });
  });

  it("sends the original strong ETag unchanged on delete and edit", async () => {
    await deletePolicy(before.id, await confirmedPolicyRevision(before, false));
    const input = { ...before, action: "deny" };
    await updatePolicy(before.id, input, await confirmedPolicyRevision(before, true));
    expect(requestWithRevision).toHaveBeenCalledWith(expect.objectContaining({ method: "GET", url: "/policies/p1" }));
    const common = { url: "/policies/p1", headers: { "If-Match": etag } };
    expect(request).toHaveBeenNthCalledWith(1, expect.objectContaining({ ...common, method: "DELETE" }));
    expect(request).toHaveBeenNthCalledWith(2, expect.objectContaining({ ...common, method: "PUT", data: input }));
  });

  it.each([{ revision: 8 }, { id: "p2" }, { agent_id: "a2" }, { datasource_id: "d2" },
    { created_at: "recreated" }, { object_name: "app.other" }, { action: "deny" }, { row_filter: "id=1" }])(
    "rejects changes to the preview: %o", async (change) => {
      vi.mocked(requestWithRevision).mockResolvedValue({ data: { ...before, ...change }, revision: etag });
      await expect(confirmedPolicyRevision(before, false)).rejects.toThrow("策略已变化");
      expect(request).not.toHaveBeenCalled();
    },
  );

  it.each(['"policy-cDE-r8"', '"policy-cDI-r7"', '"policy-cDE-r07"', '"policy-cDE=-r7"', '"opaque"'])(
    "blocks an ETag inconsistent with the reviewed policy: %s", async revision => {
      vi.mocked(requestWithRevision).mockResolvedValue({ data: before, revision });
      await expect(confirmedPolicyRevision(before, false)).rejects.toThrow("无法核对策略版本");
      await expect(confirmedPolicyRevision(before, true)).rejects.toThrow("无法核对策略版本");
      expect(request).not.toHaveBeenCalled();
    },
  );

  it("compares structured grants even if the displayed fields have not changed", async () => {
    const grant = { column_ordinal: 1, column_name: "id", usage: "output" as const };
    const bound = { ...before, column_permissions: [grant] };
    const data = { ...bound, column_permissions: [{ ...grant, usage: "reference" as const }] };
    vi.mocked(requestWithRevision).mockResolvedValue({ data, revision: etag });
    await expect(confirmedPolicyRevision(bound, false)).rejects.toThrow("策略已变化");
    expect(request).not.toHaveBeenCalled();
  });

  it("does not replace an absent preview revision with the latest one", async () => {
    await expect(confirmedPolicyRevision({ ...before, revision: undefined }, false)).rejects.toThrow("缺少策略版本");
    expect(requestWithRevision).not.toHaveBeenCalled();
  });

  it("blocks a lossy edit of structured column grants", async () => {
    const bound = { ...before, relation_binding_id: "bound" };
    vi.mocked(requestWithRevision).mockResolvedValue({ data: bound, revision: etag });
    await expect(confirmedPolicyRevision(bound, true)).rejects.toThrow("结构化列授权");
    await expect(confirmedPolicyRevision(bound, false)).resolves.toBe(etag);
  });

  it("propagates conflicts without refreshing and retrying a deletion", async () => {
    const failure = { response: { status: 412 } };
    vi.mocked(request).mockRejectedValue(failure);
    await expect(deletePolicy(before.id, etag)).rejects.toBe(failure);
    expect(request).toHaveBeenCalledTimes(1);
    expect(requestWithRevision).not.toHaveBeenCalled();
  });
});
