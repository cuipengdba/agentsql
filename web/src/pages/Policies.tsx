import { DeleteOutlined, EditOutlined, PlusOutlined, SaveOutlined } from "@ant-design/icons";
import { Alert, Button, Descriptions, Drawer, Empty, Form, Input, Modal, Popconfirm, Radio, Select, Space, Table, Tag, message } from "antd";
import type { TableProps } from "antd";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";

import { listAgents } from "@/api/agents";
import { me } from "@/api/auth";
import { listDatasources } from "@/api/datasources";
import { bindMySQLColumnPolicy, listPolicies, preflightPolicy, readPolicyRevision } from "@/api/policies";
import type { MySQLColumnGrant } from "@/api/policies";
import type { AgentView, DatasourceView, PolicyInput, PolicyPreflightView, PolicyView, ResourcePageQuery } from "@/api/types";
import { PageContainer } from "@/components/PageContainer";
import { configLabel, objectTypeMeta, policyActionMeta } from "@/constants/labels";
import { localeText, useLocaleStore } from "@/i18n/locale";
import type { AppLocale } from "@/i18n/locale";

import { PostgresColumnEnrollment } from "./policies/PostgresColumnEnrollment";
import { MCPScopeEditor } from "./policies/MCPScopeEditor";
import { MCPScopeHelp } from "./policies/MCPScopeHelp";
import { MCPMigrationDrawer } from "./policies/MCPMigrationDrawer";
import { canMigrate } from "./policies/mcpMigration";
import { isScopeFilter, scopeLabel, scopePolicyError, scopeTargetError, scopeTranslate } from "./policies/mcpScope";
import { enrollmentColumns } from "./policies/postgresEnrollment";
import { PolicyDataTags } from "./PolicyDataTags";

import { apiErrorMessage } from "./config/utils";
import { removePending, removesDenial, submitPolicyChanges } from "./policies/commit";
import type { PolicyChange, PolicyReceipt, PolicyScope } from "./policies/commit";
import { checkPolicyScope, useResourcePage } from "./policies/paging";
import type { ResourcePage } from "./policies/paging";
import { PageControls, PageError, ResourcePicker } from "./policies/ResourcePicker";
import { SubmissionResult, submissionError } from "./policies/SubmissionResult";

interface PolicyFormValues {
  object_type: "database" | "schema" | "table" | "column" | "key" | "key_field";
  object_name: string;
  action: "allow" | "deny";
  columns?: string[];
  row_filter?: string;
}

