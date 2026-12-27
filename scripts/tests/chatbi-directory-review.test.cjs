const test=require('node:test');
const assert=require('node:assert/strict');
const path=require('node:path');
const mod=import('data:text/javascript;base64,'+
  require('node:fs').readFileSync(path.join(__dirname,'../../internal/chatbi/ui/directory-review.js')).toString('base64'));

async function fixture(api,overrides={},lang='zh-CN'){
  const {addDirectoryReview}=await mod;
  const node=(tag,textContent='',className='')=>({
    tag,textContent,className,children:[],attributes:{},
    setAttribute(k,v){this.attributes[k]=v;},
    append(...items){this.children.push(...items);for(const item of items)item.parent=this;},
    remove(){this.parent.children=this.parent.children.filter(x=>x!==this);},
    replaceChildren(...items){this.children=[];this.append(...items);},
  });
  const article=node('article'),actions=node('div'),receipts=[];
  let active=true,refreshed=0;
  const user={account:'staff',id:'9007199254740995',origin:0,status:1,...overrides};
  addDirectoryReview({article,actions,user,node,lang,active:()=>active,api,
    refresh:async()=>{refreshed++;},receipt:msg=>receipts.push(msg)});
  article.append(actions);
  function all(root){return [root,...root.children.flatMap(all)];}
  const find=text=>all(article).find(x=>x.textContent===text);
  const click=text=>{const button=find(text);assert.ok(button,text);assert.ok(!button.disabled);return button.onclick();};
  return {find,click,receipts,close:()=>{active=false;},count:()=>refreshed,
    text:()=>all(article).map(item=>item.textContent).join(' ')};
}
function reply(mode='enroll',extra={}){
  return {mode,applied:false,review:'not-for-display',expires_at:Math.ceil(Date.now()/1000)+120,
    user:{user_id:'9007199254740995',action:mode==='enroll'?'enroll':'disable',subject_ref:'1234abcd',
      sources:[{workspace_id:'2',datasource_id:'3'}]},...extra};
}
test('one account preview and explicit confirmation with no identity supplied by the client',async()=>{
  const calls=[];
  const f=await fixture(async(path,body)=>{calls.push([path,body]);return reply('enroll',{applied:path.endsWith('/apply')});});
  await f.click('核对人员关联');assert.equal(calls.length,0);
  await f.click('预览关联');assert.match(f.text(),/1234abcd/);assert.doesNotMatch(f.text(),/not-for-display/);
  assert.deepEqual(calls,[['/agentsql/directory/9007199254740995/enroll/preview',{}]]);
  await f.click('确认关联此人');
  assert.deepEqual(calls[1],['/agentsql/directory/9007199254740995/enroll/apply',{review:'not-for-display'}]);
  assert.equal(f.count(),1);assert.match(f.receipts[0],/已关联/);
});
test('ineligible accounts have no action; manual reviews cannot submit',async()=>{
  for(const u of [{isAdmin:true},{origin:1},{id:'1'},{status:0}])assert.equal((await fixture(null,u)).text().trim(),'');
  for(const reason of ['duplicate_name','ambiguous_owner','source_unavailable']){
    const plan=reply();plan.user.action='review';plan.user.reason=reason;
    const f=await fixture(async()=>plan);await f.click('核对人员关联');await f.click('预览关联');
    assert.ok(!f.find('确认关联此人'));assert.match(f.text(),/人工核对|目录暂时不可用/);
  }
});
test('discard stale preview on mode switch, close and actor change',async()=>{
  let resolve;
  const f=await fixture(path=>path.includes('enroll')?new Promise(r=>{resolve=r;}):reply('sync'));
  await f.click('核对人员关联');const slow=f.click('预览关联');await f.click('检查是否应停用');resolve(reply());await slow;
  assert.ok(!f.find('确认关联此人'));assert.ok(f.find('确认停用此账号'));
  const next=f.click('预览关联');await f.click('收起');resolve(reply());await next;
  assert.ok(!f.find('确认关联此人'));
  await f.click('核对人员关联');const last=f.click('预览关联');f.close();resolve(reply());await last;
  assert.ok(!f.find('确认关联此人'));
});
test('expired or changed review requires a fresh preview',async()=>{
  const f=await fixture(async()=>reply('enroll',{expires_at:1}));await f.click('核对人员关联');await f.click('预览关联');
  assert.ok(!f.find('确认关联此人'));assert.match(f.text(),/已过期/);
  const g=await fixture(async path=>{if(path.endsWith('/apply'))throw {status:409};return reply('sync');},{},'en');
  await g.click('Review identity');await g.click('Check suspension');await g.click('Suspend this account');
  assert.match(g.text(),/Review expired/);assert.ok(!g.find('Suspend this account'));assert.equal(g.count(),0);
});
test('unknown response after confirmation never retries or reports success',async()=>{
  let submits=0;
  const f=await fixture(async path=>{if(path.endsWith('/apply')){submits++;throw new Error('lost response');}return reply();});
  await f.click('核对人员关联');await f.click('预览关联');
  const confirm=f.find('确认关联此人');
  await Promise.all([confirm.onclick(),confirm.onclick()]);
  assert.match(f.text(),/未收到提交回执/);assert.equal(submits,1);assert.equal(f.receipts.length,0);
});
