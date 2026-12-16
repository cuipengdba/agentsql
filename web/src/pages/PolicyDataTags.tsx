import { Alert, Button, Descriptions, Form, Input, Modal, Popconfirm, Select, Space, Tag, Typography } from "antd";
import { useEffect, useState } from "react";

import {
  applyTagRestriction, attachDataTag, createDataTag, listDataTags, listTaggedColumns, previewTagRestriction,
  type DataTag, type TaggedPolicyColumn, type TaggedPolicyRestriction,
} from "@/api/dataTags";
import type { PolicyView } from "@/api/types";
import { localeText, useLocaleStore } from "@/i18n/locale";

import { DataTagImpact } from "./DataTagImpact";

export function PolicyDataTags({ policy, onClose, onApplied }: {
  policy: PolicyView;
  onClose: () => void;
  onApplied: () => void;
}) {
  const locale = useLocaleStore((state) => state.locale);
  const tr = (zh: string, en: string) => localeText(zh, en, locale);
  const [tags, setTags] = useState<DataTag[]>([]);
  const [selected, setSelected] = useState("");
  const [column, setColumn] = useState<number>();
  const [links, setLinks] = useState<TaggedPolicyColumn[]>([]);
  const [preview, setPreview] = useState<TaggedPolicyRestriction>();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [form] = Form.useForm<DataTag>();

  useEffect(() => {
    const controller = new AbortController();
    void listDataTags(controller.signal).then(setTags).catch(() => {
      if (!controller.signal.aborted) setFailed(true);
    });
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (!selected) return;
    const controller = new AbortController();
    void listTaggedColumns(selected, policy.id, controller.signal).then((rows) => {
      if (!controller.signal.aborted) setLinks(rows);
    }).catch(() => {
      if (!controller.signal.aborted) setFailed(true);
    });
    return () => controller.abort();
  }, [policy.id, refresh, selected]);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setFailed(false);
    try {
      await action();
    } catch {
      setPreview(undefined);
      setFailed(true);
    } finally {
      setBusy(false);
    }
  }

  function selectTag(key: string) {
    setSelected(key);
    setLinks([]);
    setPreview(undefined);
    setFailed(false);
  }

  const options = (policy.column_permissions ?? []).filter((grant) => grant.usage === "output")
    .map((grant) => ({ label: grant.column_name, value: grant.column_ordinal }));

  return <Modal open width={640} title={tr("数据标签与列权限", "Data tags and column permissions")}
    footer={null} onCancel={onClose} closable={!busy} maskClosable={!busy} keyboard={!busy}>
    <Space direction="vertical" style={{ width: "100%" }} size="middle">
      <Descriptions size="small" column={1} items={[
        { key: "object", label: tr("对象", "Object"), children: <code>{policy.object_name}</code> },
        { key: "revision", label: tr("策略修订", "Policy revision"), children: policy.revision },
      ]} />
      <DataTagImpact key={JSON.stringify([selected, refresh])} initialKey={selected} disabled={busy} />
      <Form<DataTag> layout="inline" form={form} onFinish={(value) => void run(async () => {
        const created = await createDataTag(value);
        setTags((current) => [...current, created]);
        form.resetFields();
        selectTag(created.key);
      })}>
        <Form.Item name="key" rules={[{ required: true, pattern: /^[a-z0-9][a-z0-9_-]{0,47}$/ }]}>
          <Input aria-label={tr("标签标识", "Tag key")} placeholder={tr("标签标识", "Tag key")} maxLength={48} disabled={busy} />
        </Form.Item>
        <Form.Item name="display_name" rules={[{ required: true }]}>
          <Input aria-label={tr("标签名称", "Tag name")} placeholder={tr("标签名称", "Tag name")} maxLength={120} disabled={busy} />
        </Form.Item>
        <Button htmlType="submit" disabled={busy}>{tr("创建标签", "Create tag")}</Button>
      </Form>
      <Space wrap>
        <Select showSearch optionFilterProp="label" style={{ width: 220 }} disabled={busy}
          aria-label={tr("选择标签", "Select tag")} placeholder={tr("选择标签", "Select tag")}
          value={selected || undefined} onChange={selectTag} options={tags.map((tag) => ({ value: tag.key, label: tag.display_name }))} />
        <Select style={{ width: 170 }} disabled={busy} options={options} value={column} onChange={setColumn}
          aria-label={tr("选择登记列", "Select enrolled column")} placeholder={tr("选择登记列", "Select enrolled column")} />
        <Button disabled={busy || !selected || column === undefined || !policy.revision}
          onClick={() => void run(async () => {
            if (column === undefined || !policy.revision) return;
            await attachDataTag(selected, policy.id, column, policy.revision);
            setPreview(undefined);
            setRefresh((value) => value + 1);
          })}>{tr("关联列", "Tag column")}</Button>
      </Space>
      {links.length > 0 && <Space wrap>{links.map((row) =>
        <Tag key={row.column_ordinal} color={row.metadata_current ? "geekblue" : "gold"}>
          {row.column_name}{row.metadata_current ? "" : tr(" · 待复核", " · Review needed")}
        </Tag>)}</Space>}
      <Button disabled={busy || !links.some((row) => row.metadata_current)} onClick={() => void run(async () => {
        setPreview(await previewTagRestriction(selected, policy.id));
      })}>{tr("预览收紧权限", "Preview restriction")}</Button>
      {failed && <Alert showIcon type="warning" message={tr("无法完成操作，请复核标签、列登记和当前策略修订。", "Review the tag, column enrollment, and current policy revision.")} />}
      {preview && <>
        <Alert type="info" showIcon message={tr("本次变更只收紧当前列策略", "This change restricts the selected column policy")}
          description={<Space direction="vertical">
            <Typography.Text>{tr("撤销输出与引用权限", "Remove output and reference access")} {preview.remove_columns.join("、")}</Typography.Text>
            <Typography.Text>{tr("保留输出列", "Retain output columns")} {preview.retain_columns.join("、")}</Typography.Text>
            <Typography.Text type="secondary">{tr("请通过有效权限中心核对同一对象上的其它策略。", "Check other policies on this object in Effective Access.")}</Typography.Text>
          </Space>} />
        <Popconfirm title={tr("确认应用以上列权限变更？", "Apply these column permission changes?")}
          onConfirm={() => run(async () => {
            await applyTagRestriction(selected, policy.id, preview.digest);
            onApplied();
          })}>
          <Button danger type="primary" disabled={busy}>{tr("应用收紧", "Apply restriction")}</Button>
        </Popconfirm>
      </>}
    </Space>
  </Modal>;
}
