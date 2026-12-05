import { Alert, Button, Form, InputNumber, Modal, Select, message } from "antd";
import { useEffect, useState } from "react";

import { saveTaskReadGrantReviewPolicy, taskReadGrantReviewPolicy } from "@/api/taskReadGrants";
import type { DatasourceView, TaskReadGrantReviewPolicy } from "@/api/types";
import { localeText, useLocaleStore } from "@/i18n/locale";

type ReviewLimits = Pick<TaskReadGrantReviewPolicy, "required_approvals" | "max_validity_seconds" | "max_uses">;

export function TaskReadGrantReviewPolicyButton({ sources, onSaved }: { sources: DatasourceView[]; onSaved: () => void }) {
  const locale = useLocaleStore((state) => state.locale);
  const t = (zh: string, en: string) => localeText(zh, en, locale);
  const [form] = Form.useForm<ReviewLimits>();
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
    void taskReadGrantReviewPolicy(sourceID).then((loaded) => {
      if (!active) return;
      setPolicy(loaded);
      form.setFieldsValue(loaded);
    }).catch(() => {
      if (active) setFailed(true);
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [form, open, sourceID]);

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
      const updated = await saveTaskReadGrantReviewPolicy(sourceID, { ...limits, revision: policy.revision });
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
          <Form.Item name="required_approvals" label={t("审批人数", "Distinct approvers")} rules={[{ required: true }]}>
            <Select options={[
              { value: 1, label: t("一位审批人", "One approver") },
              { value: 2, label: t("两位审批人", "Two approvers") },
            ]} />
          </Form.Item>
          <Form.Item name="max_validity_seconds" label={t("最长有效期（秒）", "Maximum validity in seconds")}
            rules={[{ required: true, type: "integer", min: 1, max: 86_400 }]}>
            <InputNumber min={1} max={86_400} precision={0} />
          </Form.Item>
          <Form.Item name="max_uses" label={t("最多返回结果次数", "Maximum returned results")}
            rules={[{ required: true, type: "integer", min: 1, max: 10 }]}>
            <InputNumber min={1} max={10} precision={0} />
          </Form.Item>
          <Alert type="info" showIcon message={t("更新规则后，未领取的旧申请需按新规则重新提交。", "After a policy change, submit a new request for any grant you have yet to claim.")} />
        </fieldset>}
      </Form>
    </Modal>
  </>;
}
