'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const source=name=>fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/',name),'utf8');
const mod=import('data:text/javascript;base64,'+Buffer.from(source('knowledge.js')).toString('base64'));
const ds='9007199254740994';
const item={id:'east_1',name:'华东',datasource_id:ds,user_ids:['9007199254740993'],term_ids:['31'],example_ids:[]};
const visible=[{id:'east_1',name:'华东'},{id:'west',name:'华西'}];

test('catalog keeps decimal IDs and rejects empty memberships, empty material, duplicates and byte overflow',async()=>{
  const {validLibrary}=await mod;
  assert.ok(validLibrary(item));
  assert.ok(validLibrary({...item,term_ids:[],example_ids:['9223372036854775807']}));
  for(const values of [{id:'east+1'},{name:' '},{name:'数'.repeat(43)},{name:'sales\nteam'},
    {user_ids:[]},{user_ids:['02']},{user_ids:[1]},{datasource_id:'9223372036854775808'},
    {example_ids:['3','3']},{example_ids:null},{term_ids:[]},{term_ids:['0']},
    {term_ids:Array.from({length:101},(_,i)=>String(i+1))}])assert.equal(validLibrary({...item,...values}),false);
});

test('editor only offers enabled materials for the selected source and active users',async()=>{
  const {libraryCandidate:ok}=await mod;
  const record={id:'123',enabled:true,datasource:ds,datasource_ids:[ds]};
  assert.ok(ok('user_ids',{id:'2',status:1},ds));
  assert.ok(!ok('user_ids',{id:'2',status:0},ds));
  assert.ok(ok('term_ids',{...record,datasource_ids:[]},ds));
  for(const field of ['term_ids','example_ids']){
    assert.ok(ok(field,record,ds));
    assert.ok(!ok(field,{...record,enabled:false},ds));
    assert.ok(!ok(field,{...record,advanced_application:11},ds));
    assert.ok(!ok(field,record,'66'));
  }
});

async function mount(api){
  const {setupKnowledge}=await mod;
  const create=(_,textContent)=>({
    children:[],textContent,value:'',classList:{toggle(){}},
    append(...rows){this.children.push(...rows);},
    replaceChildren(...rows){this.children=rows;this.value='';}
  });
  const items=new Map([...source('index.html').matchAll(/id="([^"]+)"/g)].map(([,id])=>[id,create()]));
  const get=id=>{assert.ok(items.has(id),id);return items.get(id);};
  get('datasource').value=ds;get('account-workspace').value='21';
  const state={token:'first',language:'zh-CN',reset:0};
  const picker=get('knowledge-picker');
  const knowledge=setupKnowledge({get,api,node:create,language:()=>state.language,
    sources:()=>[{id:ds,type:'pg'},{id:'27',type:'mysql'},{id:'35',type:'excel'}],
    session:()=>state.token,admin:()=>false,changed(){},resetIntent(){state.reset++;}});
  return {get,picker,state,knowledge,select:id=>{picker.value=id;picker.onchange();}};
}

test('a library stays locked from sending through follow-ups, a new chat resets it',async()=>{
  const {get,picker,state,knowledge:k,select}=await mount(async route=>{
    assert.equal(route,'/knowledge/available/'+ds);
    return visible;
  });
  assert.equal(k.pick(),null);
  assert.equal(await k.load(),true);assert.equal(k.pick(),'');
  select('west');assert.equal(k.pick(),'west');assert.equal(state.reset,1);
  k.freeze(true,false);select('east_1');assert.equal(k.pick(),'west');
  k.freeze(false,true);assert.equal(picker.disabled,true);
  select('east_1');assert.equal(k.pick(),'west');
  state.language='en';k.translate();
  assert.match(get('knowledge-note').textContent,/new chat/);
  assert.equal(await k.load(),true);assert.equal(k.pick(),'');
  assert.equal(await k.load('east_1',true),true);assert.equal(k.pick(),'east_1');
  k.reset();assert.equal(k.pick(),null);assert.equal(picker.children.length,0);
});

test('stale replies cannot repopulate the picker after changing sources, workspace or user',async()=>{
  const replies=[];
  const {get,state,picker,knowledge:k}=await mount(()=>new Promise(resolve=>replies.push(resolve)));
  const first=k.load();
  get('datasource').value='27';
  const second=k.load('west',true);
  replies[1]([visible[1]]);assert.equal(await second,true);
  replies[0]([visible[0]]);assert.equal(await first,false);
  assert.equal(picker.children.length,2);assert.equal(k.pick(),'west');
  const third=k.load();
  state.token='next';
  replies[2](visible);assert.equal(await third,false);
  assert.equal(k.pick(),null);
  const fourth=k.load();
  get('account-workspace').value='22';
  replies[3](visible);assert.equal(await fourth,false);
  assert.equal(k.pick(),null);
});

test('a revoked binding, duplicate IDs or transport failure never silently select default',async()=>{
  for(const result of [[],[visible[0],visible[0]],null]){
    const {get,knowledge:k}=await mount(async()=>{if(result===null)throw new Error('offline');return result;});
    assert.equal(await k.load('west',true),false);
    assert.equal(k.pick(),null);
    assert.match(get('knowledge-note').textContent,/失败/);
  }
});

test('file sources and non-admin views do not read the catalog',async()=>{
  let hits=0;
  const {get,knowledge:k}=await mount(()=>{hits++;});
  get('datasource').value='35';
  assert.equal(await k.load(),true);assert.equal(k.pick(),'');assert.equal(get('knowledge-box').hidden,true);
  assert.equal(await k.load('west',true),false);
  k.enable();assert.equal(get('knowledge-admin').hidden,true);
  assert.equal(hits,0);
});

test('native question wires the selection at chat creation and preserves backend ownership thereafter',()=>{
  const app=source('app.js');
  assert.match(app,/api\('\/chat\/start'.*knowledge_id:library/);
  assert.match(app,/chat\.knowledge_id\|\|''\)!==library/);
  assert.match(app,/body:JSON\.stringify\(\{chat_id:chatID,question\}\)/);
  assert.match(app,/if\(library&&metric\)/);
  assert.match(app,/knowledge\.load\(chat\.knowledge_id\|\|'',true\)/);
  assert.doesNotMatch(source('knowledge.js'),/innerHTML|outerHTML|localStorage|sessionStorage|console\.|document\.cookie/);
});
