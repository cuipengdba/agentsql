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

function render(data: unknown, locale: AppLocale = "zh-CN", dialect = "postgres") {
  return renderToStaticMarkup(<MCPIdentityCard review={data as MCPIdentityReview} locale={locale} dialect={dialect} />);
}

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
