// No query is executed by loading a route or by choosing an example.
// Examples use the same caller-scoped metadata as the data-source browser.
export function sheetCheck(sheet,lang) {
  const r=sheet.review;
  if(!r||!Number.isSafeInteger(r.read)||r.read!==sheet.rows+1+r.empty)return '';
  const cn=lang!=='en';
  const lines=[cn?'预览对账 · 读取 '+r.read+' 行，表头 1 行，跳过全空行 '+r.empty+' 行，待导入 '+sheet.rows+' 行。':
    'Preview · '+r.read+' records, 1 header, '+r.empty+' empty skipped, '+sheet.rows+' pending.'];
  if(r.riskRows)lines.push(cn?'其中 '+r.riskRows+' 行需核对，未自动删除。':r.riskRows+' flagged rows retained.');
  if(r.leading?.length)lines.push((cn?'含前导零，建议保留文本的列号 ':'Keep as text to preserve leading zeros in column(s) ')+r.leading.join(', '));
  if(r.mixed?.length)lines.push((cn?'数字与文本混合的列号 ':'Mixed numbers and text in column(s) ')+r.mixed.join(', '));
  lines.push(cn?'重复编号保留。可先修正文件再重新预览。':'Repeated IDs are kept. Correct the file and preview again if needed.');
  return lines.join(' ');
}
export function importReceipt(preview,selected,lang) {
  const chosen=new Set(selected.map(s=>s.sheetName));
  const rows=preview.filter(s=>chosen.has(s.sheetName));
  if(!rows.length||rows.length!==chosen.size||!rows.every(s=>Number.isSafeInteger(s.rows)))return '';
  return (lang==='en'?'Imported records by sheet · ':'实际导入行数 · ')+rows.map(s=>s.sheetName+' ('+s.rows+')').join(' / ')+
    (lang==='en'?'. Query results follow current filters and permissions.':'。查询结果另受筛选条件和当前权限限制。');
}

export function tableQuestions(name,fields,lang,mode) {
  const tr=(cn,en)=>lang==='en'?en:cn;
  const items=fields.filter(f=>f.checked===true&&typeof f.field_name==='string'&&f.field_name);
  if(!items.length)return [];
  const pick=pattern=>items.find(f=>pattern.test(f.field_type))?.field_name;
  const time=pick(/^(?:date|datetime|timestamp|timestamptz)\b/i);
  const group=pick(/^(?:varchar|char|text|character|string|enum)\b/i);
  const amount=pick(/^(?:decimal|numeric|float|double|real|money|float4|float8)\b/i);
  const out=[{question:tr('请统计「'+name+'」的总行数','Count rows in '+name),why:tr('可查询表','Visible table')}];
  // A direct column projection works with a narrower grant than COUNT(*).
  if(mode==='database'){
    const field=items[0].field_name;
    out.unshift({question:tr('只列出「'+name+'」表的「'+field+'」列，最多 20 条','List only '+field+' from '+name+', at most 20 rows'),why:tr('单列明细','Single column')});
  }
  if(group)out.push({question:tr('按「'+group+'」分组统计「'+name+'」的行数','Count rows in '+name+' by '+group),why:tr('文本列','Text field')});
  if(time)out.push({question:tr('按「'+time+'」逐月统计「'+name+'」的行数','Count monthly rows in '+name+' by '+time),why:tr('时间列','Date field')});
  if(amount)out.push({question:tr('计算「'+name+'」中「'+amount+'」的平均值','Average '+amount+' in '+name),why:tr('数值列','Numeric field')});
  return out;
}