function generatePolicyID(): string {
  return `pol_${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;
}

function validateObjectPattern(value: string, objectType: PolicyFormValues["object_type"]): string | null {
  if (!value) return "对象名不能为空";
  if (value.trim() !== value) return "对象名首尾不能包含空格";
  if (objectType === "key") return /^db(?:[0-9]|1[0-5]):[A-Za-z0-9][A-Za-z0-9:_-]{2,126}\*?$/.test(value) ? null : "键范围须为 db0:customers:1 或 db0:customers:*，不能授予全库";
  if (objectType === "key_field") return /^db(?:[0-9]|1[0-5]):[A-Za-z0-9][A-Za-z0-9:_-]{2,126}#[A-Za-z][A-Za-z0-9_]{0,63}$/.test(value) ? null : "Hash 字段须为 db0:customers:1#phone，键必须精确且字段不能含通配符";
  const parts = value.split(".");
  if (parts.length > 2 || parts.some((part) => !part)) return "对象名只能是裸名称、schema.table 或 schema.*";
  if (parts.length === 2 && parts[0] === "*") return "不允许 *.x 形式的通配符";
  if (objectType === "column" && (value === "*" || value.endsWith(".*"))) return "列级策略必须精确指定一张表";
  return null;
}

function cleanColumns(values: string[] | undefined): string[] {
  return Array.from(new Set((values || []).map((value) => value.trim()).filter(Boolean)));
}

function policySummary(value: PolicyView | PolicyInput | undefined, locale: AppLocale): string {
  if (!value) return "—";
  const columns = value.columns ? localeText("授权列", "Columns", locale) + "=" + value.columns : "";
  const filter = value.row_filter ? localeText("行过滤", "Row filter", locale) + "=" + scopeLabel(value.row_filter, locale) : "";
  return [value.object_type + " " + value.object_name, value.action, columns, filter].filter(Boolean).join(" · ");
}

type Selection = { agent?: AgentView; datasource?: DatasourceView };

export function Policies() {
  const agents = useResourcePage(listAgents);
  const datasources = useResourcePage(listDatasources);
  const [selection, setSelection] = useState<Selection>({});
  const [permissions, setPermissions] = useState<string[]>([]);
  useEffect(() => {
    let active = true;
    void me().then(({ permissions }) => {
      if (active && Array.isArray(permissions)) setPermissions(permissions);
    }).catch(() => {
      if (active) setPermissions([]);
    });
    return () => { active = false; };
  }, []);
  const scope = { agentID: selection.agent?.id || "", datasourceID: selection.datasource?.id || "" };

  // Only a scope change resets drafts and receipts, including A → B → A.
  return <ScopedPolicies key={JSON.stringify(scope)} {...scope} agents={agents} datasources={datasources}
    selection={selection} setSelection={setSelection} permissions={permissions} />;
}

function ScopedPolicies({ agentID, datasourceID, agents, datasources, selection, setSelection, permissions }: PolicyScope & {
  permissions: string[];
  agents: ResourcePage<AgentView>;
  datasources: ResourcePage<DatasourceView>;
  selection: Selection;
  setSelection: (value: Selection) => void;
}) {
  const locale = useLocaleStore((state) => state.locale);
  const canManageScope = permissions.includes("strategy.manage");
  const canManageTags = canManageScope && permissions.includes("datasource.manage");
  const canImportScope = canMigrate(permissions);
  const [postgresPolicy, setPostgresPolicy] = useState<PolicyView | null>(null);
  const [scopePolicy, setScopePolicy] = useState<PolicyView | null>(null);
  const [migration, setMigration] = useState<PolicyView | null>(null);
  const [tagPolicy, setTagPolicy] = useState<PolicyView | null>(null);
  const [form] = Form.useForm<PolicyFormValues>();
  const objectType = Form.useWatch("object_type", form) as PolicyFormValues["object_type"] | undefined;
  const fetchPolicies = useCallback(async (params: ResourcePageQuery, signal: AbortSignal) => {
    const data = await listPolicies({ ...params, agent_id: agentID, datasource_id: datasourceID }, signal);
    return checkPolicyScope(data, { agentID, datasourceID });
  }, [agentID, datasourceID]);
  const policies = useResourcePage(fetchPolicies, Boolean(agentID && datasourceID));
  const { state, refresh } = policies;
  const list = state.data?.list ?? [];
  const loading = state.status === "loading";
  const failed = state.status === "failed" || state.status === "tooLong";
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editing, setEditing] = useState<PolicyView | null>(null);
  const [changes, setChanges] = useState<PolicyChange[]>([]);
  const [receipts, setReceipts] = useState<PolicyReceipt[]>([]);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [mysqlBinding, setMySQLBinding] = useState<{ policy: PolicyView; revision: string; columns: string[] } | null>(null);
  const [mysqlOutput, setMySQLOutput] = useState<string[]>([]);
  const [mysqlReference, setMySQLReference] = useState<string[]>([]);
  const [bindingBusy, setBindingBusy] = useState(false);
  const [preflightSQL, setPreflightSQL] = useState("");
  const [preflightResult, setPreflightResult] = useState<PolicyPreflightView | null>(null);
  const [preflightLoading, setPreflightLoading] = useState(false);
  const mountedRef = useRef(true);
  const committingRef = useRef(false);
  const preflightRef = useRef<AbortController | null>(null);

  const clearPreflight = useCallback(() => {
    preflightRef.current?.abort();
    preflightRef.current = null;
    setPreflightLoading(false);
    setPreflightResult(null);
  }, []);

  const load = useCallback(() => {
    if (!mountedRef.current) return;
    clearPreflight();
    return refresh();
  }, [clearPreflight, refresh]);

  useLayoutEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      preflightRef.current?.abort();
    };
  }, []);

  const changeScope = (next: Selection) => {
    if (!committingRef.current && !bindingBusy) setSelection(next);
  };

  const openMySQLBinding = async (row: PolicyView) => {
    if (changes.length || saving || bindingBusy) return;
    setBindingBusy(true);
    try {
      const { data: current, revision } = await readPolicyRevision(row);
      if (current.agent_id !== row.agent_id || current.datasource_id !== row.datasource_id ||
          current.object_type !== "column" || current.action !== "allow" || current.row_filter ||
          current.object_name !== row.object_name || current.columns !== row.columns) {
        throw new Error("策略已变化，请刷新并重新选择");
      }
      const columns = cleanColumns(current.columns?.split(","));
      if (!columns.length || !/^[A-Za-z0-9_]+\.[A-Za-z0-9_]+$/.test(current.object_name)) {
        throw new Error("请选择具有明确数据库、表及列清单的允许策略");
      }
      if (!mountedRef.current) return;
      setMySQLOutput([]);
      setMySQLReference([]);
      setMySQLBinding({ policy: current, revision, columns });
    } catch (error: unknown) {
      if (mountedRef.current) void message.error(apiErrorMessage(error, "读取 MySQL 列策略失败"));
    } finally {
      if (mountedRef.current) setBindingBusy(false);
    }
  };

  const submitMySQLBinding = async () => {
    if (!mysqlBinding || !mysqlOutput.length || bindingBusy || changes.length) return;
    const { policy, revision, columns } = mysqlBinding;
    if (policy.agent_id !== agentID || policy.datasource_id !== datasourceID) return;
    const [schema, table] = policy.object_name.split(".");
    const grants: MySQLColumnGrant[] = [
      ...mysqlOutput.filter(name => columns.includes(name)).map(column => ({ column, usage: "output" as const })),
      ...mysqlReference.filter(name => columns.includes(name)).map(column => ({ column, usage: "reference" as const })),
    ];
    if (grants.length > 256 || !grants.some(grant => grant.usage === "output")) return;
    setBindingBusy(true);
    try {
      await bindMySQLColumnPolicy(policy.id, revision, { schema, table, grants });
      if (!mountedRef.current) return;
      setMySQLBinding(null);
      void message.success("MySQL 列授权已登记");
      await load();
    } catch (error: unknown) {
      if (!mountedRef.current) return;
      setMySQLBinding(null);
      await load();
      void message.error(apiErrorMessage(error, "登记失败，请核对目录账号或刷新策略"));
    } finally {
      if (mountedRef.current) setBindingBusy(false);
    }
  };

  const runPreflight = async () => {
    if (!agentID || !datasourceID || !preflightSQL.trim() || committingRef.current) return;
    clearPreflight();
    const controller = new AbortController();
    preflightRef.current = controller;
    setPreflightLoading(true);
    try {
      const result = await preflightPolicy({ agent_id: agentID, datasource_id: datasourceID, sql: preflightSQL }, controller.signal);
      if (!controller.signal.aborted) setPreflightResult(result);
    } catch (error: unknown) {
      if (!controller.signal.aborted) void message.error(apiErrorMessage(error, "离线策略预检失败"));
    } finally {
      if (preflightRef.current === controller && mountedRef.current) {
        preflightRef.current = null;
        setPreflightLoading(false);
      }
    }
  };

  const openCreate = () => {
    setEditing(null);
    form.resetFields();
    form.setFieldsValue({ object_type: "table", action: "allow", columns: [] });
    setDrawerOpen(true);
  };

  const openEdit = (policy: PolicyView) => {
    if (isScopeFilter(policy.row_filter)) return;
    setEditing(policy);
    form.setFieldsValue({
      object_type: policy.object_type as PolicyFormValues["object_type"],
      object_name: policy.object_name,
      action: policy.action as PolicyFormValues["action"],
      columns: policy.columns?.split(",").map((value) => value.trim()).filter(Boolean) || [],
      row_filter: policy.row_filter || undefined,
    });
    setDrawerOpen(true);
  };

  const queueChange = (change: PolicyChange) => {
    if (!mountedRef.current || committingRef.current) return;
    setChanges((current) => [...removePending(current, change.id), change]);
  };

  const queueForm = async () => {
    let values: PolicyFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    if (!mountedRef.current || committingRef.current) return;
    if (isScopeFilter(editing?.row_filter) || isScopeFilter(values.row_filter)) {
      form.setFields([{ name: "row_filter", errors: ["请在已保存的精确表授权中选择「按人过滤」。"] }]);
      return;
    }
    const objectName = values.object_name;
    const patternError = validateObjectPattern(objectName, values.object_type);
    if (patternError) {
      form.setFields([{ name: "object_name", errors: [patternError] }]);
      return;
    }
    const columns = cleanColumns(values.columns);
    if (values.object_type === "column" && columns.length === 0) {
      form.setFields([{ name: "columns", errors: ["列级策略至少需要一个授权列"] }]);
      return;
    }
    const input: PolicyInput = {
      id: editing?.id || generatePolicyID(),
      agent_id: agentID,
      datasource_id: datasourceID,
      object_type: values.object_type,
      object_name: objectName,
      action: values.object_type === "column" || values.object_type === "key_field" ? "allow" : values.action,
    };
    if (values.object_type === "column") input.columns = columns.join(",");
    if (values.object_type !== "key" && values.object_type !== "key_field" && values.row_filter?.trim()) input.row_filter = values.row_filter.trim();
    queueChange(editing ? { kind: "update", id: input.id, before: editing, after: input }
      : { kind: "create", id: input.id, after: input });
    setDrawerOpen(false);
    void message.success("变更已加入待提交清单");
  };

  const queueDelete = (policy: PolicyView) => {
    const pendingCreate = changes.find((change) => change.id === policy.id && change.kind === "create");
    if (pendingCreate) {
      setChanges((current) => current.filter((change) => change.id !== policy.id));
      return;
    }
    queueChange({ kind: "delete", id: policy.id, before: policy });
  };

  const commit = async () => {
    if (committingRef.current || changes.length === 0 || bindingBusy || !mountedRef.current) return;
    committingRef.current = true;
    setSaving(true);
    clearPreflight();
    try {
      const result = await submitPolicyChanges(changes, { agentID, datasourceID }, () => mountedRef.current);
      if (!result || !mountedRef.current) return;
      setChanges(result.pending);
      setReceipts(result.receipts);
      setPreviewOpen(false);
      const error = submissionError(result.receipts, locale);
      if (error) void message.error(error);
      else void message.success(`已成功提交 ${result.receipts.length} 项策略变更`);
    } finally {
      committingRef.current = false;
      if (mountedRef.current) {
        setSaving(false);
        // Never offer a stale row for re-selection if the refresh fails.
        void load();
      }
    }
  };

  const busy = saving || bindingBusy;
  const selectedDatasource = selection.datasource;
  const postgresScope = { agentID, datasourceID, dialect: selectedDatasource?.db_type };
  const scopeTarget = { ...postgresScope, database: selectedDatasource?.database, level: selection.agent?.level };
  const scopeUnavailable = scopeTargetError(scopeTarget) || (!canManageScope ? "请核对登录状态和策略管理权限。" : null);
  const tr = scopeTranslate(locale);
  const scopeActions = (row: PolicyView) => {
    if (scopeUnavailable || row.object_type !== "table") return null;
    const reason = scopePolicyError(row, scopeTarget);
    if (reason) return <small>{tr(reason)}</small>;
    return <Space size={4} wrap>
      <Button type="link" size="small" disabled={busy || loading || failed || changes.some(item => item.id === row.id)}
        onClick={() => setScopePolicy(row)}>{tr("按人过滤")}</Button>
      {canImportScope && <Button type="link" size="small" disabled={busy || loading || failed || changes.length > 0}
        onClick={() => setMigration(row)}>{tr("批量迁移")}</Button>}
    </Space>;
  };
  const columns: TableProps<PolicyView>["columns"] = [
    { title: "对象类型", dataIndex: "object_type", width: 150, render: (value: string) => <Tag color={objectTypeMeta[value as keyof typeof objectTypeMeta]?.color}>{configLabel(objectTypeMeta, value)}</Tag> },
    { title: "对象名", dataIndex: "object_name", width: 220, ellipsis: true, render: (value: string) => <code>{value}</code> },
    { title: "动作", dataIndex: "action", width: 90, render: (value: string) => <Tag color={policyActionMeta[value as keyof typeof policyActionMeta]?.color}>{configLabel(policyActionMeta, value)}</Tag> },
    { title: "授权列", dataIndex: "columns", width: 220, ellipsis: true, render: (value: string | null, row) => value || row.column_permissions?.filter((grant) => grant.usage === "output").map((grant) => grant.column_name).join(", ") || "—" },
    { title: "行过滤", key: "filter", ellipsis: true, render: (_: unknown, row) => scopeLabel(row.row_filter, locale) },
    { title: "操作", key: "action", width: ["mysql", "postgres"].includes(selectedDatasource?.db_type ?? "") ? 248 : 150, render: (_: unknown, row: PolicyView) => <Space size={4} wrap>
      {canManageTags && enrollmentColumns(row, postgresScope) &&
        <Button type="link" size="small" disabled={busy || loading || failed || changes.length > 0}
          onClick={() => setPostgresPolicy(row)}>
          {localeText("登记列授权", "Enroll column grants", locale)}
        </Button>}
      {selectedDatasource?.db_type === "mysql" && row.object_type === "column" && row.action === "allow" && <Button type="link" size="small" disabled={Boolean(changes.length) || saving || bindingBusy} onClick={() => void openMySQLBinding(row)}>登记列授权</Button>}
      {canManageTags && selectedDatasource?.db_type === "postgres" && row.object_type === "column" && row.action === "allow"
        && row.relation_binding_id && row.column_permissions?.some((grant) => grant.usage === "output")
        && <Button type="link" size="small" disabled={changes.length > 0 || saving} onClick={() => setTagPolicy(row)}>
          {localeText("数据标签", "Data tags", locale)}
        </Button>}
      {scopeActions(row)}
      {!isScopeFilter(row.row_filter) && <Button type="link" size="small" disabled={busy || loading || failed || changes.some(item => item.id === row.id && isScopeFilter(item.after?.row_filter))}
        icon={<EditOutlined />} onClick={() => openEdit(row)}>编辑</Button>}
      <Popconfirm title="加入待删除清单？" onConfirm={() => queueDelete(row)}
        okText={localeText("确认", "Confirm", locale)} cancelText={localeText("取消", "Cancel", locale)}
        description={isScopeFilter(row.row_filter) ? "此操作将删除整条表授权。其他允许规则可能继续放行且不再受本条按人过滤限制。" : undefined}>
        <Button type="link" danger size="small" disabled={busy || loading || failed} icon={<DeleteOutlined />}>删除</Button>
      </Popconfirm></Space> },
  ];

  const hasColumnPolicy = list.some((policy) => policy.object_type === "column") || changes.some((change) => change.after?.object_type === "column");

  return (
    <PageContainer title="权限" subtitle="配置 Agent 可访问的数据库对象与列级白名单" extra={<Space><Button icon={<SaveOutlined />} disabled={changes.length === 0 || busy} onClick={() => setPreviewOpen(true)}>提交变更 ({changes.length})</Button><Button type="primary" icon={<PlusOutlined />} disabled={!agentID || !datasourceID || busy} onClick={openCreate}>新增策略</Button></Space>}>
      <section className="cfg-scope-filter cfg-resource-scopes">
        <ResourcePicker title="Agent" placeholder="先选择 Agent" failure="Agent 加载失败" disabled={busy}
          resource={agents} selected={selection.agent} label={agent => agent.name || agent.id}
          onChange={agent => changeScope({ ...selection, agent })} />
        <ResourcePicker title="数据源" placeholder="再选择数据源" failure="数据源加载失败" disabled={busy}
          resource={datasources} selected={selection.datasource} label={source => `${source.name || source.id} · ${source.db_type}`}
          onChange={datasource => changeScope({ ...selection, datasource })} />
      </section>
      {!agentID || !datasourceID ? <div className="cfg-empty"><Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="先选择 Agent 与数据源" /></div> : <>
        {receipts.length > 0 && <SubmissionResult receipts={receipts} locale={locale}
          refresh={() => void load()} loading={loading} disabled={busy} />}
        <MCPScopeHelp target={scopeTarget} locale={locale} reason={scopeUnavailable}
          canImport={canImportScope} pending={changes.length > 0} />
        <div className="cfg-policy-search">
          <Input.Search allowClear aria-label="按对象名或策略 ID 搜索" placeholder="按对象名或策略 ID 搜索"
            disabled={busy} value={state.text} onChange={event => void policies.search(event.target.value)}
            onSearch={(value, _event, info) => { if (info?.source !== "clear") void policies.search(value, true); }} />
          <PageControls resource={policies} disabled={busy} />
          <PageError resource={policies} disabled={busy} failure="策略加载失败" />
        </div>
        {hasColumnPolicy && <Alert className="cfg-inline-alert" type={selectedDatasource?.db_type === "postgres" || selectedDatasource?.db_type === "mysql" || selectedDatasource?.db_type === "clickhouse" || selectedDatasource?.db_type === "milvus" ? "warning" : "error"} showIcon
          message={selectedDatasource?.db_type === "mysql" ? "MySQL 单表查询须完成列授权登记" : selectedDatasource?.db_type === "postgres" ? "列级策略要求 PostgreSQL B2 绑定器可用" : selectedDatasource?.db_type === "clickhouse" ? "ClickHouse query_analytics 必须同时配置精确表授权和显式列授权" : selectedDatasource?.db_type === "milvus" ? "Milvus search_vectors 必须同时配置精确 collection 授权和显式字段授权" : "当前数据源的列级授权尚无可验证路径"}
          description={selectedDatasource?.db_type === "mysql"
            ? "先配置独立目录账号，再提交同范围的表与列允许策略。对已保存的列策略登记输出列和引用列。目录无法确认时查询会拒绝。"
            : selectedDatasource?.db_type === "postgres"
            ? "B2 不可用时，带列级策略的 SELECT 会在执行前失败关闭；多表 JOIN、自连接、谓词和通配列不会退回表级授权。上线前请在目标数据源验证 B2 健康状态与拒绝审计。"
            : selectedDatasource?.db_type === "clickhouse"
              ? "表对象请填写 database.table，列策略使用相同对象；返回列和过滤列均须在白名单内。通用 query SQL 路径不适用于 ClickHouse 的受控查询。"
              : selectedDatasource?.db_type === "milvus"
                ? "表对象请填写 default.collection，列策略使用相同对象；向量字段和所有返回字段均须在白名单内。仅支持已验收的 Milvus 2.6.25 单机 TLS 模式。"
              : "保存列级策略后，相关 SELECT 会在执行前被拒绝；请使用表级策略及数据库账号最小权限，不要把离线预检当作执行许可。"} />}
        {!failed && <div className="cfg-table"><Table<PolicyView> rowKey="id" columns={columns} dataSource={list}
          loading={loading} pagination={false} scroll={{ x: 1_050 }}
          locale={{ emptyText: loading ? "加载中…" : state.text.trim() ? "没有匹配的策略" : "当前范围暂无策略" }} /></div>}
        {state.data && state.data.total > state.data.page_size && <div className="cfg-pagination">
          <PageControls resource={policies} disabled={busy} />
        </div>}
        <section className="cfg-scope-filter" style={{ display: "block", marginTop: 20 }}>
          <strong>SQL 策略离线预检</strong>
          <p>按已保存的策略解析对象并运行支持的静态规则；仅能明确拒绝或给出待验证结论，不连接业务库，也不执行 SQL。待提交变更不参与预检。</p>
          <Input.TextArea value={preflightSQL} onChange={(event) => { setPreflightSQL(event.target.value); clearPreflight(); }} rows={3} maxLength={16_384}
            placeholder={scopeTarget.dialect === "mysql" ? "SELECT id FROM customers LIMIT 10" : "SELECT id FROM public.customers LIMIT 10"} />
          <Button style={{ marginTop: 8 }} onClick={() => void runPreflight()} loading={preflightLoading} disabled={!preflightSQL.trim() || busy}>运行离线预检</Button>
          {preflightResult ? <Alert style={{ marginTop: 12 }} showIcon type={preflightResult.decision === "deny" ? "error" : "warning"}
            message={preflightResult.decision === "deny" ? "明确拒绝" : "尚不能确认允许"}
            description={<><div>{preflightResult.reason}{preflightResult.static_rule ? `（${preflightResult.static_rule}）` : ""}</div>
              {preflightResult.objects.map((object, index) => <div key={`${object.schema}.${object.table}.${index}`}>
                {object.schema ? `${object.schema}.` : ""}{object.table}：{object.state === "deny" ? "拒绝" : "表级候选通过"}；允许策略 {object.allow_policy_ids.join(", ") || "无"}；拒绝策略 {object.deny_policy_ids.join(", ") || "无"}
              </div>)}</>}
          /> : null}
        </section>
      </>}

      <Drawer open={drawerOpen} title={editing ? "编辑策略" : "新增策略"} width={540} destroyOnClose onClose={() => setDrawerOpen(false)} extra={<Button type="primary" onClick={() => void queueForm()}>加入待提交</Button>}>
        <Descriptions className="cfg-scope-summary" size="small" column={1} bordered><Descriptions.Item label="Agent">{agentID}</Descriptions.Item><Descriptions.Item label="数据源">{datasourceID}</Descriptions.Item></Descriptions>
        <Form<PolicyFormValues> className="cfg-form" form={form} layout="vertical" onValuesChange={(changed: Partial<PolicyFormValues>) => { if (changed.object_type === "column" || changed.object_type === "key_field") form.setFieldValue("action", "allow"); }}>
          <Form.Item name="object_type" label="对象类型" rules={[{ required: true }]}><Select options={Object.entries(objectTypeMeta).map(([value, meta]) => ({ value, label: meta.label }))} /></Form.Item>
          <Form.Item name="object_name" label="对象名" rules={[{ required: true, message: "请输入对象名" }]}><Input placeholder={objectType === "key_field" ? "db0:customers:1#phone" : objectType === "key" ? "db0:customers:1 / db0:customers:*" : "* / schema.* / schema.table / table"} /></Form.Item>
          <Form.Item name="action" label="动作" rules={[{ required: true }]}><Radio.Group disabled={objectType === "column" || objectType === "key_field"} options={Object.entries(policyActionMeta).map(([value, meta]) => ({ value, label: meta.label }))} /></Form.Item>
          {objectType === "column" ? <Alert className="cfg-form-note" type="info" showIcon message="列级策略只支持 allow，拒绝列请从白名单中移除" /> : null}
          {objectType === "key" ? <Alert className="cfg-form-note" type="info" showIcon message="键策略只适用于 Redis/Valkey；dbN 取自数据源。前缀末尾可用 *，拒绝规则优先。" /> : null}
          {objectType === "key_field" ? <Alert className="cfg-form-note" type="info" showIcon message="Hash 字段须逐个授权，并同时给同一精确键添加键策略；前缀键授权不会开放 Hash 字段。" /> : null}
          {objectType === "column" ? <Form.Item name="columns" label="授权列" rules={[{ required: true, type: "array", min: 1 }]}><Select mode="tags" tokenSeparators={[","]} placeholder="输入列名后回车" /></Form.Item> : null}
          {objectType !== "key" && objectType !== "key_field" ? <Form.Item name="row_filter" label="行过滤"><Input.TextArea autoSize={{ minRows: 2, maxRows: 5 }} /></Form.Item> : null}
        </Form>
      </Drawer>

      {migration && !scopeUnavailable && canImportScope && <MCPMigrationDrawer policy={migration} target={scopeTarget} locale={locale}
        disabled={busy || loading || failed || changes.length > 0} onBusy={setBindingBusy}
        onClose={refreshList => { setMigration(null); if (refreshList) void load(); }} />}
      {scopePolicy && !scopeUnavailable && <MCPScopeEditor policy={scopePolicy} target={scopeTarget} locale={locale}
        disabled={busy || loading || failed} onClose={() => setScopePolicy(null)}
        onQueue={input => {
          if (busy || loading || failed || changes.some(item => item.id === scopePolicy.id)) return;
          queueChange({ kind: "update", id: scopePolicy.id, before: scopePolicy, after: input });
          setScopePolicy(null);
          void message.success("变更已加入待提交清单");
        }} />}
      {postgresPolicy && <PostgresColumnEnrollment policy={postgresPolicy} scope={postgresScope} locale={locale}
        disabled={!canManageTags || busy || loading || failed || changes.length > 0}
        onBusy={setBindingBusy} onClose={() => setPostgresPolicy(null)}
        onRefresh={() => void load()} />}

      <Modal open={Boolean(mysqlBinding)} title="登记 MySQL 列授权" okText="登记到当前策略修订"
        okButtonProps={{ disabled: !mysqlOutput.length || Boolean(changes.length) || mysqlOutput.length + mysqlReference.length > 256 }}
        confirmLoading={bindingBusy} closable={!bindingBusy} maskClosable={!bindingBusy}
        cancelButtonProps={{ disabled: bindingBusy }} onCancel={() => { if (!bindingBusy) setMySQLBinding(null); }}
        onOk={() => void submitMySQLBinding()}>
        {mysqlBinding && <Form layout="vertical">
          <Descriptions size="small" column={1}><Descriptions.Item label="表">{mysqlBinding.policy.object_name}</Descriptions.Item></Descriptions>
          <Form.Item label="输出列" required>
            <Select aria-label="输出列" mode="multiple" options={mysqlBinding.columns.map(value => ({ value, label: value }))}
              value={mysqlOutput} disabled={bindingBusy} onChange={setMySQLOutput} />
          </Form.Item>
          <Form.Item label="引用列">
            <Select aria-label="引用列" mode="multiple" options={mysqlBinding.columns.map(value => ({ value, label: value }))}
              value={mysqlReference} disabled={bindingBusy} onChange={setMySQLReference} />
          </Form.Item>
          <p>输出列可在结果中显示。引用列可用于经过授权的过滤条件。登记后重新校验连接与问数。</p>
        </Form>}
      </Modal>
      {tagPolicy && <PolicyDataTags key={tagPolicy.id} policy={tagPolicy}
        onClose={() => setTagPolicy(null)}
        onApplied={() => { setTagPolicy(null); void load(); }} />}
      <Modal open={previewOpen} title="策略变更预览" width={720} okText="确认并串行提交"
        confirmLoading={saving} okButtonProps={{ disabled: !changes.length }}
        closable={!saving} maskClosable={!saving} cancelButtonProps={{ disabled: saving }}
        onOk={() => void commit()} onCancel={() => { if (!committingRef.current) setPreviewOpen(false); }}>
        <p>遇错即停，已提交的变更会保留。</p>
        {changes.some(item => isScopeFilter(item.before?.row_filter) || isScopeFilter(item.after?.row_filter)) &&
          <Alert className="cfg-inline-alert" type="warning" showIcon message="请核对 MCP 按人过滤变更。覆盖映射或删除整条授权后，其他允许规则可能扩大访问范围。列表已隐藏映射值。" />}
        {changes.some(removesDenial) && <Alert className="cfg-inline-alert" type="warning" showIcon
          message="移除拒绝规则可能扩大访问范围。请核对同一对象及通配范围的允许规则。" />}
        <div className="cfg-diff-list">{changes.map((change) => <div className="cfg-diff" key={change.id}>
          <Space direction="vertical" size={4}>
            <Tag color={change.kind === "delete" ? "error" : change.kind === "create" ? "success" : "processing"}>
              {change.kind === "create" ? "新增" : change.kind === "update" ? "修改" : "删除"}
            </Tag>
            <Button type="link" size="small" disabled={saving} onClick={() => {
              if (committingRef.current) return;
              setChanges(removePending(changes, change.id));
              if (changes.length === 1) setPreviewOpen(false);
            }}>移出待提交</Button>
          </Space>
          <code>{change.id}</code>
          <div><span>变更前</span><p>{policySummary(change.before, locale)}</p></div>
          <div><span>变更后</span><p>{policySummary(change.after, locale)}</p></div>
        </div>)}</div>
      </Modal>
    </PageContainer>
  );
}
