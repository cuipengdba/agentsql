import { confirmedPolicyRevision, createPolicy, deletePolicy, PolicyReviewError, updatePolicy } from "@/api/policies";
import type { PolicyInput, PolicyView } from "@/api/types";
import type english from "@/i18n/en.json";

import { httpStatus } from "../config/utils";

export type PolicyChange =
  | { kind: "create"; id: string; after: PolicyInput; before?: never }
  | { kind: "update"; id: string; before: PolicyView; after: PolicyInput }
  | { kind: "delete"; id: string; before: PolicyView; after?: never };

export type PolicyScope = { agentID: string; datasourceID: string };

type Outcome =
  | { state: "submitted" | "unstarted" }
  | { state: "conflict" | "rejected" | "unknown" | "blocked"; reason: keyof typeof english; status?: number };

export type PolicyReceipt = {
  id: string;
  kind: PolicyChange["kind"];
  target: string;
} & Outcome;

export function removePending(changes: PolicyChange[], id: string): PolicyChange[] {
  return changes.filter((change) => change.id !== id);
}

export function removesDenial(change: PolicyChange): boolean {
  return change.before?.action === "deny" && (change.kind === "delete" ||
    change.after.action !== "deny" || change.after.object_name !== change.before.object_name ||
    change.after.object_type !== change.before.object_type);
}

function receipt(change: PolicyChange, outcome: Outcome): PolicyReceipt {
  // Retain a display summary only. The stopped write must never become a draft again.
  const describe = (row: PolicyInput) => [row.object_type, row.object_name, row.action].join(" ");
  const target = change.kind === "update" ? [describe(change.before), describe(change.after)].join(" → ")
    : describe(change.kind === "delete" ? change.before : change.after);
  return { id: change.id, kind: change.kind, target, ...outcome };
}

function stopped(error: unknown, writing: boolean): Outcome {
  const status = httpStatus(error);
  if (!writing && error instanceof PolicyReviewError) {
    return { state: error.reason === "策略已变化，请刷新并重新选择" ? "conflict" : "blocked", reason: error.reason };
  }
  switch (status) {
    case 404:
    case 412:
      return { state: "conflict", status, reason: "策略已变化或已删除，请刷新后重新选择" };
    case 401:
    case 403:
      return { state: "rejected", status, reason: "请核对登录状态和策略管理权限。" };
    case 428:
      return { state: "rejected", status, reason: "未收到策略版本，请检查控制台版本及代理请求头" };
    case 409:
      return { state: "conflict", status, reason: "请刷新后核对策略编号、列授权和关联的表策略，再重新选择。" };
    case 400:
    case 422:
      return { state: "rejected", status, reason: "请检查策略内容和版本信息，刷新后重新选择。" };
    default:
      // A timeout, a proxy error or a malformed acknowledgement can follow a committed write.
      return writing
        ? { state: "unknown", status, reason: "写入可能已生效。请刷新并核对当前策略，确认仍需变更后再重新选择。" }
        : { state: "blocked", status, reason: "无法核对策略版本，未发起写入。请刷新后重新选择，并检查代理的 ETag 响应头。" };
  }
}

function matchesScope(row: PolicyInput, id: string, scope: PolicyScope): boolean {
  return row.id === id && row.agent_id === scope.agentID && row.datasource_id === scope.datasourceID;
}

export async function submitPolicyChanges(
  changes: PolicyChange[], scope: PolicyScope, isCurrent: () => boolean,
): Promise<{ receipts: PolicyReceipt[]; pending: PolicyChange[] } | null> {
  const receipts: PolicyReceipt[] = [];
  for (const [index, change] of changes.entries()) {
    if (!isCurrent()) return null;
    let writing = false;
    try {
      if ((change.before && !matchesScope(change.before, change.id, scope)) ||
          (change.after && !matchesScope(change.after, change.id, scope))) {
        throw new PolicyReviewError("策略变更不完整，请刷新后重新选择");
      }
      const revision = change.kind === "create" ? "" : await confirmedPolicyRevision(change.before, change.kind === "update");
      if (!isCurrent()) return null;
      writing = true;
      if (change.kind === "delete") {
        const result = await deletePolicy(change.id, revision);
        if (result?.deleted !== true) throw new Error("Unconfirmed deletion");
      } else {
        const saved = change.kind === "create" ? await createPolicy(change.after)
          : await updatePolicy(change.id, change.after, revision);
        if (!saved || !matchesScope(saved, change.id, scope) ||
            saved.object_type !== change.after.object_type || saved.object_name !== change.after.object_name ||
            saved.action !== change.after.action || saved.columns !== change.after.columns ||
            saved.row_filter !== change.after.row_filter || !Number.isSafeInteger(saved.revision) ||
            (saved.revision ?? 0) <= (change.before?.revision ?? 0)) {
          throw new Error("Unconfirmed policy write");
        }
      }
      if (!isCurrent()) return null;
      receipts.push(receipt(change, { state: "submitted" }));
    } catch (error: unknown) {
      if (!isCurrent()) return null;
      const pending = changes.slice(index + 1);
      receipts.push(receipt(change, stopped(error, writing)));
      for (const next of pending) receipts.push(receipt(next, { state: "unstarted" }));
      return { receipts, pending };
    }
  }
  return { receipts, pending: [] };
}
