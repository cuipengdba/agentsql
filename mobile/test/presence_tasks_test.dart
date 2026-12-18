import 'package:agentsql_mobile/review_desk.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test(
    'fixed table presence, exact preview, ambiguous receipt and session close',
    () async {
      final t = {
        'template': 'tpl',
        'agent': 'a',
        'source': 'd',
        'table': 'public.orders',
      };
      var changed = false, lost = false, calls = 0;
      Future<Json> send(Uri uri, String? token, Json? body) async {
        Json ok(Json data) => {'code': 0, 'data': data};
        if (uri.path.endsWith('config'))
          return ok({'mobile_gateway': true, 'mobile_tasks': true});
        if (uri.path.endsWith('login')) return ok({'token': 'gateway'});
        expect(token, 'gateway');
        if (uri.path.endsWith('me'))
          return ok({
            'permissions': ['query.execute'],
          });
        if (uri.path.endsWith('logout')) return ok({});
        if (uri.path.endsWith('tasks'))
          return ok({
            'items': [t],
          });
        if (uri.path.endsWith('preview')) {
          expect(body!.keys.toSet(), {
            'template',
            'purpose',
            'ticket',
            'minutes',
          });
          return ok({
            ...t,
            if (changed) 'source': 'wrong',
            'input': {...body, 'issued': 1000, 'proof': 'a' * 64},
            'expires': 1300,
            'risk': 'standard',
            'max_uses': 1,
            'approvals': 1,
          });
        }
        expect(uri.path.endsWith('submit'), isTrue);
        calls++;
        expect(body!['proof'], 'a' * 64);
        return ok({
          'id': 'task-1',
          'ticket': lost ? 'WRONG-2' : 'QA-1',
          'status': 'pending',
        });
      }

      final s = ReviewSession(
        'https://gateway.example.invalid',
        exchange: send,
      );
      await s.inspect();
      await s.login('u', 'pw', '');
      expect(s.canReview, isFalse);
      final opt = (await s.presenceOptions()).single;
      expect(opt.table, 'public.orders');
      await expectLater(
        s.previewPresence(opt, 'abc', 'check', 5),
        throwsA(isA<Problem>()),
      );
      changed = true;
      await expectLater(
        s.previewPresence(opt, 'QA-1', 'check', 5),
        throwsA(isA<Problem>()),
      );
      expect(calls, 0);
      changed = false;
      final p = await s.previewPresence(opt, 'QA-1', 'check', 5);
      expect(await s.submitPresence(p), 'task-1');
      lost = true;
      await expectLater(s.submitPresence(p), throwsA(isA<Problem>()));
      s.close();
      await expectLater(s.submitPresence(p), throwsA(isA<Problem>()));
      expect(calls, 2);
    },
  );
}
