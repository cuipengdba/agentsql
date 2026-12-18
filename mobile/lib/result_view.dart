import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import 'workspace.dart';

const _ink = Color(0xff102d44),
    _teal = Color(0xff007b72),
    _grey = Color(0xff4d6777),
    _line = Color(0xffd8e5ea);
const _note = TextStyle(color: _grey, height: 1.5, fontSize: 13);

enum Visual { value, bars, trend, table }

// A chart is an optional view of complete data. Exact values always come from
// the original cells. Metadata, never a numeric-looking identifier, picks y.
class ChartPlan {
  const ChartPlan(this.kind, [this.values = const []]);
  final Visual kind;
  final List<double> values;
  static ChartPlan forResult(Answer a) {
    const table = ChartPlan(Visual.table);
    if (a.truncated || a.rows.isEmpty) return table;
    if (a.fields.any(
      (field) =>
          RegExp(
            r'(?:^|[_\s-])id$|(?:编号|标识|编码|序号|号码|手机号|主键|代码)$',
            caseSensitive: false,
          ).hasMatch(field.trim()) ||
          RegExp(r'(?:ID|Id)$').hasMatch(field.trim()),
    ))
      return table;
    if (a.fields.length == 1 && a.rows.length == 1)
      return const ChartPlan(Visual.value);
    if (a.fields.length != 2 ||
        a.rows.length < 2 ||
        a.rows.length > 12 ||
        a.numeric.length != 1 ||
        !a.numeric.contains(1) ||
        a.nulls.isNotEmpty)
      return table;
    final labels = <String>{}, values = <double>[], days = <DateTime>[];
    for (final row in a.rows) {
      final x = row[0].trim(), raw = row[1];
      if (x.isEmpty ||
          !labels.add(x) ||
          raw.length > 32 ||
          !RegExp(r'^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?$').hasMatch(raw) ||
          raw.replaceAll(RegExp(r'[^0-9]'), '').length > 15)
        return table;
      final value = double.tryParse(raw);
      if (value == null || !value.isFinite) return table;
      values.add(value);
      if (RegExp(r'^\d{4}-\d\d-\d\d$').hasMatch(x)) {
        final day = DateTime.tryParse('${x}T00:00:00Z');
        if (day == null || !day.toIso8601String().startsWith(x)) return table;
        days.add(day);
      }
    }
    if (days.isEmpty) {
      if (labels.every((x) => num.tryParse(x) != null)) return table;
      return ChartPlan(Visual.bars, values);
    }
    if (days.length != values.length) return table;
    final step = days[1].difference(days[0]);
    if (step.inDays <= 0) return table;
    for (var i = 2; i < days.length; i++) {
      if (days[i].difference(days[i - 1]) != step) return table;
    }
    return ChartPlan(Visual.trend, values);
  }
}

class ResultView extends StatefulWidget {
  const ResultView(this.answer, {required this.title, super.key});
  final Answer answer;
  final String title;
  @override
  State<ResultView> createState() => _ResultViewState();
}

