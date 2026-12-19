import { chartSeries, renderChart } from './chart.js';

const endpoint = '/agentsql/dashboards';
const maxCards = 6;
const positiveID = id => (typeof id === 'string' || Number.isSafeInteger(id)) && /^[1-9]\d{0,19}$/.test(String(id));
const dashboardID = id => typeof id === 'string' && /^[a-f0-9]{32}$/.test(id);
const isID = field => /(?:^|[_\s-])id$|(?:编号|标识|编码|序号|号码|手机号|主键|代码)$/i.test(field.trim()) ||
  /(?:ID|Id)$/.test(field.trim());
const strings = {
  'zh-CN': {
    heading:'生成 BI 大屏', name:'大屏名称', defaultName:'经营分析大屏', choose:'选择本次对话的结果',
    notice:'选择 1 至 6 项。保存为个人仪表板后，每次打开和刷新都会按当前权限重新查询并记录审计。',
    label:'卡片标题', create:'保存并生成', cancel:'取消', saving:'正在保存…',
    uncertain:'未能确认保存结果。请先在仪表板列表中核对，避免重复创建。',
    reading:'正在按当前权限重新查询…', unavailable:'本次读取未完成，已清空大屏。请检查数据源和权限后刷新。',
    paused:'页面已离开前台，数据已清空。请刷新以重新读取。', title:'BI 大屏',
    readAt:'读取于', refresh:'刷新数据', close:'关闭', full:'全屏', exit:'退出全屏',
    windowed:'浏览器未允许全屏，已保留窗口展示。', audit:'审计', clipped:'查询结果已截断',
    kpi:'指标', bar:'柱状图', line:'趋势图', table:'明细表', empty:'暂无数据',
    rows:'行', fields:'列', shown:'展示', item:'结果', metric:'指标版本',
  },
  en: {
    heading:'Generate BI screen', name:'Screen name', defaultName:'Business overview', choose:'Select results from this conversation',
    notice:'Choose 1 to 6 results. This saves a personal dashboard. Opening or refreshing it reruns and audits each query under current permissions.',
    label:'Card title', create:'Save and generate', cancel:'Cancel', saving:'Saving…',
    uncertain:'Save not confirmed. Check your dashboards before creating another copy.',
    reading:'Checking access and querying…', unavailable:'The screen was cleared. Check data sources and permissions before refreshing.',
    paused:'The screen was cleared while the tab was hidden. Refresh to query again.', title:'BI screen',
    readAt:'Read at', refresh:'Refresh data', close:'Close', full:'Full screen', exit:'Exit full screen',
    windowed:'Full screen unavailable. The window view remains open.', audit:'Audit', clipped:'Query result truncated',
    kpi:'Metric', bar:'Bar chart', line:'Trend', table:'Details', empty:'No data',
    rows:'rows', fields:'columns', shown:'Showing', item:'Result', metric:'Metric version',
  },
};
const language = () => document.documentElement.lang === 'en' ? 'en' : 'zh-CN';
const t = key => strings[language()][key];

function validResult(data) {
  return positiveID(data?.audit_id) && Array.isArray(data.fields) && data.fields.length > 0 &&
    data.fields.every(field => typeof field === 'string' && field.trim()) &&
    new Set(data.fields).size === data.fields.length && Array.isArray(data.data) &&
    data.data.every(row => row && typeof row === 'object' && !Array.isArray(row));
}

export function screenSource(record) {
  return positiveID(record?.id) && record.finish === true && !record.error && !record.action &&
    validResult(record.data) && record.data.data.length > 0;
}

export function canPresent(board) {
  return dashboardID(board?.id) && !board.tabs?.length && Array.isArray(board.cards) &&
    board.cards.length > 0 && board.cards.length <= maxCards &&
    board.cards.every(card => positiveID(card?.record_id) &&
      (positiveID(card.id) || dashboardID(card.id)) && !card.tab_id && !card.chart_selection &&
      ['line','bar','table'].includes(card.kind));
}

