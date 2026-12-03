import { SafetyCertificateOutlined } from "@ant-design/icons";
import { Alert, Button, Card, Popconfirm, Radio, Space, Tag, Typography, message } from "antd";
import { useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";

import { getAgentAccess, updateAgentAccess, type AgentAccessMode, type AgentAccessSettings } from "@/api/agentAccess";
import { agentAccessModeLabels } from "@/constants/labels";

import { httpStatus } from "../config/utils";

const modeDetails: Record<AgentAccessMode, string> = {
  policy: "查询和写入均须通过 Agent 能力档位、对象权限、规则和审批。",
  read_only: "允许符合现有策略的查询，阻止 DML、DDL 和写入事务提交。",
  disabled: "拒绝新的 Agent 工具调用及临时授权签发，保留管理和审计入口。",
};

export function AgentAccessCeiling({ canManage, canAudit }: { canManage: boolean; canAudit: boolean }) {
  const [settings, setSettings] = useState<AgentAccessSettings>();
  const [mode, setMode] = useState<AgentAccessMode>();
  const [failed, setFailed] = useState(false);
  const [saving, setSaving] = useState(false);
  const controller = useRef<AbortController | null>(null);

  const load = useCallback(async () => {
    controller.current?.abort();
    const next = new AbortController();
    controller.current = next;
    setFailed(false);
    setSettings(undefined);
    try {
      const current = await getAgentAccess(next.signal);
      if (next.signal.aborted) return;
      setSettings(current);
      setMode(current.mode);
    } catch {
      if (!next.signal.aborted) setFailed(true);
    }
  }, []);

  useEffect(() => {
    void load();
    return () => controller.current?.abort();
  }, [load]);

  const save = async () => {
    if (!settings || !mode || saving || mode === settings.mode) return;
    setSaving(true);
    try {
      const current = await updateAgentAccess({ mode, revision: settings.revision });
      setSettings(current);
      setMode(current.mode);
      void message.success("工作空间权限上限已更新");
    } catch (error) {
      if (httpStatus(error) === 409) void message.warning("权限上限已被更新，请核对最新设置");
      else void message.error("权限上限更新失败");
      await load();
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card
      size="small"
      title={<Space><SafetyCertificateOutlined /><span>工作空间权限上限</span></Space>}
      extra={<Space wrap>
        {settings && <Tag color={settings.mode === "disabled" ? "red" : "blue"}>{agentAccessModeLabels[settings.mode]}</Tag>}
        {canAudit && <Link to="/audit?action=agent_access_ceiling_update">上限变更记录</Link>}
      </Space>}
      loading={!settings && !failed}
      style={{ marginBottom: 20 }}
    >
      {failed ? (
        <Alert type="error" showIcon message="权限上限加载失败" action={<Button size="small" onClick={() => void load()}>重试</Button>} />
      ) : settings && mode && (
        <Space direction="vertical" size={12}>
          <Typography.Text type="secondary">此上限适用于当前工作空间的 Agent，临时密钥仍受查询范围、有效期和次数约束。</Typography.Text>
          {canManage && (
            <Radio.Group
              value={mode}
              disabled={saving}
              onChange={(event) => setMode(event.target.value as AgentAccessMode)}
              options={Object.entries(agentAccessModeLabels).map(([value, label]) => ({ value, label }))}
            />
          )}
          <Typography.Text>{modeDetails[mode]}</Typography.Text>
          {canManage && (
            <Popconfirm
              title="确认更新工作空间权限上限？"
              description="变更对后续请求生效。恢复访问后，仍有效的授权将按当前策略继续运行。"
              onConfirm={save}
              disabled={mode === settings.mode}
            >
              <Button type="primary" loading={saving} disabled={mode === settings.mode}>保存权限上限</Button>
            </Popconfirm>
          )}
        </Space>
      )}
    </Card>
  );
}
