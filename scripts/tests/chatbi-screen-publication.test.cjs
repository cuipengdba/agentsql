'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const source=fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/screen-publication.js'),'utf8');
const ui=import('data:text/javascript;base64,'+Buffer.from(source).toString('base64'));
const dashboard={id:'a'.repeat(32),name:'Test',revision:7};
const pending={dashboard_id:dashboard.id,owner_id:'42',status:'pending',revision:2,dashboard_revision:7,link_revision:5};

test('review decisions are explicit and an administrator cannot review their own screen',async()=>{
  const {publicationActions:available}=await ui;
  const published={...pending,status:'published'};
  assert.deepEqual(available(pending,'42',true,false),[]);
  assert.deepEqual(available(pending,42,true,false),[]);
  assert.deepEqual(available(pending,1,'true',false),[]);
  assert.deepEqual(available(pending,1,true,false),['approve','reject']);
  assert.deepEqual(available(published,1,true,false),['offline']);
  assert.deepEqual(available(published,42,false,true,false),['withdraw']);
  assert.deepEqual(available({...pending,status:'rejected'},42,false,true,true),['submit']);
  assert.deepEqual(available({...pending,status:'none'},42,false,true,false),[]);
  assert.deepEqual(available({...pending,status:'other'},42,false,true,true),[]);
  assert.deepEqual(available({...pending,owner_id:Number.MAX_SAFE_INTEGER+1},1,true,false),[]);
});

test('publication reasons count Unicode code points, trim and reject control characters',async()=>{
  const {reviewReason}=await ui;
  assert.equal(reviewReason('  确认  '),'确认');
  assert.equal(reviewReason('📈'.repeat(200)).length,400);
  for(const input of ['','\n ','a\u0001b','a\u202Eb','长'.repeat(201),7])assert.equal(reviewReason(input),'');
  assert.doesNotMatch(source,/innerHTML|outerHTML|sessionStorage|localStorage|fetch\(|console\./);
});

async function fixture(t,api){
  const {setupScreenPublication}=await ui;
  global.document={documentElement:{lang:'en'}};
  t.after(()=>{delete global.document;});
  const node=(tag,textContent)=>({
    tag,textContent,children:[],value:'',focus(){},setAttribute(){},
    before(item){this.beforeItem=item;},after(item){this.afterItem=item;},
    append(...items){this.children.push(...items);},replaceChildren(...items){this.children=items;}
  });
  const toolbar=node('toolbar'),anchor=node('status'),messages=[],opened=[];
  const manager=setupScreenPublication({node,toolbar,anchor,api,active:()=>true,selected:()=>dashboard,
    openShared:(...args)=>opened.push(args),closeSharing:()=>manager.clear(),status:(...args)=>messages.push(args)});
  const [menu,reviews]=anchor.beforeItem.children;
  const panel=anchor.afterItem;
  const tree=item=>[item,...item.children.flatMap(tree)];
  return {manager,panel,menu,reviews,opened,messages,owner:toolbar.children[0],find:fn=>tree(panel).find(fn)};
}

test('review responses are discarded if the account changes while the panel is open',async t=>{
  const requests=[];
  const state=await fixture(t,(path,data,method,signal)=>new Promise(resolve=>requests.push({path,signal,resolve})));
  state.manager.setActor({id:1,isAdmin:true});
  assert.equal(state.reviews.hidden,false);
  const read=state.reviews.onclick();
  assert.equal(requests[0].path,'/agentsql/screen-reviews');
  state.manager.setActor({id:2,isAdmin:false});
  assert.ok(requests[0].signal.aborted);
  requests[0].resolve([pending]);await read;
  assert.equal(state.reviews.hidden,true);
  assert.equal(state.panel.hidden,true);
  assert.deepEqual(state.panel.children,[]);
  await state.reviews.onclick();
  assert.equal(requests.length,1);
});

test('submit pins both revisions and a conflict discards the form without retries',async t=>{
  const posts=[];
  const state=await fixture(t,async(path,payload,method)=>{
    if(method==='POST'){posts.push(payload);throw Object.assign(Error('conflict'),{status:409});}
    if(path.endsWith('/link'))return {active:true,revision:5,dashboard_revision:7,viewers:['2'],expires_at:new Date(Date.now()+60000).toISOString()};
    return {dashboard_id:dashboard.id,revision:0,status:'none'};
  });
  state.manager.setActor({id:'42',isAdmin:false});
  await state.owner.onclick();
  const go=state.find(el=>el.textContent==='Request publication');
  await go.onclick();
  assert.equal(posts.length,0);
  state.find(el=>el.tag==='input').value='  daily  ';
  await go.onclick();await go.onclick();
  assert.deepEqual(posts,[{action:'submit',revision:0,dashboard_revision:7,link_revision:5,reason:'daily'}]);
  assert.equal(state.panel.hidden,true);
  assert.match(state.messages.at(-1)[0],/Revision changed/);
});

test('published menu dispatches only to the menu reader and discards old buttons',async t=>{
  const state=await fixture(t,async()=>[{dashboard_id:dashboard.id,name:'West'}]);
  state.manager.setActor({id:2,isAdmin:false});
  await state.menu.onclick();
  const show=state.find(el=>el.textContent==='West');
  show.onclick();state.manager.clear();show.onclick();
  assert.deepEqual(state.opened,[[dashboard.id,'menu']]);
});

test('admin offline requires confirmation and a reason, pins revision and reloads the review',async t=>{
  const posts=[],published={...pending,status:'published'};
  const state=await fixture(t,async(path,data,method)=>{
    if(method==='POST')posts.push({path,data});
    return [{...published,status:posts.length?'offline':'published'}];
  });
  global.window={confirm:()=>false};
  t.after(()=>{delete global.window;});
  state.manager.setActor({id:'1',isAdmin:true});
  await state.reviews.onclick();
  const offline=state.find(el=>el.textContent==='Take offline');
  await offline.onclick();
  state.find(el=>el.tag==='input').value=' Data access removed ';
  await offline.onclick();
  assert.deepEqual(posts,[]);
  window.confirm=()=>true;
  await offline.onclick();await offline.onclick();
  assert.deepEqual(posts,[{path:'/agentsql/screen-reviews/'+dashboard.id,data:{action:'offline',revision:2,reason:'Data access removed'}}]);
  assert.ok(state.find(el=>el.textContent==='Offline'));
  assert.equal(state.find(el=>el.textContent==='Take offline'),undefined);
});
