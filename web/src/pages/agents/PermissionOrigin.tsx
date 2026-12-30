import { Alert, Button, Card, Select, Space, Tag } from "antd";
import { useEffect, useRef, useState } from "react";
import { request } from "@/api/client";
import type { EffectiveAccessView } from "@/api/effectiveAccess";
import type { AppLocale } from "@/i18n/locale";
import { useDemoStore, selectIsDemo } from "@/store/demoStore";
import { scopeTranslate } from "../policies/mcpScope";

interface Origin {
  application: string; agent: string; source: string; policy: string; group: boolean;
  outputs: string[]; references: string[];
  subjects: {key: string; direct: string[]; inherited: string[]; filters: string[]; state: "conditional"|"review"}[];
}

export function PermissionOrigin({view, permissions, locale}: {view: EffectiveAccessView; permissions:string[]; locale:AppLocale}) {
  const tr=scopeTranslate(locale);
  const demo=useDemoStore(selectIsDemo);
  const policies=view.policies.filter(p=>p.row_filter && p.object_type==="table" && p.action==="allow" && p.revision);
  const [policy,setPolicy]=useState<string>();
  const [data,setData]=useState<Origin>();
  const [subject,select]=useState<string>();
  const [failed,fail]=useState(false);
  const [busy,working]=useState(false);
  const pending=useRef<AbortController>();
  const enabled=!demo&&["strategy.manage","role.manage","user.manage","datasource.manage"].every(p=>permissions.includes(p));
  useEffect(()=>{pending.current?.abort();setData(undefined);select(undefined);working(false);fail(false);return ()=>pending.current?.abort();},
    [view.read_at,view.agent_id,view.datasource_id,policy,enabled]);
  const target=policies.find(p=>p.id===policy);
  if(!enabled||!policies.length)return null;
  async function read(){
    if(!target)return;
    pending.current?.abort();
    const signal=(pending.current=new AbortController()).signal;
    working(true);setData(undefined);select(undefined);fail(false);
    try{
      const reply=await request<Origin>({method:"POST",url:"/policies/"+encodeURIComponent(target.id)+"/mcp-origins",
        data:{agent_id:view.agent_id,datasource_id:view.datasource_id,revision:target.revision},signal,suppressErrorMessage:true});
      if(signal.aborted)return;
      if(reply.policy!==target.id||reply.agent!==view.agent_id||reply.source!==view.datasource_id||!Array.isArray(reply.subjects))throw Error("selection");
      setData(reply);
    }catch{if(!signal.aborted)fail(true);}
    finally{if(!signal.aborted)working(false);}
  }
  const selected=data?.subjects.find(x=>x.key===subject);
  return <Card size="small" title={tr("人员权限来源")}>
    <Space direction="vertical" style={{width:"100%"}}>
      <span>{tr("只核对已保存的 MCP 配置。CAS 组不代表外部员工，问数部门继承在企业权限中心单独核对。")}</span>
      <Space wrap>
        <Select style={{minWidth:210}} placeholder={tr("选择行策略")} onChange={setPolicy} value={policy}
          options={policies.map(p=>({value:p.id,label:p.object_name+" · "+p.id}))}/>
        <Button onClick={()=>void read()} disabled={!target} loading={busy}>{tr("核对来源")}</Button>
      </Space>
      {failed&&<Alert type="warning" message={tr("未能确认映射，请刷新快照并核对绑定和列授权。")}/>}
      {data&&data.policy===policy&&<>
        <strong>{data.application||"?"} → {data.agent} → {data.source} → {target?.object_name}</strong>
        <Select showSearch placeholder={tr(data.group?"外部组":"用户 ID")} style={{minWidth:210}}
          options={data.subjects.map(s=>({value:s.key,label:s.key}))} value={subject} onChange={select}/>
        {selected&&<>
          <Tag color={selected.state==="conditional"?"blue":"orange"}>{tr(selected.state==="conditional"?"配置匹配，执行时复核":"映射待核实")}</Tag>
          <span>{tr("直接角色")} · {selected.direct.join(", ")||"—"} → {tr("继承角色")} · {selected.inherited.join(", ")||"—"}</span>
          <span>{tr("行限制字段")} · {selected.filters.join(", ")||"—"}</span>
          <span>{tr("输出列")} · {data.outputs.join(", ")||"—"}</span>
          <span>{tr("仅引用列")} · {data.references.join(", ")||"—"}</span>
        </>}
        {!data.subjects.length&&<span>{tr("映射待核实")}</span>}
      </>}
    </Space>
  </Card>;
}
