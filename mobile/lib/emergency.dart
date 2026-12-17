part of 'review_desk.dart';

extension EmergencyAccess on ReviewSession {
  Future<Json> grantStatus(
    String id, {
    Json? confirmation,
    String? code,
  }) async {
    if (!canRevoke ||
        !active ||
        !RegExp(r'^[a-zA-Z0-9_.:-]{1,128}$').hasMatch(id))
      throw const Problem('请核对网关权限与临时授权 ID。');
    if (confirmation != null &&
        (confirmation['id'] != id ||
            confirmation['revoked'] != false ||
            confirmation['issued'] is! int ||
            confirmation['receipt'] is! String ||
            !RegExp(r'^\d{6}$').hasMatch(code ?? '')))
      throw const Problem('请重新查看授权并输入六位动态验证码。');
    final g = await _request(
      'mobile/grants',
      body: {
        'id': id,
        'action': confirmation == null ? 'inspect' : 'revoke',
        if (confirmation != null) ...{
          'issued': confirmation['issued'],
          'receipt': confirmation['receipt'],
          'code': code,
        },
      },
    );
    if (g['id'] != id ||
        g['revoked'] is! bool ||
        (confirmation != null && g['revoked'] != true) ||
        [
          'agent',
          'source',
          'issuer',
        ].any((k) => g[k] is! String || g[k].isEmpty) ||
        (g['max'] != null && g['max'] is! int) ||
        ['expires', 'used'].any((k) => g[k] is! int))
      throw const Problem('授权状态未确认，请重新查询。');
    return g;
  }
}

class _Emergency extends StatefulWidget {
  const _Emergency({super.key, required this.session});
  final ReviewSession session;
  @override
  State<_Emergency> createState() => _EmergencyState();
}

class _EmergencyState extends State<_Emergency> {
  final id = TextEditingController(), factor = TextEditingController();
  Timer? expiry;
  Json? grant;
  bool busy = false;
  String error = '';
  void clear() {
    expiry?.cancel();
    factor.clear();
    grant = null;
    error = '';
  }

  @override
  void dispose() {
    expiry?.cancel();
    factor.dispose();
    id.dispose();
    super.dispose();
  }

  Future<void> run({bool revoke = false}) async {
    if (busy || revoke && grant == null) return;
    final confirmation = revoke ? grant : null;
    final code = factor.text;
    setState(() {
      clear();
      busy = true;
    });
    try {
      final g = await widget.session.grantStatus(
        id.text.trim(),
        confirmation: confirmation,
        code: code,
      );
      if (!mounted) return;
      grant = g;
      expiry = Timer(const Duration(seconds: 60), () {
        if (mounted) setState(clear);
      });
    } catch (e) {
      error = revoke
          ? '撤销结果未确认，请先重新查询该 ID 并核对审计，勿重复提交。'
          : '查询失败，请核对 ID、权限与网关会话。';
    } finally {
      if (mounted)
        setState(() {
          busy = false;
        });
    }
  }

  @override
  Widget build(BuildContext context) {
    final g = grant;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('紧急撤销临时授权', style: Theme.of(context).textTheme.titleMedium),
            TextField(
              controller: id,
              enabled: !busy,
              onChanged: (_) => setState(clear),
              decoration: const InputDecoration(labelText: '临时授权 ID'),
            ),
            OutlinedButton(
              onPressed: busy ? null : () => run(),
              child: const Text('查询授权和剩余途径'),
            ),
            if (busy) const LinearProgressIndicator(),
            if (error.isNotEmpty) Text(error),
            if (g != null) ...[
              Text('授权 ${g["id"]} · ${g["revoked"] ? '已撤销' : '未撤销'}'),
              Text(
                'Agent ${g["agent"]}\n数据源 ${g["source"]}\n签发人 ${g["issuer"]}',
              ),
              Text(
                '已用 ${g["used"]} / ${g["max"] ?? "未设次数上限"} 次 · 到期 ${DateTime.fromMillisecondsSinceEpoch(g["expires"] * 1000)}',
              ),
              Text(
                g['other_candidates'] is int && g['policy_count'] is int
                    ? '其他候选授权 ${g["other_candidates"]} 个，相关策略 ${g["policy_count"]} 条。'
                    : '未能核对其他访问途径。',
              ),
              const Text('仅撤销此项。其他临时授权和策略仍可能允许访问。'),
              if (g['revoked'])
                Text(
                  g['audit_id'] == null
                      ? '请在网关审计中核实撤销记录。'
                      : '撤销审计 #${g["audit_id"]}',
                )
              else ...[
                TextField(
                  controller: factor,
                  obscureText: true,
                  enabled: !busy,
                  enableSuggestions: false,
                  autocorrect: false,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(labelText: '本次网关动态验证码'),
                ),
                FilledButton(
                  onPressed: busy ? null : () => run(revoke: true),
                  child: const Text('确认仅撤销此授权'),
                ),
              ],
            ],
          ],
        ),
      ),
    );
  }
}
