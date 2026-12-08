import { request } from "./client";
import type { TaskReadGrantRequestInput, TaskReadGrantRequestView, TaskReadGrantReviewPolicy, TaskReadGrantView } from "./types";

type ReviewPolicyInput = Pick<TaskReadGrantReviewPolicy, "revision" | "required_approvals" | "max_validity_seconds" | "max_uses" | "risk_level" | "reviewer_role_id">;

export function taskReadGrantReviewPolicy(datasourceID: string): Promise<TaskReadGrantReviewPolicy> {
  return request<TaskReadGrantReviewPolicy>({ method: "GET", url: `/task-read-grant-review-policies/${encodeURIComponent(datasourceID)}` });
}

export function saveTaskReadGrantReviewPolicy(datasourceID: string, input: ReviewPolicyInput): Promise<TaskReadGrantReviewPolicy> {
  return request<TaskReadGrantReviewPolicy>({ method: "PUT", url: `/task-read-grant-review-policies/${encodeURIComponent(datasourceID)}`, data: input });
}

export function listTaskReadGrants(agentID?: string): Promise<TaskReadGrantView[]> {
  return request<TaskReadGrantView[]>({ method: "GET", url: "/task-read-grants", params: { agent_id: agentID } });
}

export function listTaskReadGrantRequests(agentID?: string): Promise<TaskReadGrantRequestView[]> {
  return request<TaskReadGrantRequestView[]>({ method: "GET", url: "/task-read-grant-requests", params: { agent_id: agentID } });
}

export function getTaskReadGrantRequest(id: string): Promise<TaskReadGrantRequestView> {
  return request<TaskReadGrantRequestView>({ method: "GET", url: `/task-read-grant-requests/${encodeURIComponent(id)}` });
}

export function createTaskReadGrantRequest(input: TaskReadGrantRequestInput): Promise<TaskReadGrantRequestView> {
  return request<TaskReadGrantRequestView>({ method: "POST", url: "/task-read-grant-requests", data: input });
}

export function approveTaskReadGrantRequest(id: string): Promise<TaskReadGrantRequestView> {
  return request<TaskReadGrantRequestView>({ method: "POST", url: `/task-read-grant-requests/${encodeURIComponent(id)}/approve` });
}

export function rejectTaskReadGrantRequest(id: string): Promise<TaskReadGrantRequestView> {
  return request<TaskReadGrantRequestView>({ method: "POST", url: `/task-read-grant-requests/${encodeURIComponent(id)}/reject` });
}

export function issueTaskReadGrantRequest(id: string): Promise<TaskReadGrantView> {
  return request<TaskReadGrantView>({ method: "POST", url: `/task-read-grant-requests/${encodeURIComponent(id)}/issue` });
}

export function revokeTaskReadGrant(id: string): Promise<TaskReadGrantView> {
  return request<TaskReadGrantView>({ method: "POST", url: `/task-read-grants/${encodeURIComponent(id)}/revoke` });
}
