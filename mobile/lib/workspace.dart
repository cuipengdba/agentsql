import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

typedef Json = Map<String, dynamic>;
typedef Exchange = Future<Json> Function(Uri, String?, Json?);

// Keep the health probe usable from the standalone Dart transport smoke test.
const latestServer8Minor = 16;

bool supportsAskServer(String version, {required bool ios}) {
  final match = RegExp(
    r'^v?([78])\.([1-9][0-9]{0,3})\.(?:0|[1-9][0-9]{0,5})$',
  ).firstMatch(version);
  if (match == null) return false;
  final minor = int.parse(match[2]!);
  if (match[1] == '8') return minor <= latestServer8Minor;
  return minor >= (ios ? 12 : 9);
}

class Problem implements Exception {
  const Problem(this.message, {this.expired = false});
  final String message;
  final bool expired;
}

// Reject numeric shorthand, octal and hexadecimal addresses before the OS
// resolver can interpret them as a loopback alias.
bool _addressHost(String host) {
  final parts = host.split('.');
  if (parts.any((p) => p.length > 63) || host.length > 253) return false;
  if (!parts.every((p) => RegExp(r'^(?:[0-9]+|0x[0-9a-f]+)$').hasMatch(p)))
    return true;
  return parts.length == 4 &&
      parts.every(
        (p) =>
            RegExp(r'^(0|[1-9][0-9]{0,2})$').hasMatch(p) && int.parse(p) <= 255,
      ) &&
      !['0', '127'].contains(parts.first);
}

// Both manual input and QR codes must be bare enterprise URLs. A QR code
// cannot automatically select an identity, submit credentials or start a chat.
Uri enterpriseAddress(String input) {
  final raw = input.trim();
  final u = Uri.tryParse(raw);
  if (u == null ||
      raw.length > 512 ||
      !RegExp(r'^https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?(/[a-zA-Z0-9_-]+)*/?$')
          .hasMatch(raw) ||
      u.host.isEmpty ||
      u.host == 'localhost' ||
      u.host.endsWith('.localhost') ||
      u.host
          .split('.')
          .any((s) => s.isEmpty || s.startsWith('-') || s.endsWith('-')) ||
      !_addressHost(u.host) ||
      u.port < 1 ||
      u.port > 65535) {
    throw const Problem('请使用管理员提供的企业 HTTPS 地址，不含账号、查询参数或本机回环地址。');
  }
  return u.replace(path: u.path.endsWith('/') ? u.path : '${u.path}/');
}

Future<Json> sendJson(Uri uri, String? token, Json? body) =>
    _send(uri, token, body, gateway: false);
Future<Json> sendGateway(Uri uri, String? token, Json? body) =>
    _send(uri, token, body, gateway: true);
