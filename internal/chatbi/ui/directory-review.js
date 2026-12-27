// The server selects the directory subject. Only an explicit, current review
// for one Q&A account can be submitted. A proof never leaves this closure.
const zh = {
  open:'核对人员关联', intro:'按网关中已有的个人绑定核对。操作影响此账号的所有工作空间，不增加数据权限。',
  enroll:'预览关联', sync:'检查是否应停用', close:'收起', pending:'正在读取网关目录…',
  apply:'确认关联此人', disable:'确认停用此账号', saving:'正在复核并提交…', linked:'当前绑定已核对，无需变更。',
  active:'目录中仍为在职状态，无需停用。', local_disabled:'此账号已停用。同步不会重新启用。',
  unlinked:'尚未关联。请先在网关配置个人绑定并预览关联。',
  review:'需人工核对。请检查人员和数据源绑定后再试。',
  duplicate_name:'存在同名人员，请人工核对身份。', ambiguous_owner:'这名员工已对应其他问数账号，请人工核对。',
  source_unavailable:'目录暂时不可用，未变更权限。请检查网关与连接配置。',
  subject_mismatch:'各数据源返回的人员不一致，请先核实绑定。',
  status_changed:'各数据源返回的人员状态不同，请先核实。', sources_changed:'个人绑定已变化，请重新预览关联。',
  active_person_required:'关联前请核实员工在目录中处于启用状态。',
  invalid_sources:'个人绑定配置有误，请检查数据源。', local_state:'请核实本地账号状态。',
  willLink:'确认后将使用此员工的网关身份复核访问，当前会话需要重新登录。',
  willDisable:'全部已关联数据源均确认停用。确认后此账号将无法登录，已有登录也会失效。',
  expired:'核对结果已过期或人员信息有变化，请重新预览。', failed:'无法完成核对，请检查问数服务的 HTTPS 网关配置与管理员权限。',
  uncertain:'未收到提交回执。请刷新用户列表并重新核对状态，不要直接重复提交。',
  time:'请在此时间前确认', ref:'人员指纹', source:'工作空间 / 数据源', id:'问数账号 ID',
  enrolled:'已关联，操作已记录。', disabled:'已停用，操作已记录。',
};
const en = {
  open:'Review identity', intro:'Check existing personal gateway bindings across all workspaces. This does not grant data access.',
  enroll:'Preview link',sync:'Check suspension',close:'Close',pending:'Reading the gateway directory…',
  apply:'Confirm identity link',disable:'Suspend this account',saving:'Rechecking and saving…',linked:'The current link is up to date.',
  active:'The directory still lists this person as active.',local_disabled:'Already suspended. Sync will not reactivate this account.',
  unlinked:'No linked identity. Set up personal gateway bindings and preview the link first.',
  review:'Manual review needed. Check the identity and source bindings.',
  duplicate_name:'Several accounts share this name. Verify their identities manually.',
  ambiguous_owner:'Another Q&A account already uses this identity.',
  source_unavailable:'Directory unavailable. Check the gateway and connection settings.',
  subject_mismatch:'Sources identify different people. Check the bindings.',
  status_changed:'Sources returned different account states.',sources_changed:'Personal bindings changed. Preview the link again.',
  active_person_required:'Verify that the employee is active in the directory.',
  invalid_sources:'Check the personal source bindings.',local_state:'Check the local account status.',
  willLink:'The gateway will check access for this person. Existing sessions will need to sign in again.',
  willDisable:'All linked sources confirm suspension. The account will lose sign-in access and existing sessions will end.',
  expired:'Review expired or the account changed. Preview again.',failed:'Check the HTTPS gateway and your administrator access.',
  uncertain:'No receipt received. Refresh users and review the account state before retrying.',
  time:'Confirm before',ref:'Identity reference',source:'Workspace / source',id:'Q&A account ID',
  enrolled:'Identity linked and recorded.',disabled:'Account suspended and recorded.',
};

export function addDirectoryReview({article,actions,user,node,api,lang,active,refresh,receipt}){
  const id=String(user.id);
  if(user.isAdmin||id==='1'||user.origin!==0||user.status!==1||!/^[1-9][0-9]*$/.test(id))return;
  const t=lang==='en'?en:zh;
  const button=(label,fn)=>{const b=node('button',label);b.type='button';b.onclick=fn;return b;};
  let panel,epoch=0,writing=false;
  const close=()=>{if(writing)return;epoch++;panel?.remove();panel=null;open.setAttribute('aria-expanded','false');};
  const open=button(t.open,()=>{
    if(panel){close();return;}
    panel=node('section',undefined,'directory-review');
    open.setAttribute('aria-expanded','true');
    const controls=node('div',undefined,'directory-buttons');
    const result=node('div');
    result.setAttribute('aria-live','polite');
    const show=text=>result.replaceChildren(node('p',text));
    const current=n=>active()&&panel&&epoch===n;
    const path=mode=>'/agentsql/directory/'+id+'/'+mode+'/';
    async function inspect(mode){
      if(!active()||writing)return;
      const n=++epoch;
      show(t.pending);
      try{
        const plan=await api(path(mode)+'preview',{});
        if(!current(n))return;
        const row=plan.user;
        if(String(row?.user_id)!==id||plan.mode!==mode||plan.applied!==false){show(t.failed);return;}
        const link=mode==='enroll';
        if(row.action!==(link?'enroll':'disable')){
          const key=row.action==='review'?row.reason:row.action;
          show(Object.hasOwn(t,key)?t[key]:t.review);return;
        }
        if(!plan.review||!row.subject_ref||!row.sources?.length||!Number.isSafeInteger(plan.expires_at)){show(t.review);return;}
        const expires=plan.expires_at*1000;
        if(Date.now()>=expires){show(t.expired);return;}
        const confirm=button(link?t.apply:t.disable,async()=>{
          if(!current(n)||writing)return;
          if(Date.now()>=expires){epoch++;show(t.expired);return;}
          writing=true;
          for(const item of [open,preview,sync,cancel,confirm])item.disabled=true;
          show(t.saving);
          const attempt=++epoch;
          try{
            const saved=await api(path(mode)+'apply',{review:plan.review});
            if(!current(attempt))return;
            if(!saved.applied||saved.mode!==mode||String(saved.user?.user_id)!==id||saved.user.action!==row.action){
              show(t.uncertain);return;
            }
            const message=t.id+' '+id+' · '+(link?t.enrolled:t.disabled);
            show(message);await refresh();receipt(message);
          }catch(error){
            if(current(attempt))show(error.status===409?t.expired:t.uncertain);
          }finally{
            writing=false;for(const item of [open,preview,sync,cancel])item.disabled=false;
          }
        });
        show(link?t.willLink:t.willDisable);
        result.append(node('p',t.ref+' · '+row.subject_ref),node('p',t.source+' · '+
          row.sources.map(s=>s.workspace_id+' / '+s.datasource_id).join(', ')),
          node('p',t.time+' '+new Date(expires).toLocaleTimeString(lang)),confirm);
      }catch{if(current(n))show(t.failed);}
    }
    const preview=button(t.enroll,()=>inspect('enroll'));
    const sync=button(t.sync,()=>inspect('sync'));
    const cancel=button(t.close,close);
    controls.append(preview,sync,cancel);
    panel.append(node('h3',t.open+' · '+user.account+' · '+t.id+' '+id),node('p',t.intro),controls,result);
    article.append(panel);
  });
  open.setAttribute('aria-expanded','false');actions.append(open);
}
