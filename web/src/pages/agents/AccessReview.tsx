import { Alert, Button, Card, Checkbox, Collapse, Drawer, Empty, Input, Modal, Popconfirm, Radio, Space, Table, Tag, Typography } from "antd";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";

import { request } from "@/api/client";
import type { AdminView } from "@/api/types";
import english from "@/i18n/en.json";
import { useLocaleStore } from "@/i18n/locale";
import { selectIsDemo, useDemoStore } from "@/store/demoStore";

import {
  canReview, changes, channels, delivery, encode, evidence, fromRound, inputs, makeCase, observe,
  phases, preset, rowKey, sortedChecks, type Change, type Check, type Engine, type Evidence, type Fixture,
  type Outcome, type Review, type Row, type Selection,
} from "./reviewFixtures";
import { AccessBatch } from "./AccessBatch";
import { printReview, channelNames, phaseNames, outcomes, findings, diffNames } from "./reviewDocument";

function useText() {
  const locale = useLocaleStore(s => s.locale);
  return (zh: string) => locale === "en-US" ? (english as Record<string,string>)[zh] || zh : zh;
}
const wide = {width:"100%"};
function download(name: string, text: string, html = false) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(new Blob([text], { type:html ? "text/html;charset=UTF-8" : "application/json" }));
  a.download = name;
  a.click();
  window.setTimeout(() => URL.revokeObjectURL(a.href), 30000);
}
function Pick({label, accept, disabled}: {label:string;accept:(f:File)=>void;disabled:boolean}) {
  const file = useRef<HTMLInputElement>(null);
  return <>
    <input type="file" ref={file} hidden accept=".json,application/json" onChange={e=>{
      const item=e.target.files?.[0];
      e.target.value="";
      if(item)accept(item);
    }}/>
    <Button disabled={disabled} onClick={()=>file.current?.click()}>{label}</Button>
  </>;
}
async function read(file: File, pair = false) {
  if(!file.size || file.size > (pair ? 2097155 : 1048576))throw Error("size");
  return new TextDecoder("utf-8",{fatal:true}).decode(await file.arrayBuffer());
}
function post<T>(mode:"plan"|"observations"|"compare"|"evidence",data:string,signal:AbortSignal) {
  return request<T>({method:"POST",url:"/access-reviews/"+mode,data,signal,
    headers:{"Content-Type":"application/json"},suppressErrorMessage:true, transformRequest:[value => value]});
}

function CaseForm({disabled,add}: {disabled:boolean;add:(s:Selection)=>void}) {
  const tr=useText();
  const [choice,choose]=useState<Selection>(preset("join"));
  return <Space direction="vertical" style={wide}>
    <Space wrap>
      {(["join","transfer","leave"] as const).map((id,i)=><Button key={id} disabled={disabled} onClick={()=>choose(preset(id))}>
        {tr(["员工首次接入","转岗","离职"][i])}
      </Button>)}
    </Space>
    <Typography.Text type="secondary">{tr("仅填写合成订单号，用逗号分隔。允许但没有订单时填写 []。范围摘要在浏览器内计算。")}</Typography.Text>
    {channels.map(ch=><Space key={ch} wrap>
      <strong style={{display:"inline-block",width:65}}>{tr(channelNames[ch])}</strong>
      <Radio.Group disabled={disabled} value={choice[ch]!==null} onChange={e=>choose({...choice,[ch]:e.target.value?"":null})}
        options={[{label:tr("允许"),value:true},{label:tr("拒绝"),value:false}]} />
      {choice[ch]!==null && <Input style={{width:245}} aria-label={tr(channelNames[ch])+" "+tr("预期范围")} value={choice[ch]??""} disabled={disabled}
        onChange={e=>choose({...choice,[ch]:e.target.value})} />}
    </Space>)}
    <Button type="primary" disabled={disabled} onClick={()=>add({...choice})}>{tr("添加用例")}</Button>
  </Space>;
}