Future<Json> _send(
  Uri uri,
  String? token,
  Json? body, {
  required bool gateway,
}) async {
  final client = HttpClient()..connectionTimeout = const Duration(seconds: 12);
  Future<Json> send() async {
    final request = await client.openUrl(body == null ? 'GET' : 'POST', uri);
    request.followRedirects = false;
    request.headers.set('Accept', 'application/json');
    if (token != null)
      request.headers.set(
        gateway ? 'Authorization' : 'X-SQLBOT-TOKEN',
        'Bearer $token',
      );
    if (body != null) {
      request.headers.contentType = ContentType.json;
      request.add(utf8.encode(jsonEncode(body)));
    }
    final reply = await request.close();
    final status = reply.statusCode;
    if (status != 200) {
      if (gateway) {
        throw switch (status) {
          400 || 401 => const Problem('网关认证未通过或已过期，请重新登录。', expired: true),
          403 => const Problem('目前没有处理权限，请联系网关管理员。', expired: true),
          429 => const Problem('请求过于频繁，请稍后再试。'),
          _ => const Problem('网关未完成请求，请先刷新状态。'),
        };
      }
      throw switch (status) {
        400 || 401
            when uri.path.endsWith('/agentsql/login') &&
                body?['mobile_oidc_code'] != null =>
          const Problem('登录码已失效或未关联账号。请重新获取登录码或联系管理员。'),
        400 || 401 when uri.path.endsWith('/agentsql/login') => const Problem(
          '账号或密码不正确，请使用问数账号。',
        ),
        401 => const Problem('登录状态已失效，请重新登录。', expired: true),
        403 => const Problem('查询未获准或无法完成审计，请联系管理员核对授权。'),
        404 => const Problem('找不到服务或数据源，请核对企业入口和服务版本。'),
        409 when body?['metric'] != null => const Problem(
          '该指标已换版或请求已提交。请先检查回执，重新选择指标后再确认。',
        ),
        409 => const Problem('当前请求正在处理或配置已变更，请到工作台核对记录。'),
        422 => const Problem('请求内容不符合要求，请检查后重试。'),
        429 => const Problem('请求过于频繁，请稍后再试。'),
        502 => const Problem('模型请求未完成，请联系管理员检查模型服务。'),
        _ => const Problem('服务暂不可用，请先在工作台核对状态。'),
      };
    }
    final bytes = <int>[];
    await for (final chunk in reply) {
      if (bytes.length + chunk.length > 4 * 1024 * 1024) {
        throw const Problem('结果过大，请缩小查询范围。');
      }
      bytes.addAll(chunk);
    }
    final result = jsonDecode(utf8.decode(bytes));
    if (result is! Json) throw const FormatException();
    return result;
  }

  try {
    return await send().timeout(
      Duration(
        seconds:
            (uri.path.contains('/agentsql/mobile/screens/') ||
                uri.path.contains('/agentsql/mobile/shared-screens/'))
            ? 245
            : uri.path.endsWith('/questions')
            ? 180
            : 30,
      ),
    );
  } on Problem {
    rethrow;
  } on HandshakeException {
    throw const Problem('证书校验失败，请让管理员检查企业域名和证书。');
  } on TimeoutException {
    if (gateway) throw const Problem('网关超时，请先刷新并核实状态。');
    throw const Problem('等待超时。已提交的问题可能仍在处理，请先在工作台查看记录。');
  } on IOException {
    if (gateway) throw const Problem('网关连接中断，请检查企业网络并核实状态。');
    throw const Problem('连接中断，请检查企业网络或 VPN。重新提问前请先核对记录。');
  } on FormatException {
    throw const Problem('收到无法识别的响应，请核对问数服务地址。');
  } finally {
    client.close(force: true);
  }
}

String validID(dynamic value) {
  if (value is! String ||
      !RegExp(r'^[1-9][0-9]{0,18}$').hasMatch(value) ||
      int.tryParse(value) == null)
    throw const Problem('服务返回的编号无效。');
  return value;
}

class Source {
  Source(this.id, this.name);
  final String id;
  final String name;
}

class PublishedMetric {
  const PublishedMetric._(
    this.id,
    this.source,
    this.name,
    this.version,
    this.annual,
    this.aggregation,
  );
  final bool annual;
  final String aggregation;
  final String id, source, name;
  final int version;
  String get label => '$name · v$version · 全部授权时间';
}

class Conversation {
  const Conversation._(this.id, this.source, this.title, this.updated);
  final String id, source, title;
  final DateTime updated;
}

class Answer {
  Answer(
    this.audit,
    this.fields,
    this.rows,
    this.truncated, {
    this.numeric = const {},
    this.nulls = const {},
    this.definition,
  });
  final Set<int> numeric;
  final Set<(int, int)> nulls;
  final String? definition;
  String cell(int row, int column) =>
      nulls.contains((row, column)) ? '空值' : rows[row][column];
  final int audit;
  final List<String> fields;
  final List<List<String>> rows;
  final bool truncated;
}

