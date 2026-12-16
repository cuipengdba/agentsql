import { request } from "./client";

export interface ImpactColumn {
  column_ordinal: number;
  column_name: string;
  enrolled_revision: number;
  metadata_current: boolean;
}

export interface ImpactPolicy {
  policy_id: string;
  agent_id: string;
  datasource_id: string;
  object_name: string;
  policy_revision: number;
  columns: ImpactColumn[];
}

export interface TagImpact {
  tag_key: string;
  display_name: string;
  policies: ImpactPolicy[];
}

export type ImpactState =
  | { status: "idle" | "loading" | "invalid" | "expired" | "limit" | "failed" | "missing" }
  | { status: "ready"; report: TagImpact };

const nonEmpty = (s: string) => typeof s === "string" && !!s.trim();
const positive = (n: number) => Number.isSafeInteger(n) && n > 0;

function validate(report: TagImpact, key: string) {
  if (report.tag_key !== key || !nonEmpty(report.display_name) || !Array.isArray(report.policies)) return false;
  const ids = new Set<string>();
  for (const policy of report.policies) {
    if (!nonEmpty(policy.policy_id) || ids.has(policy.policy_id) || !nonEmpty(policy.agent_id) ||
        !nonEmpty(policy.datasource_id) || !nonEmpty(policy.object_name) || !positive(policy.policy_revision) ||
        !Array.isArray(policy.columns) || !policy.columns.length) return false;
    ids.add(policy.policy_id);
    const ordinals = new Set<number>();
    for (const row of policy.columns) {
      if (!positive(row.column_ordinal) || ordinals.has(row.column_ordinal) || !nonEmpty(row.column_name) ||
          !positive(row.enrolled_revision) || typeof row.metadata_current !== "boolean" ||
          (row.metadata_current && row.enrolled_revision !== policy.policy_revision)) return false;
      ordinals.add(row.column_ordinal);
    }
  }
  return true;
}

// Discard the previous report before every lookup. The timeout only limits
// display of a local snapshot and does not change any policy or tag lifetime.
export function createImpactReader(publish: (state: ImpactState) => void) {
  let current: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  function cancel() {
    current?.abort();
    clearTimeout(timer);
  }
  async function load(key: string) {
    cancel();
    if (!/^[a-z0-9][a-z0-9_-]{0,47}$/.test(key)) {
      publish({ status: "invalid" });
      return;
    }
    current = new AbortController();
    const { signal } = current;
    publish({ status: "loading" });
    try {
      const report = await request<TagImpact>({ method: "GET", url: "/data-tags/" + encodeURIComponent(key) + "/impact",
        signal, suppressErrorMessage: true, headers: { "Cache-Control": "no-store" } });
      if (signal.aborted) return;
      if (!validate(report, key)) {
        publish({ status: "failed" });
        return;
      }
      if (report.policies.reduce((n, p) => n + p.columns.length, 0) > 256) {
        publish({ status: "limit" });
        return;
      }
      publish({ status: "ready", report });
      timer = setTimeout(() => {
        if (!signal.aborted) publish({ status: "expired" });
      }, 60_000);
    } catch (error) {
      if (signal.aborted) return;
      const code = (error as { response?: { status?: number } } | null)?.response?.status;
      publish({ status: code === 422 ? "limit" : code === 404 ? "missing" : "failed" });
    }
  }
  return { cancel, load };
}
