import 'package:agentsql_mobile/review_desk.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test(
    'review confirms the exact task and checks receipt after lost response',
    () async {
      var changed = true, submitted = 0;
      Future<Json> send(Uri uri, String? token, Json? body) async {
        Json ok(Json data) => {'code': 0, 'data': data};
        if (uri.path.endsWith('/config'))
          return ok({'mobile_gateway': true, 'mobile_decide': true});
        if (uri.path.endsWith('/login')) return ok({'token': 'gw'});
        expect(token, 'gw');
        if (uri.path.endsWith('/me'))
          return ok({
            'permissions': ['strategy.manage', 'query.execute'],
          });
        if (uri.path.endsWith('/logout')) return ok({});
        expect(uri.path, '/api/v1/mobile/review');
        expect(body!['id'], 'r1');
        if (body['action'] == 'inspect')
          return ok({
            'id': 'r1',
            'agent': 'a',
            'source': 's',
            'requester': 'u',
            'ticket': changed ? 'OPS-2' : 'OPS-1',
            'table': 'public.orders',
            'risk': 'standard',
            'issued': 121,
            'expires': 425,
            'receipt': 'b' * 64,
            'purpose': 'audit',
            'done': 0,
            'total': 1,
          });
        if (body['action'] == 'status') {
          expect(body.containsKey('code'), isFalse);
          return ok({'id': 'r1', 'status': 'approved', 'done': 1, 'total': 1});
        }
        submitted++;
        expect(body['receipt'], 'b' * 64);
        expect(body['action'], 'approve');
        throw const Problem('network');
      }

      final s = ReviewSession(
        'https://gateway.example.invalid',
        exchange: send,
      );
      await s.inspect();
      await s.login('u', 'test', '');
      const row = Review('r1', 'OPS-1', false, 304, 1, 0);
      await expectLater(s.inspectReview(row), throwsA(isA<Problem>()));
      changed = false;
      final c = await s.inspectReview(row);
      await expectLater(s.decideReview(c, true, '1'), throwsA(isA<Problem>()));
      expect(submitted, 0);
      await expectLater(
        s.decideReview(c, true, '123456'),
        throwsA(isA<Problem>()),
      );
      expect(await s.readDecision(row.id), contains('待签发'));
      expect(submitted, 1);
      s.close();
    },
  );
}