class ScreenRef {
  const ScreenRef._(this.id, this.name, {this.shared = false});
  final bool shared;
  final String id, name;
}

class PersonalScreen {
  const PersonalScreen(this.ref, this.revision, this.cards);
  final ScreenRef ref;
  final int revision;
  final List<({String title, Answer answer})> cards;
}

class CardSource {
  CardSource._(this.id, this.question, this.audit) : title = question;
  final String id, question;
  final int audit;
  String title;
}

class ScreenDraft {
  ScreenDraft._(this._chat, this._rev, this.options, this._nonce);
  final Conversation _chat;
  final int _rev;
  final String _nonce;
  final List<CardSource> options;
  String name = '';
  final selected = <CardSource>[];
  void toggle(CardSource item) {
    if (selected.remove(item)) return;
    if (options.contains(item) && selected.length < 6) selected.add(item);
  }

  void move(int index, int offset) {
    final to = index + offset;
    if (index >= 0 &&
        index < selected.length &&
        to >= 0 &&
        to < selected.length) {
      selected.insert(to, selected.removeAt(index));
    }
  }

  bool get valid {
    bool title(String s) =>
        s.trim().isNotEmpty &&
        s.runes.length <= 120 &&
        !s.contains(RegExp(r'[\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]'));
    return title(name) &&
        selected.isNotEmpty &&
        selected.length <= 6 &&
        selected.toSet().length == selected.length &&
        selected.every((item) => options.contains(item) && title(item.title));
  }
}

class Workspace {
  Workspace(String url, {this.exchange = sendJson})
    : base = enterpriseAddress(url);
  final Uri base;
  final Exchange exchange;
  String? _token;
  int _epoch = 0;
  bool _busy = false;
  bool _confirmed = false;
  bool _oidcAvailable = false;
  bool get oidcAvailable => _confirmed && _oidcAvailable;
  bool get signedIn => _token != null;
  String _deviceSession = '';
  String get sessionLabel =>
      _deviceSession.isEmpty ? '' : _deviceSession.substring(0, 8);

  Future<String> inspect() async {
    if (signedIn || _busy) throw const Problem('请先退出当前会话。');
    _confirmed = false;
    final epoch = ++_epoch;
    final response = await exchange(base.resolve('healthz'), null, null);
    if (epoch != _epoch) throw const Problem('会话已变更。', expired: true);
    if (response['status'] != 'ok' || response['service'] != 'chatbi') {
      throw const Problem('此地址不是可用的问数入口，请向管理员确认。');
    }
    final version = response['version'];
    if (version is! String || !supportsAskServer(version, ios: Platform.isIOS)) {
      final minimum = Platform.isIOS ? '7.12' : '7.9';
      throw Problem(
        '此客户端需要 v$minimum 起的 7.x 或 v8.1 至 v8.$latestServer8Minor 系列问数服务。请核对入口或使用匹配的客户端。',
      );
    }
    _oidcAvailable = response['mobile_oidc'] == true;
    _confirmed = true;
    return version;
  }

  Future<dynamic> _api(String path, [Json? body]) async {
    final epoch = _epoch;
    if (_token == null && path != 'agentsql/login') {
      throw const Problem('请重新登录。', expired: true);
    }
    final data = await exchange(base.resolve('api/v1/$path'), _token, body);
    if (epoch != _epoch) {
      final session = data['data'];
      if (path == 'agentsql/login' &&
          session is Json &&
          _validToken(session['access_token'])) {
        unawaited(_revoke(session['access_token'] as String));
      }
      throw const Problem('会话已变更。', expired: true);
    }
    if (data['code'] != 0) throw const Problem('服务未完成请求。');
    return data['data'];
  }

  bool _validToken(dynamic key) =>
      key is String &&
      key.isNotEmpty &&
      key.length <= 16384 &&
      !key.contains(RegExp(r'[\x00-\x20\x7f]'));

