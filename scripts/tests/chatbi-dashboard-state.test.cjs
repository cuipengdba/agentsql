const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const read = file => fs.readFileSync(path.resolve(__dirname,'../../internal/chatbi/ui',file),'utf8');
const moduleURL = code => 'data:text/javascript;base64,' + Buffer.from(code).toString('base64');
const chart = JSON.stringify(moduleURL(read('chart.js')));
const screen = moduleURL(read('bi-screen.js').replace("'./chart.js'",chart));
const helper = import(moduleURL(read('dashboard.js').replace("'./bi-screen.js'",JSON.stringify(screen)).replace("'./chart.js'",chart)));
const a='a'.repeat(32), b='b'.repeat(32);
const board = id => ({id,name:id,revision:1,cards:[{id:'1',record_id:'71',title:'Summary',kind:'table'}],
  results:{1:{fields:['paid'],data:[{paid:'213.91'}],audit_id:41}}});
const flush=()=>new Promise(resolve=>setImmediate(resolve));

function node(tag,textContent='',className='') {
  return {tag,textContent,className,value:'',children:[],dataset:{},classList:{toggle(){},add(){},remove(){}},
    setAttribute(){},removeAttribute(){},before(){},after(item){this.afterItem=item;},focus(){},querySelector(){return node('button');},append(...items){this.children.push(...items);},
    replaceChildren(...items){this.children=items;}};
}

async function fixture(t) {
  const {setupDashboard}=await helper;
  const elements=new Map(),requests=[];
  global.window={addEventListener(){}};
  global.document={body:node('body'),documentElement:{lang:'en'},addEventListener(){}};
  t.after(()=>{delete global.window;delete global.document;});
  const get=id=>{if (!elements.has(id)) elements.set(id,node('div'));return elements.get(id);};
  const api=url=>new Promise((resolve,reject)=>requests.push({url,resolve,reject}));
  const dashboard=setupDashboard({api,node,get,t:key=>key});
  const open=dashboard.show();
  requests.shift().resolve([{id:a,name:a},{id:b,name:b}]);
  await open;
  const select=index=>{get('dashboard-list').children[index].onclick();return requests.shift();};
  return {dashboard,requests,get,select};
}

test('out-of-order private views cannot overwrite a selection or return after hiding',async t=>{
  const {dashboard,get,select}=await fixture(t);
  const earlier=select(0),later=select(1);
  later.resolve(board(b));await flush();
  earlier.resolve(board(a));await flush();
  assert.equal(get('dashboard-name').value,b);
  assert.equal(get('dashboard-cards').children.length,1);
  const stale=select(0);
  dashboard.hide();
  stale.resolve(board(a));await flush();
  assert.equal(get('dashboard-name').value,'');
  assert.equal(get('dashboard-cards').children.length,0);
  assert.equal(get('dashboard-editor').hidden,true);
});

test('reopening rechecks access before restoring a draft and never falls back to old rows',async t=>{
  const {dashboard,requests,get,select}=await fixture(t);
  select(0).resolve(board(a));await flush();
  get('dashboard-name').value='unsaved';
  dashboard.hide();
  const again=dashboard.show();
  requests.shift().resolve([{id:a,name:a}]);await flush();
  assert.equal(get('dashboard-cards').children.length,0);
  const recheck=requests.shift();
  assert.equal(recheck.url,'/agentsql/dashboards/'+a+'?card_status=true');
  recheck.resolve(board(a));await again;
  assert.equal(get('dashboard-name').value,'unsaved');
  dashboard.hide();
  const denied=dashboard.show();
  requests.shift().reject(new Error('denied'));await denied;
  assert.equal(get('dashboard-cards').children.length,0);
  assert.equal(get('dashboard-list').children.length,0);
  assert.equal(get('dashboard-editor').hidden,true);
});

test('clearing a session also invalidates pending lists and cached dashboard data',async t=>{
  const {dashboard,requests,get,select}=await fixture(t);
  select(1).resolve(board(b));await flush();
  dashboard.hide();
  const pending=dashboard.show();
  dashboard.setRecords(null);
  requests.shift().resolve([{id:b,name:b}]);await pending;
  assert.equal(dashboard.visible(),false);
  assert.equal(get('dashboard-list').children.length,0);
  assert.equal(get('dashboard-name').value,'');
  assert.equal(requests.length,0);
});

test('named links use the recipient endpoint, display audited rows and clear on refresh or logout',async t=>{
  const {dashboard,get,requests}=await fixture(t);
  const link=a+b,panel=get('dashboard-editor').afterItem;
  const view=board(a);
  view.results[1]={fields:['team','paid'],data:[{team:'East',paid:'31.20'}],audit_id:57};
  const open=dashboard.openShared(link,'link');
  const first=requests.shift();
  assert.equal(first.url,'/agentsql/shared-links/'+link);
  first.resolve(view);await open;
  assert.equal(panel.hidden,false);
  assert.equal(panel.children[2].children.at(-1).textContent,'audit #57');
  panel.children[1].onclick();
  assert.equal(panel.children.length,0);
  const denied=requests.shift();
  assert.equal(denied.url,first.url);
  denied.reject({status:404});await flush();
  assert.equal(panel.hidden,true);
  assert.equal(panel.children.length,0);
  await dashboard.openShared(link+'?token=x','link');
  assert.equal(requests.length,0);
  const stale=dashboard.openShared(link,'link');
  dashboard.setRecords(null);
  requests.shift().resolve(view);await stale;
  assert.equal(panel.hidden,true);
  assert.equal(panel.children.length,0);
});

test('menu refresh never falls back to a prior private link or legacy share after withdrawal',async t=>{
  const {dashboard,get,requests}=await fixture(t);
  const panel=get('dashboard-editor').afterItem,view=board(a);
  view.results[1]={fields:['team','paid'],data:[{team:'West',paid:'24.00'}],audit_id:109};
  const open=dashboard.openShared(a,'menu');
  const first=requests.shift();
  assert.equal(first.url,'/agentsql/screen-menu/'+a);
  first.resolve(view);await open;
  assert.equal(panel.children[2].children.at(-1).textContent,'audit #109');
  panel.children[1].onclick();
  assert.equal(panel.children.length,0);
  const refresh=requests.shift();
  assert.equal(refresh.url,first.url);
  refresh.reject({status:404});await flush();
  assert.equal(panel.hidden,true);
  assert.equal(panel.children.length,0);
  assert.equal(requests.length,0);
});
