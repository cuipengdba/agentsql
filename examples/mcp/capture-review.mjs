// Run in the reviewer's environment after a normal MCP query in a dedicated
// synthetic tenant. The caller supplies a decimal audit ID, never result rows.
import {writeFile} from "node:fs/promises";
import {pathToFileURL} from "node:url";

export async function captureReview(base, token, reference, send=fetch) {
  const host=new URL(base);
  if(host.username||host.password||host.pathname!=="/"||host.search||host.hash||
     (host.protocol!=="https:"&&!(host.protocol==="http:"&&["127.0.0.1","localhost","[::1]"].includes(host.hostname))))throw Error("origin");
  if(!token||!/^\S+$/.test(token))throw Error("reviewer");
  const {plan_sha256,round,baseline,phase,audit_id}=reference;
  const ordinal=Number(reference.case);
  const label=/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;
  if(![plan_sha256,round,baseline,audit_id].every(v=>typeof v==="string")||
    !/^[0-9a-f]{64}$/.test(plan_sha256)||!label.test(round)||!label.test(baseline)||
    !Number.isInteger(ordinal)||ordinal<1||ordinal>100||
    !["query","restricted","revoked"].includes(phase)||
    !/^[1-9]\d{0,18}$/.test(audit_id)||BigInt(audit_id)>9223372036854775807n)throw Error("reference");
  const response=await send(new URL("/api/v1/access-reviews/capture",host),{
    method:"POST",redirect:"error",signal:AbortSignal.timeout(15000),
    headers:{"content-type":"application/json",authorization:"Bearer "+token},
    body:JSON.stringify({plan_sha256,round,baseline,case:ordinal,phase,audit_id}),
  });
  if(!response.ok)throw Error("capture");
  const {data}=await response.json();
  const event=data?.records?.[0];
  if(data?.format!=="agentsql-observations-v2"||data.plan_sha256!==plan_sha256||
    data.round!==round||data.baseline!==baseline||!["mysql","postgres"].includes(data.database)||
    data.records.length!==1||event?.origin!=="entry"||event.case!==ordinal||
    event.channel!=="mcp"||event.phase!==phase||event.audit_id!==audit_id||
    !["allow","deny","error"].includes(event.outcome)||
    !Number.isFinite(Date.parse(event.at))||!event.at.endsWith("Z")||
    ![event.agent_id,event.datasource_id].every(x=>typeof x==="string"&&/^[a-zA-Z0-9][a-zA-Z0-9_.:@-]{0,127}$/.test(x))||
    (event.outcome==="allow"?!/^[0-9a-f]{64}$/.test(event.scope):event.scope!==undefined)||
    (event.detail!==undefined&& !["timeout","truncated","indeterminate","unavailable"].includes(event.detail)))throw Error("receipt");
  const {outcome,at,scope,detail,agent_id,datasource_id}=event;
  return {format:data.format,database:data.database,plan_sha256,round,baseline,
    records:[{case:ordinal,channel:"mcp",phase,outcome,scope,detail,at,agent_id,datasource_id,audit_id,origin:"entry"}]};
}

if(process.argv[1]&&import.meta.url===pathToFileURL(process.argv[1]).href){
  const [base,plan_sha256,round,baseline,ordinal,phase,audit_id,out]=process.argv.slice(2);
  try{
    if(process.argv.length!==10||!out.endsWith(".json"))throw Error("usage");
    const data=await captureReview(base,process.env.AGENTSQL_REVIEWER_TOKEN,{plan_sha256,round,baseline,case:ordinal,phase,audit_id});
    await writeFile(out,JSON.stringify(data,null,2)+"\n",{flag:"wx",mode:0o600});
    console.log("Saved one synthetic MCP observation. Verify the audit separately.");
  }catch{
    console.error("Capture failed. Check reviewer access, fixture, endpoint, reference and output path.");
    process.exitCode=1;
  }
}
