import { setupBIScreen, canPresent } from './bi-screen.js';
import { chartSeries, renderChart, pieAllowed } from './chart.js';

export function setupDashboard({ api, t, node, get, setupScreenLinks, setupScreenPublication, compareBasis, prepareMetric }) {
  let active = false, selected = null, items = [], records = [], results = {}, activeTab = '', preview = false;
  let metricVersions = {}, health = {};
  const lastSuccess=new Map();
  function diagnose(shell,card){
    const state=health[card.id];
    if(!state)return;
    const en=document.documentElement.lang==='en';
    const tr=(a,b)=>en?b:a;
    const key=selected.id+'/'+selected.revision+'/'+card.id;
    const statusText={
      ok:tr('已刷新','Refreshed'),empty:tr('有效空集','No rows'),timeout:tr('刷新超时','Refresh timed out'),
      restricted:tr('访问受限','Restricted'),changed:tr('配置已变化','Configuration changed'),
      unavailable:tr('依赖不可用或未能确认授权','Dependency or access unavailable')
    };
    if(state.last_success)lastSuccess.set(key,state.last_success);
    if(state.status==='restricted'||state.status==='changed')lastSuccess.delete(key);
    const success=lastSuccess.get(key);
    const time=at=>at?new Date(at).toLocaleString():tr('未知','Unknown');
    shell.append(node('p',statusText[state.status]+' · '+tr('最后成功 ','Last success ')+time(success),'dashboard-note'));
    shell.append(node('small',tr('本次取数 ','Retrieved ')+time(state.last_success)+tr(' · 业务数据截至时间未知',' · Business watermark unknown'),'dashboard-audit'));
    const metric=metricVersions[card.id];
    if(!metric||!compareBasis||!results[card.id])return;
    const matches=records.filter(r=>r.metric?.id===metric.id);
    if(!matches.length){shell.append(node('small',tr('打开同指标的问数对话后可核对口径。','Open a conversation with the same metric to compare.')));return;}
    const options=node('select'),check=node('button',tr('核对口径','Compare definitions')),panel=node('div');
    options.setAttribute('aria-label',tr('对照回答','Answer to compare'));
    for(const r of matches){
      const option=node('option','#'+r.id+' · '+new Date(r.create_time).toLocaleString());option.value=String(r.id);options.append(option);
    }
    let turn=0;
    options.onchange=()=>{turn++;panel.replaceChildren();};
    check.type='button';
    check.onclick=async()=>{
      const epoch=viewEpoch,id=selected.id,n=++turn;
      const live=()=>current(epoch)&&n===turn&&shell.isConnected;
      panel.replaceChildren();
      try{
        const pair=await api('/agentsql/dashboards/'+encodeURIComponent(id)+'/compare',{revision:selected.revision,card:card.id,answer:options.value});
        if(!live())return;
        const rows=compareBasis(pair,en);if(!rows)throw Error('scope');
        panel.append(node('strong',tr('看板 → 问数','Board → Answer')));
        for(const row of rows)panel.append(node('p',row.name+' · '+row.card+' → '+row.answer,row.different?'basis-change':'dashboard-note'));
        const use=node('button',tr('带入看板条件','Use board settings'));use.type='button';
        use.onclick=async()=>{
          if(!live())return;
          use.disabled=true;
          try{
            const currentPair=await api('/agentsql/dashboards/'+encodeURIComponent(id)+'/compare',{revision:selected.revision,card:card.id,answer:options.value});
            if(live())await prepareMetric(currentPair);
          }catch{if(live())forgetBoard(id);}
        };
        panel.append(use);
      }catch{if(live())forgetBoard(id);}
    };
    shell.append(options,check,panel);
  }
  const $ = get;
  let viewEpoch = 0, suspended = null;
  const current = epoch => active && epoch === viewEpoch;
  const screen = setupBIScreen({api, node, onDenied: id => {
    if (active && selected?.id === id) forgetBoard(id);
  }});
  const key = () => crypto.randomUUID().replaceAll('-', '');
  const listSearch = node('input'); listSearch.type = 'search'; listSearch.maxLength = 120;
  const sidebar = node('div', undefined, 'dashboard-sidebar');
  $('dashboard-list').before(sidebar); sidebar.append(listSearch, $('dashboard-list'));
  const toolbar = node('div', undefined, 'dashboard-toolbar');
  const tabs = node('div', undefined, 'dashboard-tabs');
  const addTab = node('button'); addTab.type = 'button';
  const previewButton = node('button'); previewButton.type = 'button';
  const exportButton = node('button'); exportButton.type = 'button';
  const importButton = node('button'); importButton.type = 'button';
  const importFile = node('input'); importFile.type = 'file'; importFile.accept = '.json,application/json'; importFile.hidden = true;
  toolbar.append(tabs, addTab, previewButton, exportButton, importButton, importFile);
  $('dashboard-cards').before(toolbar);
  const labels = { 'zh-CN': { search:'搜索仪表板', all:'默认', addTab:'添加 Tab', tabName:'标签名称', removeTab:'删除标签', wide:'宽度', half:'半宽', full:'整行', up:'上移', down:'下移', preview:'预览', edit:'编辑', export:'导出配置', import:'导入配置', importError:'配置文件无效或引用的记录不属于当前用户。', importReady:'已加载配置；保存前请核对记录引用。', saveFirst:'请先保存仪表板。' }, en: { search:'Search dashboards', all:'Default', addTab:'Add tab', tabName:'Tab name', removeTab:'Remove tab', wide:'Width', half:'Half', full:'Full row', up:'Move up', down:'Move down', preview:'Preview', edit:'Edit', export:'Export config', import:'Import config', importError:'Invalid config or referenced records are not owned by this user.', importReady:'Config loaded. Review record references before saving.', saveFirst:'Save the dashboard first.' } };
  const label = name => labels[document.documentElement.lang === 'en' ? 'en' : 'zh-CN'][name];
  const status = (value, error = false) => {
    $('dashboard-status').textContent = value;
    $('dashboard-status').classList.toggle('error', error);
  };
  Object.assign(labels['zh-CN'], {
    present:'大屏展示', share:'共享给成员', viewers:'工作空间成员 ID，以逗号分隔', saveShare:'保存共享',
    sharedRefresh:'刷新共享看板', shareLink:'共享链接',
    sharedUnavailable:'当前权限下无法读取这张图表。', shareUnavailable:'当前无法打开共享看板。',
  });
  Object.assign(labels.en, {
    present:'Present on screen', share:'Share with members', viewers:'Workspace member IDs, comma-separated', saveShare:'Save sharing',
    sharedRefresh:'Refresh shared dashboard', shareLink:'Shared link',
    sharedUnavailable:'This chart is unavailable under current permissions.', shareUnavailable:'This shared dashboard is unavailable.',
  });
  const shareButton = node('button'); shareButton.type = 'button';
  const sharePanel = node('div', undefined, 'dashboard-toolbar'); sharePanel.hidden = true;
  const viewerInput = node('input'); viewerInput.type = 'text'; viewerInput.maxLength = 176;
  const saveShare = node('button'); saveShare.type = 'button';
  const shareLink = node('a'); shareLink.hidden = true;
  const present = node('button');
  present.id = 'bi-present'; present.type = 'button';
  present.onclick = () => {
    // Open the saved version separately. Do not replace edits in this form.
    if (!active || !selected?.id) return;
    // Never reveal a previous query behind a denied or newer full-screen refresh.
    results = {}; metricVersions = {}; renderCards();
    screen.fromDashboard(selected.id);
  };
  toolbar.append(present, shareButton);
  toolbar.after(sharePanel);
  sharePanel.append(viewerInput, saveShare, shareLink);
  const sharedPanel = node('section', undefined, 'dashboard-shared'); sharedPanel.hidden = true;
  $('dashboard-editor').after(sharedPanel);
  let shareEpoch = 0;
  const privateLink=setupScreenLinks?.({api,node,toolbar,active:()=>active,selected:()=>selected,closeSharing,status});
  const publication=setupScreenPublication?.({api,node,toolbar,anchor:$('dashboard-status'),
    active:()=>active,selected:()=>selected,openShared,closeSharing,status});
  if(privateLink||publication)document.addEventListener('visibilitychange',()=>{
    if(document.hidden&&active){
      if(!sharedPanel.hidden)status(label('shareUnavailable'),true);
      closeSharing();
    }
  });
  function closeSharing() {
    shareEpoch++;privateLink?.clear();publication?.clear();
    sharePanel.hidden = true;
    shareLink.hidden = true; shareLink.removeAttribute('href');
    saveShare.onclick = null; saveShare.disabled = false;
    sharedPanel.hidden = true;
    sharedPanel.replaceChildren();
    viewerInput.value = '';
  }
  function sharingLabels() {
    privateLink?.language();publication?.language();
    shareButton.textContent = label('share');
    viewerInput.placeholder = label('viewers');
    viewerInput.setAttribute('aria-label', label('viewers'));
    saveShare.textContent = label('saveShare');
    shareLink.textContent = label('shareLink');
  }
  function setShareLink(id, grant) {
    const href = new URL('/', location.href);
    href.searchParams.set('shared_dashboard', id);
    href.searchParams.set('lang', document.documentElement.lang);
    shareLink.href = href.href; shareLink.hidden = !grant.viewers?.length;
  }
  shareButton.onclick = async () => {
    if (!selected?.id) { status(label('saveFirst'), true); return; }
    closeSharing();
    sharingLabels();
    const id = selected.id, epoch = shareEpoch;
    try {
      const endpoint = '/agentsql/dashboards/' + encodeURIComponent(id) + '/share';
      let grant = await api(endpoint);
      if (!active || epoch !== shareEpoch || selected?.id !== id) return;
      viewerInput.value = (grant.viewers || []).join(', ');
      sharePanel.hidden = false;
      setShareLink(id, grant);
      viewerInput.focus();
      saveShare.onclick = async () => {
        if (!active || epoch !== shareEpoch || selected?.id !== id) return;
        const viewers = viewerInput.value.split(',').map(value => value.trim()).filter(Boolean);
        if (viewers.length > 8 || !viewers.every(value => /^\d{1,20}$/.test(value))) {
          status(label('viewers'), true); return;
        }
        saveShare.disabled = true;
        try {
          grant = await api(endpoint, {viewers, revision:grant.revision}, 'PUT');
          if (!active || epoch !== shareEpoch || selected?.id !== id) return;
          setShareLink(id, grant);
          status(t('dashboardSaved'));
        } catch {
          if (active && epoch === shareEpoch) status(t('failed'), true);
        } finally { if (epoch === shareEpoch) saveShare.disabled = false; }
      };
    } catch { if (active && epoch === shareEpoch) status(t('failed'), true); }
  };
  async function openShared(id,source='legacy') {
    if (!active) return;
    clearEditor();
    const linked=source==='link'||source==='menu',validID=source==='link'?/^[a-f0-9]{64}$/:/^[a-f0-9]{32}$/;
    if(typeof id!=='string'||!validID.test(id)){status(label('shareUnavailable'),true);return;}
    const epoch = shareEpoch;
    sharedPanel.hidden = false;
    status(t('reading'));
    try {
      const path=source==='menu'?'/agentsql/screen-menu/':linked?'/agentsql/shared-links/':'/agentsql/shared-dashboards/';
      const view=await api(path+id);
      if (!active || epoch !== shareEpoch) return;
      if(view.id!==id.slice(0,32))throw Error('dashboard');
      if(linked&&(!Array.isArray(view.cards)||!view.cards.length||view.cards.length>6||
         new Set(view.cards.map(card=>card.id)).size!==view.cards.length))throw Error('screen');
      const title = node('h2', view.name);
      const refresh = node('button', label('sharedRefresh')); refresh.type = 'button';
      refresh.onclick = () => { void openShared(id,source); };
      sharedPanel.append(title, refresh);
      for (const card of view.cards || []) {
        const shell = node('article', undefined, 'dashboard-card');
        shell.append(node('h3', card.title));
        const data = view.results?.[card.id];
        if(linked){
          if(!data||data.truncated||!Array.isArray(data.data)||data.data.length>100||
             !Array.isArray(data.fields)||data.fields.length<2||data.fields.length>8||
             !(typeof data.audit_id==='string'||Number.isSafeInteger(data.audit_id))||
             !/^[1-9][0-9]{0,18}$/.test(String(data.audit_id)))throw Error('projection');
          const series=card.kind!=='table'&&chartSeries(data);
          shell.append(series&&['bar','line'].includes(card.kind)?renderChart(series,card.kind):renderTable(data));
          shell.append(node('small',t('audit')+' #'+(data.audit_reference??data.audit_id),'dashboard-audit'));
          sharedPanel.append(shell);continue;
        }
        const series = data && chartSeries(data, card.chart_selection);
        if (series && (card.kind !== 'pie' || pieAllowed(series))) {
          shell.append(renderChart(series, card.kind));
          shell.append(node('small', `${t('audit')} #${data.audit_reference??data.audit_id}`, 'dashboard-audit'));
        } else shell.append(node('p', label('sharedUnavailable'), 'dashboard-note'));
        sharedPanel.append(shell);
      }
      status('');
    } catch {
      if (active && epoch === shareEpoch) {
        closeSharing(); status(label('shareUnavailable'), true);
      }
    }
  }
  function clearEditor() {
    ++viewEpoch;
    closeSharing();
    selected = null; results = {}; metricVersions = {}; health = {}; activeTab = ''; preview = false;
    $('dashboard-editor').hidden = true; $('dashboard-name').value = '';
    $('dashboard-cards').replaceChildren(); tabs.replaceChildren();
  }
  function forgetBoard(id) {
    clearEditor();
    items = items.filter(item => item.id !== id);
    renderList(); status(t('failed'), true);
  }
  const hidden = () => {
    // Preserve editable layout only. Recheck a saved board before restoring it.
    if (active && selected) suspended = {board:selected, name:$('dashboard-name').value, tab:activeTab};
    clearEditor(); screen.close();
    items = []; $('dashboard-list').replaceChildren();
    $('dashboard-record').replaceChildren(); status('');
    active = false;
    $('dashboards').hidden = true;
    $('dashboards-nav').classList.remove('active');
  };
  window.addEventListener('pagehide', () => { hidden(); suspended = null; });
  function renderRecordChoices() {
    const select = $('dashboard-record');
    select.replaceChildren();
    for (const record of records) {
      const option = node('option', record.question || String(record.id));
      option.value = String(record.id);
      select.append(option);
    }
    $('dashboard-add-chart').disabled = records.length === 0;
  }
  function renderTable(data) {
    const wrap = node('div', undefined, 'table-wrap'), table = node('table');
    const head = node('thead'), heading = node('tr');
    for (const field of data.fields || []) heading.append(node('th', field));
    head.append(heading); table.append(head);
    const body = node('tbody');
    for (const item of data.data || []) {
      const row = node('tr');
      for (const field of data.fields || []) row.append(node('td', item[field] == null ? '—' : String(item[field])));
      body.append(row);
    }
    table.append(body); wrap.append(table);
    return wrap;
  }
  function renderCards() {
    const list = $('dashboard-cards');
    list.replaceChildren();
    if (!selected) return;
    const visibleCards = (selected.cards || []).filter(card => (card.tab_id || '') === activeTab);
    for (const card of visibleCards) {
      const shell = node('article', undefined, 'dashboard-card');
      if (card.span === 2) shell.classList.add('dashboard-card-wide');
      const top = node('div', undefined, 'dashboard-card-top');
      const title = node('input'); title.value = card.title || ''; title.maxLength = 120;
      title.setAttribute('aria-label', t('dashboardCardTitle'));
      title.oninput = () => { card.title = title.value; };
      title.disabled = preview;
      const remove = node('button', t('remove')); remove.type = 'button';
      remove.onclick = () => { selected.cards = selected.cards.filter(item => item.id !== card.id); delete results[card.id]; renderCards(); };
      remove.hidden = preview;
      const up = node('button', label('up')); up.type = 'button'; up.hidden = preview;
      const down = node('button', label('down')); down.type = 'button'; down.hidden = preview;
      const move = delta => { const index = selected.cards.indexOf(card), other = index + delta; if (other < 0 || other >= selected.cards.length) return; [selected.cards[index], selected.cards[other]] = [selected.cards[other], selected.cards[index]]; renderCards(); };
      up.onclick = () => move(-1); down.onclick = () => move(1);
      top.append(title, up, down, remove); shell.append(top);
      if (!preview) {
        const controls = node('div', undefined, 'dashboard-card-controls');
        const span = node('select'); span.setAttribute('aria-label', label('wide'));
        for (const [value, text] of [['1', label('half')], ['2', label('full')]]) { const option = node('option', text); option.value = value; span.append(option); }
        span.value = String(card.span || 1); span.onchange = () => { card.span = Number(span.value); renderCards(); };
        const tab = node('select'); tab.setAttribute('aria-label', label('tabName'));
        for (const item of [{id:'', name:label('all')}, ...(selected.tabs || [])]) { const option = node('option', item.name); option.value = item.id; tab.append(option); }
        tab.value = card.tab_id || ''; tab.onchange = () => { card.tab_id = tab.value; renderCards(); };
        controls.append(span, tab); shell.append(controls);
      }
      if (card.kind === 'text') {
        const text = node('textarea'); text.value = card.text || ''; text.maxLength = 4000;
        text.setAttribute('aria-label', t('dashboardText'));
        text.oninput = () => { card.text = text.value; };
        text.disabled = preview;
        shell.append(text);
      } else {
        const data = results[card.id];
        diagnose(shell,card);
        if (!data && !health[card.id]) shell.append(node('p', t('dashboardPending'), 'dashboard-note'));
        else if(data) {
          const metric = metricVersions[card.id];
          if (metric) shell.append(node('p', `${t('metricVersion')} · ${metric.name} · v${metric.version}`, 'dashboard-note'));
          const series = chartSeries(data, card.chart_selection);
          if (card.kind === 'table') shell.append(renderTable(data));
          else if (series && (card.kind !== 'pie' || pieAllowed(series))) shell.append(renderChart(series, card.kind));
          else shell.append(node('p', t('dashboardNoChart'), 'dashboard-note'));
          shell.append(node('small', `${t('audit')} #${data.audit_reference??data.audit_id}`, 'dashboard-audit'));
        }
      }
      list.append(shell);
    }
  }
  function renderList() {
    const list = $('dashboard-list'); list.replaceChildren();
    const query = listSearch.value.trim().toLocaleLowerCase();
    for (const item of items.filter(value => value.name.toLocaleLowerCase().includes(query))) {
      const button = node('button', item.name, 'dashboard-list-item'); button.type = 'button';
      button.classList.toggle('active', selected?.id === item.id);
      button.onclick = () => { void load(item.id); };
      list.append(button);
    }
    if (!items.length) list.append(node('p', t('dashboardEmpty'), 'dashboard-note'));
  }
  async function refreshList(epoch) {
    const next = await api('/agentsql/dashboards');
    if (!current(epoch)) return false;
    if (!Array.isArray(next)) throw Error('dashboards');
    items = next; renderList(); return true;
  }
  function edit(view, draft) {
    const restore = draft && draft.board.revision === view.revision;
    selected = restore ? draft.board : {id:view.id, name:view.name, tabs:view.tabs || [], cards:view.cards || [], revision:view.revision};
    if (restore) activeTab = draft.tab;
    if (activeTab && !selected.tabs.some(tab => tab.id === activeTab)) activeTab = '';
    if (!activeTab && !selected.cards.some(card => !card.tab_id) && selected.tabs.length) activeTab = selected.tabs[0].id;
    results = view.results || {}; metricVersions = view.metrics || {}; health=view.card_status||{};
    $('dashboard-name').value = restore ? draft.name : selected.name;
    $('dashboard-editor').hidden = false;
    renderList(); renderTabs(); renderCards(); status('');
  }
  async function load(id, draft) {
    const tab = selected?.id === id ? activeTab : '';
    clearEditor();
    const epoch = viewEpoch;
    status(t('reading'));
    try {
      const view = await api('/agentsql/dashboards/' + encodeURIComponent(id) + '?card_status=true');
      if (!current(epoch)) return false;
      if (view.id !== id) throw Error('dashboard');
      activeTab = tab;
      edit(view, draft);
      return true;
    } catch {
      if (current(epoch)) forgetBoard(id);
      return false;
    }
  }
  async function show() {
    if (active) return;
    sharingLabels();
    const draft = suspended; suspended = null;
    active = true; $('dashboards').hidden = false; $('dashboards-nav').classList.add('active');
    renderRecordChoices(); listSearch.placeholder = label('search'); addTab.textContent = label('addTab'); exportButton.textContent = label('export'); importButton.textContent = label('import'); status(t('reading'));
    const epoch = ++viewEpoch;
    try {
      if (!await refreshList(epoch) || !current(epoch)) return;
      status('');
      if (draft?.board.id && items.some(item => item.id === draft.board.id)) await load(draft.board.id, draft);
      else if (draft && !draft.board.id) edit(draft.board, draft);
    } catch { if (current(epoch)) status(t('failed'), true); }
  }
  $('dashboard-new').onclick = () => {
    clearEditor();
    selected = { name: '', tabs: [], cards: [], revision: 0 }; results = {}; activeTab = ''; preview = false;
    $('dashboard-name').value = ''; $('dashboard-editor').hidden = false;
    renderList(); renderTabs(); renderCards(); status(''); $('dashboard-name').focus();
  };
  $('dashboard-add-text').onclick = () => {
    if (!selected || selected.cards.length >= 32) return;
    selected.cards.push({ id: key(), kind: 'text', title: t('dashboardText'), text: '', tab_id: activeTab, span: 1 });
    renderCards();
  };
  $('dashboard-add-chart').onclick = () => {
    if (!selected || selected.cards.length >= 32 || !$('dashboard-record').value) return;
    selected.cards.push({ id: key(), kind: $('dashboard-kind').value, title: t('dashboardChart'), record_id: $('dashboard-record').value, tab_id: activeTab, span: 1 });
    renderCards();
  };
  $('dashboard-form').onsubmit = async event => {
    event.preventDefault(); if (!selected) return;
    const item = { ...selected, name: $('dashboard-name').value.trim() };
    if (!item.name) return;
    const epoch = viewEpoch;
    status(t('dashboardSaving'));
    try {
      const saved = await api('/agentsql/dashboards' + (item.id ? '/' + item.id : ''), item, item.id ? 'PUT' : 'POST');
      if (!current(epoch) || !await refreshList(epoch) || !current(epoch)) return;
      if (await load(saved.id)) status(t('dashboardSaved'));
    } catch { if (current(epoch)) status(t('failed'), true); }
  };
  $('dashboard-delete').onclick = async () => {
    if (!selected?.id || !confirm(t('dashboardConfirmDelete'))) return;
    let epoch = viewEpoch;
    try {
      await api('/agentsql/dashboards/' + selected.id + '?revision=' + selected.revision, undefined, 'DELETE');
      if (!current(epoch)) return;
      clearEditor(); epoch = viewEpoch;
      items = []; renderList();
      if (await refreshList(epoch) && current(epoch)) status(t('dashboardDeleted'));
    } catch { if (current(epoch)) status(t('failed'), true); }
  };
  function renderTabs() {
    tabs.replaceChildren();
    if (!selected) return;
    for (const item of [{id:'', name:label('all')}, ...(selected.tabs || [])]) {
      const row = node('div', undefined, 'dashboard-tab');
      const button = node('button', item.name); button.type = 'button'; button.classList.toggle('active', activeTab === item.id);
      button.onclick = () => { activeTab = item.id; renderTabs(); renderCards(); };
      row.append(button);
      if (item.id && !preview) {
        const name = node('input'); name.value = item.name; name.maxLength = 80; name.setAttribute('aria-label', label('tabName'));
        name.oninput = () => { item.name = name.value; button.textContent = item.name; };
        const remove = node('button', '×'); remove.type = 'button'; remove.title = label('removeTab');
        remove.onclick = () => { selected.cards.forEach(card => { if (card.tab_id === item.id) card.tab_id = ''; }); selected.tabs = selected.tabs.filter(tab => tab.id !== item.id); activeTab = ''; renderTabs(); renderCards(); };
        row.append(name, remove);
      }
      tabs.append(row);
    }
    addTab.hidden = preview || selected.tabs.length >= 8;
    $('dashboard-add-text').hidden = preview;
    $('dashboard-add-chart').hidden = preview;
    $('dashboard-record').hidden = preview;
    $('dashboard-kind').hidden = preview;
    $('dashboard-name').disabled = preview;
    $('dashboard-form').querySelector('[type="submit"]').hidden = preview;
    present.hidden = !canPresent(selected);
    present.textContent = label('present');
    previewButton.textContent = label(preview ? 'edit' : 'preview');
  }
  addTab.onclick = () => {
    if (!selected || selected.tabs.length >= 8) return;
    const tab = { id:key(), name:`${label('tabName')} ${selected.tabs.length + 1}` };
    selected.tabs.push(tab); activeTab = tab.id; renderTabs(); renderCards();
  };
  previewButton.onclick = async () => {
    if (!selected?.id) { status(label('saveFirst'), true); return; }
    if (!preview && !await load(selected.id)) return;
    preview = !preview; renderTabs(); renderCards();
  };
  exportButton.onclick = async () => {
    if (!active || !selected) return;
    if (selected.id) {
      const epoch = viewEpoch, {id, revision} = selected;
      try {
        const checked = await api('/agentsql/dashboards/' + encodeURIComponent(id) + '?check_configuration=true');
        if (!current(epoch)) return;
        if (checked.id !== id || checked.revision !== revision) throw Error('revision');
      } catch {
        if (current(epoch)) forgetBoard(id);
        return;
      }
    }
    if(Object.values(health).some(state=>!['ok','empty'].includes(state.status))){status(t('failed'),true);return;}
    const config = {format:'agentsql-dashboard-v1', name:selected.name, tabs:selected.tabs, cards:selected.cards};
    const url = URL.createObjectURL(new Blob([JSON.stringify(config, null, 2)], {type:'application/json'}));
    const link = node('a'); link.href = url; link.download = 'agentsql-dashboard.json'; link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  importButton.onclick = () => { importFile.value = ''; importFile.click(); };
  importFile.onchange = async () => {
    const file = importFile.files?.[0]; if (!file || file.size > 65536) { status(label('importError'), true); return; }
    const epoch = viewEpoch;
    try {
      const config = JSON.parse(await file.text());
      if (!current(epoch)) return;
      if (config.format !== 'agentsql-dashboard-v1' || typeof config.name !== 'string' || !Array.isArray(config.tabs) || !Array.isArray(config.cards) || config.tabs.length > 8 || config.cards.length > 32 || config.tabs.some(tab => !tab || typeof tab.id !== 'string' || typeof tab.name !== 'string') || config.cards.some(card => !card || typeof card.id !== 'string' || typeof card.kind !== 'string')) throw Error('invalid');
      clearEditor();
      selected = {name:config.name, tabs:config.tabs, cards:config.cards, revision:0}; results = {}; activeTab = ''; preview = false;
      $('dashboard-name').value = config.name; $('dashboard-editor').hidden = false;
      renderList(); renderTabs(); renderCards(); status(label('importReady'));
    } catch { if (current(epoch)) status(label('importError'), true); }
  };
  listSearch.oninput = renderList;
  return {
    show, openShared, hide: hidden, visible: () => active,
    setActor: user=>publication?.setActor(user),
    addAnswerCard(recordID, configuration) {
      if (!active || !records.some(record => String(record.id) === String(recordID))) return;
      if (!selected) $('dashboard-new').onclick();
      if (!selected || selected.cards.length >= 32 || preview) return;
      selected.cards.push({ id: key(), record_id: String(recordID), kind: configuration.kind, title: t('dashboardChart'),
        chart_selection: configuration.chart_selection, tab_id: activeTab, span: 1 });
      renderCards();
    },
    generate: (answers, id) => screen.fromChat(answers, id),
    setRecords(chat) {
      if (!chat) {
        lastSuccess.clear();hidden(); suspended = null; listSearch.value = '';
      } else screen.close();
      records = (chat?.records || []).filter(record => record.finish && !record.error && !record.action && record.sql);
      if (active) renderRecordChoices();
    },
    language() { if (active) { privateLink?.language(); publication?.language(); listSearch.placeholder = label('search'); addTab.textContent = label('addTab'); exportButton.textContent = label('export'); importButton.textContent = label('import'); renderList(); renderTabs(); renderCards(); renderRecordChoices(); } }
  };
}
