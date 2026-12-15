import { Alert, Button, Form, InputNumber, Modal, Select, message } from "antd";
import { useEffect, useState } from "react";

import { listRoles, type RoleView } from "@/api/governance";
import { saveTaskReadGrantReviewPolicy, taskReadGrantReviewPolicy } from "@/api/taskReadGrants";
import type { DatasourceView, TaskReadGrantReviewPolicy } from "@/api/types";
import { localeText, useLocaleStore } from "@/i18n/locale";

type ReviewLimits = Pick<TaskReadGrantReviewPolicy, "required_approvals" | "max_validity_seconds" | "max_uses" | "risk_level" | "reviewer_role_id">;

export function TaskReadGrantReviewPolicyButton({ sources, tenantID, onSaved }: { sources: DatasourceView[]; tenantID: string; onSaved: () => void }) {
  const locale = useLocaleStore((state) => state.locale);
  const t = (zh: string, en: string) => localeText(zh, en, locale);
  const [form] = Form.useForm<ReviewLimits>();
  const highRisk = Form.useWatch("risk_level", form) === "high";
  const [roles, setRoles] = useState<RoleView[]>([]);
  const [open, setOpen] = useState(false);
  const [sourceID, setSourceID] = useState("");
  const [policy, setPolicy] = useState<TaskReadGrantReviewPolicy | null>(null);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!open || !sourceID) return;
    let active = true;
    setLoading(true);
    setFailed(false);
    setPolicy(null);
    void Promise.all([taskReadGrantReviewPolicy(sourceID), listRoles(tenantID)]).then(([loaded, assignedRoles]) => {
      if (!active) return;
      setPolicy(loaded);
      setRoles(assignedRoles);
      form.setFieldsValue({ ...loaded, risk_level: loaded.risk_level ?? "standard" });
    }).catch(() => {
      if (active) setFailed(true);
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [form, open, sourceID, tenantID]);

  const close = () => {
    if (saving) return;
    setOpen(false);
    setSourceID("");
    setPolicy(null);
    setFailed(false);
    form.resetFields();
  };

  const save = async () => {
    if (!policy || policy.datasource_id !== sourceID || saving) return;
    let limits: ReviewLimits;
    try { limits = await form.validateFields(); } catch { return; }
    setSaving(true);
    try {
      const updated = await saveTaskReadGrantReviewPolicy(sourceID, {
        ...limits, revision: policy.revision,
        reviewer_role_id: limits.risk_level === "high" ? limits.reviewer_role_id : undefined,
      });
      setPolicy(updated);
      void message.success(t("审批规则已保存", "Review policy saved"));
      onSaved();
    } catch {
      setPolicy(null);
      setFailed(true);
    } finally {
      setSaving(false);
    }
  };

  const title = t("分级审批设置", "Approval settings");
  return <>
    <Button onClick={() => setOpen(true)}>{title}</Button>
    <Modal open={open} title={title} onCancel={close} onOk={() => void save()} confirmLoading={saving}
      okText={t("保存规则", "Save policy")} okButtonProps={{ disabled: !policy || loading || failed }}>
      <Form form={form} layout="vertical">
        <Form.Item label={t("数据源", "Data source")}>
          <Select value={sourceID || undefined} onChange={setSourceID} disabled={saving} loading={loading}
            options={sources.map((source) => ({ value: source.id, label: `${source.name} (${source.id})` }))} />
        </Form.Item>
        {failed && <Alert type="error" showIcon message={t("无法读取或保存规则，请关闭窗口后重新打开", "Could not load or save the policy. Reopen this dialog to retry.")} />}
        {policy && <fieldset disabled={saving} style={{ border: 0, padding: 0, margin: 0 }}>
          <Form.Item name="risk_level" label={t("数据源风险级别", "Data source risk level")} rules={[{ required: true }]}>
            <Select options={[
              { value: "standard", label: t("普通", "Standard") },
              { value: "high", label: t("高风险", "High risk") },
            ]} onChange={(value) => {
              if (value === "high") form.setFieldsValue({ required_approvals: 2, max_uses: 1, max_validity_seconds: 600 });
            }} />
          </Form.Item>
          {highRisk && <Form.Item name="reviewer_role_id" label={t("指定审批角色", "Assigned reviewer role")} rules={[{ required: true }]}
            extra={t("高风险申请须关联外部工单，由该角色的两名直接成员审批。", "High-risk requests require a ticket and two direct members of this role.")}>
            <Select showSearch optionFilterProp="label" options={roles.map((role) => ({ value: role.id, label: role.name }))} />
          </Form.Item>}
          <Form.Item name="required_approvals" label={t("审批人数", "Distinct approvers")} rules={[{ required: true }]}>
            <Select disabled={highRisk} options={[
              { value: 1, label: t("一位审批人", "One approver") },
              { value: 2, label: t("两位审批人", "Two approvers") },
            ]} />
          </Form.Item>
          <Form.Item name="max_validity_seconds" label={t("最长有效期（秒）", "Maximum validity in seconds")}
            rules={[{ required: true, type: "integer", min: 1, max: highRisk ? 600 : 86_400 }]}>
            <InputNumber min={1} max={highRisk ? 600 : 86_400} precision={0} />
          </Form.Item>
          <Form.Item name="max_uses" label={t("最多返回结果次数", "Maximum returned results")}
            rules={[{ required: true, type: "integer", min: 1, max: 10 }]}>
            <InputNumber min={1} max={10} precision={0} disabled={highRisk} />
          </Form.Item>
          <Alert type="info" showIcon message={t("更新规则后，未领取的旧申请需按新规则重新提交。", "After a policy change, submit a new request for any grant you have yet to claim.")} />
        </fieldset>}
      </Form>
    </Modal>
  </>;
}
