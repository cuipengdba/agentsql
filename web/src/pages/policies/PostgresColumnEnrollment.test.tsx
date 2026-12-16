import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { request, requestWithRevision } from "@/api/client";
import type { PolicyView } from "@/api/types";

import { PostgresEnrollmentReview } from "./PostgresColumnEnrollment";
import { enrollmentColumns, enrollPostgresColumns } from "./postgresEnrollment";

vi.mock("@/api/client", () => ({ request: vi.fn(), requestWithRevision: vi.fn() }));

const read = vi.mocked(requestWithRevision);
const write = vi.mocked(request);
const scope = { agentID: "sales", datasourceID: "warehouse", dialect: "postgres" };
const row: PolicyView = {
  id: "p1", agent_id: scope.agentID, datasource_id: scope.datasourceID,
  object_type: "column", object_name: "public.orders", action: "allow", columns: "id,net_amount",
  revision: 7, created_at: "t0", updated_at: "t1", column_permissions: [],
};
const grants = ["id", "net_amount"].flatMap((column_name, index) =>
  (["output", "reference"] as const).map((usage) => ({ column_name, usage, column_ordinal: index + 1 })));
const saved: PolicyView = { ...row, column_permissions: grants, relation_binding_id: "r1", updated_at: "t2", revision: 8 };
const etag = '"policy-cDE-r7"';
const enroll = (candidate = row) => enrollPostgresColumns(candidate, scope, () => true);

describe("PostgreSQL column enrollment", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    read.mockResolvedValue({ data: row, revision: etag });
    write.mockResolvedValue(saved);
  });

  it("renders the exact policy, scope and both usages without a SQL editor", () => {
    const zh = renderToStaticMarkup(<PostgresEnrollmentReview policy={row} scope={scope} locale="zh-CN" />);
    const en = renderToStaticMarkup(<PostgresEnrollmentReview policy={row} scope={scope} locale="en-US" />);
    for (const html of [zh, en]) {
      for (const item of ["public.orders", "id, net_amount", "sales", "warehouse", "p1", ">7<"]) {
        expect(html).toContain(item);
      }
      expect(html).not.toMatch(/<input|<textarea|SELECT /);
    }
    expect(zh).toContain("每列同时登记输出和引用权限");
    expect(en).toContain("both output and reference access");
    expect(en).not.toContain("策略修订");
  });

  it("rechecks on confirmation and sends the same strong ETag and a fixed projection once", async () => {
    expect(await enroll()).toBe("enrolled");
    expect(read).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ method: "GET", url: "/policies/p1" }));
    expect(write).toHaveBeenCalledExactlyOnceWith({
      method: "POST", url: "/policies/p1/bind-postgres", headers: { "If-Match": etag },
      data: { sql: 'SELECT "id", "net_amount" FROM "public"."orders"' }, suppressErrorMessage: true,
    });
  });

  it("accepts up to 128 distinct columns and PostgreSQL names up to 63 ASCII bytes", () => {
    const names = Array.from({ length: 128 }, (_, index) => "_col" + index);
    const candidate = { ...row, object_name: "app." + "x".repeat(63), columns: names.join(",") };
    expect(enrollmentColumns(candidate, scope)).toEqual(names);
    expect(enrollmentColumns({ ...candidate, columns: candidate.columns + ",too_many" }, scope)).toBeNull();
  });

  it("rejects malformed, ambiguous and truncated identifiers before a read", async () => {
    for (const object_name of ["orders", "app.*", "a.b.c", "app.t ", "a.1", "APP.t", "app..", "a." + "x".repeat(64),
      "a.b\n", "app.t; SELECT 1", 'app."orders"', "app.t--", "a.t/*x*/"]) {
      expect(await enroll({ ...row, object_name })).toBe("ineligible");
    }
    for (const columns of [undefined, null, "", "a,A", "*", "id,", ",id", "id,id", "id, id", "id,net_amount\n",
      "id AS a", "id--", "lower(id)", "1", "x".repeat(64), "id; SELECT 1", 'id,"name"', "id\x00", "a.b"]) {
      expect(await enroll({ ...row, columns })).toBe("ineligible");
    }
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
  });

  it("allows only an unbound, unfiltered, versioned column allow in the selected PostgreSQL scope", async () => {
    for (const change of [{ agentID: "other" }, { datasourceID: "other" }, { dialect: "mysql" }, { dialect: undefined }]) {
      expect(await enrollPostgresColumns(row, { ...scope, ...change }, () => true)).toBe("ineligible");
    }
    for (const change of [{ action: "deny" }, { object_type: "table" }, { legacy_unrepresentable: true },
      { relation_binding_id: "bound" }, { column_permissions: grants }, { row_filter: "" }, { row_filter: "id=1" },
      { revision: undefined }, { revision: 0 }, { revision: Number.MAX_SAFE_INTEGER + 1 }, { created_at: "" }]) {
      expect(await enroll({ ...row, ...change })).toBe("ineligible");
    }
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
  });

  it("does not overwrite newer, rebound or recreated policies between review and submit", async () => {
    for (const change of [{ revision: 8 }, { created_at: "new" }, { object_name: "app.other" },
      { columns: "other" }, { datasource_id: "other" }, { agent_id: "other" }, { action: "deny" },
      { relation_binding_id: "bound" }, { column_permissions: grants }, { legacy_unrepresentable: true }]) {
      read.mockResolvedValueOnce({ data: { ...row, ...change }, revision: etag });
      expect(["conflict", "readFailed"]).toContain(await enroll());
    }
    for (const revision of ["", "r7", 'W/"p1-r7"', '"policy-cDE-r8"']) {
      read.mockResolvedValueOnce({ data: row, revision });
      expect(["readFailed", "badVersion"]).toContain(await enroll());
    }
    expect(write).not.toHaveBeenCalled();
  });

  it("stops when the scope closes before dispatch or while verifying", async () => {
    const active = vi.fn().mockReturnValueOnce(true).mockReturnValue(false);
    expect(await enrollPostgresColumns(row, scope, () => false)).toBeNull();
    expect(await enrollPostgresColumns(row, scope, active)).toBeNull();
    expect(read).toHaveBeenCalledTimes(1);
    expect(write).not.toHaveBeenCalled();
  });

  it("does not initiate a write on a failed read", async () => {
    read.mockRejectedValueOnce(new Error("unavailable"));
    expect(await enroll()).toBe("readFailed");
    read.mockRejectedValueOnce({ response: { status: 403 } });
    expect(await enroll()).toBe("denied");
    expect(write).not.toHaveBeenCalled();
  });

  it.each([[412, "conflict"], [404, "conflict"], [428, "badVersion"], [409, "catalog"],
    [403, "denied"], [422, "rejected"], [500, "unknown"], [undefined, "unknown"]])(
    "does not replay an enrollment after HTTP %s or a lost acknowledgement", async (status, result) => {
      write.mockRejectedValueOnce({ response: { status } });
      expect(await enroll()).toBe(result);
      expect(read).toHaveBeenCalledTimes(1);
      expect(write).toHaveBeenCalledTimes(1);
    });

  it("requires the next revision and exactly both grants on every column in the receipt", async () => {
    for (const change of [{ id: "different" }, { revision: 7 }, { revision: 9 }, { relation_binding_id: undefined },
      { columns: "id" }, { column_permissions: grants.slice(1) },
      { column_permissions: [...grants.slice(0, 3), grants[2]] },
      { column_permissions: grants.map((item) => ({ ...item, column_ordinal: 1 })) }]) {
      write.mockResolvedValueOnce({ ...saved, ...change });
      expect(await enroll()).toBe("unknown");
    }
  });
});
