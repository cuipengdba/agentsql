'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const src=fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/key-metrics.js'),'utf8');
const mod=import('data:text/javascript;base64,'+Buffer.from(src).toString('base64'));

const later=()=>{
  let done;
  return {promise:new Promise(resolve=>{done=resolve;}),resolve:result=>done(result)};
};
async function setup(t) {
  const {setupKeyMetrics}=await mod;
  const elements=new Map(),calls=[];
  const node=(_,text='')=>({
    textContent:text,hidden:true,value:'',children:[],classList:{add(){},remove(){}},
    append(child){this.children.push(child);},
    replaceChildren(){this.children=[];this.value='';}
  });
  function get(id){
    if(!elements.has(id))elements.set(id,node());
    return elements.get(id);
  }
  const x={
    actor:'a',workspace:'1',visible:true,lang:'zh-CN',
    aliases:['orders','users'].map((id,i)=>({id,name:i?'用户数':'订单数',expires_at:new Date(Date.now()+60000).toISOString()}))
  };
  x.ok=(i=0)=>({...x.aliases[i],value:i?'2':'9988776655443322.33',audit_id:41,read_at:new Date().toISOString()});
  x.api=async (_,__,method)=>method==='GET'?x.aliases:x.ok();
  const api=(...args)=>{calls.push(args);return x.api(...args);};
  const runtime=setupKeyMetrics({node,get,api,language:()=>x.lang,session:()=>x.actor,workspace:()=>x.workspace,visible:()=>x.visible});
  t.after(runtime.clear);
  return Object.assign(x,runtime,{calls,panel:get('key-metrics'),pick:get('key-metric-select'),read:get('key-metric-read'),
    value:get('key-metric-value'),meta:get('key-metric-meta'),message:get('key-metric-message')});
}

test('explicit reads send only the alias and preserve decimal precision',async t=>{
  const f=await setup(t);
  await f.load();
  assert.equal(f.calls.length,1);
  assert.equal(f.value.textContent,'');
  assert.equal(f.pick.children.length,2);
  assert.equal(f.pick.children[0].textContent,'订单数');
  await f.read.onclick();
  assert.deepEqual(f.calls[1].slice(0,3),['/agentsql/key-metrics/orders/query',{},'POST']);
  assert.equal(f.value.textContent,'9988776655443322.33');
  assert.match(f.meta.textContent,/审计 #41/);
  f.pick.value='users';f.pick.onchange();
  assert.equal(f.meta.textContent,'');
  assert.equal(f.value.textContent,'');
});

test('a late metric list cannot replace a different session',async t=>{
  const f=await setup(t),hold=later();
  f.api=()=>hold.promise;
  const pending=f.load();
  f.actor='b';f.api=async()=>[];
  await f.load();
  assert.equal(f.calls[0][3].aborted,true);
  hold.resolve(f.aliases);await pending;
  assert.equal(f.pick.children.length,0);
  assert.equal(f.panel.hidden,true);
});

test('logout, workspace, visibility, identity and selection changes discard pending values',async t=>{
  for(const change of [f=>f.clear(),f=>{f.actor='b';},f=>{f.workspace='2';},f=>{f.visible=false;},f=>{f.pick.value='users';f.pick.onchange();}]){
    const f=await setup(t),hold=later();
    await f.load();await f.read.onclick();
    f.api=()=>hold.promise;
    const pending=f.read.onclick();
    assert.equal(f.value.textContent,'');
    change(f);
    hold.resolve(f.ok());await pending;
    assert.equal(f.value.textContent,'');
    assert.equal(f.meta.textContent,'');
  }
});

test('a failed or malformed refresh withholds the previous value and raw backend text',async t=>{
  const f=await setup(t);
  const normal=f.api;
  for(const status of [403,404,503,401,0]){
    f.api=normal;await f.load();await f.read.onclick();
    f.api=async()=>{if(!status)return {...f.ok(),id:'unexpected'};throw Object.assign(Error('internal-detail'),{status});};
    await f.read.onclick();
    assert.equal(f.value.textContent,'');
    assert.equal(f.meta.textContent,'');
    assert.doesNotMatch(f.message.textContent,/internal-detail/);
    if(status===401)assert.equal(f.panel.hidden,true);
    else assert.notEqual(f.message.textContent,'');
  }
});

test('an approval expiry erases the value and disables further reads',async t=>{
  const f=await setup(t);
  let now=Date.now();
  t.mock.timers.enable({apis:['Date','setTimeout'],now});
  await f.load();await f.read.onclick();
  assert.notEqual(f.value.textContent,'');
  t.mock.timers.tick(61000);
  assert.equal(f.value.textContent,'');
  assert.equal(f.read.disabled,true);
  assert.match(f.message.textContent,/授权已到期/);
});

test('empty, malformed, expired and inaccessible catalogs stay hidden',async t=>{
  const f=await setup(t);
  for(const data of [[],null,[{...f.aliases[0],id:'*'}],[{...f.aliases[0],expires_at:'2020-01-01T00:00:00Z'}]]){
    f.api=async()=>data;
    await f.load();
    assert.equal(f.panel.hidden,true);
    assert.equal(f.read.disabled,true);
  }
  f.api=async()=>{throw Error('offline');};
  await f.load();
  assert.equal(f.panel.hidden,true);
});
