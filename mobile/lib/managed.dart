import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'workspace.dart';

const managedChannel = MethodChannel('cn.agentsql.mobile/managed');
const clientBuild = 72006;

class ClientPolicy {
  const ClientPolicy(this.ask, this.gateway, this.ring);
  final String ask, gateway, ring;
  static ClientPolicy? parse(Map<Object?, Object?> input) {
    if (input.isEmpty) return null;
    const fields = {
      'agentsql_ask',
      'agentsql_gateway',
      'agentsql_floor',
      'agentsql_ring',
    };
    if (!input.keys.every(fields.contains)) throw const FormatException();
    final floor = input['agentsql_floor'],
        group = input['agentsql_ring'],
        url = input['agentsql_ask'],
        admin = input['agentsql_gateway'] ?? '';
    if (floor is! int ||
        floor < 70000 ||
        floor > clientBuild ||
        group is! String ||
        !{'pilot', 'wave', 'stable'}.contains(group) ||
        url is! String ||
        admin is! String)
      throw const FormatException();
    final base = enterpriseAddress(url).toString();
    final gateway = admin.isEmpty ? '' : enterpriseAddress(admin).toString();
    if (gateway == base) throw const FormatException();
    return ClientPolicy(base, gateway, group);
  }

  String get fingerprint => '${ask.length}:$ask|$gateway|$ring';
}

// A managed value never falls back to a manually typed host on failure.
class ManagedLaunch extends StatefulWidget {
  const ManagedLaunch(this.buildApp, {super.key});
  final Widget Function(ClientPolicy?) buildApp;
  @override
  State<ManagedLaunch> createState() => _ManagedLaunchState();
}

class _ManagedLaunchState extends State<ManagedLaunch>
    with WidgetsBindingObserver {
  int epoch = 0;
  ClientPolicy? policy;
  bool ready = false, failed = false;
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    load();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) load();
  }

  Future<void> load() async {
    final tick = ++epoch;
    try {
      final data = await managedChannel
          .invokeMapMethod<Object?, Object?>('read')
          .timeout(const Duration(seconds: 5));
      if (data == null) throw const FormatException();
      final next = ClientPolicy.parse(data);
      if (!mounted || tick != epoch) return;
      setState(() {
        policy = next;
        ready = true;
        failed = false;
      });
    } catch (_) {
      if (mounted && tick == epoch)
        setState(() {
          failed = true;
          ready = false;
          policy = null;
        });
    }
  }

  @override
  Widget build(BuildContext context) => ready
      ? KeyedSubtree(
          key: ValueKey(policy?.fingerprint),
          child: widget.buildApp(policy),
        )
      : MaterialApp(
          debugShowCheckedModeBanner: false,
          home: Scaffold(
            body: SafeArea(
              child: Center(
                child: failed
                    ? Padding(
                        padding: const EdgeInsets.all(28),
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            const Text('无法使用当前企业配置。请确认分组、地址和最低版本，或联系管理员更新客户端。'),
                            TextButton(
                              onPressed: load,
                              child: const Text('重新读取企业配置'),
                            ),
                          ],
                        ),
                      )
                    : const CircularProgressIndicator(),
              ),
            ),
          ),
        );
}
