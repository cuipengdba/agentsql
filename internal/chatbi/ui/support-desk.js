// Only the stable service reference crosses the support boundary. Do not
// export raw logs, questions, audit numbers, server messages, or identities.
export function serviceCode(text){
  return /^QA-([1-9]\d{0,18})(?:\s*·\s*\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,3})?Z)?$/.exec(text.trim())?.[1]||'';
}
const stages={
  authentication:['请求接入与认证','Request and authentication'],metadata:['可用表和字段','Metadata'],
  grounding:['业务语义与选表','Semantics and selection'],model:['模型生成','Model'],
  metric:['固定指标','Metric'],controlled_query:['受控网关查询（含数据库）','Gateway query incl. database'],
  delivery:['服务端写入响应','Server response write'],result_check:['结果复核','Result check']
};
const guidance={
  session_expired:['身份已失效。请本人重新登录后查历史。','Session expired. Sign in again and check history.'],
  access_denied:['已拒绝访问。管理员请核对本人绑定和表列权限。','Access denied. Review user binding and table grants.','permissions-nav'],
  model_failed:['模型步骤失败。检查默认模型和密钥，再单独测试连接。','Check default model and credentials, then test the connection.','models-nav'],
  pending_approval:['等待审批。由网关管理员查看智盾审批队列，不要重复提交。','Check pending approvals in the gateway. Do not resubmit.'],
  timed_out:['请求超时。先确认历史与网关审计，再决定是否重试。','Timeout. Check history and gateway audit before retrying.'],
  interrupted:['请求已中断。请核对历史，不自动重发。','Interrupted. Review history before retrying.'],
  gateway_unconfirmed:['网关未确认结果。核对网关状态、个人绑定和授权。','Gateway response unconfirmed. Check health and binding.','sources-nav'],
  resource_unavailable:['资源不可用。请检查当前绑定、可查询表和工作空间。','Check visible tables, binding and workspace.','sources-nav'],
  file_count_incomplete:['文件计数不完整。检查工作表、绑定及行数限制。','Check sheet, binding and row limits.','sources-nav'],
  query_shape_unsupported:['查询形式不受支持。请简化问题再确认。','Unsupported query shape. Simplify the question.'],
  conversation_changed:['对话已变更。请先刷新历史记录。','Conversation changed. Refresh history first.'],
  service_unavailable:['请运维核对问数服务、存储及依赖可用性。','Ask operations to check service and storage health.'],
  completed:['服务端请求已完成。请本人确认是否实际看到结果。','Server request completed. Confirm delivery with the caller.'],
  unknown:['没有足够记录，暂不能确定原因。','Insufficient evidence to identify the cause.']
};
function validMS(n){return Number.isSafeInteger(n)&&n>=0&&n<86400000;}
export function safeSupport(data,ref){
  const r=data?.summary;
  if(!/^[1-9]\d{0,18}$/.test(ref)||r?.reference!==ref||!validMS(r.duration_ms)||
     !Array.isArray(r.steps)||!r.steps.length||r.steps.length>10||
     !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(r.started)||!Number.isFinite(Date.parse(r.started)))throw Error('summary');
  const steps=r.steps.map(s=>{
    if(!Object.hasOwn(stages,s.stage)||!['success','failed'].includes(s.status)||!validMS(s.duration_ms))throw Error('steps');
    return {stage:s.stage,duration_ms:s.duration_ms,status:s.status};
  });
  return {format:'agentsql-support-v1',version:/^v?\d+\.\d+\.\d+$/.test(data.version)?data.version:'unknown',
    reference:'QA-'+ref,started:r.started,duration_ms:r.duration_ms,
    category:Object.hasOwn(guidance,r.category)?r.category:'unknown',steps,
    database_ms:validMS(r.database_ms)?r.database_ms:null,cache:['hit','miss','live'].includes(r.cache)?r.cache:'unknown'};
}

