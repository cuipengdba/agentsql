import 'package:agentsql_mobile/managed.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:agentsql_mobile/main.dart' as app;
import 'package:material_ui/material_ui.dart';

void main() {
  testWidgets(
    'managed host is locked, gateway can be hidden and a new hold blocks entry',
    (tester) async {
      final channel =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      String ring = 'pilot';
      channel.setMockMethodCallHandler(managedChannel, (call) async {
        expect(call.method, 'read');
        return {
          'agentsql_ask': 'https://bi.example.invalid',
          'agentsql_floor': 72005,
          'agentsql_ring': ring,
        };
      });
      addTearDown(() => channel.setMockMethodCallHandler(managedChannel, null));
      await tester.pumpWidget(
        ManagedLaunch((policy) => app.AgentSQL(policy: policy)),
      );
      await tester.pumpAndSettle();
      expect(find.text('扫描企业地址二维码'), findsNothing);
      expect(find.text('独立登录安全网关'), findsNothing);
      final address = tester.widget<TextField>(
        find.byKey(const Key('address')),
      );
      expect(address.enabled, false);
      expect(address.controller!.text, 'https://bi.example.invalid/');
      ring = 'hold';
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
      await tester.pumpAndSettle();
      expect(find.text('重新读取企业配置'), findsOneWidget);
      expect(find.byKey(const Key('address')), findsNothing);
    },
  );
  test(
    'managed deployment accepts separate HTTPS endpoints and fails closed',
    () {
      const active = {
        'agentsql_ask': 'https://bi.example.invalid',
        'agentsql_gateway': 'https://gw.example.invalid',
        'agentsql_floor': 72005,
        'agentsql_ring': 'pilot',
      };
      final p = ClientPolicy.parse(active)!;
      expect(p.gateway, 'https://gw.example.invalid/');
      expect(p.ask, 'https://bi.example.invalid/');
      expect(ClientPolicy.parse({}), isNull);
      for (final patch in [
        {'agentsql_ask': 'http://bi.example.invalid'},
        {'agentsql_gateway': 'https://bi.example.invalid/'},
        {'agentsql_floor': 72006},
        {'agentsql_ring': 'hold'},
        {'password': 'bad'},
        {'agentsql_floor': '72005'},
        {'agentsql_ask': 'https://user@bi.example.invalid'},
      ]) {
        expect(
          () => ClientPolicy.parse({...active, ...patch}),
          throwsA(anything),
        );
      }
      expect(
        ClientPolicy.parse({...active, 'agentsql_gateway': ''})!.gateway,
        isEmpty,
      );
    },
  );
}
