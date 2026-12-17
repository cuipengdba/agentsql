import 'package:agentsql_mobile/review_desk.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test(
    'high risk distinguishes first approval and issuance and stale progress',
    () async {
      int done = 0;
      Future<Json> send(Uri uri, String? token, Json? body) async {
        Json ok(Json data) => {'code': 0, 'data': data};
        if (uri.path.endsWith('/config'))
          return ok({'mobile_gateway': true, 'mobile_decide': true});
        if (uri.path.endsWith('/login')) return ok({'token': 'session'});
        if (uri.path.endsWith('/me'))
          return ok({
            'permissions': ['strategy.manage', 'query.execute'],
          });
        if (uri.path.endsWith('/logout')) return ok({});
        if (body!['action'] == 'inspect')
          return ok({
            'id': 'rx',
            'agent': 'a',
            'source': 's',
            'requester': 'm',
            'ticket': 'OPS-1',
            'table': 'public.orders',
            'risk': 'high',
            'issued': 125,
            'expires': 425,
            'receipt': 'c' * 64,
            'purpose': 'audit',
            'done': done,
            'total': 2,
          });
        if (body['action'] == 'approve') done++;
        return ok({
          'id': 'rx',
          'status': done == 1 ? 'pending' : 'approved',
          'done': done,
          'total': 2,
        });
      }

      final s = ReviewSession(
        'https://gateway.example.invalid',
        exchange: send,
      );
      await s.inspect();
      await s.login('u', 'stub', '');
      const first = Review('rx', 'OPS-1', true, 300, 2, 0);
      final c = await s.inspectReview(first);
      expect(await s.decideReview(c, true, '123456'), contains('待另一名'));
      await expectLater(s.inspectReview(first), throwsA(isA<Problem>()));
      s.close();
      final second = ReviewSession(
        'https://gateway.example.invalid',
        exchange: send,
      );
      await second.inspect();
      await second.login('v', 'stub', '');
      final d = await second.inspectReview(
        const Review('rx', 'OPS-1', true, 280, 2, 1),
      );
      expect(await second.decideReview(d, true, '654321'), contains('待签发'));
      second.close();
    },
  );
}
