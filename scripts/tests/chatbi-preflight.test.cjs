const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const read = name => fs.readFileSync(path.resolve(__dirname, '../../internal/chatbi/ui', name),'utf8');
const moduleReady = import('data:text/javascript;base64,'+Buffer.from(read('preflight.js')).toString('base64'));
function node(tag,text) {
  return {tag, text, children:[], append(...items){this.children.push(...items);},
    replaceChildren(...items){this.children=items;},setAttribute(){},hidden:false};
}
function fixture(setupPreflight, api, admin=false) {
  const els=new Map([...read('index.html').matchAll(/\bid="([^"]+)"/g)].map(m=>[m[1],node('div')]));
  const get=id=>els.get(id);
  get('datasource').value='10';
  const state=setupPreflight({api,admin:()=>admin,language:()=>'zh-CN',session:()=>'fixture',node,get});
  return {get,...state};
}

test('readiness controls are unique and no stale check can replace a newer result',async()=>{
  const {setupPreflight}=await moduleReady;
  const ids=[...read('index.html').matchAll(/\sid="([^"]+)"/g)].map(m=>m[1]);
  assert.equal(ids.length,new Set(ids).size);
  const jobs=[];
  const f=fixture(setupPreflight,(url,body,method,signal)=>new Promise(resolve=>jobs.push({url,body,method,signal,resolve})));
  const a=f.get('check-ready-source').onclick();
  f.get('datasource').value='20';
  const b=f.get('check-ready-source').onclick();
  assert.ok(jobs[0].signal.aborted);
  assert.equal(jobs[1].method,'GET');
  assert.equal(jobs[1].url,'/agentsql/preflight/20');
  assert.equal(jobs[1].body,undefined);
  jobs[1].resolve({mode:'database',source:'denied',tables:'empty',model:'key_optional',unknown_detail:'secret'});
  await b;
  jobs[0].resolve({mode:'personal',source:'ok',tables:'ok',model:'skip'});
  await a;
  const result=JSON.stringify(f.get('readiness'));
  assert.match(result,/访问被拒绝/);
  assert.match(result,/未保存密钥/);
  assert.match(result,/未发现可用表/);
  assert.doesNotMatch(result,/个人 Excel|secret/);
  f.clear();
  assert.equal(f.get('readiness').children.length,0);
});

test('failure details never echo diagnostics or untrusted references and keep guidance scoped',async()=>{
  const {setupPreflight}=await moduleReady;
  for(const admin of [false,true]){
    const f=fixture(setupPreflight,()=>assert.fail('no automatic request'),admin);
    f.failure({message:'secret'},'askApproval','secret');
    const panel=f.get('ask-support');
    assert.equal(JSON.stringify(panel).includes('核对审批状态'),admin);
    assert.doesNotMatch(JSON.stringify(panel),/secret/);
    f.failure({},'unknown','102');
    assert.match(JSON.stringify(panel),/QA-102/);
    assert.equal(JSON.stringify(panel).includes('阶段暂时无法确认'),admin);
    f.clear();
    assert.equal(panel.hidden,true);
  }
});
