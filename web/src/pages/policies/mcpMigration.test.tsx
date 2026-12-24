import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { request, requestWithRevision } from "@/api/client";
import type { MigrationResult } from "@/api/policies";
import type { PolicyView } from "@/api/types";

import { MigrationPreview } from "./MCPMigrationDrawer";
import {
  ImportError, canMigrate, casMigrationTemplate, migrationTemplate, parseMappingCSV, parseReceipt,
  previewMigration, readMappingFile, submitMigration,
} from "./mcpMigration";

vi.mock("@/api/client", () => ({ request: vi.fn(), requestWithRevision: vi.fn() }));
const read = vi.mocked(requestWithRevision);
const post = vi.mocked(request);

const policy: PolicyView = {
  id: "p1", agent_id: "a", datasource_id: "d", object_type: "table", action: "allow",
  object_name: "public.orders", revision: 4, created_at: "t0", updated_at: "t1",
};
const etag = '"policy-cDE-r4"';
const draft = { row_filter: "mcp_scope_v1:" + JSON.stringify({
  tenant_column: "tenant_id", tenant_value: "T01", owner_column: "staff_id",
  ...parseMappingCSV(migrationTemplate),
}) };
const digest = "0".repeat(64);
const checked: MigrationResult = {
  ready: true, revision: 4, digest, issues: [],
  checks: { delegation: true, oauth: false, agent: true, datasource: true, columns: true },
  changes: [{ user_id: "alice", before: "UNSCOPED", after: "staff_id=S001" }],
};
const casDraft = { row_filter: "mcp_scope_v1:" + JSON.stringify({
  tenant_column: "tenant_id", tenant_value: "T01", owner_column: "staff_id",
  ...parseMappingCSV(casMigrationTemplate),
}) };
const casChecked: MigrationResult = {
  ...checked,
  checks: { ...checked.checks, delegation: false, cas_bridge: true },
  changes: [{ user_id: "group:sales-team", before: "DENY", after: "staff_id = 'EMPLOYEE_ID'" }],
};
const proof = "1".repeat(64);
const deny = "mcp_scope_v1:" + JSON.stringify({
  tenant_column: "tenant_id", tenant_value: "T01", owner_column: "staff_id", roles: [], users: [],
});

beforeEach(() => vi.resetAllMocks());

describe("MCP migration CSV", () => {
  it("requires all three management permissions", () => {
    const enabled = ["strategy.manage", "role.manage", "user.manage"];
    expect(canMigrate(enabled)).toBe(true);
    for (const grant of enabled) expect(canMigrate(enabled.filter(g => g !== grant))).toBe(false);
  });

  it("keeps all role rows and no local user or employee data in the CAS template", () => {
    const roles = parseMappingCSV(migrationTemplate).roles;
    expect(parseMappingCSV(casMigrationTemplate)).toEqual({ roles, users: [] });
    expect(roles.map(r => r.scope)).toEqual(["self", "fixed"]);
    expect(casMigrationTemplate).not.toMatch(/user,|S001|EMPLOYEE_ID/);
  });

  it("accepts quoted CSV and a BOM, preserving stable IDs and leading zeroes", () => {
    expect(parseMappingCSV("\uFEFF" + migrationTemplate.replace("bob,,,S002,false", '"Bob02",,,"0002",FALSE'))).toEqual({
      roles: [{ role_id: "sales", scope: "self" }, { role_id: "east", scope: "fixed", column: "region", value: "EAST" }],
      users: [{ user_id: "alice", value: "S001", restrict: true }, { user_id: "Bob02", value: "0002", restrict: false }],
    });
  });

  it("rejects the entire draft on errors, including duplicate codes and unsupported fields", () => {
    for (const row of ["user,bob,,,S003,true", "user,bob2,,,S001,true", "role,sales,self,,,",
      "user,x,,,S999,", "user,x,,,=1,true", "user,x,self,,S004,true", "user,A B,,,S001,true",
      "role,new,fixed,bad column,EAST,", "role,new,self,,value,", "role,new,self,,,,",
      "role,new,fixed,region,WHERE X,", 'role,"new,self,,,', "bad,id,,,,"]) {
      try {
        parseMappingCSV(migrationTemplate + row);
        throw new Error("accepted invalid CSV");
      } catch (error) {
        expect(error).toBeInstanceOf(ImportError);
        expect(error).toMatchObject({ line: 6 });
      }
    }
    expect(() => parseMappingCSV(migrationTemplate.replace("type", "type2"))).toThrow();
    expect(() => parseMappingCSV(migrationTemplate.split("\r\n")[0])).toThrow();
    const many = Array.from({ length: 129 }, (_, i) => "user,z" + i + ",,,X" + i + ",true").join("\n");
    expect(() => parseMappingCSV(migrationTemplate + many)).toThrow();
    expect(post).not.toHaveBeenCalled();
  });

  it("checks size and extension before reading, and rejects malformed UTF-8", async () => {
    const arrayBuffer = vi.fn(async () => new Uint8Array([255]).buffer);
    for (const [name, size] of [["x.json", 3], ["x.csv", 65_537], ["x.csv", 0]] as const) {
      await expect(readMappingFile({ name, size, arrayBuffer }, "csv")).rejects.toThrow();
    }
    expect(arrayBuffer).not.toHaveBeenCalled();
    await expect(readMappingFile({ name: "x.csv", size: 1, arrayBuffer }, "csv")).rejects.toThrow();
  });
});

