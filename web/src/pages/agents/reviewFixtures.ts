// The wire format is also accepted by agentsqlctl doctor access-report.
// Import only through the strict server decoder, before JSON number rounding.
export const channels = ["qa", "mcp", "bi"] as const;
export const phases = ["query", "restricted", "reopen", "revoked", "revoked_reopen"] as const;
export const priority = ["unexpected_access", "scope_mismatch", "unexpected_denial", "unverified", "match"] as const;
export type Status = typeof priority[number];
export type Channel = typeof channels[number];
export type Phase = typeof phases[number];
export type Engine = "mysql" | "postgres";
export type Outcome = "allow" | "deny" | "error";
export interface Row {
  case: number;
  channel: Channel;
  phase: Phase;
  outcome: Outcome;
  scope?: string;
  at?: string;
  audit_id?: string;
}
export interface Fixture {database: Engine; records: Row[]}
export interface Check extends Row {expected: Outcome; expected_scope?: string; status: Status}
export interface Review extends Fixture {
  passed: boolean; cases: number; expected_differences: number; anomalies: number; records: Check[];
}
export type Selection = Record<Channel, string | null>;
export type Source = "file" | "manual";
export type Sample = {row: Row; source: Source};
export type Evidence = Record<string, Sample>;
export type Change = "new" | "resolved" | "persistent" | "unverified" | "stable";
export function preset(which: "join" | "transfer" | "leave"): Selection {
  if (which === "join") return {qa:"101,103", mcp:"101,103", bi:null};
  if (which === "transfer") return {qa:"102", mcp:"102", bi:"102"};
  return {qa:null, mcp:null, bi:null};
}

const decimal = /^[1-9]\d{0,18}$/;
export function validID(value: string) {
  return decimal.test(value) && BigInt(value) <= 9223372036854775807n;
}
export async function scopeDigest(input: string) {
  if (input.length > 210000) throw Error("range");
  const parts = input.trim() === "[]" ? [] : input.trim().split(/[,，\s]+/);
  if (parts.length > 10000 || parts.some(id => !validID(id)) || new Set(parts).size !== parts.length) throw Error("range");
  const ids = parts.sort((a,b) => a.length-b.length || (a < b ? -1 : a > b ? 1 : 0));
  const bytes = new TextEncoder().encode("agentsql:fixture-orders:v1\n" + ids.map(id => id + "\n").join(""));
  if (!globalThis.crypto?.subtle) throw Error("secure");
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return Array.from(hash, b => b.toString(16).padStart(2, "0")).join("");
}
export const rowKey = (r: Row) => [r.case,r.channel,r.phase].join("/");
export function fixtureRow(r: Row): Row {
  const {case:n,channel,phase,outcome,scope,at,audit_id} = r;
  return {case:n,channel,phase,outcome,scope,at,audit_id};
}
export async function makeCase(n: number, selected: Selection) {
  const records: Row[] = [];
  for (const channel of channels) {
    const list = selected[channel];
    const scope = list === null ? undefined : await scopeDigest(list);
    for (const phase of phases) {
      if ((phase === "reopen" || phase === "revoked_reopen") && (!scope || channel === "mcp")) continue;
      const include = scope && (phase === "query" || phase === "reopen");
      records.push({case:n,channel,phase,outcome:include?"allow":"deny",scope:include?scope:undefined});
    }
  }
  return records;
}
export async function observe(plan: Row, outcome: Outcome, input: string, at: string, audit: string): Promise<Row> {
  if (!at || !Number.isFinite(Date.parse(at)) || ((audit || outcome === "allow") && !validID(audit))) throw Error("record");
  return {case:plan.case,channel:plan.channel,phase:plan.phase,outcome,at:new Date(at).toISOString(),
    scope: outcome === "allow" ? await scopeDigest(input) : undefined,audit_id:audit || undefined};
}
export function evidence(plan: Fixture, samples: Fixture, source: Source): Evidence {
  if (samples.database !== plan.database) throw Error("different");
  const allowed = new Set(plan.records.map(rowKey));
  const output: Evidence = {};
  for (const item of samples.records) {
    if (!allowed.delete(rowKey(item))) throw Error("different");
    output[rowKey(item)] = {row:fixtureRow(item), source};
  }
  return output;
}
export function encode(file: Fixture) {
  // Decimal IDs have already been validated. No replacements in free text.
  for (const r of file.records) if (r.audit_id !== undefined && !validID(r.audit_id)) throw Error("record");
  return JSON.stringify({database:file.database, records:file.records.map(fixtureRow)})
    .replace(/"audit_id":"([1-9]\d{0,18})"/g, '"audit_id":$1');
}
export function inputs(plan: Fixture, entries: Evidence) {
  const data = plan.records.flatMap(row => entries[rowKey(row)] ? [entries[rowKey(row)].row] : []);
  return "["+encode(plan)+","+encode({database:plan.database,records:data})+"]";
}
export function fromRound(report: Review): Fixture {
  return {database:report.database,records:report.records.map(r => ({
    case:r.case,channel:r.channel,phase:r.phase,outcome:r.expected,scope:r.expected_scope
  }))};
}
export function changes(previous: Review, current: Review): Record<string,Change> {
  if (encode(fromRound(previous)) !== encode(fromRound(current))) throw Error("different");
  const out: Record<string,Change> = {};
  current.records.forEach((r,i) => {
    const old = previous.records[i];
    const key = rowKey(r);
    const a = old.status, b = r.status;
    if (a === "unverified" || b === "unverified" || !old.at || !r.at || Date.parse(r.at) <= Date.parse(old.at)) {
      out[key] = "unverified";
    } else if (a === "match") {
      out[key] = b === "match" ? "stable" : "new";
    } else {
      out[key] = b === "match" ? "resolved" : "persistent";
    }
  });
  return out;
}
export function sortedChecks(report: Review) {
  return [...report.records].sort((a,b) => priority.indexOf(a.status)-priority.indexOf(b.status));
}
export function canReview(permissions: string[], demo: boolean) {
  return !demo && ["datasource.manage","strategy.manage","user.manage","role.manage"].every(p => permissions.includes(p));
}

export function delivery(report: Review, entries: Evidence, checked: Set<string>, delta?: Record<string, Change>) {
  const rows = sortedChecks(report).map(r => {
    const key = rowKey(r);
    return { ...fixtureRow(r), expected:r.expected, expected_scope:r.expected_scope, status:r.status,
      source:entries[key].source, audit_review: r.audit_id && r.status!=="unverified" && checked.has(key) ? "manual" : "unverified",
      change:delta?.[key] };
  });
  return {version:"8.20.1", generated_at:new Date().toISOString(), database:report.database, cases:report.cases,
    expected_differences:report.expected_differences, observations_match: report.passed, anomalies:report.anomalies,
    outstanding:rows.filter(r => r.audit_review==="unverified" || r.status!=="match" || r.change==="unverified").length, records:rows};
}
