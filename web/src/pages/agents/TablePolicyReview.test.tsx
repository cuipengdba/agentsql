import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { AccessTableMatch, EffectiveAccessView } from "@/api/effectiveAccess";
import { matchesReviewTarget, parseTableTarget, TablePolicyReview, tableReviewError } from "./TablePolicyReview";

const target = { schema: "public", table: "customers" };
const match: AccessTableMatch = { ...target, state: "deny", allow_policy_ids: ["wide"], deny_policy_ids: ["blocked"] };
const view: EffectiveAccessView = {
  agent_id: "a", datasource_id: "d", dialect: "postgres", read_at: "2026-01-01T00:00:00Z",
  configured_level: "readonly", current: { key_state: "conditions_met", ceiling: "policy", effective_level: "readonly" },
  table_match: match, mask_rules: [],
  policies: [
    { id: "wide", object_type: "schema", object_name: "public.*", action: "allow", row_filter: false },
    { id: "blocked", object_type: "table", object_name: "public.customers", action: "deny", row_filter: false },
    { id: "unrelated", object_type: "table", object_name: "ops.orders", action: "allow", row_filter: false },
  ],
};
const en = (_zh: string, text: string) => text;

describe("direct PostgreSQL table review", () => {
  it("accepts only one qualified simple name without inference or truncation", () => {
    expect(parseTableTarget("public.customers")).toEqual(target);
    expect(parseTableTarget("ops._table9")).toEqual({ schema: "ops", table: "_table9" });
    expect(parseTableTarget("ops." + "a".repeat(63))).toBeDefined();
    for (const text of ["public.*", "customers", ".orders", "public.t.t", "T.t", "a.t ", "a.t\n", "a.1", "a.t;select", "a." + "a".repeat(64)]) {
      expect(parseTableTarget(text)).toBeUndefined();
    }
  });

  it("rejects mismatched, absent and inconsistent review data", () => {
    expect(matchesReviewTarget(view, target)).toBe(true);
    expect(matchesReviewTarget({ ...view, dialect: "mysql" }, target)).toBe(false);
    expect(matchesReviewTarget({ ...view, table_match: undefined }, target)).toBe(false);
    expect(matchesReviewTarget(view, { ...target, table: "orders" })).toBe(false);
    expect(matchesReviewTarget({ ...view, policies: [] }, target)).toBe(false);
    expect(matchesReviewTarget({ ...view, table_match: { ...match, state: "candidate" } }, target)).toBe(false);
  });

  it("shows both wildcard and deny sources without representing a runtime permission", () => {
    const html = renderToStaticMarkup(<TablePolicyReview match={match} policies={view.policies} tr={en} />);
    expect(html).toContain("Deny rules take precedence");
    expect(html).toContain("public.*");
    expect(html).toContain("blocked");
    expect(html).not.toContain("unrelated");
    expect(html).toContain("does not connect");
  });

  it.each([
    ["candidate", "Allow rules still match"],
    ["no_allow", "No matching allow rule"],
    ["runtime_check", "Could not resolve table policies"],
  ] as const)("distinguishes %s from other outcomes", (state, expected) => {
    const outcome = { ...target, state, allow_policy_ids: state === "candidate" ? ["wide"] : [], deny_policy_ids: [] };
    expect(matchesReviewTarget({ ...view, table_match: outcome }, target)).toBe(true);
    expect(renderToStaticMarkup(<TablePolicyReview match={outcome} policies={view.policies} tr={en} />)).toContain(expected);
  });

  it("explains permission, workspace, size and availability errors", () => {
    expect(tableReviewError(403, en)).toContain("permissions");
    expect(tableReviewError(404, en)).toContain("workspace");
    expect(tableReviewError(422, en)).toContain("256");
    expect(tableReviewError(504, en)).toContain("unavailable");
  });
});
