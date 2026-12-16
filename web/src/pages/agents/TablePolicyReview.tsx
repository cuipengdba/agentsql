import { Alert, Card, Input, Space, Table, Tag, Typography } from "antd";

import type { AccessTableMatch, AccessTableTarget, EffectiveAccessView } from "@/api/effectiveAccess";

type Translate = (zh: string, en: string) => string;

export function parseTableTarget(value: string): AccessTableTarget | undefined {
  const match = /^([a-z_][a-z0-9_]{0,62})\.([a-z_][a-z0-9_]{0,62})$/.exec(value);
  return match && match[0] === value ? { schema: match[1], table: match[2] } : undefined;
}

export function TableTargetInput({ value, onChange, tr }: { value: string; onChange: (text: string) => void; tr: Translate }) {
  const invalid = !!value && !parseTableTarget(value);
  return <Space direction="vertical" size={4} style={{ width: "100%" }}>
    <Input value={value} placeholder="public.customers" autoComplete="off" aria-invalid={invalid}
      aria-label={tr("模式名和表名", "Schema and table name")} status={invalid ? "error" : undefined}
      onChange={(event) => onChange(event.target.value)} />
    <Typography.Text type={invalid ? "danger" : "secondary"}>
      {tr("输入模式名.表名。每段限 1 到 63 位小写英文字母、数字或下划线，不能以数字开头。", "Enter schema.table. Each part takes 1 to 63 lowercase English letters, digits or underscores and cannot start with a digit.")}
    </Typography.Text>
  </Space>;
}

export function tableReviewError(status: number, tr: Translate): string {
  if (status === 403) return tr("复核需要数据源管理和策略管理权限。", "Review requires data source and policy management permissions.");
  if (status === 404) return tr("当前工作空间无法读取该 Agent 或数据源，请重新选择。", "This Agent or data source is unavailable in the current workspace. Select again.");
  if (status === 422) return tr("请核对 PostgreSQL 表名和快照规模。策略、脱敏规则、可见临时授权各限 256 项。", "Check the PostgreSQL table name and snapshot size. Policies, masking rules and visible temporary grants are each limited to 256 entries.");
  return tr("未获取完整的表策略快照，请稍后重新复核。", "A complete table policy snapshot was unavailable. Review again later.");
}

// Validate that the displayed sources belong to this response. Matching and
// precedence come exclusively from the server, never from the paginated table.
export function matchesReviewTarget(view: EffectiveAccessView, target: AccessTableTarget): boolean {
  const match = view.table_match;
  if (!match || view.dialect !== "postgres" || match.schema !== target.schema || match.table !== target.table ||
      !Array.isArray(match.allow_policy_ids) || !Array.isArray(match.deny_policy_ids) || !Array.isArray(view.policies)) return false;
  const actions = new Map(view.policies.map(item => [item.id, item.action]));
  if (match.allow_policy_ids.some(id => actions.get(id) !== "allow") ||
      match.deny_policy_ids.some(id => actions.get(id) !== "deny")) return false;
  switch (match.state) {
    case "deny": return match.deny_policy_ids.length > 0;
    case "candidate": return match.deny_policy_ids.length === 0 && match.allow_policy_ids.length > 0;
    case "runtime_check":
    case "no_allow": return match.allow_policy_ids.length === 0 && match.deny_policy_ids.length === 0;
    default: return false;
  }
}

export function TablePolicyReview({ match, policies, tr }: {
  match: AccessTableMatch;
  policies: EffectiveAccessView["policies"];
  tr: Translate;
}) {
  const states = {
    candidate: tr("仍匹配允许规则", "Allow rules still match"),
    deny: tr("拒绝规则优先", "Deny rules take precedence"),
    no_allow: tr("未匹配允许规则", "No matching allow rule"),
    runtime_check: tr("无法确认表策略", "Could not resolve table policies"),
  };
  const ids = new Set([...match.allow_policy_ids, ...match.deny_policy_ids]);
  const sources = policies.filter(row => ids.has(row.id));
  return <Card size="small" title={<Space wrap>
    <strong>{tr("表策略复核", "Table policy review")}</strong>
    <code>{match.schema}.{match.table}</code>
  </Space>}>
    <Alert showIcon type={match.state === "deny" ? "error" : match.state === "no_allow" ? "info" : "warning"}
      message={states[match.state]}
      description={tr("只核对当前快照的表级规则。未连接业务库或执行 SQL，不能据此确认表存在或查询能获准。", "This review checks saved table rules only. It does not connect to the business database, run SQL, confirm table existence or authorize a query.")} />
    {sources.length > 0 && <Table size="small" rowKey="id" dataSource={sources} pagination={{ pageSize: 8, hideOnSinglePage: true }}
      style={{ marginTop: 8 }} columns={[
        { title: tr("规则 ID", "Rule ID"), dataIndex: "id", render: (id: string) => <code>{id}</code> },
        { title: tr("匹配范围", "Matching pattern"), render: (_, row) => <code>{row.object_name}</code> },
        { title: tr("动作", "Action"), render: (_, row) =>
          <Tag color={row.action === "deny" ? "red" : "blue"}>{row.action === "deny" ? tr("拒绝策略", "Deny policies") : tr("允许策略", "Allow policies")}</Tag> },
      ]} />}
  </Card>;
}
