import { request } from "./client";

export type AgentAccessMode = "policy" | "read_only" | "disabled";

export interface AgentAccessSettings {
  mode: AgentAccessMode;
  revision: number;
}

export function getAgentAccess(signal: AbortSignal): Promise<AgentAccessSettings> {
  return request<AgentAccessSettings>({ method: "GET", url: "/agent-access", signal });
}

export function updateAgentAccess(settings: AgentAccessSettings): Promise<AgentAccessSettings> {
  return request<AgentAccessSettings>({ method: "PUT", url: "/agent-access", data: settings });
}
