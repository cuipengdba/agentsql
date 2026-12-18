part of 'review_desk.dart';

const _reasons = {'check': '排障核查', 'reconcile': '数据对账', 'audit': '审计抽查'};
final _ref = RegExp(r'^[a-zA-Z0-9_.-]{1,128}$');

class PresenceOption {
  final String id, agent, source, table;
  PresenceOption._(this.id, this.agent, this.source, this.table);
  bool matches(Json item) =>
      item['agent'] == agent &&
      item['source'] == source &&
      item['table'] == table;
}

class PresencePreview {
  final Json _input;
  final DateTime expires;
  final String risk;
  final int approvers;
  PresencePreview._(this._input, this.expires, this.risk, this.approvers);
}

extension PresenceRequests on ReviewSession {
  void _requireRequester() {
    if (!active || !canRequest) throw const Problem('请重新确认网关和申请权限。');
  }

  Future<List<PresenceOption>> presenceOptions() async {
    _requireRequester();
    final items = (await _request('mobile/tasks'))['items'];
    final seen = <String>{};
    if (items is! List || items.length > 32) throw const Problem('任务模板列表异常。');
    return [
      for (final row in items)
        if (row is Json &&
            [
              'template',
              'agent',
              'source',
              'table',
            ].every((k) => row[k] is String && _ref.hasMatch(row[k])) &&
            seen.add(row['template']))
          PresenceOption._(
            row['template'],
            row['agent'],
            row['source'],
            row['table'],
          )
        else
          throw const Problem('模板标识异常。'),
    ];
  }

  Future<PresencePreview> previewPresence(
    PresenceOption t,
    String ticket,
    String purpose,
    int minutes,
  ) async {
    _requireRequester();
    if (!RegExp(r'^[A-Z][A-Z0-9_]{1,29}-[1-9][0-9]{0,11}$').hasMatch(ticket) ||
        !_reasons.containsKey(purpose) ||
        ![5, 15, 30].contains(minutes))
      throw const Problem('请填写工单号，例如 OPS-101。');
    final fields = {
      'template': t.id,
      'ticket': ticket,
      'purpose': purpose,
      'minutes': minutes,
    };
    final r = await _request('mobile/tasks/preview', body: fields);
    final x = r['input'], end = r['expires'];
    if (x is! Json ||
        x.length != 6 ||
        !fields.keys.every((k) => x[k] == fields[k]) ||
        x['issued'] is! int ||
        x['proof'] is! String ||
        !RegExp(r'^[0-9a-f]{64}$').hasMatch(x['proof']) ||
        !t.matches(r) ||
        end is! int ||
        end != x['issued'] + 60 * minutes ||
        r['max_uses'] != 1 ||
        !['standard', 'high'].contains(r['risk']) ||
        r['approvals'] is! int ||
        ![1, 2].contains(r['approvals']))
      throw const Problem('预览内容已变化，请重新选择。');
    return PresencePreview._(
      Map.unmodifiable(x),
      DateTime.fromMillisecondsSinceEpoch(end * 1000),
      r['risk'],
      r['approvals'],
    );
  }

  Future<String> submitPresence(PresencePreview offer) async {
    _requireRequester();
    final r = await _request('mobile/tasks/submit', body: offer._input);
    if (r['id'] is! String ||
        !_ref.hasMatch(r['id']) ||
        r['status'] != 'pending' ||
        r['ticket'] != offer._input['ticket'])
      throw const Problem('请按工单核实申请状态。');
    return r['id'];
  }
}

class _PresenceTasks extends StatefulWidget {
  final ReviewSession session;
  const _PresenceTasks({super.key, required this.session});
  @override
  State<_PresenceTasks> createState() => _PresenceTasksState();
}

class _PresenceTasksState extends State<_PresenceTasks> {
  final ticket = TextEditingController();
  List<PresenceOption>? options;
  PresenceOption? item;
  int minutes = 5;
  String reason = 'check', message = '';
  bool busy = false;
  PresencePreview? preview;
  Timer? timer;
  @override
  void dispose() {
    timer?.cancel();
    ticket.dispose();
    super.dispose();
  }

  void clear() {
    preview = null;
    timer?.cancel();
    message = '';
  }

