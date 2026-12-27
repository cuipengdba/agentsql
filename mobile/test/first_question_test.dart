import 'dart:async';

import 'package:agentsql_mobile/main.dart';
import 'package:agentsql_mobile/managed.dart' show clientBuild;
import 'package:agentsql_mobile/workspace.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

const home = 'https://example.invalid/qa';
const source = '9007199254740993';
Json ok(dynamic data) => {'code': 0, 'data': data};
Json answer() => {
  'chat_id': '321',
  'datasource': source,
  'finish': true,
  'error': '',
  'sql': 'DO NOT DISPLAY',
  'data': {
    'fields': ['订单量'],
    'data': [
      {'订单量': 42},
    ],
    'audit_id': 65001,
    'truncated': false,
  },
};

class Service {
  final paths = <String>[];
  final record = answer();
  Completer<Json>? pending;
  final posts = <Json>[];
  String? receipt;
  bool drop = false;
  bool mismatch = false;
  bool missingAudit = false;
  Completer<Json>? refresh;
  static const screen = '70558786412332ef70558786412332ef';
  Future<Json> call(Uri uri, String? token, Json? body) async {
    paths.add(uri.path);
    expect(uri.host, 'example.invalid');
    if (uri.path == '/qa/healthz') {
      expect(token, isNull);
      expect(body, isNull);
      return {'service': 'chatbi', 'status': 'ok', 'version': 'v7.10.0'};
    }
    if (uri.path == '/qa/api/v1/agentsql/login') {
      expect(token, isNull);
      expect(body?['device'], 'android');
      return ok({
        'access_token': 'synthetic',
        'device_session': '0123456789abcdef0123456789abcdef',
      });
    }
    expect(token, 'synthetic');
    if (uri.path.contains('/mobile/questions/321/')) {
      expect(body, isNull);
      expect(uri.pathSegments.last, posts.single['request_id']);
      return ok({
        'chat_id': '321',
        'request_id': mismatch ? 'unknown' : posts.single['request_id'],
        'state': receipt,
      });
    }
    switch (uri.path) {
      case '/qa/api/v1/agentsql/access-status/$source':
        return ok({'state': 'denied'});
      case '/qa/api/v1/agentsql/mobile/screen-sources/321':
        return ok({
          'chat_id': '321',
          'revision': 3,
          'items': [
            {
              'record_id': '411',
              'question': '本周订单',
              'audit_id': missingAudit ? 0 : 101,
            },
            {'record_id': '412', 'question': '销售额', 'audit_id': 102},
          ],
        });
      case '/qa/api/v1/agentsql/mobile/screens':
        if (body != null) {
          posts.add(body);
          if (drop) throw const Problem('中断');
          return ok({'name': body['name'], 'id': screen});
        }
        return ok([
          {'id': screen, 'name': '本周销售'},
        ]);
      case '/qa/api/v1/agentsql/mobile/shared-screens/$screen':
      case '/qa/api/v1/agentsql/mobile/screens/$screen':
        if (refresh != null) return refresh!.future;
        return ok({
          'id': screen,
          'name': '本周销售',
          'revision': 2,
          'cards': [
            {'title': '已发货', 'data': answer()['data']},
            {
              'title': '待发货',
              'data': {
                ...(answer()['data'] as Json),
                'audit_id': missingAudit ? 0 : 65002,
              },
            },
          ],
        });
      case '/qa/api/v1/datasource/list':
        return ok([
          {'name': '合成订单', 'id': source},
        ]);
      case '/qa/api/v1/agentsql/metrics/available/$source':
        return ok([
          {
            'id': '77',
            'name': '已支付订单',
            'version': 2,
            'time_scope': 'all_authorized',
          },
        ]);
      case '/qa/api/v1/chat/list':
        final chat = {
          'id': '321',
          'datasource': source,
          'brief': '先前订单',
          'origin': 0,
          'latest_record_time': '2026-12-17T10:30:00Z',
        };
        return ok([
          chat,
          {...chat, 'id': '322', 'datasource': '999'},
          {...chat, 'id': '323', 'origin': 1},
          {...chat, 'id': '324', 'embedded_app': '88'},
        ]);
      case '/qa/api/v1/chat/start':
        expect(body!['datasource'], source);
        return ok({'id': '321', 'datasource': source});
      case '/qa/api/v1/agentsql/mobile/questions':
        expect(body!['chat_id'], '321');
        expect(body['request_id'], matches(RegExp(r'^[0-9a-f]{32}$')));
        posts.add(body);
        record['request_id'] = body['request_id'];
        if (drop) throw const Problem('network');
        if (pending != null) return pending!.future;
        return ok(record);
      case '/qa/api/v1/login/logout':
        return ok(true);
      default:
        throw StateError('unexpected request');
    }
  }
}

