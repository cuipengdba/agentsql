import type { TaskReadGrantRequestView } from "@/api/types";

export type RequestState = TaskReadGrantRequestView["status"] | "expired" | "policy_changed" | "revoked";
export type ApprovalFilter = RequestState | "all" | "mine";

export function requestState(item: TaskReadGrantRequestView, now: number): RequestState {
  if (item.grant_revoked_at) return "revoked";
  if (item.status === "issued" || item.status === "rejected") return item.status;
  if (!(Date.parse(item.expires_at) > now)) return "expired";
  if (item.review_policy_changed) return "policy_changed";
  return item.status;
}

export function reviewable(item: TaskReadGrantRequestView, actor: string | undefined, now: number): boolean {
  return Boolean(actor && item.can_review === true && item.requester_user_id !== actor &&
    requestState(item, now) === "pending" && item.completed_approvals < item.required_approvals &&
    !item.review_timeline?.some(step => step.reviewer_user_id === actor || step.decision !== "approved"));
}

export function approvalRows(items: TaskReadGrantRequestView[], filter: ApprovalFilter, actor: string | undefined,
  ticket: string, now: number): TaskReadGrantRequestView[] {
  const text = ticket.trim().toUpperCase();
  const rows = items.filter(item => {
    if (text && !item.ticket_reference?.toUpperCase().includes(text)) return false;
    if (filter === "mine") return reviewable(item, actor, now);
    return filter === "all" || requestState(item, now) === filter;
  });
  if (filter === "mine") rows.sort((a, b) => Date.parse(a.expires_at) - Date.parse(b.expires_at) || a.id.localeCompare(b.id));
  return rows;
}
