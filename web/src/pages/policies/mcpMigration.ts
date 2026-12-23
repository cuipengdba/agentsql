import { migrateMCPScope, readPolicyRevision } from "@/api/policies";
import type { MigrationResult } from "@/api/policies";
import type { PolicyView } from "@/api/types";

import { parseScope } from "./mcpScope";
import type { ScopeRule } from "./mcpScope";

const csvHeader = "type,id,scope,column,value,restrict";
const roleRows = [csvHeader, "role,sales,self,,,", "role,east,fixed,region,EAST,"];
export const casMigrationTemplate = [...roleRows, ""].join("\r\n");
export const migrationTemplate = [
  ...roleRows,
  "user,alice,,,S001,true", "user,bob,,,S002,false", "",
].join("\r\n");
const hash = (s: unknown): s is string => typeof s === "string" && /^[a-f0-9]{64}$/.test(s);
const validID = /^[A-Za-z0-9._:@-]{1,128}$/;
const validCode = /^[A-Za-z0-9_-]{1,64}$/;

export function canMigrate(permissions: string[]) {
  return ["strategy.manage", "role.manage", "user.manage"].every(id => permissions.includes(id));
}

export class ImportError extends Error {
  constructor(message: string, readonly line?: number) { super(message); }
}

export async function readMappingFile(file: Pick<File, "name" | "size" | "arrayBuffer">, kind: "csv" | "json") {
  if (!file.name.toLowerCase().endsWith("." + kind) || !file.size || file.size > 65_536)
    throw new ImportError("请选择正确格式的非空文件，大小不能超过 64 KiB。");
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer());
  } catch {
    throw new ImportError("无法读取文件，请确认使用 UTF-8 编码。");
  }
}

// All supported cells are single-line ASCII identifiers, codes or enums.
// Quoting whole cells is allowed. Commas and escapes have no valid use inside them.
export function parseMappingCSV(text: string): Pick<ScopeRule, "roles" | "users"> {
  const rows = text.replace(/^\uFEFF/, "").split(/\r?\n/);
  if (rows[rows.length - 1] === "") rows.pop();
  const fields = (line: string) => line.split(",").map(s => s.replace(/^"([^"]*)"$/, "$1"));
  if (fields(rows[0] ?? "").join(",") !== csvHeader)
    throw new ImportError("表头不匹配，请使用下载的 CSV 模板。", 1);
  if (rows.length > 161) throw new ImportError("每条规则最多配置 32 个角色和 128 个用户。");
  const roles: ScopeRule["roles"] = [], users: ScopeRule["users"] = [];
  for (let i = 1; i < rows.length; i++) {
    const cells = fields(rows[i]);
    const [type, id, scope, column, value, restrict] = cells;
    const line = i + 1;
    if (cells.length !== 6 || (type !== "role" && type !== "user"))
      throw new ImportError("每行必须有六列，首列为 role 或 user。", line);
    if (!validID.test(id)) throw new ImportError("请填写有效的网关 ID，不能使用显示名或空格。", line);
    if (type === "role") {
      if (roles.some(r => r.role_id === id)) throw new ImportError("角色 ID 重复。", line);
      if (scope === "self" && !column && !value && !restrict) roles.push({ role_id: id, scope });
      else if (scope === "fixed" && /^[a-z_][a-z0-9_]{0,62}$/.test(column) && validCode.test(value) && !restrict)
        roles.push({ role_id: id, scope, column, value });
      else throw new ImportError("角色范围须为 self 或 fixed，只有 fixed 需要填写列名和值。角色行的 restrict 须留空。", line);
    } else {
      if (scope || column || !validCode.test(value) || !/^(true|false)$/i.test(restrict))
        throw new ImportError("用户行只填 ID、工号和 true 或 false，scope 与 column 须留空。", line);
      if (users.some(u => u.user_id === id || u.value === value))
        throw new ImportError("用户 ID 或工号重复。", line);
      users.push({ user_id: id, value, restrict: restrict.toLowerCase() === "true" });
    }
    if (roles.length > 32 || users.length > 128)
      throw new ImportError("每条规则最多配置 32 个角色和 128 个用户。", line);
  }
  if (!roles.length) throw new ImportError("至少需要一条角色范围，不能导入空规则。");
  return { roles, users };
}

