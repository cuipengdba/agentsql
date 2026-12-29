// Exercise the actual native form, including both send paths, without an npm dependency.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ui = path.resolve(__dirname, '../../internal/chatbi/ui');
const source = name => fs.readFileSync(path.join(ui, name), 'utf8');
const app = source('app.js');
const markup = source('index.html');
const prompts = import('data:text/javascript;base64,' + Buffer.from(source('metric-intent.js')).toString('base64'));
const item = {id:'9007199254740993', version:4, name:'订单额', verified_questions:['订单总额是多少？']};
const custom = '本月订单总额是多少？';

function section(start, end) {
  const p = app.indexOf(start), q = app.indexOf(end, p + 1);
  assert.ok(p >= 0 && q > p, 'Missing native app section ' + start);
  return app.slice(p, q);
}

function element() {
  const events = new Map();
  return {
    value:'', textContent:'', dataset:{}, children:[], open:false, hidden:false, disabled:false,
    addEventListener(type, fn) { events.set(type, fn); },
    emit(type) { events.get(type)?.(); this['on'+type]?.(); },
    get selectedOptions() { return this.children.filter(child => child.value === this.value); },
    get childElementCount() { return this.children.length; },
    showModal() { assert.equal(this.open, false); this.open=true; },
    close() { this.open=false; },
    focus() { this.focused=true; },
    replaceChildren() { this.value=''; this.children=[]; },
    append(child) { this.children.push(child); }
  };
}