export function configSnapshot(c){
  return {identity:'reviewer_only',source:c?.source==='ok',tables:c?.tables==='ok',gateway:c?.gateway==='ok',
    model:['configured','key_optional'].includes(c?.model),mode:['personal','database','managed'].includes(c?.mode)?c.mode:'unknown'};
}
export function setupSupportDesk({node,get:$,language,api,session,admin}){
  const tr=(cn,en)=>language()==='en'?en:cn;
  const page=$('chat-settings'),root=node('details',undefined,'support-desk');
  const heading=node('summary'),form=node('form'),field=node('input'),find=node('button',undefined,'secondary');
  const details=node('div');
  root.id='support-desk';field.id='support-code';field.autocomplete='off';field.maxLength=90;
  find.type='submit';details.setAttribute('role','status');
  form.append(field,find);root.append(heading,form,details);page.prepend(root);
  let epoch=0,request;
  function clear(){
    epoch++;request?.abort();field.value='';details.replaceChildren();find.disabled=false;
  }
  function translate(){
    clear();heading.textContent=tr('按排查编号查问题','Look up a support reference');
    field.placeholder=tr('粘贴 QA 编号，可带时间','Paste QA code with optional time');
    field.setAttribute('aria-label',field.placeholder);find.textContent=tr('查询记录','Look up');
  }
  function button(label,fn){
    const el=node('button',label,'secondary');el.type='button';el.onclick=fn;return el;
  }
  function show(record,active){
    const advice=guidance[record.category];
    const ms=v=>v+' ms';
    const timeline=node('ol');
    const steps=record.steps.map(x=>tr(...stages[x.stage])+' · '+ms(x.duration_ms)+' · '+(x.status==='success'?tr('完成','Completed'):tr('未完成','Incomplete')));
    for(const entry of steps)timeline.append(node('li',entry));
    const db=tr('数据库耗时','Database duration')+' · '+(record.database_ms===null?tr('未提供','Unavailable'):ms(record.database_ms));
    const cached=record.cache==='hit'?tr('预览缓存命中，跳过业务库取数。','Preview cache hit. Business database read skipped.'):
      record.cache==='miss'?tr('预览缓存未命中。','Preview cache miss.'):record.cache==='live'?tr('实时问数','Live query'):tr('缓存情况未知','Cache status unknown');
    const lines=['AgentSQL '+record.version,record.reference+' · '+record.started+' · '+ms(record.duration_ms),...steps,db,cached,tr(...advice)];
    details.replaceChildren(node('strong',lines[1]),timeline,node('small',db+' · '+cached),node('p',tr(...advice)));
    details.append(node('small',tr('仅显示已记录的步骤。缺少记录不能证明未执行。配置检查通过后，仍需由本人确认问数结果。','Only observed steps are listed. Missing events do not prove a query never ran. Recheck with the original user.')));
    const actions=node('div',undefined,'first-options');
    const target=advice[2]&&$(advice[2]);
    if(target&&!target.hidden)actions.append(button(tr('打开对应配置','Open settings'),()=>{if(active()&&!target.hidden)target.click();}));
    const retest=button(tr('重查配置','Recheck configuration'),async()=>{
      if(!active())return;
      const source=$('datasource').value;
      if(!source){recheck.textContent=tr('请先选择自己的数据源。','Select your own source first.');return;}
      const name=$('datasource').selectedOptions[0]?.textContent;
      if(!window.confirm(tr('仅检查你当前选择的数据源，不代表原用户，且不会重发问题。','Check only your currently selected source, not the original user. No resubmission.')+'\n'+name))return;
      retest.disabled=true;snapshot=null;refresh();
      try{
        const c=await api('/agentsql/preflight/'+encodeURIComponent(source),undefined,'GET',request.signal);
        if(!active()||source!==$('datasource').value)return;
        snapshot=configSnapshot(c);refresh();
        const tasks=[];
        if(c.source!=='ok'||c.tables!=='ok')tasks.push(tr('检查个人绑定和可查询表','Check personal binding and tables'));
        if(c.gateway!=='ok')tasks.push(tr('网关状态未确认','Gateway unconfirmed'));
        if(!['configured','key_optional'].includes(c.model))tasks.push(tr('模型未就绪','Model not ready'));
        recheck.textContent=tasks.join(' · ')||tr('配置已确认，未调用模型，待本人验证。','Configuration checked. No inference. User confirmation pending.');
      }catch{if(active())recheck.textContent=tr('暂时无法核实配置。','Configuration unconfirmed.');}
      finally{if(active())retest.disabled=false;}
    });
    const recheck=node('p');
    const preview=node('details'),label=node('summary',tr('预览脱敏支持包','Preview sanitized bundle'));
    let pack,text,snapshot=null;
    const contents=node('pre');
    const refresh=()=>{
      pack=JSON.stringify({...record,configuration:snapshot},null,2);
      const config=snapshot?['管理员当前配置复查（不代表原用户）',...['source','tables','gateway','model'].map((k,i)=>
        ['数据源','授权表','网关','模型'][i]+' · '+(snapshot[k]?'已确认':'未确认'))]:['未执行管理员配置复查'];
      text=[...lines,...config].join('\n');
      contents.textContent=text+'\n\n'+pack;
      preview.open=false;
    };
    refresh();preview.append(label,contents);
    const save=(ext,content)=>{
      if(!active())return;
      const href=URL.createObjectURL(new Blob([content],{type:ext==='json'?'application/json':'text/plain;charset=utf-8'}));
      const link=node('a');link.href=href;link.download=record.reference+'.'+ext;link.click();setTimeout(()=>URL.revokeObjectURL(href),1000);
    };
    preview.append(button(tr('下载说明','Save text'),()=>save('txt',text)),button(tr('下载 JSON','Save JSON'),()=>save('json',pack)));
    actions.append(retest);details.append(actions,recheck,preview);
  }
  field.oninput=()=>{epoch++;request?.abort();details.replaceChildren();find.disabled=false;};
  form.onsubmit=async e=>{
    e.preventDefault();
    const ref=serviceCode(field.value),turn=++epoch,owner=session(),workspace=$('account-workspace').value;
    request?.abort();details.replaceChildren();
    const active=()=>owner&&session()===owner&&turn===epoch&&admin()&&!page.hidden&&root.open&&$('account-workspace').value===workspace;
    if(!active())return;
    if(!ref){details.textContent=tr('请输入 QA- 开头的服务端编号。LOCAL 仅表示本机时间。','Use a QA- reference. LOCAL identifies a local timestamp only.');return;}
    find.disabled=true;request=new AbortController();
    try{
      const data=await api('/agentsql/support/lookup',{reference:ref},'POST',request.signal);
      if(active())show(safeSupport(data,ref),active);
    }catch{if(active())details.textContent=tr('当前工作空间无法核实此编号。请确认权限、保留期限和服务状态。','Reference unavailable. Check access, retention and service health.');}
    finally{if(active())find.disabled=false;}
  };
  root.ontoggle=()=>{if(!root.open)clear();};
  $('account-workspace').addEventListener('change',clear);
  window.addEventListener('pagehide',clear);
  new MutationObserver(()=>{if(page.hidden)clear();}).observe(page,{attributes:true,attributeFilter:['hidden']});
  translate();return {clear,translate};
}
