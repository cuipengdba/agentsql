import { currentPrincipal, listRoles } from "@/api/governance";
import type { PolicyInput, PolicyView } from "@/api/types";
import type { AppLocale } from "@/i18n/locale";

export type ScopeRole = { role_id: string } & (
  { scope: "self" } | { scope: "fixed"; column: string; value: string }
);
export type ScopeUser = { user_id: string; value: string; restrict?: boolean };
export interface ScopeRule {
  tenant_column: string;
  tenant_value: string;
  owner_column: string;
  roles: ScopeRole[];
  users: ScopeUser[];
}
export type ScopeTarget = { agentID: string; datasourceID: string; dialect?: string; level?: string };

const prefix = "mcp_scope_v1:";
const maxBytes = 16_384;
const id = /^[A-Za-z0-9._:@-]{1,128}$/;
const code = /^[A-Za-z0-9_-]{1,64}$/;
const simpleName = /^[a-z_][a-z0-9_]{0,62}$/;
const bytes = (value: string) => new TextEncoder().encode(value).byteLength;

export function isScopeFilter(value?: string | null): boolean {
  // Unknown revisions and malformed entries must never fall back to the SQL text editor.
  return typeof value === "string" && /^mcp_scope_/i.test(value.trimStart());
}

// Do not request the role directory unless the signed-in administrator already
// has access. Never use the rule's business tenant value as a directory ID.
export async function scopeRoleOptions() {
  const viewer = await currentPrincipal();
  if (!viewer.tenant_id || !viewer.permissions.includes("role.manage") || !viewer.permissions.includes("strategy.manage")) return [];
  const roles = await listRoles(viewer.tenant_id);
  return roles.filter(role => role.tenant_id === viewer.tenant_id && typeof role.id === "string" && id.test(role.id))
    .map(role => ({ value: role.id, label: role.name + " · " + role.id }));
}

export function canEditScope(row: PolicyView, target: ScopeTarget): boolean {
  const names = row.object_name.split(".");
  return target.dialect === "postgres" && target.level === "readonly" &&
    !!target.agentID && !!target.datasourceID && row.agent_id === target.agentID &&
    row.datasource_id === target.datasourceID && !!row.id && row.id !== "." && row.id !== ".." &&
    row.action === "allow" && row.object_type === "table" && names.length === 2 &&
    names.every(name => simpleName.test(name)) && row.columns == null && row.relation_binding_id == null &&
    !row.legacy_unrepresentable && !row.column_permissions?.length &&
    Number.isSafeInteger(row.revision) && (row.revision ?? 0) > 0 && !!row.created_at && !!row.updated_at &&
    (row.row_filter == null || isScopeFilter(row.row_filter));
}

function fields(obj: unknown, keys: string[], other: string[] = []): boolean {
  return !!obj && typeof obj === "object" && !Array.isArray(obj) &&
    Object.keys(obj).every(key => keys.includes(key) || other.includes(key)) &&
    keys.every(key => typeof (obj as Record<string, unknown>)[key] === "string");
}

