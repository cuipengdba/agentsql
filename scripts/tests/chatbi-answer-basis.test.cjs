const {test}=require('node:test');
const assert=require('node:assert/strict');
const code=require('node:fs').readFileSync(require('node:path').resolve(__dirname,'../../internal/chatbi/ui/answer-basis.js'));
const helpers=import('data:text/javascript;base64,'+code.toString('base64'));
test('a shared definition term offers distinct metric versions with no repeats',async()=>{
  const {overlappingMetrics}=await helpers;
  const metrics=[{name:'销售额（含税）',verified_questions:['销售额'],id:'1'},{name:'销售额（净额）',verified_questions:['销售额'],id:'2'}];
  assert.deepEqual(overlappingMetrics('上月销售额',metrics),metrics);
  assert.deepEqual(overlappingMetrics('上月销售额',metrics.slice(0,1)),[]);
});
test('calendar month and last 30 complete days are separate half-open ranges',async()=>{
  const {calendarRange,compareBasis}=await helpers;
  assert.deepEqual(calendarRange('2024-02'),['2024-02-01','2024-03-01']);
  assert.deepEqual(calendarRange('',new Date(2024,2,1)),['2024-01-31','2024-03-01']);
  const base={id:'123',version:2,aggregate:'sum',window:{column:'paid',start:'2024-02-01',end:'2024-03-01'}};
  assert.equal(compareBasis({card:base,answer:{...base,id:'112'}}),null);
  const rows=compareBasis({card:base,answer:{...base,window:{...base.window,start:'2024-01-31'}}});
  assert.deepEqual(rows.filter(row=>row.different).map(row=>row.name),['时间字段与范围']);
});
function node(tag,text){return {tag,text,children:[],get options(){return this.children;},append(...v){this.children.push(...v);},replaceChildren(...v){this.children=v;}};}
test('basis uses structured observations only and keeps cutoff unknown',async()=>{
  const {renderBasis}=await helpers;
  const data={truncated:true,data:[{secret:'internal-value'}]};
  const block=renderBasis({question:'secret-prompt',sql:'internal-value',basis:{aggregate:'count_distinct',cache:'hit',stored_at:'2025-01-01T00:00:00Z'},data},node,false);
  const shown=JSON.stringify(block);
  assert.match(shown,/去重计数/);assert.match(shown,/缓存/);assert.doesNotMatch(shown,/secret|internal-value/);
  assert.match(JSON.stringify(renderBasis({data},node,false)),/未知/);
});
test('cancel never sends a query and a changed field set invalidates confirmation',async()=>{
  const {questionReview}=await helpers;
  const form=node('form'),dialog={showModal(){this.open=true;},close(){this.open=false;}};
  let sends=0,reads=0,changed=0;
  const review=questionReview({get:id=>id==='question-options'?dialog:form,node,language:()=>'',library:()=>'library',
    api:async()=>({dates:++reads<3?['a','b']:['a','c']}),changed:()=>changed++,status:()=>{}});
  const submit=()=>review.check({source:'10',question:'上月销售额'},()=>true,()=>sends++);
  await submit();assert.ok(dialog.open);dialog.oncancel({preventDefault(){}});assert.equal(sends,0);
  await submit();
  await form.onsubmit({preventDefault(){}});
  assert.equal(changed,1);assert.equal(sends,0);
});
