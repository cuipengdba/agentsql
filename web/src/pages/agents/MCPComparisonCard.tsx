import { Alert, Button, Card, Select, Space, Tag, Typography } from "antd";
import { useCallback, useEffect, useState } from "react";

import type { EffectiveAccessView } from "@/api/effectiveAccess";
import { compareServices, readComparisonOptions, type CASService, type ComparisonReview, type ComparisonSide,
  type MCPComparison } from "@/api/mcpComparison";
import english from "@/i18n/en.json";
import type { AppLocale } from "@/i18n/locale";
import { selectIsDemo, useDemoStore } from "@/store/demoStore";

import { httpStatus } from "../config/utils";
import { canCompare, changes, comparisonError, ComparisonReads, issues, matchesComparison, matchesOptions,
  type Message, modes, reasons, scopes, selectable, states } from "./comparison";

type Translate = (key: Message) => string;
const translate = (locale: AppLocale): Translate => key => locale === "en-US" ? english[key] : key;
const grid = { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(min(240px, 100%), 1fr))", gap: 12 };
const width = { width: "100%" };
const utc = (value: string) => value.slice(0, 19).replace("T", " ") + " UTC";

function Side({ side, title, tr }: { side: ComparisonSide; title: Message; tr: Translate }) {
  return <Card size="small" title={tr(title)} style={{ minWidth: 0 }}>
    <Space direction="vertical" size={4} style={width}>
      <Tag color={side.state === "conditional" ? "blue" : "orange"}>{tr(states[side.state])}</Tag>
      <code>{side.agent_id} · {side.datasource_id} · {side.dialect}</code>
      <span>{tr(modes[side.mode])} · {tr(scopes[side.scope])}</span>
      <span>{tr("应用组")} · {side.groups.join(", ")}</span>
      {side.issues.map(code => <Typography.Text key={code} type="warning">{tr(issues[code])}</Typography.Text>)}
      <span>{tr("输出列")} · {side.outputs.join(", ") || "—"}</span>
      <span>{tr("引用列")} · {side.references.join(", ") || "—"}</span>
      <span>{tr("数据源脱敏规则数")} · {side.mask_rules}</span>
    </Space>
  </Card>;
}

export function ComparisonResult({ data, locale, onRecheck }: {
  data: MCPComparison; locale: AppLocale; onRecheck: () => void;
}) {
  const tr = translate(locale);
  return <Space direction="vertical" style={width} aria-live="polite">
    <Typography.Text strong>{tr("基准服务 → 对照服务")}</Typography.Text>
    <Space wrap>
      <Tag color={data.row_change === "same" ? "blue" : "orange"}>{tr("行范围")} · {tr(changes[data.row_change])}</Tag>
      <Tag color={data.output_change === "same" ? "blue" : "orange"}>{tr("输出列")} · {tr(changes[data.output_change])}</Tag>
    </Space>
    {data.reasons.map(code => <Typography.Text key={code}>{tr(reasons[code])}</Typography.Text>)}
    {data.added_outputs.length > 0 && <div>{tr("新增输出列")} · {data.added_outputs.join(", ")}</div>}
    {data.removed_outputs.length > 0 && <div>{tr("减少输出列")} · {data.removed_outputs.join(", ")}</div>}
    <div style={grid}>
      <Side side={data.left} title="基准服务" tr={tr} />
      <Side side={data.right} title="对照服务" tr={tr} />
    </div>
    <Typography.Text type="secondary">{tr("引用列不计入输出列。脱敏规则数不能说明某列是否明文可见。")}</Typography.Text>
    <Typography.Text type="secondary">{tr("仅比较配置。实际查询仍要核验员工身份、角色、会话和数据策略。")}</Typography.Text>
    <Space wrap>
      <span>{tr("读取时间")} {utc(data.read_at)}</span>
      <span>{tr("核对截止")} {utc(data.review.expires_at)}</span>
      <Button onClick={onRecheck}>{tr("重新核对")}</Button>
    </Space>
  </Space>;
}

function serviceLabel(service: CASService, tr: Translate) {
  return [service.name, service.agent_id, service.datasource_id, tr(service.enabled ? "已启用" : "已停用")].filter(Boolean).join(" · ");
}

export function GroupPicker({ service, label, groups, onChange, tr }: {
  service: CASService; label: Message; groups: string[]; onChange: (value: string[]) => void; tr: Translate;
}) {
  const missing = groups.filter(group => !service.groups.includes(group));
  return <div style={{ minWidth: 0 }}>
    <Typography.Text strong>{tr(label)}</Typography.Text>
    <Select mode="multiple" showSearch allowClear maxCount={32} style={width}
      aria-label={tr(label)} value={groups} onChange={onChange}
      options={service.groups.map(group => ({ label: group, value: group }))} />
    {missing.length > 0 && <Typography.Text type="warning">{tr("服务列表中未映射的组")} · {missing.join(", ")}</Typography.Text>}
  </div>;
}