// No totals, forecasts or sorting. An ambiguous shape stays a table. A single
// decimal string can be shown as received, even if it is too large to plot.
export function screenShape(result) {
  const {fields, data} = result;
  if (!data.length) return {kind:'table'};
  if (data.length === 1 && fields.length === 1 && !result.truncated && !isID(fields[0])) {
    const raw = Object.hasOwn(data[0], fields[0]) ? data[0][fields[0]] : null;
    if ((typeof raw === 'string' && /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?%?$/i.test(raw.trim())) ||
        (typeof raw === 'number' && Number.isFinite(raw) && Math.abs(raw) < Number.MAX_SAFE_INTEGER)) {
      return {kind:'kpi', value:String(raw)};
    }
  }
  if (fields.length !== 2 || data.length < 2) return {kind:'table'};
  const series = chartSeries(result);
  if (!series || isID(series.valueField) || isID(series.labelField) || series.measures.length !== 1) return {kind:'table'};
  const labels = data.map(row => {
    const key = series.labelField;
    if (!Object.hasOwn(row,key) || !['string','number'].includes(typeof row[key])) return '';
    return String(row[key]).trim();
  });
  if (labels.includes('') || new Set(labels).size !== labels.length) return {kind:'table'};
  const chronological = labels.every((value,i) =>
    /^\d{4}(-(?:0[1-9]|1[0-2])(?:-(?:0[1-9]|[12]\d|3[01]))?)?$/.test(value) &&
    (value.length !== 10 || new Date(value).toISOString().slice(0,10) === value) &&
    (!i || (value.length === labels[i-1].length && value > labels[i-1])));
  if (!chronological && labels.every(label => Number.isFinite(Number(label)))) return {kind:'table'};
  return {kind:chronological ? 'line' : 'bar', series};
}

// Only the approved dashboard schema crosses the write boundary. Do not
// serialize the selected records, answer data, query text, or audit history.
export function screenDraft(name, choices, key) {
  if (!name.trim() || name.length > 120 || choices.length < 1 || choices.length > maxCards ||
      new Set(choices.map(item => String(item.id))).size !== choices.length) throw Error('Invalid screen');
  const cards = choices.map(({id, kind, title}) => {
    if (!positiveID(id) || !title.trim() || title.length > 120 || !['kpi','line','bar','table'].includes(kind)) {
      throw Error('Invalid card');
    }
    return {id:key(), record_id:String(id), kind:kind === 'kpi' ? 'table' : kind,
      title:title.trim(), span:kind === 'table' ? 2 : 1};
  });
  return {name:name.trim(), revision:0, tabs:[], cards};
}

export function screenPanels(view, id) {
  if (!canPresent(view) || view.id !== id || new Set(view.cards.map(card => String(card.id))).size !== view.cards.length) {
    throw Error('Screen configuration unavailable');
  }
  return view.cards.map(card => {
    const result = Object.hasOwn(view.results || {}, card.id) && view.results[card.id];
    if (!validResult(result)) throw Error('Audited result required');
    return {card, result, metric:view.metrics?.[card.id], ...screenShape(result)};
  });
}

