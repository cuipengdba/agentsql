import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { request, requestWithRevision } from "@/api/client";
import type { PolicyView } from "@/api/types";

import { submitPolicyChanges } from "./commit";
import { canEditScope, isScopeFilter, parseScope, previewCASScope, previewScope, scopeError, scopeLabel, scopePolicyError, scopeRoleOptions, scopeTargetError, scopeUpdate } from "./mcpScope";
import type { ScopeRule } from "./mcpScope";
import { ScopePreview } from "./MCPScopeEditor";
import { CASBridgeHelp, MCPScopeHelp, MySQLScopeColumns } from "./MCPScopeHelp";

vi.mock("@/api/client", () => ({ request: vi.fn(), requestWithRevision: vi.fn() }));

const scope = { agentID: "a", datasourceID: "d", dialect: "postgres", level: "readonly" };
const mysql = { ...scope, dialect: "mysql", database: "school" };
const row: PolicyView = {
  id: "p1", agent_id: "a", datasource_id: "d", object_type: "table", action: "allow",
  object_name: "public.orders", revision: 4, created_at: "t0", updated_at: "t1",
};
const rule: ScopeRule = {
  tenant_column: "tenant_code", tenant_value: "ACME", owner_column: "owner_id",
  roles: [{ role_id: "sales", scope: "self" }, { role_id: "east", scope: "fixed", column: "region", value: "EAST" }],
  users: [{ user_id: "staff:alice", value: "E101" }, { user_id: "bob", value: "E102", restrict: true }],
};
const encoded = "mcp_scope_v1:" + JSON.stringify(rule);
const active = { ...row, row_filter: encoded };
const tenant = { column: "tenant_code", value: "ACME" };
const east = { column: "region", value: "EAST" };
const read = vi.mocked(requestWithRevision);
const write = vi.mocked(request);
const revision = '"policy-cDE-r4"';

beforeEach(() => { vi.resetAllMocks(); });

