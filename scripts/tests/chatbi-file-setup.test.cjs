const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const source=fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/file-setup.js'));
const mod=import('data:text/javascript;base64,'+source.toString('base64'));

const initial={mode:'none',ready:false,gateway:true,admin:true,files:[],choices:[]};
const sheet={id:'9007199254740995',name:'个人报表',sheets:[{name:'订单',examples:['总计多少条数据']}]};
async function fixture(api){
  const {setupFileWorkspace}=await mod;
  function node(tag,textContent='',className=''){
    return {tag,textContent,className,value:'',children:[],classList:{toggle(){},add(){}},
      setAttribute(){},reset(){},focus(){},querySelectorAll(){return [];},querySelector(){return {};},
      append(...children){
        this.children.push(...children);
        if(tag==='select'&&!this.value)this.value=children[0]?.value;
      },
      replaceChildren(...children){this.children=[];this.value='';this.append(...children);},
      find(id){if(this.id===id)return this;for(const c of this.children){const found=c.find(id);if(found)return found;}}
    };
  }
  const root=node('section');
  for(const id of ['source-import-form','file-workbench','file-setup','file-state','file-status','file-refresh','account-workspace','source-import','import-description','import-save']){
    root.append(Object.assign(node('div'),{id}));
  }
  const get=id=>root.find(id);
  get('account-workspace').value='1';
  const panel=setupFileWorkspace({node,get,api,session:()=>'current',language:()=>'zh-CN',clearPreview(){}});
  return {panel,get};
}

test('unavailable or restricted destinations never expose a personal fallback',async()=>{
  for(const flag of [{admin:false},{enterprise:true},{gateway:false},
      {mode:'managed',configured:true,binding:true,provisioner:false},
      {mode:'managed',binding:false,provisioner:false}]){
    const {panel,get}=await fixture(async()=>({...initial,...flag}));
    await panel.load();
    assert.equal(panel.mode(),'');
    assert.equal(get('source-import-form').hidden,true);
    assert.equal(get('file-initialize'),undefined);
    assert.ok(get('file-status').textContent);
  }
});

test('managed initialization pins the selected string ID without a downgrade',async()=>{
  const id='9007199254740997';
  const {panel,get}=await fixture(async(url,input)=>{
    assert.equal(url,'/agentsql/files/setup');
    if(!input)return {...initial,choices:[{id,name:'文件库'}]};
    assert.deepEqual(input,{mode:'managed',datasource:id});
    return {...initial,...input,ready:true,binding:true,provisioner:true,configured:false};
  });
  await panel.load();
  get('file-mode').value=id;
  assert.equal(await panel.initialize(),true);
  assert.equal(panel.mode(),'managed');
  assert.equal(get('file-initialize'),undefined);
  assert.equal(get('file-mode'),undefined);
  assert.equal(get('source-import-form').hidden,false);
});

test('refresh removes prior answers and discards late file queries',async()=>{
  let resolve;
  const {panel,get}=await fixture(async(url,input)=>{
    if(url.endsWith('/setup'))return {...initial,mode:'personal',ready:true,files:[sheet]};
    assert.equal(url,'/agentsql/files/ask');
    assert.deepEqual(input,{id:sheet.id,sheet:'订单',question:'总计多少条数据'});
    return new Promise(done=>{resolve=done;});
  });
  await panel.load();
  get('file-question').value='总计多少条数据';
  const pending=get('file-ask-form').onsubmit({preventDefault(){}});
  await panel.load();
  resolve({answer:'stale',audit_id:'123'});
  await pending;
  assert.equal(get('file-answer').children.length,0);
  assert.equal(get('file-status').textContent,'');
  panel.clear();
  assert.equal(get('file-answer'),undefined);
});

test('workspace switch or a failed check cannot restore private file metadata',async()=>{
  let resolve;
  const {panel,get}=await fixture(()=>new Promise(done=>{resolve=done;}));
  const pending=panel.load();
  get('account-workspace').value='2';
  resolve({...initial,mode:'personal',ready:true,files:[sheet]});
  await pending;
  assert.equal(get('file-select'),undefined);
  const failed=panel.load();
  resolve(null);await failed;
  assert.equal(get('file-select'),undefined);
  assert.equal(panel.mode(),'');
  assert.equal(get('file-refresh').disabled,false);
});
