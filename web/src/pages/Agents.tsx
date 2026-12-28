import { CopyOutlined, DeleteOutlined, EditOutlined, KeyOutlined, PlusOutlined } from "@ant-design/icons";
import { Alert, Button, DatePicker, Drawer, Form, Input, InputNumber, Modal, Pagination, Popconfirm, Radio, Space, Steps, Table, Tag, message } from "antd";
import type { TableProps } from "antd";
import dayjs, { type Dayjs } from "dayjs";
import { useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";

import { createAgent, deleteAgent, listAgents, revokeAgentKey, rotateAgentKey, updateAgent } from "@/api/agents";
import { me } from "@/api/auth";
import type { AdminView, AgentCreateInput, AgentUpdateInput, AgentView } from "@/api/types";
import { PageContainer } from "@/components/PageContainer";
import { agentLevelMeta, agentStatusMeta, configLabel } from "@/constants/labels";
import { localeText, useLocaleStore } from "@/i18n/locale";

import { AgentAccessCeiling } from "./agents/AgentAccessCeiling";
import { AccessReviewButton } from "./agents/AccessReview";
import { AgentEffectiveAccess } from "./agents/AgentEffectiveAccess";
import { apiErrorMessage, copyText, formatDateTime, httpStatus, isCanceled } from "./config/utils";

interface AgentFormValues {
  id: string;
  name: string;
  owner?: string;
  level: "readonly" | "dml" | "ddl";
  status: "active" | "disabled";
  expires_at?: Dayjs | null;
}

function CredentialCard({ apiKey }: { apiKey: string }) {
  const copy = async () => {
    try {
      await copyText(apiKey);
      void message.success("API Key 已复制");
    } catch {
      void message.error("复制失败，请手动选择密钥");
    }
  };
  return (
    <div className="cfg-credential">
      <Alert type="warning" showIcon message="密钥仅展示这一次，关闭后无法再查看，请立即妥善保存" />
      <div className="cfg-credential-value"><code>{apiKey || "密钥未返回"}</code><Button icon={<CopyOutlined />} disabled={!apiKey} onClick={() => void copy()}>复制</Button></div>
    </div>
  );
}

export function Agents() {
  const locale = useLocaleStore((state) => state.locale);
  const tr = (zh: string, en: string) => localeText(zh, en, locale);
  const [principal, setPrincipal] = useState<AdminView | null>(null);
  const [createForm] = Form.useForm<AgentFormValues>();
  const [editForm] = Form.useForm<AgentFormValues>();
  const [list, setList] = useState<AgentView[]>([]);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createStep, setCreateStep] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [credential, setCredential] = useState("");
  const [editing, setEditing] = useState<AgentView | null>(null);
  const [inspecting, setInspecting] = useState<AgentView | null>(null);
  const [rotation, setRotation] = useState<AgentView | null>(null);
  const [graceMinutes, setGraceMinutes] = useState(0);
  const [keyExpiry, setKeyExpiry] = useState<Dayjs | null>(null);
  const [credentialOwner, setCredentialOwner] = useState("");
  const [rotatingID, setRotatingID] = useState("");
  const [deletingID, setDeletingID] = useState("");
  const mountedRef = useRef(true);
  const requestRef = useRef(0);
  const controllerRef = useRef<AbortController | null>(null);

  const load = useCallback(async () => {
    controllerRef.current?.abort();
    const controller = new AbortController();
    const sequence = ++requestRef.current;
    controllerRef.current = controller;
    setLoading(true);
    setFailed(false);
    try {
      const response = await listAgents({ page, page_size: pageSize }, controller.signal);
      if (!mountedRef.current || controller.signal.aborted || sequence !== requestRef.current) return;
      setList(response.list || []);
      setTotal(Number.isFinite(response.total) ? Math.max(0, response.total) : 0);
    } catch (error: unknown) {
      if (!controller.signal.aborted && !isCanceled(error) && mountedRef.current) setFailed(true);
    } finally {
      if (controllerRef.current === controller) controllerRef.current = null;
      if (mountedRef.current && sequence === requestRef.current) setLoading(false);
    }
  }, [page, pageSize]);

  useEffect(() => {
    mountedRef.current = true;
    void load();
    return () => {
      mountedRef.current = false;
      controllerRef.current?.abort();
      requestRef.current += 1;
    };
  }, [load]);

  useEffect(() => {
    let active = true;
    void me().then((current) => {
      if (active) setPrincipal(current);
    }).catch(() => { if (active) setPrincipal(null); });
    return () => { active = false; };
  }, []);

  const openCreate = () => {
    createForm.resetFields();
    createForm.setFieldsValue({ level: "readonly", status: "active" });
    setCredential("");
    setCreateStep(0);
    setCreateOpen(true);
  };

  const submitCreate = async () => {
    let values: AgentFormValues;
    try {
      values = await createForm.validateFields();
    } catch {
      return;
    }
    const input: AgentCreateInput = {
      id: values.id,
      name: values.name.trim(),
      level: values.level,
      status: "active",
    };
    if (values.owner?.trim()) input.owner = values.owner.trim();
    if (values.expires_at) input.expires_at = values.expires_at.toISOString();
    setSubmitting(true);
    try {
      const created = await createAgent(input);
      if (!mountedRef.current) return;
      setCredential(created.api_key || "");
      setCreateStep(1);
      void message.success("Agent 已创建");
      void load();
    } catch (error: unknown) {
      if (httpStatus(error) === 409) void message.error("Agent 已存在");
      else void message.error(apiErrorMessage(error, "创建 Agent 失败"));
    } finally {
      if (mountedRef.current) setSubmitting(false);
    }
  };

  const openEdit = (agent: AgentView) => {
    setEditing(agent);
    editForm.setFieldsValue({
      id: agent.id,
      name: agent.name,
      owner: agent.owner || undefined,
      level: agent.level as AgentFormValues["level"],
      status: agent.status as AgentFormValues["status"],
      expires_at: agent.expires_at ? dayjs(agent.expires_at) : null,
    });
  };

  const submitEdit = async () => {
    if (!editing) return;
    let values: AgentFormValues;
    try {
      values = await editForm.validateFields();
    } catch {
      return;
    }
    const input: AgentUpdateInput = {};
    if (values.name.trim() !== editing.name) input.name = values.name.trim();
    if ((values.owner || "").trim() !== (editing.owner || "")) input.owner = (values.owner || "").trim();
    if (values.level !== editing.level) input.level = values.level;
    if (values.status !== editing.status) input.status = values.status;
    const expires = values.expires_at?.toISOString() || null;
    if (expires !== (editing.expires_at || null)) input.expires_at = expires;
    if (Object.keys(input).length === 0) {
      setEditing(null);
      return;
    }
    setSubmitting(true);
    try {
      await updateAgent(editing.id, input);
      if (!mountedRef.current) return;
      setEditing(null);
      void message.success("Agent 已更新");
      void load();
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, "更新 Agent 失败"));
    } finally {
      if (mountedRef.current) setSubmitting(false);
    }
  };

  const rotate = async (agent: AgentView) => {
    const ownerID = credentialOwner.trim();
    if ((ownerID || agent.credential?.owner_user_id) && (!ownerID || !keyExpiry || !keyExpiry.isAfter(dayjs()) || keyExpiry.isAfter(dayjs().add(24, "hour")))) {
      void message.error(tr("请填写目录用户 ID，并选择未来 24 小时内的密钥到期时间。", "Enter a directory user ID and a key expiry within the next 24 hours."));
      return;
    }
    setRotatingID(agent.id);
    try {
      const updated = await rotateAgentKey(agent.id, agent.credential ? {
        revision: agent.credential.revision,
        grace_seconds: ownerID ? 0 : graceMinutes * 60,
        expires_at: keyExpiry?.toISOString(),
        owner_user_id: ownerID || undefined,
      } : undefined);
      if (!mountedRef.current) return;
      setCredential(updated.api_key || "");
      setRotation(null);
      void load();
      void message.success(tr("API Key 已轮换", "API key rotated"));
    } catch (error: unknown) {
      if (httpStatus(error) === 409) {
        setRotation(null);
        void load();
      }
      void message.error(apiErrorMessage(error, tr("轮换密钥失败", "Could not rotate the API key")));
    } finally {
      if (mountedRef.current) setRotatingID("");
    }
  };

  const revoke = async (agent: AgentView, scope: "previous" | "all") => {
    if (!agent.credential) return;
    setRotatingID(agent.id);
    try {
      await revokeAgentKey(agent.id, agent.credential.revision, scope);
      if (mountedRef.current) void message.success(tr("密钥已撤销", "API key revoked"));
    } catch (error: unknown) {
      void message.error(apiErrorMessage(error, tr("撤销密钥失败", "Could not revoke the API key")));
    } finally {
      if (mountedRef.current) {
        setRotatingID("");
        void load();
      }
    }
  };

  const remove = async (agent: AgentView) => {
    setDeletingID(agent.id);
    try {
      await deleteAgent(agent.id);
      if (!mountedRef.current) return;
      void message.success("Agent 已删除");
      if (list.length === 1 && page > 1) setPage((value) => value - 1);
      else void load();
    } catch (error: unknown) {
      if (httpStatus(error) === 409) void message.error("该 Agent 仍配置了权限策略，请先在权限页移除后再删除");
      else void message.error(apiErrorMessage(error, "删除 Agent 失败"));
    } finally {
      if (mountedRef.current) setDeletingID("");
    }
  };

  const columns: TableProps<AgentView>["columns"] = [
    { title: "ID", dataIndex: "id", width: 150, ellipsis: true, render: (value: string) => <code>{value}</code> },
    { title: "名称", dataIndex: "name", width: 150, ellipsis: true },
    { title: "负责人", dataIndex: "owner", width: 120, render: (value: string | null) => value || "—" },
    { title: "级别", dataIndex: "level", width: 120, render: (value: string) => <Tag color={agentLevelMeta[value as keyof typeof agentLevelMeta]?.color}>{configLabel(agentLevelMeta, value)}</Tag> },
    { title: "状态", dataIndex: "status", width: 90, render: (value: string) => <Tag color={agentStatusMeta[value as keyof typeof agentStatusMeta]?.color}>{configLabel(agentStatusMeta, value)}</Tag> },
    { title: "过期时间", dataIndex: "expires_at", width: 180, render: (value: string | null) => formatDateTime(value, "永不过期") },
    { title: tr("API Key 状态", "API key status"), key: "credential", width: 220, render: (_, agent) => {
      const key = agent.credential;
      if (!key) return "—";
      if (key.revoked_at) return <Tag color="red">{tr("已撤销", "Revoked")}</Tag>;
      if (key.expires_at && Date.parse(key.expires_at) <= Date.now()) return <Tag color="orange">{tr("已过期", "Expired")}</Tag>;
      return <Space direction="vertical" size={2}>
        {formatDateTime(key.expires_at, tr("无独立到期时间", "No key-specific expiry"))}
        {key.owner_user_id && <span>{tr("目录凭据所有者", "Directory credential owner")} <code>{key.owner_user_id}</code></span>}
        {key.previous_expires_at && Date.parse(key.previous_expires_at) > Date.now() && <Tag>{tr("旧密钥保留至", "Previous key until")} {formatDateTime(key.previous_expires_at)}</Tag>}
      </Space>;
    } },
    { title: "创建时间", dataIndex: "created_at", width: 180, render: (value: string) => formatDateTime(value) },
    {
      title: "操作", key: "action", fixed: "right", width: 300,
      render: (_: unknown, agent: AgentView) => <Space size={6} wrap>
        {principal?.permissions.includes("strategy.manage") && <Button type="link" size="small" onClick={() => setInspecting(agent)}>{tr("有效权限", "Effective access")}</Button>}
        {principal?.permissions.includes("query.execute") && <Link to={`/task-read-grants?agent_id=${encodeURIComponent(agent.id)}`}>临时授权</Link>}
        {principal?.permissions.includes("audit.view") && <Link to={`/audit?agent_id=${encodeURIComponent(agent.id)}`}>访问审计</Link>}
        <Button type="link" size="small" icon={<EditOutlined />} onClick={() => openEdit(agent)}>编辑</Button>
        <Button type="link" size="small" icon={<KeyOutlined />} loading={rotatingID === agent.id}
          disabled={Boolean(agent.credential?.owner_user_id) && !principal?.permissions.includes("user.manage")}
          onClick={() => { setGraceMinutes(0); setKeyExpiry(null); setCredentialOwner(agent.credential?.owner_user_id || ""); setRotation(agent); }}>{tr("轮换", "Rotate")}</Button>
        {agent.credential?.previous_expires_at && Date.parse(agent.credential.previous_expires_at) > Date.now() &&
          <Popconfirm title={tr("立即撤销旧密钥？", "Revoke the previous key now?")} onConfirm={() => revoke(agent, "previous")}>
            <Button type="link" size="small" disabled={rotatingID === agent.id}>{tr("撤销旧密钥", "Revoke previous")}</Button>
          </Popconfirm>}
        {agent.credential && !agent.credential.revoked_at &&
          <Popconfirm title={tr("立即撤销此 Agent 的现行与旧密钥？", "Revoke this Agent’s current and previous keys?")} onConfirm={() => revoke(agent, "all")}>
            <Button type="link" danger size="small" disabled={rotatingID === agent.id}>{tr("撤销密钥", "Revoke keys")}</Button>
          </Popconfirm>}
        <Popconfirm title="确认删除该 Agent？" onConfirm={() => void remove(agent)}>
          <Button type="link" danger size="small" icon={<DeleteOutlined />} loading={deletingID === agent.id}>删除</Button>
        </Popconfirm>
      </Space>,
    },
  ];

  return (
    <PageContainer title="Agent 权限中心" subtitle="设置权限上限，管理 Agent 凭证、临时授权及访问审计" extra={<Space wrap>{principal && <AccessReviewButton key={JSON.stringify([principal.tenant_id,principal.id,principal.permissions])} principal={principal} />}<Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>新建 Agent</Button></Space>}>
      <AgentAccessCeiling canManage={Boolean(principal?.permissions.includes("tenant.manage"))} canAudit={Boolean(principal?.permissions.includes("audit.view"))} />
      {failed ? <Alert className="cfg-inline-alert" type="error" showIcon message="Agent 列表加载失败" action={<Button size="small" onClick={() => void load()}>重试</Button>} /> : null}
      <div className="cfg-table"><Table<AgentView> rowKey="id" columns={columns} dataSource={list} loading={loading} pagination={false} scroll={{ x: 1_480 }} /></div>
      <div className="cfg-pagination"><Pagination current={page} pageSize={pageSize} total={total} pageSizeOptions={[20, 50, 100]} showSizeChanger onChange={(next, size) => { setPageSize(size); setPage(size !== pageSize ? 1 : next); }} /></div>

      <Drawer open={Boolean(inspecting)} title={inspecting ? `${tr("有效权限", "Effective access")} · ${inspecting.name}` : tr("有效权限", "Effective access")}
        width="min(860px, 100vw)" onClose={() => setInspecting(null)}>
        {inspecting && <AgentEffectiveAccess tenantID={principal?.tenant_id} key={inspecting.id} agentID={inspecting.id} permissions={principal?.permissions ?? []} />}
      </Drawer>
      <Modal open={createOpen} title="新建 Agent" width={620} destroyOnClose maskClosable={false} onCancel={() => { setCreateOpen(false); setCredential(""); }} footer={createStep === 0 ? [<Button key="cancel" onClick={() => setCreateOpen(false)}>取消</Button>, <Button key="submit" type="primary" loading={submitting} onClick={() => void submitCreate()}>创建并生成密钥</Button>] : [<Button key="done" type="primary" onClick={() => { setCreateOpen(false); setCredential(""); }}>我已妥善保存</Button>]}>
        <Steps current={createStep} items={[{ title: "基本信息" }, { title: "保存凭证" }]} />
        {createStep === 0 ? <Form<AgentFormValues> className="cfg-form" form={createForm} layout="vertical">
          <Form.Item name="id" label="Agent ID" rules={[{ required: true }, { pattern: /^[a-z0-9_-]+$/, message: "仅允许小写字母、数字、下划线和连字符" }]}><Input placeholder="reporting-agent" /></Form.Item>
          <Form.Item name="name" label="名称" rules={[{ required: true, whitespace: true }]}><Input /></Form.Item>
          <Form.Item name="owner" label="负责人"><Input /></Form.Item>
          <Form.Item name="level" label="能力档位" rules={[{ required: true }]}><Radio.Group options={Object.entries(agentLevelMeta).map(([value, meta]) => ({ value, label: meta.label }))} /></Form.Item>
          <p className="cfg-form-help">只读仅允许查询；读写可执行 DML；结构档位可提交 DDL，所有请求仍须通过规则与对象权限。</p>
          <Form.Item name="expires_at" label="过期时间"><DatePicker showTime allowClear className="cfg-full-width" /></Form.Item>
        </Form> : <CredentialCard apiKey={credential} />}
      </Modal>

      <Drawer open={editing !== null} title="编辑 Agent" width={520} destroyOnClose onClose={() => setEditing(null)} extra={<Button type="primary" loading={submitting} onClick={() => void submitEdit()}>保存</Button>}>
        <Form<AgentFormValues> form={editForm} layout="vertical">
          <Form.Item name="id" label="Agent ID"><Input disabled /></Form.Item>
          <Form.Item name="name" label="名称" rules={[{ required: true, whitespace: true }]}><Input /></Form.Item>
          <Form.Item name="owner" label="负责人"><Input /></Form.Item>
          <Form.Item name="level" label="能力档位" rules={[{ required: true }]}><Radio.Group options={Object.entries(agentLevelMeta).map(([value, meta]) => ({ value, label: meta.label }))} /></Form.Item>
          <p className="cfg-form-help">能力档位决定可用语句范围，对象级授权请在权限页配置。</p>
          <Form.Item name="status" label="状态" rules={[{ required: true }]}><Radio.Group options={Object.entries(agentStatusMeta).map(([value, meta]) => ({ value, label: meta.label }))} /></Form.Item>
          <Form.Item name="expires_at" label="过期时间"><DatePicker showTime allowClear className="cfg-full-width" /></Form.Item>
        </Form>
      </Drawer>

      <Modal open={rotation !== null} title={tr("轮换 API Key", "Rotate API key")} onCancel={() => setRotation(null)}
        okText={tr("生成新密钥", "Generate a new key")} confirmLoading={Boolean(rotatingID)} maskClosable={false}
        onOk={() => rotation && rotate(rotation)}>
        {rotation?.credential ? <Form layout="vertical">
          {principal?.permissions.includes("user.manage") && <Form.Item
            label={tr("目录凭据所有者 ID", "Directory credential owner ID")}
            extra={tr("填写 ID 可签发有效期最多 24 小时的工作负载密钥。停用该目录用户时自动撤销。", "Enter an ID to issue a workload key for up to 24 hours. Disabling that directory user revokes the key.")}>
            <Input maxLength={128} value={credentialOwner} onChange={(event) => setCredentialOwner(event.target.value)} />
          </Form.Item>}
          <Form.Item label={tr("旧密钥保留时长（分钟）", "Previous key grace period (minutes)")}>
            <InputNumber min={0} max={60} precision={0} disabled={Boolean(credentialOwner.trim())}
              value={credentialOwner.trim() ? 0 : graceMinutes} onChange={(value) => setGraceMinutes(value ?? 0)} />
          </Form.Item>
          <Form.Item label={tr("新密钥到期时间", "New key expiry")} extra={tr("留空沿用原密钥的到期时间。保留 0 分钟会立即使旧密钥失效。", "Leave blank to retain the existing expiry. A zero-minute grace period invalidates the old key immediately.")}>
            <DatePicker showTime allowClear value={keyExpiry} onChange={setKeyExpiry} className="cfg-full-width" />
          </Form.Item>
        </Form> : <p>{tr("此次轮换会立即使旧密钥失效。", "This rotation invalidates the old key immediately.")}</p>}
      </Modal>
      <Modal open={Boolean(credential) && !createOpen} title="新 API Key" footer={<Button type="primary" onClick={() => setCredential("")}>我已妥善保存</Button>} closable={false} maskClosable={false}><CredentialCard apiKey={credential} /></Modal>
    </PageContainer>
  );
}
