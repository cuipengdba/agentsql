import { describe, expect, it } from "vitest";
import type { TaskReadGrantRequestView } from "@/api/types";
import { approvalRows, requestState, reviewable } from "./taskApprovalInbox";

const now = Date.parse("2026-01-01T10:00:00Z");
const request: TaskReadGrantRequestView = {
  id: "r", tenant_id: "workspace", agent_id: "a", datasource_id: "ds", requester_user_id: "owner",
  review_policy_revision: 1, review_policy_changed: false, sql_sha256: "digest",
  expires_at: "2026-01-01T10:02:00Z", created_at: "2026-01-01T09:59:00Z", status: "pending",
  completed_approvals: 1, required_approvals: 2, risk_level: "high", ticket_reference: "OPS-42", can_review: true,
};

describe("task approval inbox", () => {
  it("sorts my work by deadline, narrows by ticket and leaves history in its original order", () => {
    const rows = [request, { ...request, id: "first", expires_at: "2026-01-01T10:01:00Z", ticket_reference: "QA-12" },
      { ...request, id: "other", can_review: false }];
    expect(approvalRows(rows, "mine", "reviewer", "", now).map(row => row.id)).toEqual(["first", "r"]);
    expect(approvalRows(rows, "mine", "reviewer", " ops-4 ", now)).toEqual([request]);
    expect(approvalRows(rows, "pending", "reviewer", "", now).map(row => row.id)).toEqual(["r", "first", "other"]);
  });

  it("requires affirmative server eligibility and rejects self, prior reviewers and expired requests", () => {
    expect(reviewable(request, "owner", now)).toBe(false);
    expect(reviewable(request, undefined, now)).toBe(false);
    expect(reviewable(request, "reviewer", Date.parse(request.expires_at))).toBe(false);
    expect(reviewable({ ...request, can_review: undefined }, "reviewer", now)).toBe(false);
    expect(reviewable({ ...request, completed_approvals: 2 }, "reviewer", now)).toBe(false);
    expect(reviewable({ ...request, review_timeline: [{ step: 1, reviewer_user_id: "reviewer", decision: "approved", created_at: request.created_at }] }, "reviewer", now)).toBe(false);
  });

  it("separates stale policies and expired requests from terminal states", () => {
    const later = now + 180_000;
    expect(requestState(request, later)).toBe("expired");
    expect(requestState({ ...request, review_policy_changed: true }, now)).toBe("policy_changed");
    expect(requestState({ ...request, status: "issued", grant_revoked_at: request.expires_at }, later)).toBe("revoked");
    expect(requestState({ ...request, status: "rejected" }, later)).toBe("rejected");
    expect(approvalRows([{ ...request, review_policy_changed: true }], "mine", "reviewer", "", now)).toEqual([]);
  });
});
