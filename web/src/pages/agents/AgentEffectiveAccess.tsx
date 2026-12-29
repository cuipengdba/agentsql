import { Alert, Button, Card, Collapse, Descriptions, Input, Pagination, Radio, Select, Space, Table, Tag, Typography } from "antd";
import { useEffect, useRef, useState } from "react";

import type { AgentAccessSettings } from "@/api/agentAccess";
import { listDatasources } from "@/api/datasources";
import { inspectAgentAccess, type EffectiveAccessAssessment, type EffectiveAccessView } from "@/api/effectiveAccess";
import type { DatasourceView } from "@/api/types";
import { agentLevelMeta, configLabel } from "@/constants/labels";
import { localeText, useLocaleStore } from "@/i18n/locale";

import { formatDateTime, httpStatus } from "../config/utils";
import { Link } from "react-router-dom";
import { PermissionOrigin } from "./PermissionOrigin";
import { MCPComparisonCard } from "./MCPComparisonCard";
import { MCPIdentityCard } from "./MCPIdentityCard";
import { matchesReviewTarget, parseTableTarget, TablePolicyReview, TableTargetInput, tableReviewError } from "./TablePolicyReview";

type AccessMode = AgentAccessSettings["mode"];
type Translate = (zh: string, en: string) => string;

function ceilings(tr: Translate): Record<AccessMode, string> {
  return {
    policy: tr("按策略执行", "Use policy"),
    read_only: tr("仅允许读取", "Read only"),
    disabled: tr("暂停 Agent", "Pause agents"),
  };
}

function statusLabels(tr: Translate): Record<string, string> {
  return {
    conditions_met: tr("可继续校验", "Eligible for further checks"),
    workspace_paused: tr("工作空间暂停", "Workspace paused"),
    workspace_unavailable: tr("工作空间不可用", "Workspace unavailable"),
    agent_unavailable: tr("Agent 不可用", "Agent unavailable"),
    issuer_unavailable: tr("签发人不可用", "Issuer unavailable"),
    datasource_unavailable: tr("数据源不可用", "Data source unavailable"),
    revoked: tr("已撤销", "Revoked"),
    expired: tr("已过期", "Expired"),
    exhausted: tr("已用完", "Exhausted"),
    table_candidate: tr("表策略候选", "Table policy candidate"),
    table_blocked: tr("表策略拒绝", "Blocked by table policy"),
    identity_blocked: tr("凭据条件阻断", "Blocked by credential state"),
    ceiling_blocked: tr("只读上限阻断", "Blocked by read-only ceiling"),
    invalid_statement: tr("无法识别为单条 SQL", "Could not parse one SQL statement"),
    runtime_check: tr("需运行时验证", "Requires runtime checks"),
  };
}

function Assessment({ value, title, tr }: { value: EffectiveAccessAssessment; title: string; tr: Translate }) {
  const statuses = statusLabels(tr);
  return <Card size="small" title={title}>
    <Descriptions size="small" column={1} items={[
      { key: "mode", label: tr("工作空间权限上限", "Workspace ceiling"), children: ceilings(tr)[value.ceiling] ?? value.ceiling },
      { key: "level", label: tr("有效级别", "Effective level"), children: configLabel(agentLevelMeta, value.effective_level) },
      { key: "key", label: tr("主密钥状态", "Current key state"), children: statuses[value.key_state] ?? value.key_state },
      { key: "expiry", label: tr("主密钥有效期", "Current key expiry"), children: formatDateTime(value.key_expires_at, "—") },
    ]} />
    {value.sql_state && <Tag color={value.sql_state === "table_candidate" || value.sql_state === "runtime_check" ? "gold" : "red"}>
      {statuses[value.sql_state] ?? value.sql_state}
    </Tag>}
    {value.sql_objects?.map((row, index) => <div key={`${row.schema}.${row.table}.${index}`}>
      <code>{row.schema}.{row.table}</code>{" "}
      <Tag>{statuses[row.state === "deny" ? "table_blocked" : "table_candidate"]}</Tag>
      {tr("允许策略", "Allow policies")} {row.allow_policy_ids.join(", ") || "—"}{" "}
      {tr("拒绝策略", "Deny policies")} {row.deny_policy_ids.join(", ") || "—"}
    </div>)}
  </Card>;
}