  Future<void> run(String step) async {
    if (busy) return;
    final s = widget.session, offer = preview;
    setState(() {
      busy = true;
      clear();
    });
    try {
      if (step == 'list') {
        item = null;
        options = null;
        final list = await s.presenceOptions();
        if (!mounted || !s.active) return;
        options = list;
        if (list.isEmpty) message = '暂无分配给你的有效模板。';
      } else if (step == 'preview') {
        final p = await s.previewPresence(
          item!,
          ticket.text.trim(),
          reason,
          minutes,
        );
        if (!mounted || !s.active) return;
        preview = p;
        timer = Timer(const Duration(seconds: 55), () {
          if (mounted)
            setState(() {
              clear();
              message = '预览已过期，请重新核对。';
            });
        });
      } else {
        final id = await s.submitPresence(offer!);
        if (!mounted || !s.active) return;
        message = '申请 $id 已提交，等待审核。尚未授权。';
        ticket.clear();
        item = null;
        options = null;
      }
    } catch (e) {
      if (!mounted) return;
      if (step == 'submit') {
        message = '结果未确认，请先在网关按工单核实，避免重复申请。';
        options = null;
        item = null;
      } else
        message = e is Problem ? e.message : '读取失败，请检查网关。';
    } finally {
      if (mounted)
        setState(() {
          busy = false;
        });
    }
  }

  @override
  Widget build(BuildContext context) {
    final p = preview, t = item;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('申请临时任务', style: Theme.of(context).textTheme.titleMedium),
            const Text('仅核查是否有可见记录，不显示行数或字段值。审批后仍需由网关签发。'),
            if (p == null) ...[
              OutlinedButton(
                onPressed: busy ? null : () => run('list'),
                child: const Text('读取获准模板'),
              ),
              for (final option in options ?? <PresenceOption>[])
                ListTile(
                  selected: option == item,
                  enabled: !busy,
                  title: Text('${option.id} · ${option.table}'),
                  subtitle: Text(
                    'Agent ${option.agent} · 数据源 ${option.source}',
                  ),
                  onTap: () => setState(() {
                    clear();
                    item = option;
                  }),
                  trailing: option == item
                      ? const Icon(Icons.check_circle)
                      : null,
                ),
              if (t != null) ...[
                TextField(
                  enabled: !busy,
                  controller: ticket,
                  autocorrect: false,
                  maxLength: 43,
                  decoration: const InputDecoration(
                    labelText: '工单号',
                    hintText: 'OPS-101',
                  ),
                ),
                const Text('申请用途'),
                Wrap(
                  spacing: 8,
                  children: [
                    for (final k in _reasons.keys)
                      ChoiceChip(
                        label: Text(_reasons[k]!),
                        selected: reason == k,
                        onSelected: busy
                            ? null
                            : (_) => setState(() => reason = k),
                      ),
                  ],
                ),
                const Text('有效期（含审批用时）'),
                Wrap(
                  spacing: 8,
                  children: [
                    for (final n in [5, 15, 30])
                      ChoiceChip(
                        label: Text('$n 分钟'),
                        selected: minutes == n,
                        onSelected: busy
                            ? null
                            : (_) => setState(() => minutes = n),
                      ),
                  ],
                ),
                FilledButton(
                  onPressed: busy ? null : () => run('preview'),
                  child: const Text('预览申请范围'),
                ),
              ],
            ] else if (t != null) ...[
              Text('Agent ${t.agent} · 数据源 ${t.source}'),
              Text('对象 ${t.table} · 仅检查一次是否有记录'),
              Text('${_reasons[reason]} · ${ticket.text.trim()}'),
              Text('${p.risk == "high" ? "高" : "普通"}风险 · 需 ${p.approvers} 人审批'),
              Text('截止 ${p.expires}（本机时间）'),
              FilledButton(
                onPressed: busy ? null : () => run('submit'),
                child: const Text('确认提交申请'),
              ),
              TextButton(
                onPressed: busy ? null : () => setState(clear),
                child: const Text('返回修改'),
              ),
            ],
            if (busy) const LinearProgressIndicator(),
            if (message.isNotEmpty) Text(message),
          ],
        ),
      ),
    );
  }
}
