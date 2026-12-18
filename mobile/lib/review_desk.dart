import 'dart:async';

import 'package:material_ui/material_ui.dart';

import 'workspace.dart';
part 'presence_tasks.dart';
part 'review_action.dart';
part 'emergency.dart';
part 'signals.dart';

// No shared workspace, Q&A credentials or persisted admin refresh tokens.
class ReviewSession {
  ReviewSession(String address, {this.exchange = sendGateway})
    : base = enterpriseAddress(address);
  final Uri base;
  final Exchange exchange;
  String? _token, _challenge;
  bool _ready = false, _closed = false;
  bool get needsMfa => _challenge != null;
  bool get active => _token != null && !_closed;
  bool signals = false;
  bool canDecide = false, canRevoke = false;
  bool canReview = false, _offersTasks = false, canRequest = false;

  Future<Json> _request(String path, {Json? body, bool public = false}) async {
    if (_closed || (!public && !active))
      throw const Problem('请重新登录网关。', expired: true);
    final r = await exchange(
      base.resolve('api/v1/$path'),
      public ? null : _token,
      body,
    );
    final data = r['data'];
    if (_closed) {
      if (public && data is Json && data['token'] is String)
        unawaited(_logout(data['token'] as String));
      throw const Problem('网关会话已关闭。', expired: true);
    }
    if (r['code'] != 0 || data is! Json)
      throw const Problem('网关未返回有效回执，请核对状态。');
    return data;
  }

  Future<void> inspect() async {
    final info = await _request('auth/config', public: true);
    if (info['mobile_gateway'] != true)
      throw const Problem('请确认企业网关地址和版本。演示环境不支持登录。');
    _offersTasks = info['mobile_tasks'] == true;
    canDecide = info['mobile_decide'] == true;
    canRevoke = info['mobile_revoke'] == true;
    signals = info['mobile_events'] == true;
    _ready = true;
  }

  Future<void> login(String member, String password, String tenant) async {
    if (!_ready ||
        needsMfa ||
        active ||
        member.trim().isEmpty ||
        password.isEmpty)
      throw const Problem('请先确认网关和账号。');
    final data = await _request(
      'auth/login',
      public: true,
      body: {
        'username': member.trim(),
        'password': password,
        if (tenant.trim().isNotEmpty) 'tenant_id': tenant.trim(),
      },
    );
    if (data['mfa_required'] == true) {
      final challenge = data['challenge_token'];
      if (challenge is! String ||
          !RegExp(r'^[A-Za-z0-9_-]{43}$').hasMatch(challenge))
        throw const Problem('网关验证已失效。', expired: true);
      _challenge = challenge;
      return;
    }
    await _accept(data);
  }

  Future<void> verify(String code) async {
    final challenge = _challenge;
    if (challenge == null || !RegExp(r'^[0-9]{6}$').hasMatch(code))
      throw const Problem('请输入本次网关动态验证码。');
    _challenge = null;
    await _accept(
      await _request(
        'auth/mfa/verify',
        public: true,
        body: {'challenge_token': challenge, 'code': code},
      ),
    );
  }

  Future<void> _accept(Json data) async {
    final token = data['token'];
    if (token is! String ||
        token.isEmpty ||
        token.length > 16384 ||
        token.contains(RegExp(r'\s')))
      throw const Problem('网关未返回可用会话。', expired: true);
    _token = token;
    try {
      final who = await _request('auth/me');
      final perms = who['permissions'];
      canRevoke =
          canRevoke &&
          perms is List &&
          perms.contains('audit.view') &&
          perms.contains('strategy.manage') &&
          perms.contains('query.execute');
      canRequest =
          _offersTasks && perms is List && perms.contains("query.execute");
      canReview =
          perms is List &&
          perms.contains('strategy.manage') &&
          perms.contains('query.execute');
    } catch (_) {
      close();
      rethrow;
    }
  }

  Future<ReviewList> inbox() async {
    if (!canReview || !active) throw const Problem('请先确认网关权限。', expired: true);
    final reply = await _request('mobile/review-inbox');
    final rows = reply['items'];
    if (rows is! List || rows.length > 100 || reply['more'] is! bool)
      throw const Problem('待办列表不完整。');
    final unique = <String>{};
    final result = <Review>[];
    for (final item in rows) {
      if (item is! Json) throw const Problem('网关待办格式错误。');
      final id = item['id'],
          ticket = item['ticket_reference'],
          risk = item['risk_level'],
          seconds = item['remaining_seconds'],
          total = item['required_approvals'],
          done = item['completed_approvals'];
      if (id is! String ||
          !RegExp(r'^[a-zA-Z0-9_-]{1,128}$').hasMatch(id) ||
          !unique.add(id) ||
          ticket is! String ||
          ticket.length > 256 ||
          ticket.contains(RegExp(r'[\x00-\x1f\u202a-\u202e\u2066-\u2069]')) ||
          !['standard', 'high'].contains(risk) ||
          seconds is! int ||
          seconds <= 0 ||
          total is! int ||
          done is! int ||
          done < 0 ||
          done >= total ||
          total > 2)
        throw const Problem('待办状态异常，请在网页核对。');
      result.add(Review(id, ticket, risk == 'high', seconds, total, done));
    }
    return ReviewList(result, reply['more'] as bool);
  }

