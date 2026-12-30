'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const path=require('node:path'),fs=require('node:fs');
const moduleReady=import('data:text/javascript;base64,'+fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/first-query.js')).toString('base64'));
const fields=[['region','text'],['dt','date'],['amount','decimal(10,2)']].map(([field_name,field_type])=>({field_name,field_type,checked:true}));

test('examples are type-aware, checked only, and do not assume access to dates',async()=>{
 const {tableQuestions}=await moduleReady;
 assert.equal(tableQuestions('orders',fields,'zh-CN').length,4);
 assert.deepEqual(tableQuestions('orders',[],'en'),[]);
 const qs=tableQuestions('orders',[fields[0],{...fields[1],checked:false}],'en');
 assert.equal(qs.length,2);
 assert.doesNotMatch(JSON.stringify(qs),/dt|monthly/);
});

test('pending records, warning rows and selected imports stay separate',async()=>{
 const {sheetCheck,importReceipt}=await moduleReady;
 const part={sheetName:'orders',rows:980,review:{read:1001,empty:20,riskRows:3,leading:[1],mixed:[2]}};
 const view=sheetCheck(part,'zh-CN');
 for(const expected of ['1,001'.replace(',',''),'20','待导入 980','3 行','前导零','混合'])assert.ok(view.includes(expected));
 assert.doesNotMatch(view,/导入成功/);
 const saved=importReceipt([part,{sheetName:'skipped',rows:400}],[part],'en');
 assert.match(saved,/orders \(980\)/);assert.doesNotMatch(saved,/skipped/);
 assert.equal(importReceipt([part],[{sheetName:'other'}],'zh-CN'),'');
});

function element(tag,textContent=''){
 return {tag,textContent,value:'',children:[],hidden:true,
   append(...items){this.children.push(...items);if(tag==='select'&&!this.value)this.value=this.children[0].value;},
   replaceChildren(...items){this.children=items;},setAttribute(){},addEventListener(){},focus(){},dispatchEvent(){}};
}
const find=(el,text)=>el.textContent.includes(text)?el:el.children.map(c=>find(c,text)).find(Boolean);
async function fixture(mode='managed'){
 const {setupFirstQuery}=await moduleReady;
 const els={};const get=id=>els[id]??=element('div');
 let sent=0,checks=0,authorized=true,admin=false,confirm=false;
 const api=async url=>{
  if(url.includes('preflight'))return {mode,source:'ok',gateway:'ok',tables:'ok',model:'configured'};
  if(url.includes('/tableList/'))return [{checked:true,table_name:'orders',id:11}];
  if(url.endsWith('/10/11')){checks++;return authorized?fields:[];}
  assert.fail(url);
 };
 global.MutationObserver=class {observe(){}};
 global.window={addEventListener(){},confirm(){return confirm;}};
 get('datasource').value='10';get('datasource').selectedOptions=[{textContent:'demo'}];
 get('question-form').requestSubmit=()=>sent++;
 setupFirstQuery({get,api,node:element,language:()=>'en',session:()=>'a',available:()=>true,admin:()=>admin,openFiles(){assert.fail()}});
 get('first-walk').onclick();
 const item=label=>find(get('first-guide'),label);
 return {get,item,go:()=>item('Try selected').onclick(),confirm:()=>{confirm=true;},revoke:()=>{authorized=false;},sent:()=>sent,checks:()=>checks};
}
test('table trial is explicit and rechecks the selected table before sending',async()=>{
 const f=await fixture();f.item('Personal Excel').onclick();assert.ok(f.item('administrator access'));assert.equal(f.checks(),0);
 await f.go();assert.equal(f.checks(),1);
 await f.item('Try a row').onclick();assert.equal(f.sent(),0);
 f.confirm();await f.item('Try a row').onclick();
 assert.equal(f.checks(),2);assert.equal(f.sent(),1);assert.equal(f.get('question').value,'Count rows in orders');
});
test('clicking a suggestion fills only, and stale field responses cannot submit',async()=>{
 const f=await fixture();await f.go();await f.item('Average amount').onclick();
 assert.equal(f.get('question').value,'Average amount in orders');assert.equal(f.sent(),0);
 for(const kind of ['workspace','revoke']){
  const g=await fixture();await g.go();g.confirm();const trial=g.item('Try a row');
  if(kind==='workspace')g.get('account-workspace').value='2';else g.revoke();
  await trial.onclick();assert.equal(g.sent(),0);assert.equal(g.get('question').value,'');
 }
});

test('business trial requests one checked field and confirms before a model call',async()=>{
 const f=await fixture('database');await f.go();
 const trial=f.item('Try one column');await trial.onclick();assert.equal(f.sent(),0);
 f.confirm();await trial.onclick();
 assert.equal(f.sent(),1);assert.equal(f.checks(),2);
 assert.equal(f.get('question').value,'List only region from orders, at most 20 rows');
 const revoked=await fixture('database');await revoked.go();revoked.confirm();revoked.revoke();
 await revoked.item('Try one column').onclick();assert.equal(revoked.sent(),0);
 const {tableQuestions}=await moduleReady;
 const example=tableQuestions('orders',[{...fields[0],checked:false},fields[1]],'zh-CN','database')[0];
 assert.equal(example.question,'只列出「orders」表的「dt」列，最多 20 条');
});
