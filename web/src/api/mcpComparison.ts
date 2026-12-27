import { request } from "./client";

export interface CASService {
  agent_id: string;
  name: string;
  datasource_id: string;
  enabled: boolean;
  groups: string[];
}

export interface ComparisonOptions {
  agent_id: string;
  services: CASService[];
}

export interface ComparisonSelection {
  datasource_id: string;
  other_agent_id: string;
  groups: string[];
  other_groups: string[];
}

export interface ComparisonReview {
  digest: string;
  expires_at: string;
}

export interface ComparisonSide {
  agent_id: string;
  datasource_id: string;
  dialect: string;
  groups: string[];
  mode: "direct" | "exchange" | "unavailable";
  state: "conditional" | "blocked" | "missing_mapping" | "conflict";
  scope: "self" | "fixed" | "none";
  issues: ("service_unavailable" | "source_unavailable" | "identity_unavailable" | "policy_unavailable" |
    "catalog_unavailable" | "group_unmapped" | "role_unavailable" | "scope_unmapped" |
    "scope_conflict" | "employee_dependent" | "partial_mapping")[];
  outputs: string[];
  references: string[];
  mask_rules: number;
}

export interface MCPComparison {
  read_at: string;
  left: ComparisonSide;
  right: ComparisonSide;
  row_change: "same" | "wider" | "narrower" | "review" | "blocked";
  output_change: MCPComparison["row_change"] | "mixed";
  added_outputs: string[];
  removed_outputs: string[];
  reasons: ("different_object" | "different_tenant_scope" | "different_predicate" |
    "side_blocked" | "mapping_missing" | "same_employee_assumption")[];
  review: ComparisonReview;
}

export function readComparisonOptions(agentID: string, signal: AbortSignal): Promise<ComparisonOptions> {
  return request({
    method: "GET",
    url: `/agents/${encodeURIComponent(agentID)}/mcp-comparison-options`,
    signal,
    suppressErrorMessage: true,
  });
}

export function compareServices(agentID: string, selection: ComparisonSelection, signal: AbortSignal,
  review?: ComparisonReview): Promise<MCPComparison> {
  // The effective access drawer also holds SQL and a proposed ceiling. Neither is a comparison input.
  const { datasource_id, other_agent_id, groups, other_groups } = selection;
  return request({
    method: "POST",
    url: `/agents/${encodeURIComponent(agentID)}/mcp-comparison`,
    data: {
      datasource_id, other_agent_id, groups, other_groups,
      ...(review && { review: { digest: review.digest, expires_at: review.expires_at } }),
    },
    signal,
    suppressErrorMessage: true,
  });
}
