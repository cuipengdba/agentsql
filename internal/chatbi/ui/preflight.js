// All support text comes from this fixed vocabulary. Do not display server
// errors, names, credentials or model responses here.
export function setupPreflight({get,node,api,session,admin,language,resetGuide}) {
  const tr=(cn,en)=>language()==='en'?en:cn;
  const checks=get('readiness'),issue=get('ask-support');
  let ticket=0,request;
  function clear(){
    resetGuide?.();
    ++ticket;
    request?.abort();
    checks.hidden=issue.hidden=true;
    checks.replaceChildren();
    issue.replaceChildren();
  }
  function button(cn,en,action){
    const b=node('button',tr(cn,en),'secondary');
    b.type='button';b.onclick=action;
    return b;
  }
  function failure(error,code,ref){
    const id=String(ref||error.reference||error.failedID||'');
    const detail=node('details');
    detail.append(node('summary',tr('失败详情与排查编号','Failure details and reference')));
    const phases={
      askDenied:['访问控制 · 请管理员核对当前账号的数据范围。','Access · Review grants with your administrator.'],
      askApproval:['审批 · 请在网关核对审批状态，暂勿重复提交。','Approval · Check the gateway queue before retrying.'],
      askTimeout:['依赖超时 · 先检查历史记录确认是否已完成。','Timeout · Check history for completion before trying again.'],
      askModelFailed:['模型 · 在模型配置中检查默认模型、密钥和连接。','Model · Check default model, credentials and connectivity.'],
      askGatewayFailed:['受控查询 · 检查网关、授权和审计状态。','Controlled query · Check gateway, grants and auditing.'],
      askUnavailable:['服务 · 检查存储及依赖服务的可用性。','Service · Check storage and dependencies.'],
      askReload:['读取结果 · 请先刷新历史。','Readback · Refresh history first.'],
      askMissing:['资源 · 重新选择可用数据源。','Resource · Select an available source.'],
      askChanged:['会话 · 刷新历史并确认对话状态。','Conversation · Refresh history and check the conversation.']
    };
    if(admin())detail.append(node('p',tr(...(Object.hasOwn(phases,code)?phases[code]:
      ['阶段暂时无法确认，请按编号和时间核对问数服务日志。','Stage unknown. Review Q&A service logs using the time and reference.']))));
    const time=new Date().toISOString();
    const text=(/^[1-9]\d{0,18}$/.test(id)?'QA-'+id:'LOCAL-'+Date.now())+' · '+time;
    const field=node('input');
    field.value=text;field.readOnly=true;
    field.setAttribute('aria-label',tr('排查编号','Support reference'));
    const copy=button('复制排查编号','Copy reference',async()=>{
      try{await navigator.clipboard.writeText(text);copy.textContent=tr('已复制','Copied');}
      catch{field.select();copy.textContent=tr('请手动复制','Copy selection');}
    });
    detail.append(node('p',tr('将编号和时间发给管理员。LOCAL 只标记本机时间。','Share this code and time with support. LOCAL only identifies the local time.')),field,copy);
    issue.replaceChildren(detail);issue.hidden=false;
  }
  async function run(files){
    request?.abort();
    const seq=++ticket,token=session(),source=get('datasource').value;
    checks.hidden=false;
    if(!files&&!source){
      checks.replaceChildren(node('p',tr('请先选择数据源，或请管理员检查文件配置。','Select a source or ask an administrator to check file setup.')));
      return;
    }
    checks.replaceChildren(node('p',tr('正在读取配置和授权元数据…','Reading configuration and authorized metadata…')));
    request=new AbortController();
    const active=()=>ticket===seq&&session()===token&&source===get('datasource').value;
    try{
      const data=await api('/agentsql/preflight/'+(files?'files':encodeURIComponent(source)),undefined,'GET',request.signal);
      if(!active())return;
      const modes={personal:['个人 Excel · 本地统计','Personal Excel · Local statistics'],managed:['托管 PostgreSQL','Managed PostgreSQL'],database:['数据库连接','Database connection'],none:['文件模式未初始化','File setup required']};
      const labels={login:['登录','Sign-in'],workspace:['工作空间','Workspace'],source:['数据源绑定','Source binding'],gateway:['网关','Gateway'],tables:['可用表','Visible tables'],managed:['托管写入服务','File provisioner'],model:['默认模型','Default model']};
      const words={
        ok:['可用','Available'],skip:['不适用','Not applicable'],unknown:['暂时无法确认','Unconfirmed'],
        setup:['请在数据源页初始化文件模式','Initialize file mode in Data sources'],
        offline:['未就绪，请管理员检查服务','Not ready. Check service health'],
        unbound:['未确认绑定，请检查当前账号和数据源','Binding unavailable. Check account and source'],
        denied:['访问被拒绝，请核对授权','Access denied. Review grants'],
        empty:['当前未发现可用表，请检查导入和表列授权','No visible tables. Check import and grants'],
        missing:['没有可用配置，请联系管理员','Configuration missing. Contact your administrator'],
        configured:['已配置，未测试推理','Configured. Inference not tested'],
        key_optional:['未保存密钥，免密服务可忽略','No saved key. Optional for keyless services']
      };
      const list=node('dl');
      for(const [key,label] of Object.entries(labels)){
        const state=data[key];
        list.append(node('dt',tr(...label)),node('dd',tr(...(Object.hasOwn(words,state)?words[state]:words.unknown)),
          ['ok','skip','configured'].includes(state)?'':'check-note'));
      }
      checks.replaceChildren(node('strong',tr(...(Object.hasOwn(modes,data.mode)?modes[data.mode]:words.unknown))),list,
        node('small',tr('仅检查配置和元数据，不执行用户 SQL，不调用模型。实际访问以每次查询为准。','Metadata only. No user SQL or inference. Each query is authorized separately.')),
        button('收起','Close',()=>{checks.hidden=true;}));
    }catch(e){
      if(active())checks.replaceChildren(node('p',tr('检查未完成，请稍后再试。','Check incomplete. Try again later.')));
    }
  }
  get('check-ready-source').onclick=()=>run(false);
  get('check-files').onclick=()=>run(true);
  return {clear,failure};
}
