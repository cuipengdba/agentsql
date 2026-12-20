'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const source=name=>fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/',name),'utf8');
const mod=import('data:text/javascript;base64,'+Buffer.from(source('execution.js')).toString('base64'));
const id='9007199254740993';
const step=(stage,status='success')=>({stage,status,duration_ms:15});
const sample=()=>({record_id:id,status:'success',start_time:'2026-12-20T00:20:00Z',finish_time:'2026-12-20T00:20:01Z',
  duration:1,total_tokens:12,steps:[step('metadata'),step('model'),step('controlled_query'),step('result_check')]});
function node(tag,textContent='',className=''){
  return {tag,textContent,className,isConnected:true,open:false,children:[],
    setAttribute(key,value){this[key]=value;},addEventListener(key,action){this[key]=action;},
    append(...items){this.children.push(...items);},replaceChildren(...items){this.children=items;}};
}
const text=el=>[el.textContent,...el.children.map(text)].join(' ');
async function mount(){
  const {setupExecutionDetails}=await mod;
  const f={lang:'zh-CN',token:'session',workspace:'1',flags:{log:true,sql:true},calls:[],result:async()=>sample()};
  f.details=setupExecutionDetails({node,language:()=>f.lang,workspace:()=>f.workspace,session:()=>f.token,
    flags:()=>f.flags,api:async(path,body,method,signal)=>{f.calls.push({path,body,method,signal});return f.result();}});
  return f;
}
const toggle=async(el,open)=>{el.open=open;await el.toggle();};

test('only exact record IDs, measured durations and consistent stage outcomes are accepted',async()=>{
  const {recordID,executionData}=await mod;
  assert.ok(recordID(id));
  for(const candidate of [Number(id),'009','0','-1','9223372036854775808'])assert.ok(!recordID(candidate));
  assert.ok(executionData(sample(),id));
  assert.ok(executionData({...sample(),status:'failed',steps:[step('metadata'),step('grounding','failed')]},id));
  for(const patch of [{record_id:'123'},{duration:-1},{start_time:'invalid'},{total_tokens:1.2},
    {steps:[]},{steps:[step('missing')]},{steps:[step('model','failed')]},{steps:[step('metadata','failed'),step('metric')]},
    {steps:[{...step('metric'),duration_ms:-1}]}])assert.ok(!executionData({...sample(),...patch},id));
});

test('execution drawer reads once per opening and never caches a reply across collapse',async()=>{
  const f=await mount(),el=f.details.execution(id);
  assert.equal(f.calls.length,0);
  await toggle(el,true);
  assert.equal(f.calls[0].path,'/agentsql/record/'+id+'/execution');
  assert.equal(f.calls[0].method,'GET');assert.equal(f.calls[0].body,undefined);
  assert.match(text(el),/生成查询/);assert.match(text(el),/15 ms/);
  await toggle(el,false);assert.doesNotMatch(text(el),/15 ms/);assert.ok(f.calls[0].signal.aborted);
  f.result=async()=>{throw Object.assign(new Error('secret'),{status:404});};
  await toggle(el,true);
  assert.equal(f.calls.length,2);
  assert.match(text(el),/没有可显示/);assert.doesNotMatch(text(el),/secret|15 ms/);
});

test('only safe failed stage labels are rendered, even if a response contains private fields',async()=>{
  const f=await mount();f.lang='en';
  const el=f.details.execution(id);
  f.result=async()=>({...sample(),status:'failed',steps:[step('metadata'),{...step('model','failed'),error:'private'}],sql:'private'});
  await toggle(el,true);
  assert.match(text(el),/Generate query/);assert.match(text(el),/Failed/);assert.doesNotMatch(text(el),/private/);
});

test('late and out-of-order responses are discarded across navigation and authorization changes',async()=>{
  for(const change of [(f,el)=>{el.isConnected=false;},f=>{f.token='second';},f=>{f.workspace='20';},f=>{f.flags.log=false;},f=>f.details.clear()]){
    const f=await mount(),el=f.details.execution(id);
    let release;
    f.result=()=>new Promise(resolve=>{release=resolve;});
    const started=toggle(el,true);
    change(f,el);release(sample());await started;
    assert.equal(el.children[1].children.length,0);
  }
  const f=await mount();f.flags.log=false;await toggle(f.details.execution(id),true);assert.equal(f.calls.length,0);
});

test('stream error UI references only the persisted ID without replaying a query',()=>{
  const app=source('app.js');
  assert.match(app,/if\(item\.type==='id'&&recordID\(item\.id\)\)/);
  assert.match(app,/if\(qaDisplay\.log\)showFailedExecution\(error\.failedID\)/);
  assert.doesNotMatch(source('execution.js'),/innerHTML|outerHTML|localStorage|sessionStorage|console\.|\/with_data|\.error\b/);
});

const comparison=()=>({record_id:id,audit_id:'9007199254740995',origin:'model',rewritten:true,
  submitted_sql:'SELECT amount FROM sales',gateway_sql:'SELECT amount FROM sales WHERE region = ?'});
test('SQL is loaded only on demand with a matching authorized record and exact audit ID',async()=>{
  const {sqlData}=await mod;
  assert.ok(sqlData(comparison(),id));
  for(const patch of [{record_id:'22'},{audit_id:4},{audit_id:'0'},{origin:'unknown'},{rewritten:'false'},
    {submitted_sql:''},{gateway_sql:null},{gateway_sql:'\n'}])assert.ok(!sqlData({...comparison(),...patch},id));
  const f=await mount();f.result=async()=>({...comparison(),private_sql:'never render this'});
  const el=f.details.sql(id);assert.equal(f.calls.length,0);
  await toggle(el,true);
  assert.equal(f.calls[0].path,'/agentsql/record/'+id+'/execution-sql');
  assert.match(text(el),/模型建议/);assert.match(text(el),/提交网关/);
  assert.match(text(el),/9007199254740995/);assert.doesNotMatch(text(el),/never render/);
  f.details.clear();assert.doesNotMatch(text(el),/SELECT|9007199254740995/);
});

test('SQL close, toggled-off visibility, old replies and access revocation cannot repopulate the drawer',async()=>{
  const f=await mount();f.lang='en';
  let release;
  f.result=()=>new Promise(resolve=>{release=resolve;});
  const el=f.details.sql(id),first=toggle(el,true);
  await toggle(el,false);
  f.result=async()=>{throw Object.assign(new Error('private SQL'),{status:403});};
  await toggle(el,true);release(comparison());await first;
  assert.match(text(el),/No SQL available/);assert.doesNotMatch(text(el),/SELECT|private/);
  f.flags.sql=false;await toggle(el,true);
  assert.equal(f.calls.length,2);assert.equal(el.open,false);
  assert.doesNotMatch(source('app.js'),/node\('pre',record\.sql\)/);
});
