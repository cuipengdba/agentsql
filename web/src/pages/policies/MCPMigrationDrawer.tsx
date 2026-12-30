import { DownloadOutlined, UploadOutlined } from "@ant-design/icons";
import { Alert, Button, Checkbox, Drawer, Input, Popconfirm, Space, Table, Tag } from "antd";
import { isAxiosError } from "axios";
import { useEffect, useRef, useState } from "react";

import { PolicyReviewError } from "@/api/policies";
import type { MigrationResult } from "@/api/policies";
import type { PolicyView } from "@/api/types";
import type { AppLocale } from "@/i18n/locale";

import { MySQLScopeColumns } from "./MCPScopeHelp";
import { ImportError, casMigrationTemplate, migrationTemplate, parseMappingCSV, parseReceipt, previewMigration, readMappingFile, submitMigration } from "./mcpMigration";
import type { Draft, Receipt, Review } from "./mcpMigration";
import { parseScope, scopeError, scopeTranslate, scopeUpdate } from "./mcpScope";
import { corrections, impact, mappingReview, retestDraft } from "./mappingReview";
import type { Group, Item } from "./mappingReview";
import type { ScopeRule, ScopeTarget } from "./mcpScope";

const groups:Record<Group,string>={new:"新增",existing:"已存在",conflict:"冲突",unlinked:"未关联",missing:"依赖缺失",changed:"变更",removed:"撤回"};
const names={added:"新增",narrowed:"收窄",same:"未变化",review:"需人工核对"};
const full = { width: "100%" };
const issueMessages = new Map([
  ["identity_unavailable", "请核对人员委托、MCP OAuth 或 CAS 桥接配置。仅共享 Agent Key 无法识别实际用户。"],
  ["cas_users_forbidden", "CAS 专用策略不能包含用户映射。请使用仅含角色行的 CSV，并复核原策略。"],
  ["cas_role_unmapped", "请管理员在 CAS 桥接配置中将受信业务组映射到该网关角色 ID。"],
  ["cas_role_unavailable", "请核对本租户的 CAS 映射角色。仅允许具有 query.execute 单一权限的角色。"],
  ["cas_scope_unavailable", "请核对 CAS 桥接绑定的租户、专用只读 Agent、数据源和行范围。"],
  ["agent_unavailable", "请核对专用只读 Agent 的状态、租户与有效期。"],
  ["datasource_unavailable", "请核对当前租户的数据源和默认数据库。"],
  ["columns_unavailable", "请核对表和列绑定，并为过滤条件中的列配置引用权限。"],
  ["invalid_scope", "请检查列名、业务值和范围格式。"],
  ["unknown_role", "未找到当前租户的角色，请核对角色 ID。"],
  ["invalid_user", "用户不可用，请核对当前租户的用户 ID 和账号状态。"],
  ["role_conflict", "角色范围冲突，请检查直接和继承的角色。"],
  ["missing_user_mapping", "请为仅本人角色补充用户与工号的映射。"],
  ["policy_conflict", "请检查该 Agent 的其他表授权或策略冲突。"],
  ["directory_limit", "目录超出可核对的范围，无法完成全量预览。"],
  ["unchanged", "当前策略已具有相同映射，无需再次提交。"],
  ["missing_query_permission", "请检查人员是否具有 query.execute 权限。"],
]);

