const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const read = file => fs.readFileSync(path.resolve(__dirname, '../../internal/chatbi/ui', file), 'utf8');
const moduleURL = code => 'data:text/javascript;base64,' + Buffer.from(code).toString('base64');
const source = read('bi-screen.js');
const helper = import(moduleURL(source.replace("'./chart.js'", JSON.stringify(moduleURL(read('chart.js'))))));
const id = 'f'.repeat(32);
const result = (fields, data) => ({fields, data, audit_id:102});
const amount = value => result(['paid'], [{paid:value}]);
const record = {id:'9007199254740993',finish:true,data:amount('11.00')};
const board = () => ({id, name:'Current', cards:[{id:'1',record_id:record.id,kind:'table',title:'Paid'}],
  results:{'1':amount('11.00')}});

test('only completed and audited answers are selectable', async () => {
  const {screenSource} = await helper;
  assert.equal(screenSource(record),true);
  for (const patch of [{id:0},{id:1e20},{finish:false},{action:'analysis'},{error:'failed'},
    {data:null},{data:{...record.data,audit_id:0}},{data:result(['x','x'],[{}])},
    {data:result(['x'],[])},{data:result(['x'],[null])}]) {
    assert.equal(screenSource({...record,...patch}),false);
  }
  assert.doesNotMatch(source, /innerHTML|outerHTML|localStorage|sessionStorage|indexedDB|setInterval|eval\(/);
});

test('keep scalar text exact and fall back to details for ambiguous results', async () => {
  const {screenShape} = await helper;
  for (const value of [0,-4,'0.1250','0.00000000000000000001','90071992547409931234','3.20%']) {
    assert.deepEqual(screenShape(amount(value)),{kind:'kpi',value:String(value)});
  }
  for (const value of [false, true, '', null, undefined, 1e20, 'text', '<img>',{}]) {
    assert.equal(screenShape(amount(value)).kind,'table');
  }
  for (const field of ['id','accountId','accountID','order_id','客户编号','代码']) {
    assert.equal(screenShape(result([field],[{[field]:37}])).kind,'table');
  }
  assert.equal(screenShape({...amount(3),truncated:true}).kind,'table');
  assert.equal(screenShape(result(['paid'],[])).kind,'table');
  assert.equal(screenShape(result(['constructor'],[{}])).kind,'table');
});

test('choose a trend only in chronological order and never sum, sort or fill missing points', async () => {
  const {screenShape} = await helper;
  const plot = rows => screenShape(result(['month','sales'],rows.map(([month,sales])=>({month,sales}))));
  const line = plot([['2026-01','2.00%'],['2026-02',null],['2026-03','5.0%']]);
  assert.equal(line.kind,'line');
  assert.deepEqual(line.series.items.map(p=>p.value),[2,null,5]);
  assert.deepEqual(line.series.units,['%']);
  assert.equal(plot([['2026-01-01',0],['2026-02-01',2]]).kind,'line');
  assert.equal(plot([['2026-02-30',0],['2026-03-01',2]]).kind,'bar');
  const reverse = plot([['2026-03',5],['2026-01',-1]]);
  assert.equal(reverse.kind,'bar');
  assert.deepEqual(reverse.series.items.map(p=>p.label),['2026-03','2026-01']);
  for (const rows of [[['East',1],['East',2]], [['',3],['West',2]], [['East','1%'],['West',3]],
    [['East',true],['West',2]], [['East','9007199254740994'],['West',2]], [[1,3],[2,4]]]) {
    assert.equal(plot(rows).kind,'table');
  }
  const many = plot(Array.from({length:24},(_,i)=>['R'+i,i]));
  assert.equal(many.series.totalRows,24);
  assert.equal(many.series.items.length,20);
});

test('save 1 to 6 distinct record references with no answer, SQL, shares or credentials', async () => {
  const {screenDraft,canPresent} = await helper;
  const choices = Array.from({length:6},(_,i)=>({id:String(i+1),kind:i===0?'kpi':'bar',title:'  Sales  ',
    data:record.data, sql:'secret', token:'secret', viewers:['secret']}));
  let key = 0;
  const create = items => screenDraft('  Quarterly  ',items,()=>String(++key));
  const draft = create(choices);
  assert.deepEqual(Object.keys(draft).sort(),['cards','name','revision','tabs']);
  assert.equal(draft.name,'Quarterly');
  assert.equal(draft.cards.length,6);
  assert.deepEqual(draft.cards[0],{id:'1',record_id:'1',kind:'table',title:'Sales',span:1});
  assert.doesNotMatch(JSON.stringify(draft), /secret|audit_id|paid|viewers|sql|token/i);
  assert.equal(canPresent({...draft,id}),true);
  const first = choices[0];
  for (const items of [[], [...choices,{...first,id:7}], [first,{...first,id:1}],
    [{...first,id:'99?'}],[{...first,kind:'text'}],[{...first,title:' '}],[{...first,title:'a'.repeat(121)}]]) {
    assert.throws(()=>create(items));
  }
  assert.equal(create([{...first,id:record.id}]).cards[0].record_id,record.id);
});

test('refuse the entire screen on a missing audit, wrong board, duplicate card or unsupported layout', async () => {
  const {screenPanels} = await helper;
  const original = board();
  assert.equal(screenPanels(original,id)[0].value,'11.00');
  const first = original.cards[0];
  for (const bad of [{id:'1'.repeat(32)}, {tabs:[{id}]}, {cards:[first,first]}, {cards:[]},
    {cards:[{...first,chart_selection:{}}]}, {cards:[{...first,id:'__proto__'}]},
    {cards:[first,{...first,id:'2'}]}, {results:{1:{...amount(6),audit_id:null}}}]) {
    assert.throws(()=>screenPanels({...original,...bad},id));
  }
  assert.deepEqual(screenPanels({...original,results:{1:result(['paid'],[])}},id).map(p=>p.kind),['table']);
});

function node(tag,text='',className='') {
  return {tag,textContent:text,className,dataset:{},children:[],setAttribute(){},
    append(...parts){this.children.push(...parts);}, replaceChildren(...parts){this.children=parts;},
    showModal(){this.open=true;}, close(){this.open=false;},
    querySelector(s) {
      for (const el of this.children) {
        if (s==='#'+el.id || s==='.'+el.className) return el;
        const nested=el.querySelector(s);
        if(nested) return nested;
      }
    }};
}

test('refresh removes old data synchronously, ignores late results and clears on hide, denial or close', async t => {
  const {setupBIScreen} = await helper;
  const handlers = {}, body=node('body'), pending=[];
  const addEventListener=(event,listener)=>{handlers[event]=listener;};
  global.window={addEventListener};
  global.document={body,documentElement:{lang:'en'},addEventListener,createTextNode:text=>node('text',text)};
  t.after(()=>{delete global.window;delete global.document;});
  const api = (url,data,method,signal)=>new Promise((resolve,reject)=>pending.push({resolve,reject,url,method,signal}));
  const screen = setupBIScreen({node,api});
  const find = selector=>body.querySelector(selector);
  const flush = ()=>new Promise(resolve=>setImmediate(resolve));
  screen.fromDashboard(id);
  const req=pending.shift();
  assert.equal(req.url,'/agentsql/dashboards/'+id);
  assert.equal(req.method,'GET');
  req.resolve(board()); await flush();
  assert.equal(find('.bi-value').textContent,'11.00');
  const refresh = find('#bi-refresh');
  const failed = refresh.onclick();
  assert.equal(find('.bi-value'),undefined);
  assert.equal(refresh.disabled,true);
  pending.shift().reject(new Error('denied')); await failed;
  assert.equal(refresh.disabled,false);
  assert.equal(find('.bi-grid').children.length,0);
  const delayed=refresh.onclick(), stale=pending.shift();
  document.hidden=true; handlers.visibilitychange();
  assert.equal(stale.signal.aborted,true);
  document.hidden=false;
  const good=refresh.onclick();
  pending.shift().resolve({...board(),results:{1:amount(23)}}); await good;
  stale.resolve(board()); await delayed;
  assert.equal(find('.bi-value').textContent,'23');
  document.hidden=true; handlers.visibilitychange();
  assert.equal(find('.bi-grid').children.length,0);
  document.hidden=false;
  const last=refresh.onclick();
  screen.close();
  pending.shift().resolve(board()); await last;
  assert.equal(find('#bi-screen').open,false);
  assert.equal(find('.bi-grid'),undefined);
});

test('screen creation and append submit only layout and authorized answer references',async()=>{
  const {newScreenDraft,appendScreenDraft,screenSource}=await helper;
  assert.ok(!screenSource({...record,data:{...amount('2'),truncated:true}}));
  assert.ok(!screenSource({...record,first_chat:true}));
  const privateAnswer={id:'9007199254740994',kind:'kpi',title:'  Revenue  ',question:'private',
    data:amount('55'),sql:'secret',audit_id:73,chart_selection:{field:'restricted'}};
  const first=newScreenDraft('  Personal  ',[privateAnswer]);
  assert.throws(()=>newScreenDraft('East\u202eWest',[privateAnswer]));
  const expected=[{record_id:'9007199254740994',kind:'table',title:'Revenue',span:1}];
  assert.deepEqual(first,{name:'Personal',cards:expected});
  const existing={...board(),revision:17};
  assert.deepEqual(appendScreenDraft(existing,[privateAnswer]),{revision:17,cards:expected});
  for(const title of ['','  ','\u202e']){
    assert.throws(()=>newScreenDraft('Personal',[{...privateAnswer,title}]));
    assert.throws(()=>appendScreenDraft(existing,[{...privateAnswer,title}]));
  }
  assert.deepEqual(existing,{...board(),revision:17});
});

test('ineligible boards, duplicate records and capacity overflow cannot produce an append payload',async()=>{
  const {appendScreenDraft,appendableScreen}=await helper;
  const current={...board(),revision:4};
  const next={id:'42',title:'New',kind:'bar'};
  for(const malformed of [{id:'bad'},{revision:0},{revision:3.2},{tabs:[{}]},{cards:[]},
    {cards:[{...current.cards[0],kind:'text'}]},{cards:[{...current.cards[0],chart_selection:{}}]},
    {cards:[...current.cards,...current.cards]}])assert.ok(!appendableScreen({...current,...malformed}));
  assert.throws(()=>appendScreenDraft(current,[{...next,id:record.id}]));
  assert.throws(()=>appendScreenDraft(current,[next,next]));
  assert.throws(()=>appendScreenDraft(current,Array.from({length:6},(_,i)=>({...next,id:String(10+i)}))));
  assert.equal(appendScreenDraft(current,Array.from({length:5},(_,i)=>({...next,id:String(10+i)}))).cards.length,5);
});

test('append selection resets on stale revisions and closed dialogs ignore late reloads',async t=>{
  const {setupBIScreen}=await helper;
  const body=node('body'),pending=[];
  global.window={addEventListener(){}};
  global.document={body,documentElement:{lang:'en'},addEventListener(){}};
  t.after(()=>{delete global.window;delete global.document;});
  const make=(...args)=>({...node(...args),focus(){},select(){}});
  const api=(url,data,method,signal)=>new Promise((resolve,reject)=>pending.push({resolve,reject,url,data,method,signal}));
  const screen=setupBIScreen({node:make,api}),find=s=>body.querySelector(s);
  const next={...record,id:'42'};
  screen.fromChat([record,next],next.id);
  const form=find('#bi-builder').children[0],mode=find('#bi-mode'),target=find('#bi-target'),submit=find('#bi-create');
  mode.value='append';mode.onchange();
  assert.equal(submit.disabled,true);
  const req=pending.shift();
  assert.equal(req.url,'/agentsql/appendable-dashboards');
  const legacy={...board(),revision:7,cards:[{...board().cards[0],title:''}]};
  req.resolve([legacy,{...board(),revision:4,id:'b'.repeat(32)}]);await new Promise(resolve=>setImmediate(resolve));
  assert.equal(target.children.length,3);
  target.value=id;target.onchange();
  assert.equal(find('#bi-existing').children[1].children[0].textContent,'Details');
  assert.equal(legacy.cards[0].title,'');
  assert.equal(submit.disabled,false);
  const saving=form.onsubmit({preventDefault(){}});
  assert.equal(submit.disabled,true);
  const write=pending.shift();
  assert.equal(write.url,'/agentsql/dashboards/'+id+'/append');
  assert.deepEqual(write.data,{revision:7,cards:[{record_id:'42',kind:'table',title:'paid',span:1}]});
  write.reject({status:409});await saving;
  assert.equal(submit.disabled,true);
  assert.equal(target.children.length,1);
  find('#bi-reload').onclick();
  const retry=pending.shift();
  screen.close();assert.equal(retry.signal.aborted,true);
  retry.resolve([{...board(),revision:8}]);await new Promise(resolve=>setImmediate(resolve));
  assert.equal(find('#bi-target'),undefined);
});
