// The server authorizes library access and binds it to the new chat. A library
// never grants a table, column, query or workspace permission.
const libraryID = value => typeof value==='string' && /^[a-zA-Z0-9_.-]{1,64}$/.test(value);
const decimal = value => typeof value==='string' && /^[1-9][0-9]{0,18}$/.test(value) && BigInt(value)<=9223372036854775807n;
const supported = source => source.type==='pg' || source.type==='mysql';
const fields = ['user_ids','term_ids','example_ids'];
const bytes = value => new TextEncoder().encode(value).length;

export function validLibrary(item) {
  return libraryID(item.id) && typeof item.name==='string' && !!item.name.trim() &&
    !/[\x00-\x1f\x7f-\x9f]/.test(item.name) && bytes(item.name.trim())<=128 && decimal(item.datasource_id) &&
    fields.every(key=>Array.isArray(item[key]) && item[key].length<=100 &&
      item[key].every(decimal) && new Set(item[key]).size===item[key].length) &&
    item.user_ids.length>0 && item.term_ids.length+item.example_ids.length>0;
}

export function libraryCandidate(key,item,source) {
  if(!decimal(item.id))return false;
  if(key==='user_ids')return item.status===1;
  if(item.enabled!==true || item.advanced_application!=null || item.knowledge_eligible===false)return false;
  if(key==='example_ids')return item.datasource===source;
  return key==='term_ids' && Array.isArray(item.datasource_ids) &&
    (item.datasource_ids.includes(source) || (item.specific_ds!==true && item.datasource_ids.length===0));
}

