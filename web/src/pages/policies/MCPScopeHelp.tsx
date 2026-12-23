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
      <div>{tr("请使用专用只读 Agent 和人员委托令牌或企业 MCP OAuth。仅共享 Agent Key 无法识别实际用户。")}</div>
      {!canImport && <div>{tr("批量迁移需要策略、角色和用户管理权限。")}</div>}
      {pending && canImport && <div>{tr("批量迁移前请先处理待提交的变更。")}</div>}
    </>} />;
}

export function MySQLScopeColumns({ locale }: { locale: AppLocale }) {
  const tr = scopeTranslate(locale);
  return <Alert type="info" showIcon
    message={tr("请在 database.table 列策略中登记输出列，并为租户列、归属列和固定范围列登记引用权限。")}
    description={tr("过滤列须为非生成列。VARCHAR（utf8mb4、utf8mb3 或 ascii）和 VARBINARY 按字节精确匹配。整数值请用规范十进制格式。")} />;
}