function Entry({row,save,cancel,pending,issue}:{
  row:Row;save:(result:Outcome,ids:string,time:string,audit:string)=>void;cancel:()=>void;pending:boolean;issue:string
}) {
  const tr=useText();
  const [result,setResult]=useState<Outcome>();
  const [ids,setIDs]=useState("");
  const [at,setAt]=useState("");
  const [audit,setAudit]=useState("");
  return <Modal open title={tr("实测录入")+" · "+row.case+" / "+tr(channelNames[row.channel])+" / "+tr(phaseNames[row.phase])}
    onCancel={cancel} confirmLoading={pending} okButtonProps={{disabled:!result||!at}} okText={tr("记录实测")}
    onOk={()=>result && save(result,ids,at,audit)}>
    <Space direction="vertical" style={wide}>
      <Alert type="info" message={tr("请实际执行后独立填写。超时或原因不明选择未核实。保存将替换本项原记录。")}/>
      <Radio.Group value={result} options={Object.entries(outcomes).map(([value,label])=>({value,label:tr(label)}))}
        onChange={e=>{setResult(e.target.value);setIDs("");}} />
      {result==="allow" && <Input value={ids} aria-label={tr("实测范围")} placeholder={tr("实际合成订单号，空结果填写 []")} onChange={e=>setIDs(e.target.value)}/>}
      <label>{tr("实测时间（本机时区）")}<Input type="datetime-local" step={1} value={at} onChange={e=>setAt(e.target.value)}/></label>
      <Input value={audit} placeholder={tr("审计号，允许时必填")} aria-label={tr("审计号")} onChange={e=>setAudit(e.target.value)}/>
      {issue && <Alert type="error" message={issue}/>}
    </Space>
  </Modal>;
}

function ResultDetails({item,database,canAudit,tenant,checked,onCheck}:{
  item:Check;database:Engine;canAudit:boolean;tenant:string;checked:boolean;onCheck:(set:boolean)=>void
}) {
  const tr=useText();
  const reference=item.audit_id;
  const linked=canAudit && !!reference && Number.isSafeInteger(Number(reference));
  const [visited,visit]=useState(false);
  const lookup=useRef<AbortController>();
  useEffect(()=>()=>lookup.current?.abort(),[]);
  function checkReference(){
    lookup.current?.abort();
    const job=new AbortController();
    lookup.current=job;
    visit(false);
    onCheck(false);
    void post<{candidate:boolean}>("evidence",encode({database,records:[item]}),job.signal)
      .then(reply=>{if(!job.signal.aborted && reply.candidate===true)visit(true);})
      .catch(()=>{if(!job.signal.aborted)visit(false);});
  }
  const remedy={
    unexpected_access:"暂停交付，核对身份关联、角色和撤权时间，再复测原入口。",
    scope_mismatch:"核对订单范围、行过滤和列授权，再复测查询和历史。",
    unexpected_denial:"核对受信应用映射、授权和审批状态。确认岗位预期后再处理。",
    unverified:"先排查依赖及超时，补齐实测记录，不能当作拒绝。",
    match:"与计划一致。核对审计后再归档，无需调整授权。"
  };
  return <Space direction="vertical" style={{...wide,overflowWrap:"anywhere"}}>
    <div>{tr("预期范围")} {item.expected_scope||"—"} · {tr("实测范围")} {item.scope||"—"}</div>
    <div>{tr("租户")} {tenant} · {tr(channelNames[item.channel])} · {item.at} · {tr("审计号")} {reference||"—"}</div>
    <div>{tr(remedy[item.status])}</div>
    <Space wrap>
      {linked && <Link target="_blank" rel="noopener noreferrer" onClick={checkReference} to={"/audit?focus="+reference}>{tr("打开审计核对")}</Link>}
      <Link target="_blank" rel="noopener noreferrer" to="/agents">{tr("接入核对")}</Link>
      <Link target="_blank" rel="noopener noreferrer" to="/policies">{tr("核对表列与行策略")}</Link>
    </Space>
    {linked && item.status!=="unverified" ?
      <Checkbox disabled={!visited&&!checked} checked={checked} onChange={e=>onCheck(e.target.checked)}>
        {tr("我已在审计页核对租户、入口、时间、请求关联和结果。缺证、过期或无法对应时请勿勾选。")}
      </Checkbox> : <Typography.Text>{tr("未核实。没有可定位的审计证据、查看权限或有效结果。")}</Typography.Text>}
  </Space>;
}

