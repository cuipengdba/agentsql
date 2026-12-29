'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const moduleReady=import('data:text/javascript;base64,'+fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/support-desk.js')).toString('base64'));
test('only server QA references can be looked up, preserving decimal precision',async()=>{
 const {serviceCode}=await moduleReady;
 assert.equal(serviceCode('QA-9007199254740993 · 2026-12-29T08:03:07.123Z'),'9007199254740993');
 for(const invalid of ['QA-11/1','LOCAL-2324','QA-0','42','QA-32?key=secret','QA-01'])assert.equal(serviceCode(invalid),'');
});
test('support bundle projects only approved values and omits raw fields',async()=>{
 const {safeSupport}=await moduleReady;
 const summary={reference:'21',started:'2026-12-29T00:00:00Z',steps:[{stage:'model',duration_ms:23,status:'failed',sql:'PRIVATE_SQL'}],
  duration_ms:35,question:'PRIVATE_REQUEST',secret:'PRIVATE_CREDENTIAL',audit_id:'9007199254740993',address:'PRIVATE_ENDPOINT',category:'model_failed'};
 const bundle=safeSupport({summary,version:'v8.20.2'},'21');
 assert.equal(bundle.version,'v8.20.2');
 assert.equal(bundle.steps[0].duration_ms,23);
 assert.doesNotMatch(JSON.stringify(bundle),/PRIVATE|9007199254740993/);
 assert.throws(()=>safeSupport({summary},'22'));
 assert.equal(safeSupport({summary:{...summary,category:'PRIVATE'}},'21').category,'unknown');
 for(const invalid of [{stage:'PRIVATE'},{status:'PRIVATE'},{duration_ms:'PRIVATE'}]){
  assert.throws(()=>safeSupport({summary:{...summary,steps:[{...summary.steps[0],...invalid}]}},'21'));
 }
});