  void close() {
    _closed = true;
    final old = _token;
    _challenge = null;
    _token = null;
    canReview = false;
    canDecide = false;
    canRevoke = false;
    canRequest = false;
    if (old != null) unawaited(_logout(old));
  }

  Future<void> _logout(String old) async {
    try {
      await exchange(base.resolve('api/v1/auth/logout'), old, {});
    } catch (_) {
      /* Local access has already been cleared. */
    }
  }
}

class Review {
  const Review(
    this.id,
    this.ticket,
    this.high,
    this.seconds,
    this.total,
    this.done,
  );
  final String id, ticket;
  final bool high;
  final int seconds, total, done;
}

class ReviewList {
  const ReviewList(this.rows, this.more);
  final List<Review> rows;
  final bool more;
}

class ReviewDesk extends StatefulWidget {
  const ReviewDesk({super.key, this.exchange = sendGateway, this.fixed});
  final String? fixed;
  final Exchange exchange;
  @override
  State<ReviewDesk> createState() => _ReviewDeskState();
}

class _ReviewDeskState extends State<ReviewDesk> with WidgetsBindingObserver {
  final revokeKey = GlobalKey<_EmergencyState>();
  final address = TextEditingController(),
      user = TextEditingController(),
      secret = TextEditingController(),
      tenant = TextEditingController();
  ReviewSession? session;
  ReviewList? list;
  bool busy = false;
  String error = '';
  Timer? expire;
  int epoch = 0;
  @override
  void initState() {
    super.initState();
    address.text = widget.fixed ?? "";
    WidgetsBinding.instance.addObserver(this);
  }

