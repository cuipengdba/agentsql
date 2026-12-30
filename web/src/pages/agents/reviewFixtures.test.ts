import { describe, expect, it } from "vitest";
import {
  canReview, changes, delivery, encode, evidence, fromRound, inputs, makeCase, observe, preset, rowKey,
  scopeDigest, sortedChecks, type Review,
} from "./reviewFixtures";
import { printReview } from "./reviewDocument";

const east = "d899e3b25f847619429a430107e410dd9fa6cf0735461bd73b44f48ed115686b";
const empty = "93bc96c80f388413ee0da5ab924c88cd26e1c0753ee02673a826ff1725fc969d";
async function round(day:number):Promise<Review>{
  return {database:"mysql",passed:true,anomalies:0,cases:1,expected_differences:1,
    records:(await makeCase(1,preset("join"))).map((r,i)=>({...r,at:"2026-12-0"+day+"T03:00:00Z",
      audit_id:String(i+5),expected:r.outcome,expected_scope:r.scope,status:"match"}))};
}

describe("three-channel acceptance",()=>{
  it("requires the four permissions and is disabled in demos",()=>{
    const all=["datasource.manage","strategy.manage","user.manage","role.manage"];
    expect(canReview(all,false)).toBe(true);
    expect(canReview(all,true)).toBe(false);
    for(const item of all)expect(canReview(all.filter(id=>id!==item),false)).toBe(false);
  });
  it("uses the CLI digest including an explicitly empty set",async()=>{
    expect(await scopeDigest("103，101")).toBe(east);
    expect(await scopeDigest("101,102")).not.toBe(east);
    expect(await scopeDigest("[]")).toBe(empty);
    for(const value of ["","0","01","101,101","-1","9223372036854775808","abc","7.5"])
      await expect(scopeDigest(value)).rejects.toThrow();
  });
  it("creates the required phases for each entry template",async()=>{
    const rows=await makeCase(1,preset("join"));
    expect(rows).toHaveLength(11);
    expect(rows.filter(r=>r.outcome==="allow").map(rowKey)).toEqual(["1/qa/query","1/qa/reopen","1/mcp/query"]);
    expect(await makeCase(2,preset("transfer"))).toHaveLength(13);
    expect(await makeCase(3,preset("leave"))).toHaveLength(9);
    expect(rows.every(r=>!r.at&&!r.audit_id)).toBe(true);
  });
  it("keeps partial observations separate and round-trips int64 without exposing order numbers",async()=>{
    const plan=fromRound(await round(1));
    const r=plan.records[0];
    const at="2026-12-01T02:00:00Z";
    await expect(observe(r,"allow","102",at,"")).rejects.toThrow();
    expect(await observe(r,"error","101",at,"")).toMatchObject({outcome:"error",scope:undefined});
    const row=await observe(r,"allow","[]",at,"9223372036854775807");
    expect(row.scope).toBe(empty);
    const entries=evidence(plan,{...plan,records:[row]},"manual");
    const text=inputs(plan,entries);
    expect(text).toContain('"audit_id":9223372036854775807');
    expect(JSON.parse(text)[1].records).toHaveLength(1);
    expect(encode(plan)).not.toContain("audit_id");
    expect(()=>evidence(plan,{...plan,database:"postgres"},"file")).toThrow();
    expect(()=>evidence(plan,{...plan,records:[row,row]},"file")).toThrow();
  });
  it("separates plan changes, chronology, unverified evidence and regression direction",async()=>{
    const a=await round(1), b=await round(2);
    a.records[0].status="scope_mismatch";
    b.records[1].status="unexpected_access";
    a.records[2].status=b.records[2].status="unexpected_denial";
    a.records[3].status="unverified";
    expect(Object.values(changes(a,b)).slice(0,5)).toEqual(["resolved","new","persistent","unverified","stable"]);
    expect(sortedChecks(b)[0].status).toBe("unexpected_access");
    expect(new Set(Object.values(changes(b,a)))).toEqual(new Set(["unverified"]));
    expect(()=>changes(a,{...b,database:"postgres"})).toThrow();
    b.records[0].expected_scope=empty;
    expect(()=>changes(a,b)).toThrow();
  });
  it("does not trust imported attestations or include arbitrary fields in delivery",async()=>{
    const r=await round(2);
    Object.assign(r.records[0],{sql:"PRIVATE",username:"PRIVATE",token:"PRIVATE"});
    const entries=evidence(fromRound(r),r,"file");
    const summary=delivery(r,entries,new Set());
    expect(summary.outstanding).toBe(11);
    expect(summary.version).toBe("8.20.2");
    expect(JSON.stringify(summary)).not.toContain("PRIVATE");
    const html=printReview(summary);
    expect(html).toContain("未核实");
    expect(html).not.toContain("PRIVATE");
    expect(html).not.toContain(east);
    expect(html).not.toContain("<script");
  });
});
