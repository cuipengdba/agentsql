import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { request } from "@/api/client";
import type { MCPIdentityReview } from "@/api/effectiveAccess";
import { compareServices, readComparisonOptions, type CASService, type ComparisonSide,
  type MCPComparison } from "@/api/mcpComparison";
import english from "@/i18n/en.json";
import type { AppLocale } from "@/i18n/locale";

import { canCompare, comparisonError, ComparisonReads, matchesComparison, matchesOptions, selectable } from "./comparison";
import { ComparisonResult, GroupPicker } from "./MCPComparisonCard";

vi.mock("@/api/client", () => ({ request: vi.fn(), requestWithRevision: vi.fn() }));

const left: CASService = { agent_id: "sales", name: "Sales", datasource_id: "ds", enabled: true, groups: ["east", "sales"] };
const right: CASService = { ...left, agent_id: "regional", name: "Regional", groups: ["sales"] };
const selection = { datasource_id: "ds", other_agent_id: right.agent_id, groups: ["sales", "east"], other_groups: ["sales"] };
const side: ComparisonSide = {
  agent_id: left.agent_id, datasource_id: "ds", dialect: "mysql", groups: ["east", "sales"], mode: "direct",
  state: "conditional", scope: "self", issues: ["partial_mapping"], outputs: ["amount"], references: ["tenant_id"], mask_rules: 2,
};
const review = { digest: "4".repeat(64), expires_at: "2027-01-05T11:05:00Z" };
const snapshot: MCPComparison = {
  read_at: "2027-01-05T11:00:00.123456789Z", review,
  left: side, right: { ...side, agent_id: right.agent_id, mode: "exchange", groups: ["sales"],
    scope: "fixed", outputs: ["total"], issues: [] },
  row_change: "review", output_change: "mixed", added_outputs: ["total"], removed_outputs: ["amount"],
  reasons: ["different_predicate"],
};
const check = (value: unknown, at = Date.parse("2027-01-05T11:01:00Z")) =>
  matchesComparison(value as MCPComparison, left, right, selection.groups, selection.other_groups, review, at);
const render = (value: MCPComparison, locale: AppLocale = "zh-CN") =>
  renderToStaticMarkup(<ComparisonResult data={value} locale={locale} onRecheck={() => undefined} />);

