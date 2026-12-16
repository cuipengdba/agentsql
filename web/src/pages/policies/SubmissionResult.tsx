import { Alert, Button, Space, Tag } from "antd";

import english from "@/i18n/en.json";
import type { AppLocale } from "@/i18n/locale";

import type { PolicyReceipt } from "./commit";

const states = {
  submitted: ["success", "已提交"],
  conflict: ["error", "版本冲突"],
  rejected: ["error", "已拒绝"],
  blocked: ["error", "核对失败"],
  unknown: ["warning", "结果未知"],
  unstarted: ["default", "未发起"],
} as const;
const actions = { create: "新增", update: "修改", delete: "删除" } as const;

export function submissionError(receipts: PolicyReceipt[], locale: AppLocale): string | null {
  const index = receipts.findIndex((item) => "reason" in item);
  const item = receipts[index];
  if (!item || !("reason" in item)) return null;
  return locale === "en-US"
    ? `Stopped at item ${index + 1} after ${index} successful changes. ${english[item.reason]}`
    : `提交在第 ${index + 1} 项停止，已成功 ${index} 项：${item.reason}`;
}

export function SubmissionResult({ receipts, locale, refresh, loading, disabled }: {
  receipts: PolicyReceipt[];
  locale: AppLocale;
  refresh: () => void;
  loading: boolean;
  disabled: boolean;
}) {
  const tr = (text: keyof typeof english) => locale === "en-US" ? english[text] : text;
  const stopped = receipts.some((item) => "reason" in item);
  return (
    <Alert className="cfg-inline-alert" type={stopped ? "warning" : "success"} showIcon
      message={<Space wrap>
        <strong>{tr("最近一次提交结果")}</strong>
        <Button size="small" disabled={disabled} loading={loading} onClick={refresh}>{tr("刷新策略列表")}</Button>
      </Space>}
      description={<div role="status">
        <ol className="cfg-diff-list" style={{ padding: 0, margin: "8px 0", maxHeight: 240 }}>
          {receipts.map((item, index) => {
            const [color, label] = states[item.state];
            return <li key={item.id} style={{ listStyle: "none", overflowWrap: "anywhere" }}>
              {index + 1}. <Tag color={color}>{tr(label)}</Tag>{tr(actions[item.kind])} <code>{item.target} · {item.id}</code>
              {"reason" in item && <div><strong>{item.status && `HTTP ${item.status} · `}{tr(item.reason)}</strong></div>}
            </li>;
          })}
        </ol>
        {stopped && <div>{tr("仅后续未发起的变更留在待提交清单，可在预览中逐项移除。系统不会自动重试。")}</div>}
        <div>{tr("请在有效权限中心核对其他允许或拒绝规则。")}</div>
      </div>}
    />
  );
}
