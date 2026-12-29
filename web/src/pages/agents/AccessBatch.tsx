import {Alert,Button,Checkbox,Collapse,Input,Select,Space,Table,Tag,Typography} from "antd";
import {useEffect,useRef,useState} from "react";
import {request} from "@/api/client";
import {batchKey,batchPayload,captureKey,retest,unresolved,validName,type BatchFinding,type BatchReport,type Observed} from "./batchReview";
import {channelNames,diffNames,findings,outcomes,phaseNames} from "./reviewDocument";
import {encode,validID,type Fixture,type Row} from "./reviewFixtures";

const labels:Record<string,string>={
  ...findings,...diffNames,expired:"证据已过期",missing:"本轮缺项",conflict:"记录冲突",not_retested:"未复测",
  observed:"本轮发现",sequence:"时间或轮次异常",timeout:"超时",truncated:"已截断",indeterminate:"无法判断",unavailable:"服务不可用",
};
const auditLabels={matched:"审计已核实",query_only:"仅有查询记录",missing:"缺少审计证据",conflict:"审计冲突",forbidden:"无权核实"};
type Props={plan:Fixture;canAudit:boolean;tr:(v:string)=>string;download:(name:string,text:string)=>void};
type Receipt={database:string;records:Observed[]};
function send<T>(mode:"capture"|"batch"|"plan",data:string,signal:AbortSignal){
  return request<T>({method:"POST",url:"/access-reviews/"+mode,data,signal,headers:{"Content-Type":"application/json"},
    suppressErrorMessage:true,transformRequest:[v=>v]});
}

