import { describe, expect, it } from "vitest";
import { batchKey, batchPayload, captureKey, retest, unresolved, type BatchReport } from "./batchReview";
import type {Fixture,Row} from "./reviewFixtures";

const item:Row={case:2,channel:"bi",phase:"query",outcome:"deny"};
const plan:Fixture={database:"mysql",records:[item]};
const ref="9007199254740993";
const digest="a".repeat(64);
const file=(text:string)=>({size:text.length,arrayBuffer:async()=>new TextEncoder().encode(text).buffer} as File);
describe("batch evidence",()=>{
  it("sends no expectation to the capture endpoint and keeps full decimal precision",()=>{
    const raw=captureKey(item,ref,"r2","b1",digest);
    expect(JSON.parse(raw)).toEqual({case:2,phase:"query",round:"r2",baseline:"b1",audit_id:ref,plan_sha256:digest});
    expect(()=>captureKey(item,"009","r2","b1",digest)).toThrow();
    expect(()=>captureKey(item,"9223372036854775808","r2","b1",digest)).toThrow();
  });
  it("passes original tokens to the strict server decoder",async()=>{
    const old='{"audit_id":'+ref+',"case":1,"case":2}';
    const data=await batchPayload(plan,"r2","b1",[file(old)],"r1",[file("{}")],true);
    expect(data).toContain(old);
    expect(data).toContain('"confirm_legacy":true');
    for(const raw of ['{} , {}','null','[{}]','{'])await expect(batchPayload(plan,"r2","b1",[file(raw)],"",[],false)).rejects.toThrow();
    await expect(batchPayload(plan,"r2","b1",[file("{}")],"r2",[file("{}")],false)).rejects.toThrow();
    await expect(batchPayload(plan,"r2","b1",Array(257).fill(file("{}")),"",[],false)).rejects.toThrow();
  });
  it("keeps query-only evidence pending and exports only selected keys without user or outcome",()=>{
    const a={...item,status:"match",trend:"match",audit:"query_only" as const};
    const b={...a,case:3,audit:"matched" as const};
    const report:BatchReport={round:"r2",baseline:"b1",database:"mysql",plan_sha256:digest,total:2,passed:true,
      duplicates:0,conflicts:0,observed:2,matched:2,legacy:false,findings:[a,b]};
    expect(report.findings.filter(unresolved)).toEqual([a]);
    expect(retest(report,[batchKey(a)]).pending).toEqual([{case:2,channel:"bi",phase:"query",reason:"match",verification:"query_only"}]);
  });
});