export function MigrationPreview({ result, locale, dialect }: { result: MigrationResult; locale: AppLocale; dialect: ScopeTarget["dialect"] }) {
  const tr = scopeTranslate(locale);
  const { checks, changes, issues } = result;
  const cas = checks.cas_bridge === true || issues.some(issue => issue.code.startsWith("cas_"));
  const scopeText = (value: string) => value === "DENY" ? <Tag color="error">{tr("拒绝查询")}</Tag>
    : value === "UNSCOPED" ? <Tag color="warning">{tr("未设置按人过滤")}</Tag> : <code>{value}</code>;
  const check = (ok: boolean, label: string) => <Tag color={ok ? "success" : "error"}>{tr(label)} · {tr(ok ? "通过" : "待处理")}</Tag>;
  return <Space direction="vertical" style={full} size={12}>
    <strong>{tr("MCP 身份接入检查")}</strong>
    <Space wrap size={[2, 6]}>
      {cas ? check(checks.cas_bridge === true, "CAS 桥接") : check(checks.delegation || checks.oauth, "人员身份")}
      {check(checks.agent, "专用只读 Agent")}
      {check(checks.datasource, dialect === "mysql" ? "MySQL 数据源" : "PostgreSQL 数据源")}
      {check(checks.columns, "列授权")}
    </Space>
    <div>
      {cas ? <p>{tr("按外部组预览。EMPLOYEE_ID 代表运行时验签后的工号。若同一用户的多个组映射到冲突范围，网关会拒绝查询。")}</p>
      : <>
        {checks.delegation && <p>{tr("人员委托已启用。每次请求携带 Agent Key 和该用户针对本 Agent 的委托令牌。")}</p>}
        {checks.oauth && <p>{tr("MCP OAuth 已启用。请向 /mcp/oauth 传递该资源的人员访问令牌和 Agent Key。")}</p>}
      </>}
      {tr("此处检查网关配置与映射，不验证客户端持有的令牌，也不执行 SQL。请分别用真实账号试查并核对审计记录。")}
    </div>
    {!result.ready && <Alert type="warning" showIcon message={tr("检查未通过，无法提交。")}
      description={<ul style={{ maxHeight: 180, overflow: "auto", paddingInlineStart: 18 }}>
        {issues.map(({ code, id }, index) => <li key={index}>{id && <code>{id} · </code>}
          {tr(code === "columns_unavailable" && dialect === "mysql"
            ? "请核对 MySQL 列授权登记、过滤列类型和业务值格式。"
            : issueMessages.get(code) || "请复核配置及当前账号的管理权限。")}</li>)}
      </ul>} />}
    <strong>{tr(cas ? "外部组范围对照" : "人员范围对照")} · {changes.length}</strong>
    <Table size="small" dataSource={changes} rowKey="user_id" style={{ overflowWrap: "anywhere" }}
      pagination={{ pageSize: 8, hideOnSinglePage: true, showSizeChanger: false }} scroll={{ x: 540 }}
      columns={[
        { title: tr(cas ? "外部组" : "用户 ID"), dataIndex: "user_id", width: "22%",
          render: (value: string) => <code>{cas ? value.replace(/^group:/, "") : value}</code> },
        { title: tr("变更前"), dataIndex: "before", render: scopeText },
        { title: tr("范围判断"), render: (_,c) => tr(names[impact(c.before,c.after)]) },
        { title: tr("变更后"), dataIndex: "after", render: scopeText },
      ]} />
  </Space>;
}

