part of 'review_desk.dart';

class ReviewCheck {
  final String requester, agent, source, table, purpose, _proof, id;
  final int _issued, end, done, total;
  ReviewCheck._(
    this.requester,
    this.agent,
    this.source,
    this.table,
    this.purpose,
    this._proof,
    this.id,
    this._issued,
    this.end,
    this.done,
    this.total,
  );
}

extension ReviewActions on ReviewSession {
  Future<Json> _vote(Json input) async {
    if (!active || !canDecide || !canReview)
      throw const Problem('请先在网关配置双重认证和审批权限。');
    final r = await _request('mobile/review', body: input);
    if (r['id'] != input['id']) throw const Problem('审批回执不匹配。');
    return r;
  }

  Future<ReviewCheck> inspectReview(Review row) async {
    final r = await _vote({'id': row.id, 'action': 'inspect'});
    if (row.total != (row.high ? 2 : 1) ||
        r['risk'] != (row.high ? 'high' : 'standard') ||
        r['ticket'] != row.ticket ||
        r['done'] != row.done ||
        r['total'] != row.total ||
        ![
          'agent',
          'source',
          'table',
          'requester',
        ].every((k) => r[k] is String && _ref.hasMatch(r[k])) ||
        r['issued'] is! int ||
        r['expires'] is! int ||
        r['expires'] <= r['issued'] ||
        r['receipt'] is! String ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(r['receipt']))
      throw const Problem('任务已变化，请刷新。');
    return ReviewCheck._(
      r['requester'],
      r['agent'],
      r['source'],
      r['table'],
      _reasons[r['purpose']] ?? '请核对原工单',
      r['receipt'],
      row.id,
      r['issued'],
      r['expires'],
      row.done,
      row.total,
    );
  }

  Future<String> decideReview(ReviewCheck c, bool allow, String code) async {
    if (!RegExp(r'^[0-9]{6}$').hasMatch(code))
      throw const Problem('请使用新的六位网关动态验证码。');
    final r = await _vote({
      'id': c.id,
      'action': allow ? 'approve' : 'reject',
      'receipt': c._proof,
      'issued': c._issued,
      'code': code,
    });
    if (r['total'] != c.total ||
        r['status'] !=
            (allow
                ? (c.done + 1 == c.total ? 'approved' : 'pending')
                : 'rejected') ||
        (allow && r['done'] != c.done + 1))
      throw const Problem('请重新核实状态。');
    return _reviewText(r);
  }

  Future<String> readDecision(String id) async =>
      _reviewText(await _vote({'id': id, 'action': 'status'}));
  String _reviewText(Json x) {
    if (x['status'] == 'pending' && x['total'] == 2 && x['done'] == 1)
      return '首审已记录，待另一名审核人复核';
    const states = {
      'pending': '待审核',
      'approved': '审核通过，待签发',
      'rejected': '申请已驳回',
      'expired': '申请已过期',
      'policy_changed': '策略已变更',
      'issued': '已签发，请在网关确认当前授权',
      'revoked': '授权已撤销',
    };
    final state = states[x['status']];
    if (state == null) throw const Problem('状态未确认。');
    return state;
  }
}

class _ReviewAction extends StatefulWidget {
  final ReviewSession session;
  final Review row;
  const _ReviewAction({
    required super.key,
    required this.session,
    required this.row,
  });
  @override
  State<_ReviewAction> createState() => _ReviewActionState();
}

class _ReviewActionState extends State<_ReviewAction> {
  final code = TextEditingController();
  ReviewCheck? check;
  bool? approval;
  String note = '';
  bool active = false, submitted = false;
  @override
  void dispose() {
    code.dispose();
    super.dispose();
  }

  Future<void> run(String action) async {
    if (active) return;
    final c = check, s = widget.session;
    final otp = code.text.trim();
    setState(() {
      active = true;
      note = '';
      code.clear();
      check = null;
    });
    try {
      if (action == 'inspect') {
        final detail = await s.inspectReview(widget.row);
        if (mounted && s.active) check = detail;
      } else if (action == 'status') {
        note = await s.readDecision(widget.row.id);
      } else {
        submitted = true;
        note = await s.decideReview(c!, approval!, otp);
      }
    } catch (_) {
      note = submitted
          ? '处理结果未确认，请先查询回执或到网页核实，勿重复提交。'
          : '手机无法处理此申请，请刷新或转到网关网页核实。';
    } finally {
      if (mounted)
        setState(() {
          active = false;
          approval = null;
        });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = check;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (!submitted && c == null)
          OutlinedButton(
            onPressed: active ? null : () => run('inspect'),
            child: const Text('核对申请'),
          ),
        if (c != null) ...[
          const Divider(),
          Text('申请人 ${c.requester} · ${c.purpose}'),
          Text('Agent ${c.agent} · 数据源 ${c.source}'),
          Text('表 ${c.table} · 仅一次存在性核查'),
          if (c.total == 2)
            Text(c.done == 0 ? '高风险 · 首审后仍需第二位审核人' : '高风险 · 复核时将再次核对首审资格'),
          Text('截止 ${DateTime.fromMillisecondsSinceEpoch(c.end * 1000)}'),
          if (approval == null)
            Wrap(
              spacing: 8,
              children: [
                OutlinedButton(
                  onPressed: () => setState(() => approval = false),
                  child: const Text('驳回'),
                ),
                FilledButton(
                  onPressed: () => setState(() => approval = true),
                  child: const Text('同意'),
                ),
              ],
            )
          else ...[
            Text(approval! ? '确认同意？通过后仍需网关签发。' : '确认驳回这笔申请？'),
            TextField(
              controller: code,
              obscureText: true,
              autocorrect: false,
              enableSuggestions: false,
              keyboardType: TextInputType.number,
              maxLength: 6,
              decoration: const InputDecoration(labelText: '新的网关动态验证码'),
            ),
            FilledButton(
              onPressed: () => run('decide'),
              child: Text(approval! ? '确认同意' : '确认驳回'),
            ),
            TextButton(
              onPressed: () => setState(() {
                approval = null;
                code.clear();
              }),
              child: const Text('取消'),
            ),
          ],
        ],
        if (active) const LinearProgressIndicator(),
        if (note.isNotEmpty) Text(note),
        if (submitted)
          OutlinedButton(
            onPressed: active ? null : () => run('status'),
            child: const Text('查询审批回执'),
          ),
      ],
    );
  }
}
