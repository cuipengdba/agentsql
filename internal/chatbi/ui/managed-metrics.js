export function setupManagedMetrics({api,t,node,get:$,canEdit,refresh}) {
  let current = null;
  let availableSources = [];
  let epoch = 0;
  const panel = $('metric-dialog');
  const form = $('metric-form');
  const say = (message, error=false) => {
    $('metric-status').textContent = message;
    $('metric-status').classList.toggle('error', error);
  };
  const versions = (item) => {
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
        restore.onclick = () => void activate(version.version, restore);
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
    for (const source of sources.filter(source => source.type === 'pg')) {
      const option = node('option', source.name);
      option.value = String(source.id);
      datasource.append(option);
    }
    if (item) datasource.value = String(item.datasource);
    datasource.disabled = Boolean(item);
    const definition = item?.draft || item?.versions.find(version => version.version === item.active_version)?.definition;
    for (const [field, fallback] of Object.entries({name:'',description:'',schema:'public',table:'',column:'',aggregate:'count'})) {
      $('metric-'+field).value = definition?.[field] ?? fallback;
    }
    updateColumn();
    $('metric-publish').disabled = !item?.draft;
    $('metric-save').disabled = !datasource.value;
    versions(item);
  }
  async function activate(historical, button) {
    if (!current || !canEdit() || !window.confirm(t(historical ? 'metricRestoreConfirm' : 'metricPublishConfirm'))) return;
    const request = ++epoch;
    const item = current;
    button.disabled = true;
    try {
      const saved = await api('/agentsql/metrics/'+encodeURIComponent(item.id)+'/activate',
        {revision:item.revision, restore_version:historical}, 'POST');
      if (request !== epoch || !panel.open) return;
      render(saved, availableSources);
      say(t('metricVersion')+' · v'+saved.active_version);
      await refresh();
    } catch { if (request === epoch && panel.open) say(t('failed'), true); }
    finally { if (request === epoch && panel.open) button.disabled = button.id==='metric-publish' && !current?.draft; }
  }
  async function open(item, sources) {
    if (!canEdit()) return;
    availableSources = sources;
    const request = ++epoch;
    say('');
    try {
      const detail = item ? await api('/agentsql/metrics/'+encodeURIComponent(item.id)) : null;
      if (request !== epoch || !canEdit()) return;
      render(detail, sources);
      if (!panel.open) panel.showModal();
    } catch { say(t('failed'), true); if (!panel.open && canEdit()) { render(null, []); panel.showModal(); } }
  }
  form.onsubmit = async event => {
    event.preventDefault();
    if (!canEdit()) return;
    const request = ++epoch, previous = current;
    const definition = Object.fromEntries(['name','description','schema','table','column','aggregate'].map(key=>[key,$('metric-'+key).value]));
    if (definition.aggregate === 'count') definition.column='';
    $('metric-save').disabled = true;
    try {
      const body = {datasource:$('metric-source').value, revision:previous?.revision ?? 0, definition};
      if (previous) body.id = previous.id;
      const saved = await api('/agentsql/metrics', body, 'PUT');
      if (request !== epoch || !panel.open) return;
      current = saved;
      $('metric-source').disabled = true;
      $('metric-publish').disabled = false;
      versions(saved);
      say(t('metricDraftSaved'));
      await refresh();
    } catch { if (request === epoch && panel.open) say(t('failed'), true); }
    finally { if (request === epoch && panel.open) $('metric-save').disabled = false; }
  };
  $('metric-aggregate').onchange = updateColumn;
  $('metric-publish').onclick = () => void activate(0, $('metric-publish'));
  $('metric-close').onclick = () => panel.close();
  panel.onclose = () => { epoch++; current = null; };
  return {open};
}
