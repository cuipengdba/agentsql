import 'package:agentsql_mobile/review_desk.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('revoke binds one grant and never retries a lost response', () async {
    int calls = 0;
    Future<Json> send(Uri uri, String? token, Json? body) async {
      Json ok(Json data) => {'code': 0, 'data': data};
      if (uri.path.endsWith('/config'))
        return ok({'mobile_gateway': true, 'mobile_revoke': true});
      if (uri.path.endsWith('/login')) return ok({'token': 'session'});
      if (uri.path.endsWith('/me'))
        return ok({
          'permissions': ['strategy.manage', 'query.execute', 'audit.view'],
        });
      if (uri.path.endsWith('/logout')) return ok({});
      expect(uri.path, '/api/v1/mobile/grants');
      if (body!['action'] == 'revoke') {
        calls++;
        expect(body['id'], 'g1');
        expect(body['receipt'], 'r');
        throw const Problem('response interrupted');
      }
      return ok({
        'id': 'g1',
        'agent': 'a',
        'source': 's',
        'issuer': 'i',
        'expires': 122,
        'used': 0,
        'max': null,
        'revoked': calls > 0,
        if (calls == 0) ...{'issued': 12, 'receipt': 'r'} else 'audit_id': 17,
        'other_candidates': 1,
      });
    }

    final s = ReviewSession('https://gateway.example.invalid', exchange: send);
    await s.inspect();
    await s.login('u', 'stub', '');
    final g = await s.grantStatus('g1');
    await expectLater(
      s.grantStatus('g2', confirmation: g, code: '123456'),
      throwsA(isA<Problem>()),
    );
    expect(calls, 0);
    await expectLater(
      s.grantStatus('g1', confirmation: g, code: '123456'),
      throwsA(isA<Problem>()),
    );
    final status = await s.grantStatus('g1');
    expect(status['revoked'], true);
    expect(status['other_candidates'], 1);
    expect(status['audit_id'], 17);
    expect(calls, 1);
    s.close();
  });
}
