const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const app=fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/app.js'),'utf8');
const start=app.indexOf('let accessEpoch=');
const end=app.indexOf('async function showDashboards()',start);
assert.ok(start>0&&end>start);
function fixture(){
  const nodes=new Map();
  function $(id){
    if(!nodes.has(id))nodes.set(id,{
      classList:{add(){},remove(){}},
      append(){},replaceChildren(){},remove(){},
    });
    return nodes.get(id);
  }
  const requests=[];
  const noop=()=>{};
  const hide={hide:noop};
  const ctx=vm.createContext({$,node:()=>({}),t:v=>v,sourceEpoch:0,sourceRelationEpoch:0,
    isAdmin:false,sourceVisible:true,semanticVisible:false,token:'viewer',sourceList:[],
    selectedSource:null,controller:null,api:path=>new Promise(resolve=>requests.push({path,resolve})),
    sourceStatus:noop,document:{createElement:noop},renderSourceList:noop,copy:{'zh-CN':{},en:{}},
    hideUsers:noop,hideVariables:noop,hideModels:noop,closeMenu:noop,dashboard:hide,assistants:hide,chatSettings:hide});
  vm.runInContext(app.slice(start,end),ctx);
  return {ctx,$,requests};
}

test('opening a table does not disable the independent access check',async()=>{
  const {ctx,$,requests}=fixture();
  ctx.sourceList=[{id:'1'},{id:'2'}];
  ctx.selectedSource=ctx.sourceList[0];
  ctx.renderAccessCheck();
  ++ctx.sourceEpoch;
  const first=$('check-access').onclick();
  assert.equal(requests[0].path,'/agentsql/access-status/1');
  ctx.selectedSource=ctx.sourceList[1];
  ctx.renderAccessCheck();
  const second=$('check-access').onclick();
  assert.equal(requests[1].path,'/agentsql/access-status/2');
  requests[1].resolve({state:'denied'});await second;
  requests[0].resolve({state:'ready'});await first;
  assert.equal($('check-state').textContent,'readyDenied');
  assert.equal($('check-access').disabled,false);
});

test('an old source response cannot replace the current list or repopulate it after logout',async()=>{
  const {ctx,requests}=fixture();
  const a=ctx.showSources(),b=ctx.showSources();
  requests[1].resolve([{id:'2'}]);await b;
  requests[0].resolve([{id:'1'}]);await a;
  assert.equal(ctx.sourceList[0].id,'2');
  const c=ctx.showSources();
  ctx.token='';
  requests[2].resolve([{id:'3'}]);await c;
  assert.equal(ctx.sourceList.length,0);
});


test('preview age is displayed only for bounded audited cache evidence',()=>{
  const start=app.indexOf('function previewFreshness(');
  const end=app.indexOf('function renderPreview(',start);
  assert.ok(start>0&&end>start);
  const label=vm.runInNewContext(app.slice(start,end)+';previewFreshness');
  const info={state:'hit',age_ms:121,ttl_seconds:8,stored_at:'2026-12-01T08:15:05.11223344Z'};
  const record={audit_id:4,preview_cache:info};
  assert.match(label(record,'zh-CN'),/复用预览.*08:15:05 UTC.*121 毫秒.*8 秒/);
  assert.match(label({...record,preview_cache:{...info,state:'miss',age_ms:0}},'en'),/Fresh preview.*0 ms.*8 s/);
  for(const data of [{},{...record,audit_id:0},{...record,audit_id:NaN}]){
    assert.equal(label(data,'en'),'');
  }
  for(const bad of [{age_ms:8000},{age_ms:-1},{ttl_seconds:61},{ttl_seconds:0},{state:'unknown'},{stored_at:'invalid'}]){
    assert.equal(label({...record,preview_cache:{...info,...bad}},'zh-CN'),'');
  }
});