function ComparisonForm({ agent, source, locale }: { agent: string; source: string; locale: AppLocale }) {
  const tr = translate(locale);
  const [reads] = useState(() => new ComparisonReads());
  const [services, setServices] = useState<CASService[]>([]);
  const [other, setOther] = useState<string>();
  const [groups, setGroups] = useState<string[]>([]);
  const [otherGroups, setOtherGroups] = useState<string[]>([]);
  const [result, setResult] = useState<MCPComparison>();
  const [failure, setFailure] = useState<Message>();
  const [pending, setPending] = useState<"list" | "compare">();
  const left = services.find(service => service.agent_id === agent);
  const right = services.find(service => service.agent_id === other);
  const ready = left && right && selectable(groups) && selectable(otherGroups);
  const cancel = useCallback((message?: Message) => {
    reads.cancel();
    setPending(undefined);
    setResult(undefined);
    setFailure(message);
  }, [reads]);
  const resetList = useCallback((message?: Message) => {
    cancel(message);
    setServices([]);
    setOther(undefined);
    setGroups([]);
    setOtherGroups([]);
  }, [cancel]);

  useEffect(() => () => reads.cancel(), [reads]);
  useEffect(() => {
    if (!services.length && !pending) return;
    const leave = () => resetList("页面已离开，请重新读取服务列表。");
    const visibility = () => { if (document.hidden) leave(); };
    window.addEventListener("blur", leave);
    window.addEventListener("pagehide", leave);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      window.removeEventListener("blur", leave);
      window.removeEventListener("pagehide", leave);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [pending, services, resetList]);
  useEffect(() => {
    if (!result) return;
    const timer = window.setTimeout(() => resetList(comparisonError(409)), Math.max(0, Date.parse(result.review.expires_at) - Date.now()));
    return () => window.clearTimeout(timer);
  }, [result, resetList]);

  const load = async () => {
    resetList();
    const read = reads.begin();
    setPending("list");
    try {
      const options = await readComparisonOptions(agent, read.signal);
      if (!read.isCurrent()) return;
      if (matchesOptions(options, agent, source)) setServices(options.services);
      else setFailure(comparisonError(404));
    } catch (error: unknown) {
      if (read.isCurrent()) setFailure(comparisonError(httpStatus(error)));
    } finally {
      if (read.isCurrent()) setPending(undefined);
    }
  };

  const compare = async (review?: ComparisonReview) => {
    if (!left || !right || !ready) return;
    if (review && Date.parse(review.expires_at) <= Date.now()) return resetList(comparisonError(409));
    cancel();
    const read = reads.begin();
    setPending("compare");
    try {
      const value = await compareServices(agent, {
        datasource_id: source, other_agent_id: right.agent_id, groups, other_groups: otherGroups,
      }, read.signal, review);
      if (!read.isCurrent()) return;
      if (matchesComparison(value, left, right, groups, otherGroups, review)) setResult(value);
      else resetList(comparisonError(409));
    } catch (error: unknown) {
      if (read.isCurrent()) resetList(comparisonError(httpStatus(error)));
    } finally {
      if (read.isCurrent()) setPending(undefined);
    }
  };

  return <Card size="small" title={tr("比较受信服务")} style={{ overflowWrap: "anywhere" }}>
    <Space direction="vertical" style={width} size="middle">
      <Typography.Text>{tr("比较两项 CAS 服务的岗位范围。只核对当前配置和表结构，不读取业务行，不执行上方 SQL 或套用预览上限。")}</Typography.Text>
      <Button loading={pending === "list"} onClick={() => void load()}>{tr("读取服务列表")}</Button>
      {failure && <Alert type="warning" showIcon message={tr(failure)} />}
      {left && services.length < 2 && <Alert type="info" message={tr("同一租户内还需注册另一项 CAS 服务。")} />}
      {left && services.length >= 2 && <>
        <div><Typography.Text strong>{tr("基准服务")}</Typography.Text> · {serviceLabel(left, tr)}</div>
        <div>
          <Typography.Text strong>{tr("对照服务")}</Typography.Text>
          <Select showSearch optionFilterProp="label" style={width} value={other} aria-label={tr("对照服务")}
            options={services.filter(service => service !== left).map(service => ({ label: serviceLabel(service, tr), value: service.agent_id }))}
            onChange={value => { cancel(); setOther(value); setOtherGroups([]); }} />
        </div>
        {right && <>
          <Typography.Text type="secondary">{tr("两侧各选 1 至 32 个应用组。同名组可能对应不同角色。")}</Typography.Text>
          <div style={grid}>
            <GroupPicker service={left} label="基准应用组" tr={tr} groups={groups}
              onChange={value => { cancel(); setGroups(value); }} />
            <GroupPicker service={right} label="对照应用组" tr={tr} groups={otherGroups}
              onChange={value => { cancel(); setOtherGroups(value); }} />
          </div>
          <Space wrap>
            <Button disabled={!selectable(groups)} onClick={() => { cancel(); setOtherGroups([...groups]); }}>{tr("带入基准组名")}</Button>
            <Button disabled={!selectable(otherGroups)} onClick={() => { cancel(); setGroups([...otherGroups]); }}>{tr("带入对照组名")}</Button>
            <Button type="primary" loading={pending === "compare"} disabled={!ready} onClick={() => void compare()}>{tr("比较岗位范围")}</Button>
          </Space>
          {result && <ComparisonResult data={result} locale={locale} onRecheck={() => void compare(result.review)} />}
        </>}
      </>}
    </Space>
  </Card>;
}

export function MCPComparisonCard({ snapshot, permissions, locale }: {
  snapshot: EffectiveAccessView; permissions: string[]; locale: AppLocale;
}) {
  const demo = useDemoStore(selectIsDemo);
  if (!canCompare(snapshot.mcp_identity, permissions, demo)) return null;
  return <ComparisonForm key={JSON.stringify([snapshot.agent_id, snapshot.datasource_id, snapshot.read_at])}
    agent={snapshot.agent_id} source={snapshot.datasource_id} locale={locale} />;
}
