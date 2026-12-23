import { DeleteOutlined, PlusOutlined } from "@ant-design/icons";
import { Alert, AutoComplete, Button, Checkbox, Drawer, Input, Radio, Select, Space, Tag } from "antd";
import { useEffect, useState } from "react";

import type { PolicyInput, PolicyView } from "@/api/types";
import type { AppLocale } from "@/i18n/locale";

import { CASBridgeHelp, MySQLScopeColumns } from "./MCPScopeHelp";
import { parseScope, previewCASScope, previewScope, scopeError, scopeRoleOptions, scopeTranslate, scopeUpdate } from "./mcpScope";
import type { ScopeRule, ScopeTarget } from "./mcpScope";

const example: ScopeRule = {
  tenant_column: "tenant_code", tenant_value: "ACME", owner_column: "owner_id",
  roles: [{ role_id: "sales", scope: "self" }, { role_id: "east", scope: "fixed", column: "region", value: "EAST" }],
  users: [{ user_id: "alice", value: "E101" }],
};
const blank: ScopeRule = { tenant_column: "", tenant_value: "", owner_column: "", roles: [], users: [] };

export function ScopePreview({ rule, userID, roles, locale, simulateCAS = false }: {
  rule: ScopeRule; userID: string; roles: string[]; locale: AppLocale; simulateCAS?: boolean;
}) {
  const tr = scopeTranslate(locale);
  const preview = simulateCAS ? previewCASScope(rule, userID, roles) : previewScope(rule, userID, roles);
  if ("reason" in preview) return <Alert showIcon type="warning" message={tr(preview.reason)} />;
  return <Alert showIcon type="info" message={tr("需同时满足以下条件")}
    description={<Space wrap size={[4, 4]}>{preview.rows.map(({ column, value }, index) =>
      <Tag key={index}><code>{column} = {value}</code></Tag>)}</Space>} />;
}

interface EditorProps {
  policy: PolicyView;
  target: ScopeTarget;
  locale: AppLocale;
  disabled: boolean;
  onClose: () => void;
  onQueue: (input: PolicyInput) => void;
}

