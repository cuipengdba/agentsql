import { Alert, Card, Space, Tag, Typography } from "antd";

import type { MCPIdentityCheck, MCPIdentityReview, MCPKeyRotation } from "@/api/effectiveAccess";
import english from "@/i18n/en.json";
import type { AppLocale } from "@/i18n/locale";

type CheckCode = MCPIdentityCheck["code"];
type Message = keyof typeof english;

const modes = {
  direct: ["CAS 直连", "应用后台确认 CAS 会话后，为当前员工签发短期身份证明。"],
  exchange: ["CAS 换证", "应用后台用员工的一次性签名证明换取网关 JWT，再用该 JWT 查询。"],
  delegation: ["人员委托", "用本人网关会话申请此 Agent 的 JWT 委托，再随查询发送。"],
  unavailable: ["当前无法按人接入", "请管理员核对人员委托和 CAS 桥接配置。"],
} satisfies Record<MCPIdentityReview["mode"], [Message, Message]>;

const items = {
  agent: ["专用只读 Agent", "核对工作空间上限、只读级别、Agent 状态和密钥有效期。"],
  datasource: ["数据源配置", "核对租户和数据源 ID，选择 MySQL 或 PostgreSQL 数据源。"],
  human_token: ["人员凭据要求", "请管理员核对控制台和人员委托设置。启用强制人员凭据会影响其他 MCP 客户端。"],
  cas_binding: ["CAS 绑定", "核对 CAS 应用绑定的租户、专用 Agent 和数据源。"],
  jwt: ["网关 JWT", "核对网关 JWT 的启用状态、签发方和目标服务。"],
  exchange_audience: ["换证路径", "核对换证地址的路径是否为 /api/v1/auth/cas-exchange。"],
  column_grant: ["列授权", "核对列授权开关及目标表、输出列和过滤列授权。"],
  row_scope: ["按人行权限", "在「权限」中核对单表行范围与角色映射，使用批量迁移预览变更。"],
} satisfies Record<CheckCode, [Message, Message]>;

const codes = Object.keys(items) as CheckCode[];

const phases = {
  scheduled: ["等待新钥启用", "当前只接受原钥。确认各网关副本都已加载计划，再按启用时间切换应用。"],
  overlap: ["双钥过渡中", "两把公钥都可用于验签。请在原钥停用前切换应用的签名密钥和对应编号。"],
  retired: ["原钥已停用", "当前只接受新钥。核对各副本的新钥记录和业务查询审计，再整理配置。"],
} satisfies Record<MCPKeyRotation["phase"], [Message, Message]>;

// Compare UTC seconds against the server's snapshot, never the browser clock.
function utcSecond(value: unknown, fractional = false): string | undefined {
  if (typeof value !== "string") return;
  const stamp = fractional ? value.replace(/\.\d{1,9}Z$/, "Z") : value;
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(stamp)) return;
  const ms = Date.parse(stamp);
  return Number.isFinite(ms) && new Date(ms).toISOString() === stamp.replace("Z", ".000Z") ? stamp : undefined;
}

function validRotation(plan: MCPKeyRotation, readAt?: string): boolean {
  if (!plan || !Object.keys(phases).includes(plan.phase) ||
      Object.keys(plan).some(k => !["phase", "accept_from", "retire_at", "current_last_seen", "next_last_seen"].includes(k))) return false;
  const at = utcSecond(readAt, true);
  const { accept_from: start, retire_at: end, current_last_seen: original, next_last_seen: next } = plan;
  if (!at || !utcSecond(start) || !utcSecond(end) || start <= "1970-01-01T00:00:00Z" || start >= end) return false;
  if (original !== undefined && (!utcSecond(original) || original > at || original >= end)) return false;
  if (next !== undefined && (!utcSecond(next) || next > at || next < start)) return false;
  return plan.phase === (at < start ? "scheduled" : at < end ? "overlap" : "retired");
}

function KeyRotationNotice({ plan, readAt, tr }: {
  plan: MCPKeyRotation; readAt?: string; tr: (key: Message) => string;
}) {
  const heading = tr("CAS 应用公钥交接");
  if (!validRotation(plan, readAt)) return <Alert type="warning" showIcon message={heading}
    description={tr("无法确认交接状态，请重新读取快照。")} />;
  const [label, help] = phases[plan.phase];
  const stamp = (value?: string) => value
    ? <time dateTime={value}>{value.slice(0, 19).replace("T", " ")}</time> : tr("尚未观察到");
  return <Alert type={plan.phase === "overlap" ? "warning" : "info"} showIcon
    message={<Space wrap><strong>{heading}</strong><Tag>{tr(label)}</Tag></Space>}
    description={<Space direction="vertical" size={6}>
      <div>{tr(help)}</div>
      <Space wrap size={[24, 4]}>
        <span>{tr("新钥启用")} {stamp(plan.accept_from)}</span>
        <span>{tr("原钥停用")} {stamp(plan.retire_at)}</span>
      </Space>
      <div>{tr("本副本自启动以来，最近通过校验的时间")}</div>
      <Space wrap size={[24, 4]}>
        <span>{tr("原钥")} {stamp(plan.current_last_seen)}</span>
        <span>{tr("新钥")} {stamp(plan.next_last_seen)}</span>
      </Space>
      <Typography.Text type="secondary">
        {tr("以上均为 UTC 时间，重读快照可更新。单个副本的记录无法证明全部应用已切换或查询成功。")}
      </Typography.Text>
    </Space>} />;
}