  Future<List<Source>> login(
    String account,
    String password, {
    bool oidc = false,
  }) async {
    if (oidc &&
        (!oidcAvailable ||
            !RegExp(r'^[A-Za-z0-9_-]{43}$').hasMatch(password.trim()))) {
      throw const Problem('请使用企业登录页生成的完整一次性登录码。');
    }
    if (!_confirmed || signedIn || _busy) throw const Problem('请核对企业地址再登录。');
    _busy = true;
    try {
      final login = await _api('agentsql/login', {
        'username': account.trim(),
        if (oidc) 'mobile_oidc_code': password.trim() else 'password': password,
        'device': Platform.isIOS ? 'ios' : 'android',
      });
      if (login is! Json || !_validToken(login['access_token'])) {
        throw const Problem('登录未完成，请核对账号。');
      }
      _token = login['access_token'] as String;
      if (login['need_change_pwd'] == true) {
        throw const Problem('请先在问数工作台完成密码设置。');
      }
      final id = login['device_session'];
      if (id is! String || !RegExp(r'^[0-9a-f]{32}$').hasMatch(id)) {
        throw const Problem('当前服务未开启设备挂失，请升级至 v7.1 或使用网页版。');
      }
      _deviceSession = id;
      final list = await _api('datasource/list');
      if (list is! List) throw const Problem('读取数据源失败。');
      return list.map((s) {
        if (s is! Json || s['name'] is! String) throw const Problem('无法读取数据源。');
        return Source(validID(s['id']), s['name'] as String);
      }).toList();
    } catch (_) {
      if (signedIn) logout();
      rethrow;
    } finally {
      _busy = false;
    }
  }

  Future<String> checkAccess(Source source) async {
    if (_busy) throw const Problem('请稍后再试。');
    _busy = true;
    try {
      final status = await _api('agentsql/access-status/${validID(source.id)}');
      if (status is! Json) throw const Problem('无法确认访问状态。');
      return switch (status['state']) {
        'ready' => '已读取可见字段，提问时会再次核对权限。',
        'unbound' => '缺少个人绑定，请联系管理员绑定当前账号。',
        'denied' => '暂无可见表或字段，请管理员检查网关授权。',
        _ => '暂时无法核对权限，请稍后重试或联系管理员检查网关。',
      };
    } finally {
      _busy = false;
    }
  }

  final _recent = <String, Conversation>{};

  Future<List<Conversation>> recent(Source source) async {
    if (_busy || hasPending) throw const Problem('请先确认当前查询状态。');
    _busy = true;
    _recent.clear();
    try {
      final items = await _api('chat/list');
      if (items is! List) throw const Problem('读取对话记录失败。');
      final choices = <Conversation>[];
      for (final row in items) {
        if (row is! Json ||
            row['datasource'] != source.id ||
            row['origin'] != 0 ||
            row['embedded_app'] != null ||
            row['visitor_scope'] != null)
          continue;
        final stamp = DateTime.tryParse(
          row['latest_record_time']?.toString() ?? '',
        );
        final name = row['brief'];
        if (stamp == null || name is! String) continue;
        final label = name
            .replaceAll(
              RegExp(r'[\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]'),
              ' ',
            )
            .trim();
        choices.add(
          Conversation._(
            validID(row['id']),
            source.id,
            label.isEmpty
                ? '未命名对话'
                : String.fromCharCodes(label.runes.take(60)),
            stamp,
          ),
        );
      }
      choices.sort((a, b) => b.updated.compareTo(a.updated));
      for (final c in choices.take(20)) {
        if (_recent.containsKey(c.id)) {
          _recent.clear();
          throw const Problem('对话编号冲突，请重新读取。');
        }
        _recent[c.id] = c;
      }
      return List.unmodifiable(_recent.values);
    } finally {
      _busy = false;
    }
  }