class _ResultViewState extends State<ResultView> {
  int point = 0, page = 0;
  int? detailRow, detailColumn;
  bool table = false;
  static const pageSize = 8;
  @override
  void didUpdateWidget(ResultView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(widget.answer, oldWidget.answer)) {
      point = page = 0;
      detailRow = detailColumn = null;
      table = false;
    }
  }

  Widget plot(Answer a, ChartPlan plan) {
    final trend = plan.kind == Visual.trend;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          a.fields[1],
          style: const TextStyle(color: _ink, fontWeight: FontWeight.w700),
        ),
        Text('${a.fields.first} · ${a.cell(point, 0)}', style: _note),
        Text(
          a.cell(point, 1),
          key: const Key('point-value'),
          style: const TextStyle(
            fontSize: 24,
            fontWeight: FontWeight.w700,
            color: _teal,
          ),
        ),
        const SizedBox(height: 8),
        LayoutBuilder(
          builder: (context, box) {
            final width = math.max(box.maxWidth, plan.values.length * 54.0);
            return SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: SizedBox(
                width: width,
                child: Column(
                  children: [
                    SizedBox(
                      height: 132,
                      child: CustomPaint(
                        painter: _Plot(plan, point),
                        child: Row(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            for (final i in a.rows.asMap().keys)
                              Expanded(
                                child: Semantics(
                                  button: true,
                                  selected: i == point,
                                  label:
                                      '${a.cell(i, 0)}，${a.fields[1]} ${a.cell(i, 1)}',
                                  child: GestureDetector(
                                    key: ValueKey('point-$i'),
                                    behavior: HitTestBehavior.opaque,
                                    onTap: () => setState(() => point = i),
                                  ),
                                ),
                              ),
                          ],
                        ),
                      ),
                    ),
                    Row(
                      children: [
                        for (final i in a.rows.asMap().keys)
                          Expanded(
                            child: Text(
                              trend ? a.cell(i, 0).substring(5) : a.cell(i, 0),
                              textAlign: TextAlign.center,
                              overflow: TextOverflow.ellipsis,
                              maxLines: 1,
                              style: TextStyle(
                                fontWeight: i == point
                                    ? FontWeight.bold
                                    : FontWeight.normal,
                                color: i == point ? _teal : _grey,
                                fontSize: 12,
                              ),
                            ),
                          ),
                      ],
                    ),
                  ],
                ),
              ),
            );
          },
        ),
        const SizedBox(height: 10),
        Text(
          trend ? '按日期等间隔展示。点选日期上方区域查看原值。' : '按原始顺序展示。点选柱形区域查看原值。',
          style: _note,
        ),
      ],
    );
  }

  Widget grid(Answer a) {
    final start = page * pageSize,
        end = math.min(a.rows.length, start + pageSize);
    Widget column(int col, double width) {
      return SizedBox(
        width: width,
        child: Column(
          children: [
            for (var row = start - 1; row < end; row++)
              InkWell(
                onTap: () => setState(() {
                  detailRow = row < start ? null : row;
                  detailColumn = col;
                }),
                child: Container(
                  key: ValueKey('cell-$row-$col'),
                  height: 50,
                  alignment: col == 0
                      ? Alignment.centerLeft
                      : Alignment.centerRight,
                  padding: const EdgeInsets.symmetric(horizontal: 9),
                  decoration: BoxDecoration(
                    color: row < start
                        ? const Color(0xffe8f4f2)
                        : (col == 0 ? const Color(0xfff3f7fa) : Colors.white),
                    border: const Border(bottom: BorderSide(color: _line)),
                  ),
                  child: Text(
                    row < start ? a.fields[col] : a.cell(row, col),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      color: a.nulls.contains((row, col)) ? _grey : _ink,
                      fontWeight: row < start
                          ? FontWeight.bold
                          : FontWeight.normal,
                    ),
                  ),
                ),
              ),
          ],
        ),
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          a.fields.length > 1 ? '首列固定 · 横向滑动看更多列 · 点选查看全文' : '点选查看全文',
          style: _note,
        ),
        const SizedBox(height: 8),
        LayoutBuilder(
          builder: (context, box) {
            if (a.fields.length == 1) return column(0, box.maxWidth);
            final fixed = math.min(box.maxWidth * .42, 150.0);
            final width = math.max(
              140.0,
              (box.maxWidth - fixed) / (a.fields.length - 1),
            );
            return Row(
              children: [
                column(0, fixed),
                Expanded(
                  child: SingleChildScrollView(
                    key: const Key('other-columns'),
                    scrollDirection: Axis.horizontal,
                    child: Row(
                      children: [
                        for (var i = 1; i < a.fields.length; i++)
                          column(i, width),
                      ],
                    ),
                  ),
                ),
              ],
            );
          },
        ),
        if (detailColumn case final col?) ...[
          const SizedBox(height: 8),
          Text(a.fields[col], style: _note),
          if (detailRow case final row?)
            Text(
              '第 ${row + 1} 行 · ${a.cell(row, col)}',
              key: const Key('cell-value'),
            ),
        ],
        if (a.rows.length > pageSize)
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              IconButton(
                tooltip: '上一页',
                onPressed: page == 0
                    ? null
                    : () => setState(() {
                        page--;
                        detailColumn = null;
                      }),
                icon: const Icon(Icons.chevron_left),
              ),
              Text('${start + 1}–$end / ${a.rows.length}', style: _note),
              IconButton(
                tooltip: '下一页',
                onPressed: end >= a.rows.length
                    ? null
                    : () => setState(() {
                        page++;
                        detailColumn = null;
                      }),
                icon: const Icon(Icons.chevron_right),
              ),
            ],
          ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final a = widget.answer, plan = ChartPlan.forResult(a);
    final hasPlot = plan.kind == Visual.bars || plan.kind == Visual.trend;
    return Container(
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(18),
        border: Border.all(color: _line),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            widget.title,
            style: const TextStyle(
              color: _ink,
              fontSize: 16,
              fontWeight: FontWeight.bold,
            ),
          ),
          if (a.definition != null)
            Text('已发布口径 · ${a.definition}', style: _note),
          const SizedBox(height: 12),
          if (a.truncated)
            const Text(
              '仅返回部分数据，不能作为完整总额。请缩小查询范围。',
              style: TextStyle(color: Color(0xff935515)),
            ),
          if (a.rows.isEmpty)
            const Text('没有匹配的数据。')
          else if (plan.kind == Visual.value) ...[
            Text(a.fields.first, style: _note),
            Text(
              a.cell(0, 0),
              style: const TextStyle(
                fontSize: 30,
                fontWeight: FontWeight.w700,
                color: _teal,
              ),
            ),
          ] else ...[
            if (hasPlot)
              Wrap(
                alignment: WrapAlignment.spaceBetween,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    table
                        ? '数据明细'
                        : plan.kind == Visual.trend
                        ? '趋势图'
                        : '柱状图',
                    style: _note,
                  ),
                  TextButton(
                    onPressed: () => setState(() => table = !table),
                    child: Text(table ? '查看图表' : '查看明细'),
                  ),
                ],
              ),
            if (hasPlot && !table) plot(a, plan) else grid(a),
          ],
          const Divider(height: 28),
          Text('已接收 ${a.rows.length} 行  ·  审计 #${a.audit}', style: _note),
        ],
      ),
    );
  }
}

