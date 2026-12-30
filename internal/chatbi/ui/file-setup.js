// The file panel owns its own request lifecycle. Selecting a database table in
// the neighbouring source list must not invalidate a workbook or its answer.
const endpoint='/agentsql/files/';
export function setupFileWorkspace({api,get:$,node,language,session,clearPreview}){
  const text=(zh,en)=>language()==='zh-CN'?zh:en;
  const form=$('source-import-form'),workbench=$('file-workbench'),setup=$('file-setup');
  const title=$('file-state'),status=$('file-status'),refresh=$('file-refresh');
  let state=null,epoch=0,owner='',workspace='',request=0,busy=false;
  function active(ticket){
    return ticket===epoch&&owner&&owner===session()&&workspace===$('account-workspace').value;
  }
  function message(value='',failed=false){
    status.textContent=value;
    status.classList.toggle('error',failed);
  }
  function clear(){
    epoch++;request++;state=null;owner='';workspace='';busy=false;
    clearPreview();form.reset();message();
    form.hidden=workbench.hidden=true;
    workbench.replaceChildren();setup.replaceChildren();title.textContent='';
    refresh.disabled=false;
    for(const el of form.querySelectorAll('button,input,select'))el.disabled=false;
  }
  function lock(value){
    busy=value;
    for(const el of $('source-import').querySelectorAll('button,input,select'))el.disabled=value;
  }
  function label(zh,en,target){
    const el=node('label',text(zh,en));el.htmlFor=target;return el;
  }
  function action(id,zh,en,cls){
    const button=node('button',text(zh,en),cls);button.id=id;button.type='button';return button;
  }
  function option(title,value){
    const el=node('option',title);el.value=value;return el;
  }
  function check(name,value,level){
    const item=node('li',undefined,'file-check '+level);
    item.append(node('span',name),node('strong',value));return item;
  }
  function renderSetup(){
    if(state.enterprise){
      title.textContent=text('企业权限策略','Enterprise policy');title.classList.add('warn');
      message(text('当前工作空间已启用企业权限策略，禁止导入个人文件或发布托管文件，请联系管理员。','Enterprise policy blocks personal file imports and managed file publishing in this workspace. Contact your administrator.'),true);
      return;
    }
    const personal=state.mode==='personal',managed=state.mode==='managed'||state.configured;
    const ready=state.ready&&state.gateway&&state.admin&&(!managed||state.binding&&state.provisioner);
    const choices=state.choices||[],files=state.files||[];
    const pg=choices.find(item=>String(item.id)===String(state.datasource));
    const selectable=!managed&&!personal&&state.admin&&state.gateway;
    const upgrade=personal&&ready&&!files.length&&choices.length>0;
    const checks=node('ul',undefined,'file-checks');
    checks.append(
      check(text('安全网关','Gateway'),state.gateway?text('已连接','Connected'):text('不可用','Unavailable'),state.gateway?'ok':'warn'),
      check(text('当前账号','Account'),state.admin?text('问数管理员','Administrator'):text('需管理员','Admin required'),state.admin?'ok':'warn'),
      check(text('个人文件','Personal files'),personal?files.length+' / 5':text('未启用','Off'),personal?'ok':''),
      check(text('托管 PostgreSQL','Managed PostgreSQL'),managed?
        (!state.binding?text('未授权','No grant'):!state.provisioner?text('配置不匹配','Config mismatch'):pg?.name||text('已绑定','Bound')):
        personal&&files.length?text('未使用','Not used'):choices.length?text(choices.length+' 个可选',choices.length+' available'):text('未绑定','Not bound'),managed?(ready?'ok':'warn'):''),
      check(text('默认模型','Default model'),personal?text('不适用','Not applicable'):state.model?text('已配置','Configured'):text('未配置','Not configured'),personal||state.model?'ok':'')
    );
    setup.replaceChildren(checks);
    title.textContent=ready?(personal?text('个人文件','Personal files'):text('托管数据库','Managed database')):selectable?text('待初始化','Set up'):text('需检查','Check required');
    title.classList.toggle('warn',!ready);
    if(!state.admin){
      message(text('当前账号没有导入权限，请使用本工作空间的问数管理员账号。','Use a Q&A administrator account in this workspace to import files.'),true);
      return;
    }
    if(!state.gateway){
      message(text('请检查问数服务与安全网关的连接、身份映射和审计服务，再重新检测。','Check the gateway connection, identity mapping and audit service, then run checks again.'),true);
      return;
    }
    if(!ready&&!selectable){
      message(managed?text('托管存储尚未就绪。请核对 PostgreSQL 连接、当前账号的文件库绑定和网关读写授权，再重新检测。','Check the PostgreSQL connection, your file binding and gateway read/write grants, then recheck.'):text('个人文件暂不可用，请检查问数服务的存储和审计状态，再重新检测。','Check Q&A storage and audit availability, then recheck.'),true);
      return;
    }
    const note=node('p',undefined,'file-hint');
    if(selectable||upgrade){
      const row=node('div',undefined,'file-destination');
      const select=node('select');select.id='file-mode';
      select.append(option(text('个人文件 · 内置问数','Personal files · built-in Q&A'),'personal'));
      for(const source of choices)select.append(option('PostgreSQL · '+source.name,String(source.id)));
      const init=upgrade?action('file-initialize','切换到托管','Switch to managed','primary'):action('file-initialize','一键初始化','Initialize','primary');
      init.hidden=upgrade;
      init.onclick=()=>void initialize();
      select.onchange=()=>{init.hidden=upgrade&&select.value==='personal';message();explainMode();};
      row.append(label('保存位置','Destination',select.id),select,init);setup.append(row);
    }
    setup.append(note);
    function explainMode(){
      const local=(selectable||upgrade)?$('file-mode').value==='personal':personal;
      note.textContent=local?
        text('文件保存在当前工作空间，仅你可见，最多 5 份。内置问数直接统计所选工作表，无需配置外部模型或业务数据库。','Only you can access these files in this workspace (up to 5). Built-in Q&A computes results from the selected sheet without an external model or business database.')+
        (personal&&files.length?text(' 仅在个人文件为空时可切换到可用的托管库。',' Switching to an authorized managed database requires an empty library.'):''):
        text('文件将通过安全网关存入托管 PostgreSQL，沿用数据源授权。','Files go to managed PostgreSQL through the gateway under existing datasource permissions.')+
        (!managed?text(' 初始化后不能切回个人文件。',' You cannot switch back to personal files after initialization.'):'')+
        (state.model?'':text(' 如需模型问数，请先在「模型配置」设置默认模型。',' For model-based Q&A, configure a default model in Model settings.'));
      $('import-description').hidden=form.querySelector('label[for="import-description"]').hidden=local;
      form.querySelector('label[for="import-name"]').textContent=local?text('文件名称','File name'):text('数据源名称','Datasource name');
      $('import-save').textContent=needsSetup()?text('初始化并导入','Initialize and import'):local?text('保存并问数','Save and ask'):text('导入并创建数据源','Import and create datasource');
    }
    explainMode();
    if(personal&&files.length)renderFiles();
    else form.hidden=false;
  }
  function needsSetup(){
    return state?.mode==='none'||(state?.mode==='personal'&&$('file-mode')&&$('file-mode').value!=='personal');
  }
  function mode(){
    if(!state||state.enterprise||!state.gateway||!state.admin)return '';
    if(needsSetup()&&!state.configured)return $('file-mode')?.value==='personal'?'personal':'managed';
    if(state.mode==='managed'&&(!state.binding||!state.provisioner))return '';
    if(!state.ready||state.configured&&state.mode!=='managed')return '';
    return state.mode;
  }
  function apply(data){
    if(!data?.enterprise&&!['none','managed','personal'].includes(data?.mode))throw new Error('setup');
    state=data;
    message();form.hidden=workbench.hidden=true;
    setup.replaceChildren();workbench.replaceChildren();
    renderSetup();
  }
  function failure(error){
    clear();title.textContent=text('需检查','Check required');title.classList.add('warn');
    message(error?.status===403?text('请核对问数管理员权限和工作空间成员身份，再重新检测。','Check Q&A administrator rights and workspace membership, then recheck.'):
      text('未能确认文件配置。请检查问数服务和网关连接，再点击「重新检测」确认当前状态。','Could not verify file setup. Check Q&A and gateway connectivity, then run checks again.'),true);
  }
  async function load(){
    clear();owner=session();workspace=$('account-workspace').value;
    if(!owner)return false;
    const ticket=epoch;
    refresh.textContent=text('重新检测','Recheck');
    refresh.disabled=true;title.textContent=text('检测中…','Checking…');
    try{
      const data=await api(endpoint+'setup');
      if(!active(ticket))return false;
      apply(data);
      return mode()==='personal';
    }catch(error){if(active(ticket))failure(error);}
    finally{if(active(ticket))refresh.disabled=false;}
  }
  refresh.onclick=()=>{if(!busy)void load();};
  async function initialize(){
    const ticket=epoch,type=mode();
    if(!active(ticket)||!type||!needsSetup()||busy)return false;
    const input=type==='personal'?{mode:type}:{mode:type,datasource:$('file-mode').value};
    lock(true);message(text('正在初始化…','Initializing…'));
    try{
      const data=await api(endpoint+'setup',input);
      if(!active(ticket))return false;
      if(data?.mode!==type||type==='managed'&&String(data.datasource)!==input.datasource)throw new Error('destination');
      apply(data);
      if(!mode())return false;
      message(text('已初始化。选择文件预览，或保存已预览的工作表。','Ready. Preview a file or save the sheets you have already previewed.'));
      return true;
    }catch(error){if(active(ticket))failure(error);return false;}
    finally{if(active(ticket))lock(false);}
  }
  function renderFiles(selected=''){
    const files=state.files;
    form.hidden=true;workbench.hidden=false;workbench.replaceChildren();
    const row=node('div',undefined,'file-destination');
    const file=node('select');file.id='file-select';
    const sheet=node('select');sheet.id='file-sheet';
    for(const item of files)file.append(option(item.name,String(item.id)));
    if(selected)file.value=String(selected);
    const add=action('file-add','导入另一份文件','Import another file');
    const remove=action('file-delete','删除文件','Delete file','file-delete');
    const picker=node('div',undefined,'file-picker');
    picker.append(label('我的文件','My file',file.id),file);
    const tabs=node('div',undefined,'file-picker');
    tabs.append(label('工作表','Worksheet',sheet.id),sheet);
    row.append(picker,tabs,remove);workbench.append(row);
    const ask=node('form');ask.id='file-ask-form';
    const input=node('input');input.id='file-question';input.required=true;input.autocomplete='off';input.maxLength=200;
    const button=action('file-ask','问数','Ask','primary');button.type='submit';
    const composer=node('div',undefined,'file-compose'),examples=node('div',undefined,'file-examples');
    const result=node('div');result.id='file-answer';result.setAttribute('aria-live','polite');
    composer.append(input,button);
    ask.append(label('对这张工作表提问','Ask about this worksheet',input.id),composer,examples);
    workbench.append(ask,result);
    if(files.length<5)workbench.append(add);
    else workbench.append(node('p',text('已保存 5 份文件。如需导入其他文件，请先删除不再需要的文件。','You have 5 files. Delete an unused file before importing another.'),'file-hint'));
    const currentFile=()=>files.find(item=>String(item.id)===file.value);
    const ticket=epoch;
    function chooseSheet(){
      request++;input.value='';message();result.replaceChildren();examples.replaceChildren();
      const examplesForSheet=currentFile().sheets.find(item=>item.name===sheet.value)?.examples||[];
      const prompts=language()==='en'?['How many rows?',...(examplesForSheet.includes('前5行')?['First 5 rows']:[])]:examplesForSheet;
      const trial=node('button',text('本地试问总行数 · 不调用模型','Try local row count · no model'));
      trial.type='button';trial.onclick=()=>{if(!active(ticket)||busy)return;input.value=text('总计多少条数据','How many rows?');ask.requestSubmit();};
      examples.append(trial);
      input.placeholder=prompts[0]||text('总计多少条数据','How many rows?');
      for(const prompt of prompts){
        const example=node('button',prompt);example.type='button';
        example.onclick=()=>{input.value=prompt;input.focus();};examples.append(example);
      }
    }
    function chooseFile(){
      sheet.replaceChildren(...currentFile().sheets.map(item=>option(item.name,item.name)));
      chooseSheet();
    }
    file.onchange=chooseFile;sheet.onchange=chooseSheet;chooseFile();
    add.onclick=()=>{
      if(busy||!active(ticket))return;
      form.hidden=!form.hidden;
      add.textContent=form.hidden?text('导入另一份文件','Import another file'):text('取消导入','Cancel import');
      message();
      if(!form.hidden)$('import-file').focus();
      else{form.reset();clearPreview();}
    };
    ask.onsubmit=async event=>{
      event.preventDefault();
      const question=input.value.trim(),id=file.value,name=sheet.value;
      if(!question||!active(ticket)||busy||mode()!=='personal')return;
      const seq=++request;
      const valid=()=>active(ticket)&&seq===request&&file.value===id&&sheet.value===name;
      result.replaceChildren();message(text('正在统计…','Calculating…'));lock(true);
      try{
        const data=await api(endpoint+'ask',{id,sheet:name,question});
        if(!valid())return;
        const {answer,columns,rows,audit_id}=data;
        result.append(node('strong',answer));
        if(columns?.length&&rows?.length){
          const wrap=node('div',undefined,'table-wrap'),table=node('table'),head=node('thead'),tr=node('tr'),body=node('tbody');
          for(const col of columns)tr.append(node('th',col));
          head.append(tr);
          for(const row of rows){
            const line=node('tr');
            for(const value of row)line.append(node('td',String(value??'')));
            body.append(line);
          }
          table.append(head,body);wrap.append(table);result.append(wrap);
        }
        if(audit_id)result.append(node('small',text('审计编号 ','Audit ID ')+audit_id));
        message();
      }catch(error){
        if(!valid())return;
        result.replaceChildren();
        if([403,404,409].includes(error.status)){failure(error);return;}
        message(error.status===422?
          text('无法按这个问题统计。请核对工作表和列名，或点击上方示例。','Check the sheet and column names, or try a suggested question.'):
          text('未获得结果，请重新检测权限、网关和审计服务。','No result. Recheck your permissions, gateway and audit service.'),true);
      }finally{if(active(ticket))lock(false);}
    };
    remove.onclick=async()=>{
      if(busy||!active(ticket)||mode()!=='personal')return;
      const id=file.value;
      if(!window.confirm(text('永久删除个人文件「'+currentFile().name+'」及其所有工作表？','Permanently delete “'+currentFile().name+'” and all its sheets?')))return;
      result.replaceChildren();message();lock(true);
      try{
        const done=await api(endpoint+'delete',{id});
        if(!active(ticket))return;
        if(done!==true)throw new Error('delete');
        // Refresh the authority and available bindings after removing a file.
        // The server offers a managed destination only for an empty library.
        if(await load())message(text('文件已删除。','File deleted.'));
      }catch(error){if(active(ticket))failure(error);}
      finally{if(active(ticket))lock(false);}
    };
  }
  function saved(file,receipt=''){
    if(!file?.id||!file?.sheets?.length)throw new Error('save');
    clearPreview();form.reset();
    apply({...state,choices:[],files:[file,...(state.files||[])]});
    message(text('文件已保存。点击示例填写问题，确认后提交。','File saved. Select an example and submit when ready.')+' '+receipt);
    $('file-question').focus();
  }
  return {load,clear,mode,message,active,lock,saved,initialize,needsSetup,ticket:()=>epoch};
}
