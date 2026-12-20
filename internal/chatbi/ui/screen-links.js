import {linkQR} from './screen-qr.js';

const boardID=value=>typeof value==='string'&&/^[a-f0-9]{32}$/.test(value);
export const screenLinkID=value=>typeof value==='string'&&/^[a-f0-9]{64}$/.test(value);
const integer=value=>Number.isSafeInteger(value)&&value>=0;
const tr=(zh,en)=>document.documentElement.lang==='en'?en:zh;

export function screenURL(base,id){
  const url=new URL(base);
  if(!screenLinkID(id)||!['https:','http:'].includes(url.protocol)||url.username||url.password)throw Error('address');
  url.hash='';url.search='';
  url.searchParams.set('screen_link',id);
  return url.href;
}

export function audience(text,hours){
  const viewers=text.split(/[,，]/).map(value=>value.trim());
  if(!/^[1-9]\d{0,2}$/.test(hours)||Number(hours)>168||
     viewers.length>8||new Set(viewers).size!==viewers.length||
     viewers.some(value=>!/^[1-9]\d{0,18}$/.test(value)||BigInt(value)>9223372036854775807n))return null;
  return {viewers,ttl_hours:Number(hours)};
}

export function setupScreenLinks({api,node,toolbar,active,selected,closeSharing,status}){
  const toggle=node('button');toggle.type='button';toggle.id='screen-link-open';
  const panel=node('section');panel.id='screen-link-panel';panel.hidden=true;
  toolbar.append(toggle);toolbar.after(panel);
  let generation=0,request,expiry;
  function clear(){
    ++generation;request?.abort();request=null;
    clearTimeout(expiry);panel.hidden=true;panel.inert=false;panel.replaceChildren();
  }
  function language(){
    clear();
    toggle.textContent=tr('实名链接与二维码','Private link and QR');
  }
  function button(title,click){
    const el=node('button',title);
    el.type='button';el.onclick=click;
    return el;
  }
  function showError(message){
    clear();status(message,true);
  }
  async function open(){
    const board=selected();
    if(!active()||!boardID(board?.id)||!integer(board.revision)||!board.revision){
      status(tr('请先保存大屏。','Save the screen first.'),true);return;
    }
    if(!panel.hidden){clear();return;}
    closeSharing();
    const id=board.id,revision=board.revision,epoch=generation;
    const valid=()=>generation===epoch&&active()&&selected()?.id===id&&selected().revision===revision;
    const endpoint='/agentsql/dashboards/'+id+'/link';
    panel.hidden=false;
    status(tr('正在核验已保存的大屏…','Checking saved screen…'));
    request=new AbortController();
    try{
      const state=await api(endpoint,undefined,'GET',request.signal);
      if(!valid())return;
      if(!integer(state?.revision)||typeof state.active!=='boolean')throw Error('link');
      if(state.active&&(!screenLinkID(state.link_id)||!state.link_id.startsWith(id)||state.dashboard_revision!==revision||
        !Array.isArray(state.viewers)||!audience(state.viewers.join(','),'1')||
        !Number.isFinite(Date.parse(state.expires_at))||Date.parse(state.expires_at)<=Date.now()))throw Error('link');
      status('');
      render(state,{id,revision,valid,endpoint});
    }catch{
      if(valid())showError(tr('暂时无法读取链接。请核对保存版本和权限后重试。','Link unavailable. Check saved revision and access.'));
    }
  }

  function render(state,{id,revision,valid,endpoint}){
    const viewers=node('input');viewers.type='text';viewers.maxLength=176;
    viewers.value=state.active?state.viewers.join(', '):'';
    viewers.id='screen-link-viewers';viewers.placeholder='20, 31';
    const ttl=node('input');ttl.id='screen-link-hours';ttl.type='number';ttl.min=1;ttl.max=168;ttl.step=1;ttl.value='24';
    // These controls are inside the dashboard editor. Enter cannot submit and republish its saved layout.
    for(const field of [viewers,ttl])field.onkeydown=event=>{
      if(event.key==='Enter'&&!event.isComposing)event.preventDefault();
    };
    const label=(title,el)=>{const wrap=node('label',title);wrap.append(el);return wrap;};
    const inputs=node('div',undefined,'screen-link-inputs');
    inputs.append(label(tr('收件人成员 ID（1–8 位成员，逗号分隔）','Recipient IDs (1–8 members, comma-separated)'),viewers),
      label(tr('有效期（1–168 小时）','Valid for 1–168 hours'),ttl));
    const notice=node('p','');notice.setAttribute('role','status');
    panel.append(node('strong',tr('仅针对已保存版本','Saved revision only')+' · v'+revision),
      node('p',tr('收件人须登录，每次按本人的当前权限读取。仅支持 PostgreSQL 单表直接选取 2–8 个字段，最多 100 行，不含过滤和聚合。','Recipients must sign in. Every read uses their current access. PostgreSQL single-table projections only, 2–8 fields, up to 100 rows, no filters or aggregates.')),
      node('p',tr('二维码在本机生成。换发或撤销会使旧链接失效，独立的成员共享授权仍需单独管理。','The QR is generated on this device. Rotation or revocation invalidates the previous link. Manage separate member shares independently.')));
    if(state.active){
      const output=node('div',undefined,'screen-link-output');
      const url=screenURL(location.href,state.link_id);
      const link=node('a',url);link.href=url;link.rel='noopener noreferrer';link.target='_blank';
      const qr=linkQR(node,url,tr('实名大屏链接二维码','Private screen link QR code'));
      if(qr)output.append(qr);
      const info=node('div');
      const copy=button(tr('复制链接','Copy link'),async()=>{
        if(!valid())return;
        try{
          await navigator.clipboard.writeText(url);
          if(valid())notice.textContent=tr('已复制。','Copied.');
        }catch{if(valid())notice.textContent=tr('请手动复制上方链接。','Copy the link above manually.');}
      });
      info.append(node('strong',tr('到期时间 ','Expires ')+new Date(state.expires_at).toLocaleString(document.documentElement.lang)),
        link,copy);
      if(!qr)info.append(node('p',tr('二维码不可用，请复制链接。','QR unavailable. Copy the link instead.')));
      output.append(info);panel.append(output);
      expiry=setTimeout(()=>{if(valid())showError(tr('链接已到期，请重新读取。','Link expired. Reload to check.'));},Math.max(1,Date.parse(state.expires_at)-Date.now()));
    }
    const actions=node('div',undefined,'screen-link-actions');
    const apply=button(state.active?tr('换发链接','Rotate link'):tr('创建链接','Create link'),()=>void write(false));
    apply.className='primary';
    actions.append(apply);
    if(state.active)actions.append(button(tr('撤销链接','Revoke link'),()=>void write(true)));
    actions.append(button(tr('关闭','Close'),clear));
    panel.append(inputs,actions,notice);
    let busy=false;
    async function write(remove){
      if(!valid()||busy)return;
      const grant=audience(viewers.value,ttl.value);
      if(!remove&&!grant){
        notice.textContent=tr('请填写不重复的成员 ID 和有效小时数。','Check distinct member IDs and whole hours.');return;
      }
      if(state.active&&!window.confirm(tr('原链接将立即失效，确认继续？','The current link will stop working. Continue?')))return;
      busy=true;panel.inert=true;
      request=new AbortController();
      try{
        if(remove)await api(endpoint+'?revision='+state.revision,undefined,'DELETE',request.signal);
        else await api(endpoint,{...grant,dashboard_revision:revision,revision:state.revision},'POST',request.signal);
        if(!valid())return;
        clear();panel.inert=false;
        if(remove)status(tr('链接已撤销。','Link revoked.'));
        else await open();
      }catch(error){
        if(valid())showError(error.status===409?tr('版本发生变化，请重新打开大屏后操作。','Revision changed. Reopen the screen.'):
          [403,404,422].includes(error.status)?tr('请检查收件人授权和大屏是否符合分享条件。','Check recipients and screen eligibility.'):
          tr('结果未知，请重新读取链接后确认。','Result unknown. Reload to confirm.'));
      }finally{if(valid()){panel.inert=false;busy=false;}}
    }
  }
  toggle.onclick=open;
  language();
  return {clear,language};
}
