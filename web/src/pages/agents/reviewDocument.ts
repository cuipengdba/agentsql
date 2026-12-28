import type { delivery } from "./reviewFixtures";

export const channelNames = {qa:"问数",mcp:"MCP",bi:"BI"};
export const phaseNames = {query:"首次查询",restricted:"受限操作",reopen:"历史重开",revoked:"撤权后查询",revoked_reopen:"撤权后重开"};
export const outcomes = {allow:"允许",deny:"拒绝",error:"未核实"};
export const findings = {match:"符合计划",unexpected_access:"意外放行",scope_mismatch:"范围不符",unexpected_denial:"意外拒绝",unverified:"未核实"};
export const diffNames = {new:"新增问题",resolved:"实测已解决",persistent:"持续存在",unverified:"未核实",stable:"持续符合"};

export function printReview(summary: ReturnType<typeof delivery>) {
  const escape = (s:unknown) => String(s).replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll(">","&gt;");
  const rows = summary.records.map(r => [
    r.case,channelNames[r.channel],phaseNames[r.phase],r.at,
    outcomes[r.expected]+" / "+outcomes[r.outcome],findings[r.status],
    r.source==="manual"?"手工录入":"文件导入",
    r.audit_review==="manual"?"人工核实":"未核实",
    r.change?diffNames[r.change]:"—"
  ]);
  const columns=["用例","入口","阶段","实测时间","预期 / 实测","对照结论","采集来源","审计复核","复测变化"];
  const facts=[summary.database,summary.generated_at,"v"+summary.version,
    "用例 "+summary.cases,"计划内入口差异用例 "+summary.expected_differences,
    "异常和未知 "+summary.anomalies,"未完成项 "+summary.outstanding];
  return '<!doctype html><html lang="zh-CN"><meta charset="utf-8">'+
    '<meta http-equiv="Content-Security-Policy" content="default-src \'none\'; style-src \'unsafe-inline\'">'+
    '<title>AgentSQL · 权限验收</title><style>@page{size:A4 landscape;margin:12mm}body{font:14px/1.5 sans-serif;color:#123;margin:3%}table{border-collapse:collapse;width:100%;font-size:12px}td,th{padding:6px;border:1px solid #abb;text-align:left}tr{break-inside:avoid}h1{border-bottom:2px solid #078;padding-bottom:8px}th{color:#076}</style>'+
    '<h1>AgentSQL · 权限验收</h1><p>'+facts.map(escape).join(" · ")+'</p><p>'+
    (summary.observations_match?"实测与计划一致":"实测存在差异或未核实项")+
    "。实测对照与审计核实分别记录。未完成项含实测差异、未核实证据及无法判定的复测。"+
    '</p><table><thead><tr>'+columns.map(label=>'<th>'+escape(label)+'</th>').join("")+
    '</tr></thead><tbody>'+rows.map(row=>'<tr>'+row.map(v=>'<td>'+escape(v)+'</td>').join("")+'</tr>').join("")+
    '</tbody></table></html>';
}