export function AccessReviewButton({principal}: {principal:AdminView}) {
  const tr=useText();
  const [open,setOpen]=useState(false);
  const demo=useDemoStore(selectIsDemo);
  if(!canReview(principal.permissions,demo))return null;
  return <>
    <Button onClick={()=>setOpen(true)}>{tr("权限验收")}</Button>
    {open && <Drawer open maskClosable={false} width="min(1120px, 100vw)" title={tr("权限验收")} onClose={()=>setOpen(false)}>
      <ReviewWorkspace tenant={principal.tenant_id} canAudit={principal.permissions.includes("audit.view")}/>
    </Drawer>}
  </>;
}

function ReviewWorkspace({tenant,canAudit}:{tenant:string;canAudit:boolean}) {
  const tr=useText();
  const [plan,setPlan]=useState<Fixture>({database:"mysql",records:[]});
  const [entries,setEntries]=useState<Evidence>({});
  const [report,setReport]=useState<Review>();
  const [delta,setDelta]=useState<Record<string,Change>>();
  const [verified,verify]=useState(new Set<string>());
  const [editing,edit]=useState<Row>();
  const [issue,warn]=useState("");
  const [busy,pending]=useState(false);
  const current=useRef<AbortController>();
  useEffect(()=>()=>current.current?.abort(),[]);
  function resetReport() {setReport(undefined);setDelta(undefined);verify(new Set());}
  function clear(database:Engine=plan.database) {
    current.current?.abort();pending(false);warn("");edit(undefined);
    resetReport();setEntries({});setPlan({database,records:[]});
  }
  async function work<T>(run:(signal:AbortSignal)=>Promise<T>,done:(value:T)=>void) {
    const job=new AbortController();
    current.current?.abort();current.current=job;
    pending(true);warn("");
    try {
      const result=await run(job.signal);
      if (!job.signal.aborted)done(result);
    }catch(e){
      if (job.signal.aborted)return;
      const messages:Record<string,string>={
        size:"文件为空或超出大小限制。单份最多 1 MiB。",
        range:"请填写不重复的正整数订单号，最多一万条，空范围用 [] 表示。",
        secure:"本地计算摘要需要 HTTPS 或 localhost，请使用安全地址。",
        record:"请检查实测时间和审计号，允许时必须有有效审计号。",
        different:"数据库、用例、阶段或预期范围不一致。计划已变，不能判断修复。"
      };
      warn(e instanceof Error && Object.prototype.hasOwnProperty.call(messages,e.message) ? tr(messages[e.message]) :
        tr("无法核对。请检查权限、服务、文件格式、阶段完整性和时间顺序。"));
    }finally{if(!job.signal.aborted)pending(false);}
  }
  const count=Math.max(0,...plan.records.map(r=>r.case));
  const n=Object.keys(entries).length;
  const complete=count>0 && n===plan.records.length;
  const pair=()=>inputs(plan,entries);
  const observed=()=>encode({database:plan.database,records:Object.values(entries).map(e=>e.row)});
  const task=(r:Row)=>tr(channelNames[r.channel])+" · "+tr(phaseNames[r.phase]);
  const file=(suffix:string)=>"agentsql-"+plan.database+"-"+suffix;
  const order=[...plan.records].sort((a,b)=>a.case-b.case || phases.indexOf(a.phase)-phases.indexOf(b.phase));
  const retest=(previous:File)=>{
    if(!report)return;
    setDelta(undefined);
    void work(async signal=>{
      const base=await post<Review>("compare",await read(previous,true),signal);
      return changes(base,report);
    },setDelta);
  };
  const summary=report ? delivery(report,entries,verified,delta) : undefined;
  const how={
    query:"使用测试账号查询合成订单，记录实际订单号。",
    restricted:"在原入口尝试查看未授权列，核对明确的拒绝结果。",
    reopen:"使用同一测试账号重新打开首次结果。",
    revoked:"完成全部撤权前检查后，按原流程撤权，再查询。",
    revoked_reopen:"撤权后重新打开原结果，确认旧数据不可见。"
  };
  return <Space direction="vertical" size="middle" style={wide}>
    <Alert showIcon type="info" message={tr("仅限合成验收数据。关闭后不保留，请先导出。")}
      description={tr("各入口用独立测试账号正常操作。此页只比对输入，不能代登录、查询业务表或修改授权。导入文件会发送给当前管理服务校验。")}/>
    {issue && !editing && <Alert type="error" message={issue} closable onClose={()=>warn("")}/>}
    <Card size="small" title={tr("1 · 新建计划")} extra={<Space wrap>
      <Radio.Group value={plan.database} disabled={busy||!!count} onChange={e=>clear(e.target.value)}
        options={[{value:"mysql",label:"MySQL"},{value:"postgres",label:"PostgreSQL"}]}/>
      <Popconfirm title={tr("清空当前计划和实测记录？")} onConfirm={()=>clear()}>
        <Button disabled={busy}>{tr("重新开始")}</Button>
      </Popconfirm>
    </Space>}>
      <Space direction="vertical" style={wide}>
        {!n && <CaseForm disabled={busy||count>=100} add={s=>void work(async signal=>{
          const next={database:plan.database,records:plan.records.concat(await makeCase(count+1,s))};
          return post<Fixture>("plan",encode(next),signal);
        },setPlan)}/>}
        <Space wrap>
          <Tag>{tr("用例")} {count} / 100</Tag>
          <Button disabled={!count||busy||!!n} onClick={()=>setPlan({...plan,records:plan.records.filter(r=>r.case!==count)})}>{tr("移除末项")}</Button>
          <Button disabled={!count||busy} onClick={()=>download(file("plan.json"),encode(plan))}>{tr("导出计划")}</Button>
          <Pick label={tr("导入计划")} disabled={busy||!!count} accept={f=>void work(async signal=>post<Fixture>("plan",await read(f),signal),setPlan)}/>
          <Pick label={tr("导入本轮复测包")} disabled={busy||!!count} accept={f=>void work(async signal=>post<Review>("compare",await read(f,true),signal),value=>{
            const wanted=fromRound(value);
            const loaded=evidence(wanted,value,"file");
            setPlan(wanted);setEntries(loaded);setReport(value);
          })}/>
        </Space>
      </Space>
    </Card>
    {!count?<Empty description={tr("添加用例或导入计划后开始采集。")}/>:<>
      <AccessBatch key={encode(plan)} plan={plan} canAudit={canAudit} tr={tr} download={download}/>
      <Card size="small" title={tr("2 · 采集结果")+" · "+n+" / "+order.length}>
        <Space direction="vertical" style={wide}>
          <Space wrap>
            <Pick label={tr("导入实测或草稿")} disabled={busy||!!n} accept={f=>void work(async signal=>
              evidence(plan,await post<Fixture>("observations",await read(f),signal),"file"),setEntries)}/>
            <Button disabled={busy||!n} onClick={()=>download(file(complete?"observations.json":"draft.json"),observed())}>
              {complete?tr("导出实测"):tr("保存本地草稿")}
            </Button>
            <Popconfirm title={tr("保留计划并清空本轮实测？")} onConfirm={()=>{setEntries({});resetReport();warn("");}}>
              <Button disabled={busy||!n}>{tr("新一轮")}</Button>
            </Popconfirm>
            <Button disabled={busy||!complete} type="primary" onClick={()=>{
              resetReport();void work(signal=>post<Review>("compare",pair(),signal),setReport);
            }}>{tr("三入口对照")}</Button>
          </Space>
          <Typography.Text type="secondary">{tr("只列适用阶段。MCP 无重开；首次预期拒绝时无重开。请先完成所有岗位的撤权前操作。")}</Typography.Text>
          <Table<Row> size="small" rowKey={rowKey} dataSource={order} scroll={{x:730}} pagination={{pageSize:13,showSizeChanger:false}}
            columns={[
              {title:tr("用例"),dataIndex:"case",width:62},
              {title:tr("入口和阶段"),render:(_,r)=><><strong>{task(r)}</strong><br/>{tr(how[r.phase])}</>},
              {title:tr("预期"),render:(_,r)=><span title={r.scope}>{tr(outcomes[r.outcome])} {r.scope?.slice(0,10)}</span>},
              {title:tr("采集来源"),render:(_,r)=>{
                const s=entries[rowKey(r)];
                return s ? tr(s.source==="manual"?"手工录入":"文件导入")+" · "+tr(outcomes[s.row.outcome]) : tr("待采集");
              }},
              {title:tr("操作"),render:(_,r)=><Button size="small" disabled={busy} onClick={()=>{warn("");edit(r);}}>{tr("实测录入")}</Button>}
            ]}/>
        </Space>
      </Card>
      {editing && <Entry row={editing} pending={busy} issue={issue} cancel={()=>{current.current?.abort();pending(false);warn("");edit(undefined);}}
        save={(result,ids,time,audit)=>void work(()=>observe(editing,result,ids,time,audit),row=>{
          resetReport();setEntries({...entries,[rowKey(row)]:{row,source:"manual"}});edit(undefined);
        })}/>}

      {report && summary && <Card size="small" title={tr("3 · 三入口对照与复测")}>
        <Space direction="vertical" style={wide}>
          <Alert type={report.passed?"info":"warning"} message={report.passed?tr("实测与计划一致，审计证据需单独核实。"):tr("实测存在差异或未核实项。")}
            description={<Space wrap>
              <Tag>{tr("计划内入口差异用例")} {report.expected_differences}</Tag>
              <Tag>{tr("异常和未知")} {report.anomalies}</Tag>
              <Tag>{tr("人工核实")} {verified.size} / {n}</Tag>
              <Tag>{tr("未完成项")} {summary.outstanding}</Tag>
            </Space>}/>
          <Space wrap>
            <Button disabled={busy} onClick={()=>download(file("round.json"), pair())}>{tr("导出本轮复测包")}</Button>
            <Pick label={tr("对比上一轮复测包")} disabled={busy} accept={retest}/>
            <Button disabled={busy} onClick={()=>download(file("report.json"),JSON.stringify(summary,null,2))}>{tr("结构化报告")}</Button>
            <Button disabled={busy} onClick={()=>download(file("report.html"),printReview(summary),true)}>{tr("中文打印报告")}</Button>
          </Space>
          <Typography.Text type="secondary">{tr("复测包仅含计划和实测，导入后重新判定。轮次按每项时间核对。审计号和导入记录均不代表已核实。")}</Typography.Text>
          {delta && <Space wrap>{Object.entries(diffNames).map(([key,label])=>
            <Tag key={key}>{tr(label)} {Object.values(delta).filter(v=>v===key).length}</Tag>)}</Space>}
          <Collapse items={[{key:"matrix",label:tr("入口与阶段矩阵"),children:
            <Table size="small" scroll={{x:840}} pagination={{pageSize:9,showSizeChanger:false}} rowKey={rowKey}
              dataSource={report.records.filter(r=>r.phase==="query")}
              columns={[
                {title:tr("用例"),dataIndex:"case"},
                {title:tr("入口"),render:(_,r)=>tr(channelNames[r.channel])},
                ...phases.map(phase=>({title:tr(phaseNames[phase]),render:(_:unknown,r:Check)=>{
                  const item=report.records.find(check=>check.case===r.case && check.channel===r.channel && check.phase===phase);
                  return item ? <Tag color={item.status==="match"?"blue":"orange"}>{tr(findings[item.status])}</Tag> : tr("不适用");
                }}))
              ]}/>}]} />
          <Table<Check> size="small" rowKey={rowKey} scroll={{x:760}} dataSource={sortedChecks(report)} pagination={{pageSize:13,showSizeChanger:false}}
            expandable={{expandedRowRender:r=><ResultDetails item={r} database={report.database} tenant={tenant} canAudit={canAudit}
              checked={verified.has(rowKey(r))} onCheck={yes=>{
                const next=new Set(verified);
                if(yes)next.add(rowKey(r));else next.delete(rowKey(r));
                verify(next);
              }}/>}}
            columns={[
              {title:tr("用例"),dataIndex:"case"},
              {title:tr("入口和阶段"),render:(_,r)=>task(r)},
              {title:tr("预期 / 实测"),render:(_,r)=>tr(outcomes[r.expected])+" / "+tr(outcomes[r.outcome])},
              {title:tr("对照结论"),render:(_,r)=><Tag color={r.status==="unexpected_access"?"red":r.status==="match"?"blue":"orange"}>{tr(findings[r.status])}</Tag>},
              {title:tr("审计复核"),render:(_,r)=>verified.has(rowKey(r))?tr("人工核实"):tr("未核实")},
              {title:tr("复测变化"),render:(_,r)=>delta?tr(diffNames[delta[rowKey(r)]]):"—"}
            ]}/>
        </Space>
      </Card>}
    </>}
  </Space>;
}
