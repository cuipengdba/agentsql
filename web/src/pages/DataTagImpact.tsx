import { Alert, Button, Input, Space, Tag, Typography } from "antd";
import { useLayoutEffect, useMemo, useState } from "react";

import { createImpactReader, type ImpactState } from "@/api/dataTagImpact";
import { localeText, useLocaleStore, type AppLocale } from "@/i18n/locale";
import { useAuthStore } from "@/store/authStore";

export function ImpactResult({ state, locale }: { state: ImpactState; locale: AppLocale }) {
  const tr = (zh: string, en: string) => localeText(zh, en, locale);
  if (state.status === "idle") return null;
  if (state.status === "loading") return <span role="status">{tr("加载中…", "Loading…")}</span>;
  if (state.status !== "ready") {
    const warnings = {
      invalid: tr("请输入有效的标签标识。", "Enter a valid tag key."),
      missing: tr("当前工作空间中没有这个标签。", "This tag was not found in this workspace."),
      limit: tr("标签关联超过 256 条，未展示部分结果。请按单条策略核对。", "More than 256 column associations. Review individual policies. No partial list is shown."),
      expired: tr("清单快照已过期，请重新读取。", "This snapshot has expired. Read the list again."),
      failed: tr("无法核对清单，请检查权限或稍后重试。", "Could not verify this list. Check your permissions or try again later."),
    };
    return <Alert type="warning" showIcon message={warnings[state.status]} />;
  }
  const { report } = state;
  const columns = report.policies.flatMap(policy => policy.columns);
  const review = columns.filter(row => !row.metadata_current).length;
  return <div aria-live="polite">
    <Typography.Text strong data-no-translate>{report.display_name}</Typography.Text> <code>{report.tag_key}</code>
    {!columns.length ? <p>{tr("此标签还没有关联列。", "No columns are linked to this tag.")}</p> : <>
      <div style={{ margin: "8px 0" }}>
        <Tag>{tr("涉及策略", "Policies")} {report.policies.length}</Tag>
        <Tag color="geekblue">{tr("当前登记", "Current")} {columns.length - review}</Tag>
        <Tag color={review ? "gold" : "default"}>{tr("需重新核对", "Review needed")} {review}</Tag>
      </div>
      {review > 0 && <Alert type="warning" showIcon message={tr("部分登记已过期，请重新核对策略修订、对象绑定和输出列。", "Some enrollments are stale. Recheck policy revisions, object bindings and output columns.")} />}
      <div style={{ maxHeight: 280, overflow: "auto", overflowWrap: "anywhere" }}>
        {report.policies.map(policy => <section key={policy.policy_id} style={{ padding: "10px 0" }}>
          <strong><code>{policy.object_name}</code></strong> · <code>{policy.policy_id}</code> · {tr("策略修订", "Policy revision")} {policy.policy_revision}
          <div>Agent <code>{policy.agent_id}</code> · {tr("数据源", "Data source")} <code>{policy.datasource_id}</code></div>
          {policy.columns.map(row => <div key={row.column_ordinal} style={{ marginTop: 4 }}>
            <Tag color={row.metadata_current ? "geekblue" : "gold"}>
              {row.metadata_current ? tr("当前登记", "Current") : tr("需重新核对", "Review needed")}
            </Tag>
            <code>{row.column_name}</code> · {tr("登记修订", "Enrolled revision")} {row.enrolled_revision}
          </div>)}
        </section>)}
      </div>
    </>}
  </div>;
}

function ImpactPanel({ initialKey, close }: { initialKey: string; close: () => void }) {
  const locale = useLocaleStore(s => s.locale);
  const tr = (zh: string, en: string) => localeText(zh, en, locale);
  const [text, setText] = useState(initialKey);
  const [state, setState] = useState<ImpactState>({ status: "idle" });
  const reader = useMemo(() => createImpactReader(setState), []);
  useLayoutEffect(() => {
    if (initialKey) void reader.load(initialKey);
    return reader.cancel;
  }, [reader, initialKey]);

  return <Space direction="vertical" style={{ width: "100%" }}>
    <Space wrap>
      <Input aria-label={tr("清单标签标识", "Tag key for impact list")} placeholder={tr("输入标签标识", "Enter a tag key")}
        value={text} onChange={e => { reader.cancel(); setState({ status: "idle" }); setText(e.target.value); }}
        onPressEnter={() => void reader.load(text)} />
      <Button disabled={!text} loading={state.status === "loading"} onClick={() => void reader.load(text)}>{tr("读取清单", "Read list")}</Button>
      <Button type="link" onClick={close}>{tr("收起清单", "Hide list")}</Button>
    </Space>
    <Typography.Text type="secondary">{tr("只读核对当前工作空间的登记，快照显示 1 分钟。实际访问权限请到有效权限中心核对。", "Read-only enrollment snapshot for this workspace. It expires after one minute. Check Effective Access for actual permissions.")}</Typography.Text>
    <ImpactResult state={state} locale={locale} />
  </Space>;
}

export function DataTagImpact({ initialKey, disabled }: { initialKey: string; disabled: boolean }) {
  const locale = useLocaleStore(s => s.locale);
  const session = useAuthStore(s => s.token);
  const [open, setOpen] = useState(false);
  // A different login must never inherit the previous workspace's open report.
  useLayoutEffect(() => setOpen(false), [session, disabled]);
  return open && !disabled && session
    ? <ImpactPanel initialKey={initialKey} close={() => setOpen(false)} />
    : <Button disabled={disabled || !session} onClick={() => setOpen(true)}>{localeText("查看标签影响", "View tag impact", locale)}</Button>;
}