  final _metrics = <String, PublishedMetric>{};
  Future<List<PublishedMetric>> metrics(Source source) async {
    if (_busy || hasPending) throw const Problem('正在查询，请稍等。');
    _metrics.clear();
    final raw = await _api('agentsql/metrics/available/${validID(source.id)}');
    if (raw is! List) throw const Problem('暂时无法读取已发布指标。');
    final next = <String, PublishedMetric>{};
    for (final entry in raw) {
      if (entry is! Json || entry['time_scope'] != 'all_authorized') {
        throw const Problem('服务未提供可确认的指标时间范围，请检查版本。');
      }
      final id = validID(entry['id']);
      final name = entry['name'], version = entry['version'];
      if (next.containsKey(id) ||
          name is! String ||
          name.trim().isEmpty ||
          utf8.encode(name).length > 200 ||
          name.contains(RegExp(r'[\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]')) ||
          version is! int ||
          version <= 0 ||
          version > 50) {
        throw const Problem('指标信息无效，请重新读取。');
      }
      next[id] = PublishedMetric._(
        id,
        source.id,
        name,
        version,
        entry['annual_dimension'] == true,
        switch (entry['aggregation']) {
          'count' => '计数',
          'sum' => '合计',
          'avg' => '平均值',
          'max' => '最大值',
          'min' => '最小值',
          _ => '已发布指标',
        },
      );
    }
    _metrics.addAll(next);
    return next.values.toList(growable: false);
  }

  Conversation? _brief;
  Future<(Answer, Conversation)> morning(
    Source source,
    PublishedMetric metric,
  ) async {
    final result = await ask(
      source,
      metric.label,
      metric: metric,
      startBrief: true,
    );
    final ref = _brief;
    _brief = null;
    if (ref == null || !signedIn || ref.source != source.id)
      throw const Problem('请重新打开晨报。');
    _recent
      ..clear()
      ..[ref.id] = ref;
    return (result, ref);
  }

  Future<Answer> ask(
    Source source,
    String question, {
    Conversation? resume,
    PublishedMetric? metric,
    bool startBrief = false,
  }) async {
    if (_busy || hasPending) throw const Problem('正在查询，请稍等。');
    if (metric != null &&
        (metric.source != source.id ||
            !identical(_metrics[metric.id], metric))) {
      throw const Problem('请重新选择并确认指标。');
    }
    final text = metric?.label ?? question.trim();
    if (text.isEmpty || utf8.encode(text).length > 16000)
      throw const Problem('请检查问题长度。');
    _busy = true;
    try {
      final String chatId;
      if (resume != null) {
        if (resume.source != source.id ||
            !identical(_recent[resume.id], resume)) {
          throw const Problem('请在当前数据源下重新选择对话。');
        }
        chatId = validID(resume.id);
      } else {
        final chat = await _api('chat/start', {
          'datasource': source.id,
          'question': text,
          'origin': 0,
        });
        if (chat is! Json || chat['datasource'] != source.id)
          throw const Problem('会话与数据源不一致。');
        chatId = validID(chat['id']);
      }
      final rng = Random.secure();
      final key = List.generate(
        16,
        (_) => rng.nextInt(256).toRadixString(16).padLeft(2, '0'),
      ).join();
      _pending = (
        chat: chatId,
        source: source.id,
        question: text,
        key: key,
        metric: metric,
      );
      final answer = await _submit();
      if (startBrief && metric != null && resume == null)
        _brief = Conversation._(chatId, source.id, text, DateTime.now());
      return answer;
    } finally {
      _busy = false;
    }
  }

  // The ticket lives in this login only. Confirming its state never runs SQL.
  ({
    String chat,
    String source,
    String question,
    String key,
    PublishedMetric? metric,
  })?
  _pending;
  String get pendingLabel => _pending?.question ?? '';
  bool _retry = false;
  bool get hasPending => _pending != null;
  bool get canRetry => hasPending && _retry;

