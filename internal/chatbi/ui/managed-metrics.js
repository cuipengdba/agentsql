import { matchesActivation, metricReview, renderMetricReview, sameDefinition, validMetric } from './metric-review.js';

export function setupManagedMetrics({api,t,node,get:$,canEdit,refresh,session}) {
  let current = null;
  let availableSources = [];
  let epoch = 0;
  const panel = $('metric-dialog');
  const form = $('metric-form');
  const reviewDialog = $('metric-review-dialog');
  const fieldNames = ['source','name','description','schema','table','column','aggregate',
    'join-fact','join-schema','join-table','join-key','group-schema','group-table','group-column','questions'];
  const formState = () => JSON.stringify(fieldNames.map(name=>$('metric-'+name).value));
  let baseline = '', pending = null, blocked = false, working = false, edits = 0;
  let activeSession = null, workspace = '';
  const sameScope = () => canEdit() && activeSession === session() && workspace === $('account-workspace').value;
  const dirty = () => formState() !== baseline;
  const restoreButtons = [];
  const say = (message, error=false) => {
    $('metric-status').textContent = message;
    $('metric-status').classList.toggle('error', error);
  };
  const versions = (item) => {
    restoreButtons.length = 0;
    $('metric-versions').replaceChildren();
    if (!item) return;
    for (const version of item.versions || []) {
      const entry = node('div', undefined, 'semantic-actions');
      entry.append(node('span', 'v'+version.version+' · '+version.definition.name));
      if (version.version === item.active_version) {
        entry.append(node('small', t('metricActive')));
      } else {
        const restore = node('button', t('metricRestore'));
        restore.type = 'button';
        restore.onclick = () => { if (item === current) review(version.version); };
        restoreButtons.push(restore);
        entry.append(restore);
      }
      $('metric-versions').append(entry);
    }
  };
  const updateColumn = () => {
    const count = $('metric-aggregate').value === 'count';
    $('metric-column').required = !count;
    $('metric-column').disabled = count;
  };
  function render(item, sources) {
    current = item;
    form.reset();
    const datasource = $('metric-source');
    datasource.replaceChildren();
    for (const source of sources.filter(source => source.type === 'pg' || source.type === 'mysql')) {
      const option = node('option', source.name);
      option.value = String(source.id);
      option.dataset.dialect = source.type;
      datasource.append(option);
    }
    if (item) datasource.value = String(item.datasource);
    datasource.disabled = Boolean(item);
    const definition = item?.draft || item?.versions.find(version => version.version === item.active_version)?.definition;
    for (const [field, fallback] of Object.entries({name:'',description:'',schema:'public',table:'',column:'',aggregate:'count'})) {
      $('metric-'+field).value = definition?.[field] ?? fallback;
    }
    const join = definition?.join;
    const dimension = definition?.dimension;
    $('metric-join-fact').value = join?.fact_column ?? '';
    $('metric-join-schema').value = join?.lookup_key.schema ?? '';
    $('metric-join-table').value = join?.lookup_key.table ?? '';
    $('metric-join-key').value = join?.lookup_key.name ?? '';
    $('metric-group-schema').value = dimension?.schema ?? '';
    $('metric-group-table').value = dimension?.table ?? '';
    $('metric-group-column').value = dimension?.name ?? '';
    $('metric-questions').value = (definition?.verified_questions ?? []).join('\n');
    const setDialect = () => {
      const mysql = datasource.selectedOptions[0]?.dataset.dialect === 'mysql';
      const scope = $('metric-join-fact').closest('details');
      if (scope) scope.hidden = mysql;
      if (!item) $('metric-schema').value = mysql ? '' : 'public';
      for (const id of ['join-fact','join-schema','join-table','join-key','group-schema','group-table','group-column']) {
        const input = $('metric-'+id);
        input.disabled = mysql;
        if (mysql) input.value = '';
      }
    };
    datasource.onchange = setDialect;
    setDialect();
    updateColumn();
    versions(item);
    baseline = formState();
    blocked = false;
    updateActions();
  }
  function updateActions() {
    const stale = !sameScope() || !current || String(current.datasource) !== $('metric-source').value;
    const changed = Boolean(current && dirty());
    const savingDisabled = working || blocked || Boolean(pending) || !sameScope() || !$('metric-source').value;
    const actionsDisabled = savingDisabled || stale || changed;
    const full = (current?.versions.length ?? 0) >= 50;
    form.inert = working;
    $('metric-save').disabled = savingDisabled;
    $('metric-close').disabled = working;
    $('metric-publish').disabled = actionsDisabled || !current?.draft || full;
    for (const button of restoreButtons) button.disabled = actionsDisabled;
    $('metric-review-back').disabled = working;
    $('metric-review-confirm').disabled = working || blocked || changed || stale || !pending;
    $('metric-review-state').textContent = blocked ? '' : changed ? t('metricReviewDirty') : full ? t('metricReviewLimit') : '';
  }
  function dismiss() {
    pending = null;
    if (reviewDialog.open) reviewDialog.close();
    $('metric-review-rows').replaceChildren();
    $('metric-review-notes').replaceChildren();
    $('metric-review-meta').textContent = '';
    updateActions();
  }
  function stop(message) {
    blocked = true;
    dismiss();
    say(t(message),true);
  }
  function failure(error, writing) {
    if (error?.status === 403 || error?.status === 401) return stop('metricReviewDenied');
    if (error?.status === 404 || error?.status === 409) return stop('metricReviewStale');
    if (writing && error?.status!==400 && error?.status!==422) return stop('metricReviewUnknown');
    dismiss();
    say(t(writing ? 'failed' : 'metricReviewReadFailed'),true);
  }
  function review(historical) {
    if (!panel.open || working || pending || blocked || !current || !sameScope()) return;
    if (dirty()) { updateActions(); return; }
    const plan = metricReview(current,historical);
    if (!plan || String(plan.datasource)!==$('metric-source').value) return stop('metricReviewStale');
    pending = {plan, edits};
    say('');
    renderMetricReview(plan,{t,node,get:$});
    updateActions();
    reviewDialog.showModal();
    $('metric-review-back').focus();
  }
  function live(request) {
    if (request !== epoch || !panel.open) return false;
    if (sameScope()) return true;
    dismiss();
    panel.close();
    return false;
  }
  async function refreshList(request) {
    try { await refresh(); }
    catch { if (live(request)) say(t('metricReviewRefresh'),true); }
  }
  async function confirmReview() {
    if (working || !pending || !panel.open || !reviewDialog.open || blocked) return;
    const ticket = pending, {plan}=ticket;
    if (!sameScope() || dirty() || edits!==ticket.edits) return stop('metricReviewStale');
    const request = ++epoch;
    working = true;
    updateActions();
    let writing = false;
    try {
      const path='/agentsql/metrics/'+encodeURIComponent(plan.id);
      const latest = await api(path);
      if (!live(request)) return;
      // Never silently substitute a newer draft or version for the reviewed selection.
      if (!reviewDialog.open || pending!==ticket || dirty() || edits!==ticket.edits ||
          metricReview(latest,plan.historical)?.fingerprint!==plan.fingerprint ||
          metricReview(current,plan.historical)?.fingerprint!==plan.fingerprint) {
        stop('metricReviewStale'); return;
      }
      writing = true;
      const saved = await api(path+'/activate',{revision:plan.revision,restore_version:plan.historical},'POST');
      if (!live(request)) return;
      if (!matchesActivation(plan,saved) || dirty() || edits!==ticket.edits) {
        stop('metricReviewUnknown'); return;
      }
      dismiss();
      render(saved,availableSources);
      say(t('metricVersion')+' · v'+saved.active_version);
      await refreshList(request);
    } catch (error) {
      if (live(request)) failure(error,writing);
    } finally {
      if (request===epoch) { working=false; updateActions(); }
    }
  }
  async function open(item, sources) {
    if (!canEdit() || working || panel.open) return;
    availableSources = sources;
    const request = ++epoch;
    activeSession = session();
    workspace = $('account-workspace').value;
    say('');
    try {
      const detail = item ? await api('/agentsql/metrics/'+encodeURIComponent(item.id)) : null;
      if (request !== epoch || !sameScope()) return;
      if (item && (!validMetric(detail) || detail.id!==item.id ||
          (item.datasource && detail.datasource!==item.datasource))) throw new Error('stale');
      render(detail, sources);
      panel.showModal();
    } catch {
      if (request!==epoch || !sameScope()) return;
      render(null, []);
      stop('metricReviewReadFailed');
      if (!panel.open) panel.showModal();
    }
  }
  form.onsubmit = async event => {
    event.preventDefault();
    if (!panel.open || !sameScope() || working || blocked || pending || !$('metric-source').value) return;
    const previous = current, submitted = formState(), change = edits;
    const definition = Object.fromEntries(['name','description','schema','table','column','aggregate'].map(key=>[key,$('metric-'+key).value]));
    if (definition.aggregate === 'count') definition.column='';
    const [factColumn, joinSchema, joinTable, lookupColumn] =
      ['join-fact','join-schema','join-table','join-key'].map(field => $('metric-'+field).value);
    const [groupSchema, groupTable, groupColumn] =
      ['group-schema','group-table','group-column'].map(field => $('metric-'+field).value);
    if ([factColumn, joinSchema, joinTable, lookupColumn].some(Boolean)) {
      if (![factColumn, joinSchema, joinTable, lookupColumn].every(Boolean)) {
        say(t('metricScopeIncomplete'), true); return;
      }
      definition.join = {fact_column:factColumn, lookup_key:{schema:joinSchema, table:joinTable, name:lookupColumn}};
    }
    if ([groupSchema, groupTable, groupColumn].some(Boolean)) {
      if (![groupSchema, groupTable, groupColumn].every(Boolean)) {
        say(t('metricScopeIncomplete'), true); return;
      }
      definition.dimension = {schema:groupSchema, table:groupTable, name:groupColumn};
    }
    const questions = $('metric-questions').value.split('\n').map(question => question.trim()).filter(Boolean);
    if (questions.length > 5) { say(t('metricExampleHelp'), true); return; }
    if (questions.length) definition.verified_questions = questions;
    const request = ++epoch;
    working = true;
    updateActions();
    try {
      const body = {datasource:$('metric-source').value, revision:previous?.revision ?? 0, definition};
      if (previous) body.id = previous.id;
      const saved = await api('/agentsql/metrics', body, 'PUT');
      if (!live(request)) return;
      if (!validMetric(saved) || saved.revision!==body.revision+1 || (previous && saved.id!==previous.id) ||
          String(saved.datasource)!==body.datasource || !sameDefinition(saved.draft,definition) ||
          formState()!==submitted || edits!==change) {
        stop('metricReviewUnknown'); return;
      }
      render(saved,availableSources);
      say(t('metricDraftSaved'));
      await refreshList(request);
    } catch (error) {
      if (live(request)) failure(error,true);
    } finally {
      if (request===epoch) { working=false; updateActions(); }
    }
  };
  function edited() {
    edits++;
    if (pending && !working) dismiss();
    if (!blocked) say('');
    updateActions();
  }
  form.addEventListener('input',edited);
  form.addEventListener('change',edited);
  $('metric-aggregate').onchange = updateColumn;
  $('metric-publish').onclick = () => review(0);
  $('metric-close').onclick = () => { if (!working && !pending) panel.close(); };
  $('metric-review-confirm').onclick = confirmReview;
  $('metric-review-back').onclick = () => { if (!working) dismiss(); };
  reviewDialog.oncancel = event => { event.preventDefault(); if (!working) dismiss(); };
  reviewDialog.onclose = () => { if (!reviewDialog.open && pending && !working) dismiss(); };
  panel.oncancel = event => { if (working || pending) event.preventDefault(); };
  panel.onclose = () => {
    if (panel.open) return;
    epoch++;
    current = null;
    activeSession = null;
    working = false;
    dismiss();
  };
  return {open};
}
