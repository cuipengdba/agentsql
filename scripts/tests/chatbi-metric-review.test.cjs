const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const read=name=>fs.readFileSync(path.resolve(__dirname,'../../internal/chatbi/ui',name),'utf8');
const moduleURL=text=>'data:text/javascript;base64,'+Buffer.from(text).toString('base64');
const reviewURL=moduleURL(read('metric-review.js'));
const helper=import(reviewURL);
const editor=import(moduleURL(read('managed-metrics.js').replace("'./metric-review.js'",JSON.stringify(reviewURL))));
const markup=read('index.html');
const active={name:'Orders',description:'Gross',schema:'public',table:'orders',column:'amount',
  aggregate:'sum',verified_questions:['Gross?', 'What is the total?']};
const history={...active,name:'Order count',column:'',aggregate:'count',verified_questions:['How many?']};
const draft={...active,name:'Regional average',aggregate:'avg',description:'Average amount',
  dimension:{schema:'public',table:'region',name:'label'},
  join:{fact_column:'region_id',lookup_key:{schema:'public',table:'region',name:'id'}},
  verified_questions:['What is the total?', 'By region?']};
const example=()=>({id:'9007199254740993',datasource:'99',revision:8,active_version:1,
  versions:[{version:1,definition:active},{version:2,definition:history}],draft});
const itemPath='/agentsql/metrics/'+example().id;
const click=el=>el.onclick();

