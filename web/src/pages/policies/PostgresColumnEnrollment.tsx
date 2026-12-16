import { Alert, Button, Checkbox, Descriptions, Modal } from "antd";
import { useLayoutEffect, useRef, useState } from "react";

import type { PolicyView } from "@/api/types";
import english from "@/i18n/en.json";
import type { AppLocale } from "@/i18n/locale";

import { enrollmentColumns, enrollPostgresColumns } from "./postgresEnrollment";
import type { EnrollmentResult, PostgresEnrollmentScope } from "./postgresEnrollment";

const feedback = {
  enrolled: "已登记全部列的输出和引用权限。请核对最新策略和 Agent 有效权限。",
  ineligible: "此策略不符合登记条件。请刷新后检查表名、列名、修订号和现有授权。",
  readFailed: "未能核对策略，未发起登记。请刷新后重新选择，并检查服务连接和 ETag 响应头。",
  conflict: "策略已变更或删除。请刷新并重新核对授权范围后再登记。",
  denied: "无权登记。请核对登录状态和策略管理权限。",
  badVersion: "无法确认策略版本。请检查代理是否保留 ETag 和 If-Match，再刷新并重新选择。",
  catalog: "无法确认登记结果。请先核对最新策略、PostgreSQL 目录和绑定器状态，避免重复登记。",
  rejected: "登记请求被拒绝。请核对策略和版本信息，刷新后重新选择。",
  unknown: "登记可能已生效。请先核对最新策略，确认仍未登记后再重新选择。",
} as const satisfies Record<EnrollmentResult, keyof typeof english>;

function translate(locale: AppLocale) {
  return (key: keyof typeof english) => locale === "en-US" ? english[key] : key;
}

interface ReviewProps {
  policy: PolicyView;
  scope: PostgresEnrollmentScope;
  locale: AppLocale;
}

export function PostgresEnrollmentReview({ policy, scope, locale }: ReviewProps) {
  const tr = translate(locale);
  const columns = enrollmentColumns(policy, scope);
  if (!columns) return <Alert type="error" showIcon message={tr(feedback.ineligible)} />;
  return <>
    <Alert type="warning" showIcon message={tr("每列同时登记输出和引用权限")}
      description={tr("下列所有列既可在结果中显示，也可用于已授权的过滤等条件。登记会核对数据库目录，不执行业务查询。")} />
    <Descriptions size="small" column={1} style={{ marginBlock: 16, overflowWrap: "anywhere" }}>
      <Descriptions.Item label="Agent"><code>{policy.agent_id}</code></Descriptions.Item>
      <Descriptions.Item label={tr("数据源 ID")}><code>{policy.datasource_id}</code></Descriptions.Item>
      <Descriptions.Item label={tr("策略 ID")}><code>{policy.id}</code></Descriptions.Item>
      <Descriptions.Item label={tr("策略修订")}>{policy.revision}</Descriptions.Item>
      <Descriptions.Item label={tr("表")}><code>{policy.object_name}</code></Descriptions.Item>
      <Descriptions.Item label={tr("输出和引用列")}>
        <code style={{ maxHeight: 160, overflow: "auto" }}>{columns.join(", ")}</code>
      </Descriptions.Item>
    </Descriptions>
  </>;
}

export function PostgresColumnEnrollment({
  policy, scope, locale, disabled, onBusy, onClose, onRefresh,
}: ReviewProps & {
  disabled: boolean;
  onBusy: (busy: boolean) => void;
  onClose: () => void;
  onRefresh: () => void;
}) {
  const tr = translate(locale);
  const [approved, setApproved] = useState(false);
  const [sending, setSending] = useState(false);
  const [result, setResult] = useState<EnrollmentResult | null>(null);
  const alive = useRef(true);
  const started = useRef(false);
  useLayoutEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  const eligible = Boolean(enrollmentColumns(policy, scope));
  const submit = async () => {
    if (started.current || !alive.current || disabled || !approved || !eligible) return;
    started.current = true;
    setSending(true);
    onBusy(true);
    try {
      const outcome = await enrollPostgresColumns(policy, scope, () => alive.current);
      if (!alive.current || !outcome) return;
      setResult(outcome);
      onRefresh();
    } finally {
      if (alive.current) {
        setSending(false);
        onBusy(false);
      }
    }
  };
  const close = () => { if (!started.current || result) onClose(); };
  return <Modal open title={tr("登记 PostgreSQL 列授权")} width={600}
    maskClosable={false} keyboard={!sending} closable={!sending} onCancel={close}
    footer={result ? <Button onClick={close}>{tr("关闭")}</Button> : undefined}
    okText={tr("确认登记")} cancelText={tr("取消")} confirmLoading={sending}
    cancelButtonProps={{ disabled: sending }} okButtonProps={{ disabled: disabled || !approved || !eligible }}
    onOk={() => void submit()}>
    <PostgresEnrollmentReview policy={policy} scope={scope} locale={locale} />
    {result
      ? <Alert showIcon type={result === "enrolled" ? "success" : result === "unknown" || result === "catalog" ? "warning" : "error"}
          message={tr(feedback[result])} />
      : eligible && <Checkbox checked={approved} disabled={sending}
          onChange={(event) => setApproved(event.target.checked)}>
          {tr("我已核对表和列，确认全部列都需要输出和引用权限。")}
        </Checkbox>}
  </Modal>;
}
