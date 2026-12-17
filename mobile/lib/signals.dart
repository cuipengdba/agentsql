part of 'review_desk.dart';

extension SecuritySignals on ReviewSession {
  Future<Json> events(String agent, String source) async {
    if (!canRevoke ||
        !active ||
        ![
          agent,
          source,
        ].every((s) => RegExp(r'^[a-zA-Z0-9_.-]{1,128}$').hasMatch(s)))
      throw const Problem('请核对 Agent 和数据源 ID。');
    final row = await _request(
      'mobile/events',
      body: {'agent': agent, 'source': source},
    );
    const invalid = Problem('未获得完整事件。');
    if (row['agent'] != agent ||
        row['source'] != source ||
        row['grants'] is! List ||
        row['grants'].length > 30 ||
        row['events'] is! int ||
        row['denials'] is! int ||
        row['at'] is! int ||
        row['high_denials'] != (row['denials'] >= 3) ||
        row['high_volume'] != (row['events'] >= 100))
      throw invalid;
    for (final v in row['grants']) {
      if (v is! Json ||
          v['id'] is! String ||
          v['expires'] is! int ||
          v['expired'] is! bool)
        throw invalid;
    }
    return row;
  }
}

class _Signals extends StatefulWidget {
  const _Signals({
    required super.key,
    required this.session,
    required this.jump,
  });
  final ReviewSession session;
  final ValueChanged<String> jump;
  @override
  State<_Signals> createState() => _SignalsState();
}

class _SignalsState extends State<_Signals> {
  final agent = TextEditingController(), source = TextEditingController();
  Json? result;
  bool busy = false;
  String status = '';
  Timer? timeout;
  void reset(String _) {
    timeout?.cancel();
    setState(() {
      result = null;
      status = '';
    });
  }

  @override
  void dispose() {
    timeout?.cancel();
    agent.dispose();
    source.dispose();
    super.dispose();
  }

  Future<void> refresh() async {
    if (busy) return;
    reset('');
    setState(() => busy = true);
    try {
      final response = await widget.session.events(
        agent.text.trim(),
        source.text.trim(),
      );
      if (!mounted) return;
      result = response;
      timeout = Timer(const Duration(seconds: 60), () {
        if (mounted) reset('');
      });
    } catch (_) {
      status = '无法核实事件，请检查账号权限和查询范围。';
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final r = result;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Agent 安全事件', style: Theme.of(context).textTheme.titleMedium),
            const Text('按需核对近 15 分钟的网关审计事件和前后一小时到期的临时授权。无外部推送。'),
            TextField(
              controller: agent,
              enabled: !busy,
              onChanged: reset,
              decoration: const InputDecoration(labelText: 'Agent ID'),
            ),
            TextField(
              controller: source,
              enabled: !busy,
              onChanged: reset,
              decoration: const InputDecoration(labelText: '数据源 ID'),
            ),
            OutlinedButton(
              onPressed: busy ? null : refresh,
              child: const Text('核对当前事件'),
            ),
            if (busy) const LinearProgressIndicator(),
            if (status.isNotEmpty) Text(status),
            if (r != null) ...[
              Text('截至 ${DateTime.fromMillisecondsSinceEpoch(r["at"] * 1000)}'),
              Text(
                '${r["high_denials"] ? "频繁拒绝" : "拒绝"} · ${r["denials"]} 次 ${r["last_denial"] == null ? "" : " · 最近 #${r["last_denial"]}"}',
              ),
              Text(
                '${r["high_volume"] ? "调用量偏高" : "审计事件"} · ${r["events"]} 条 ${r["last_event"] == null ? "" : " · 最近 #${r["last_event"]}"}',
              ),
              for (final g in r['grants'])
                TextButton(
                  onPressed: () => widget.jump(g['id']),
                  child: Text(
                    '${g["expired"] ? "已到期" : "即将到期"} · ${g["id"]} · ${DateTime.fromMillisecondsSinceEpoch(g["expires"] * 1000)} · 查看授权',
                  ),
                ),
              if (r['more'] == true) const Text('仅显示前 30 项，更多请前往网关控制台。'),
            ],
          ],
        ),
      ),
    );
  }
}
