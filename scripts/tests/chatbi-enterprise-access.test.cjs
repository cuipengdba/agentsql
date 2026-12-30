const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const read = file=>fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/',file),'utf8');
const mod = import('data:text/javascript;base64,'+Buffer.from(read('enterprise-access.js')).toString('base64'));
const uid='9007199254740993', ds='9007199254740999';
const policy=()=>({
  departments:[{id:'sale',name:'销售',parent_id:''},{id:'north',name:'北区',parent_id:'sale'}],
  roles:[{id:'lead',name:'业务主管'}],
  members:[{user_id:uid,person_key:'staff1',department_id:'sale',role_ids:['lead']},
    {user_id:'8',person_key:'staff2',department_id:'north',role_ids:[]}],
  resources:['orders','lines'].map(id=>({id,datasource_id:ds,schema:'public',table:id,owner_column:'employee',department_column:'branch'})),
  grants:[{subject_type:'subtree',subject_id:'sale',scope:'subtree',resource_ids:['orders','lines']}]
});
const initial=()=>({revision:12,policy:policy()});
const preview=()=>({revision:12,digest:'test-only-proof',removed:1,affected_users:1,
  changes:[{user_id:'7',resource_id:'legacy',change:'removed',before_scope:'self',before_count:1,after_scope:'',after_count:0}],
  decisions:[uid,'8'].flatMap(user_id=>['orders','lines'].map(resource_id=>({user_id,resource_id,scope:'subtree',value_count:user_id===uid?2:1})))});