export type Receipt = {
  policy_id: string; agent_id: string; datasource_id: string; object_name: string;
  revision: number; rollback_filter: string; rollback_proof: string;
};
export type Draft = { row_filter: string; rollback_proof?: string };

export function parseReceipt(text: string, policy: PolicyView): Draft {
  const invalid = new ImportError("回执格式无效，或与当前策略和修订不匹配。请检查回执并刷新策略。");
  let r: Receipt;
  try { r = JSON.parse(text); } catch { throw invalid; }
  if (!r || r.policy_id !== policy.id || r.agent_id !== policy.agent_id ||
      r.datasource_id !== policy.datasource_id || r.object_name !== policy.object_name ||
      r.revision !== policy.revision || !hash(r.rollback_proof) || typeof r.rollback_filter !== "string" ||
      !parseScope(r.rollback_filter)) throw invalid;
  // Read only the two payload fields. The gateway authenticates the proof on both requests.
  return { row_filter: r.rollback_filter, rollback_proof: r.rollback_proof };
}

export type Review = { policy: PolicyView; etag: string; draft: Draft; result: MigrationResult };

export async function previewMigration(policy: PolicyView, draft: Draft): Promise<Review> {
  const { revision: etag } = await readPolicyRevision(policy, true);
  const result = await migrateMCPScope(policy.id, etag, {
    ...draft, operation: draft.rollback_proof ? "rollback-preview" : "preview",
  });
  if (!result || result.revision !== policy.revision || typeof result.ready !== "boolean" ||
      !Array.isArray(result.issues) || !result.issues.every(x => x && typeof x.code === "string" &&
        (x.id === undefined || typeof x.id === "string")) ||
      !Array.isArray(result.changes) || !result.changes.every(x => x && typeof x.user_id === "string" &&
        typeof x.before === "string" && typeof x.after === "string") ||
      !result.checks || !["delegation", "oauth", "agent", "datasource", "columns"].every(
        key => typeof result.checks[key as keyof MigrationResult["checks"]] === "boolean") ||
      (result.checks.cas_bridge !== undefined && typeof result.checks.cas_bridge !== "boolean") ||
      (result.checks.cas_bridge && (result.checks.delegation || result.checks.oauth ||
        result.changes.some(x => !x.user_id.startsWith("group:") || !x.user_id.slice(6)) ||
        (result.ready && parseScope(draft.row_filter)?.users.length !== 0))) ||
      (result.ready && (!hash(result.digest) || result.issues.length)))
    throw new ImportError("无法核对预览结果或策略版本，请刷新后重试。");
  return { policy, etag, draft, result };
}

export async function submitMigration({ policy, etag, draft, result }: Review): Promise<Receipt | null> {
  if (!result.ready || result.issues.length || !hash(result.digest) || result.revision !== policy.revision)
    throw new ImportError("请重新检查并预览。");
  // Preserve the reviewed ETag and digest. Never retry a mutation against a newer revision.
  const reply = await migrateMCPScope(policy.id, etag, {
    ...draft, operation: draft.rollback_proof ? "rollback" : "apply", digest: result.digest,
  });
  if (!reply.ready || !Number.isSafeInteger(reply.revision) || reply.revision <= result.revision)
    throw new Error("invalid migration response");
  if (draft.rollback_proof) return null;
  if (!hash(reply.rollback_proof) || typeof reply.rollback_filter !== "string" || !parseScope(reply.rollback_filter))
    throw new Error("invalid rollback proof");
  return { policy_id: policy.id, datasource_id: policy.datasource_id, agent_id: policy.agent_id,
    object_name: policy.object_name, revision: reply.revision,
    rollback_filter: reply.rollback_filter, rollback_proof: reply.rollback_proof };
}
