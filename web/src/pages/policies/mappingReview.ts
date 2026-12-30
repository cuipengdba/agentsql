import type { MigrationResult } from "@/api/policies";
import type { ScopeRule } from "./mcpScope";

export type Group = "new"|"existing"|"conflict"|"unlinked"|"missing"|"changed"|"removed";
export type Impact = "added"|"narrowed"|"same"|"review";
export type Item = {kind:"user"|"role"; index:number; key:string; group:Group; issue?:string};

// Predicates with different keys or equal cardinality need not describe
// comparable row sets. Never infer wider/narrower from SQL string length.
export function impact(before:string,after:string):Impact {
  if(!before||!after)return "review";
  if(before===after)return "same";
  if(after==="DENY"||before==="UNSCOPED")return "narrowed";
  if(before==="DENY")return "added";
  return "review";
}

export function mappingReview(existing:ScopeRule|undefined, next:ScopeRule,result:MigrationResult):Item[]{
  const rows:Item[]=[];
  const issueFor=(key:string,kind:Item["kind"])=>result.issues.find(i=>i.id===key&&
    (kind==="role"?["unknown_role","cas_role_unmapped"].includes(i.code):
      ["missing_query_permission","invalid_user","missing_user_mapping","role_conflict"].includes(i.code)));
  const dependency=result.issues.find(i=>!["unchanged","unknown_role","invalid_user","missing_user_mapping","missing_query_permission","cas_role_unmapped","role_conflict"].includes(i.code));
  const baseChanged=!!existing&&(existing.tenant_column!==next.tenant_column||existing.tenant_value!==next.tenant_value||existing.owner_column!==next.owner_column);
  function add(kind:Item["kind"],key:string,index:number,same:boolean,present:boolean){
    const issue=issueFor(key,kind)??dependency;
    let group:Group=!present?"new":!baseChanged&&same?"existing":"changed";
    if(issue){
      if(["role_conflict","policy_conflict","cas_users_forbidden"].includes(issue.code))group="conflict";
      else if(["invalid_user","missing_user_mapping","cas_role_unmapped"].includes(issue.code))group="unlinked";
      else group="missing";
    }
    rows.push({kind,index,key,group,issue:issue?.code});
  }
  next.roles.forEach((r,i)=>{
    const old=existing?.roles.find(o=>o.role_id===r.role_id);
    const same=old?.scope==="self"&&r.scope==="self"||old?.scope==="fixed"&&r.scope==="fixed"&&old.column===r.column&&old.value===r.value;
    add("role",r.role_id,i+1,same,!!old);
  });
  next.users.forEach((u,i)=>{
    const old=existing?.users.find(o=>o.user_id===u.user_id);
    add("user",u.user_id,i+1,old?.value===u.value&&!!old?.restrict===!!u.restrict,!!old);
  });
  existing?.roles.forEach((r,i)=>{if(!next.roles.some(n=>n.role_id===r.role_id))rows.push({kind:"role",index:i+1,key:r.role_id,group:"removed"});});
  existing?.users.forEach((u,i)=>{if(!next.users.some(n=>n.user_id===u.user_id))rows.push({kind:"user",index:i+1,key:u.user_id,group:"removed"});});
  for(const issue of result.issues){
    if(!issue.id||!["missing_user_mapping","role_conflict","cas_role_unavailable"].includes(issue.code)||rows.some(row=>row.key===issue.id&&row.issue===issue.code))continue;
    rows.push({kind:"user",index:0,key:issue.id,group:issue.code==="role_conflict"?"conflict":"unlinked",issue:issue.code});
  }
  return rows;
}

export function corrections(items:Item[]){
  return items.filter(item=>item.issue).map(({kind,index,group,issue})=>({kind,index,group,issue}));
}

export function retestDraft(changes:MigrationResult["changes"],engine:string,revision:number){
  const changed=changes.filter(c=>c.before!==c.after);
  return {format:"agentsql-retest-draft-v1",database:engine==="pg"?"postgres":engine,revision,status:"pending",
    cases:changed.map((c,i)=>({case:"case-"+String(i+1).padStart(3,"0"),channel:"mcp",impact:impact(c.before,c.after),
      phases:["query","restricted","revoked"],expected:null})),manual_review:["qa_binding","bi_card","historical_export"]};
}
