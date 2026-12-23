import { request, requestWithRevision } from "./client";
import type { DeleteView, PageResp, PolicyInput, PolicyPreflightView, PolicyView, ResourcePageQuery } from "./types";

export interface MigrationResult {
  ready: boolean;
  revision: number;
  checks: { delegation: boolean; oauth: boolean; cas_bridge?: boolean; agent: boolean; datasource: boolean; columns: boolean };
  issues: { code: string; id?: string }[];
  changes: { user_id: string; before: string; after: string }[];
  digest?: string;
  rollback_filter?: string;
  rollback_proof?: string;
}

export interface MigrationRequest {
  operation: "preview" | "apply" | "rollback-preview" | "rollback";
  row_filter: string;
  rollback_proof?: string;
  digest?: string;
}

export function migrateMCPScope(id: string, revision: string, input: MigrationRequest): Promise<MigrationResult> {
  return request<MigrationResult>({
    method: "POST", url: `/policies/${encodeURIComponent(id)}/mcp-migration`,
    headers: { "If-Match": revision }, data: input, suppressErrorMessage: true,
  });
}

export interface PolicyQuery extends ResourcePageQuery {
  agent_id?: string;
  datasource_id?: string;
}

export function listPolicies(params: PolicyQuery = {}, signal?: AbortSignal): Promise<PageResp<PolicyView>> {
  return request<PageResp<PolicyView>>({ method: "GET", url: "/policies", params, signal });
}

export function createPolicy(input: PolicyInput): Promise<PolicyView> {
  return request<PolicyView>({ method: "POST", url: "/policies", data: input, suppressErrorMessage: true });
}

export function updatePolicy(id: string, input: PolicyInput, revision: string): Promise<PolicyView> {
  return request<PolicyView>({
    method: "PUT", url: `/policies/${encodeURIComponent(id)}`, data: input,
    headers: { "If-Match": revision }, suppressErrorMessage: true,
  });
}

export function deletePolicy(id: string, revision: string): Promise<DeleteView> {
  return request<DeleteView>({
    method: "DELETE", url: `/policies/${encodeURIComponent(id)}`,
    headers: { "If-Match": revision }, suppressErrorMessage: true,
  });
}

export class PolicyReviewError extends Error {
  constructor(readonly reason:
    | "缺少策略版本，请刷新后重新选择"
    | "策略已变化，请刷新并重新选择"
    | "此策略含结构化列授权，不能使用普通表单覆盖"
    | "策略变更不完整，请刷新后重新选择"
    | "无法核对策略版本，未发起写入。请刷新后重新选择，并检查代理的 ETag 响应头。") {
    super(reason);
  }
}

// The previewed policy, not a newly fetched revision, is the user's intent.
export async function confirmedPolicyRevision(before: PolicyView, editing: boolean): Promise<string> {
  return (await readPolicyRevision(before, editing)).revision;
}

export async function readPolicyRevision(before: PolicyView, editing = false): Promise<{ data: PolicyView; revision: string }> {
  if (!Number.isSafeInteger(before.revision) || (before.revision ?? 0) < 1) {
    throw new PolicyReviewError("缺少策略版本，请刷新后重新选择");
  }
  const { data: current, revision } = await requestWithRevision<PolicyView>({
    method: "GET", url: `/policies/${encodeURIComponent(before.id)}`, suppressErrorMessage: true,
  });
  if (current.id !== before.id || current.agent_id !== before.agent_id ||
      current.datasource_id !== before.datasource_id || current.revision !== before.revision ||
      current.created_at !== before.created_at || current.updated_at !== before.updated_at ||
      current.object_type !== before.object_type || current.object_name !== before.object_name ||
      current.relation_binding_id !== before.relation_binding_id ||
      current.legacy_unrepresentable !== before.legacy_unrepresentable ||
      JSON.stringify(current.column_permissions ?? []) !== JSON.stringify(before.column_permissions ?? []) ||
      current.action !== before.action || current.columns !== before.columns || current.row_filter !== before.row_filter) {
    throw new PolicyReviewError("策略已变化，请刷新并重新选择");
  }
  if (editing && (current.legacy_unrepresentable || current.relation_binding_id || current.column_permissions?.length)) {
    throw new PolicyReviewError("此策略含结构化列授权，不能使用普通表单覆盖");
  }
  // Match the gateway's canonical UTF-8, unpadded Base64URL ID and decimal revision.
  // Never substitute a locally computed If-Match for a missing or inconsistent header.
  const bytes = new TextEncoder().encode(current.id);
  const encoded = btoa(bytes.reduce((text, byte) => text + String.fromCharCode(byte), ""))
    .replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
  if (!encoded || revision !== '"policy-' + encoded + '-r' + current.revision + '"') {
    throw new PolicyReviewError("无法核对策略版本，未发起写入。请刷新后重新选择，并检查代理的 ETag 响应头。");
  }
  return { data: current, revision };
}

export function preflightPolicy(input: { agent_id: string; datasource_id: string; sql: string }, signal?: AbortSignal): Promise<PolicyPreflightView> {
  return request<PolicyPreflightView>({ method: "POST", url: "/policies/preflight", data: input, signal, suppressErrorMessage: true });
}

export interface MySQLColumnGrant {
  column: string;
  usage: "output" | "reference";
}

export function bindMySQLColumnPolicy(
  id: string,
  revision: string,
  shape: { schema: string; table: string; grants: MySQLColumnGrant[] },
): Promise<PolicyView> {
  return request<PolicyView>({
    method: "POST",
    url: `/policies/${encodeURIComponent(id)}/bind-mysql`,
    headers: { "If-Match": revision },
    data: shape,
  });
}