describe("Trusted service scope comparison", () => {
  it("requires a CAS binding and all four privileges outside the demo", () => {
    const permissions = ["datasource.manage", "strategy.manage", "role.manage", "user.manage"];
    const identity: MCPIdentityReview = { mode: "direct", checks: [{ code: "cas_binding", state: "pass" }] };
    expect(canCompare(identity, permissions, false)).toBe(true);
    expect(canCompare({ mode: "unavailable", checks: [{ code: "cas_binding", state: "blocked" }] }, permissions, false)).toBe(true);
    expect(canCompare(identity, permissions, true)).toBe(false);
    expect(canCompare(undefined, permissions, false)).toBe(false);
    expect(canCompare({ mode: "delegation", checks: [{ code: "cas_binding", state: "not_applicable" }] }, permissions, false)).toBe(false);
    for (const denied of permissions)
      expect(canCompare(identity, permissions.filter(p => p !== denied), false)).toBe(false);
  });

  it("validates options, group boundaries and copied groups that do not map", () => {
    const options = { agent_id: left.agent_id, services: [right, left] };
    expect(matchesOptions(options, left.agent_id, "ds")).toBe(true);
    expect(matchesOptions(options, right.agent_id, "ds")).toBe(false);
    expect(matchesOptions(options, left.agent_id, "wrong")).toBe(false);
    expect(matchesOptions({ ...options, services: [left, left] }, left.agent_id, "ds")).toBe(false);
    const many = Array.from({ length: 32 }, (_, i) => "team:" + i);
    expect(selectable(many)).toBe(true);
    expect(selectable(["a".repeat(128)])).toBe(true);
    for (const groups of [[], [" "], ["x", "x"], ["name/"], ["a".repeat(129)], [...many, "extra"]])
      expect(selectable(groups)).toBe(false);
    const html = renderToStaticMarkup(<GroupPicker service={right} label="对照应用组" groups={selection.groups}
      tr={key => english[key]} onChange={() => undefined} />);
    expect(html).toContain("Groups missing from this service");
    expect(html).toContain("east");
    expect(html).not.toMatch(/[\u3400-\u9fff]/);
  });

  it("sends only the allowlisted fields and rechecks the original selection with the opaque review", async () => {
    const agent = "agent:1";
    const signal = new AbortController().signal;
    const input = { ...selection, sql: "not sent", user: "not sent", tenant_id: "not sent", review };
    await readComparisonOptions(agent, signal);
    await compareServices(agent, input, signal);
    await compareServices(agent, input, signal, { ...input, ...review });
    const config = { signal, suppressErrorMessage: true };
    const post = { ...config, method: "POST", url: "/agents/agent%3A1/mcp-comparison" };
    expect(vi.mocked(request).mock.calls).toEqual([
      [{ ...config, method: "GET", url: post.url + "-options" }],
      [{ ...post, data: selection }],
      [{ ...post, data: { ...selection, review } }],
    ]);
  });

  it("discards previous responses on new selection, loss of focus or unmount even if abort is ignored", () => {
    const reads = new ComparisonReads();
    const older = reads.begin();
    const newer = reads.begin();
    expect(older.signal.aborted).toBe(true);
    expect(older.isCurrent()).toBe(false);
    expect(newer.isCurrent()).toBe(true);
    reads.cancel();
    expect(newer.isCurrent()).toBe(false);
    expect(newer.signal.aborted).toBe(true);
  });

  it("checks both exact bindings and unordered group sets, the expiry and the original receipt", () => {
    expect(check(snapshot)).toBe(true);
    expect(check(snapshot, Date.parse(review.expires_at))).toBe(false);
    for (const invalid of [
      null, { ...snapshot, reasons: null }, { ...snapshot, reasons: ["constructor"] },
      { ...snapshot, review: { ...review, expires_at: "2027-01-05T11:06:00Z" } },
      { ...snapshot, review: { ...review, digest: "0".repeat(64) } },
      { ...snapshot, row_change: "mixed" }, { ...snapshot, output_change: "granted" },
      { ...snapshot, left: { ...side, agent_id: right.agent_id } },
      { ...snapshot, left: { ...side, issues: ["unknown"] } },
      { ...snapshot, left: { ...side, groups: ["east", "east"] } },
      { ...snapshot, right: { ...snapshot.right, datasource_id: "wrong" } },
      { ...snapshot, right: { ...snapshot.right, groups: ["east"] } },
    ]) expect(check(invalid)).toBe(false);
    expect(english[comparisonError(409)]).toContain("Reload the service list");
    for (const code of [400, 401, 403, 404, 409, 422, 503, 504, undefined])
      expect(english[comparisonError(code)]).toBeTruthy();
  });

  it.each(["mysql", "postgres"])("separates rows, outputs, references and masking on %s", dialect => {
    const data = { ...snapshot, left: { ...side, dialect }, right: { ...snapshot.right, dialect } };
    const zh = render(data);
    expect(zh).toContain("仅本人");
    expect(zh).toContain("固定范围");
    expect(zh).toContain("有增有减");
    expect(zh).toContain("需核对");
    expect(zh).toContain("仅部分角色匹配");
    expect(zh).toContain("重新核对");
    expect(zh).not.toContain(review.digest);
    const en = render(data, "en-US");
    expect(en).toContain("Added output columns · total");
    expect(en).toContain("Removed output columns · amount");
    expect(en).toContain("Reference columns · tenant_id");
    expect(en).toContain("Masking rules on this data source · 2");
    expect(en).toContain("2027-01-05 11:05:00 UTC");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
  });

  it("distinguishes missing mappings, conflicts and employee-dependent comparisons from narrowing", () => {
    const blocked: MCPComparison = {
      ...snapshot, row_change: "blocked", output_change: "blocked", added_outputs: [], removed_outputs: [],
      reasons: ["side_blocked", "mapping_missing"],
      left: { ...side, scope: "none", state: "conflict", issues: ["scope_conflict", "employee_dependent"] },
      right: { ...snapshot.right, state: "missing_mapping", scope: "none", issues: ["group_unmapped"] },
    };
    expect(check(blocked)).toBe(true);
    const en = render(blocked, "en-US");
    expect(en).toContain("Comparison blocked");
    expect(en).toContain("Missing mapping");
    expect(en).toContain("Conflicting conditions");
    expect(en).not.toContain("Potentially narrower");
    expect(render({ ...snapshot, row_change: "same", right: { ...snapshot.right, scope: "self" },
      reasons: ["same_employee_assumption"] })).toContain("仅当员工编号相同");
  });
});