Future<(Workspace, Source)> signIn(Service svc) async {
  final w = Workspace(home, exchange: svc.call);
  await w.inspect();
  final sources = await w.login('test', 'test');
  return (w, sources.single);
}

void main() {
  test('mobile OIDC is explicit, sends no password, and never retries password login', () async {
    final calls = <Json>[];
    final svc = Service();
    const code = 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA';
    final w = Workspace(
      home,
      exchange: (uri, token, body) async {
        if (uri.path == '/qa/healthz')
          return {
            'service': 'chatbi',
            'status': 'ok',
            'version': 'v7.10.0',
            'mobile_oidc': true,
          };
        if (uri.path.endsWith('/agentsql/login')) {
          calls.add(body!);
          if (calls.length == 1) throw const Problem('登录失败');
        }
        return svc.call(uri, token, body);
      },
    );
    expect(w.oidcAvailable, isFalse);
    await w.inspect();
    expect(w.oidcAvailable, isTrue);
    await expectLater(
      w.login('east', 'bad', oidc: true),
      throwsA(isA<Problem>()),
    );
    expect(calls, isEmpty);
    await expectLater(
      w.login('east', code, oidc: true),
      throwsA(isA<Problem>()),
    );
    expect(calls, hasLength(1));
    expect(w.signedIn, isFalse);
    expect(await w.login('east', code, oidc: true), hasLength(1));
    for (final body in calls) {
      expect(body, {
        'username': 'east',
        'mobile_oidc_code': code,
        'device': 'android',
      });
    }
  });
  test(
    'shared links never redirect the session, grant access or cache answers',
    () async {
      final svc = Service();
      final (w, _) = await signIn(svc);
      const origin = 'https://example.invalid';
      const key = 'shared_dashboard=${Service.screen}';
      const url = '$origin/?$key&lang=zh-CN';
      final before = svc.paths.length;
      for (final bad in [
        'http://example.invalid/?$key',
        '$origin.evil/?$key',
        '$origin:444/?$key',
        '$origin/other/?$key',
        '$origin/../?$key',
        'https://user@example.invalid/?$key',
        '$url&$key',
        '$url&token=123',
        '$url#123',
      ]) {
        await expectLater(w.openShared(bad), throwsA(isA<Problem>()));
      }
      expect(svc.paths, hasLength(before));
      final shared = await w.openShared(url);
      expect(shared.ref.shared, isTrue);
      expect(shared.cards.last.answer.audit, 65002);
      svc.missingAudit = true;
      await expectLater(w.openScreen(shared.ref), throwsA(isA<Problem>()));
      svc.refresh = Completer<Json>()..complete({'code': 404, 'data': null});
      await expectLater(w.openScreen(shared.ref), throwsA(isA<Problem>()));
      expect(
        svc.paths.skip(before),
        everyElement(
          '/qa/api/v1/agentsql/mobile/shared-screens/${Service.screen}',
        ),
      );
      expect(svc.paths, hasLength(before + 3));
    },
  );
  test('server bounds follow the shipping client on Android and iOS', () {
    expect(latestServer8Minor, clientBuild ~/ 100 % 100);
    for (final ios in [false, true]) {
      expect(supportsAskServer('7.9.0', ios: ios), !ios);
      expect(supportsAskServer('v7.11.99', ios: ios), !ios);
      expect(supportsAskServer('v7.12.0', ios: ios), isTrue);
      expect(supportsAskServer('8.1.0', ios: ios), isTrue);
      expect(supportsAskServer('v8.10.8', ios: ios), isTrue);
      expect(supportsAskServer('v8.$latestServer8Minor.1', ios: ios), isTrue);
      expect(
        supportsAskServer('v8.${latestServer8Minor + 1}.0', ios: ios),
        isFalse,
      );
    }
  });
  test('an offline check or unsupported rollback clears a previously approved login', () async {
    var version = '7.9.0';
    var online = true;
    var attempts = 0;
    final w = Workspace(
      home,
      exchange: (uri, token, body) async {
        attempts++;
        expect(uri.path, '/qa/healthz');
        expect(token, isNull);
        expect(body, isNull);
        if (!online) throw const Problem('断网');
        return {'service': 'chatbi', 'status': 'ok', 'version': version};
      },
    );
    expect(await w.inspect(), '7.9.0');
    online = false;
    await expectLater(w.inspect(), throwsA(isA<Problem>()));
    await expectLater(w.login('member', 'test'), throwsA(isA<Problem>()));
    online = true;
    for (final old in [
      'v6.20.0',
      'v7.8.0',
      'v8.0.0',
      'v8.01.0',
      '8.1.0-beta',
      'v8.${latestServer8Minor + 1}.0',
      'v9.0.0',
      '7.9.0-test',
      '7.07.0',
      '',
    ]) {
      version = old;
      await expectLater(w.inspect(), throwsA(isA<Problem>()));
      await expectLater(w.login('member', 'test'), throwsA(isA<Problem>()));
    }
    version = 'v7.10.0';
    expect(await w.inspect(), version);
    for (final current in ['v8.1.0', '8.1.1', 'v8.$latestServer8Minor.0']) {
      version = current;
      expect(await w.inspect(), version);
    }
    expect(attempts, 16);
  });
  testWidgets('build a private screen from an existing conversation', (
    tester,
  ) async {
    final svc = Service();
    await tester.pumpWidget(MaterialApp(home: Desk(exchange: svc.call)));
    Future<void> tap(String text) async {
      final target = find.text(text);
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();
      expect(target.hitTestable(), findsOneWidget);
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tester.enterText(find.byKey(const Key('address')), home);
    await tap('检查连接');
    await tester.enterText(find.byKey(const Key('account')), 'member');
    await tester.enterText(find.byKey(const Key('password')), 'test');
    await tap('确认地址并登录');
    await tap('继续已有对话');
    final picker = find.byType(DropdownButtonFormField<Conversation>);
    await tester.ensureVisible(picker);
    await tester.pumpAndSettle();
    await tester.tap(picker);
    await tester.pumpAndSettle();
    await tester.tap(find.textContaining('先前订单').last);
    await tester.pumpAndSettle();
    await tap('从此对话生成大屏');
    await tester.enterText(find.byType(TextFormField).first, '销售日报');
    final check = find.widgetWithText(CheckboxListTile, '本周订单');
    await tester.ensureVisible(check);
    await tester.pumpAndSettle();
    await tester.tap(check);
    await tester.pumpAndSettle();
    await tap('保存个人大屏（1/6）');
    expect(svc.posts.single['name'], '销售日报');
    expect(svc.posts.single['cards'], [
      {'record_id': '411', 'title': '本周订单'},
    ]);
    expect(find.textContaining('已保存「销售日报」'), findsOneWidget);
  });
  test('compose only audited owned results; send ordered titles and references once', () async {
    final svc = Service();
    final (w, s) = await signIn(svc);
    final chat = (await w.recent(s)).single;
    svc.missingAudit = true;
    await expectLater(w.compose(chat), throwsA(isA<Problem>()));
    svc.missingAudit = false;
    final d = await w.compose(chat);
    d.name = '销售日报';
    d.toggle(d.options.first);
    d.toggle(d.options.last);
    d.move(1, -1);
    d.selected.first.title = '营收';
    svc.drop = true;
    await expectLater(w.saveScreen(d), throwsA(isA<Problem>()));
    svc.drop = false;
    expect(await w.saveScreen(d), '销售日报');
    expect(svc.posts.last, svc.posts.first);
    final p = svc.posts.last;
    expect(p['revision'], 3);
    expect(p['cards'], [
      {'record_id': '412', 'title': '营收'},
      {'record_id': '411', 'title': '本周订单'},
    ]);
    expect(
      p.keys,
      unorderedEquals(['chat_id', 'revision', 'request_id', 'name', 'cards']),
    );
    await expectLater(w.saveScreen(d), throwsA(isA<Problem>()));
    expect(svc.posts, hasLength(2));
    final next = await w.compose(chat);
    next.name = '日报';
    next.toggle(next.options.first);
    await w.recent(s);
    await expectLater(w.saveScreen(next), throwsA(isA<Problem>()));
    expect(svc.posts, hasLength(2));
  });
  test(
    'a complete board is required on every refresh, including the last audit',
    () async {
      final svc = Service();
      final (w, _) = await signIn(svc);
      final ref = (await w.screens()).single;
      expect((await w.openScreen(ref)).cards.last.answer.audit, 65002);
      svc.missingAudit = true;
      await expectLater(w.openScreen(ref), throwsA(isA<Problem>()));
      expect(svc.paths.where((p) => p.endsWith(Service.screen)), hasLength(2));
      final fresh = (await w.screens()).single;
      await expectLater(w.openScreen(ref), throwsA(isA<Problem>()));
      svc.refresh = Completer<Json>();
      final late = w.openScreen(fresh);
      w.logout();
      svc.refresh!.complete(ok({}));
      await expectLater(
        late,
        throwsA(isA<Problem>().having((p) => p.expired, 'expired', true)),
      );
    },
  );
  testWidgets('private screen clears old results during a failed refresh', (
    tester,
  ) async {
    final svc = Service();
    await tester.pumpWidget(MaterialApp(home: Desk(exchange: svc.call)));
    Future<void> tap(String text) async {
      final target = find.text(text);
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();
      expect(target.hitTestable(), findsOneWidget);
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tester.enterText(find.byKey(const Key('address')), home);
    await tap('检查连接');
    await tester.enterText(find.byKey(const Key('account')), 'member');
    await tester.enterText(find.byKey(const Key('password')), 'test');
    await tap('确认地址并登录');
    await tap('我的 BI 大屏');
    await tap('本周销售');
    expect(find.text('已发货'), findsOneWidget);
    svc.missingAudit = true;
    await tap('按当前权限刷新全部卡片');
    expect(find.text('已发货'), findsNothing);
    expect(find.text('42'), findsNothing);
    expect(find.textContaining('审计编号不完整'), findsOneWidget);
  });
  test('only verified numeric columns are eligible for drawing', () async {
    final svc = Service();
    final (w, s) = await signIn(svc);
    final data = svc.record['data'] as Json;
    data['fields'] = ['地区', '数量'];
    data['fields_info'] = [
      {'name': '地区', 'is_numeric': false},
      {'name': '数量', 'is_numeric': true},
    ];
    data['data'] = [
      {'地区': '东', '数量': '100.00'},
      {'地区': '南', '数量': null},
    ];
    final first = await w.ask(s, '订单');
    expect(first.numeric, {1});
    expect(first.cell(0, 1), '100.00');
    expect(first.cell(1, 1), '空值');
    data['fields_info'][1]['name'] = '其他';
    expect((await w.ask(s, '订单')).numeric, isEmpty);
  });
  test('metric confirmation pins the current definition and receipt', () async {
    final svc = Service();
    final (w, s) = await signIn(svc);
    final old = (await w.metrics(s)).single;
    final m = (await w.metrics(s)).single;
    await expectLater(w.ask(s, '', metric: old), throwsA(isA<Problem>()));
    await expectLater(
      w.ask(Source('42', 'other'), '', metric: m),
      throwsA(isA<Problem>()),
    );
    expect(svc.posts, isEmpty);
    svc.record['metric'] = {'id': '77', 'version': 2, 'name': '已支付订单'};
    expect((await w.ask(s, '', metric: m)).audit, 65001);
    expect(svc.posts.single['metric'], {
      'id': '77',
      'version': 2,
      'time_scope': 'all_authorized',
    });
    expect(svc.posts.single['question'], m.label);
    svc.record['metric']['version'] = 3;
    await expectLater(w.ask(s, '', metric: m), throwsA(isA<Problem>()));
  });

  testWidgets('cancel a metric without starting a chat or asking', (
    tester,
  ) async {
    final svc = Service();
    await tester.pumpWidget(MaterialApp(home: Desk(exchange: svc.call)));
    Future<void> press(String label) async {
      final target = find.text(label);
      if (target.evaluate().isEmpty) {
        await tester.scrollUntilVisible(
          target,
          100,
          scrollable: find.byType(Scrollable).first,
          maxScrolls: 12,
        );
      }
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();
      if (target.hitTestable().evaluate().isEmpty) {
        await tester.drag(find.byType(ListView).first, const Offset(0, -160));
        await tester.pumpAndSettle();
      }
      expect(target.hitTestable(), findsOneWidget);
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tester.enterText(find.byKey(const Key('address')), home);
    await press('检查连接');
    await tester.enterText(find.byKey(const Key('account')), 'member');
    await tester.enterText(find.byKey(const Key('password')), 'test');
    await press('确认地址并登录');
    await press('选择已发布指标');
    expect(find.textContaining('全部授权时间'), findsOneWidget);
    await press('取消，返回提问');
    await tester.scrollUntilVisible(
      find.byKey(const Key('question')),
      100,
      scrollable: find.byType(Scrollable).first,
      maxScrolls: 10,
    );
    expect(find.byKey(const Key('question')), findsOneWidget);
    expect(svc.paths.any((p) => p.endsWith('/start')), isFalse);
    expect(svc.posts, isEmpty);
  });
  test(
    'continue only the chosen personal chat without starting a second one',
    () async {
      final svc = Service();
      final (w, s) = await signIn(svc);
      final chat = (await w.recent(s)).single;
      expect(chat.title, '先前订单');
      expect(svc.posts, isEmpty);
      expect((await w.ask(s, '再按地区分组', resume: chat)).audit, 65001);
      expect(svc.posts.single['chat_id'], '321');
      expect(svc.paths.any((p) => p.endsWith('/start')), isFalse);
      await w.recent(s);
      await expectLater(w.ask(s, '旧选择', resume: chat), throwsA(isA<Problem>()));
      expect(svc.posts.length, 1);
      w.logout();
      await expectLater(w.recent(s), throwsA(isA<Problem>()));
    },
  );
  test('only an absent request permits an explicit identical retry', () async {
    final svc = Service()..drop = true;
    final (w, s) = await signIn(svc);
    await expectLater(w.ask(s, '原问题'), throwsA(isA<Problem>()));
    await expectLater(w.retry(), throwsA(isA<Problem>()));
    await expectLater(w.ask(s, '另一问题'), throwsA(isA<Problem>()));
    svc.receipt = 'missing';
    svc.mismatch = true;
    await expectLater(w.checkReceipt(), throwsA(isA<Problem>()));
    expect(w.canRetry, isFalse);
    svc.mismatch = false;
    expect(await w.checkReceipt(), contains('尚未收到'));
    svc.drop = false;
    expect((await w.retry()).audit, 65001);
    expect(svc.posts.length, 2);
    expect(svc.posts.first, svc.posts.last);
    expect(w.hasPending, isFalse);
    expect(svc.paths.where((p) => p.endsWith('/start')).length, 1);
  });
  test(
    'running, completed and interrupted receipts do not repeat a query',
    () async {
      for (final state in ['completed', 'failed', 'interrupted']) {
        final svc = Service()..drop = true;
        final (w, s) = await signIn(svc);
        await expectLater(w.ask(s, '原问题'), throwsA(isA<Problem>()));
        svc.receipt = 'running';
        expect(await w.checkReceipt(), contains('正在处理'));
        expect(w.hasPending, isTrue);
        await expectLater(w.retry(), throwsA(isA<Problem>()));
        svc.receipt = state;
        await w.checkReceipt();
        expect(w.hasPending, isFalse);
        expect(svc.posts.length, 1);
        await expectLater(w.retry(), throwsA(isA<Problem>()));
      }
    },
  );
  test('a receipt cannot move between sessions', () async {
    final svc = Service()..drop = true;
    final (w, s) = await signIn(svc);
    await expectLater(w.ask(s, '原问题'), throwsA(isA<Problem>()));
    w.logout();
    expect(w.hasPending, isFalse);
    await expectLater(w.checkReceipt(), throwsA(isA<Problem>()));
  });
  test(
    'device label and access check stay local to the active sign-in',
    () async {
      final svc = Service();
      final (w, s) = await signIn(svc);
      expect(w.sessionLabel, '01234567');
      expect(await w.checkAccess(s), contains('网关授权'));
      expect(svc.paths.any((p) => p.endsWith('/questions')), isFalse);
      w.logout();
      expect(w.sessionLabel, isEmpty);
      await expectLater(w.checkAccess(s), throwsA(isA<Problem>()));
    },
  );

  test(
    'a legacy server cannot silently grant an unlisted mobile session',
    () async {
      final closed = Completer<void>();
      final w = Workspace(
        home,
        exchange: (uri, token, body) async {
          if (uri.path.endsWith('/healthz'))
            return {'service': 'chatbi', 'status': 'ok', 'version': 'v7.9.0'};
          if (uri.path.endsWith('/login')) return ok({'access_token': 'older'});
          if (uri.path.endsWith('/logout') && token == 'older') {
            closed.complete();
            return ok(true);
          }
          throw StateError('unexpected request');
        },
      );
      await w.inspect();
      await expectLater(w.login('member', 'test'), throwsA(isA<Problem>()));
      await closed.future.timeout(const Duration(seconds: 2));
      expect(w.signedIn, isFalse);
    },
  );
  test(
    'late login is revoked and the old confirmation cannot be reused',
    () async {
      final login = Completer<Json>();
      final released = Completer<void>();
      final w = Workspace(
        home,
        exchange: (uri, token, body) async {
          if (uri.path.endsWith('/healthz'))
            return {'service': 'chatbi', 'status': 'ok', 'version': 'v7.9.0'};
          if (uri.path.endsWith('/login')) return login.future;
          if (uri.path.endsWith('/logout') && token == 'late') {
            released.complete();
            return ok(true);
          }
          throw StateError('unexpected request');
        },
      );
      await w.inspect();
      final result = w.login('member', 'test');
      w.logout();
      login.complete(ok({'access_token': 'late'}));
      await expectLater(result, throwsA(isA<Problem>()));
      await released.future.timeout(const Duration(seconds: 2));
      expect(w.signedIn, false);
      await expectLater(w.login('member', 'test'), throwsA(isA<Problem>()));
    },
  );
  test(
    'the QR address is data, never a credential or an implicit login',
    () async {
      for (final raw in [
        'http://example.org',
        'https://127.0.0.1:8000',
        'https://a:b@host',
        'https://host?token=x',
        'https://host/#bad',
        'https://host/private/../qa',
        'https://host:99999',
        'https://localhost',
        'https://127.1',
        'https://0177.0.0.1',
        'https://0x7f000001',
        'https://2130706433',
        'https://host/%2f',
        'file:///data',
      ]) {
        expect(
          () => enterpriseAddress(raw),
          throwsA(isA<Problem>()),
          reason: raw,
        );
      }
      final svc = Service();
      final w = Workspace(home, exchange: svc.call);
      await expectLater(w.login('a', 'b'), throwsA(isA<Problem>()));
      expect(svc.paths, isEmpty);
    },
  );
  test(
    'a valid audited answer is displayed using only projected fields',
    () async {
      final svc = Service();
      final (w, s) = await signIn(svc);
      final result = await w.ask(s, '订单多少');
      expect(result.rows.single.single, '42');
      expect(result.audit, 65001);
      expect(svc.paths.length, 5);
    },
  );
  test('revoked session drops a late response and a concurrent tap sends no duplicate', () async {
    final svc = Service()..pending = Completer<Json>();
    final (w, s) = await signIn(svc);
    final result = w.ask(s, '问题');
    await Future<void>.delayed(Duration.zero);
    await expectLater(w.ask(s, '问题'), throwsA(isA<Problem>()));
    w.logout();
    svc.pending!.complete(ok(svc.record));
    await expectLater(result, throwsA(isA<Problem>()));
    expect(w.signedIn, false);
    expect(svc.paths.where((p) => p.endsWith('/questions')).length, 1);
  });
  test('cannot show incomplete, unrelated or unaudited responses', () async {
    for (final change in <Json>[
      {'chat_id': '322'},
      {'datasource': '2'},
      {'finish': false},
      {'error': 'internal details'},
      {
        'data': {...answer()['data'] as Json, 'audit_id': 0},
      },
    ]) {
      final svc = Service();
      svc.record.addAll(change);
      final (w, s) = await signIn(svc);
      await expectLater(w.ask(s, '问题'), throwsA(isA<Problem>()));
    }
  });
  testWidgets('manual entry, login, ask, audit, logout', (tester) async {
    final svc = Service();
    await tester.pumpWidget(MaterialApp(home: Desk(exchange: svc.call)));
    Future<void> press(String label) async {
      final target = find.text(label);
      await tester.ensureVisible(target);
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tester.enterText(find.byKey(const Key('address')), home);
    await press('检查连接');
    expect(find.textContaining('example.invalid'), findsOneWidget);
    await tester.enterText(find.byKey(const Key('account')), 'member');
    await tester.enterText(find.byKey(const Key('password')), 'test');
    await press('确认地址并登录');
    await tester.enterText(find.byKey(const Key('question')), '订单多少');
    await press('发送问题');
    await tester.scrollUntilVisible(
      find.textContaining('65001'),
      160,
      scrollable: find.byType(Scrollable).first,
    );
    expect(find.text('42'), findsOneWidget);
    expect(find.textContaining('DO NOT DISPLAY'), findsNothing);
    await press('退出登录');
    expect(find.text('42'), findsNothing);
    expect(find.byKey(const Key('address')), findsOneWidget);
  });
}
