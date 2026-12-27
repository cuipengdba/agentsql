import type { MCPIdentityReview } from "@/api/effectiveAccess";
import type { CASService, ComparisonOptions, ComparisonReview, ComparisonSide, MCPComparison } from "@/api/mcpComparison";
import type english from "@/i18n/en.json";

import { canMigrate } from "../policies/mcpMigration";

export type Message = keyof typeof english;

export const modes = {
  direct: "CAS 直连", exchange: "CAS 换证", unavailable: "服务不可用",
} satisfies Record<ComparisonSide["mode"], Message>;

export const states = {
  conditional: "有条件匹配", blocked: "已阻断", missing_mapping: "缺少映射", conflict: "条件冲突",
} satisfies Record<ComparisonSide["state"], Message>;

export const scopes = {
  self: "仅本人", fixed: "固定范围", none: "无可用范围",
} satisfies Record<ComparisonSide["scope"], Message>;

export const issues = {
  service_unavailable: "请检查服务与专用 Agent 是否启用。",
  source_unavailable: "请核对数据源绑定与数据库类型。",
  identity_unavailable: "请核对人员凭据和 CAS 接入配置。",
  policy_unavailable: "请核对表策略、按人过滤和列授权。",
  catalog_unavailable: "未能确认表结构，请核对目录连接和对象登记。",
  group_unmapped: "应用组未映射到角色。",
  role_unavailable: "请检查角色是否可用及其继承关系。",
  scope_unmapped: "没有匹配的行规则。",
  scope_conflict: "命中了互相冲突的行条件。",
  employee_dependent: "需要实际员工身份才能确认条件。",
  partial_mapping: "仅部分角色匹配行规则，请核对未覆盖的角色。",
} satisfies Record<ComparisonSide["issues"][number], Message>;

export const changes = {
  same: "相同", wider: "可能扩大", narrower: "可能收窄", review: "需核对", mixed: "有增有减", blocked: "比较受阻",
} satisfies Record<MCPComparison["output_change"], Message>;

export const reasons = {
  different_object: "数据源或表对象不同，无法直接比较。",
  different_tenant_scope: "租户条件不同，请逐项核对。",
  different_predicate: "行条件不同，无法判断包含关系。",
  side_blocked: "至少一侧受阻，不能据此认定范围收窄。",
  mapping_missing: "存在缺失的映射，请先核对。",
  same_employee_assumption: "仅当员工编号相同时，本人范围模板才等价。",
} satisfies Record<MCPComparison["reasons"][number], Message>;

export function comparisonError(status?: number): Message {
  switch (status) {
    case 400: return "请检查服务和应用组选择。每侧需选 1 至 32 个不同的组。";
    case 401:
    case 403: return "请核对登录状态和数据源、策略、角色及用户管理权限。";
    case 404: return "服务或数据源不可见，请确认基准数据源并重新读取快照。";
    case 409: return "配置已变化或核对已过期，请重新读取服务列表。";
    case 422: return "快照过大，无法完整比较。请检查配置规模。";
    default: return "暂时无法完成比较，请检查服务状态后重新读取服务列表。";
  }
}

export function canCompare(review: MCPIdentityReview | undefined, permissions: string[], demo: boolean): boolean {
  return !demo && permissions.includes("datasource.manage") && canMigrate(permissions) &&
    !!review?.checks?.some(item => item.code === "cas_binding" && (item.state === "pass" || item.state === "blocked"));
}

function strings(values: string[]) {
  return Array.isArray(values) && values.every(item => typeof item === "string" && item !== "");
}

function known(code: string, labels: object) {
  return typeof code === "string" && Object.prototype.hasOwnProperty.call(labels, code);
}

function validGroups(groups: string[]) {
  return strings(groups) && new Set(groups).size === groups.length &&
    groups.every(group => /^[A-Za-z0-9_.:@-]{1,128}$/.test(group));
}

export function selectable(groups: string[]) {
  return validGroups(groups) && groups.length > 0 && groups.length <= 32;
}

export function matchesOptions(options: ComparisonOptions, agent: string, source: string) {
  if (options?.agent_id !== agent || !Array.isArray(options.services)) return false;
  const ids = new Set<string>();
  for (const item of options.services) {
    if (!item || typeof item.agent_id !== "string" || !item.agent_id || ids.has(item.agent_id) ||
        typeof item.name !== "string" || typeof item.enabled !== "boolean" ||
        typeof item.datasource_id !== "string" || !item.datasource_id || !validGroups(item.groups)) return false;
    ids.add(item.agent_id);
  }
  return options.services.some(item => item.agent_id === agent && item.datasource_id === source);
}

function matchesSide(side: ComparisonSide, service: CASService, groups: string[]) {
  return side?.agent_id === service.agent_id && side.datasource_id === service.datasource_id &&
    known(side.mode, modes) && known(side.state, states) && known(side.scope, scopes) &&
    strings(side.issues) && side.issues.every(code => known(code, issues)) &&
    selectable(side.groups) && side.groups.length === groups.length && groups.every(group => side.groups.includes(group)) &&
    typeof side.dialect === "string" && !!side.dialect && Number.isSafeInteger(side.mask_rules) && side.mask_rules >= 0 &&
    strings(side.outputs) && strings(side.references);
}

function utcMillis(value: string) {
  if (typeof value !== "string" || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(value)) return NaN;
  const ms = Date.parse(value);
  return Number.isFinite(ms) && new Date(ms).toISOString().slice(0, 19) === value.slice(0, 19) ? ms : NaN;
}

export function matchesComparison(value: MCPComparison, left: CASService, right: CASService, groups: string[],
  otherGroups: string[], previous?: ComparisonReview, now = Date.now()) {
  const review = value?.review;
  if (!review || typeof review.digest !== "string" || !/^[a-f0-9]{64}$/.test(review.digest) ||
      (previous && (previous.expires_at !== review.expires_at || previous.digest !== review.digest))) return false;
  const expiry = utcMillis(review.expires_at);
  return expiry > now && expiry > utcMillis(value.read_at) && left.agent_id !== right.agent_id &&
    matchesSide(value.left, left, groups) && matchesSide(value.right, right, otherGroups) &&
    known(value.row_change, changes) && (value.row_change as string) !== "mixed" && known(value.output_change, changes) &&
    strings(value.reasons) && value.reasons.every(reason => known(reason, reasons)) &&
    strings(value.added_outputs) && strings(value.removed_outputs);
}

// Each load, comparison and recheck supersedes the previous one, even when a transport ignores abort.
export class ComparisonReads {
  private current?: AbortController;
  private sequence = 0;

  cancel() {
    this.sequence++;
    this.current?.abort();
    this.current = undefined;
  }

  begin() {
    this.cancel();
    const controller = new AbortController();
    this.current = controller;
    const id = this.sequence;
    return { signal: controller.signal, isCurrent: () => id === this.sequence && !controller.signal.aborted };
  }
}