function node(tag,text='',cls=''){
  const events=new Map();
  return {tag,textContent:text,className:cls,classList:{toggle(){}},value:'',children:[],open:false,
    dataset:{},disabled:false,focused:false,hidden:false,required:false,
    get selectedOptions(){return this.children.filter(child=>child.value===this.value);},
    append(...items){
      for(const child of items){
        this.children.push(child);
        if(this.children.length===1 && child.tag==='option')this.value=child.value;
      }
    },
    replaceChildren(){this.children=[];this.value='';},
    addEventListener(type,callback){events.set(type,callback);},
    emit(type){events.get(type)?.();},
    reset(){},closest(){return {};},focus(){this.focused=true;},
    showModal(){assert.equal(this.open,false);this.open=true;},
    close(){this.open=false;this.onclose?.();}
  };
}
const flatten=el=>[el.textContent,...el.children.map(flatten)].join(' ');
async function fixture(initial=example(),dialect='pg'){
  const {addMetricReviewLabels}=await helper;
  const {setupManagedMetrics}=await editor;
  const labels={en:{},'zh-CN':{}};
  addMetricReviewLabels(labels);
  const t=key=>labels.en[key]||key;
  for(const name of Object.keys(labels.en))assert.ok(labels['zh-CN'][name]);
  const elements=new Map([...markup.matchAll(/\bid="([^"]+)"/g)].map(match=>[match[1],node('element')]));
  const $=id=>{assert.ok(elements.has(id),id);return elements.get(id);};
  $('account-workspace').value='1';
  const state={session:'first',allowed:true,value:structuredClone(initial),calls:[],refreshes:0};
  const api=async(route,body,method='GET')=>{
    state.calls.push({route,body:structuredClone(body),method});
    if(state.intercept){
      const response=state.intercept(method,body);
      if(response!==undefined)return response;
    }
    if(method==='GET'){
      assert.equal(route,itemPath);
      return structuredClone(state.value);
    }
    if(method==='PUT'){
      assert.equal(route,'/agentsql/metrics');
      if(!state.value)state.value={id:example().id,datasource:body.datasource,active_version:0,versions:[],revision:0};
      assert.equal(body.revision,state.value.revision);
      state.value.draft=structuredClone(body.definition);
    }else{
      assert.equal(method,'POST');assert.equal(route,itemPath+'/activate');
      assert.equal(body.revision,state.value.revision);
      if(body.restore_version)state.value.active_version=body.restore_version;
      else{
        state.value.active_version=state.value.versions.length+1;
        state.value.versions.push({version:state.value.active_version,definition:state.value.draft});
        delete state.value.draft;
      }
    }
    state.value.revision++;
    return structuredClone(state.value);
  };
  const metrics=setupManagedMetrics({api,t,node,get:$,canEdit:()=>state.allowed,session:()=>state.session,
    refresh:async()=>{state.refreshes++;if(state.refreshError)throw new Error('list unavailable');}});
  const open=()=>metrics.open(state.value?{id:state.value.id,datasource:'99'}:null,
    [{id:'99',name:'Sales',type:dialect}]);
  await open();
  state.calls=[];
  return Object.assign(state,{$,t,open,
    status:()=>$('metric-status').textContent,
    dialog:$('metric-review-dialog'),
    rows:()=>flatten($('metric-review-rows')),
    notes:()=>flatten($('metric-review-notes')),
    restore:()=>click($('metric-versions').children[1].children.at(-1)),
    publish:()=>click($('metric-publish')),confirm:()=>click($('metric-review-confirm')),
    save:()=>$('metric-form').onsubmit({preventDefault(){}}),
    edit:(field,value)=>{$('metric-'+field).value=value;$('metric-form').emit('input');}
  });
}

test('preview compares the active definition with the saved draft and posts only after a second read',async()=>{
  const f=await fixture();
  f.publish();
  assert.equal(f.dialog.open,true);
  assert.equal(f.calls.length,0);
  assert.match(f.$('metric-review-current').textContent,/v1/);
  assert.match(f.$('metric-review-next').textContent,/Saved draft .*v3/);
  assert.match(f.$('metric-review-meta').textContent,/Revision 8/);
  for(const value of ['metricSum','metricAvg','public.region.label','public.orders.region_id = public.region.id','Gross?','By region?']){
    assert.ok(f.rows().includes(value),value);
  }
  assert.match(f.notes(),/Added · By region\?/);
  assert.match(f.notes(),/Removed · Gross\?/);
  assert.match(f.notes(),/more than once/);
  assert.ok(f.$('metric-review-back').focused);
  await f.confirm();
  assert.deepEqual(f.calls.map(c=>[c.method,c.route]),[['GET',itemPath],['POST',itemPath+'/activate']]);
  assert.deepEqual(f.calls[1].body,{revision:8,restore_version:0});
  assert.equal(f.value.active_version,3);
  assert.equal(f.value.draft,undefined);
  assert.equal(f.refreshes,1);
  assert.equal(f.$('metric-publish').disabled,true);
});

test('restore targets history instead of the saved draft, keeps it intact and never publishes it',async()=>{
  const f=await fixture();
  f.restore();
  assert.match(f.rows(),/Order count/);
  assert.doesNotMatch(f.rows(),/Regional average/);
  assert.match(f.notes(),/keeps the saved draft/);
  assert.match(f.$('metric-review-next').textContent,/v2/);
  await f.confirm();
  assert.deepEqual(f.calls.at(-1).body,{revision:8,restore_version:2});
  assert.equal(f.value.active_version,2);
  assert.deepEqual(f.value.draft,draft);
  f.publish();
  assert.match(f.$('metric-review-current').textContent,/v2/);
  assert.match(f.$('metric-review-next').textContent,/v3/);
});

test('all draft fields block activation when unsaved, including programmatic edits',async()=>{
  for(const field of ['source','name','description','schema','table','column','aggregate','join-fact',
    'join-schema','join-table','join-key','group-schema','group-table','group-column','questions']){
    const f=await fixture();
    f.edit(field,'changed');
    assert.ok(f.$('metric-publish').disabled,field);
    assert.ok(f.$('metric-versions').children[1].children.at(-1).disabled,field);
    f.publish();f.restore();await f.confirm();
    assert.equal(f.dialog.open,false);assert.deepEqual(f.calls,[]);
    assert.match(f.$('metric-review-state').textContent,/Unsaved edits/);
  }
  const f=await fixture();
  f.$('metric-name').value='not saved';
  f.publish();await f.confirm();
  assert.deepEqual(f.calls,[]);
});

test('save uses the current revision and a new review after saving uses the acknowledged revision',async()=>{
  const f=await fixture();
  f.edit('name','Edited average');
  await f.save();
  assert.equal(f.calls[0].body.revision,8);
  assert.equal(f.$('metric-publish').disabled,false);
  f.publish();assert.match(f.rows(),/Edited average/);
  await f.confirm();
  assert.deepEqual(f.calls.at(-1).body,{revision:9,restore_version:0});
});

test('cancel and Escape close only the review without requests or losing form values',async()=>{
  const f=await fixture();
  f.publish();click(f.$('metric-review-back'));await f.confirm();
  f.restore();f.dialog.oncancel({preventDefault(){}});await f.confirm();
  assert.equal(f.dialog.open,false);
  assert.ok(f.$('metric-dialog').open);
  assert.equal(f.$('metric-name').value,draft.name);
  assert.deepEqual(f.calls,[]);
});

test('a changed revision, scope, active definition, draft or historical target stops before POST',async()=>{
  for(const change of [v=>v.revision++,v=>v.id='900',v=>v.datasource='88',v=>v.active_version=2,
    v=>v.versions[0].definition.column='other',v=>v.draft.aggregate='max',v=>v.draft.verified_questions.reverse(),
    v=>v.versions[1].definition.name='Other count']){
    const f=await fixture();
    f.restore();change(f.value);await f.confirm();
    assert.deepEqual(f.calls.map(x=>x.method),['GET']);
    assert.equal(f.dialog.open,false);assert.ok(f.$('metric-publish').disabled);
    assert.match(f.status(),/changed or is unavailable/);
    f.publish();await f.confirm();assert.equal(f.calls.length,1);
  }
});

test('a failure reading the reviewed snapshot never writes, and a later explicit review can retry',async()=>{
  const f=await fixture();
  f.intercept=()=>Promise.reject(new Error('disconnected'));
  f.publish();await f.confirm();
  assert.match(f.status(),/Nothing was submitted/);
  assert.deepEqual(f.calls.map(x=>x.method),['GET']);
  delete f.intercept;
  f.publish();await f.confirm();
  assert.deepEqual(f.calls.map(x=>x.method),['GET','GET','POST']);
});

test('a 409 after the reread or lost write acknowledgement cannot silently retry',async()=>{
  for(const [status,pattern] of [[409,/changed or is unavailable/],[403,/Access denied/],[500,/unconfirmed/],
    [undefined,/unconfirmed/],['invalid',/unconfirmed/]]){
    const f=await fixture();
    f.intercept=method=>method!=='POST'?undefined:status==='invalid'?{}:Promise.reject({status});
    f.publish();await f.confirm();await f.confirm();f.publish();await f.save();
    assert.deepEqual(f.calls.map(c=>c.method),['GET','POST']);
    assert.match(f.status(),pattern);
    assert.equal(f.refreshes,0);
    assert.equal(f.$('metric-save').disabled,true);
  }
});

test('only one request can be in flight and a late response cannot approve a changed form or session',async()=>{
  for(const change of [f=>f.edit('name','changed'),f=>f.session='second',f=>f.allowed=false,
    f=>f.$('account-workspace').value='2',f=>f.$('metric-dialog').close()]){
    let resolve;
    const f=await fixture();
    f.intercept=()=>new Promise(done=>{resolve=done;});
    f.publish();const saving=f.confirm();await f.confirm();await f.save();
    change(f);
    resolve(structuredClone(f.value));await saving;
    assert.deepEqual(f.calls.map(x=>x.method),['GET']);
  }
});

test('a draft edited during save is not replaced or silently published by a late acknowledgement',async()=>{
  let release;
  const f=await fixture();
  f.intercept=()=>new Promise(resolve=>{release=resolve;});
  const saving=f.save();f.publish();await f.confirm();await f.save();
  f.edit('name','still editing');
  release({...f.value,revision:9});await saving;
  assert.deepEqual(f.calls.map(x=>x.method),['PUT']);
  assert.match(f.status(),/unconfirmed/);
  assert.ok(f.$('metric-publish').disabled);
  assert.equal(f.$('metric-name').value,'still editing');
});

test('first publication supports MySQL and a subsequent list refresh failure is not a write failure',async()=>{
  const f=await fixture(null,'mysql');
  f.edit('name','Count');f.edit('schema','shop');f.edit('table','orders');f.edit('aggregate','count');
  await f.save();f.publish();
  assert.match(f.$('metric-review-current').textContent,/Not yet published/);
  assert.match(f.$('metric-review-next').textContent,/v1/);
  f.refreshError=true;await f.confirm();
  assert.equal(f.value.active_version,1);
  assert.match(f.status(),/change was confirmed/);
  assert.equal(f.$('metric-publish').disabled,true);
});

test('no arbitrary HTML, no current-version restore, no missing draft or choice past the version limit',async()=>{
  const {metricReview}=await helper;
  const item=example();item.draft.name='<untrusted>';
  const f=await fixture(item);f.publish();
  assert.match(f.rows(),/<untrusted>/);
  assert.equal(metricReview(item,1),null);
  assert.equal(metricReview(item,3),null);
  assert.equal(metricReview({...item,draft:undefined},0),null);
  const full={...item,versions:Array.from({length:50},(_,i)=>({version:i+1,definition:active}))};
  assert.equal(metricReview(full,0),null);
  assert.ok(metricReview(full,2));
  assert.doesNotMatch(read('metric-review.js'),/innerHTML/);
});


test('the metric labels load before the first translation for a URL-selected language',()=>{
  const text=read('app.js');
  const initial=text.indexOf('));translate();');
  assert.ok(initial>0);
  for(const marker of ['addMetricReviewLabels(copy);','metricPicker:','metricPublish:']){
    assert.ok(text.indexOf(marker)>0 && text.indexOf(marker)<initial,marker);
  }
});

test('a changed draft cannot replace the reviewed draft even if the numeric revision is repeated',async()=>{
  const f=await fixture();f.publish();
  f.value.draft.dimension.name='region_name';
  await f.confirm();
  assert.deepEqual(f.calls.map(c=>c.method),['GET']);
  assert.ok(f.$('metric-publish').disabled);
  click(f.$('metric-close'));await f.open();
  assert.equal(f.$('metric-publish').disabled,false);
  f.publish();
  assert.match(f.rows(),/public.region.region_name/);
});
