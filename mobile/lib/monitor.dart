import 'dart:async';

import 'package:material_ui/material_ui.dart';

import 'workspace.dart';

// Fixed-scale decimal comparison avoids a double conversion for financial values.
BigInt? metricDecimal(String text) {
  final m = RegExp(r'^(-?)([0-9]{1,38})(?:\.([0-9]{1,18}))?$').firstMatch(text);
  if (m == null) return null;
  return BigInt.parse('${m[1]}${m[2]}${(m[3] ?? '').padRight(18, '0')}');
}

BigInt? scalar(Answer a) {
  if (a.truncated ||
      a.fields.length != 1 ||
      a.rows.length != 1 ||
      a.rows[0].length != 1 ||
      !a.numeric.contains(0) ||
      a.nulls.isNotEmpty ||
      a.audit <= 0 ||
      a.definition == null)
    return null;
  return metricDecimal(a.rows[0][0]);
}

class ThresholdWindow {
  ThresholdWindow(this.limit, this.streak, this.quietFrom, this.quietUntil);
  final BigInt limit;
  final int streak, quietFrom, quietUntil;
  int count = 0;
  bool sent = false;
  bool update(Answer a, DateTime at) {
    final value = scalar(a);
    if (value == null) throw const Problem('指标未返回单个可核对数值，已停止。');
    if (value <= limit) {
      count = 0;
      sent = false;
      return false;
    }
    count++;
    final h = at.hour;
    final quiet = quietFrom < quietUntil
        ? h >= quietFrom && h < quietUntil
        : quietFrom > quietUntil && (h >= quietFrom || h < quietUntil);
    if (count < streak || quiet || sent) return false;
    sent = true;
    return true;
  }
}

class Monitor extends StatefulWidget {
  const Monitor(this.workspace, this.source, this.metric, {super.key});
  final Workspace workspace;
  final Source source;
  final PublishedMetric metric;
  @override
  State<Monitor> createState() => _MonitorState();
}

class _MonitorState extends State<Monitor> with WidgetsBindingObserver {
  final field = TextEditingController();
  Timer? timer;
  ThresholdWindow? rule;
  int minutes = 5,
      requiredCount = 1,
      from = 22,
      until = 7,
      left = 0,
      generation = 0;
  String status = '';
  bool waiting = false;
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  void stop(String message) {
    generation++;
    timer?.cancel();
    rule = null;
    field.clear();
    status = message;
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    stop('');
    field.dispose();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (mounted && state != AppLifecycleState.resumed)
      setState(() => stop('离开前台，订阅已停止。'));
  }

  Future<void> sample(int seq) async {
    if (!mounted || seq != generation || rule == null || waiting) return;
    setState(() {
      waiting = true;
      left--;
      status = '正在核对指标…';
    });
    try {
      final a = await widget.workspace.ask(
        widget.source,
        widget.metric.label,
        metric: widget.metric,
      );
      if (!mounted || seq != generation) return;
      final alert = rule!.update(a, DateTime.now());
      final note = alert
          ? '指标超过阈值，请核查 · 审计 #${a.audit}'
          : '本次已核对 · 审计 #${a.audit}';
      if (left == 0) {
        stop('$note\n本轮已结束。');
        return;
      }
      status = note;
      timer = Timer(Duration(minutes: minutes), () => sample(seq));
    } catch (_) {
      if (mounted && seq == generation) stop('无法核对授权、版本或指标值，已停订。请返回检查口径和查询回执。');
    } finally {
      if (mounted)
        setState(() {
          waiting = false;
        });
    }
  }

  void start() {
    final limit = metricDecimal(field.text.trim());
    if (limit == null) {
      setState(() => status = '请填写十进制数，最多 38 位整数和 18 位小数。');
      return;
    }
    rule = ThresholdWindow(limit, requiredCount, from, until);
    left = 6;
    unawaited(sample(++generation));
  }

  Widget choose(
    String title,
    int v,
    List<int> values,
    ValueChanged<int> apply,
  ) => DropdownButtonFormField<int>(
    initialValue: v,
    decoration: InputDecoration(labelText: title),
    items: values
        .map((x) => DropdownMenuItem(value: x, child: Text('$x')))
        .toList(),
    onChanged: (x) {
      if (x != null) setState(() => apply(x));
    },
  );
  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: const Text('前台指标订阅')),
    body: SafeArea(
      child: ListView(
        padding: const EdgeInsets.all(20),
        children: [
          Text(
            widget.metric.label,
            style: Theme.of(context).textTheme.titleLarge,
          ),
          const SizedBox(height: 12),
          const Text(
            '仅限单个数值。按本人权限立即问数并记录历史，最多 6 次。超出阈值时在本页提醒一次，恢复后重新计数。静默期间照常核对，相同时刻表示不静默。退出本页或切换后台即停，不推送。',
          ),
          if (rule == null && !waiting) ...[
            TextField(
              controller: field,
              decoration: const InputDecoration(labelText: '大于此值时触发'),
            ),
            choose('间隔（分钟）', minutes, [5, 15, 30], (v) => minutes = v),
            choose('连续超限窗口（次）', requiredCount, [
              1,
              2,
              3,
            ], (v) => requiredCount = v),
            choose(
              '静默起点（本地小时）',
              from,
              List.generate(24, (i) => i),
              (v) => from = v,
            ),
            choose(
              '静默终点（本地小时）',
              until,
              List.generate(24, (i) => i),
              (v) => until = v,
            ),
            FilledButton(onPressed: start, child: const Text('确认订阅并核对')),
          ] else if (rule != null) ...[
            Text(
              '大于 ${field.text} · 连续 $requiredCount 次 · 间隔 $minutes 分钟 · 剩余 $left 次',
            ),
            OutlinedButton(
              onPressed: () => setState(() => stop('已停订。已发出的请求可能仍会记入历史。')),
              child: const Text('立即停订'),
            ),
          ],
          if (waiting) const LinearProgressIndicator(),
          Semantics(liveRegion: true, child: Text(status)),
        ],
      ),
    ),
  );
}