  Future<String> checkReceipt() async {
    final ticket = _pending;
    if (_busy || ticket == null) throw const Problem('当前没有可检查的请求。');
    _busy = true;
    _retry = false;
    try {
      final raw = await _api(
        'agentsql/mobile/questions/${ticket.chat}/${ticket.key}',
      );
      if (raw is! Json ||
          raw['chat_id'] != ticket.chat ||
          raw['request_id'] != ticket.key) {
        throw const Problem('回执与当前请求不一致。');
      }
      switch (raw['state']) {
        case 'missing':
          _retry = true;
          return '尚未收到这次请求，可以使用原请求编号重试。';
        case 'running':
          return '服务器正在处理，请稍后再检查。';
        case 'completed':
          _pending = null;
          return '查询已完成，无需重新发送。请到网页历史查看，读取数据会重新核验和查询。';
        case 'failed':
          _pending = null;
          return '本次请求失败，未自动重发。请核对工作台记录。';
        case 'interrupted':
          _pending = null;
          return '处理已中断，请先核对工作台记录。未自动重发。';
        default:
          throw const Problem('暂时无法确认处理状态，请稍后再检查。');
      }
    } finally {
      _busy = false;
    }
  }

  Future<Answer> retry() async {
    if (_busy || !canRetry) throw const Problem('请先检查请求状态。');
    _busy = true;
    try {
      return await _submit();
    } finally {
      _busy = false;
    }
  }

  void dismissReceipt() {
    if (_busy) return;
    _retry = false;
    _pending = null;
  }

  Future<Answer> _submit() async {
    _retry = false;
    final ticket = _pending!;
    final record = await _api('agentsql/mobile/questions', {
      'chat_id': ticket.chat,
      'question': ticket.question,
      'request_id': ticket.key,
      if (ticket.metric case final metric?)
        'metric': {
          'id': metric.id,
          'version': metric.version,
          'time_scope': 'all_authorized',
        },
    });
    if (record is! Json ||
        record['chat_id'] != ticket.chat ||
        record['request_id'] != ticket.key ||
        record['datasource'] != ticket.source ||
        record['finish'] != true ||
        record['error'] != '' ||
        record['data'] is! Json) {
      throw const Problem('未获得已完成的查询结果。');
    }
    final chosen = ticket.metric;
    final confirmed = record['metric'];
    if (chosen == null
        ? confirmed != null
        : (confirmed is! Json ||
              confirmed['id'] != chosen.id ||
              confirmed['version'] != chosen.version ||
              confirmed['name'] != chosen.name)) {
      throw const Problem('结果与所确认的指标不一致，已停止展示。');
    }
    final answer = _readAnswer(record['data'] as Json, chosen?.label);
    _pending = null;
    return answer;
  }

  ScreenDraft? _draft;
  Future<ScreenDraft> compose(Conversation chat) async {
    if (_busy || hasPending || !identical(_recent[chat.id], chat))
      throw const Problem('请刷新后再选择对话。');
    _busy = true;
    _draft = null;
    try {
      final raw = await _api(
        'agentsql/mobile/screen-sources/${validID(chat.id)}',
      );
      const invalid = Problem('无法确认对话中的审计信息，请刷新。');
      if (raw is! Json || raw['chat_id'] != chat.id) throw invalid;
      final rev = raw['revision'], items = raw['items'];
      if (rev is! int || rev < 1 || items is! List || items.length > 200)
        throw invalid;
      final ids = <String>{};
      final options = <CardSource>[];
      for (final item in items) {
        if (item is! Json) throw invalid;
        final id = validID(item['record_id']),
            q = item['question'],
            audit = item['audit_id'];
        if (!ids.add(id) ||
            q is! String ||
            q.trim().isEmpty ||
            q.runes.length > 120 ||
            audit is! int ||
            audit < 1)
          throw invalid;
        options.add(
          CardSource._(
            id,
            q
                .replaceAll(
                  RegExp(r'[\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]'),
                  ' ',
                )
                .trim(),
            audit,
          ),
        );
      }
      if (options.isEmpty) throw const Problem('此对话暂无可用结果，请先完成一次有数据、未截断的问数。');
      final rng = Random.secure();
      final key = List.generate(
        16,
        (_) => rng.nextInt(256).toRadixString(16).padLeft(2, '0'),
      ).join();
      return _draft = ScreenDraft._(chat, rev, List.unmodifiable(options), key);
    } finally {
      _busy = false;
    }
  }