  void forget() {
    epoch++;
    expire?.cancel();
    session?.close();
    session = null;
    list = null;
    busy = false;
    user.clear();
    secret.clear();
    tenant.clear();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    forget();
    for (final c in [address, user, secret, tenant]) {
      c.dispose();
    }
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state != AppLifecycleState.resumed && mounted) {
      setState(() {
        forget();
        error = '已清空本机网关会话，请重新登录。';
      });
    }
  }

  Future<void> run(Future<void> Function() action) async {
    if (busy) return;
    final seq = ++epoch;
    expire?.cancel();
    setState(() {
      busy = true;
      error = '';
      list = null;
    });
    try {
      await action();
    } catch (e) {
      if (!mounted || seq != epoch) return;
      final message = e is Problem ? e.message : '未完成操作，请核对网关和网络。';
      if (e is Problem && e.expired ||
          session?.active != true && session?.needsMfa != true) {
        forget();
      }
      error = message;
    } finally {
      if (mounted && (seq == epoch || !busy))
        setState(() {
          busy = false;
        });
    }
  }

  Future<void> refresh(ReviewSession s) async {
    if (!s.canReview) return;
    final age = Stopwatch()..start();
    final values = await s.inbox();
    if (!mounted || session != s) return;
    var timeout = 60;
    for (final item in values.rows) {
      if (item.seconds < timeout) timeout = item.seconds;
    }
    if (timeout <= age.elapsed.inSeconds) throw const Problem('待办即将过期，请刷新。');
    list = values;
    expire = Timer(Duration(seconds: timeout) - age.elapsed, () {
      if (mounted && session == s)
        setState(() {
          list = null;
          error = '列表已过期，请重新读取。';
        });
    });
  }

  @override
  Widget build(BuildContext context) {
    final current = session;
    final title = Theme.of(context).textTheme.titleLarge;
    return Scaffold(
      appBar: AppBar(title: const Text('网关工作台')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(22),
          children: [
            if (current == null) ...[
              Text('连接企业安全网关', style: title),
              const SizedBox(height: 12),
              const Text('请向管理员确认网关管理端的 HTTPS 地址。此处单独认证，不使用问数会话。'),
              const SizedBox(height: 18),
              TextField(
                controller: address,
                enabled: !busy && widget.fixed == null,
                keyboardType: TextInputType.url,
                decoration: const InputDecoration(labelText: '网关管理端地址'),
              ),
              const SizedBox(height: 14),
              FilledButton(
                onPressed: busy
                    ? null
                    : () => run(() async {
                        final s = ReviewSession(
                          address.text,
                          exchange: widget.exchange,
                        );
                        final seq = epoch;
                        await s.inspect();
                        if (!mounted || seq != epoch) {
                          s.close();
                          return;
                        }
                        session = s;
                      }),
                child: const Text('核对网关'),
              ),
            ] else ...[
              SelectableText(current.base.toString()),
              const SizedBox(height: 16),
              if (!current.active) ...[
                if (!current.needsMfa) ...[
                  TextField(
                    controller: tenant,
                    enabled: !busy,
                    decoration: const InputDecoration(labelText: '租户 ID（默认留空）'),
                  ),
                  const SizedBox(height: 12),
                  TextField(
                    controller: user,
                    enabled: !busy,
                    decoration: const InputDecoration(labelText: '网关账号'),
                  ),
                  const SizedBox(height: 12),
                ],
                TextField(
                  controller: secret,
                  enabled: !busy,
                  obscureText: true,
                  autocorrect: false,
                  enableSuggestions: false,
                  decoration: InputDecoration(
                    labelText: current.needsMfa ? '动态验证码' : '网关密码',
                  ),
                ),
                const SizedBox(height: 14),
                FilledButton(
                  onPressed: busy
                      ? null
                      : () => run(() async {
                          final input = secret.text;
                          secret.clear();
                          if (current.needsMfa) {
                            await current.verify(input);
                          } else {
                            await current.login(user.text, input, tenant.text);
                          }
                          if (current.active) await refresh(current);
                        }),
                  child: Text(current.needsMfa ? '完成验证' : '登录网关'),
                ),
              ] else if (current.canReview) ...[
                Text('待我审批', style: title),
                Text(
                  current.canDecide
                      ? '手机支持普通风险单审和高风险双审的一次性核查。其他任务请到网关网页核对。'
                      : '当前仅供查看。剩余时间以读取时为准，处理前请到网关网页重新核对。',
                ),
                const SizedBox(height: 12),
                OutlinedButton.icon(
                  icon: const Icon(Icons.refresh),
                  label: const Text('重新读取待办'),
                  onPressed: busy ? null : () => run(() => refresh(current)),
                ),
                if (list case final batch?) ...[
                  if (batch.rows.isEmpty) const Text('暂无需要你审批的申请。'),
                  if (batch.more) const Text('此处仅显示前 100 项，完整列表见网关网页。'),
                  for (final r in batch.rows)
                    Card(
                      child: Padding(
                        padding: const EdgeInsets.all(16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Row(
                              children: [
                                Icon(
                                  r.high
                                      ? Icons.warning_amber_rounded
                                      : Icons.verified_user_outlined,
                                  color: r.high
                                      ? const Color(0xff9c4314)
                                      : const Color(0xff007b72),
                                ),
                                const SizedBox(width: 8),
                                Text(r.high ? '高风险' : '普通风险'),
                                const Spacer(),
                                Text('已审核 ${r.done}/${r.total}'),
                              ],
                            ),
                            const SizedBox(height: 10),
                            Text(
                              r.ticket.isEmpty ? '未填写工单号' : '工单 ${r.ticket}',
                              style: Theme.of(context).textTheme.titleMedium,
                            ),
                            const SizedBox(height: 6),
                            Text('申请 ${r.id}'),
                            Text(
                              '读取时剩余 ${r.seconds ~/ 60} 分 ${r.seconds % 60} 秒',
                            ),
                            if (current.canDecide &&
                                r.total == (r.high ? 2 : 1))
                              _ReviewAction(
                                key: ValueKey(r.id),
                                session: current,
                                row: r,
                              ),
                          ],
                        ),
                      ),
                    ),
                ],
              ] else if (!current.canRequest)
                const Text('当前账号没有可用的网关移动功能。'),
              if (current.active && current.canRequest)
                _PresenceTasks(key: ObjectKey(current), session: current),
              if (current.active && current.canRevoke)
                _Emergency(key: revokeKey, session: current),
              if (current.active && current.canRevoke && current.signals)
                _Signals(
                  key: ValueKey(current),
                  session: current,
                  jump: (id) {
                    final pane = revokeKey.currentState;
                    if (pane != null &&
                        !pane.busy &&
                        identical(pane.widget.session, current)) {
                      pane.id.text = id;
                      unawaited(pane.run());
                      Scrollable.ensureVisible(pane.context);
                    }
                  },
                ),
              TextButton(
                onPressed: busy
                    ? null
                    : () => setState(() {
                        forget();
                        error = '';
                      }),
                child: Text(current.active ? '退出网关' : '切换网关'),
              ),
            ],
            if (busy) const LinearProgressIndicator(),
            if (error.isNotEmpty)
              Text(
                error,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
          ],
        ),
      ),
    );
  }
}