class _Plot extends CustomPainter {
  const _Plot(this.plan, this.point);
  final ChartPlan plan;
  final int point;
  @override
  void paint(Canvas canvas, Size size) {
    final v = plan.values;
    final lo = math.min(0.0, v.reduce(math.min)),
        hi = math.max(0.0, v.reduce(math.max));
    final step = size.width / v.length;
    double y(double value) => hi == lo
        ? size.height / 2
        : 8 + (size.height - 16) * (hi - value) / (hi - lo);
    final baseline = y(0);
    final pen = Paint()
      ..color = _line
      ..strokeWidth = 1;
    canvas.drawLine(Offset(0, baseline), Offset(size.width, baseline), pen);
    Offset? last;
    for (final (i, n) in v.indexed) {
      final pt = Offset(step * (i + .5), y(n));
      if (plan.kind == Visual.bars) {
        pen.color = i == point ? _teal : const Color(0xff86c2bc);
        final half = math.min(step * .27, 18.0);
        if (n == 0) {
          canvas.drawCircle(pt, 3, pen);
        } else {
          canvas.drawRect(
            Rect.fromLTRB(
              pt.dx - half,
              math.min(pt.dy, baseline),
              pt.dx + half,
              math.max(pt.dy, baseline),
            ),
            pen,
          );
        }
      } else {
        pen
          ..color = _teal
          ..strokeWidth = 2;
        if (last != null) canvas.drawLine(last, pt, pen);
        canvas.drawCircle(pt, i == point ? 6 : 3, pen);
        if (i == point) canvas.drawCircle(pt, 2, pen..color = Colors.white);
      }
      last = pt;
    }
  }

  @override
  bool shouldRepaint(_Plot old) => old.point != point || old.plan != plan;
}
