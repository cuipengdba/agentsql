// Run via TestMobileFirstQuestionHTTPS, using only the ephemeral test CA.
import 'dart:async';
import 'dart:io';

import '../lib/workspace.dart';

void check(bool ok, String stage) {
  if (!ok) throw StateError(stage);
}

Future<void> main(List<String> args) async {
  final service = Uri.parse(args.first);
  check(
    service.scheme == 'https' && service.host == '127.0.0.1',
    'test address',
  );
  final trust = SecurityContext()..setTrustedCertificates(args.last);
  final logout = Completer<void>();
  String? previous;
  Future<Json> local(Uri remote, String? token, Json? body) async {
    check(remote.origin == 'https://pilot.example', 'wrong enterprise host');
    final path = remote.path;
    final reply = await sendJson(service.resolve(path), token, body);
    if (path.endsWith('/logout')) {
      previous = token;
      logout.complete();
    }
    return reply;
  }

  final parent = HttpOverrides.current;
  await HttpOverrides.runZoned(() async {
    final workspace = Workspace('https://pilot.example', exchange: local);
    check(await workspace.inspect() == 'v7.20.10', 'version');
    final sources = await workspace.login('analyst', 'Synthetic-password-1');
    check(sources.single.id == '10', 'personal mapping');
    check(workspace.sessionLabel.length == 8, 'device session');
    check(
      (await workspace.checkAccess(sources.single)).contains('已读取'),
      'access',
    );
    final answer = await workspace.ask(sources.single, '销售金额');
    check(
      answer.audit == 1 && answer.rows.single.single == '123',
      'audited data',
    );
    final conversation = (await workspace.recent(sources.single)).single;
    final next = await workspace.ask(
      sources.single,
      '按月对比',
      resume: conversation,
    );
    check(
      next.audit > 0 &&
          (await workspace.recent(sources.single)).single.id == conversation.id,
      'continued chat',
    );
    workspace.logout();
    await logout.future.timeout(const Duration(seconds: 5));
    check(previous != null && !workspace.signedIn, 'logout');
    try {
      await sendJson(
        service.resolve('/api/v1/datasource/list'),
        previous,
        null,
      );
      throw StateError('old session still active');
    } on Problem catch (e) {
      check(e.expired, 'expected expired session');
    }
  }, createHttpClient: (_) => (parent ?? TestClient()).createHttpClient(trust));
}

class TestClient extends HttpOverrides {}