export function scopeError(rule: ScopeRule) {
  if (!rule || !Array.isArray(rule.roles) || !Array.isArray(rule.users) ||
      !fields(rule, ["tenant_column", "tenant_value", "owner_column"], ["roles", "users"])) {
    return "无法识别规则格式，请刷新并核对策略版本。";
  }
  if (!simpleName.test(rule.tenant_column) || !simpleName.test(rule.owner_column) || rule.tenant_column === rule.owner_column)
    return "租户列和归属列须为不同的小写 PostgreSQL 简单列名，不能使用保留字。";
  if (!code.test(rule.tenant_value)) return "租户值须为 1 至 64 个英文字母、数字、下划线或短横线。";
  if (rule.roles.length > 32 || rule.users.length > 128) return "每条规则最多配置 32 个角色和 128 个用户。";
  const roleIDs = new Set<string>();
  for (const role of rule.roles) {
    if (!role || !fields(role, role.scope === "self" ? ["role_id", "scope"] : ["role_id", "scope", "column", "value"]) ||
        !id.test(role.role_id) || roleIDs.has(role.role_id)) return "请检查角色 ID 的格式和唯一性。";
    if (role.scope !== "self" && (role.scope !== "fixed" || !simpleName.test(role.column) ||
        role.column === rule.tenant_column || !code.test(role.value)))
      return "请检查固定范围的列名和值。固定列不能是租户列。";
    roleIDs.add(role.role_id);
  }
  const userIDs = new Set<string>(), owners = new Set<string>();
  for (const user of rule.users) {
    if (!fields(user, ["user_id", "value"], ["restrict"]) || !id.test(user.user_id) || userIDs.has(user.user_id) ||
        !code.test(user.value) || owners.has(user.value) || (user.restrict !== undefined && typeof user.restrict !== "boolean"))
      return "请检查用户 ID 和归属值的格式。用户 ID 和归属值均不能重复。";
    userIDs.add(user.user_id);
    owners.add(user.value);
  }
  if (bytes(prefix + JSON.stringify(rule)) > maxBytes) return "规则超过 16 KiB，请减少映射数量。";
  return null;
}

export function parseScope(value: string): ScopeRule | null {
  if (!value.startsWith(prefix) || bytes(value) > maxBytes) return null;
  try {
    const raw = value.slice(prefix.length);
    const rule = JSON.parse(raw);
    if (scopeError(rule)) return null;
    // JSON.parse discards duplicate keys. Count member separators outside strings
    // before and after parsing so a malformed rule cannot silently change on edit.
    const members = (text: string) => text.match(/"(?:[^"\\]|\\.)*"|:/g)?.filter(token => token === ":").length;
    return members(raw) === members(JSON.stringify(rule)) ? rule : null;
  } catch {
    return null;
  }
}

export function scopeLabel(value: string | null | undefined, locale: AppLocale): string {
  if (!value || !isScopeFilter(value)) return value || "—";
  const rule = parseScope(value);
  if (!rule) return locale === "en-US" ? "MCP · Unrecognized rule" : "MCP · 无法识别规则";
  return locale === "en-US" ? `MCP · ${rule.roles.length} roles · ${rule.users.length} users`
    : `MCP · ${rule.roles.length} 个角色 · ${rule.users.length} 个用户`;
}

export function scopeUpdate(row: PolicyView, target: ScopeTarget, rule: ScopeRule): PolicyInput | null {
  if (!canEditScope(row, target) || (row.row_filter != null && !parseScope(row.row_filter)) || scopeError(rule)) return null;
  return {
    id: row.id, agent_id: row.agent_id, datasource_id: row.datasource_id,
    action: "allow", object_type: "table", object_name: row.object_name,
    row_filter: prefix + JSON.stringify(rule),
  };
}

export type ScopePreview = { rows: { column: string; value: string }[] } | { reason: string };

export function previewScope(rule: ScopeRule, userID: string, roles: string[]): ScopePreview {
  const error = scopeError(rule);
  if (error) return { reason: error };
  if (!id.test(userID) || roles.some(role => !id.test(role))) return { reason: "请输入有效的持有人用户 ID 和角色 ID。" };
  const matched = rule.roles.filter(role => roles.includes(role.role_id));
  if (!matched.length) return { reason: "未匹配到角色，拒绝查询。" };
  const user = rule.users.find(item => item.user_id === userID);
  const scopes = matched.map(role => role.scope === "self" ? { column: rule.owner_column, value: user?.value || "" }
    : { column: role.column, value: role.value });
  if (scopes.some(item => !item.value)) return { reason: "仅本人模式缺少用户映射，拒绝查询。" };
  const first = scopes[0];
  if (scopes.some(item => item.column !== first.column || item.value !== first.value) ||
      (user?.restrict && first.column === rule.owner_column && first.value !== user.value))
    return { reason: "多个角色范围冲突，拒绝查询。" };
  const rows = [{ column: rule.tenant_column, value: rule.tenant_value }, first];
  if (user?.restrict && first.column !== rule.owner_column) rows.push({ column: rule.owner_column, value: user.value });
  return { rows };
}
