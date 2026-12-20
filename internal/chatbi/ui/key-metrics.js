// This surface is independent of SQL datasource selection, history and model
// prompts. Only an approved alias goes onto the wire. Keep values in this view.
const labels = {
  'zh-CN': {
    title:'授权实时指标', label:'选择指标', read:'读取指标', busy:'读取中…',
    scope:'按当前账号和工作空间单独授权，与下方问数数据源无关。每次读取都由网关重新校验。',
    at:'读取时间', audit:'审计', until:'授权至', stale:'授权已到期。请重新打开新对话。',
    denied:'未取得指标值。请确认授权、数值格式和脱敏规则。',
    retry:'读取失败，请稍后重试。', hint:'时间为发起读取的时间，源数据可能更早写入。'
  },
  en:{
    title:'Authorized live metrics', label:'Choose metric', read:'Read metric', busy:'Reading…',
    scope:'Access is assigned to this account and workspace independently of the question datasource. The gateway checks each read.',
    at:'Read requested', audit:'Audit', until:'Access until', stale:'Access expired. Open a new chat to refresh.',
    denied:'No value returned. Check access, numeric format and masking.',
    retry:'Read failed. Try again later.', hint:'The request time can be later than the last update at the source.'
  }
};
const alias=/^[a-z][a-z0-9_-]{0,47}$/;
const decimal=/^-?(?:0|[1-9][0-9]{0,37})(?:\.[0-9]{1,18})?$/;
const endpoint='/agentsql/key-metrics';

export function setupKeyMetrics({api,get,node,language,session,workspace,visible}) {
  const panel=get('key-metrics'), select=get('key-metric-select'), read=get('key-metric-read');
  const value=get('key-metric-value'), meta=get('key-metric-meta'), message=get('key-metric-message');
  const copy=()=>labels[language()]||labels.en;
  const time=when=>new Date(when).toLocaleString(language()==='en'?'en':'zh-CN',{hour12:false});
  let epoch=0,pending=null,timer=null,scope=null;
  const items=new Map();
  function erase(){
    ++epoch;
    pending?.abort();pending=null;
    clearTimeout(timer);timer=null;
    value.textContent='';meta.textContent='';message.textContent='';
    message.classList.remove('error');
    read.textContent=copy().read;
    read.disabled=true;
    get('key-metric-until').textContent='';
    get('key-metric-result').hidden=true;
  }
  function clear(){
    erase();
    panel.hidden=true;select.replaceChildren();items.clear();scope=null;
  }
  function active(){
    return !!scope&&scope.session===session()&&scope.workspace===workspace()&&visible();
  }
  function expire(){
    const selected=items.get(select.value);
    if(!active()||!selected){clear();return;}
    const remaining=Date.parse(selected.expires_at)-Date.now();
    if(remaining<=0){
      erase();message.textContent=copy().stale;message.classList.add('error');return;
    }
    const ticket=epoch;
    clearTimeout(timer);
    timer=setTimeout(()=>{if(ticket===epoch)expire();},Math.min(remaining,86400000));
    get('key-metric-until').textContent=copy().until+' '+time(selected.expires_at);
    return true;
  }
  function selectMetric(){
    erase();
    if(expire())read.disabled=false;
  }
  async function load(){
    clear();
    if(!visible()||!session()||!workspace())return;
    scope={session:session(),workspace:workspace()};
    const ticket=epoch;
    pending=new AbortController();
    try{
      const list=await api(endpoint,undefined,'GET',pending.signal);
      if(epoch!==ticket)return;
      if(!active()||!Array.isArray(list)||!list.length||list.length>64){clear();return;}
      const text=copy();
      get('key-metric-title').textContent=text.title;
      get('key-metric-scope').textContent=text.scope;
      get('key-metric-label').textContent=text.label;
      for(const item of list){
        if(typeof item?.id!=='string'||!alias.test(item.id)||items.has(item.id)||
           typeof item.name!=='string'||!item.name.trim()||[...item.name].length>80||
           typeof item.expires_at!=='string'||!(Date.parse(item.expires_at)>Date.now()))continue;
        const option=node('option',item.name);option.value=item.id;
        select.append(option);items.set(item.id,item);
      }
      pending=null;
      if(!items.size){clear();return;}
      select.value=items.keys().next().value;
      panel.hidden=false;selectMetric();
    }catch{if(ticket===epoch)clear();}
  }
  async function query(){
    if(read.disabled)return;
    const id=select.value,item=items.get(id);
    erase();
    if(!expire())return;
    const ticket=epoch,text=copy();
    read.textContent=text.busy;
    pending=new AbortController();
    try{
      const result=await api(endpoint+'/'+encodeURIComponent(id)+'/query',{},'POST',pending.signal);
      if(ticket!==epoch)return;
      if(!active()||select.value!==id){clear();return;}
      if(!expire())return;
      if(result?.id!==id||result.name!==item.name||typeof result.value!=='string'||!decimal.test(result.value)||
         typeof result.expires_at!=='string'||Date.parse(result.expires_at)!==Date.parse(item.expires_at)||
         typeof result.read_at!=='string'||!Number.isFinite(Date.parse(result.read_at))||
         !Number.isSafeInteger(result.audit_id)||result.audit_id<=0)throw new Error('metric');
      value.textContent=result.value;
      meta.textContent=text.at+' '+time(result.read_at)+' · '+text.audit+' #'+result.audit_id;
      get('key-metric-hint').textContent=text.hint;
      get('key-metric-result').hidden=false;
    }catch(error){
      if(ticket!==epoch)return;
      if(!active()||[401].includes(error?.status)){clear();return;}
      if(!expire())return;
      message.textContent=[403,404,422].includes(error?.status)?text.denied:text.retry;
      message.classList.add('error');
    }finally{
      if(ticket===epoch){
        pending=null;
        read.textContent=copy().read;
        read.disabled=false;
      }
    }
  }
  select.onchange=selectMetric;
  read.onclick=query;
  clear();
  return {clear,load};
}
