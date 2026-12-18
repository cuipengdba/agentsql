import 'package:agentsql_mobile/review_desk.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test(
    'each event inspection reloads audit evidence and rejects scope drift',
    () async {
      int count = 0;
      Future<Json> send(Uri uri, String? token, Json? body) async {
        Json ok(Json data) => {'code': 0, 'data': data};
        if (uri.path.endsWith('/config'))
          return ok({
            'mobile_gateway': true,
            'mobile_revoke': true,
            'mobile_events': true,
          });
        if (uri.path.endsWith('/login')) return ok({'token': 'session'});
        if (uri.path.endsWith('/me'))
          return ok({
            'permissions': ['strategy.manage', 'query.execute', 'audit.view'],
          });
        if (uri.path.endsWith('/logout')) return ok({});
        expect(uri.path, '/api/v1/mobile/events');
        return ok({
          'agent': ++count == 1 ? 'a' : 'b',
          'source': 's',
          'events': 100,
          'denials': 3,
          'high_volume': true,
          'high_denials': true,
          'grants': [
            {'id': 'g', 'expires': 130, 'expired': false},
          ],
          'at': 10,
        });
      }

      final s = ReviewSession(
        'https://gateway.example.invalid',
        exchange: send,
      );
      await s.inspect();
      await s.login('u', 'stub', '');
      expect((await s.events('a', 's'))['denials'], 3);
      await expectLater(s.events('a', 's'), throwsA(isA<Problem>()));
      s.close();
      await expectLater(s.events('a', 's'), throwsA(isA<Problem>()));
      expect(count, 2);
    },
  );
}
