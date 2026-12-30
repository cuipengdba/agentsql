import { request } from "./client";
import type { AgentAccessSettings } from "./agentAccess";
import type { PolicyPreflightView } from "./types";

type AccessMode = AgentAccessSettings["mode"];

export interface AccessTableTarget {
  schema: string;
  table: string;
}

export interface AccessTableMatch extends AccessTableTarget {
  state: "candidate" | "deny" | "no_allow" | "runtime_check";
  allow_policy_ids: string[];
  deny_policy_ids: string[];
}

export interface EffectiveAccessAssessment {
  ceiling: AccessMode;
  effective_level: string;
  key_state: string;
  key_expires_at?: string;
  sql_state?: string;
  sql_objects?: PolicyPreflightView["objects"];
}

export interface MCPIdentityCheck {
  code: "agent" | "datasource" | "human_token" | "cas_binding" | "jwt" | "column_grant" | "row_scope" | "exchange_audience";
  state: "pass" | "blocked" | "not_applicable";
}

export interface MCPKeyRotation {
  phase: "scheduled" | "overlap" | "retired";
  accept_from: string;
  retire_at: string;
  current_last_seen?: string;
  next_last_seen?: string;
}

export interface MCPIdentityReview {
  mode: "direct" | "exchange" | "delegation" | "unavailable";
  checks: MCPIdentityCheck[];
  key_rotation?: MCPKeyRotation;
}

export interface EffectiveAccessView {
  read_at: string;
  datasource_id: string;
  dialect: string;
  agent_id: string;
  configured_level: string;
  current: EffectiveAccessAssessment;
  mcp_identity?: MCPIdentityReview;
  proposed?: EffectiveAccessAssessment;
  table_match?: AccessTableMatch;
  policies: {
    id: string;
    revision?: number;
    object_type: string;
    object_name: string;
    action: string;
    row_filter: boolean;
    column_scope?: string;
    output_columns?: string[];
    binding_status?: string;
  }[];
  mask_rules: { id: string; schema: string; table: string; column: string; method: string }[];
  task_grants?: { id: string; issuer_user_id: string; expires_at: string; inventory_status: string }[];
}

export function inspectAgentAccess(
  agentID: string,
  input: { datasource_id: string; proposed_ceiling?: AccessMode } & (
    | { sql?: string; table_target?: never }
    | { table_target: AccessTableTarget; sql?: never }
  ),
  signal: AbortSignal,
): Promise<EffectiveAccessView> {
  return request({
    method: "POST",
    url: `/agents/${encodeURIComponent(agentID)}/effective-access`,
    data: input,
    signal,
    suppressErrorMessage: true,
  });
}