export function AgentEffectiveAccess({ agentID, permissions, tenantID }: { agentID: string; permissions: string[]; tenantID?: string }) {
  const locale = useLocaleStore((state) => state.locale);
  const tr = (zh: string, en: string) => localeText(zh, en, locale);
  const [page, setPage] = useState(1);
  const [datasources, setDatasources] = useState<DatasourceView[]>([]);
  const [total, setTotal] = useState(0);
  const [listError, setListError] = useState(false);
  const [listLoading, setListLoading] = useState(false);
  const [datasourceID, setDatasourceID] = useState("");
  const [proposed, setProposed] = useState<AccessMode>();
  const [sql, setSQL] = useState("");
  const [isPostgres, setIsPostgres] = useState(false);
  const [byTable, setByTable] = useState(false);
  const [tableName, setTableName] = useState("");
  const tableTarget = byTable ? parseTableTarget(tableName) : undefined;
  const [view, setView] = useState<EffectiveAccessView>();
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<number>();
  const active = useRef<AbortController>();
  const pageSize = 30;

  useEffect(() => {
    const controller = new AbortController();
    setListLoading(true);
    setListError(false);
    void listDatasources({ page, page_size: pageSize }, controller.signal).then((response) => {
      if (controller.signal.aborted) return;
      setDatasources(response.list ?? []);
      setTotal(response.total);
    }).catch(() => {
      if (!controller.signal.aborted) setListError(true);
    }).finally(() => {
      if (!controller.signal.aborted) setListLoading(false);
    });
    return () => controller.abort();
  }, [page]);

  useEffect(() => () => active.current?.abort(), []);

  const reset = () => {
    active.current?.abort();
    setView(undefined);
    setFailure(undefined);
    setPending(false);
  };

  const inspect = async () => {
    if (!datasourceID || (byTable && !tableTarget)) return;
    reset();
    const controller = new AbortController();
    active.current = controller;
    setPending(true);
    try {
      const scope = { datasource_id: datasourceID, proposed_ceiling: proposed };
      const result = await inspectAgentAccess(agentID, tableTarget ? { ...scope, table_target: tableTarget }
        : { ...scope, sql: sql.trim() || undefined }, controller.signal);
      if (controller.signal.aborted) return;
      if (result.agent_id !== agentID || result.datasource_id !== datasourceID ||
          (tableTarget && !matchesReviewTarget(result, tableTarget))) {
        setFailure(0);
        return;
      }
      setView(result);
    } catch (error: unknown) {
      if (!controller.signal.aborted) setFailure(httpStatus(error) ?? 0);
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  };

  return <Space direction="vertical" size="middle" style={{ width: "100%" }}>
    <Typography.Text type="secondary">{tr("预览和快照只读，使用当前工作空间及所选 Agent 的配置。", "Preview and snapshot use the current workspace and selected Agent configuration in read-only mode.")}</Typography.Text>
    <Space wrap>
      <Select showSearch optionFilterProp="label" loading={listLoading} value={datasourceID || undefined}
        aria-label={tr("选择数据源", "Select a data source")}
        style={{ width: 240 }} placeholder={tr("选择数据源", "Select a data source")}
        onChange={(value) => {
          reset();
          setDatasourceID(value);
          setIsPostgres(datasources.some(source => source.id === value && source.db_type === "postgres"));
          setByTable(false);
          setTableName("");
          setSQL("");
        }}
        options={datasources.map((item) => ({ label: item.name, value: item.id }))} />
      {total > pageSize && <Pagination simple current={page} total={total} pageSize={pageSize} onChange={setPage} />}
      <Select allowClear value={proposed} style={{ width: 200 }} placeholder={tr("预览权限上限", "Preview workspace ceiling")}
        aria-label={tr("预览权限上限", "Preview workspace ceiling")}
        options={Object.entries(ceilings(tr)).map(([value, label]) => ({ label, value }))}
        onChange={(value) => { reset(); setProposed(value); }} />
    </Space>
    {listError && <Alert type="error" message={tr("数据源加载失败", "Could not load data sources")} />}
    {isPostgres && <Radio.Group optionType="button" value={byTable} onChange={(event) => {
      reset();
      setByTable(event.target.value);
    }} options={[
      { value: false, label: tr("快照与 SQL", "Snapshot and SQL") },
      { value: true, label: tr("按表名复核", "Review by table name") },
    ]} />}
    {byTable ? <TableTargetInput value={tableName} onChange={(value) => { reset(); setTableName(value); }} tr={tr} /> :
      <Input.TextArea rows={3} value={sql} maxLength={16_384} placeholder={tr("SQL 选填", "Optional SQL")}
        aria-label={tr("SQL 选填", "Optional SQL")} onChange={(event) => { reset(); setSQL(event.target.value); }} />}
    <Button type="primary" loading={pending} disabled={!datasourceID || (byTable && !tableTarget)} onClick={() => void inspect()}>
      {byTable ? tr("复核表策略", "Review table policies") : tr("读取快照", "Read snapshot")}
    </Button>
    {failure !== undefined && <Alert type="error" message={tr("快照读取失败", "Could not read the snapshot")}
      description={byTable ? tableReviewError(failure, tr) : tr("权限快照无法读取，请检查权限、资源状态或策略规模。", "Check your permissions, resource status, or the size of the policy inventory.")} />}
    {view && <>
      <Typography.Text type="secondary">{tr("读取时间", "Read at")} {formatDateTime(view.read_at)} · {view.dialect}</Typography.Text>
      <Alert type="info" showIcon message={tr("接入核对 · 仅配置推断", "Connection review · Configuration only")} description={<Space direction="vertical">
        <span>{tr("租户", "Tenant")} {tenantID || "—"} · Agent {view.agent_id} · {tr("数据源", "Data source")} {view.datasource_id}</span>
        <span>{tr("先核对身份关联和受信应用，再比较两个服务的岗位组映射。问数侧人员关联需由问数管理员独立查看。", "Check identity and trusted applications, then compare role mappings between two services. Only Q&A administrators review Q&A directory links.")}</span>
        <span>{tr("逐表检查列授权和行限制。请用测试账号实测，并在权限验收中记录结果。", "Check column grants and row restrictions per table. Use a test account and record results in Access review.")}</span>
        <Space wrap>
          {permissions.includes("role.manage") && <Link to="/roles">{tr("角色映射核对", "Review roles")}</Link>}
          {permissions.includes("strategy.manage") && <Link to="/policies">{tr("核对表列与行策略", "Review table, column and row policies")}</Link>}
          {permissions.includes("audit.view") && <Link to={"/audit?agent_id=" + encodeURIComponent(view.agent_id)}>{tr("按 Agent 核对执行审计", "Review execution audits by agent")}</Link>}
        </Space>
      </Space>} />
      <MCPIdentityCard review={view.mcp_identity} locale={locale} dialect={view.dialect} readAt={view.read_at} />
      <PermissionOrigin key={view.agent_id+"/"+view.datasource_id+"/"+view.read_at} view={view} permissions={permissions} locale={locale}/>
      <MCPComparisonCard key={view.read_at} snapshot={view} permissions={permissions} locale={locale} />
      {byTable && view.table_match ? <TablePolicyReview match={view.table_match} policies={view.policies} tr={tr} /> :
        sql.trim() && <Alert type="info" showIcon message={tr("预判只读 PostgreSQL 表策略。权限、脱敏、动态规则和审计由真实执行链确认。", "Preview checks PostgreSQL table policies. Runtime confirms permissions, masking, dynamic rules and audit.")} />}
      <Assessment value={view.current} title={tr("当前权限快照", "Current access snapshot")} tr={tr} />
      {view.proposed && <Assessment value={view.proposed} title={tr("预览上限", "Proposed ceiling")} tr={tr} />}
      <Collapse items={[
        { key: "policies", label: tr("配置来源", "Policy sources"), children: <Table size="small" rowKey="id" dataSource={view.policies} pagination={{ pageSize: 10 }} columns={[
          { title: tr("规则 ID", "Rule ID"), dataIndex: "id" },
          { title: tr("受控对象", "Governed object"), render: (_, row) => <code>{row.object_type} {row.object_name}</code> },
          { title: tr("配置状态", "Configuration status"), render: (_, row) => <Space wrap>
            <Tag color={row.action === "deny" ? "red" : "blue"}>{row.action === "deny" ? tr("拒绝策略", "Deny policies") : tr("允许策略", "Allow policies")}</Tag>
            {row.row_filter && <Tag>{tr("行过滤", "Row filter")}</Tag>}
            {row.column_scope && <Tag>{tr("配置的输出列", "Configured output columns")} {row.output_columns?.join(", ") || "—"}</Tag>}
            {row.binding_status && <Tag>{row.binding_status}</Tag>}
          </Space> },
        ]} /> },
        { key: "masking", label: tr("启用的结果脱敏", "Enabled result masking"), children: <Table size="small" rowKey="id" dataSource={view.mask_rules} pagination={{ pageSize: 10 }} columns={[
          { title: tr("规则 ID", "Rule ID"), dataIndex: "id" },
          { title: tr("受控对象", "Governed object"), render: (_, row) => <code>{[row.schema, row.table, row.column].filter(Boolean).join(".")}</code> },
          { title: tr("配置状态", "Configuration status"), dataIndex: "method" },
        ]} /> },
        ...(view.task_grants ? [{ key: "grants", label: tr("临时查询授权", "Temporary query grants"), children: <>
          <Typography.Paragraph type="secondary">{tr("临时授权只适用于签发时绑定的查询。", "Temporary grants apply to the exact query bound at issuance.")}</Typography.Paragraph>
          <Table size="small" rowKey="id" dataSource={view.task_grants} pagination={{ pageSize: 10 }} columns={[
            { title: tr("规则 ID", "Rule ID"), dataIndex: "id" },
            { title: tr("签发人", "Issued by"), dataIndex: "issuer_user_id" },
            { title: tr("到期时间", "Expires at"), dataIndex: "expires_at", render: (value: string) => formatDateTime(value) },
            { title: tr("配置状态", "Configuration status"), dataIndex: "inventory_status", render: (value: string) => statusLabels(tr)[value] ?? value },
          ]} />
        </> }] : []),
      ]} defaultActiveKey={["policies"]} />
    </>}
  </Space>;
}