export function setupFirstQuery({get:$,node,api,language,session,available,admin,openFiles}){
  const tr=(cn,en)=>language()==='en'?en:cn;
  const root=$('first-guide'),picker=$('datasource');
  let serial=0,request;
  function clear(){
    serial++;request?.abort();root.hidden=true;root.replaceChildren();
  }
  function button(label,run){
    const b=node('button',label,'secondary');b.type='button';b.onclick=run;return b;
  }
  const anchor=()=>[session(),$('account-workspace').value,picker.value];
  function open(){
    clear();
    if(!available()){
      root.append(node('p',tr('请先点「新建对话」再使用首次问数向导。','Start a new conversation to try a first query.')));
      root.hidden=false;
      return;
    }
    const [owner,workspace,source]=anchor(),turn=serial;
    const active=()=>turn===serial&&available()&&session()===owner&&$('account-workspace').value===workspace&&picker.value===source;
    const ui=node('div',undefined,'first-options');
    const path=node('div',undefined,'first-path');
    const files=(managed)=>{
      if(!active())return;
      path.replaceChildren(node('p',managed?
        tr('托管模式在专用 PostgreSQL 中创建工作表对应的表。先核对绑定、建表账号和只读授权。导入后返回新建对话选择生成的数据源，并配置模型。','Managed mode creates worksheet tables in dedicated PostgreSQL. Check binding, writer and read grants. Select the resulting source in a new chat with a configured model.'):
        tr('个人文件存放在当前工作空间的个人文件库，不在业务库建表。网关就绪后，导入文件并选择本地统计，不调用模型。','Personal files stay in your private workspace library. No business tables or model calls. Check the gateway and import a file for local statistics.')));
      if(!admin()){path.append(node('small',tr('文件配置和导入需要问数管理员。','Q&A administrator access is required for file setup and import.')));return;}
      path.append(button(tr('打开 Excel 配置与导入','Open Excel setup and import'),async()=>{
        if(!active())return;
        clear();await openFiles();
        if(session()===owner&&$('account-workspace').value===workspace&&!$('sources').hidden){
          $('source-import').open=true;$('source-import').scrollIntoView({block:'start'});
        }
      }));
    };
    function fail(){
      path.replaceChildren(node('p',tr('未能确认可用表。请重新检查数据源、网关和权限。','Unable to verify tables. Check the source, gateway and permissions.')));
    }
    const loadTables=signal=>api('/datasource/tableList/'+encodeURIComponent(source),{},'POST',signal);
    const loadFields=(id,signal)=>api('/datasource/fieldList/'+encodeURIComponent(source)+'/'+encodeURIComponent(id),{fieldName:''},'POST',signal);
    async function database(){
      if(!active())return;
      request?.abort();
      if(!source){
        path.replaceChildren(node('p',tr('请在提问框选择已绑定的数据源。没有选项时，先请管理员在智盾连接业务库并配置只读授权，再完成问数个人绑定。','Select an authorized source. An administrator must first connect the database, grant read access and bind the Q&A account.')));
        return;
      }
      const signal=(request=new AbortController()).signal;
      const label=picker.selectedOptions[0]?.textContent||'';
      path.replaceChildren(node('strong',label),node('p',tr('通过网关读取已授权表，不复制业务库。托管文件请选导入后生成的数据源。','Use authorized tables through the gateway without copying business data. For managed files select the imported source.')));
      const progress=node('div',tr('正在核对元数据…','Checking metadata…'));path.append(progress);
      try{
        const check=await api('/agentsql/preflight/'+encodeURIComponent(source),undefined,'GET',signal);
        if(!active()||signal.aborted)return;
        if(check.source!=='ok'||check.tables!=='ok'||check.gateway!=='ok'||!['key_optional','configured'].includes(check.model)){
          progress.replaceChildren(button(tr('查看未就绪项目','Review readiness'),()=>{if(active())$('check-ready-source').click();}));
          return;
        }
        const tables=(await loadTables(signal)).filter(t=>t.checked===true&&t.table_name&&Number.isSafeInteger(t.id));
        if(!active()||signal.aborted)return;
        if(!tables.length)return fail();
        const select=node('select');select.setAttribute('aria-label',tr('选择试问表','Choose a table'));
        for(const t of tables){const option=node('option',t.table_name);option.value=String(t.id);select.append(option);}
        const examples=node('div',undefined,'first-examples');
        progress.replaceChildren(select,examples);
        let round=0;
        select.onchange=async()=>{
          const id=select.value,n=++round;
          const current=()=>active()&&!signal.aborted&&select.value===id&&n===round;
          const table=tables.find(t=>String(t.id)===id);
          examples.replaceChildren();
          try{
            const questions=tableQuestions(table.table_name,await loadFields(id,signal),language(),check.mode);
            if(!current())return;
            if(!questions.length)return fail();
            const fill=async(question,send)=>{
              if(!current())return;
              const draft=$('question').value;
              if(send&&(!window.confirm(tr('将以本人当前权限发送下列只读问题，可能调用计费模型。继续吗？','Send as yourself? A model call may incur charges.')+'\n'+question)))return;
              if(draft&&draft!==question&&!window.confirm(tr('替换已输入的问题？','Replace your current draft?')))return;
              const gate=++round;
              select.disabled=true;
              try{
                const fresh=tableQuestions(table.table_name,await loadFields(id,signal),language(),check.mode);
                if(!active()||signal.aborted||round!==gate||select.value!==id)return;
                if(!fresh.some(q=>q.question===question)||draft!==$('question').value)return fail();
                if($('question-metric').value||$('knowledge-picker').value){
                  examples.replaceChildren(node('p',tr('请选择自由提问并清空知识库选择，再按表试问。','Choose free-form mode and clear the knowledge selection before trying a table.')));return;
                }
                $('question').value=question;
                $('question').dispatchEvent(new Event('input',{bubbles:true}));
                clear();
                if(send)$('question-form').requestSubmit();else $('question').focus();
              }catch{if(active()&&!signal.aborted&&round===gate)fail();}
            };
            for(const q of questions)examples.append(button(q.why+' · '+q.question,()=>fill(q.question,false)));
            const business=check.mode==='database';
            if(business)examples.append(node('small',tr('试问只请求一列明细。列授权可能不支持统计，示例需按实际权限使用。','The trial requests one column. Column policies can restrict aggregate examples.')));
            examples.append(node('small',tr('上方示例仅填入问题。试问将通过当前账号发送，可能产生模型费用。','Examples only fill the editor. A trial sends the question as you and may incur model charges.')),
              button(business?tr('试问单列明细','Try one column'):tr('试问一次总行数','Try a row count'),()=>fill(questions[0].question,true)));
          }catch{if(current())fail();}
        };
        await select.onchange();
      }catch{if(active()&&!signal.aborted)fail();}
    }
    const choose=fn=>()=>{request?.abort();return fn();};
    ui.append(button(tr('个人 Excel','Personal Excel'),choose(()=>files(false))),
      button(tr('托管 Excel','Managed Excel'),choose(()=>files(true))),
      button(tr('从所选数据源试问','Try selected source'),choose(database)),button(tr('收起','Close'),clear));
    root.append(node('strong',tr('选择数据接入方式','Choose a data path')),ui,path);root.hidden=false;
  }
  $('first-walk').onclick=()=>{if(root.hidden)open();else clear();};
  $('question-form').addEventListener('submit',clear);
  $('account-workspace').addEventListener('change',clear);
  new MutationObserver(()=>{if($('composer-wrap').hidden)clear();}).observe($('composer-wrap'),{attributes:true,attributeFilter:['hidden']});
  window.addEventListener('pagehide',clear);
  return {clear};
}
