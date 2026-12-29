// The server executes the selected metric definition. Extra wording does not change that SQL.
export function addMetricIntentLabels(copy) {
  Object.assign(copy['zh-CN'], {
    metricIntentTitle: '确认本次计算口径',
    metricIntentWarning: '问题与已验证问题不完全一致。将按已发布定义和明确选择的日期计算，问题文字中的其他条件不会生效。',
    metricIntentQuestion: '你的问题',
    metricIntentMetric: '固定指标',
    metricIntentCancel: '取消',
    metricIntentEdit: '改为自由提问',
    metricIntentUse: '按固定指标计算',
    metricIntentEditing: '已保留原问题。请核对后重新发送，系统将按问题生成 SQL。',
    metricIntentChanged: '问题、会话或指标已变化。请核对后重新发送。'
  });
  Object.assign(copy.en, {
    metricIntentTitle: 'Choose how to calculate this answer',
    metricIntentWarning: 'This wording does not match a verified question. Only the published definition and explicitly selected dates apply. Extra conditions in the text do not apply.',
    metricIntentQuestion: 'Your question',
    metricIntentMetric: 'Fixed metric',
    metricIntentCancel: 'Cancel',
    metricIntentEdit: 'Edit as a free-form question',
    metricIntentUse: 'Use the fixed metric',
    metricIntentEditing: 'Your question is preserved. Review it and send again to generate SQL from your wording.',
    metricIntentChanged: 'Your question, conversation or metric changed. Review your selection and send again.'
  });
}

export function setupMetricIntent({get: $, t, status, readContext, showMetricQuestions}) {
  const dialog = $('metric-intent-dialog');
  const picker = $('question-metric');
  const input = $('question');
  let pending = null;
  let inputEpoch = 0, clarify, calendar;

  function close() {
    pending = null;
    if (dialog.open) dialog.close();
    $('metric-intent-question').textContent = '';
    $('metric-intent-metric').textContent = '';
  }

  function invalidate() {
    inputEpoch++;
    clarify?.clear();
    if (pending) close();
  }

  function snapshot() {
    const context = readContext();
    const source = $('datasource').value;
    const option = picker.selectedOptions[0];
    const id = option?.value;
    const item = id ? context.availableMetrics.get(id) : null;
    if (id && (!item || $('question-metric-box').hidden || context.metricSource !== source ||
        String(item.id) !== id || !/^[1-9][0-9]{0,18}$/.test(id) ||
        !Number.isSafeInteger(item.version) || item.version < 1 || option.dataset.version !== String(item.version) ||
        typeof item.name !== 'string' || !item.name.trim())) return null;
    const range=item?calendar?.read():undefined;
    if(range===null)return null;
    return {
      ...context, inputEpoch, source, workspace: $('account-workspace').value,
      draft: input.value, question: input.value.trim(), item, option, metricName: item?.name,
      metric: item ? {id, version: item.version, ...(range?{window:range}:{})} : null
    };
  }

  function sameInput(review) {
    const now = snapshot();
    return now && !input.hidden && !$('workspace').hidden && !$('composer-wrap').hidden &&
      now.inputEpoch === review.inputEpoch && now.draft === review.draft &&
      now.workspace === review.workspace && now.source === review.source && now.token === review.token &&
      (!review.metric ? !now.metric : now.metricEpoch === review.metricEpoch && now.availableMetrics === review.availableMetrics &&
      now.item === review.item && now.metricName === review.metricName && now.option === review.option &&
      now.metric?.id === review.metric.id && now.metric?.version === review.metric.version && JSON.stringify(now.metric?.window)===JSON.stringify(review.metric.window));
  }

  function submit(send) {
    if (pending || dialog.open || !input.value.trim()) return;
    const review = snapshot();
    if (!review) return status(t('metricIntentChanged'), true);
    if (review.controller || !review.token || !review.source || !sameInput(review)) return;
    const execute = (question=review.question) => send({source: review.source, question,
      draft: review.draft, metric: review.metric}, () => sameInput(review));
    if (!review.metric && clarify) return clarify.check(review, () => {
      const now = readContext();
      return !now.controller && now.conversationEpoch === review.conversationEpoch && now.current === review.current && sameInput(review);
    }, execute);
    // Exact, case-sensitive matches only. Never infer that an extra condition was understood.
    if (!review.metric || (Array.isArray(review.item.verified_questions) &&
        review.item.verified_questions.some(question => question === review.question))) return execute();

    $('metric-intent-metric').textContent = review.item.name + ' · v' + review.metric.version + (review.metric.window?' · '+review.metric.window.column+' ['+review.metric.window.start+', '+review.metric.window.end+')':'');
    $('metric-intent-question').textContent = review.question;
    pending = {review, execute};
    try {
      dialog.showModal();
      $('metric-intent-cancel').focus();
    } catch {
      close();
      status(t('metricIntentChanged'), true);
    }
  }

  function resolve(choice) {
    if (!pending || !dialog.open) return;
    const {review, execute} = pending;
    close();
    if (choice === 'cancel') return;
    const context = readContext();
    if (context.controller || context.current !== review.current ||
        context.conversationEpoch !== review.conversationEpoch || !sameInput(review)) {
      if (context.token === review.token) status(t('metricIntentChanged'), true);
      return;
    }
    if (choice === 'metric') return execute();
    if (choice === 'edit') {
      picker.value = '';
      invalidate();
      showMetricQuestions();
      status(t('metricIntentEditing'));
      input.focus();
    }
  }

  $('metric-intent-cancel').onclick = () => resolve('cancel');
  $('metric-intent-edit').onclick = () => resolve('edit');
  $('metric-intent-use').onclick = () => resolve('metric');
  dialog.oncancel = event => { event.preventDefault(); resolve('cancel'); };
  // A delayed close event for the previous review must not dismiss a new review.
  dialog.onclose = () => { if (!dialog.open && pending) close(); };
  input.addEventListener('input', invalidate);
  picker.addEventListener('change', invalidate);
  $('datasource').addEventListener('change', invalidate);
  return {submit, invalidate, setReview(handler,dates){clarify=handler;calendar=dates;},draw(item,preset){calendar?.draw(item,preset);}};
}