  Future<String> saveScreen(ScreenDraft draft) async {
    if (_busy ||
        hasPending ||
        !identical(_draft, draft) ||
        !identical(_recent[draft._chat.id], draft._chat) ||
        !draft.valid)
      throw const Problem('请刷新对话，检查大屏名称、卡片和标题。');
    _busy = true;
    // The same draft keeps the same nonce on retry after a lost response.
    try {
      final name = draft.name.trim();
      final raw = await _api('agentsql/mobile/screens', {
        'chat_id': draft._chat.id,
        'revision': draft._rev,
        'request_id': draft._nonce,
        'name': name,
        'cards': [
          for (final item in draft.selected)
            {'record_id': item.id, 'title': item.title.trim()},
        ],
      });
      if (raw is! Json ||
          raw['name'] != name ||
          raw['id'] is! String ||
          !RegExp(r'^[a-f0-9]{32}$').hasMatch(raw['id'] as String)) {
        throw const Problem('未能确认保存结果，请先检查我的 BI 大屏。');
      }
      _draft = null;
      return name;
    } finally {
      _busy = false;
    }
  }

  final _screens = <String, ScreenRef>{};
  Future<List<ScreenRef>> screens() async {
    if (_busy || hasPending) throw const Problem('请先确认当前请求状态。');
    _screens.clear();
    final raw = await _api('agentsql/mobile/screens');
    if (raw is! List) throw const Problem('暂时无法获取个人大屏。');
    final next = <String, ScreenRef>{};
    for (final entry in raw) {
      if (entry is! Json) throw const Problem('大屏列表无效。');
      final id = entry['id'], name = entry['name'];
      if (id is! String ||
          !RegExp(r'^[a-f0-9]{32}$').hasMatch(id) ||
          next.containsKey(id) ||
          name is! String ||
          name.trim().isEmpty ||
          name.runes.length > 120) {
        throw const Problem('大屏信息无效。');
      }
      next[id] = ScreenRef._(id, name);
    }
    _screens.addAll(next);
    return next.values.toList(growable: false);
  }

  Future<PersonalScreen> openShared(String invite) async {
    // Never visit a supplied URL. Only a board ID can reach the logged-in service.
    final link = invite.trim();
    final match = link.length <= 768
        ? RegExp(
            r'^https://[a-zA-Z0-9.-]+(?::[0-9]{1,5})?/(?:[A-Za-z0-9_-]+/)*\?shared_dashboard=([0-9a-f]{32})(?:&lang=[a-zA-Z-]{1,12})?$',
          ).firstMatch(link)
        : null;
    final u = match == null ? null : Uri.tryParse(link);
    if (match == null ||
        u == null ||
        u.host != base.host ||
        u.port != base.port ||
        (u.path != '/' && u.path != base.path)) {
      throw const Problem('请粘贴来自当前企业问数站点的完整看板分享链接。');
    }
    return _loadBoard(ScreenRef._(match[1]!, '', shared: true));
  }

  Future<PersonalScreen> openScreen(ScreenRef ref) async {
    if (!ref.shared && !identical(_screens[ref.id], ref))
      throw const Problem('请重新选择当前账号的大屏。');
    return _loadBoard(ref);
  }

