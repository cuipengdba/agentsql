import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { MCPIdentityCheck, MCPIdentityReview } from "@/api/effectiveAccess";
import type { AppLocale } from "@/i18n/locale";
import { MCPIdentityCard } from "./MCPIdentityCard";

const codes: MCPIdentityCheck["code"][] = [
  "agent", "datasource", "human_token", "cas_binding", "jwt", "column_grant", "row_scope", "exchange_audience",
];

function review(mode: MCPIdentityReview["mode"], blocked: MCPIdentityCheck["code"][] = []): MCPIdentityReview {
  const skipped = mode === "direct" ? ["jwt", "exchange_audience"] :
    mode === "exchange" ? [] : ["cas_binding", "exchange_audience"];
  return { mode, checks: codes.map(code => ({
    code, state: blocked.includes(code) ? "blocked" : skipped.includes(code) ? "not_applicable" : "pass",
  })) };
}

function render(data: unknown, locale: AppLocale = "zh-CN", dialect = "postgres", readAt?: string) {
  return renderToStaticMarkup(<MCPIdentityCard review={data as MCPIdentityReview} locale={locale} dialect={dialect} readAt={readAt} />);
}

describe("CAS application key rotation in the effective access snapshot", () => {
  const plan = { phase: "overlap", accept_from: "2027-01-15T02:00:00Z", retire_at: "2027-01-16T02:00:00Z" };
  const at = "2027-01-15T03:00:00.123456789Z";
  const direct = review("direct");

  it.each([
    ["scheduled", "2027-01-15T01:59:59Z", "等待新钥启用", "Scheduled"],
    ["overlap", plan.accept_from, "双钥过渡中", "Both keys accepted"],
    ["overlap", "2027-01-16T01:59:59.999999999Z", "双钥过渡中", "Both keys accepted"],
    ["retired", plan.retire_at, "原钥已停用", "Original key retired"],
  ])("shows %s at server time %s with no observations", (phase, readAt, label, english) => {
    const data = { ...direct, key_rotation: { ...plan, phase } };
    const zh = render(data, "zh-CN", "mysql", readAt);
    expect(zh).toContain(label);
    expect(zh).toContain("CAS 应用公钥交接");
    expect(zh).toContain("2027-01-15 02:00:00");
    expect(zh.match(/尚未观察到/g)).toHaveLength(2);
    expect(zh).toContain("未发现配置阻断项");
    const en = render(data, "en-US", "postgres", readAt);
    expect(en).toContain(english);
    expect(en).toContain("CAS application key rotation");
    expect(en).toContain("UTC");
    expect(en).toContain("Not observed yet");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
  });

  it("separates replica observations from row policy failures and SQL success", () => {
    const data = { ...review("exchange", ["row_scope"]), key_rotation: {
      ...plan, current_last_seen: "2027-01-15T01:59:12Z", next_last_seen: "2027-01-15T02:22:13Z",
    } };
    const zh = render(data, "zh-CN", "mysql", at);
    expect(zh).toContain("2027-01-15 01:59:12");
    expect(zh).toContain("2027-01-15 02:22:13");
    expect(zh).toContain("请先处理以下阻断项");
    expect(zh).toContain("单个副本的记录无法证明全部应用已切换或查询成功");
    expect(zh).not.toContain("尚未观察到");
    const en = render(data, "en-US", "postgres", at);
    expect(en).toContain("on this replica since startup");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
  });

  it("hides the plan on older snapshots, delegation and mismatched bindings", () => {
    const cases = [direct, ...[review("delegation"), review("exchange", ["cas_binding"]),
      review("direct", ["human_token"]), review("exchange", ["datasource"])].map(data => ({ ...data, key_rotation: plan }))];
    for (const data of cases) {
      const zh = render(data, "zh-CN", "postgres", at);
      expect(zh).not.toContain("公钥交接");
      expect(zh).not.toContain("2027-01-15");
    }
  });

  it("rejects inconsistent observations, invalid dates and unexpected fields without echoing input", () => {
    for (const value of [null, {}, ...[
      { phase: "private-value" }, { phase: "retired" }, { kid: "private-value" },
      { accept_from: "2027-02-29T09:00:00Z" }, { retire_at: plan.accept_from },
      { current_last_seen: "private-value" }, { next_last_seen: null },
      { next_last_seen: "2027-01-15T01:59:59Z" }, { next_last_seen: "2027-01-15T03:00:01Z" },
      { next_last_seen: "2027-01-15T02:00:00+00:00" },
    ].map(change => ({ ...plan, ...change }))]) {
      const zh = render({ ...direct, key_rotation: value }, "zh-CN", "postgres", at);
      expect(zh).toContain("无法确认交接状态，请重新读取快照");
      expect(zh).not.toContain("private-value");
      expect(zh).not.toContain("2027-");
      expect(zh).toContain("mode = direct");
    }
    expect(render({ ...direct, key_rotation: plan }, "en-US")).toContain("Cannot confirm key rotation status");
  });
});

