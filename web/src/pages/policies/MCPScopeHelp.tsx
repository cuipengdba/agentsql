import { Alert } from "antd";

import type { AppLocale } from "@/i18n/locale";

import { scopeTranslate } from "./mcpScope";
import type { ScopeTarget } from "./mcpScope";

export function MCPScopeHelp({ target, locale, reason, canImport, pending }: {
  target: ScopeTarget; locale: AppLocale; reason: string | null; canImport: boolean; pending: boolean;
}) {
  const tr = scopeTranslate(locale);
  if (reason) return <Alert className="cfg-inline-alert" type="info" showIcon
    message={tr("MCP 按人过滤暂不可用")} description={tr(reason)} />;
  return <Alert className="cfg-inline-alert" type="info" showIcon
    message={tr(target.dialect === "mysql" ? "MySQL 单表查询可按 MCP 用户过滤" : "PostgreSQL B2 单表查询可按 MCP 用户过滤")}
    description={<>
      <div>{tr(target.dialect === "mysql"
        ? "在默认库的表允许策略上选择「按人过滤」。表名可用 table 或 database.table。列策略须用 database.table，需登记输出列和所有过滤列的引用权限。"
        : "在已有的 schema.table 允许策略上选择「按人过滤」。保留独立的静态行过滤策略，不要为配置此功能临时开放整张表。")}</div>
      <div>{tr("专用只读 Agent 可使用人员委托令牌、企业 MCP OAuth 或 CAS 桥接。仅共享 Agent Key 无法识别实际用户。")}</div>
      <CASBridgeHelp locale={locale} />
      {!canImport && <div>{tr("批量迁移需要策略、角色和用户管理权限。")}</div>}
      {pending && canImport && <div>{tr("批量迁移前请先处理待提交的变更。")}</div>}
    </>} />;
}

export function CASBridgeHelp({ locale }: { locale: AppLocale }) {
  const tr = scopeTranslate(locale);
  return <details style={{ overflowWrap: "anywhere" }}>
    <summary style={{ cursor: "pointer" }}>{tr("已有 CAS 登录，如何免维护逐人映射？")}</summary>
    <ol style={{ paddingInlineStart: 22, marginBlock: 8 }}>
      <li>{tr("应用后台验证 CAS 登录，仅由受信后台为短效身份断言签名。不要转发 CAS 票据。仅传用户名或角色无法认证。")}</li>
      <li>{tr("网关管理员须单独配置 mcp.cas_bridge，绑定租户、专用只读 Agent 和数据源，并将 groups 映射到本租户的查询角色 ID。")}</li>
      <li>{tr("在表策略中配置租户条件、归属列和角色范围，用户映射留空。仅本人按验签后的 employee_id 匹配归属列，固定范围使用管理员指定的列和值。")}</li>
    </ol>
    <p>{tr("例如业务组 sales-team 映射到网关角色 sales。该角色限本人时，示例工号 E101 只匹配本租户中 owner_id 为 E101 的行。")}</p>
    <strong>{tr("此页无法启用桥接。请勿在示例或模拟中粘贴密钥、票据、断言或真实用户数据。")}</strong>
  </details>;
}

export function MySQLScopeColumns({ locale }: { locale: AppLocale }) {
  const tr = scopeTranslate(locale);
  return <Alert type="info" showIcon
    message={tr("请在 database.table 列策略中登记输出列，并为租户列、归属列和固定范围列登记引用权限。")}
    description={tr("过滤列须为非生成列。VARCHAR（utf8mb4、utf8mb3 或 ascii）和 VARBINARY 按字节精确匹配。整数值请用规范十进制格式。")} />;
}
