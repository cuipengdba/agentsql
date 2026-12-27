import { palette } from "@/theme/tokens";
import { maskAlgorithmMeta, sensitiveTypeMeta } from "@/constants/sensitiveTypes";

export { sensitiveTypeMeta } from "@/constants/sensitiveTypes";

export type Decision = "allow" | "deny" | "warn" | "approve" | "error";

export interface DecisionMeta {
  label: string;
  tokenName: Decision;
  color: string;
  tagColor: "success" | "error" | "warning" | "orange" | "volcano";
}

export const decisionMeta: Record<Decision, DecisionMeta> = {
  allow: { label: "放行", tokenName: "allow", color: palette.semantic.allow, tagColor: "success" },
  deny: { label: "拦截", tokenName: "deny", color: palette.semantic.deny, tagColor: "error" },
  warn: { label: "告警", tokenName: "warn", color: palette.semantic.warn, tagColor: "warning" },
  approve: { label: "待审批", tokenName: "approve", color: palette.semantic.approve, tagColor: "orange" },
  error: { label: "执行错误", tokenName: "error", color: palette.semantic.error, tagColor: "volcano" },
};

export const stmtTypeLabels: Record<string, string> = {
  SELECT: "查询",
  INSERT: "插入",
  UPDATE: "更新",
  DELETE: "删除",
  MERGE: "合并",
  DDL: "结构变更",
  ADMIN: "管理操作",
  TRANSACTION: "事务控制",
  UNKNOWN: "未知语句",
};

export function statementLabel(stmtType: string | null | undefined): string {
  const normalized = (stmtType || "").trim().toUpperCase();
  return stmtTypeLabels[normalized] || (normalized || "未知语句");
}

const taskGrantActionLabels: Record<string, string> = {
  cas_exchange: "CAS 换证",
  mcp_human_delegation_issue: "人员委托签发",
  mcp_human_delegation_revoke: "人员委托撤销",
  task_read_grant_request: "授权申请",
  task_read_grant_approve: "授权批准",
  task_read_grant_reject: "授权拒绝",
  task_read_grant_issue: "密钥签发",
  task_read_grant_create: "授权签发",
  task_read_grant_revoke: "授权撤销",
  agent_access_ceiling_update: "工作空间权限上限变更",
  agent_credential_rotate: "Agent 密钥轮换",
  agent_credential_revoke: "Agent 密钥撤销",
};

export const agentAccessModeLabels = {
  policy: "按策略执行",
  read_only: "仅允许只读",
  disabled: "暂停 Agent 访问",
} as const;

export function auditActivityLabel(stmtType: string | null | undefined, action: string | null | undefined): string {
  if (stmtType?.trim()) return statementLabel(stmtType);
  if (action?.trim()) return taskGrantActionLabels[action] || "管理操作";
  return statementLabel(stmtType);
}

export function getDecisionMeta(decision: string | null | undefined): DecisionMeta {
  const normalized = (decision || "").trim().toLowerCase();
  return decisionMeta[normalized as Decision] || {
    label: normalized || "未知",
    tokenName: "deny",
    color: palette.semantic.deny,
    tagColor: "error",
  };
}

export const agentLevelMeta = {
  readonly: { label: "只读", color: "blue" },
  dml: { label: "读写(DML)", color: "cyan" },
  ddl: { label: "结构(DDL)", color: "orange" },
} as const;

export const agentStatusMeta = {
  active: { label: "启用", color: "success" },
  disabled: { label: "禁用", color: "default" },
} as const;

export const dbTypeMeta = {
  postgres: { label: "PostgreSQL", color: "blue" },
  vastbase: { label: "Vastbase G100 Build 9 PG · 受限只读", color: "cyan" },
  highgo: { label: "瀚高 V9.0.10 企业版 PG · 受限只读", color: "geekblue" },
  opengauss: { label: "openGauss 7.0.0 LTS · 受限只读", color: "cyan" },
  mysql: { label: "MySQL", color: "gold" },
  sqlserver: { label: "SQL Server 2025", color: "purple" },
  all: { label: "通用", color: "default" },
} as const;

export const policyActionMeta = {
  allow: { label: "允许", color: "success" },
  deny: { label: "拒绝", color: "error" },
} as const;

export const objectTypeMeta = {
  database: { label: "库", color: "purple" },
  schema: { label: "模式", color: "geekblue" },
  table: { label: "表", color: "cyan" },
  column: { label: "列(列级白名单)", color: "orange" },
	key: { label: "Redis/Valkey 键", color: "green" },
	key_field: { label: "Redis/Valkey Hash 字段", color: "lime" },
} as const;

export const riskLevelMeta = {
  1: { label: "1 · 低", color: palette.semantic.allow },
  2: { label: "2 · 关注", color: palette.light.brand },
  3: { label: "3 · 告警", color: palette.semantic.warn },
  4: { label: "4 · 高", color: palette.semantic.approve },
  5: { label: "5 · 严重", color: palette.semantic.deny },
} as const;

export function configLabel(meta: Readonly<Record<string, Readonly<{ label: string }>>>, value: string): string {
  return meta[value]?.label || value || "—";
}

export const approvalStatusMeta = {
  pending: { label: "待审批", color: "orange" },
  approved: { label: "已批准待执行", color: "success" },
  claimed: { label: "执行已认领", color: "processing" },
  completed: { label: "执行完成", color: "success" },
  failed: { label: "执行失败", color: "error" },
  unknown: { label: "结果待核查", color: "warning" },
  rejected: { label: "已拒绝", color: "error" },
  expired: { label: "已过期", color: "default" },
} as const;

export const maskAlgoMeta = maskAlgorithmMeta;

export const discoveryCategoryMeta = sensitiveTypeMeta;

export const discoveryConfidenceMeta = {
  high: { label: "高", color: "success" },
  medium: { label: "中", color: "warning" },
  low: { label: "低", color: "default" },
} as const;

export const discoveryApplyStatusMeta = {
  created: { label: "已生成草稿", color: "success" },
  existing: { label: "已有草稿", color: "blue" },
  covered_by_global: { label: "已被全局规则覆盖", color: "cyan" },
  conflict: { label: "同名列草稿冲突", color: "orange" },
  ambiguous: { label: "多表同名列需确认", color: "gold" },
} as const;
