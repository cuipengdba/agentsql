const tr=(zh,en)=>document.documentElement.lang==='en'?en:zh;
const boardID=id=>typeof id==='string'&&/^[a-f0-9]{32}$/.test(id);
const revision=n=>Number.isSafeInteger(n)&&n>0;
const actorID=id=>(typeof id==='string'||Number.isSafeInteger(id))&&/^[1-9][0-9]{0,18}$/.test(String(id))?String(id):'';
const statuses=['none','pending','published','rejected','withdrawn','offline'];
const actions=['submit','approve','reject','withdraw','offline'];
const label=key=>({
  none:tr('未申请','Not submitted'),pending:tr('待审批','Pending'),published:tr('已上线','Published'),
  rejected:tr('已驳回','Rejected'),withdrawn:tr('已撤回','Withdrawn'),offline:tr('已下架','Offline'),
  submit:tr('申请上线','Request publication'),approve:tr('批准上线','Approve and publish'),
  reject:tr('驳回','Reject'),withdraw:tr('撤回','Withdraw')
})[key];
const command=action=>action==='offline'?tr('下架','Take offline'):label(action);
const stamp=value=>Number.isFinite(Date.parse(value))?new Date(value).toLocaleString(document.documentElement.lang):'—';

export function reviewReason(text){
  if(typeof text!=='string')return '';
  const value=text.trim();
  return [...value].length<=200&&!/[\p{Cc}\p{Cf}]/u.test(value)?value:'';
}
export function publicationActions(item,user,isAdmin,owner,linked){
  if(!item||!statuses.includes(item.status)||!actorID(user))return [];
  if(item.status==='none'){
    return owner&&linked?['submit']:[];
  }
  if(!actorID(item.owner_id)||!revision(item.revision))return [];
  if(owner){
    if(actorID(item.owner_id)!==actorID(user))return [];
    if(['pending','published'].includes(item.status))return ['withdraw'];
    return linked?['submit']:[];
  }
  if(isAdmin!==true||actorID(item.owner_id)===actorID(user))return [];
  if(item.status==='pending')return ['approve','reject'];
  return item.status==='published'?['offline']:[];
}