export function setupKnowledge({api,get,node,language,sources,session,admin,changed,resetIntent}) {
  const tr=(zh,en)=>language()==='en'?en:zh;
  const button=(label,click,cls='')=>{
    const b=node('button',label,cls);
    b.type='button';b.onclick=click;
    return b;
  };
  const option=(id,label)=>{
    const entry=node('option',label);entry.value=id;return entry;
  };
  const currentSource=()=>get('datasource').value;
  const workspace=()=>get('account-workspace').value;
  const box=get('knowledge-box'),picker=get('knowledge-picker'),note=get('knowledge-note');
  const adminBox=get('knowledge-admin');
  let view=null,editor=null;
  const current=v=>view===v && v.token===session() && v.workspace===workspace() && v.source===currentSource();
  const reject=()=>tr('知识库或会话已失效，请新建对话并重新选择。','Library or chat access changed. Start a new chat and select again.');

  function reset(){
    view?.request?.abort();
    view=null;box.hidden=true;picker.replaceChildren();note.textContent='';
  }

  function draw(v){
    if(!current(v))return;
    const locked=v.locked || v.busy;
    box.hidden=!v.supported;
    get('knowledge-label').textContent=tr('知识库','Knowledge library');
    const retry=get('knowledge-retry');
    retry.textContent=tr('重新加载','Reload');
    retry.hidden=locked || v.loading || !v.failed;
    retry.onclick=()=>{if(current(v)&&!v.busy&&!v.locked)void load();};
    note.classList.toggle('knowledge-error',!!v.failed);
    picker.disabled=locked || v.loading || v.failed || !v.options.length;
    picker.replaceChildren(option('',tr('默认语义','Default semantics')));
    for(const item of v.options)picker.append(option(item.id,item.name+' · '+item.id));
    picker.value=v.id;
    if(v.loading)note.textContent=tr('正在读取可用知识库…','Loading available libraries…');
    else if(v.failed)note.textContent=tr('知识库读取失败，请重新加载。','Libraries could not be loaded. Retry.');
    else if(v.locked)note.textContent=tr('已固定，切换知识库请新建对话。','Locked to this chat. Start a new chat to switch.');
    else if(!v.options.length)note.textContent=tr('暂无已授权的知识库，使用默认语义。','No assigned libraries. Default semantics apply.');
    else note.textContent=tr('首问后固定，仅引用有权使用的术语和 SQL 示例。','Fixed at the first question. Only authorized terms and SQL examples are used.');
  }

  async function load(id='',locked=false){
    reset();
    const source=currentSource();
    const v={id,source,locked,token:session(),workspace:workspace(),loading:false,busy:false,
      supported:sources().some(s=>String(s.id)===source&&supported(s)),failed:false,options:[]};
    view=v;
    if(!v.supported || !v.token || !decimal(source))return !id;
    v.request=new AbortController();
    v.loading=true;
    draw(v);
    try{
      const options=await api('/knowledge/available/'+encodeURIComponent(source),undefined,'GET',v.request.signal);
      if(!current(v))return false;
      if(!Array.isArray(options) || options.length>32 ||
        options.some(x=>!libraryID(x.id)||typeof x.name!=='string'||!x.name.trim()) ||
        new Set(options.map(x=>x.id)).size!==options.length || (id && !options.some(x=>x.id===id)))throw new Error('library');
      v.options=options;
      return true;
    }catch{
      if(current(v))v.failed=true;
      return false;
    }finally{
      if(current(v)){v.loading=false;draw(v);}
    }
  }

  picker.onchange=()=>{
    const v=view;
    if(!v||!current(v)||picker.disabled||v.busy||v.locked)return;
    if(picker.value&&!v.options.some(x=>x.id===picker.value))return;
    v.id=picker.value;
    resetIntent();
  };

  function pick(){
    if(!view||!current(view)||view.loading||view.failed)return null;
    return view.id;
  }

  function freeze(busy,locked){
    if(!view||!current(view))return;
    view.busy=busy;view.locked=locked;draw(view);
  }

  const valid=e=>editor===e && admin() && session()===e.token && workspace()===e.workspace;
  function hide(){
    editor?.request.abort();editor=null;
    adminBox.replaceChildren();adminBox.hidden=true;adminBox.open=false;
  }

  function enable(){
    hide();
    if(!admin())return;
    adminBox.hidden=false;
    const heading=node('summary',tr('知识库与成员授权','Knowledge libraries and membership'));
    adminBox.append(heading);
    adminBox.ontoggle=()=>{if(adminBox.open&&admin()&&!editor)void read();};
  }

  function message(e,value,failed=false){
    if(!valid(e))return;
    e.note.textContent=value;e.note.classList.toggle('knowledge-error',failed);
  }

  async function read(){
    if(!admin())return;
    editor?.request.abort();
    const e={token:session(),workspace:workspace(),request:new AbortController(),labels:new Map(),busy:false};
    editor=e;
    e.note=node('p','', 'knowledge-notice');
    e.note.setAttribute('role','status');
    const reload=button(tr('重新读取','Reload'),()=>{
      if(valid(e)&&!e.busy&&(!e.dirty||window.confirm(tr('放弃未保存的修改？','Discard unsaved edits?'))))void read();
    });
    const heading=adminBox.querySelector('summary');
    e.panel=node('div',undefined,'knowledge-body');
    const info=node('p',tr('每个库绑定一个 PostgreSQL 或 MySQL 数据源。必须明确选择有相同数据库和模式绑定的成员，管理员也需加入。知识库不授予数据库权限。','Each library uses one PostgreSQL or MySQL source. Assign members with the same database and schema binding, including admins. Libraries grant no database permissions.'));
    const warning=node('p',tr('保存会使受影响的旧会话失效。已纳入库的术语和示例永久退出默认问数，删除库后也不会自动恢复。','Saving can invalidate affected chats. Once assigned, terms and examples stay out of default questions even after a library is deleted.'),'knowledge-warning');
    adminBox.replaceChildren(heading,info,warning,reload,e.note,e.panel);
    message(e,tr('读取中…','Loading…'));
    try{
      const catalog=await api('/knowledge/catalog',undefined,'GET',e.request.signal);
      if(!valid(e))return;
      if(!Number.isSafeInteger(catalog.revision)||catalog.revision<0 || !Array.isArray(catalog.libraries) ||
        catalog.libraries.length>32 || !catalog.libraries.every(validLibrary))throw new Error('catalog');
      e.catalog=catalog;
      message(e,'');
      list(e);
    }catch{message(e,tr('读取失败，请核对工作空间管理权限后重新读取。','Could not load libraries. Check workspace administration access and reload.'),true);}
  }

  function list(e){
    const libraries=e.catalog.libraries;
    const toolbar=node('div',undefined,'knowledge-actions');
    const add=button(tr('新增知识库','New library'),()=>edit(e,-1),'primary');
    add.disabled=libraries.length>=32 || !sources().some(supported);
    toolbar.append(node('strong',tr('知识库 ','Libraries ')+libraries.length+' / 32'),add);
    e.panel.replaceChildren(toolbar);
    if(!sources().some(supported))e.panel.append(node('p',tr('请先绑定 PostgreSQL 或 MySQL 数据源。','Bind a PostgreSQL or MySQL source first.')));
    if(!libraries.length)e.panel.append(node('p',tr('尚未创建知识库。可先在下方录入并启用业务术语或 SQL 示例。','No libraries yet. Add and enable terms or SQL examples below.')));
    libraries.forEach((item,index)=>{
      const row=node('article',undefined,'knowledge-row');
      const source=sources().find(s=>String(s.id)===item.datasource_id);
      const detail=node('div');
      detail.append(node('strong',item.name+' · '+item.id),
        node('p',(source?.name||'#'+item.datasource_id)+' · '+tr('成员 ','Members ')+item.user_ids.length+' · '+
          tr('术语 ','Terms ')+item.term_ids.length+' · '+tr('示例 ','Examples ')+item.example_ids.length));
      const editButton=button(tr('编辑','Edit'),()=>edit(e,index));
      const remove=button(tr('删除','Delete'),()=>{
        if(!valid(e)||e.busy)return;
        const copy=libraries.slice();copy.splice(index,1);
        void save(e,copy,tr('删除「','Delete “')+item.name+tr('」？','”?'));
      },'danger');
      row.append(detail,editButton,remove);e.panel.append(row);
    });
  }


  function choices(e,draft,key,title){
    const box=node('section',undefined,'knowledge-choices');
    const search=node('input');search.type='search';search.maxLength=50;
    search.placeholder=tr('输入关键词','Search');search.setAttribute('aria-label',title);
    const result=node('div',undefined,'knowledge-results'),selected=node('div',undefined,'knowledge-selected');
    const count=node('strong'),notice=node('small');
    notice.setAttribute('role','status');
    let revision=0,page=1,query='';
    const find=button(tr('查找','Find'),()=>{query=search.value.trim();void loadPage(1);});
    const back=button(tr('上一页','Prev'),()=>void loadPage(page-1));
    const next=button(tr('下一页','Next'),()=>void loadPage(page+1));
    const bar=node('div',undefined,'knowledge-actions'),pager=node('div',undefined,'knowledge-actions');
    bar.append(search,find);pager.append(back,notice,next);
    search.onkeydown=event=>{if(event.key==='Enter'&&!event.isComposing){event.preventDefault();find.click();}};
    box.append(count,selected,bar,result,pager);
    function render(){
      const ids=draft[key];
      count.textContent=title+' · '+ids.length+' / 100';
      selected.replaceChildren();
      for(const id of ids){
        const label=e.labels.get(key+id)||'#'+id;
        const remove=button(label+' ×',()=>{
          if(!valid(e)||e.busy)return;
          e.dirty=true;
          draft[key]=ids.filter(v=>v!==id);render();
        });
        remove.setAttribute('aria-label',tr('移除 ','Remove ')+label);
        selected.append(remove);
      }
      for(const add of result.children)add.disabled=ids.includes(add.value)||ids.length>=100;
    }

    async function loadPage(number){
      if(!valid(e)||e.busy)return;
      const n=++revision,ds=draft.datasource_id;
      const active=()=>valid(e)&&n===revision&&ds===draft.datasource_id&&box.isConnected;
      const route=key==='user_ids'?'/user/pager/'+number+'/30?'+new URLSearchParams({keyword:query,oidlist:e.workspace}):
        '/agentsql/'+(key==='term_ids'?'terms':'examples')+'?'+new URLSearchParams({page:number,size:30,q:query});
      result.replaceChildren();back.disabled=true;next.disabled=true;
      notice.textContent=tr('读取中…','Loading…');
      try{
        const res=await api(route,undefined,'GET',e.request.signal);
        if(!active())return;
        const rows=key==='user_ids'?res.items:res.data;
        for(const row of rows||[]){
          // The legacy member endpoint uses numbers only for safe integer IDs.
          const item=key==='user_ids'&&Number.isSafeInteger(row.id)?{...row,id:String(row.id)}:row;
          if(!libraryCandidate(key,item,ds))continue;
          const label=(key==='user_ids'?item.name||item.account:key==='term_ids'?item.word:item.question)+' · #'+item.id;
          e.labels.set(key+item.id,label);
          const add=button('+ '+label,()=>{
            if(!active()||e.busy||draft[key].length>=100||draft[key].includes(item.id))return;
            e.dirty=true;draft[key].push(item.id);render();
          });
          add.value=item.id;
          result.append(add);
        }
        page=number;back.disabled=page<=1;next.disabled=page>=res.total_pages;
        notice.textContent=page+' / '+Math.max(1,res.total_pages||0)+
          (result.childElementCount?'':tr(' · 本页无可选项',' · No matches on this page'));
        render();
      }catch{if(active())notice.textContent=tr('查找失败，请重试。','Lookup failed. Retry.');}
    }
    render();
    void loadPage(1);
    return box;
  }

  function edit(e,index){
    if(!valid(e)||e.busy)return;
    const libraries=e.catalog.libraries;
    const draft=index<0?{id:'',name:'',datasource_id:String(sources().find(supported).id),
      user_ids:[],term_ids:[],example_ids:[]}:structuredClone(libraries[index]);
    message(e,'');
    const info=node('div',undefined,'knowledge-grid');
    const grid=node('div',undefined,'knowledge-grid');
    function field(tag,id,label){
      const wrap=node('div'),control=node(tag),title=node('label',label);
      control.id='knowledge-'+id;title.htmlFor=control.id;wrap.append(title,control);info.append(wrap);
      control.oninput=()=>{e.dirty=true;};
      return control;
    }
    const id=field('input','id',tr('标识（保存后固定）','ID (fixed after saving)'));
    id.value=draft.id;id.maxLength=64;id.readOnly=index>=0;id.placeholder='sales_east';
    const name=field('input','name',tr('知识库名称','Library name'));
    name.value=draft.name;name.maxLength=128;
    const source=field('select','source',tr('数据源','Data source'));
    for(const s of sources().filter(supported))source.append(option(String(s.id),s.name+' · '+s.type));
    source.value=draft.datasource_id;
    function renderChoices(){
      grid.replaceChildren(choices(e,draft,'user_ids',tr('成员','Members')),choices(e,draft,'term_ids',tr('业务术语','Business terms')),
        choices(e,draft,'example_ids',tr('SQL 示例','SQL examples')));
    }
    source.onchange=()=>{
      if(!valid(e)||e.busy)return;
      if(fields.some(k=>draft[k].length)&&!window.confirm(tr('切换数据源会清空已选成员和素材，继续？','Changing source clears selected members and materials. Continue?'))){
        source.value=draft.datasource_id;return;
      }
      draft.datasource_id=source.value;
      for(const key of fields)draft[key]=[];
      renderChoices();
    };
    const actions=node('div',undefined,'knowledge-actions');
    const submit=button(tr('保存并生效','Save and apply'),()=>{
      if(!valid(e)||e.busy)return;
      draft.id=id.value.trim();draft.name=name.value.trim();
      if(!source.value||!validLibrary(draft)||libraries.some((row,i)=>i!==index&&row.id===draft.id)){
        message(e,tr('标识须唯一，限 1–64 位英文、数字、点、下划线或连字符。名称限 128 字节。请选择数据源、成员和至少一项素材。','Use a unique 1–64 character ID (A–Z, a–z, 0–9, dot, underscore or hyphen), a name up to 128 bytes, a source, members and at least one term or example.'),true);
        return;
      }
      const copy=libraries.slice();copy[index<0?copy.length:index]=draft;
      void save(e,copy,tr('保存「','Save “')+draft.name+tr('」？','”?'));
    },'primary');
    const cancel=button(tr('取消','Cancel'),()=>{
      if(!valid(e)||e.busy)return;
      e.dirty=false;message(e,'');list(e);
    });
    actions.append(submit,cancel);
    e.panel.replaceChildren(info,grid,actions);
    renderChoices();(index<0?id:name).focus();
  }

  async function save(e,libraries,prompt){
    if(!valid(e)||e.busy||!window.confirm(prompt+'\n'+tr('受影响的历史会话可能失效，已纳管素材永久退出默认问数。','Affected chats can expire. Assigned materials stay out of default questions permanently.')))return;
    if(bytes(JSON.stringify({revision:e.catalog.revision,libraries}))>65536){
      message(e,tr('本次目录超过 64 KiB，请减少所选成员或素材。','The catalog exceeds 64 KiB. Select fewer members or materials.'),true);
      return;
    }
    e.busy=true;e.panel.inert=true;
    message(e,tr('保存中…','Saving…'));
    try{
      await api('/knowledge/catalog',{revision:e.catalog.revision,libraries},'POST',e.request.signal);
      if(!valid(e))return;
      changed();
      await read();
    }catch(error){
      if(!valid(e))return;
      const retryable=error.status===422;
      if(!retryable){
        // Ambiguous transport failures may follow a successful commit. Do not
        // replay stale changes or retain a chat with superseded membership.
        e.panel.replaceChildren();e.dirty=false;changed();
      }
      message(e,error.status===409?tr('目录已被更新，请重新读取后编辑。','Catalog changed. Reload before editing.'):
        error.status===403?tr('请核对管理员、成员和数据源绑定，重新读取后再试。','Check administrator, member and source bindings. Reload to retry.'):
        retryable?tr('请核对成员绑定和素材是否仍有效。','Review member bindings and active terms or examples.'):
        tr('保存结果未知，请重新读取后确认。','Save status unknown. Reload to confirm.'),true);
    }finally{if(valid(e)){e.busy=false;e.panel.inert=false;}}
  }

  function translate(){
    if(view)draw(view);
    if(!adminBox.hidden)enable();
  }
  return {load,reset,freeze,pick,reject,enable,hide,translate};
}