export function AccessBatch({plan,canAudit,tr,download}:Props){
  const [round,setRound]=useState("");
  const [baseline,setBaseline]=useState("");
  const [previous,setPrevious]=useState("");
  const [files,setFiles]=useState<File[]>([]);
  const [prior,setPrior]=useState<File[]>([]);
  const [legacy,setLegacy]=useState(false);
  const [audit,setAudit]=useState("");
  const [target,setTarget]=useState(0);
  const [selected,pick]=useState<string[]>([]);
  const [pending,filter]=useState(false);
  const [report,show]=useState<BatchReport>();
  const [error,warn]=useState("");
  const [busy,lock]=useState(false);
  const job=useRef<AbortController>();
  const currentFiles=useRef<HTMLInputElement>(null),previousFiles=useRef<HTMLInputElement>(null);
  useEffect(()=>()=>job.current?.abort(),[]);
  function clear(){show(undefined);pick([]);warn("");}
  function name(row:Pick<Row,"case"|"channel"|"phase">) {
    return "#"+row.case+" · "+tr(channelNames[row.channel])+" · "+tr(phaseNames[row.phase]);
  }
  const ready=validName(round)&&validName(baseline);
  async function run(capture:boolean){
    if(job.current||!ready)return;
    const {signal}=job.current=new AbortController();
    lock(true);warn("");
    try{
      if(capture){
        const item=plan.records[target];
        const {plan_sha256}=await send<{plan_sha256:string}>("plan",encode(plan),signal);
        if(signal.aborted)return;
        const data=await send<Receipt>("capture",captureKey(item,audit,round,baseline,plan_sha256),signal);
        const row=data.records[0];
        if(data.database!==plan.database||data.records.length!==1||!row||batchKey(row)!==batchKey(item)||row.audit_id!==audit)throw Error("target");
        if(!signal.aborted){
          download(["receipt",round,item.case,item.channel,item.phase,audit].join("-")+".json",JSON.stringify(data,null,2));
          setAudit("");
        }
      }else{
        clear();
        const payload=await batchPayload(plan,round,baseline,files,previous,prior,legacy);
        if(signal.aborted)return;
        const result=await send<BatchReport>("batch",payload,signal);
        if(!signal.aborted){
          show(result);
          pick(result.findings.filter(unresolved).map(batchKey));
          filter(false);
        }
      }
    }catch(e){
      if(!signal.aborted)warn(capture?tr("无法采集。请核对合成环境、审计权限、数据库、入口和审计编号。"):
        e instanceof Error&&e.message==="size"?tr("单份文件最多 1 MiB，整个批次最多 8 MiB。"):
        tr("请核对文件格式、数据库、计划摘要、轮次及授权基线。计划或目标变更时须全量重验。"));
    }finally{job.current=undefined;if(!signal.aborted)lock(false);}
  }
  function upload(title:string,items:File[],change:(f:File[])=>void){
    const field=items===files?currentFiles:previousFiles;
    return <Space wrap>
      <input ref={field} type="file" multiple hidden aria-label={tr(title)} disabled={busy} accept=".json,application/json"
        onChange={e=>{clear();change(Array.from(e.currentTarget.files||[]));e.currentTarget.value="";}}/>
      <Button disabled={busy} onClick={()=>field.current?.click()}>{tr(title)}</Button>
      <Typography.Text type="secondary">{tr("已选文件")} {items.length}</Typography.Text>
      {items.length>0&&<Button type="link" disabled={busy} onClick={()=>{clear();change([]);}}>{tr("清空选择")}</Button>}
    </Space>;
  }
  const unresolvedRows=report?.findings.filter(unresolved)??[];
  const audited=report?.findings.filter(r=>r.audit==="matched").length??0;
  return <Collapse items={[{key:"batch",label:tr("批量验收与定向复测"),children:
    <Space direction="vertical" size="middle" style={{width:"100%"}}>
      <Typography.Text type="secondary">{tr("使用上方独立确认的计划。轮次与授权基线可用字母、数字、点、下划线、短横线，首位须为字母或数字，最多 64 位。")}</Typography.Text>
      <Space wrap>
        <label>{tr("本轮编号")} <Input style={{width:150}} disabled={busy} value={round} placeholder="round-2" onChange={e=>{clear();setRound(e.target.value);}}/></label>
        <label>{tr("授权基线")} <Input style={{width:168}} disabled={busy} value={baseline} placeholder="policy-1" onChange={e=>{clear();setBaseline(e.target.value);}}/></label>
      </Space>
      {canAudit?<Space direction="vertical">
        <strong>{tr("从隔离测试环境采集单条回执")}</strong>
        <span>{tr("用测试账号从原入口查询合成订单，再填写该次查询的审计号。仅采集已记录的查询，历史重开需另行实测。")}</span>
        <Space wrap>
          <Select aria-label={tr("选择实测项")} style={{width:232}} disabled={busy} value={target} onChange={v=>{setTarget(v);setAudit("");warn("");}}
            options={plan.records.map((r,i)=>({value:i,label:name(r),disabled:r.phase.includes("reopen")}))}/>
          <Input style={{width:210}} inputMode="numeric" value={audit} disabled={busy} placeholder={tr("完整审计编号")} onChange={e=>setAudit(e.target.value)}/>
          <Button disabled={busy||!ready||!validID(audit)||plan.records[target].phase.includes("reopen")} onClick={()=>void run(true)}>{tr("采集并下载回执")}</Button>
        </Space>
      </Space>:<Alert type="warning" message={tr("无审计查看权限，仅能核对文件。")}/>}
      {upload("本轮回执（可多选）",files,setFiles)}
      <Space wrap>
        <Input value={previous} disabled={busy} placeholder={tr("上轮编号（选填）")} onChange={e=>{clear();setPrevious(e.target.value);}}/>
        {upload("上轮回执（选填）",prior,setPrior)}
      </Space>
      <Checkbox disabled={busy} checked={legacy} onChange={e=>{clear();setLegacy(e.target.checked);}}>{tr("我已核实旧版文件的轮次和授权基线，按手工记录导入")}</Checkbox>
      <Space wrap>
        <Button type="primary" loading={busy} disabled={!ready||!files.length||files.length+prior.length>256||
          (prior.length? !validName(previous)||previous===round:!!previous)} onClick={()=>void run(false)}>{tr("合并并核对")}</Button>
        <span>{tr("本轮与上轮共限 256 份。仅比对合成记录，不执行查询。")}</span>
      </Space>
      {error&&<Alert type="error" showIcon message={error}/>}
      {report&&<>
        <Space wrap>
          <Tag>{tr("无冲突实测")} {report.observed}/{report.total}</Tag>
          <Tag>{tr("符合计划")} {report.matched}/{report.total}</Tag>
          <Tag>{tr("重复记录")} {report.duplicates}</Tag>
          <Tag color={report.conflicts?"red":undefined}>{tr("记录冲突")} {report.conflicts}</Tag>
          <Tag>{tr("审计已核实")} {audited}/{report.total}</Tag>
        </Space>
        <Alert type={unresolvedRows.length?"warning":"info"} showIcon message={tr("文件符合计划与审计核实分别统计。未复测项不沿用上轮结果，采集来源未经核实仅作自报。")}/>
        <Typography.Text copyable>{report.plan_sha256}</Typography.Text>
        <Space wrap>
          <Checkbox checked={pending} onChange={e=>filter(e.target.checked)}>{tr("仅显示待核对项")}</Checkbox>
          <Button onClick={()=>pick(unresolvedRows.map(batchKey))}>{tr("选中全部待核对项")}</Button>
          <Button disabled={!selected.length} onClick={()=>download("todo-"+round+".json",JSON.stringify(retest(report,selected),null,2))}>{tr("导出复测清单")} ({selected.length})</Button>
          <Button onClick={()=>download("batch-"+round+".json",JSON.stringify(report,null,2))}>{tr("导出本轮报告")}</Button>
        </Space>
        <Table<BatchFinding> size="small" scroll={{x:920}} rowKey={batchKey} dataSource={pending?unresolvedRows:report.findings}
          rowSelection={{preserveSelectedRowKeys:true,selectedRowKeys:selected,onChange:x=>pick(x.map(String))}} pagination={{pageSize:10}} columns={[
            {title:tr("用例"),render:(_,r)=>name(r)},
            {title:tr("实测结果"),render:(_,r)=>r.observation?tr(r.observation.detail?labels[r.observation.detail]:outcomes[r.observation.outcome]):"—"},
            {title:tr("来源"),render:(_,r)=>!r.observation?"—":tr(r.observation.origin==="legacy"?"旧版记录":r.observation.origin==="manual"?"手工记录":r.audit==="matched"?"入口采集":"入口自报")},
            {title:tr("计划比对"),render:(_,r)=>tr(labels[r.status]||r.status)},
            {title:tr("复测变化"),render:(_,r)=>tr(labels[r.trend]||r.trend)},
            {title:tr("审计核实"),render:(_,r)=><>{tr(auditLabels[r.audit])}<br/>{r.observation?.audit_id}</>},
          ]}/>
      </>}
    </Space>
  }]}/>;
}
