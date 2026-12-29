import { encode, type Fixture, type Row, validID } from "./reviewFixtures";

export interface Observed extends Row {
  origin:"entry"|"legacy"|"manual";
  detail?:"timeout"|"truncated"|"unavailable"|"indeterminate";
  agent_id?:string;
  datasource_id?:string;
}
export interface BatchFinding extends Pick<Row,"case"|"channel"|"phase"> {
  status:string;
  trend:string;
  audit:"matched"|"missing"|"query_only"|"conflict"|"forbidden";
  observation?:Observed;
}
export interface BatchReport {
  database:Fixture["database"];
  plan_sha256:string;
  round:string;
  baseline:string;
  total:number;
  matched:number;
  duplicates:number;
  observed:number;
  conflicts:number;
  legacy:boolean;
  passed:boolean;
  findings:BatchFinding[];
}
export const validName = (s:string) => /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/.test(s);
export const batchKey = (r:Pick<Row,"case"|"channel"|"phase">) => [r.case,r.channel,r.phase].join("/");
export const unresolved = (r:BatchFinding) => r.status !== "match" || r.audit !== "matched";
export function retest(report:BatchReport,selected:string[]){
  return {
    format:"agentsql-retest-todo-v1",database:report.database,plan_sha256:report.plan_sha256,
    baseline:report.baseline, from_round:report.round,
    pending:report.findings.filter(r=>selected.includes(batchKey(r))).map(r=>({
      case:r.case,channel:r.channel,phase:r.phase,reason:r.status,verification:r.audit,
    })),
  };
}
export function captureKey(item:Row,ref:string,round:string,baseline:string,digest:string){
  if (!validID(ref)||!validName(round)||!validName(baseline)||!/^[0-9a-f]{64}$/.test(digest)) throw Error("record");
  return JSON.stringify({case:item.case,phase:item.phase,round,baseline,plan_sha256:digest,audit_id:ref});
}
const MiB=1048576;
export async function batchPayload(plan:Fixture, round:string, baseline:string, files:File[], priorRound:string, prior:File[], legacy:boolean){
  const all=[...files,...prior];
  if(!validName(round)||!validName(baseline)||!files.length||all.length>256||
    (prior.length ? !validName(priorRound)||priorRound===round : !!priorRound))throw Error("round");
  if(all.some(f=>!f.size||f.size>MiB)||all.reduce((n,f)=>n+f.size,0)>8*MiB)throw Error("size");
  // Preserve the original JSON tokens for strict duplicate-key and int64
  // validation by the server. Never insert fragments without validating that
  // each is a single, complete object.
  const raw=await Promise.all(all.map(async f=>{
    const text=new TextDecoder("utf-8",{fatal:true}).decode(await f.arrayBuffer());
    const obj=JSON.parse(text);
    if(!obj||typeof obj!=="object"||Array.isArray(obj))throw Error("file");
    return text;
  }));
  const params=JSON.stringify({round,baseline,prior_round:priorRound,confirm_legacy:legacy}).slice(0,-1);
  const msg=params+',"plan":'+encode(plan)+',"files":['+raw.slice(0,files.length).join(",")+'],"prior":['+raw.slice(files.length).join(",")+']}';
  if(new TextEncoder().encode(msg).length>8*MiB)throw Error("size");
  return msg;
}
