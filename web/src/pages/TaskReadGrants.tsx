import { CopyOutlined, PlusOutlined, ReloadOutlined, StopOutlined } from "@ant-design/icons";
import { Alert, AutoComplete, Button, DatePicker, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Table, Tag, Timeline, Typography, message } from "antd";
import type { TableProps } from "antd";
import dayjs, { type Dayjs } from "dayjs";
import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";

import { listAgents } from "@/api/agents";
import { authConfig, issueMCPDelegationToken, me, revokeMCPDelegationToken } from "@/api/auth";
import { listDatasources } from "@/api/datasources";
import {
  approveTaskReadGrantRequest, createTaskReadGrantRequest, getTaskReadGrantRequest, issueTaskReadGrantRequest,
  listTaskReadGrantRequests, listTaskReadGrants, rejectTaskReadGrantRequest, revokeTaskReadGrant,
} from "@/api/taskReadGrants";
import type { AdminView, AgentView, DatasourceView, TaskReadGrantInventoryStatus, TaskReadGrantRequestView, TaskReadGrantView } from "@/api/types";
import { PageContainer } from "@/components/PageContainer";
import { localeText, useLocaleStore } from "@/i18n/locale";

import { apiErrorMessage, copyText, formatDateTime } from "./config/utils";
import { TaskReadGrantReviewPolicyButton } from "./TaskReadGrantReviewPolicy";
import { approvalRows, requestState, reviewable, type ApprovalFilter } from "./taskApprovalInbox";

interface RequestFormValues {
  agent_id: string;
  datasource_id: string;
  sql: string;
  expires_at: Dayjs;
  max_uses: number;
  ticket_reference?: string;
}

function requestStatus(item: TaskReadGrantRequestView): { label: string; color: string } {
  return {
    revoked: { label: "已撤销", color: "default" },
    issued: { label: "已领取", color: "green" },
    rejected: { label: "已拒绝", color: "red" },
    expired: { label: "已过期", color: "default" },
    policy_changed: { label: "规则已变更", color: "default" },
    approved: { label: "待领取", color: "blue" },
    pending: { label: "待审批", color: "orange" },
  }[requestState(item, Date.now())];
}

const grantStatuses: Record<TaskReadGrantInventoryStatus, { label: string; color: string }> = {
  conditions_met: { label: "凭据条件满足", color: "blue" },
  revoked: { label: "已撤销", color: "default" },
  expired: { label: "已过期", color: "default" },
  exhausted: { label: "次数已用尽", color: "default" },
  workspace_paused: { label: "工作空间已暂停 Agent 访问", color: "orange" },
  workspace_unavailable: { label: "工作空间不可用", color: "orange" },
  agent_unavailable: { label: "Agent 不可用", color: "orange" },
  issuer_unavailable: { label: "签发者不可用", color: "orange" },
  datasource_unavailable: { label: "数据源不可用", color: "orange" },
};

export function TaskReadGrants() {
  const [params] = useSearchParams();
  const agentID = params.get("agent_id")?.trim() || undefined;
  return <TaskReadGrantList key={agentID} agentID={agentID} />;
}

