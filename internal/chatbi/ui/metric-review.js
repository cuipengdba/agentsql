export function addMetricReviewLabels(copy) {
  Object.assign(copy['zh-CN'], {
    metricReviewPublish:'核对指标发布', metricReviewRestore:'核对历史版本恢复',
    metricReviewPublishOK:'确认发布', metricReviewRestoreOK:'确认恢复', metricReviewCancel:'返回编辑',
    metricReviewCurrent:'当前生效', metricReviewFirst:'尚未发布', metricReviewDraft:'已保存草稿',
    metricReviewTarget:'目标版本', metricReviewField:'口径内容', metricReviewRevision:'修订号',
    metricReviewChanged:'有变化', metricReviewSame:'两个版本的口径内容相同。',
    metricReviewGroup:'分组维度', metricReviewJoin:'关联条件', metricReviewQuestions:'已验证问题',
    metricReviewAdded:'新增', metricReviewRemoved:'移除',
    metricReviewJoinWarning:'聚合按匹配行计算。同一条主表记录匹配多条关联记录时，可能被重复统计。',
    metricReviewKeep:'恢复会切换生效版本，已保存草稿将保留。',
    metricReviewDirty:'表单有未保存的修改。请先保存草稿，或关闭后重新打开指标，再发布或恢复。',
    metricReviewStale:'指标已变化或当前不可用。请关闭后重新打开指标，核对最新修订。',
    metricReviewReadFailed:'未能核对最新修订，未提交变更。请检查连接后重新核对。',
    metricReviewUnknown:'无法确认保存结果。请关闭后重新打开指标，核对最新版本，避免重复提交。',
    metricReviewDenied:'操作未获授权。请核对身份、指标管理权限和数据源授权。',
    metricReviewLimit:'已达到版本数上限，仍可恢复历史版本。',
    metricReviewRefresh:'已确认变更。列表刷新失败，请重新打开指标列表。'
  });
  Object.assign(copy.en, {
    metricReviewPublish:'Review metric publication', metricReviewRestore:'Review version restore',
    metricReviewPublishOK:'Confirm publication', metricReviewRestoreOK:'Confirm restore', metricReviewCancel:'Back to editing',
    metricReviewCurrent:'Active', metricReviewFirst:'Not yet published', metricReviewDraft:'Saved draft',
    metricReviewTarget:'Target version', metricReviewField:'Definition', metricReviewRevision:'Revision',
    metricReviewChanged:'Changed', metricReviewSame:'Both versions have the same definition.',
    metricReviewGroup:'Grouping dimension', metricReviewJoin:'Join condition', metricReviewQuestions:'Verified questions',
    metricReviewAdded:'Added', metricReviewRemoved:'Removed',
    metricReviewJoinWarning:'Aggregates count matching rows. Multiple matches can count the same fact row more than once.',
    metricReviewKeep:'Restoring switches the active version and keeps the saved draft.',
    metricReviewDirty:'Unsaved edits block publication and restore. Save the draft or close and reopen the metric.',
    metricReviewStale:'This metric changed or is unavailable. Close and reopen it to review its current revision.',
    metricReviewReadFailed:'The latest revision could not be checked. Nothing was submitted. Check the connection and review again.',
    metricReviewUnknown:'The write is unconfirmed. Close and reopen this metric to check the latest version before trying again.',
    metricReviewDenied:'Access denied. Check your identity, metric management rights and data source permissions.',
    metricReviewLimit:'The version limit was reached. Historical versions can still be restored.',
    metricReviewRefresh:'The change was confirmed. Refresh failed. Reopen the metric list.'
  });
}

const aggregateNames = {count:'metricCount',sum:'metricSum',avg:'metricAvg',min:'metricMin',max:'metricMax'};
const columnPath = column => column ? [column.schema,column.table,column.name] : null;
const key = value => JSON.stringify(value);
const fields = definition => !definition ? null : [
  definition.name, definition.description ?? '', definition.schema, definition.table,
  definition.aggregate, definition.column ?? '', columnPath(definition.dimension),
  definition.join ? [definition.join.fact_column, columnPath(definition.join.lookup_key)] : null,
  definition.verified_questions ?? []
];

export const sameDefinition = (left, right) => key(fields(left)) === key(fields(right));

function validDefinition(value) {
  const text = word => typeof word === 'string' && word.length > 0;
  const validColumn = column => Boolean(column && columnPath(column).every(text));
  return value && text(value.name) && text(value.schema) && text(value.table) &&
    Object.hasOwn(aggregateNames,value.aggregate) &&
    (value.aggregate==='count' ? !value.column : text(value.column)) &&
    (!value.dimension || validColumn(value.dimension)) &&
    (!value.join || (text(value.join.fact_column) && validColumn(value.join.lookup_key))) &&
    (value.verified_questions === undefined ||
      (Array.isArray(value.verified_questions) && value.verified_questions.length<=5 && value.verified_questions.every(text)));
}