describe("MCP row scope editor", () => {
  it("only suggests local roles when granted both directory and policy access", async () => {
    const viewer = { tenant_id: "local", permissions: ["strategy.manage", "role.manage"] };
    for (const partial of [{ permissions: ["strategy.manage"] }, { permissions: ["role.manage"] }, { tenant_id: "" }]) {
      write.mockResolvedValueOnce({ ...viewer, ...partial });
      expect(await scopeRoleOptions()).toEqual([]);
    }
    expect(write.mock.calls.map(([config]) => config.url)).toEqual(["/auth/me", "/auth/me", "/auth/me"]);
    write.mockResolvedValueOnce(viewer).mockResolvedValueOnce([
      { tenant_id: "local", id: "sales", name: "Sales", permissions: ["role.manage"] },
      { tenant_id: "foreign", id: "other", name: "Other" },
      { tenant_id: "local", id: "bad role", name: "Bad" },
    ]);
    expect(await scopeRoleOptions()).toEqual([{ value: "sales", label: "Sales · sales" }]);
    expect(write).toHaveBeenLastCalledWith({ method: "GET", url: "/roles", params: { tenant_id: "local" } });
  });

  it("projects only a fixed target and a structured rule from an existing grant", () => {
    expect(scopeUpdate(row, scope, rule)).toEqual({
      id: "p1", agent_id: "a", datasource_id: "d", object_type: "table",
      object_name: "public.orders", action: "allow", row_filter: encoded,
    });
    expect(parseScope(encoded)).toEqual(rule);
    expect(canEditScope(active, scope)).toBe(true);
    expect(scopeUpdate(active, scope, { ...rule, roles: [], users: [] })).not.toBeNull();
    for (const change of [{ level: "admin" }, { dialect: "mysql" }, { agentID: "b" }, { datasourceID: "other" }])
      expect(scopeUpdate(active, { ...scope, ...change }, rule)).toBeNull();
    for (const change of [
      { id: ".." }, { object_name: "orders" }, { object_name: "public.*" }, { object_name: "A.orders" },
      { action: "deny" }, { object_type: "column" }, { columns: "id" }, { relation_binding_id: "r" },
      { row_filter: "region = 'WEST'" }, { legacy_unrepresentable: true }, { revision: 0 },
    ]) expect(scopeUpdate({ ...row, ...change }, scope, rule)).toBeNull();
  });

  it.each(["student_pay", "school.student_pay", "a".repeat(64)])("preserves MySQL table grant %s on conditional updates", async object_name => {
    const before = { ...row, object_name };
    expect(canEditScope(before, mysql)).toBe(true);
    expect(canEditScope({ ...before, row_filter: encoded }, mysql)).toBe(true);
    const after = scopeUpdate(before, mysql, rule)!;
    expect(after).toEqual({ id: row.id, agent_id: "a", datasource_id: "d", action: "allow", object_type: "table", object_name, row_filter: encoded });
    read.mockResolvedValueOnce({ data: before, revision });
    write.mockResolvedValueOnce({ ...before, row_filter: encoded, revision: 5 });
    const result = await submitPolicyChanges([{ kind: "update", id: row.id, before, after }], mysql, () => true);
    expect(write).toHaveBeenCalledExactlyOnceWith({ method: "PUT", url: "/policies/p1", data: after,
      headers: { "If-Match": revision }, suppressErrorMessage: true });
    expect(result?.receipts[0].state).toBe("submitted");
    expect(JSON.stringify(result)).not.toMatch(/mcp_scope|ACME|E101/);
  });

  it("explains unavailable MySQL scopes and never rewrites other databases or static filters", () => {
    const grant = { ...row, object_name: "student_pay" };
    for (const object_name of ["", "*", "school.*", "other.student_pay", "school.x.y", ".student_pay", "Student_pay",
      "school.Student_pay", "student-pay", "1student_pay", " student_pay", "a".repeat(65), "`student_pay`"]) {
      expect(scopePolicyError({ ...row, object_name }, mysql)).toContain("按人过滤");
      expect(scopeUpdate({ ...row, object_name }, mysql, rule)).toBeNull();
    }
    for (const blocked of [
      { level: "admin" }, { level: "readwrite" }, { dialect: "tidb" }, { dialect: "mariadb" },
      { database: "School" }, { database: "a".repeat(65) }, { database: "" }, { database: undefined },
    ]) {
      expect(scopeTargetError({ ...mysql, ...blocked })).toBeTruthy();
      expect(scopeUpdate(grant, { ...mysql, ...blocked }, rule)).toBeNull();
    }
    for (const blocked of [
      { row_filter: "region = 'WEST'" }, { row_filter: "mcp_scope_v2:{}" }, { row_filter: encoded.slice(0, -1) },
      { action: "deny" }, { object_type: "column" }, { columns: "id" }, { relation_binding_id: "r1" },
      { agent_id: "other" }, { datasource_id: "other" }, { revision: 0 }, { updated_at: "" }, { legacy_unrepresentable: true },
    ]) {
      expect(scopePolicyError({ ...grant, ...blocked }, mysql)).toBeTruthy();
      expect(scopeUpdate({ ...grant, ...blocked }, mysql, rule)).toBeNull();
    }
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
  });

  it("shows localized MySQL setup steps, permission limits and the actual target error", () => {
    const help = renderToStaticMarkup(<MCPScopeHelp target={mysql} locale="zh-CN" reason={null} canImport={false} pending={false} />);
    expect(help).toContain("列策略须用 database.table");
    expect(help).toContain("批量迁移需要策略、角色和用户管理权限");
    expect(help).toContain("人员委托令牌");
    const reason = scopeTargetError({ ...mysql, level: "admin" });
    const en = renderToStaticMarkup(<MCPScopeHelp target={mysql} locale="en-US" reason={reason} canImport pending={false} />);
    expect(en).toContain("dedicated read-only Agent");
    expect(en).not.toContain("database.table");
    const columns = renderToStaticMarkup(<MySQLScopeColumns locale="en-US" />);
    expect(columns).toContain("VARBINARY");
    expect(columns).toContain("reference access");
    expect(columns).not.toMatch(/PostgreSQL|[\u3400-\u9fff]/);
  });

  it("rejects malformed, duplicate, unknown and oversized mapping values", () => {
    for (const bad of [
      { tenant_column: "a.b" }, { owner_column: "tenant_code" }, { owner_column: "X" }, { tenant_value: "A B" },
      { tenant_value: "X".repeat(65) }, { extra: "ignored" }, { roles: [null] }, { users: null },
      { roles: [{ role_id: "", scope: "self" }] }, { roles: [{ role_id: "a", scope: "other" }] },
      { roles: [{ ...rule.roles[1], column: "tenant_code" }] }, { roles: [{ ...rule.roles[0], value: "invalid" }] },
      { users: [{ ...rule.users[0], restrict: "true" }] }, { users: [{ ...rule.users[0], user_id: "x".repeat(129) }] },
      { users: [{ ...rule.users[0], value: "@" }] }, { users: [{ ...rule.users[0], unexpected: true }] },
      { users: [rule.users[0], { ...rule.users[0], value: "other" }] },
      { users: [rule.users[0], { ...rule.users[0], user_id: "other" }] },
      { roles: [rule.roles[0], rule.roles[0]] },
      { roles: Array.from({ length: 33 }, (_, i) => ({ role_id: String(i), scope: "self" })) },
      { users: Array.from({ length: 129 }, (_, i) => ({ user_id: String(i), value: String(i) })) },
      { users: Array.from({ length: 128 }, (_, i) => ({ user_id: "x".repeat(120) + i, value: String(i) })) },
    ]) expect(parseScope("mcp_scope_v1:" + JSON.stringify({ ...rule, ...bad }))).toBeNull();
    expect(scopeError({ ...rule, roles: [], users: [] })).toBeNull();
  });

  it("redacts unknown or damaged versions rather than offering the SQL editor", () => {
    for (const raw of [
      encoded.replace("v1:", "v2:"), encoded.slice(0, -1), " " + encoded,
      encoded.replace('"restrict":true', '"restrict":false,"restrict":true'),
    ]) {
      expect(isScopeFilter(raw)).toBe(true);
      expect(scopeUpdate({ ...row, row_filter: raw }, scope, rule)).toBeNull();
      expect(scopeLabel(raw, "en-US")).toContain("Unrecognized");
    }
    expect(scopeLabel(encoded, "zh-CN")).toBe("MCP · 2 个角色 · 2 个用户");
    expect(scopeLabel(encoded, "en-US")).toBe("MCP · 2 roles · 2 users");
    expect(scopeLabel(scopeUpdate(row, scope, { ...rule, roles: rule.roles.slice(0, 1), users: rule.users.slice(0, 1) })?.row_filter, "en-US")).toBe("MCP · 1 role · 1 user");
    expect(scopeLabel("region = 'X'", "zh-CN")).toBe("region = 'X'");
  });

  it("matches the holder and collapses equivalent predicates locally, including fixed owner scopes", () => {
    expect(previewScope(rule, "staff:alice", ["sales", "unmapped"])).toEqual({ rows: [tenant, { column: "owner_id", value: "E101" }] });
    expect(previewScope(rule, "guest", ["east"])).toEqual({ rows: [tenant, east] });
    expect(previewScope(rule, "bob", ["east"])).toEqual({ rows: [tenant, east, { column: "owner_id", value: "E102" }] });
    const equivalent: ScopeRule = { ...rule, roles: [...rule.roles,
      { role_id: "alias", scope: "fixed", ...east }, { role_id: "employee", scope: "fixed", column: "owner_id", value: "E101" }] };
    expect(previewScope(equivalent, "bob", ["alias", "east"])).toEqual(previewScope(rule, "bob", ["east"]));
    expect(previewScope(equivalent, "staff:alice", ["employee", "sales"])).toEqual(previewScope(rule, "staff:alice", ["sales"]));
    expect(previewScope(equivalent, "bob", ["employee"])).toHaveProperty("reason");
    expect(previewScope(rule, "staff:alice", ["sales", "east"])).toHaveProperty("reason");
    expect(previewScope(rule, "guest", ["sales"])).toHaveProperty("reason");
    expect(previewScope(rule, "guest", ["unknown"])).toHaveProperty("reason");
    expect(previewScope(rule, "guest", [])).toHaveProperty("reason");
    expect(previewScope(rule, "", ["east"])).toHaveProperty("reason");
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
  });

  it("renders only matched values or an actionable denial, with no SQL or HTTP calls", () => {
    const zh = renderToStaticMarkup(<ScopePreview rule={rule} userID="bob" roles={["east"]} locale="zh-CN" />);
    expect(zh).toContain("需同时满足以下条件");
    expect(zh).toContain("owner_id = E102");
    expect(zh).not.toMatch(/E101|staff:alice|SELECT/);
    const en = renderToStaticMarkup(<ScopePreview rule={rule} userID="bob" roles={["sales", "east"]} locale="en-US" />);
    expect(en).toContain("conflicting scopes");
    expect(en).not.toMatch(/ACME|E101|E102|SELECT/);
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
  });

  it("keeps CAS employee simulation separate from gateway user mappings and sent policy fields", async () => {
    const unmapped = { ...rule, users: [] };
    const employee = "EMP_007";
    expect(previewCASScope(unmapped, employee, ["sales"])).toEqual({ rows: [tenant, { column: "owner_id", value: employee }] });
    expect(previewCASScope(unmapped, employee, ["east"])).toEqual({ rows: [tenant, east] });
    expect(previewCASScope(unmapped, employee, ["sales", "east"])).toHaveProperty("reason");
    expect(previewCASScope(unmapped, employee, ["unmatched"])).toHaveProperty("reason");
    expect(previewCASScope(unmapped, employee, ["invalid role"])).toHaveProperty("reason");
    for (const invalid of ["", "A B", "a@example", "x".repeat(65)])
      expect(previewCASScope(unmapped, invalid, ["sales"])).toHaveProperty("reason");
    expect(previewCASScope(rule, employee, ["sales"])).toHaveProperty("reason");
    expect(previewCASScope(rule, employee, ["east"])).toHaveProperty("reason");
    expect(previewScope(unmapped, employee, ["sales"])).toEqual({ reason: "仅本人模式缺少用户映射，拒绝查询。" });
    expect(previewScope(rule, "staff:alice", ["sales"])).toEqual({ rows: [tenant, { column: "owner_id", value: "E101" }] });
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();

    const after = scopeUpdate(row, scope, unmapped)!;
    expect(parseScope(after.row_filter!)).toEqual(unmapped);
    expect(scopeUpdate({ ...row, object_name: "orders" }, mysql, unmapped)?.row_filter).toBe(after.row_filter);
    read.mockResolvedValueOnce({ data: row, revision });
    write.mockResolvedValueOnce({ ...row, ...after, revision: 5 });
    const saved = await submitPolicyChanges([{ id: row.id, kind: "update", before: row, after }], scope, () => true);
    expect(saved?.receipts[0].state).toEqual("submitted");
    expect(write).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ method: "PUT", data: after, headers: { "If-Match": revision } }));
    expect(JSON.stringify(write.mock.calls)).not.toMatch(/EMP_007|employee_id|cas_bridge|groups/);
  });

  it("explains CAS sign-in, role mapping and the empty users requirement in both languages", () => {
    const zh = renderToStaticMarkup(<CASBridgeHelp locale="zh-CN" />);
    const en = renderToStaticMarkup(<CASBridgeHelp locale="en-US" />);
    expect(zh).toContain("不要转发 CAS 票据");
    expect(zh).toContain("仅由受信后台");
    expect(zh).toContain("用户映射留空");
    for (const page of [zh, en]) expect(page).toMatch(/mcp\.cas_bridge[\s\S]*employee_id/);
    expect(en).toContain("Never paste keys");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
    const incompatible = renderToStaticMarkup(<ScopePreview rule={rule} userID="EMP_007" roles={["sales"]} locale="en-US" simulateCAS />);
    expect(incompatible).toContain("empty user mapping list");
    expect(incompatible).not.toMatch(/E101|EMP_007/);
  });

  it("honors the existing conditional PUT and DELETE contract without exposing mappings in receipts", async () => {
    const after = scopeUpdate(row, scope, rule)!;
    read.mockResolvedValueOnce({ data: row, revision });
    write.mockResolvedValueOnce({ ...active, revision: 5 });
    const result = await submitPolicyChanges([{ kind: "update", id: row.id, before: row, after }], scope, () => true);
    expect(write).toHaveBeenCalledWith({ method: "PUT", url: "/policies/p1", data: after,
      headers: { "If-Match": revision }, suppressErrorMessage: true });
    expect(result?.receipts[0].state).toBe("submitted");
    expect(JSON.stringify(result)).not.toMatch(/mcp_scope|ACME|E101/);
    read.mockResolvedValueOnce({ data: active, revision });
    write.mockResolvedValueOnce({ deleted: true });
    const deleted = await submitPolicyChanges([{ kind: "delete", id: row.id, before: active }], scope, () => true);
    expect(write).toHaveBeenLastCalledWith({ method: "DELETE", url: "/policies/p1",
      headers: { "If-Match": revision }, suppressErrorMessage: true });
    expect(deleted?.receipts[0].state).toBe("submitted");
    expect(JSON.stringify(deleted)).not.toMatch(/mcp_scope|ACME|E101/);
  });

  it("stops on a stale holder mapping before writing", async () => {
    const after = scopeUpdate(active, scope, { ...rule, users: [] })!;
    read.mockResolvedValueOnce({ data: { ...active, row_filter: encoded.replace("E101", "E901") }, revision });
    const result = await submitPolicyChanges([{ kind: "update", id: row.id, before: active, after }], scope, () => true);
    expect(result?.receipts[0].state).toBe("conflict");
    expect(write).not.toHaveBeenCalled();
    expect(JSON.stringify(result)).not.toMatch(/mcp_scope|ACME|E101|E901/);
  });
});
