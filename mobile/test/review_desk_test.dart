import 'dart:async';

import 'package:agentsql_mobile/review_desk.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class Fixture {
  bool approved = true;
  bool mfa = false;
  bool invalid = false;
  int inboxCalls = 0;
  Completer<Json>? delayed;
  final routes = <String>[];
  Future<Json> call(Uri uri, String? token, Json? body) async {
    expect(uri.origin, 'https://gateway.example.invalid');
    expect(uri.query, isEmpty);
    expect(uri.path.startsWith('/api/v1/'), isTrue);
    routes.add(uri.path);
    Json ok(Json data) => {'code': 0, 'data': data};
    if (uri.path == '/api/v1/auth/config') {
      expect(token, isNull);
      return ok({'mobile_gateway': true});
    }
    if (uri.path == '/api/v1/auth/login') {
      expect(token, isNull);
      expect(body!['username'], 'reviewer');
      if (mfa) return ok({'mfa_required': true, 'challenge_token': 'A' * 43});
      return ok({
        'token': 'short-lived-gateway',
        'refresh_token': 'never-send',
      });
    }
    if (uri.path == '/api/v1/auth/mfa/verify') {
      expect(token, isNull);
      expect(body!.keys.toSet(), {'challenge_token', 'code'});
      return ok({'token': 'short-lived-gateway'});
    }
    expect(token, 'short-lived-gateway');
    if (uri.path == '/api/v1/auth/me')
      return ok({
        'permissions': ['query.execute', if (approved) 'strategy.manage'],
      });
    if (uri.path == '/api/v1/auth/logout') return ok({});
    expect(uri.path, '/api/v1/mobile/review-inbox');
    expect(body, isNull);
    inboxCalls++;
    if (delayed != null) return delayed!.future;
    return ok({
      'items': [
        {
          'id': 'review-1',
          'ticket_reference': 'QA-01',
          'risk_level': 'high',
          'remaining_seconds': invalid ? 0 : 78,
          'required_approvals': 2,
          'completed_approvals': 1,
        },
      ],
      'more': false,
    });
  }
}

void main() {
  const home = 'https://gateway.example.invalid';
  test('independent login and MFA, role loss, no fallback to Q&A', () async {
    final f = Fixture()..mfa = true;
    final s = ReviewSession(home, exchange: f.call);
    await expectLater(
      s.login('reviewer', 'fixture', ''),
      throwsA(isA<Problem>()),
    );
    await s.inspect();
    await s.login('reviewer', 'fixture', '');
    expect(s.needsMfa, isTrue);
    await expectLater(s.inbox(), throwsA(isA<Problem>()));
    await s.verify('123456');
    expect((await s.inbox()).rows.single.ticket, 'QA-01');
    f.invalid = true;
    await expectLater(s.inbox(), throwsA(isA<Problem>()));
    final delayed = f.delayed = Completer<Json>();
    final pending = s.inbox();
    s.close();
    delayed.complete({
      'code': 0,
      'data': {'items': [], 'more': false},
    });
    await expectLater(pending, throwsA(isA<Problem>()));
    expect(f.routes.last, '/api/v1/auth/logout');
  });
  for (final allowed in [true, false]) {
    testWidgets('a visible review inbox requires both permissions: $allowed', (
      tester,
    ) async {
      final f = Fixture()..approved = allowed;
      await tester.pumpWidget(MaterialApp(home: ReviewDesk(exchange: f.call)));
      await tester.enterText(find.byType(TextField).first, home);
      await tester.tap(find.text('核对网关'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField).at(1), 'reviewer');
      await tester.enterText(find.byType(TextField).last, 'fixture');
      await tester.tap(find.text('登录网关'));
      await tester.pumpAndSettle();
      expect(f.inboxCalls, allowed ? 1 : 0);
      expect(find.text('待我审批'), allowed ? findsOneWidget : findsNothing);
      expect(find.text('工单 QA-01'), allowed ? findsOneWidget : findsNothing);
      if (allowed) {
        expect(find.text('高风险'), findsOneWidget);
        await tester.pump(const Duration(seconds: 61));
        expect(find.text('工单 QA-01'), findsNothing);
      }
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpAndSettle();
    });
  }
}