function download(name: string, content: string, type: string) {
  const link = document.createElement("a");
  const url = URL.createObjectURL(new Blob([content], { type }));
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

type CSVRows = Pick<ScopeRule, "roles" | "users">;
type Props = {
  policy: PolicyView; target: ScopeTarget; locale: AppLocale; disabled: boolean;
  onBusy: (value: boolean) => void; onClose: (refresh: boolean) => void;
};

export function MCPMigrationDrawer({ policy, target, locale, disabled, onBusy, onClose }: Props) {
  const tr = scopeTranslate(locale);
  const existing = policy.row_filter == null ? undefined : parseScope(policy.row_filter);
  const [settings, setSettings] = useState({
    tenant_column: existing?.tenant_column ?? "", tenant_value: existing?.tenant_value ?? "", owner_column: existing?.owner_column ?? "",
  });
  const [rows, setRows] = useState<CSVRows>();
  const [rollback, setRollback] = useState<Draft>();
  const [review, setReview] = useState<Review>();
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [finished, setFinished] = useState<{ receipt: Receipt | null; plan:ReturnType<typeof retestDraft> }>();
  const [focused,focus]=useState<Item[]>([]);
  const [subset,setSubset]=useState<Item[]>();
  const [saved, setSaved] = useState(false);
  const csv = useRef<HTMLInputElement>(null);
  const receipt = useRef<HTMLInputElement>(null);
  const working = useRef(false);
  const alive = useRef(true);
  const refresh = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  const blocked = disabled || busy;
  const clearReview = () => {
    setReview(undefined);
    setConfirmed(false);
    setProblem("");
  };
  const attempt = async (run: () => Promise<void>, writing = false) => {
    if (blocked || working.current) return;
    working.current = true;
    setBusy(true);
    onBusy(true);
    clearReview();
    if (writing) refresh.current = true;
    try {
      await run();
    } catch (error) {
      if (!alive.current) return;
      const status = isAxiosError(error) ? error.response?.status : 0;
      if (error instanceof ImportError) setProblem((error.line ? tr("行号") + " " + error.line + " · " : "") + tr(error.message));
      else if (error instanceof PolicyReviewError || status === 412 || status === 428 || status === 409) {
        refresh.current = true;
        setProblem(tr("策略、人员、回执或修订已变化。请关闭并刷新，复核后重新预览。"));
      } else if (status === 403) setProblem(tr("请核对策略、角色和用户管理权限。"));
      else setProblem(tr(writing ? "无法确认提交结果。请关闭并核对最新策略及审计记录，避免重复提交。" : "无法完成预览，请核对网关状态及代理的 ETag 响应头。"));
    } finally {
      working.current = false;
      if (alive.current) { setBusy(false); onBusy(false); }
    }
  };
  const upload = (file: File, kind: "csv" | "json") => void attempt(async () => {
    focus(kind==="csv"?batch.filter(row=>row.issue):[]);
    setSubset(undefined);
    setRows(undefined);
    setRollback(undefined);
    const text = await readMappingFile(file, kind);
    if (!alive.current) return;
    if (kind === "csv") setRows(parseMappingCSV(text));
    else setRollback(parseReceipt(text, policy));
  });
  const rule = rows && { ...settings, ...rows };
  const filter = rule && scopeUpdate(policy, target, rule)?.row_filter;
  const draft = rollback || (filter ? { row_filter: filter } : null);
  const batch = review&&draft?mappingReview(existing||undefined,parseScope(draft.row_filter)!,review.result):[];
  const error = rule && scopeError(rule);
  const recheck = () => {
    if(!draft||!focused.length)return;
    void attempt(async()=>{
      const check=await previewMigration(policy,draft);
      if(!alive.current)return;
      const items=mappingReview(existing||undefined,parseScope(draft.row_filter)!,check.result);
      setSubset(focused.map(row=>items.find(item=>item.kind===row.kind&&item.key===row.key)||
        {...row,group:"unlinked" as const,issue:"missing_user_mapping"}));
    });
  };
  const receiptRule = rollback && parseScope(rollback.row_filter);
  const preview = () => {
    if (!draft) return;
    setSubset(undefined);
    void attempt(async () => {
      const next = await previewMigration(policy, draft);
      if (alive.current) setReview(next);
    });
  };
  const submit = () => {
    if (!review || !confirmed || !review.result.ready || review.draft.row_filter !== draft?.row_filter ||
        review.draft.rollback_proof !== draft.rollback_proof) return;
    void attempt(async () => {
      const next = await submitMigration(review);
      if (alive.current) setFinished({ receipt: next, plan:retestDraft(review.result.changes,target.dialect||"unknown",next?.revision??(review.result.revision+1)) });
    }, true);
  };
  const close = () => { if (!working.current) onClose(refresh.current); };
  const mustSave = finished?.receipt && !saved;
  const input = (key: keyof typeof settings, label: string, example: string, maxLength: number) =>
    <label>{tr(label)}<Input autoComplete="off" aria-label={tr(label)} disabled={blocked}
      value={settings[key]} placeholder={example} maxLength={maxLength}
      onChange={event => { clearReview(); setSettings({ ...settings, [key]: event.target.value }); }} /></label>;
  return <Drawer open title={tr("MCP 权限批量迁移")} width={790} maskClosable={false}
    keyboard={!busy && !mustSave} closable={!busy && !mustSave} onClose={close}
    footer={finished ? <Space>
      <Button onClick={()=>download("agentsql-mcp-retest.json",JSON.stringify(finished.plan,null,2),"application/json")}>{tr("下载复测草稿")}</Button>
      {finished.receipt && <Button type="primary" icon={<DownloadOutlined />} onClick={() => {
        download("agentsql-mcp-rollback-r" + finished.receipt?.revision + ".json", JSON.stringify(finished.receipt), "application/json");
        setSaved(true);
      }}>{tr("下载回退回执")}</Button>}
      {mustSave ? <Popconfirm title={tr("未保存回执，关闭后无法从此处恢复。仍要关闭吗？")}
        onConfirm={close}><Button>{tr("放弃回执")}</Button></Popconfirm> : <Button onClick={close}>{tr("完成")}</Button>}
    </Space> : <Space wrap>
      <Button onClick={preview} loading={busy} disabled={!draft || blocked}>{tr("检查并预览")}</Button>
      <Button type="primary" danger={!!rollback} onClick={submit} disabled={blocked || !review?.result.ready || !confirmed}>
        {tr(rollback ? "确认回退" : "确认迁移")}
      </Button>
    </Space>}>
    <Space direction="vertical" size={16} style={{ ...full, overflowWrap: "anywhere" }}>
      <Space wrap>
        <Tag color="blue">{target.dialect === "mysql" ? "MySQL" : "PostgreSQL B2"}</Tag><code>{policy.agent_id} / {policy.datasource_id} / {policy.object_name}</code>
        <Tag>{tr("策略修订")} {finished?.receipt?.revision ?? policy.revision}</Tag>
      </Space>
      {finished ? <Alert type="success" showIcon message={tr(finished.receipt ? "已提交行权限迁移" : "已完成行权限回退")}
        description={tr(finished.receipt
          ? "请下载并妥善保管含人员映射的回执。回退时重新打开本策略的批量迁移并选择该回执。策略再次变更或签名密钥轮换后，回执失效。"
          : "请刷新策略并用不同账号核对查询结果和审计记录。")} />
      : existing === null ? <Alert type="error" showIcon message={tr("无法识别规则格式，请刷新并核对策略版本。")} />
      : <>
        <Alert type="info" showIcon message={tr("CSV 在本地解析。预览会把完整映射发给网关复核，不创建用户或授予角色。请勿上传令牌、密码或 SQL。")}
          description={tr("CAS 桥接请用角色模板，仅填写已映射的网关角色 ID 和范围，不填用户行或真实工号。模板不会启用 CAS，须由管理员配置并通过网关预览。")} />
        {target.dialect === "mysql" && <MySQLScopeColumns locale={locale} />}
        <Space wrap>
          <Button icon={<DownloadOutlined />} onClick={() => download("agentsql-mcp-mapping.csv", migrationTemplate, "text/csv;charset=utf-8")}>
            {tr("下载 CSV 模板")}
          </Button>
          <Button icon={<DownloadOutlined />} onClick={() => download("agentsql-mcp-cas-roles.csv", casMigrationTemplate, "text/csv;charset=utf-8")}>
            {tr("下载 CAS 角色模板")}
          </Button>
          <input ref={csv} hidden type="file" accept=".csv" onChange={event => {
            const file = event.target.files?.[0]; event.target.value = ""; if (file) upload(file, "csv");
          }} />
          <Button disabled={blocked} icon={<UploadOutlined />} onClick={() => csv.current?.click()}>{tr("选择 CSV 文件")}</Button>
          <input ref={receipt} hidden type="file" accept=".json" onChange={event => {
            const file = event.target.files?.[0]; event.target.value = ""; if (file) upload(file, "json");
          }} />
          <Button disabled={blocked} onClick={() => receipt.current?.click()}>{tr("选择回退回执")}</Button>
        </Space>
        {rollback ? <Alert type="warning" showIcon message={tr("回退将使用上次提交前的范围，请重新检查并预览。")}
          description={receiptRule && !receiptRule.roles.length ? tr("原策略没有按人范围，回退将拒绝所有人员查询。") : undefined} />
        : <>
          <details>
            <summary style={{ cursor: "pointer" }}>{tr("如何填写 CSV 模板")}</summary>
            <p>{tr("使用 UTF-8 逗号分隔文件，最多 64 KiB。请替换全部示例行。每条规则最多 32 个角色、128 个用户，编码后不超过 16 KiB。")}</p>
            <p>{tr("role 行填写角色 ID 和范围。self 仅本人，fixed 同时填写 column 和 value。")}</p>
            <p>{tr("CAS 角色模板仅含 role 行。self 按验签工号过滤，fixed 按管理员指定的列和值过滤。不要上传密钥、CAS 票据、断言或真实用户数据。")}</p>
            <pre style={{ whiteSpace: "pre-wrap" }}>{casMigrationTemplate}</pre>
            <p>{tr("普通模板可另填 user 行。请填写用户 ID 与工号 value。restrict 填 true 时，固定范围内也仅限本人，填 false 时保持原角色范围。")}</p>
            <pre style={{ whiteSpace: "pre-wrap" }}>{migrationTemplate}</pre>
          </details>
          <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(150px,1fr))", gap: 12 }}>
            {input("tenant_column", "租户列", "tenant_id", 63)}
            {input("tenant_value", "租户值", "T01", 64)}
            {input("owner_column", "归属列", "staff_id", 63)}
          </div>
          {rows && <div>{tr("角色范围")} · {rows.roles.length} / 32　{tr("用户映射")} · {rows.users.length} / 128</div>}
          {error && <Alert type="warning" showIcon message={tr(error)} />}
        </>}
        {problem && <Alert type="error" showIcon message={problem} />}
        {focused.length>0&&draft&&<Button disabled={blocked||!!error} onClick={recheck}>{tr("仅核对上次待修正项")}</Button>}
        {subset&&<Alert type="info" message={tr("已刷新依赖，仅展示待修正项。提交前仍须重新预览整批。")}/>}
        {(subset||batch).length>0&&<Space direction="vertical" style={full}>
          <strong>{tr("映射批次核对")} · {target.agentID} → {target.datasourceID} → {policy.object_name}</strong>
          <Space wrap>{(Object.keys(groups) as Group[]).map(g=><Tag key={g}>{tr(groups[g])} · {(subset||batch).filter(row=>row.group===g).length}</Tag>)}</Space>
          <Table size="small" rowKey={item=>item.kind+"/"+item.key+"/"+item.index} dataSource={subset||batch}
            pagination={{pageSize:6,hideOnSinglePage:true,showSizeChanger:false}} columns={[
              {title:tr("按类型序号"),render:(_,item)=>item.kind+" · "+(item.index||"—")},
              {title:"ID",dataIndex:"key"},
              {title:tr("状态"),render:(_,item)=>tr(groups[item.group])},
              {title:tr("核对建议"),render:(_,item)=>item.issue?tr(issueMessages.get(item.issue)||"需人工核对"):"—"}
            ]}/>
          {corrections(subset||batch).length>0&&<Button onClick={()=>download("agentsql-corrections.json",JSON.stringify(corrections(subset||batch),null,2),"application/json")}>{tr("下载待修正清单")}</Button>}
        </Space>}
        {review && <MigrationPreview result={review.result} locale={locale} dialect={target.dialect} />}
        {review?.result.ready && <Checkbox disabled={blocked} checked={confirmed} onChange={e => setConfirmed(e.target.checked)}>
          {tr(review.result.checks.cas_bridge
            ? "已核对目标表和外部组范围。提交将替换本条按人过滤，移除限制可能扩大访问范围。"
            : "已核对目标表与人员范围。提交将替换整条按人过滤，未保留的映射将被移除，可能扩大访问范围。")}
        </Checkbox>}
      </>}
    </Space>
  </Drawer>;
}