export function setupBIScreen({api, node, onDenied}) {
  const make = (tag, id, text, cls) => {
    const el = node(tag, text, cls);
    el.id = id;
    return el;
  };
  const button = (id, label, action) => {
    const el = make('button', id, label);
    el.type = 'button';
    el.onclick = action;
    return el;
  };
  const builder = make('dialog', 'bi-builder');
  const screen = make('dialog', 'bi-screen');
  builder.setAttribute('aria-labelledby', 'bi-builder-heading');
  screen.setAttribute('aria-labelledby', 'bi-screen-heading');
  document.body.append(builder, screen);
  let epoch = 0, request, frame, screenID;
  const current = generation => generation === epoch;
  function invalidate() {
    ++epoch;
    request?.abort();
    request = undefined;
  }
  function close() {
    invalidate();
    if (frame && document.fullscreenElement === frame) void document.exitFullscreen().catch(() => {});
    for (const dialog of [builder, screen]) {
      if (dialog.open) dialog.close();
      dialog.replaceChildren();
    }
    frame = screenID = undefined;
  }
  for (const dialog of [builder, screen]) {
    dialog.oncancel = event => { event.preventDefault(); close(); };
  }
  window.addEventListener('pagehide', close);
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) return;
    if (builder.open) close();
    if (screen.open) {
      invalidate();
      resetScreen(t('paused'));
    }
  });

  function fromChat(records, recordID) {
    close();
    const generation = epoch;
    const options = new Map();
    for (const record of records) {
      const id = String(record.id);
      if (!screenSource(record) || options.has(id)) continue;
      const {kind,series} = screenShape(record.data);
      const title = kind === 'kpi' ? record.data.fields[0] : series ? series.valueField :
        t('item') + ' ' + (options.size + 1);
      options.set(id, {id, kind, title:title.slice(0,120), question:record.question, picked:id === String(recordID)});
    }
    if (!options.has(String(recordID))) return;
    const heading = make('h2','bi-builder-heading',t('heading'));
    const form = node('form');
    const name = make('input','bi-title');
    name.required = true; name.maxLength = 120; name.value = t('defaultName');
    const nameLabel = node('label',t('name')); nameLabel.htmlFor = name.id;
    const list = node('fieldset');
    list.append(node('legend',t('choose')));
    const count = node('output');
    const submit = make('button','bi-create',t('create'),'primary'); submit.type = 'submit';
    const cancel = button('bi-cancel',t('cancel'),close);
    const info = node('p', t('notice')); info.setAttribute('role','status');
    const picked = () => [...options.values()].filter(item => item.picked);
    let saving = false;
    function update() {
      const selected = picked();
      count.textContent = selected.length + ' / ' + maxCards;
      for (const item of options.values()) {
        item.check.disabled = saving || (!item.picked && selected.length >= maxCards);
        item.input.hidden = !item.picked;
        item.input.disabled = !item.picked || saving;
      }
      submit.disabled = saving || !name.value.trim() || !selected.length || selected.some(item => !item.title.trim());
    }
    for (const item of options.values()) {
      const row = node('div',undefined,'bi-choice');
      const check = node('input'); check.type = 'checkbox'; check.checked = item.picked; check.value = item.id;
      const label = node('label');
      label.append(check, node('span',item.question || item.title), node('small', t(item.kind)));
      const input = node('input'); input.maxLength = 120; input.value = item.title;
      input.setAttribute('aria-label',t('label')+' · '+(item.question || item.id));
      item.check = check; item.input = input;
      check.onchange = () => { item.picked = check.checked; update(); };
      input.oninput = () => { item.title = input.value; update(); };
      row.append(label, input); list.append(row);
    }
    name.oninput = update;
    const footer = node('div',undefined,'bi-controls');
    footer.append(count, cancel, submit);
    form.append(heading,nameLabel,name,list,info,footer);
    form.onsubmit = async event => {
      event.preventDefault();
      if (!current(generation) || saving || submit.disabled) return;
      const draft = screenDraft(name.value,picked(),() => crypto.randomUUID().replaceAll('-',''));
      saving = true; name.disabled = true; update();
      info.textContent = t('saving');
      request = new AbortController();
      try {
        const saved = await api(endpoint,draft,'POST',request.signal);
        if (!current(generation)) return;
        if (!dashboardID(saved?.id)) throw Error('Unknown save outcome');
        fromDashboard(saved.id);
      } catch {
        if (current(generation)) info.textContent = t('uncertain');
      }
    };
    builder.append(form);
    update(); builder.showModal(); name.focus(); name.select();
  }

  function detailTable(result) {
    const wrap = node('div', undefined,'bi-table');
    if (!result.data.length) {
      wrap.append(node('p', t('empty')));
      return wrap;
    }
    const table = node('table'), head = node('thead'), row = node('tr'), body = node('tbody');
    const fields = result.fields.slice(0,8);
    for (const field of fields) row.append(node('th',field));
    head.append(row);
    for (const data of result.data.slice(0,8)) {
      const line = node('tr');
      for (const field of fields) {
        const value = Object.hasOwn(data,field) ? data[field] : null;
        line.append(node('td',value == null ? '—' : String(value)));
      }
      body.append(line);
    }
    table.append(head,body); wrap.append(table);
    return wrap;
  }

  function panel({card,result,kind,value,series,metric}) {
    const box = node('article', undefined, 'bi-panel');
    box.dataset.kind = kind;
    const head = node('div',undefined,'bi-panel-head');
    head.append(node('h3',card.title || t(kind)),node('small',t('audit')+' #'+result.audit_id));
    box.append(head);
    if (metric) box.append(node('small',t('metric')+' · '+metric.name+' v'+metric.version));
    if (kind === 'kpi') {
      box.append(node('strong',value,'bi-value'));
    } else if (series) {
      const figure = renderChart(series,kind,kind === 'line' ? ['#52e4c4'] : ['#72afff'], true);
      for (const bar of figure.querySelectorAll('rect')) bar.setAttribute('rx','4');
      box.append(figure);
    } else {
      box.append(detailTable(result));
      const rows = result.data.length, fields = result.fields.length;
      if (rows > 8 || fields > 8) box.append(node('small',
        t('shown')+' '+Math.min(rows,8)+'/'+rows+' '+t('rows')+' · '+Math.min(fields,8)+'/'+fields+' '+t('fields')));
    }
    if (result.truncated) box.append(node('strong',t('clipped'),'bi-warning'));
    return box;
  }

  function resetScreen(message) {
    const grid = frame.querySelector('.bi-grid');
    grid.replaceChildren();
    frame.querySelector('#bi-screen-heading').textContent = t('title');
    frame.querySelector('#bi-status').textContent = message;
    frame.querySelector('#bi-refresh').disabled = false;
    return grid;
  }

  async function refresh() {
    if (!screen.open || document.hidden) return;
    invalidate();
    const generation = epoch;
    const grid = resetScreen(t('reading'));
    const reload = frame.querySelector('#bi-refresh');
    reload.disabled = true;
    request = new AbortController();
    try {
      const view = await api(endpoint+'/'+screenID,undefined,'GET',request.signal);
      if (!current(generation) || !screen.open || document.hidden) return;
      const panels = screenPanels(view,screenID);
      const tiles = node('div', undefined,'bi-kpis');
      const charts = node('div', undefined,'bi-charts');
      const tables = node('div', undefined,'bi-tables');
      for (const item of panels) {
        const group = item.kind === 'kpi' ? tiles : item.kind === 'table' ? tables : charts;
        group.append(panel(item));
      }
      for (const group of [tiles,charts,tables]) if (group.children.length) grid.append(group);
      frame.querySelector('#bi-screen-heading').textContent = view.name;
      frame.querySelector('#bi-status').textContent = t('readAt')+' '+new Date().toLocaleTimeString(language(),{hour12:false});
    } catch (error) {
      if (current(generation)) {
        resetScreen(t('unavailable'));
        if ([401,403,404].includes(error?.status)) onDenied?.(screenID);
      }
    } finally {
      if (current(generation)) reload.disabled = false;
    }
  }

  function fromDashboard(id) {
    close();
    if (!dashboardID(id) || document.hidden) return;
    screenID = id;
    frame = node('div',undefined,'bi-frame');
    const top = node('div',undefined,'bi-heading');
    const group = node('div',undefined,'bi-title-group');
    const mark = node('div',undefined,'bi-wordmark');
    mark.append(node('i'),node('i'),node('i'),document.createTextNode('AgentSQL'));
    const heading = make('h2','bi-screen-heading',t('title'));
    const status = make('p','bi-status'); status.setAttribute('role','status');
    group.append(mark,heading);
    const actions = node('div',undefined,'bi-controls');
    const target = frame;
    const full = button('bi-fullscreen',t('full'),async () => {
      try {
        if (document.fullscreenElement === target) await document.exitFullscreen();
        else await target.requestFullscreen();
      } catch {
        if (target === frame) status.textContent = t('windowed');
      }
    });
    target.onfullscreenchange = () => {
      full.textContent = t(document.fullscreenElement === target ? 'exit' : 'full');
    };
    full.hidden = !document.fullscreenEnabled || !target.requestFullscreen;
    actions.append(button('bi-refresh',t('refresh'),refresh), full, button('bi-close',t('close'),close));
    top.append(group,status,actions);
    frame.append(top, node('div',undefined,'bi-grid'));
    screen.append(frame); screen.showModal();
    void refresh();
  }
  return {fromChat,fromDashboard,close};
}