export function setupScreenPublication({api,node,toolbar,anchor,active,selected,openShared,closeSharing,status}){
  const nav=node('div',undefined,'screen-pub-nav');
  const panel=node('section');panel.id='screen-publication';panel.hidden=true;
  anchor.before(nav);anchor.after(panel);
  let actor='',admin=false,epoch=0,request,mode='';
  const button=(text,click,id)=>{
    const el=node('button',text);
    el.type='button';el.onclick=click;
    if(id)el.id=id;
    return el;
  };
  const mine=button('',()=>open('mine'),'screen-publication-open');
  const menu=button('',()=>open('menu'),'screen-menu-open');
  const review=button('',()=>open('review'),'screen-reviews-open');
  toolbar.append(mine);nav.append(menu,review);
  const tabs={mine,menu,review};
  function expanded(){
    for(const [name,button] of Object.entries(tabs)){
      button.setAttribute('aria-controls',panel.id);
      button.setAttribute('aria-expanded',String(mode===name));
    }
  }
  function clear(){
    ++epoch;request?.abort();request=null;mode='';
    panel.inert=false;panel.hidden=true;panel.replaceChildren();expanded();
  }
  function language(){
    clear();
    mine.textContent=tr('上线管理','Publication');
    menu.textContent=tr('已上线大屏','Published screens');
    review.textContent=tr('上线审批','Publication reviews');
    review.hidden=!admin;menu.hidden=!actor;mine.hidden=!actor;
  }
  function setActor(user){
    actor=actorID(user?.id);
    admin=Boolean(actor)&&user?.isAdmin===true;
    language();
  }
  function fail(error){
    clear();
    status(error?.status===409?tr('版本已变化。请重新打开大屏并核对申请和链接。','Revision changed. Reopen the screen and check the request and link.'):
      tr('无法完成操作。请检查当前权限、链接有效期和大屏版本。','Unable to complete this action. Check access, link expiry and screen revision.'),true);
  }
  function history(item){
    const details=node('details');
    const events=Array.isArray(item.events)?item.events.slice(-32).reverse():[];
    details.append(node('summary',tr('最近操作','Recent activity')+' · '+events.length));
    for(const event of events){
      if(!actions.includes(event?.action)||!actorID(event.actor_id))continue;
      const row=node('div',undefined,'screen-pub-event');
      row.append(node('strong',command(event.action)+' · #'+actorID(event.actor_id)),
        node('small',stamp(event.time)),node('p',event.reason));
      details.append(row);
    }
    return details;
  }
  function matches(link,board){
    return link?.active===true&&revision(link.revision)&&link.dashboard_revision===board.revision&&
      Array.isArray(link.viewers)&&link.viewers.length>0&&Date.parse(link.expires_at)>Date.now();
  }
  function render(item,ctx,board,link){
    const owner=ctx.mode==='mine';
    if(!boardID(item?.dashboard_id)||!statuses.includes(item.status)||
      (owner&&board.id!==item.dashboard_id)||(!owner&&item.status==='none')||
      (item.status!=='none'&&(!revision(item.revision)||!actorID(item.owner_id))))throw Error('publication');
    const linked=owner&&matches(link,board);
    const row=node('article',undefined,'screen-pub-row');
    const heading=node('div',undefined,'screen-pub-heading');
    const title=node('strong',owner?board.name:item.name);
    heading.append(title,node('span',label(item.status),'screen-pub-badge'));
    row.append(heading);
    if(item.status!=='none'){
      row.append(node('small',tr('申请人','Owner')+' #'+actorID(item.owner_id)+' · '+tr('申请版本','Submitted revision')+
        ' '+item.dashboard_revision+' · '+tr('链接到期','Expires')+' '+stamp(item.expires_at)),
        node('p',item.reason),history(item));
    }
    if(owner){
      if(linked)row.append(node('p',tr('当前保存版本','Current saved revision')+' '+board.revision+' · '+
        tr('收件人','Recipients')+' '+link.viewers.length+' · '+tr('到期','Expires')+' '+stamp(link.expires_at)));
      else row.append(node('p',tr('请先为已保存的大屏创建有效的实名链接。','Create an active private link for the saved screen first.')));
      if(['pending','published'].includes(item.status)&&(!linked||item.link_revision!==link.revision||item.dashboard_revision!==board.revision))
        row.append(node('p',tr('原链接已到期或版本有变化。请先撤回，再用新链接申请。','The original link expired or changed. Withdraw before submitting a new link.'),'error'));
    }else if(actorID(item.owner_id)===actor){
      row.append(node('p',tr('不可审批自己的申请，请其他管理员处理。','Another administrator must review your request.')));
    }
    const allowed=publicationActions(item,actor,admin,owner,linked);
    if(allowed.length){
      const input=node('input');
      input.type='text';input.maxLength=400;input.autocomplete='off';input.required=true;
      const prompt=node('label',tr('操作理由（1–200 字）','Reason (1–200 characters)'));
      prompt.append(input);
      const feedback=node('p');feedback.setAttribute('role','status');
      const controls=node('div',undefined,'screen-pub-nav');
      for(const action of allowed){
        const go=button(command(action),async()=>{
          if(!ctx.valid()||panel.inert)return;
          const reason=reviewReason(input.value);
          if(!reason){
            feedback.textContent=tr('请填写 1–200 字理由，不能含控制字符和格式字符。','Use 1–200 characters without control or formatting characters.');
            input.focus();return;
          }
          if(action==='submit'&&!matches(link,board)){fail();return;}
          if((action==='withdraw'||action==='offline')&&item.status==='published'&&
            !window.confirm(tr('下架会同时撤销本次上线使用的同一版本实名链接，确认继续？','Taking this offline also revokes the matching private link. Continue?')))return;
          const payload={action,revision:item.revision,reason};
          if(owner){
            payload.dashboard_revision=action==='submit'?board.revision:item.dashboard_revision;
            payload.link_revision=action==='submit'?link.revision:item.link_revision;
          }
          panel.inert=true;
          status(tr('正在提交…','Submitting…'));
          try{
            await api(owner?ctx.path:'/agentsql/screen-reviews/'+item.dashboard_id,payload,'POST',ctx.signal);
            if(ctx.valid())await open(ctx.mode,true);
          }catch(error){if(ctx.valid())fail(error);}
        });
        if(action==='submit'||action==='approve')go.className='primary';
        if(action==='withdraw'||action==='offline')go.className='danger';
        controls.append(go);
      }
      row.append(prompt,controls,feedback);
    }
    panel.append(row);
  }
  async function open(next,refresh=false){
    if(!active()||!actor||(next==='review'&&!admin))return;
    if(!refresh&&mode===next){clear();status('');return;}
    closeSharing();
    const board=selected();
    if(next==='mine'&&(!boardID(board?.id)||!revision(board.revision))){
      status(tr('请先保存大屏。','Save the screen first.'),true);return;
    }
    const root=next==='mine'?'/agentsql/dashboards/'+board.id:'';
    mode=next;panel.hidden=false;expanded();
    request=new AbortController();
    const gen=epoch;
    const ctx={mode,path:root+'/publication',signal:request.signal,
      valid:()=>active()&&gen===epoch&&(next!=='mine'||selected()===board)};
    const header=node('div',undefined,'screen-pub-heading');
    header.append(node('strong',tabs[mode].textContent),
      button(tr('关闭','Close'),()=>{clear();status('');}));
    panel.append(header,node('p',next==='menu'?
      tr('仅展示发给你的有效大屏，打开时按当前权限查询。','Only live screens shared with you appear here. Opening rechecks current access.'):
      tr('批准后仅实名链接的收件人可见。撤回待审申请保留链接，下架会撤销本次上线使用的同一版本链接。','Approval keeps the existing private audience. Withdrawing a pending request keeps its link. Taking a published screen offline revokes its matching link.')));
    status(tr('正在读取…','Loading…'));
    try{
      if(next==='mine'){
        const [item,link]=await Promise.all([ctx.path,root+'/link'].map(path=>api(path,undefined,'GET',ctx.signal)));
        if(!ctx.valid())return;
        render(item,ctx,board,link);
      }else{
        const items=await api('/agentsql/'+(next==='menu'?'screen-menu':'screen-reviews'),undefined,'GET',ctx.signal);
        if(!ctx.valid())return;
        if(!Array.isArray(items))throw Error('list');
        if(!items.length)panel.append(node('p',next==='menu'?tr('暂时没有可访问的大屏。','No published screens available.'):tr('暂无申请记录。','No requests.')));
        for(const item of items){
          if(next==='review'){render(item,ctx);continue;}
          if(!boardID(item?.dashboard_id)||typeof item.name!=='string')throw Error('menu');
          const row=node('div',undefined,'screen-pub-heading');
          row.append(button(item.name,()=>{if(ctx.valid())void openShared(item.dashboard_id,'menu');}),
            node('small',tr('到期','Expires')+' '+stamp(item.expires_at)));
          panel.append(row);
        }
      }
      panel.scrollIntoView?.({block:'nearest'});
      status(refresh?tr('操作已提交，已读取最新状态。','Submitted. Showing current status.'):'');
    }catch(error){if(ctx.valid())fail(error);}
  }
  language();
  return {clear,language,setActor};
}
