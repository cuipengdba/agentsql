import { request } from "@/api/client";
import { confirmedPolicyRevision, PolicyReviewError } from "@/api/policies";
import type { PolicyView } from "@/api/types";

import { httpStatus } from "../config/utils";
import type { PolicyScope } from "./commit";

export type PostgresEnrollmentScope = PolicyScope & { dialect: string | undefined };

export type EnrollmentResult =
  | "enrolled" | "ineligible" | "readFailed" | "conflict" | "denied"
  | "badVersion" | "catalog" | "rejected" | "unknown";

const simpleName = /^[a-z_][a-z0-9_]{0,62}$/;

// Stay within the PostgreSQL identifier length limit and never normalize an ambiguous name.
export function enrollmentColumns(policy: PolicyView, scope: PostgresEnrollmentScope): string[] | null {
  if (scope.dialect !== "postgres" || !scope.agentID || !scope.datasourceID ||
      policy.agent_id !== scope.agentID || policy.datasource_id !== scope.datasourceID ||
      !policy.id || policy.id === "." || policy.id === ".." ||
      policy.object_type !== "column" || policy.action !== "allow" || policy.row_filter != null ||
      policy.relation_binding_id != null || policy.legacy_unrepresentable ||
      (policy.column_permissions !== undefined &&
        (!Array.isArray(policy.column_permissions) || policy.column_permissions.length > 0)) ||
      !Number.isSafeInteger(policy.revision) || (policy.revision ?? 0) < 1 ||
      !policy.created_at || !policy.updated_at ||
      typeof policy.object_name !== "string" || typeof policy.columns !== "string") return null;
  const parts = policy.object_name.split(".");
  if (parts.length !== 2 || !parts.every((part) => simpleName.test(part))) return null;
  const columns = policy.columns.split(",");
  if (columns.length > 128 || columns.some((column) => !simpleName.test(column)) ||
      new Set(columns).size !== columns.length) return null;
  return columns;
}

function matchesEnrollment(row: PolicyView, saved: PolicyView, columns: string[]): boolean {
  if (!saved || saved.id !== row.id || saved.agent_id !== row.agent_id ||
      saved.datasource_id !== row.datasource_id || saved.object_type !== "column" ||
      saved.object_name !== row.object_name || saved.action !== "allow" || saved.row_filter != null ||
      saved.created_at !== row.created_at || saved.columns !== row.columns ||
      !Number.isSafeInteger(saved.revision) || saved.revision !== (row.revision ?? 0) + 1 ||
      typeof saved.relation_binding_id !== "string" || !saved.relation_binding_id ||
      !Array.isArray(saved.column_permissions) || saved.column_permissions.length !== 2 * columns.length) return false;
  const ordinals = new Set<number>();
  for (const name of columns) {
    const pair = saved.column_permissions.filter((grant) => grant.column_name === name);
    const ordinal = pair[0]?.column_ordinal;
    if (pair.length !== 2 || !pair.some((grant) => grant.usage === "output") ||
        !pair.some((grant) => grant.usage === "reference") ||
        !Number.isSafeInteger(ordinal) || ordinal < 1 || pair[1].column_ordinal !== ordinal ||
        ordinals.has(ordinal)) return false;
    ordinals.add(ordinal);
  }
  return true;
}

// No caller-provided SQL. Both the table and every projected column come from the reviewed policy.
export async function enrollPostgresColumns(
  policy: PolicyView, scope: PostgresEnrollmentScope, isCurrent: () => boolean,
): Promise<EnrollmentResult | null> {
  if (!isCurrent()) return null;
  const row = { ...policy };
  const columns = enrollmentColumns(row, scope);
  if (!columns) return "ineligible";
  let writing = false;
  try {
    const etag = await confirmedPolicyRevision(row, true);
    if (!isCurrent()) return null;
    if (!etag.endsWith(`-r${row.revision}"`)) return "badVersion";
    const quote = (name: string) => `"${name}"`;
    const sql = `SELECT ${columns.map(quote).join(", ")} FROM ${row.object_name.split(".").map(quote).join(".")}`;
    writing = true;
    const saved = await request<PolicyView>({
      method: "POST", url: `/policies/${encodeURIComponent(row.id)}/bind-postgres`,
      data: { sql }, headers: { "If-Match": etag }, suppressErrorMessage: true,
    });
    if (!isCurrent()) return null;
    return matchesEnrollment(row, saved, columns) ? "enrolled" : "unknown";
  } catch (error: unknown) {
    if (!isCurrent()) return null;
    const status = httpStatus(error);
    if (status === 401 || status === 403) return "denied";
    if (status === 404 || status === 412) return "conflict";
    if (status === 428) return "badVersion";
    if (!writing) {
      if (error instanceof PolicyReviewError && error.reason === "策略已变化，请刷新并重新选择") return "conflict";
      return "readFailed";
    }
    // An error while releasing the catalog lease or rereading the policy can follow a successful commit.
    if (status === 409) return "catalog";
    if (status === 400 || status === 422) return "rejected";
    return "unknown";
  }
}