export function MCPScopeEditor({ policy, target, locale, disabled, onClose, onQueue }: EditorProps) {
  const tr = scopeTranslate(locale);
  const [rule, setRule] = useState(() => policy.row_filter == null ? blank : parseScope(policy.row_filter));
  const [holder, setHolder] = useState("");
  const [simulateCAS, setSimulateCAS] = useState(false);
  const [roleIDs, setRoleIDs] = useState<string[]>([]);
  const [confirmed, setConfirmed] = useState(false);
  const [roleOptions, setRoleOptions] = useState<Awaited<ReturnType<typeof scopeRoleOptions>>>([]);
  const validFormat = rule !== null;
  useEffect(() => {
    if (!validFormat) return;
    let live = true;
    void scopeRoleOptions().then(options => { if (live) setRoleOptions(options); }).catch(() => {
      if (live) setRoleOptions([]);
    });
    return () => { live = false; };
  }, [validFormat]);
  const input = rule && scopeUpdate(policy, target, rule);
  const ready = !disabled && input && input.row_filter !== policy.row_filter && confirmed;
  if (!rule) return <Drawer open title={tr("MCP 按人过滤")} width={560} onClose={onClose}>
    <Alert type="error" showIcon message={tr("无法识别规则格式，请刷新并核对策略版本。")} />
  </Drawer>;
  const error = scopeError(rule);
  const update = (patch: Partial<ScopeRule>) => {
    setConfirmed(false);
    setRule({ ...rule, ...patch });
  };
  const text = (label: string, value: string, placeholder: string, maxLength: number, set: (value: string) => void) =>
    <Input autoComplete="off" aria-label={tr(label)} placeholder={placeholder} value={value} maxLength={maxLength}
      onChange={event => set(event.target.value)} />;
  return <Drawer open title={tr("MCP 按人过滤")} width={760} onClose={onClose} maskClosable={false}
    extra={<Button type="primary" disabled={!ready} onClick={() => { if (ready && input) onQueue(input); }}>{tr("加入待提交")}</Button>}>
    <Space direction="vertical" size={16} style={{ width: "100%" }}>
      <Space wrap>
        <Tag color="blue">{target.dialect === "mysql" ? "MySQL" : "PostgreSQL B2"}</Tag>
        <code>{policy.agent_id} / {policy.datasource_id} / {policy.object_name}</code>
        <Tag>{tr("策略修订")} {policy.revision}</Tag>
      </Space>
      <Alert showIcon type="info" message={tr("专用只读 Agent 的单表查询始终受租户条件限制。无匹配角色或范围冲突时拒绝查询。")}
        description={tr("仅本人范围下，人员委托和 OAuth 使用网关用户映射，CAS 桥接直接使用验签工号。固定范围默认不需要用户映射。")} />
      <CASBridgeHelp locale={locale} />
      {target.dialect === "mysql" && <MySQLScopeColumns locale={locale} />}
      <details>
        <summary style={{ cursor: "pointer" }}>{tr("查看示例（不会写入策略）")}</summary>
        <p>{tr("例如租户为 ACME，销售角色 sales 限本人，用户 alice 的工号是 E101。若同时匹配东区角色 east，将因范围冲突被拒绝。")}</p>
        <ScopePreview rule={example} userID="alice" roles={["sales"]} locale={locale} />
      </details>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(155px,1fr))", gap: 8 }}>
        <label>{tr("租户列")}{text("租户列", rule.tenant_column, "tenant_code", 63, tenant_column => update({ tenant_column }))}</label>
        <label>{tr("租户值")}{text("租户值", rule.tenant_value, "ACME", 64, tenant_value => update({ tenant_value }))}</label>
        <label>{tr("归属列")}{text("归属列", rule.owner_column, "owner_id", 63, owner_column => update({ owner_column }))}</label>
      </div>
      <div>{tr("列名限小写字母、数字和下划线，不能以数字开头或使用保留字。业务值限 1 至 64 个英文字母、数字、下划线或短横线。")}</div>
      <div>{tr("用户和角色须填写系统 ID，区分大小写，最多 128 位，仅允许英文字母、数字和 ._:@-。")}</div>
      <div>{tr("有角色管理权限时可选择当前租户的角色。手动填写时请向管理员获取用户和角色接口返回的 ID，勿填显示名。")}</div>
      <Space wrap>
        <strong>{tr("角色范围")} · {rule.roles.length}/32</strong>
        <Button size="small" icon={<PlusOutlined />} disabled={rule.roles.length >= 32}
          onClick={() => update({ roles: [...rule.roles, { role_id: "", scope: "self" }] })}>{tr("添加角色")}</Button>
      </Space>
      {rule.roles.length === 0 && <Alert type="warning" showIcon message={tr("未配置角色，所有持有人都会被拒绝。")} />}
      {rule.roles.map((role, index) => {
        const change = (next: ScopeRule["roles"][number]) => update({ roles: rule.roles.map((item, i) => i === index ? next : item) });
        return <div key={index} style={{ display: "grid", gridTemplateColumns: "minmax(100px,1fr) auto auto", gap: 8 }}>
          <AutoComplete aria-label={tr("角色 ID")} placeholder={tr("角色 ID")} options={roleOptions}
            filterOption={(input, option) => !!option?.label.toLowerCase().includes(input.toLowerCase())}
            value={role.role_id} onChange={role_id => change({ ...role, role_id })}>
            <Input autoComplete="off" maxLength={128} aria-label={tr("角色 ID")} />
          </AutoComplete>
          <Select aria-label={tr("角色范围")} value={role.scope} style={{ minWidth: 126 }}
            options={[{ value: "self", label: tr("仅本人") }, { value: "fixed", label: tr("固定范围") }]}
            onChange={scope => { if (scope !== role.scope) change(scope === "self" ? { role_id: role.role_id, scope }
              : { role_id: role.role_id, scope: "fixed", column: "", value: "" }); }} />
          <Button danger type="text" aria-label={tr("移除角色映射")} icon={<DeleteOutlined />}
            onClick={() => update({ roles: rule.roles.filter((_, i) => i !== index) })} />
          {role.scope === "fixed" && <>
            {text("固定列", role.column, tr("固定列"), 63, column => change({ ...role, column }))}
            {text("固定值", role.value, tr("固定值"), 64, value => change({ ...role, value }))}
          </>}
        </div>;
      })}
      <Space wrap>
        <strong>{tr("用户映射")} · {rule.users.length}/128</strong>
        <Button size="small" icon={<PlusOutlined />} disabled={rule.users.length >= 128}
          onClick={() => update({ users: [...rule.users, { user_id: "", value: "" }] })}>{tr("添加用户映射")}</Button>
      </Space>
      <div>{tr("CAS 专用策略必须保持 0 条用户映射，无需为每名员工创建网关账号。其他接入方式请保留所需映射。")}</div>
      {rule.users.map((user, index) => {
        const change = (next: ScopeRule["users"][number]) => update({ users: rule.users.map((item, i) => i === index ? next : item) });
        return <div key={index} style={{ display: "grid", gridTemplateColumns: "minmax(86px,1fr) minmax(86px,1fr) auto", gap: 8 }}>
          {text("用户 ID", user.user_id, tr("用户 ID"), 128, user_id => change({ ...user, user_id }))}
          {text("归属值", user.value, tr("归属值"), 64, value => change({ ...user, value }))}
          <Button danger type="text" aria-label={tr("移除用户映射")} icon={<DeleteOutlined />}
            onClick={() => update({ users: rule.users.filter((_, i) => i !== index) })} />
          <Checkbox style={{ gridColumn: "1 / -1" }} checked={!!user.restrict}
            onChange={event => change({ ...user, restrict: event.target.checked })}>{tr("固定范围内也仅限本人")}</Checkbox>
        </div>;
      })}
      {error && <Alert showIcon type="warning" message={tr(error)} />}
      <strong>{tr("模拟持有人")}</strong>
      <Radio.Group value={simulateCAS} onChange={event => {
        setSimulateCAS(event.target.value);
        setHolder("");
        setRoleIDs([]);
      }}>
        <Radio.Button value={false}>{tr("网关用户")}</Radio.Button>
        <Radio.Button value={true}>{tr("CAS 工号")}</Radio.Button>
      </Radio.Group>
      <div>{tr(simulateCAS
        ? "仅用虚构工号和映射后的角色 ID 演示。切换模拟不会启用 CAS，也不会验证签名、组映射或数据库权限。"
        : "仅在本地预览本条规则。不查询数据库，不校验实际身份、凭据状态或其他策略。")}</div>
      {simulateCAS && rule.users.length > 0 ? <Alert showIcon type="warning"
        message={tr("CAS 桥接要求用户映射为空。请核对专用 Agent 和策略，避免误删其他用户的限制。")} />
      : <>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(180px,1fr))", gap: 8 }}>
        {simulateCAS ? text("示例工号", holder, tr("示例工号"), 64, setHolder)
          : text("持有人用户 ID", holder, tr("持有人用户 ID"), 128, setHolder)}
        <Select mode="tags" aria-label={tr(simulateCAS ? "映射后的角色 ID" : "持有人角色 ID")}
          placeholder={tr(simulateCAS ? "映射后的角色 ID" : "持有人角色 ID")} value={roleIDs} onChange={setRoleIDs}
          options={Array.from(new Set(rule.roles.map(item => item.role_id).filter(Boolean)), value => ({ value }))} />
      </div>
      {holder && !error && <ScopePreview rule={rule} userID={holder} roles={roleIDs} locale={locale} simulateCAS={simulateCAS} />}
      </>}
      <Checkbox checked={confirmed} disabled={!input} onChange={event => setConfirmed(event.target.checked)}>
        {tr("已核对目标表和映射。提交会覆盖本条授权的行过滤，移除用户限制可能扩大访问范围。")}
      </Checkbox>
    </Space>
  </Drawer>;
}
