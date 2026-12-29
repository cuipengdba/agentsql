import {test} from "node:test";
import assert from "node:assert/strict";
import {captureReview} from "./capture-review.mjs";

const meta={plan_sha256:"a".repeat(64),baseline:"b",round:"r1"};
const ref={...meta,audit_id:"9007199254740993",case:1,phase:"query"};
for(const database of ["mysql","postgres"])test("capture only known fields "+database,async()=>{
  const send=async(url,init)=>{
    assert.equal(url.pathname,"/api/v1/access-reviews/capture");
    assert.equal(init.redirect,"error");
    assert.deepEqual(JSON.parse(init.body),ref);
    return {ok:true,json:async()=>({data:{...meta,database,format:"agentsql-observations-v2",records:[{
      ...ref,agent_id:"a",datasource_id:"s",scope:"c".repeat(64),channel:"mcp",outcome:"allow",origin:"entry",
      at:new Date().toISOString(),extra:"PRIVATE"
    }]}})};
  };
  const out=await captureReview("https://example.invalid","test-only",{...ref,expected:"PRIVATE"},send);
  assert.equal(out.records[0].audit_id,ref.audit_id);
  assert.ok(!JSON.stringify(out).includes("PRIVATE"));
});
test("reject before transmission",async()=>{
  let calls=0;
  const send=()=>{calls++;throw Error("unexpected")};
  for(const addr of ["http://example.invalid","https://example.invalid/path","https://example.invalid/?a=b"])
    await assert.rejects(captureReview(addr,"test-only",ref,send));
  for(const audit_id of ["0","03",123,"9223372036854775808"])
    await assert.rejects(captureReview("https://example.invalid","test-only",{...ref,audit_id},send));
  assert.equal(calls,0);
});
