// Personal chat records only. Render explicit, independently authorized facts.
// Never interpolate model output, SQL, raw errors or the browser's own timers.
const stages=new Map([
  ['metadata',['读取表结构','Load schema']],
  ['grounding',['匹配业务语义','Match business context']],
  ['metric',['应用指标口径','Apply metric definition']],
  ['model',['生成查询','Generate query']],
  ['controlled_query',['受控网关查询','Query through gateway']],
  ['result_check',['复核结果','Verify result']]
]);

export const recordID=value=>typeof value==='string'&&/^[1-9][0-9]{0,18}$/.test(value)&&BigInt(value)<=9223372036854775807n;
const count=value=>Number.isSafeInteger(value)&&value>=0;
const instant=value=>typeof value==='string'&&/^\d{4}-\d{2}-\d{2}T/.test(value)&&Number.isFinite(Date.parse(value));

export function executionData(data,id){
  if(!recordID(id)||data?.record_id!==id||!['success','failed'].includes(data.status)||
    !instant(data.start_time)||!instant(data.finish_time)||Date.parse(data.finish_time)<Date.parse(data.start_time)||
    !Number.isFinite(data.duration)||data.duration<0||!count(data.total_tokens)||
    !Array.isArray(data.steps)||!data.steps.length||data.steps.length>32)return false;
  return data.steps.every((step,index)=>stages.has(step?.stage)&&count(step.duration_ms)&&
    step.status===(index===data.steps.length-1?data.status:'success'));
}

export function sqlData(data,id){
  const sql=value=>typeof value==='string'&&value.length<=131072&&!!value.trim()&&!/[\x00-\x08\x0b\x0c\x0e-\x1f]/.test(value);
  return recordID(id)&&data?.record_id===id&&recordID(data.audit_id)&&
    ['metric','model'].includes(data.origin)&&typeof data.rewritten==='boolean'&&
    sql(data.submitted_sql)&&sql(data.gateway_sql);
}

export function setupExecutionDetails({api,node,language,session,workspace,flags}){
  const tr=(zh,en)=>language()==='en'?en:zh;
  const active=new Set();
  function clear(){
    for(const close of [...active])close();
  }

  function trace(data,id){
    if(!executionData(data,id))return null;
    const panel=node('div',undefined,'trace-panel');
    const overview=node('div',undefined,'trace-overview');
    const stamp=value=>new Date(value).toLocaleString(language(),{hour12:false});
    function fact(label,value){
      const pair=node('div');
      pair.append(node('span',label),node('strong',value));
      overview.append(pair);
    }
    fact(tr('开始','Start'),stamp(data.start_time));
    fact(tr('结束','Finish'),stamp(data.finish_time));
    fact(tr('总耗时','Duration'),data.duration+' '+tr('秒','s'));
    fact(tr('消耗 Token','Tokens'),String(data.total_tokens));
    const list=node('ol',undefined,'trace-steps');
    for(const step of data.steps){
      const row=node('li',undefined,step.status==='failed'?'trace-failed':'trace-done');
      row.append(node('strong',tr(...stages.get(step.stage))),
        node('span',step.status==='failed'?tr('失败','Failed'):tr('完成','Done'),'trace-badge'),
        node('span',step.duration_ms+' ms','trace-time'));
      list.append(row);
    }
    panel.append(overview,list);
    return panel;
  }

  function drawer(id,path,title,allowed,render,unavailable){
    const details=node('details',undefined,'record-details');
    const content=node('div',undefined,'record-detail-content');
    const summary=node('summary',title);
    content.setAttribute('role','status');
    details.append(summary,content);
    let pending;
    function close(){
      pending?.abort();pending=null;
      details.open=false;
      content.replaceChildren();
      active.delete(close);
    }
    details.addEventListener('toggle',async()=>{
      if(!details.open){close();return;}
      pending?.abort();
      const request=new AbortController(),owner=session(),scope=workspace();
      active.add(close);pending=request;
      const current=()=>pending===request&&details.open&&details.isConnected&&owner===session()&&scope===workspace()&&allowed();
      if(!owner||!scope||!recordID(id)||!current()){close();return;}
      content.replaceChildren(node('p',tr('按当前权限读取…','Checking current permissions…')));
      try{
        const data=await api('/agentsql/record/'+encodeURIComponent(id)+'/'+path,undefined,'GET',request.signal);
        if(!current())return;
        content.replaceChildren(render(data,id)||node('p',unavailable));
      }catch(error){
        if(!current())return;
        const message=[401,403,404].includes(error.status)?unavailable:
          tr('暂时无法读取，请收起后重试。','Could not load details. Close and retry.');
        content.replaceChildren(node('p',message));
      }finally{
        if(pending===request&&!current())close();
        else if(current()&&details.matches?.(':focus-within'))details.scrollIntoView({block:'start',inline:'nearest'});
      }
    });
    return details;
  }
  function execution(id){
    return drawer(id,'execution',tr('执行详情','Execution details'),()=>flags().log,trace,
      tr('当前记录没有可显示的执行明细。请确认权限、展示设置和记录版本。','No execution details available. Check permissions, visibility settings and record version.'));
  }
  function sqlComparison(data,id){
    if(!sqlData(data,id))return null;
    const panel=node('div',undefined,'sql-comparison');
    const heading=node('div',undefined,'sql-overview');
    heading.append(node('strong',tr('首次查询审计 #','Original query audit #')+data.audit_id),
      node('span',data.rewritten?tr('已改写','Rewritten'):tr('未改写','Not rewritten'),'trace-badge'));
    const origin=data.origin==='metric'?tr('指标生成的 SQL','SQL generated by the metric'):tr('模型建议的 SQL','SQL proposed by the model');
    const proposal=node('section'),submitted=node('section');
    proposal.append(node('h4',origin),node('pre',data.submitted_sql));
    submitted.append(node('h4',tr('提交网关的 SQL','SQL submitted to the gateway')),node('pre',data.gateway_sql));
    panel.append(heading,node('p',tr('仅显示脱敏内容。网关提交语句与数据库最终执行文本可能不同。历史结果重新查询时会产生新的审计编号。','Redacted view. SQL submitted to the gateway may differ from what the database runs. Refreshing history generates another audit ID.')),proposal,submitted);
    return panel;
  }
  function sql(id){
    return drawer(id,'execution-sql',tr('查看 SQL 详情','View SQL details'),()=>flags().sql,sqlComparison,
      tr('当前记录没有可显示的 SQL。请确认权限、展示设置和查询审计记录。','No SQL available. Check permissions, visibility settings and query audit records.'));
  }
  return {execution,sql,clear};
}