test('admin navigation and assets are local, hidden by default and cleared at identity changes',()=>{
  const html=read('index.html'),app=read('app.js');
  assert.match(html,/id="enterprise-nav"[^>]*hidden/);
  assert.match(html,/id="enterprise-access" hidden/);
  assert.match(html,/\.\/ui\/enterprise-access\.css/);
  assert.match(app,/enterprise\.setAdmin\(user\.isAdmin===true&&workspaces\.some/);
  assert.match(app,/function hideModels\(\)\{permissions\.hide\(\);enterprise\.hide\(\);/);
  assert.match(app,/if\(enterprise\.visible\(\)\)showQA\(\)/);
  assert.doesNotMatch(read('enterprise-access.js'),/innerHTML|outerHTML|localStorage|sessionStorage|console\.|document\.cookie/);
});

test('member lookup accepts browser-safe numbers and preserves large string IDs',async()=>{
  const {memberLookupID}=await mod;
  assert.equal(memberLookupID(2),'2');
  assert.equal(memberLookupID(uid),uid);
  for(const v of [Number.MAX_SAFE_INTEGER+1,1.5,0,'01',null,'9223372036854775808']){
    assert.equal(memberLookupID(v),'');
  }
});

test('paste keeps exact 64-bit identity strings and never guesses missing cells',async()=>{
  const {parseDirectory,policyIssue}=await mod;
  const p=policy();
  const rows=parseDirectory('members','\uFEFFuser_id,department_id,person_key,role_ids\r\n'+uid+',sale,staff1,lead\r\n8,north,staff2,');
  assert.deepEqual(rows,p.members);
  assert.deepEqual(parseDirectory('departments','sale\t销售\t\nnorth\t北区\tsale'),p.departments);
  assert.deepEqual(parseDirectory('resources','orders,'+ds+',public,orders,employee,branch'),p.resources.slice(0,1));
  assert.throws(()=>parseDirectory('members','7,unknown'),/format/);
  assert.throws(()=>parseDirectory('members','1,team,=formula,role'),/format/);
  assert.throws(()=>parseDirectory('roles','r,"ambiguous,quoted"'),/format/);
  assert.throws(()=>parseDirectory('roles','a,b\n'.repeat(102)),/limit/);
  assert.equal(policyIssue({...p,members:[...p.members,...rows]}),'duplicate');
});

test('referential integrity, hierarchy depth, identifiers and isolation columns',async()=>{
  const {policyIssue}=await mod;
  assert.equal(policyIssue(policy()),'');
  for(const [mutate,expected] of [
    [p=>p.departments[0].parent_id='north','tree'],[p=>p.departments[0].parent_id='missing','tree'],
    [p=>p.members[1].person_key='staff1','duplicate'],[p=>p.members[1].user_id='9223372036854775808','member'],
    [p=>p.members[1].user_id=8,'member'],[p=>p.members[0].role_ids=['lead','lead'],'member'],
    [p=>p.members[0].role_ids=['missing'],'member'],[p=>p.roles[0].id='x y','key'],
    [p=>p.resources[0].schema='s.s','table'],[p=>p.resources[0].owner_column='branch','table'],
    [p=>p.resources[0].department_column='','column'],[p=>p.resources.pop(),'reference'],
    [p=>p.grants[0].subject_type='unknown','reference'],[p=>p.grants[0].resource_ids=[],'reference']
  ]) {
    const sample=policy(); mutate(sample);
    assert.equal(policyIssue(sample),expected);
  }
  const deep=policy();
  for(let i=1;i<=16;i++)deep.departments.push({id:'d'+i,name:'D',parent_id:i===1?'sale':'d'+(i-1)});
  assert.equal(policyIssue(deep),'tree');
});

test('selection and row scope are independent, overlap is deduplicated and conflicting scopes stop review',async()=>{
  const {reviewDraft}=await mod;
  const state=initial();
  const first=reviewDraft(state);
  assert.equal(first.expected.size,4);
  assert.equal(first.expected.get(uid+'/orders').count,2);
  assert.equal(first.expected.get('8/orders').count,1);
  for(const [subject_type,subject_id] of [['user',uid],['department','sale'],['role','lead']]) {
    state.policy.grants.push({subject_type,subject_id,scope:'subtree',resource_ids:['orders']});
    assert.equal(reviewDraft(state).expected.size,4);
  }
  state.policy.grants.at(-1).scope='self';
  assert.deepEqual(reviewDraft(state),{issue:'conflict',pair:uid+'/orders'});
  state.policy.members[0].role_ids=[];
  assert.equal(reviewDraft(state).issue,'unmatched');
  state.policy.grants=[];
  assert.equal(reviewDraft(state).expected.size,0);
});

test('expanded totals and the complete commit body are bounded',async()=>{
  const {reviewDraft}=await mod;
  const s=initial();
  s.policy.members=Array.from({length:100},(_,i)=>({user_id:String(i+1),person_key:'p'+i,department_id:'sale',role_ids:[]}));
  assert.equal(reviewDraft(s).expected.size,200);
  s.policy.resources[0].datasource_id='16';
  assert.equal(reviewDraft(s).issue,'expanded');
  s.policy.resources=Array.from({length:11},(_,i)=>({...s.policy.resources[1],id:'r'+i,table:'t'+i}));
  s.policy.grants[0].resource_ids=s.policy.resources.map(r=>r.id);
  assert.equal(reviewDraft(s).issue,'expanded');
  s.policy.roles=Array.from({length:20},(_,i)=>({id:'role'+String(i).padStart(50,'0'),name:'r'}));
  s.policy.members.forEach(m=>m.role_ids=s.policy.roles.map(r=>r.id));
  assert.equal(reviewDraft(s).issue,'size');
});

function node(tag,textContent='',className='') {
  return {tag,tagName:tag.toUpperCase(),textContent,className,children:[],classList:{add(){},remove(){}},
    append(...children){this.children.push(...children);},replaceChildren(...children){this.children=children;},
    setAttribute(name,value){this[name]=value;},focus(){},hidden:false,disabled:false};
}
const all=el=>[el,...el.children.flatMap(all)];
async function form() {
  const {setupEnterpriseAccess}=await mod;
  const root=node('section'), nav=node('button'), workspace=node('select');
  workspace.value='1';
  const state={admin:true,session:'first',calls:[],root,workspace,nav};
  const api=async(route,body,method,signal)=>{
    state.calls.push({route,body:structuredClone(body),method,signal});
    if(route.endsWith('/preview'))return state.onPreview?state.onPreview():preview();
    if(route.endsWith('/commit'))return state.onCommit?state.onCommit():{...initial(),revision:13};
    return initial();
  };
  const manager=setupEnterpriseAccess({get:id=>({'enterprise-access':root,'enterprise-nav':nav,'account-workspace':workspace})[id],
    api,node,canOpen:()=>state.admin,session:()=>state.session,sources:()=>[],language:()=>state.lang||'en'});
  state.button=name=>all(root).find(n=>n.tag==='button'&&n.textContent===name);
  state.confirm=()=>{const el=all(root).find(e=>e.type==='checkbox');el.checked=true;el.onchange();};
  state.text=()=>all(root).map(n=>n.textContent).join(' ');
  state.manager=manager;
  manager.setAdmin(true);
  await manager.show();
  return state;
}

test('explicit preview, opt-in, commit once and verify the new revision',async()=>{
  const f=await form();
  await f.button('Review').onclick();
  assert.equal(f.button('Apply policy').disabled,true);
  await f.button('Apply policy').onclick();
  assert.equal(f.calls.length,2);
  f.confirm();
  assert.equal(f.button('Apply policy').disabled,false);
  const apply=f.button('Apply policy');
  await Promise.all([apply.onclick(),apply.onclick()]);
  assert.equal(f.calls.length,3);
  assert.equal(f.calls.at(-1).route,'/enterprise/access/commit');
  assert.deepEqual(f.calls.at(-1).body,{...initial(),digest:'test-only-proof',confirm_workspace_lock:true});
  assert.match(f.text(),/Revision 13/);
  assert.doesNotMatch(f.text(),/test-only-proof/);
});

test('no confirmation after malformed, stale, incomplete or widened previews',async()=>{
  for(const change of [p=>p.digest='',p=>p.revision++,p=>p.decisions.pop(),p=>p.decisions.push(p.decisions[0]),
    p=>p.decisions[0].user_id=7,p=>p.decisions[0].scope='department',p=>p.decisions[0].value_count++]) {
    const f=await form();
    f.onPreview=()=>{const p=preview();change(p);return p;};
    await f.button('Review').onclick();
    assert.equal(f.button('Apply policy'),undefined);
    assert.match(f.text(),/Incomplete/);
    assert.equal(f.button('Review').disabled,true);
  }
});

test('discard late responses after workspace, identity, navigation and privilege changes',async()=>{
  for(const change of [f=>f.workspace.value='2',f=>f.session='changed',f=>f.manager.hide(),
    f=>{f.admin=false;f.manager.setAdmin(false);assert.equal(f.nav.hidden,true);}]) {
    const f=await form();
    let finish;
    f.onPreview=()=>new Promise(resolve=>{finish=resolve;});
    const task=f.button('Review').onclick();
    change(f);finish(preview());await task;
    assert.equal(f.button('Apply policy'),undefined);
    assert.equal(f.calls.length,2);
  }
});

test('conflict and unknown commit results require reload, never retry a write automatically',async()=>{
  for(const [status,message] of [[409,/Reload and review/],[503,/result unknown/]]) {
    const f=await form();
    await f.button('Review').onclick();f.confirm();
    f.onCommit=()=>{throw Object.assign(new Error('private detail'),{status});};
    const old=f.button('Apply policy');
    await old.onclick();await old.onclick();
    assert.equal(f.calls.length,3);
    assert.match(f.text(),message);
    assert.doesNotMatch(f.text(),/private detail/);
    assert.equal(f.button('Review').disabled,true);
  }
});

test('templates resolve for every referenced grant and reject mixed or dangling assignments',async()=>{
  const {reviewDraft,policyIssue}=await mod;
  const state=initial(),p=state.policy;
  p.templates=[{id:'sales',name:'Sales',scope:'subtree',resource_ids:['orders','lines']}];
  p.grants=[{subject_type:'role',subject_id:'lead',template_id:'sales'}];
  assert.equal(policyIssue(p),'');
  assert.equal(reviewDraft(state).expected.size,2);
  assert.equal(reviewDraft(state).expected.get(uid+'/orders').count,2);
  p.templates[0].scope='self';
  assert.deepEqual(reviewDraft(state).expected.get(uid+'/orders'),{scope:'self',count:1});
  for(const extra of [{scope:'self'},{resource_ids:[]},{template_id:'missing'}]) {
    assert.equal(policyIssue({...p,grants:[{...p.grants[0],...extra}]}),'templateReference');
  }
  assert.equal(policyIssue({...p,templates:[]}),'templateReference');
  assert.equal(policyIssue({...p,templates:[...p.templates,...p.templates]}),'duplicate');
  p.resources[0].owner_column='';
  assert.equal(policyIssue(p),'column');
  assert.equal(policyIssue({...p,templates:new Array(129)}),'templateLimit');
  assert.equal(policyIssue(policy()),'');
});

test('impact uses server changes, including moves with identical scope and number of keys',async()=>{
  const {reviewDraft,impactMatches}=await mod;
  const {expected}=reviewDraft(initial());
  const change={user_id:uid,resource_id:'orders',change:'changed',before_scope:'subtree',before_count:2,after_scope:'subtree',after_count:2};
  const added={...change,resource_id:'lines',change:'added',before_scope:'',before_count:0};
  const removed=preview().changes[0];
  const valid={changes:[change,added,removed],affected_users:2};
  assert.equal(impactMatches(valid,expected),true);
  assert.equal(impactMatches({...valid,affected_users:1},expected),false);
  assert.equal(impactMatches({...valid,changes:[...valid.changes,added]},expected),false);
  for(const field of [{after_count:1},{after_scope:'self'},{before_count:0},{user_id:8},{change:'unexpected'}]) {
    assert.equal(impactMatches({changes:[{...change,...field}],affected_users:1},expected),false);
  }
});

test('missing impact cannot be submitted, and a template reference cannot be partially revoked',async()=>{
  const f=await form();
  f.onPreview=()=>({...preview(),changes:undefined});
  await f.button('Review').onclick();
  assert.equal(f.button('Apply policy'),undefined);
  assert.equal(f.button('Review').disabled,true);
  assert.match(f.text(),/Incomplete/);
  const js=read('enterprise-access.js');
  assert.match(js,/remove\.disabled=count>0/);
  assert.match(js,/if \(g\.template_id\) \{ targets\.append\(node\('span',text\)\); continue; \}/);
});

test('transfer path follows the ancestor and never exports actual identity or old results',async()=>{
  const {sourcePath,enterpriseRetest}=await mod;
  const p=policy();
  p.grants=[{subject_type:'subtree',subject_id:'sale',scope:'self',resource_ids:['orders']}];
  const user=p.members[1].user_id;
  const path=sourcePath(p,{user_id:user,scope:'self',resource_id:'orders'});
  assert.deepEqual(path[0].path,['north','sale']);
  const plan=enterpriseRetest([{user_id:user,state:'transfer',own_cards:['private-card']},{state:'same'}],2);
  assert.equal(plan.cases.length,1);assert.equal(plan.cases[0].expected,null);
  assert.deepEqual(plan.cases[0].channels,['qa','bi']);
  assert.ok(!JSON.stringify(plan).includes(user)&&!JSON.stringify(plan).includes('private-card'));
});