describe("MCP migration review", () => {
  it("applies a gateway-confirmed CAS preview without sending group names or a simulated employee ID", async () => {
    read.mockResolvedValueOnce({ data: policy, revision: etag });
    post.mockResolvedValueOnce(casChecked).mockResolvedValueOnce({ ...casChecked, revision: 5, rollback_filter: deny, rollback_proof: proof });
    const review = await previewMigration(policy, casDraft);
    const receipt = await submitMigration(review);
    expect(receipt?.revision).toEqual(5);
    expect(post.mock.calls.map(([req]) => req.data)).toEqual([
      { ...casDraft, operation: "preview" }, { ...casDraft, operation: "apply", digest },
    ]);
    expect(JSON.stringify(post.mock.calls)).not.toMatch(/cas_bridge|sales-team|EMPLOYEE_ID/);
  });

  it("rejects malformed, mixed or contradictory CAS previews before submit", async () => {
    read.mockResolvedValue({ data: policy, revision: etag });
    for (const patch of [{ cas_bridge: "true" }, { delegation: true }, { oauth: true }]) {
      post.mockResolvedValueOnce({ ...casChecked, checks: { ...casChecked.checks, ...patch } });
      await expect(previewMigration(policy, casDraft)).rejects.toThrow();
    }
    post.mockResolvedValueOnce({ ...casChecked, changes: checked.changes });
    await expect(previewMigration(policy, casDraft)).rejects.toThrow();
    post.mockResolvedValueOnce(casChecked);
    await expect(previewMigration(policy, draft)).rejects.toThrow();
    post.mockResolvedValueOnce({ ...casChecked, ready: false, issues: [{ code: "cas_users_forbidden" }] });
    await expect(submitMigration(await previewMigration(policy, draft))).rejects.toThrow();
    expect(post.mock.calls.every(([r]) => r.data.operation === "preview")).toBe(true);
  });

  it("shows external groups only for a gateway-reported CAS channel, with actionable errors", () => {
    const denied = { ...casChecked, ready: false,
      issues: ["cas_users_forbidden", "cas_role_unmapped", "cas_role_unavailable", "cas_scope_unavailable"].map(code => ({ code })) };
    const zh = renderToStaticMarkup(<MigrationPreview result={denied} dialect="mysql" locale="zh-CN" />);
    const en = renderToStaticMarkup(<MigrationPreview result={denied} dialect="postgres" locale="en-US" />);
    expect(zh).toContain("外部组范围对照");
    expect(zh).toContain("仅含角色行");
    expect(zh).toContain("多个组映射到冲突范围");
    expect(en).toContain("External group scope comparison");
    expect(en).toContain("roles-only CSV");
    expect(en).toContain("trusted application group");
    expect(en).toContain("query.execute");
    expect(en).toContain("dedicated read-only Agent");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
    for (const preview of [zh, en]) {
      expect(preview).toContain("EMPLOYEE_ID");
      expect(preview).toContain("<code>sales-team</code>");
      expect(preview).not.toMatch(/用户 ID|User ID|OAuth|delegation/);
    }
    const local = renderToStaticMarkup(<MigrationPreview result={checked} locale="en-US" dialect="postgres" />);
    expect(local).not.toContain("CAS bridge");
    expect(local).toContain("User ID");
  });
  it.each(["public.orders", "orders"])("checks the ETag and preserves %s through preview, apply and rollback", async object_name => {
    const grant = { ...policy, object_name };
    read.mockResolvedValueOnce({ data: grant, revision: etag });
    post.mockResolvedValueOnce(checked).mockResolvedValueOnce({ ...checked, revision: 5, rollback_filter: deny, rollback_proof: proof });
    const review = await previewMigration(grant, draft);
    expect(post).toHaveBeenCalledTimes(1);
    const receipt = await submitMigration(review);
    expect(receipt).toMatchObject({ policy_id: "p1", object_name, revision: 5, rollback_filter: deny, rollback_proof: proof });
    const updated = { ...grant, ...draft, revision: 5 };
    for (const change of [{ revision: 4 }, { id: "p2" }, { agent_id: "other" }, { datasource_id: "other" },
      { revision: 6 }, { object_name: "another.table" }]) {
      expect(() => parseReceipt(JSON.stringify(receipt), { ...updated, ...change })).toThrow();
    }
    for (const change of [{ rollback_proof: "x" }, { rollback_filter: "staff_id='a'" }]) {
      expect(() => parseReceipt(JSON.stringify({ ...receipt, ...change }), updated)).toThrow();
    }
    const undo = parseReceipt(JSON.stringify({ ...receipt, operation: "apply", extra: true }), updated);
    const nextTag = '"policy-cDE-r5"';
    read.mockResolvedValueOnce({ data: updated, revision: nextTag });
    const nextDigest = "c".repeat(64);
    post.mockResolvedValueOnce({ ...checked, revision: 5, digest: nextDigest }).mockResolvedValueOnce({ ...checked, revision: 6 });
    expect(await submitMigration(await previewMigration(updated, undo))).toBeNull();
    const rollback = { row_filter: deny, rollback_proof: proof };
    expect(read).toHaveBeenCalledTimes(2);
    expect(post.mock.calls.map(([req]) => [req.headers?.["If-Match"], req.data])).toEqual([
      [etag, { operation: "preview", ...draft }], [etag, { operation: "apply", digest, ...draft }],
      [nextTag, { operation: "rollback-preview", ...rollback }], [nextTag, { operation: "rollback", digest: nextDigest, ...rollback }],
    ]);
    for (const [req] of post.mock.calls) expect(req).toMatchObject({
      method: "POST", url: "/policies/p1/mcp-migration", suppressErrorMessage: true,
    });
  });

  it("rejects a missing header, unready or mismatched preview and never auto-retries a conflict", async () => {
    read.mockResolvedValueOnce({ data: policy, revision: "" });
    await expect(previewMigration(policy, draft)).rejects.toThrow();
    expect(post).not.toHaveBeenCalled();
    read.mockResolvedValue({ data: policy, revision: etag });
    for (const patch of [{ digest: "" }, { issues: [{ code: "unknown_role" }] }, { revision: 5 }, { checks: {} }, { changes: [null] }]) {
      post.mockResolvedValueOnce({ ...checked, ...patch });
      await expect(previewMigration(policy, draft)).rejects.toThrow();
    }
    post.mockResolvedValueOnce({ ...checked, ready: false, issues: [{ code: "role_conflict" }] });
    await expect(submitMigration(await previewMigration(policy, draft))).rejects.toThrow();
    expect(post.mock.calls.every(([req]) => req.data.operation === "preview")).toBe(true);
    post.mockResolvedValueOnce(checked).mockRejectedValueOnce(new Error("conflict"));
    await expect(submitMigration(await previewMigration(policy, draft))).rejects.toThrow("conflict");
    expect(post.mock.calls.filter(([req]) => req.data.operation === "apply")).toHaveLength(1);
  });

  it("renders translated readiness checks and scope comparison without exposing the digest or proof", () => {
    const result = { ...checked, ready: false, rollback_proof: proof, issues: [{ code: "role_conflict", id: "alice" }] };
    const zh = renderToStaticMarkup(<MigrationPreview result={result} locale="zh-CN" dialect="postgres" />);
    const en = renderToStaticMarkup(<MigrationPreview result={result} locale="en-US" dialect="postgres" />);
    expect(zh).toContain("角色范围冲突");
    expect(zh).toContain("PostgreSQL 数据源");
    expect(en).toContain("MCP identity");
    for (const page of [zh, en]) {
      expect(page).toContain("staff_id=S001");
      expect(page).not.toContain(proof);
      expect(page).not.toContain(digest);
    }
  });

  it("identifies MySQL readiness failures without PostgreSQL guidance", () => {
    const result = { ...checked, ready: false, checks: { ...checked.checks, columns: false, datasource: false },
      issues: [{ code: "columns_unavailable" }, { code: "datasource_unavailable" }] };
    const zh = renderToStaticMarkup(<MigrationPreview result={result} locale="zh-CN" dialect="mysql" />);
    const en = renderToStaticMarkup(<MigrationPreview result={result} locale="en-US" dialect="mysql" />);
    expect(zh).toContain("MySQL 数据源");
    expect(zh).toContain("过滤列类型");
    expect(en).toContain("MySQL data source");
    expect(en).toContain("filter column types");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
    expect(zh + en).not.toMatch(/PostgreSQL|B2/);
  });
});