  Future<PersonalScreen> _loadBoard(ScreenRef ref) async {
    if (_busy || hasPending) throw const Problem('请先完成当前请求。');
    _busy = true;
    try {
      final path = ref.shared ? 'shared-screens' : 'screens';
      final raw = await _api('agentsql/mobile/$path/${ref.id}');
      if (raw is! Json ||
          raw['id'] != ref.id ||
          raw['name'] is! String ||
          (raw['name'] as String).trim().isEmpty ||
          (raw['name'] as String).runes.length > 120 ||
          (ref.name.isNotEmpty && raw['name'] != ref.name))
        throw const Problem('大屏信息已变，请重新读取列表。');
      if (ref.shared)
        ref = ScreenRef._(ref.id, raw['name'] as String, shared: true);
      final cards = raw['cards'], rev = raw['revision'];
      if (rev is! int ||
          rev <= 0 ||
          cards is! List ||
          cards.isEmpty ||
          cards.length > (ref.shared ? 8 : 6))
        throw const Problem('大屏不完整，已停止展示。');
      final results = <({String title, Answer answer})>[];
      for (final card in cards) {
        if (card is! Json || card['title'] is! String || card['data'] is! Json)
          throw const Problem('卡片结果不完整，已停止展示。');
        final metric = card['metric'];
        String? label;
        if (metric != null) {
          if (metric is! Json ||
              metric['name'] is! String ||
              metric['version'] is! int ||
              metric['version'] < 1)
            throw const Problem('指标记录无效。');
          label = '${metric['name']} · v${metric['version']}';
        }
        results.add((
          title: card['title'] as String,
          answer: _readAnswer(card['data'] as Json, label),
        ));
      }
      return PersonalScreen(ref, rev, results);
    } finally {
      _busy = false;
    }
  }

  Answer _readAnswer(Json data, String? definition) {
    final audit = data['audit_id'],
        fields = data['fields'],
        rows = data['data'];
    if (audit is! int ||
        audit <= 0 ||
        fields is! List ||
        fields.isEmpty ||
        fields.any((e) => e is! String || e.isEmpty) ||
        fields.toSet().length != fields.length ||
        rows is! List ||
        data['truncated'] is! bool) {
      throw const Problem('结果或审计编号不完整，已停止展示。');
    }
    final columns = fields.cast<String>();
    final numeric = <int>{};
    final info = data['fields_info'];
    if (info is List && info.length == columns.length) {
      for (final (i, f) in info.indexed) {
        if (f is! Json || f['name'] != columns[i] || f['is_numeric'] is! bool) {
          numeric.clear();
          break;
        }
        if (f['is_numeric'] == true) numeric.add(i);
      }
    }
    final nulls = <(int, int)>{};
    final values = rows.take(100).indexed.map((entry) {
      final (index, r) = entry;
      if (r is! Json || !columns.every(r.containsKey))
        throw const Problem('结果列不完整。');
      return columns.indexed.map((field) {
        final (col, f) = field;
        final value = r[f];
        if (value == null) nulls.add((index, col));
        // Production exact numerics are wire strings. Do not turn a JSON
        // double already rounded during parsing into a precise-looking point.
        if (value is double) numeric.remove(col);
        if (value is Map || value is List) throw const Problem('请在工作台查看复杂类型。');
        return value?.toString() ?? '—';
      }).toList();
    }).toList();
    return Answer(
      audit,
      columns,
      values,
      rows.length > 100 || data['truncated'] == true,
      numeric: numeric,
      nulls: nulls,
      definition: definition,
    );
  }

  void logout() {
    _brief = null;
    _screens.clear();
    _metrics.clear();
    ++_epoch;
    _recent.clear();
    _pending = null;
    _retry = false;
    _confirmed = false;
    _draft = null;
    final old = _token;
    _token = null;
    _deviceSession = '';
    if (old != null) unawaited(_revoke(old));
  }

  Future<void> _revoke(String old) async {
    try {
      await exchange(base.resolve('api/v1/login/logout'), old, {});
    } catch (_) {
      // Local credentials are already gone. A lost response cannot prove revocation.
    }
  }
}