async function fixture({catalog=[item], current=null, start, ask, stream, reload}={}) {
  const {setupMetricIntent,addMetricIntentLabels} = await prompts;
  const els = new Map([...markup.matchAll(/\bid="([^"]+)"/g)].map(match => [match[1],element()]));
  const $ = id => { assert.ok(els.has(id),'Missing UI element '+id); return els.get(id); };
  const node = (_,text) => Object.assign(element(),{textContent:text});
  const copy = {'zh-CN':{},en:{}};
  addMetricIntentLabels(copy);
  for (const [,key] of markup.matchAll(/data-i18n="(metricIntent\w+)"/g)) {
    assert.ok(copy.en[key] && copy['zh-CN'][key]);
  }
  $('datasource').value='42';
  $('account-workspace').value='11';
  const calls=[];
  const api = async (route,body) => {
    if (route.startsWith('/agentsql/metrics/available/')) return catalog;
    calls.push({route,body});
    if (route === '/chat/start') return start ? start() : {id:'17'};
    if (route.endsWith('/ask')) return ask ? ask() : {};
    if (route.endsWith('/with_data')) return reload ? reload() : {};
    throw new Error('Unexpected route '+route);
  };
  const fetch = async (url,options) => {
    calls.push({route:url,body:JSON.parse(options.body)});
    if(stream)return stream();
    let sent=false;
    const value=new TextEncoder().encode('data: {"type":"finish"}\n\n');
    return {ok:true,body:{getReader:()=>({read:async()=>{
      if(sent)return {done:true};
      sent=true;
      return {done:false,value};
    }})}};
  };
  // Only load committed app source, from the same tree as the HTML and metric module.
  const mount = new Function('setupMetricIntent','$','node','api','fetch','initial',
    "'use strict';const apiRoot='', t=x=>x, status=(msg)=>{$('status').textContent=msg;};"+
    "let token='fixture', current=initial, controller=null, conversationEpoch=0, conversationTarget=null;"+
    "const preflight={clear(){},failure(){}},dashboard={setRecords(){}},history=async()=>{},show=()=>{},loginFailure=key=>{token='';status(key);};const keyMetrics={clear(){}};const details={clear(){}};const knowledge={reset(){},freeze(){},pick(){return '';},load(){}};"+
    section('function askFailureText(', 'copy.en.queryShapeUnsupported=')+
    section('function clearConversation(){', 'const assistants=setupAssistants(')+
    section('let metricEpoch=0;', 'async function loadSuggestions(){')+
    section("$('question-form').onsubmit=", 'if(token)void startWorkspace(true)')+
    "return {loadMetrics,clearConversation,changeToken(){token='replaced';},changeHistory(){conversationEpoch++;current='22';}};");
  const state=mount(setupMetricIntent,$,node,api,fetch,current);
  await state.loadMetrics();
  const picker=$('question-metric'),input=$('question'),dialog=$('metric-intent-dialog');
  const choose=id=>{picker.value=id;picker.emit('change');};
  if (catalog.length) choose(catalog[0].id);
  const type=text=>{input.value=text;input.emit('input');};
  const submit=()=> $('question-form').onsubmit({preventDefault(){}});
  const click=choice=>$('metric-intent-'+choice).onclick();
  type(custom);
  return {$,calls,submit,click,choose,type,dialog,picker,input,...state};
}

test('an extra date filter needs a choice before a new chat or a fixed query',async()=>{
  const f=await fixture();
  await f.submit();
  assert.equal(f.dialog.open,true);
  assert.equal(f.$('metric-intent-question').textContent,custom);
  assert.equal(f.$('metric-intent-metric').textContent,'订单额 · v4');
  assert.ok(f.$('metric-intent-cancel').focused);
  await f.submit();
  assert.deepEqual(f.calls,[]);
  const sent=f.click('use');
  f.click('use');
  await sent;
  assert.deepEqual(f.calls.map(c=>c.route),['/chat/start','/agentsql/metrics/'+item.id+'/ask','/chat/17/with_data']);
  assert.deepEqual(f.calls[1].body,{chat_id:'17',question:custom,version:4});
  assert.equal(f.dialog.open,false);
});

test('verified question buttons use the exact version, editing one requires review',async()=>{
  const f=await fixture({current:'88'});
  const button=f.$('metric-verified-question-list').children[0];
  button.onclick();
  assert.equal(f.input.value,item.verified_questions[0]);
  f.type('Last month: '+f.input.value);
  await f.submit();
  assert.equal(f.dialog.open,true);
  f.click('cancel');
  assert.deepEqual(f.calls,[]);
  button.onclick();
  await f.submit();
  assert.deepEqual(f.calls.map(c=>c.route),['/agentsql/metrics/'+item.id+'/ask','/chat/88/with_data']);
  assert.equal(f.calls[0].body.version,4);
});

test('no verified examples never implies a match and untrusted text stays text',async()=>{
  const f=await fixture({catalog:[{...item,name:'<x>',verified_questions:undefined}]});
  f.type('<img src=x> 2026 Q1');
  await f.submit();
  assert.equal(f.$('metric-intent-question').textContent,'<img src=x> 2026 Q1');
  assert.equal(f.$('metric-intent-metric').textContent,'<x> · v4');
  assert.deepEqual(f.calls,[]);
});

test('Cancel and Escape preserve the draft and selection without creating a chat or asking',async()=>{
  for(const mode of ['cancel','escape']){
    const f=await fixture();
    await f.submit();
    if(mode==='cancel')f.click('cancel');
    else f.dialog.oncancel({preventDefault(){}});
    f.click('use');
    assert.deepEqual(f.calls,[]);
    assert.equal(f.dialog.open,false);
    assert.equal(f.input.value,custom);
    assert.equal(f.picker.value,item.id);
    assert.equal(f.$('metric-intent-question').textContent,'');
  }
});

test('switching to free form returns to editing and only a new submission uses the streaming endpoint',async()=>{
  const f=await fixture();
  await f.submit();f.click('edit');
  assert.deepEqual(f.calls,[]);
  assert.equal(f.input.value,custom);
  assert.equal(f.input.focused,true);
  assert.equal(f.picker.value,'');
  assert.equal(f.$('metric-verified-questions').hidden,true);
  await f.submit();
  assert.deepEqual(f.calls.map(c=>c.route),['/chat/start','/chat/question','/chat/17/with_data']);
  assert.equal(f.calls[1].body.question,custom);
  assert.ok(!('version' in f.calls[1].body));
});

test('ordinary questions still work without any metric catalog',async()=>{
  const f=await fixture({catalog:[],current:'8'});
  await f.submit();
  assert.equal(f.dialog.open,false);
  assert.deepEqual(f.calls.map(c=>c.route),['/chat/question','/chat/8/with_data']);
});

test('a stale or mismatched selection never falls through to another route',async()=>{
  for(const change of [f=>f.picker.selectedOptions[0].dataset.version='5',
      f=>f.$('datasource').value='99', f=>f.$('question-metric-box').hidden=true]){
    const f=await fixture();
    change(f);await f.submit();
    assert.equal(f.dialog.open,false);
    assert.deepEqual(f.calls,[]);
    assert.equal(f.$('status').textContent,'metricIntentChanged');
  }
});

test('a pending choice cannot survive draft, session, workspace, conversation, source or catalog changes',async()=>{
  for (const change of [
    f=>f.changeToken(), f=>f.changeHistory(), f=>f.clearConversation(),
    f=>f.$('account-workspace').value='19', f=>f.$('workspace').hidden=true,
    f=>f.$('datasource').value='13', f=>f.input.value='different',
    f=>{f.type('different');f.type(custom);},f=>{f.choose('');f.choose(item.id);},
    f=>f.picker.selectedOptions[0].dataset.version='9',f=>f.loadMetrics()
  ]){
    const f=await fixture();await f.submit();await change(f);await f.click('use');
    assert.deepEqual(f.calls,[]);
    assert.equal(f.dialog.open,false);
  }
});

test('a changed draft while chat creation is pending prevents the metric request',async()=>{
  let release;
  const f=await fixture({start:()=>new Promise(resolve=>{release=resolve;})});
  await f.submit();const sent=f.click('use');
  f.type('another question');
  release({id:'20'});await sent;
  assert.deepEqual(f.calls.map(c=>c.route),['/chat/start']);
  assert.equal(f.input.value,'another question');
  assert.equal(f.$('datasource').disabled,false);
  assert.equal(f.picker.disabled,false);
  assert.equal(f.$('send').disabled,false);
});

test('late responses preserve a new draft and failures never trigger free-form fallback',async()=>{
  let complete;
  const f=await fixture({current:'24',ask:()=>new Promise(resolve=>{complete=resolve;})});
  await f.submit();const sent=f.click('use');f.type('new draft');complete({});await sent;
  assert.equal(f.input.value,'new draft');
  const stale=await fixture({current:'24',ask:async()=>{throw new Error('stale metric');}});
  await stale.submit();await stale.click('use');
  assert.deepEqual(stale.calls.map(c=>c.route),['/agentsql/metrics/'+item.id+'/ask']);
  assert.equal(stale.input.value,custom);
});

test('failed Q&A preserves the draft, releases no partial stream and never echoes server diagnostics',async()=>{
  const data=(...parts)=>({ok:true,body:{getReader:()=>({
    read:async()=>parts.length?{value:new TextEncoder().encode(parts.shift()),done:false}:{done:true}
  })}});
  for(const [stream,expected] of [
    [()=>({ok:false,status:401}),'sessionExpired'],
    [()=>({ok:false,status:403}),'askGatewayFailed'],
    [()=>({ok:false,status:502}),'askModelFailed'],
    [()=>data('data:{"type":"id"}\n\n'),'askInterrupted'],
    [()=>data('data:{"type":"error","code":"model_failed","content":"hidden"}\n\n'),'askModelFailed'],
    [()=>data('data:{"type":"error","code":"file_count_incomplete"}\r\n\r\n'),'fileCountIncomplete'],
    [()=>data('data:{"type":"error","code":"hidden"}\n\n'),'askUnconfirmed']
  ]){
    const f=await fixture({catalog:[],stream});
    await f.submit();
    assert.equal(f.$('status').textContent,expected);
    assert.equal(f.input.value,custom);
    assert(!f.calls.some(c=>c.route.endsWith('/with_data')));
    assert.equal(f.$('send').disabled,false);
  }
  const f=await fixture({catalog:[],stream:()=>data('data:{"type":"finish"}\r','\n\r','\n'),
    reload:async()=>{throw Object.assign(new Error('hidden'),{status:503});}});
  await f.submit();
  assert.equal(f.$('status').textContent,'askReload');
  assert.equal(f.input.value,custom);
});
