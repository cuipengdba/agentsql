import 'monitor.dart';
import 'workspace.dart';

// Only compare the last two completed calendar years, with explicit year metadata.
String summarizeMetric(Answer answer, bool annual, int currentYear) {
  const missing = Problem('未获得完整且可核对的指标数值。');
  if (answer.audit <= 0 || answer.truncated || answer.definition == null)
    throw missing;
  if (!annual) {
    if (scalar(answer) == null) throw missing;
    return '全部授权时间 · ${answer.rows.single.single}';
  }
  if (answer.fields.join(',') != 'dimension,value' ||
      !answer.numeric.contains(1) ||
      answer.nulls.isNotEmpty)
    throw missing;
  final years = <int, String>{};
  for (final row in answer.rows) {
    if (row.length != 2 ||
        !RegExp(r'^[1-9]\d{3}$').hasMatch(row[0]) ||
        metricDecimal(row[1]) == null)
      throw missing;
    final y = int.parse(row.first);
    if (years.containsKey(y)) throw missing;
    years[y] = row[1];
  }
  final a = currentYear - 1, b = currentYear - 2;
  if (!years.containsKey(a) || !years.containsKey(b))
    throw const Problem('最近两个完整年度缺少可见数据，不计算同比。');
  final x = metricDecimal(years[a]!)!, base = metricDecimal(years[b]!)!;
  final values = '$a 年 ${years[a]} · $b 年 ${years[b]}';
  if (base <= BigInt.zero) return '$values\n基期非正，不计算增长率。';
  final delta = x - base;
  final rate = (delta.abs() * BigInt.from(10000) + base ~/ BigInt.two) ~/ base;
  final digits = rate.toString().padLeft(3, '0'), i = digits.length - 2;
  return '$values\n同比 ${delta.isNegative && rate != BigInt.zero ? '-' : ''}${digits.substring(0, i)}.${digits.substring(i)}%';
}