// Only a complete, consistent snapshot may offer the next integration step.
// Never substitute a default mode or display arbitrary server-provided text.
function readChecks(review: MCPIdentityReview) {
  if (!review || !Object.keys(modes).includes(review.mode) ||
      !Array.isArray(review.checks) || review.checks.length !== codes.length) return;
  const checks = new Map<CheckCode, MCPIdentityCheck["state"]>();
  for (const item of review.checks) {
    if (!item || !codes.includes(item.code) || checks.has(item.code) ||
        !["pass", "blocked", "not_applicable"].includes(item.state)) return;
    if (review.mode !== "unavailable") {
      const skipped = (item.code === "exchange_audience" && review.mode !== "exchange") ||
        (item.code === "jwt" && review.mode === "direct") ||
        (item.code === "cas_binding" && review.mode === "delegation");
      if (skipped !== (item.state === "not_applicable")) return;
    }
    checks.set(item.code, item.state);
  }
  if (review.mode === "unavailable" && !review.checks.some(item => item.state === "blocked")) return;
  return checks;
}

export function MCPIdentityCard({ review, locale, dialect, readAt }: {
  review?: MCPIdentityReview; locale: AppLocale; dialect: string; readAt?: string;
}) {
  if (review === undefined) return null;
  const tr = (key: Message) => locale === "en-US" ? english[key] : key;
  const checks = readChecks(review);
  const title = tr("MCP 身份接入检查");
  if (!checks) return <Alert type="warning" showIcon message={title}
    description={tr("检查结果缺失或不一致，无法判断接入状态。请重新读取快照。")} />;

  const { mode } = review;
  const [name, detail] = modes[mode];
  const blocked = codes.filter(code => checks.get(code) === "blocked");
  const passed = codes.filter(code => checks.get(code) === "pass");
  const skipped = codes.filter(code => checks.get(code) === "not_applicable");
  return <Card size="small" title={title}>
    <Space direction="vertical" size={10} style={{ width: "100%" }}>
      <Space wrap size={6}>
        <Typography.Text strong>{tr(name)}</Typography.Text>
        {mode !== "unavailable" && <code>mode = {mode}</code>}
      </Space>
      <div>{tr("Agent Key 只标识 Agent。")} {tr(detail)}</div>
      {blocked.length > 0 ? <Alert type="warning" showIcon message={tr("请先处理以下阻断项")}
        description={<ul style={{ paddingInlineStart: 18, margin: 0 }}>
          {blocked.map(code => <li key={code}>
            <strong>{tr(items[code][0])}</strong> · {tr(items[code][1])}
            {code === "column_grant" && dialect === "mysql" && <> {tr("请同时核对 MySQL 单表开关和 mysql_metadata_accounts 中该数据源的账号。")}</>}
          </li>)}
        </ul>} /> : mode !== "unavailable" && <Typography.Text strong>
        {tr("未发现配置阻断项。请用不同角色试查允许和拒绝的请求，再核对审计。")}
      </Typography.Text>}
      {passed.length > 0 && <Space wrap size={[0, 4]}>
        <Tag color="success">{tr("通过")}</Tag>
        {passed.map(code => <Tag key={code}>{tr(items[code][0])}</Tag>)}
      </Space>}
      {skipped.length > 0 && <Typography.Text type="secondary">
        {tr("不适用")} · {skipped.map(code => tr(items[code][0])).join(" · ")}
      </Typography.Text>}
      {(mode === "direct" || mode === "exchange") && checks.get("cas_binding") === "pass" &&
        checks.get("datasource") === "pass" && checks.get("human_token") === "pass" &&
        review.key_rotation !== undefined && <KeyRotationNotice plan={review.key_rotation} readAt={readAt} tr={tr} />}
      <Typography.Text type="secondary">
        {tr("仅检查所选 Agent 和数据源当前的 MCP-Hub 按人行权限配置。未验证数据库连接、CAS 登录或实际查询权限。")}
        {mode === "exchange" && <> {tr("换证地址只核对路径，外部域名需另行联调。")}</>}
      </Typography.Text>
    </Space>
  </Card>;
}
