import {describe,it,expect} from "vitest";
import {mappingReview,impact,retestDraft,corrections} from "./mappingReview";
import type {MigrationResult} from "@/api/policies";
import type {ScopeRule} from "./mcpScope";

const base:ScopeRule={tenant_value:"T1",tenant_column:"dept",owner_column:"staff",roles:[{role_id:"sales",scope:"self"}],
  users:[{user_id:"employee_999",value:"E399"}]};
const result:MigrationResult={revision:2,ready:true,changes:[],checks:{columns:true,delegation:true,agent:true,datasource:true,oauth:false},issues:[]};

describe("application-scoped migration review",()=>{
  it("isolates independent applications and recognizes repeats and missing dependencies",()=>{
    expect(mappingReview(base,base,result).map(x=>x.group)).toEqual(["existing","existing"]);
    expect(mappingReview(undefined,base,result).map(x=>x.group)).toEqual(["new","new"]);
    const rows=mappingReview(undefined,base,{...result,issues:[{code:"unknown_role",id:"sales"},{code:"invalid_user",id:"employee_999"}]});
    expect(rows.map(x=>x.group)).toEqual(["missing","unlinked"]);
    expect(JSON.stringify(corrections(rows))).not.toContain("employee_999");
    expect(mappingReview(base,{...base,tenant_value:"other"},result).map(x=>x.group)).toEqual(["changed","changed"]);
    expect(mappingReview(base,base,{...result,issues:[{code:"role_conflict",id:"employee_999"}]})[1].group).toBe("conflict");
  });
  it("keeps changed ranges incomparable and exports no users or oracle",()=>{
    expect(impact("region=east","region=west")).toBe("review");
    const plan=retestDraft([{before:"region=east",after:"DENY",user_id:"employee_999"},{user_id:"keep",before:"A",after:"A"}],"pg",3);
    expect(plan.cases).toHaveLength(1);expect(plan.cases[0].expected).toBe(null);
    expect(JSON.stringify(plan)).not.toMatch(/employee_999|east|keep/);
  });
});