function TaskReadGrantList({ agentID }: { agentID?: string }) {
  const [form] = Form.useForm<RequestFormValues>();
  const locale = useLocaleStore((state) => state.locale);
  const [requests, setRequests] = useState<TaskReadGrantRequestView[]>([]);
  const [filter, setFilter] = useState<ApprovalFilter>("all");
  const [ticket, setTicket] = useState("");
  const [clock, setClock] = useState(Date.now);
  const loadID = useRef(0);
  const detailID = useRef(0);
  const deciding = useRef(false);
  const [grants, setGrants] = useState<TaskReadGrantView[]>([]);
  const [principal, setPrincipal] = useState<AdminView | null>(null);
  const [agents, setAgents] = useState<AgentView[]>([]);
  const [datasources, setDatasources] = useState<DatasourceView[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [busyID, setBusyID] = useState("");
  const [reviewing, setReviewing] = useState<TaskReadGrantRequestView | null>(null);
  const [reviewLoading, setReviewLoading] = useState(false);
  const [oneTimeKey, setOneTimeKey] = useState("");
  const [delegationEnabled, setDelegationEnabled] = useState(false);
  const [delegationAgentID, setDelegationAgentID] = useState(agentID || "");
  const [jwtAudience, setJWTAudience] = useState("");
  const [credentialFormat, setCredentialFormat] = useState("legacy");
  const [delegationToken, setDelegationToken] = useState("");
  const [delegationExpiry, setDelegationExpiry] = useState("");
  const [issuingDelegation, setIssuingDelegation] = useState(false);
  const [revokeDelegationInput, setRevokeDelegationInput] = useState("");
  const [revokingDelegation, setRevokingDelegation] = useState(false);
  const idempotencyKey = useRef("");
  const mounted = useRef(true);
  const canReview = Boolean(principal?.permissions.includes("query.execute") && principal.permissions.includes("strategy.manage"));
  const reviewerID = canReview ? principal?.id : undefined;
  const canConfigureReview = canReview && Boolean(principal?.permissions.includes("role.manage"));
  const canAudit = Boolean(principal?.permissions.includes("audit.view"));
  const t = (zh: string, en: string) => localeText(zh, en, locale);

  const load = useCallback(async () => {
    const sequence = ++loadID.current;
    setLoading(true);
    setFailed(false);
    try {
      const current = await me();
      const reviewer = current.permissions.includes("strategy.manage");
      const canListResources = current.permissions.includes("datasource.manage");
      const [requestList, agentPage, datasourcePage, grantList] = await Promise.all([
        listTaskReadGrantRequests(agentID),
        canListResources ? listAgents({ page: 1, page_size: 100 }) : Promise.resolve({ list: [] as AgentView[] }),
        canListResources ? listDatasources({ page: 1, page_size: 100 }) : Promise.resolve({ list: [] as DatasourceView[] }),
        reviewer ? listTaskReadGrants(agentID) : Promise.resolve([]),
      ]);
      if (!mounted.current || sequence !== loadID.current) return;
      setPrincipal(current);
      if (!reviewer) setFilter(value => value === "mine" ? "all" : value);
      setClock(Date.now());
      setRequests(requestList || []);
      setReviewing(detail => {
        if (!detail) return null;
        const fresh = requestList?.find(item => item.id === detail.id && item.tenant_id === detail.tenant_id);
        if (!fresh || (detail.sql && (!reviewer || current.id === detail.requester_user_id))) return null;
        if (fresh.status !== detail.status || fresh.completed_approvals !== detail.completed_approvals ||
            fresh.review_policy_changed !== detail.review_policy_changed || fresh.can_review !== detail.can_review) return null;
        return detail;
      });
      setAgents(agentPage.list || []);
      setDatasources(datasourcePage.list || []);
      setGrants(grantList || []);
    } catch {
      if (mounted.current && sequence === loadID.current) {
        setFailed(true);
        setRequests([]);
        setGrants([]);
        setReviewing(null);
      }
    } finally {
      if (mounted.current && sequence === loadID.current) setLoading(false);
    }
  }, [agentID]);

  useEffect(() => {
    mounted.current = true;
    void load();
    void authConfig().then((config) => {
      if (mounted.current) {
        setDelegationEnabled(Boolean(config.human_delegation_enabled));
        setJWTAudience(config.delegation_jwt_audience || "");
      }
    }).catch(() => { if (mounted.current) setDelegationEnabled(false); });
    const refresh = () => { if (!deciding.current) void load(); };
    window.addEventListener("focus", refresh);
    return () => {
      mounted.current = false;
      ++loadID.current;
      ++detailID.current;
      window.removeEventListener("focus", refresh);
    };
  }, [load]);

  useEffect(() => {
    // Update at the next expiry, including an open decision dialog.
    let next = Infinity;
    for (const item of reviewing ? [...requests, reviewing] : requests) {
      const expiry = Date.parse(item.expires_at);
      if (expiry > clock) next = Math.min(next, expiry);
    }
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(() => setClock(Date.now()), Math.min(2_147_483_647, Math.max(1, next - Date.now() + 1)));
    return () => window.clearTimeout(timer);
  }, [requests, reviewing, clock]);

  const issueDelegation = async () => {
    const agentID = delegationAgentID.trim();
    if (!agentID || issuingDelegation) return;
    setIssuingDelegation(true);
    try {
      if (credentialFormat === "jwt" && !jwtAudience) return;
      const issued = await issueMCPDelegationToken(agentID, credentialFormat === "jwt" ? jwtAudience : undefined);
      if (!mounted.current) return;
      setDelegationToken(issued.token);
      setDelegationExpiry(issued.expires_at);
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, "签发 MCP 用户委托令牌失败"));
    } finally {
      if (mounted.current) setIssuingDelegation(false);
    }
  };

  const revokeDelegation = async () => {
    const token = revokeDelegationInput.trim();
    if (!token || revokingDelegation) return;
    setRevokingDelegation(true);
    try {
      await revokeMCPDelegationToken(token);
      if (mounted.current) {
        setRevokeDelegationInput("");
        void message.success("用户委托令牌已撤销");
      }
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, "撤销用户委托令牌失败"));
    } finally {
      if (mounted.current) setRevokingDelegation(false);
    }
  };

  const openCreate = () => {
    form.resetFields();
    form.setFieldsValue({ agent_id: agentID, expires_at: dayjs().add(1, "hour"), max_uses: 1 });
    idempotencyKey.current = crypto.randomUUID();
    setCreateOpen(true);
  };

  const submitCreate = async () => {
    let values: RequestFormValues;
    try { values = await form.validateFields(); } catch { return; }
    const now = dayjs();
    if (!values.expires_at.isAfter(now) || values.expires_at.isAfter(now.add(24, "hour"))) {
      void message.error("有效期必须在未来 24 小时内");
      return;
    }
    if (!Number.isInteger(values.max_uses) || values.max_uses < 1 || values.max_uses > 10) {
      void message.error("允许返回结果次数必须为 1–10");
      return;
    }
    setCreating(true);
    try {
      await createTaskReadGrantRequest({
        agent_id: values.agent_id.trim(), datasource_id: values.datasource_id.trim(),
        sql: values.sql, expires_at: values.expires_at.toISOString(),
        idempotency_key: idempotencyKey.current, max_uses: values.max_uses,
        ticket_reference: values.ticket_reference?.trim() || undefined,
      });
      if (!mounted.current) return;
      form.resetFields();
      setCreateOpen(false);
      void message.success(t("申请已提交，等待审批", "Request submitted for review"));
      void load();
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, "提交申请失败，可用同一申请重试"));
    } finally {
      if (mounted.current) setCreating(false);
    }
  };

  const review = async (item: TaskReadGrantRequestView, approve: boolean) => {
    if (deciding.current || loading || !item.sql || !reviewable(item, reviewerID, Date.now())) return;
    deciding.current = true;
    setBusyID(item.id);
    try {
      const current = await getTaskReadGrantRequest(item.id);
      if (!mounted.current) return;
      if (!reviewable(current, reviewerID, Date.now()) || !current.sql ||
          current.sql_sha256 !== item.sql_sha256 || current.sql !== item.sql ||
          current.review_policy_revision !== item.review_policy_revision || current.id !== item.id ||
          current.completed_approvals !== item.completed_approvals || current.ticket_reference !== item.ticket_reference) {
        setReviewing(null);
        void message.warning(t("审批条件已变化，请重新核对申请。", "Review conditions changed. Check the request again."));
        void load();
        return;
      }
      const revised = approve ? await approveTaskReadGrantRequest(item.id) : await rejectTaskReadGrantRequest(item.id);
      if (!mounted.current) return;
      setReviewing(null);
      if (revised.status === "pending") void message.success(t("本次审批已记录，等待另一位审批人", "Approval recorded. Waiting for a second approver."));
      if (revised.status === "approved") void message.success(t("审批全部完成，申请人可以领取密钥", "Review complete. The requester can claim the key."));
      if (revised.status === "rejected") void message.success(t("申请已拒绝", "Request rejected"));
      void load();
    } catch (error: unknown) {
      if (mounted.current) {
        setReviewing(null);
        void message.error(apiErrorMessage(error, "审批失败"));
        void load();
      }
    } finally {
      deciding.current = false;
      if (mounted.current) setBusyID("");
    }
  };

  const openReview = async (item: TaskReadGrantRequestView) => {
    const sequence = ++detailID.current;
    setReviewLoading(true);
    try {
      const detail = await getTaskReadGrantRequest(item.id);
      if (!mounted.current || sequence !== detailID.current || item.id !== detail.id || item.tenant_id !== detail.tenant_id) return;
      setReviewing(detail);
      if (item.can_review !== detail.can_review) void load();
    } catch (error: unknown) {
      if (!mounted.current || sequence !== detailID.current) return;
      void message.error(apiErrorMessage(error, "无法读取申请详情"));
      void load();
    } finally {
      if (mounted.current && sequence === detailID.current) setReviewLoading(false);
    }
  };

  const issue = async (item: TaskReadGrantRequestView) => {
    setBusyID(item.id);
    try {
      const grant = await issueTaskReadGrantRequest(item.id);
      if (!mounted.current) return;
      setOneTimeKey(grant.api_key || "");
      void load();
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, "领取失败，请刷新申请状态"));
    } finally {
      if (mounted.current) setBusyID("");
    }
  };

  const revokeByID = async (id: string) => {
    setBusyID(id);
    try {
      await revokeTaskReadGrant(id);
      if (!mounted.current) return;
      void message.success("授权已撤销，后续请求将被拒绝");
      void load();
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, "撤销失败，请刷新状态"));
      if (mounted.current) void load();
    } finally {
      if (mounted.current) setBusyID("");
    }
  };

  const currentTime = Date.now();
  const visibleRequests = approvalRows(requests, filter, reviewerID, ticket, currentTime);
  const canDecideNow = Boolean(!loading && reviewing?.sql && reviewable(reviewing, reviewerID, currentTime) &&
    requests.some(item => item.id === reviewing.id && item.tenant_id === reviewing.tenant_id &&
      reviewable(item, reviewerID, currentTime)));

  const requestColumns: TableProps<TaskReadGrantRequestView>["columns"] = [
    { title: "到期", dataIndex: "expires_at", width: 180, render: (value: string) => formatDateTime(value) },
    { title: t("风险与工单", "Risk and ticket"), width: 155, render: (_: unknown, item: TaskReadGrantRequestView) => <Space direction="vertical" size={2}>
      {item.risk_level === "high" && <Tag color="volcano">{t("高风险", "High risk")}</Tag>}
      {item.ticket_reference ? <code style={{ overflowWrap: "anywhere" }}>{item.ticket_reference}</code> : "—"}
    </Space> },
    { title: "状态", width: 95, render: (_: unknown, item: TaskReadGrantRequestView) => { const state = requestStatus(item); return <Tag color={state.color}>{state.label}</Tag>; } },
    { title: t("审批进度", "Approval progress"), width: 120, render: (_: unknown, item: TaskReadGrantRequestView) =>
      `${item.completed_approvals} / ${item.required_approvals}` },
    { title: "申请人", dataIndex: "requester_user_id", width: 155, ellipsis: true },
    { title: "Agent", dataIndex: "agent_id", width: 155, ellipsis: true },
    { title: "数据源", dataIndex: "datasource_id", width: 155, ellipsis: true },
    { title: "申请 ID", dataIndex: "id", width: 250, ellipsis: true, render: (value: string) => <code>{value}</code> },
    { title: "结果预算", width: 105, render: (_: unknown, item: TaskReadGrantRequestView) => item.max_uses == null ? "旧版不限次" : `${item.max_uses} 次` },
    { title: "授权 ID", dataIndex: "grant_id", width: 250, ellipsis: true, render: (value?: string) => value ? (canAudit ? <Link to={`/audit?task_grant_id=${encodeURIComponent(value)}`}>{value}</Link> : <code>{value}</code>) : "—" },
    { title: "操作", fixed: "right", width: 190, render: (_: unknown, item: TaskReadGrantRequestView) => {
      const canDecide = !loading && reviewable(item, reviewerID, Date.now());
      const canIssue = item.status === "approved" && !item.review_policy_changed && item.requester_user_id === principal?.id && Date.parse(item.expires_at) > Date.now();
      const canRevoke = item.status === "issued" && item.requester_user_id === principal?.id && Boolean(item.grant_id) && !item.grant_revoked_at && Date.parse(item.expires_at) > Date.now();
      return <Space size="small">
        <Button type="link" size="small" disabled={loading} loading={reviewLoading || busyID === item.id} onClick={() => void openReview(item)}>
          {canDecide ? t("核对并审批", "Review") : t("审批详情", "Review details")}
        </Button>
        {canIssue && <Button type="link" size="small" loading={busyID === item.id} onClick={() => void issue(item)}>领取密钥</Button>}
        {canRevoke && <Popconfirm title="立即撤销自己的任务授权？" onConfirm={() => void revokeByID(item.grant_id!)}><Button type="link" danger size="small" loading={busyID === item.grant_id}>撤销</Button></Popconfirm>}
      </Space>;
    } },
  ];

  const grantColumns: TableProps<TaskReadGrantView>["columns"] = [
    { title: "授权 ID", dataIndex: "id", width: 250, ellipsis: true, render: (value: string) => canAudit ? <Link to={`/audit?task_grant_id=${encodeURIComponent(value)}`}>{value}</Link> : <code>{value}</code> },
    { title: "Agent", dataIndex: "agent_id", width: 160, ellipsis: true },
    { title: "数据源", dataIndex: "datasource_id", width: 160, ellipsis: true },
    { title: "签发者", dataIndex: "issuer_user_id", width: 160, ellipsis: true },
    {
      title: "状态", width: 205,
      filters: Object.entries(grantStatuses).map(([value, state]) => ({ text: state.label, value })),
      onFilter: (value, grant) => grant.inventory_status === value,
      render: (_: unknown, grant: TaskReadGrantView) => {
        const state = grant.inventory_status && grantStatuses[grant.inventory_status];
        return <Tag color={state?.color}>{state?.label ?? "未知"}</Tag>;
      },
    },
    { title: "到期", dataIndex: "expires_at", width: 180, render: (value: string) => formatDateTime(value) },
    { title: "已用 / 上限", width: 110, render: (_: unknown, grant: TaskReadGrantView) => grant.max_uses == null ? "旧版不限次" : `${grant.used_count} / ${grant.max_uses}` },
    { title: "操作", fixed: "right", width: 100, render: (_: unknown, grant: TaskReadGrantView) =>
      <Popconfirm title="立即撤销这项临时授权？" description="已发出的密钥会失效。" onConfirm={() => void revokeByID(grant.id)}>
        <Button type="link" danger size="small" icon={<StopOutlined />} disabled={Boolean(grant.revoked_at) || grant.inventory_status === "expired" || grant.inventory_status === "exhausted"} loading={busyID === grant.id}>撤销</Button>
      </Popconfirm> },
  ];

  return <PageContainer title="任务授权" subtitle="申请人提交精确只读查询，按数据源规则完成审批后一次性领取密钥" extra={<Space wrap>
    <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void load()}>刷新</Button>
    {canConfigureReview && <TaskReadGrantReviewPolicyButton sources={datasources} tenantID={principal?.tenant_id ?? ""} onSaved={() => void load()} />}
    <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>新建申请</Button>
  </Space>}>
    {agentID && <Alert type="info" showIcon message={<Space><span>当前 Agent</span><code>{agentID}</code></Space>} action={<Link to="/task-read-grants">查看全部授权</Link>} style={{ marginBottom: 16 }} />}
    {delegationEnabled && <section style={{ marginBottom: 24 }}>
      <Typography.Title level={4}>MCP 用户身份委托</Typography.Title>
      <Alert type="info" showIcon message="Agent 密钥与用户令牌同时校验" description="为指定 Agent 签发 30 分钟内有效的用户令牌。它只用于 MCP 请求，不能登录控制台；退出登录、停用账号或撤销查询权限后立即失效。客户端需分别配置 Authorization: Bearer <Agent Key> 与 X-AgentSQL-User-Authorization: Bearer <用户令牌>。" style={{ marginBottom: 12 }} />
      <Space wrap>
        <AutoComplete style={{ width: 280 }} value={delegationAgentID} onChange={setDelegationAgentID} placeholder="选择或输入 Agent ID" options={agents.map((agent) => ({ value: agent.id, label: `${agent.name} (${agent.id})` }))} filterOption={(input, option) => String(option?.label || "").toLowerCase().includes(input.toLowerCase())} />
        {jwtAudience && <Select aria-label="令牌格式" style={{ width: 220 }} disabled={issuingDelegation} value={credentialFormat} onChange={setCredentialFormat}
          options={[{ value: "legacy", label: "常规委托（最长 30 分钟）" }, { value: "jwt", label: "JWT 委托（最长 5 分钟）" }]} />}
        <Button onClick={() => void issueDelegation()} loading={issuingDelegation} disabled={!delegationAgentID.trim()}>签发用户令牌</Button>
      </Space>
      {credentialFormat === "jwt" && <div style={{ marginTop: 12, overflowWrap: "anywhere" }}>
        <Typography.Text>目标服务</Typography.Text> <code>{jwtAudience}</code> · <a href="/api/v1/auth/delegation-jwks" target="_blank" rel="noreferrer">查看验签公钥（JWKS）</a>
      </div>}
      <Space wrap style={{ marginTop: 12 }}>
        <Input.Password style={{ width: 360 }} value={revokeDelegationInput} onChange={(event) => setRevokeDelegationInput(event.target.value)} placeholder="粘贴要撤销的用户令牌" autoComplete="off" />
        <Button danger icon={<StopOutlined />} loading={revokingDelegation} disabled={!revokeDelegationInput.trim()} onClick={() => void revokeDelegation()}>撤销令牌</Button>
      </Space>
    </section>}
    <Alert type="info" showIcon message="授权范围仍受原策略约束" description={<span>每个数据源可要求一位或两位独立审批人，并限制有效期和结果次数。临时密钥只允许一条精确匹配的简单 SELECT。预算在返回结果前扣减，原 Agent 的权限、规则、脱敏和审计继续逐次生效。先在 <Link to="/onboarding">接入向导</Link>检查配置。</span>} style={{ marginBottom: 16 }} />
    {failed && <Alert type="error" showIcon message="授权流程加载失败" description="检查账号的查询执行权限及服务状态。" action={<Button size="small" onClick={() => void load()}>重试</Button>} style={{ marginBottom: 16 }} />}
    <Typography.Title level={4}>授权申请</Typography.Title>
    <Space wrap style={{ marginBottom: 12 }}>
      <Select<ApprovalFilter> aria-label={t("筛选授权申请", "Filter grant requests")} value={filter} style={{ width: 180 }} onChange={setFilter}
        options={[
          { value: "all", label: t("全部申请", "All requests") },
          ...(canReview ? [{ value: "mine" as const, label: t("待我审批", "Awaiting my review") }] : []),
          { value: "pending", label: t("待审批", "Pending review") },
          { value: "approved", label: t("待领取", "Ready to claim") },
          { value: "issued", label: t("已领取", "Claimed") },
          { value: "rejected", label: t("已拒绝", "Rejected") },
          { value: "expired", label: t("已过期", "Expired") },
          { value: "policy_changed", label: t("规则已变更", "Policy changed") },
          { value: "revoked", label: t("已撤销", "Revoked") },
        ]} />
      <Input allowClear value={ticket} onChange={event => setTicket(event.target.value)} style={{ width: 200 }}
        aria-label={t("按外部工单筛选", "Filter by external ticket")} placeholder={t("按外部工单筛选", "Filter by external ticket")} />
      {filter === "mine" && <Typography.Text type="secondary">{t("按到期时间从早到晚排列。打开详情后会再次核对审批资格。", "Earliest deadlines first. Eligibility is checked again when you open a request.")}</Typography.Text>}
    </Space>
    <div className="cfg-table"><Table<TaskReadGrantRequestView> key={filter + ticket} rowKey="id" columns={requestColumns} dataSource={visibleRequests} loading={loading} pagination={{ pageSize: 20, showSizeChanger: false }} scroll={{ x: 1_540 }} /></div>
    {canReview && <><Typography.Title level={4} style={{ marginTop: 28 }}>已签发授权</Typography.Title>
      <Typography.Paragraph type="secondary">此处显示最近一次刷新时的凭据状态。查询仍按当时的权限和策略校验。</Typography.Paragraph>
      <div className="cfg-table">
        <Table<TaskReadGrantView>
          rowKey="id"
          columns={grantColumns}
          dataSource={grants}
          loading={loading}
          locale={{
            filterConfirm: localeText("应用筛选", "Apply filters", locale),
            filterReset: localeText("重置筛选", "Reset filters", locale),
          }}
          pagination={{ pageSize: 20, showSizeChanger: false }}
          scroll={{ x: 1_215 }}
        />
      </div></>}

    <Modal open={Boolean(reviewing)} title={t("任务授权审批详情", "Task grant review")} width={700} destroyOnClose maskClosable={false} onCancel={() => setReviewing(null)} footer={<Space>
      <Button onClick={() => setReviewing(null)}>{t("关闭", "Close")}</Button>
      {canDecideNow && reviewing && <>
        <Button danger loading={busyID === reviewing.id} onClick={() => void review(reviewing, false)}>{t("拒绝", "Reject")}</Button>
        <Button type="primary" loading={busyID === reviewing.id} onClick={() => void review(reviewing, true)}>{t("确认 SQL 后批准", "Approve after checking SQL")}</Button>
      </>}
    </Space>}>
      {reviewing && <Space direction="vertical" style={{ width: "100%" }}>
        <Typography.Text>申请人：<code>{reviewing.requester_user_id}</code></Typography.Text>
        <Typography.Text>Agent：<code>{reviewing.agent_id}</code>　数据源：<code>{reviewing.datasource_id}</code></Typography.Text>
        <Typography.Text>有效期至：{formatDateTime(reviewing.expires_at)}</Typography.Text>
        {reviewing.ticket_reference && <Typography.Text>{t("外部工单编号", "External ticket reference")} <code>{reviewing.ticket_reference}</code></Typography.Text>}
        {requestState(reviewing, currentTime) === "expired" && <Alert type="warning" showIcon message={t("已过期", "Expired")} />}
        <Typography.Text>结果预算：{reviewing.max_uses == null ? "旧版不限次" : `${reviewing.max_uses} 次`}</Typography.Text>
        <Typography.Text>{t("审批进度", "Approval progress")} {reviewing.completed_approvals} / {reviewing.required_approvals}</Typography.Text>
        {reviewing.review_policy_changed && <Alert type="warning" showIcon message={t("审批规则已变更，请按当前规则重新提交。", "The approval policy changed. Submit a new request under the current policy.")} />}
        <Timeline items={(reviewing.review_timeline ?? []).map((step) => ({
          color: step.decision === "approved" ? "green" : "red",
          children: <>{formatDateTime(step.created_at)} · {step.reviewer_user_id} · {step.decision === "approved" ? t("批准", "Approved") : t("拒绝", "Rejected")}</>,
        }))} />
        {reviewing.sql && <>
          <Typography.Text strong>申请的精确 SQL</Typography.Text>
          <Input.TextArea value={reviewing.sql} rows={6} readOnly aria-label="申请的精确 SQL" />
        </>}
        <Typography.Text type="secondary">SQL SHA-256：<code>{reviewing.sql_sha256}</code></Typography.Text>
        {canDecideNow && <Alert type="warning" showIcon message="只批准已经核对的查询" description="完成规定的审批步骤后，仅申请人可领取一次展示的密钥。请同时核对有效期与结果预算。" />}
      </Space>}
    </Modal>

    <Modal open={createOpen} title="申请临时只读授权" width={700} destroyOnClose maskClosable={false} onCancel={() => setCreateOpen(false)} footer={[
      <Button key="cancel" onClick={() => setCreateOpen(false)}>取消</Button>,
      <Button key="create" type="primary" loading={creating} onClick={() => void submitCreate()}>提交审批</Button>,
    ]}>
      <Form<RequestFormValues> form={form} layout="vertical">
        <Form.Item name="agent_id" label="Agent ID" rules={[{ required: true, whitespace: true }]}>
          <AutoComplete disabled={Boolean(agentID)} placeholder="选择或输入 Agent ID" options={agents.map((agent) => ({ value: agent.id, label: `${agent.name} (${agent.id})` }))} filterOption={(input, option) => String(option?.label || "").toLowerCase().includes(input.toLowerCase())} />
        </Form.Item>
        <Form.Item name="datasource_id" label="数据源 ID" rules={[{ required: true, whitespace: true }]}>
          <AutoComplete placeholder="选择或输入数据源 ID" options={datasources.map((source) => ({ value: source.id, label: `${source.name} (${source.id})` }))} filterOption={(input, option) => String(option?.label || "").toLowerCase().includes(input.toLowerCase())} />
        </Form.Item>
        <Form.Item name="sql" label="唯一允许的 SQL" rules={[{ required: true, whitespace: true }]} extra="原始 SQL 文本必须精确匹配；空格、大小写或参数变化都会被拒绝。当前只接受简单 SELECT。">
          <Input.TextArea rows={5} placeholder="SELECT id FROM public.orders WHERE id = 1 LIMIT 1" />
        </Form.Item>
        <Form.Item name="ticket_reference" label={t("外部工单编号", "External ticket reference")}
          rules={[{ pattern: /^[A-Z][A-Z0-9_]{1,29}-[1-9][0-9]{0,11}$/ }]}
          extra={t("高风险数据源必须填写工单编号，有效期最多 10 分钟，结果预算为 1 次。", "High-risk sources require a ticket, up to 10 minutes of validity, and one result.")}>
          <Input placeholder="OPS-42" maxLength={43} />
        </Form.Item>
        <Form.Item name="expires_at" label="到期时间" rules={[{ required: true }]}><DatePicker showTime className="cfg-full-width" /></Form.Item>
        <Form.Item name="max_uses" label="最多返回结果次数" rules={[{ required: true, type: "number", min: 1, max: 10 }]} extra="默认 1 次，允许 1–10 次。结果通过审计后、返回给客户端前扣减；网络中断或进程异常可能消耗一次。">
          <InputNumber min={1} max={10} precision={0} className="cfg-full-width" />
        </Form.Item>
      </Form>
    </Modal>

    <Modal open={Boolean(oneTimeKey)} title="保存临时 Key" closable={false} maskClosable={false} footer={<Button type="primary" onClick={() => setOneTimeKey("")}>我已妥善保存</Button>}>
      <Alert type="warning" showIcon message="密钥只显示一次" description="关闭后无法再次查看。请放在目标客户端的安全凭据配置中，到期或撤销后立即失效。" />
      <div className="cfg-credential-value" style={{ marginTop: 16 }}><code>{oneTimeKey}</code><Button icon={<CopyOutlined />} onClick={() => void copyText(oneTimeKey).then(() => { void message.success("临时 Key 已复制"); }).catch(() => { void message.error("复制失败，请手动选择密钥"); })}>复制</Button></div>
      <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>该 Key 只能调用 MCP 的 query 工具，领取只展示一次；调用次数遵守申请时的结果预算。使用前请确认原 Agent 对目标对象已有只读权限。</Typography.Paragraph>
    </Modal>
    <Modal open={Boolean(delegationToken)} title="保存 MCP 用户令牌" closable={false} maskClosable={false} footer={<Button type="primary" onClick={() => { setDelegationToken(""); setDelegationExpiry(""); }}>我已妥善保存</Button>}>
      <Alert type="warning" showIcon message="此令牌仅在本窗口展示" description={`有效期至 ${formatDateTime(delegationExpiry)}。请只放入可信 MCP 客户端的安全凭据配置；退出控制台后会失效。`} />
      <div className="cfg-credential-value" style={{ marginTop: 16 }}><code>{delegationToken}</code><Button icon={<CopyOutlined />} onClick={() => void copyText(delegationToken).then(() => { void message.success("用户令牌已复制"); }).catch(() => { void message.error("复制失败，请手动选择令牌"); })}>复制</Button></div>
      <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>令牌只适用于所选 Agent，不能代替 Agent API Key，且不能访问控制台 API。</Typography.Paragraph>
    </Modal>
  </PageContainer>;
}