export function validMetric(item) {
  return Boolean(item && item.id && item.datasource &&
    Number.isSafeInteger(item.revision) && item.revision>0 &&
    Number.isInteger(item.active_version) && item.active_version>=0 &&
    Array.isArray(item.versions) && item.active_version<=item.versions.length &&
    (item.active_version>0 || (!item.versions.length && item.draft)) &&
    (!item.draft || validDefinition(item.draft)) &&
    item.versions.every((v,index)=>v?.version===index+1 && validDefinition(v.definition)));
}

export function metricReview(item, historical) {
  if (!validMetric(item) || !Number.isInteger(historical) || historical<0 ||
      historical>item.versions.length || (historical && historical===item.active_version) ||
      (!historical && (!item.draft || item.versions.length>=50))) return null;
  const active = item.versions[item.active_version-1]?.definition;
  const target = historical ? item.versions[historical-1].definition : item.draft;
  const next = historical || item.versions.length+1;
  const before = active?.verified_questions || [];
  const after = target.verified_questions || [];
  return {
    active, target, next, historical, id:item.id, datasource:item.datasource, revision:item.revision,
    current:item.active_version, draft:item.draft,
    added:after.filter(q=>!before.includes(q)), removed:before.filter(q=>!after.includes(q)),
    // Compare the exact saved target and active state, including order, before sending the reviewed revision.
    fingerprint:key([item.id,item.datasource,item.revision,item.active_version,historical,next,
      fields(active),fields(target),fields(item.draft)])
  };
}

export function matchesActivation(review, saved) {
  return validMetric(saved) && saved.id===review.id && saved.datasource===review.datasource &&
    saved.revision===review.revision+1 && saved.active_version===review.next &&
    sameDefinition(review.target,saved.versions[saved.active_version-1]?.definition) &&
    (review.historical ? sameDefinition(review.draft,saved.draft) : !saved.draft);
}

export function renderMetricReview(review, {node,t,get:$}) {
  const {active,target,historical}=review;
  $('metric-review-title').textContent=t(historical ? 'metricReviewRestore' : 'metricReviewPublish');
  $('metric-review-confirm').textContent=t(historical ? 'metricReviewRestoreOK' : 'metricReviewPublishOK');
  $('metric-review-meta').textContent=[
    t('datasource')+' '+review.datasource, 'ID '+review.id, t('metricReviewRevision')+' '+review.revision
  ].join(' · ');
  $('metric-review-current').textContent=active ? t('metricReviewCurrent')+' · v'+review.current : t('metricReviewFirst');
  $('metric-review-next').textContent=t(historical ? 'metricReviewTarget' : 'metricReviewDraft')+' · v'+review.next;
  const body=$('metric-review-rows'), notes=$('metric-review-notes');
  body.replaceChildren();
  notes.replaceChildren();
  let changed=false;
  const join=d=>d.join ? [d.schema,d.table,d.join.fact_column].join('.')+' = '+columnPath(d.join.lookup_key).join('.') : '';
  const rows=[
    ['metricName',d=>d.name], ['description',d=>d.description || ''],
    ['metricTable',d=>[d.schema,d.table].join('.')], ['metricAggregate',d=>t(aggregateNames[d.aggregate])],
    ['metricColumn',d=>d.column || ''], ['metricReviewGroup',d=>columnPath(d.dimension)?.join('.') || ''],
    ['metricReviewJoin',join], ['metricReviewQuestions',d=>d.verified_questions || []]
  ];
  for (const [label,format] of rows) {
    const before=active ? format(active) : undefined, after=format(target);
    const row=node('tr'), header=node('th',t(label));
    header.scope='row';
    if (key(before)!==key(after) && (active || (Array.isArray(after) ? after.length : after))) {
      changed=true;
      row.className='metric-review-change';
      header.append(node('small',t('metricReviewChanged')));
    }
    row.append(header);
    for (const value of [before,after]) {
      const cell=node('td');
      if (Array.isArray(value) && value.length) {
        const list=node('ol');
        for (const question of value) list.append(node('li',question));
        cell.append(list);
      } else cell.textContent=Array.isArray(value) || !value ? '—' : value;
      row.append(cell);
    }
    body.append(row);
  }
  if (!changed) notes.append(node('p',t('metricReviewSame')));
  for (const [label,questions] of [['metricReviewAdded',review.added],['metricReviewRemoved',review.removed]]) {
    for (const question of questions) notes.append(node('p',t(label)+' · '+question));
  }
  if (target.join || active?.join) notes.append(node('p',t('metricReviewJoinWarning')));
  if (historical && review.draft) notes.append(node('p',t('metricReviewKeep')));
}