describe("MCP-Hub identity checks in the current access snapshot", () => {
  it("leaves older snapshots and demo views unchanged", () => {
    expect(render(undefined)).toBe("");
  });

  it.each([
    ["direct", "为当前员工签发短期身份证明", "Direct CAS"],
    ["exchange", "一次性签名证明换取网关 JWT", "CAS exchange"],
    ["delegation", "申请此 Agent 的 JWT 委托", "User delegation"],
  ] as const)("explains %s credentials and the limits of a configuration check", (mode, instruction, title) => {
    const data = review(mode);
    data.checks.reverse();
    const zh = render(data);
    expect(zh).toContain("mode = " + mode);
    expect(zh).toContain("Agent Key 只标识 Agent");
    expect(zh).toContain(instruction);
    expect(zh).toContain("未验证数据库连接、CAS 登录或实际查询权限");
    expect(zh).toContain("未发现配置阻断项");
    expect(zh.includes("外部域名需另行联调")).toBe(mode === "exchange");
    expect(zh.includes("不适用")).toBe(mode !== "exchange");
    const en = render(data, "en-US");
    expect(en).toContain(title);
    expect(en).toContain("The Agent Key identifies only the Agent");
    expect(en).toContain("actual query permissions");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
  });

  it("offers specific next steps for blockers and limits MySQL instructions to MySQL", () => {
    const data = review("exchange", codes);
    const zh = render(data, "zh-CN", "mysql");
    for (const hint of ["密钥有效期", "租户和数据源 ID", "其他 MCP 客户端", "CAS 应用绑定", "签发方",
      "mysql_metadata_accounts", "批量迁移预览", "/api/v1/auth/cas-exchange"]) expect(zh).toContain(hint);
    expect(zh).not.toContain("未发现配置阻断项");
    const en = render(data, "en-US");
    expect(en).toContain("Resolve these configuration issues first");
    expect(en).not.toContain("mysql_metadata_accounts");
    expect(en).not.toMatch(/[\u3400-\u9fff]/);
  });

  it("does not suggest a mode when user credentials are unavailable", () => {
    const html = render(review("unavailable", ["human_token", "jwt"]));
    expect(html).toContain("当前无法按人接入");
    expect(html).toContain("请先处理以下阻断项");
    expect(html).not.toContain("mode =");
    expect(html).not.toContain("未发现配置阻断项");
  });

  it("rejects malformed, duplicate, missing and inconsistent results without echoing arbitrary values", () => {
    const { checks } = review("exchange");
    const others = checks.slice(1);
    const data = [
      null, {}, { mode: "private-value", checks }, { mode: "exchange", checks: null },
      { mode: "direct", checks }, { mode: "delegation", checks }, { mode: "unavailable", checks },
      ...[others, [...checks, checks[0]], [null, ...others], [others[0], ...others],
        [{ code: "private-value", state: "pass" }, ...others],
        [{ code: "agent", state: "private-value" }, ...others],
        [{ code: "agent", state: "not_applicable" }, ...others],
      ].map(entries => ({ mode: "exchange", checks: entries })),
    ];
    for (const value of data) {
      const html = render(value);
      expect(html).toContain("请重新读取快照");
      expect(html).not.toContain("未发现配置阻断项");
      expect(html).not.toContain("private-value");
      expect(html).not.toContain("mode =");
    }
    expect(render({ ...review("direct"), detail: "private-value" })).not.toContain("private-value");
  });
});
