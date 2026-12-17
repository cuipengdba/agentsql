import 'package:agentsql_mobile/result_view.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

Answer sample(
  List<List<String>> rows, {
  bool truncated = false,
  Set<int> numeric = const {1},
}) => Answer(81, ['区域', '金额（元）'], rows, truncated, numeric: numeric);
void main() {
  test('only complete series with confirmed numeric metadata qualify', () {
    final rows = [
      ['华东', '1.20'],
      ['华北', '-4.50'],
    ];
    expect(ChartPlan.forResult(sample(rows)).kind, Visual.bars);
    expect(
      ChartPlan.forResult(Answer(82, ['区域', '订单编号'], rows, false, numeric: {1}))
          .kind,
      Visual.table,
    );
    expect(
      ChartPlan.forResult(
        sample([
          ['1', '5'],
          ['2', '6'],
        ]),
      ).kind,
      Visual.table,
    );
    expect(ChartPlan.forResult(sample(rows, numeric: {})).kind, Visual.table);
    expect(
      ChartPlan.forResult(sample(rows, truncated: true)).kind,
      Visual.table,
    );
    for (final x in ['1%', '900719925474099312345', '—', 'NaN', '1e99', '']) {
      expect(
        ChartPlan.forResult(
          sample([
            ['华东', x],
            ['华北', '4'],
          ]),
        ).kind,
        Visual.table,
      );
    }
    expect(
      ChartPlan.forResult(
        sample([
          ['2026-02-01', '0'],
          ['2026-02-02', '1'],
        ]),
      ).kind,
      Visual.trend,
    );
    expect(
      ChartPlan.forResult(
        sample([
          ['2026-02-01', '0'],
          ['2026-02-03', '1'],
          ['2026-02-04', '2'],
        ]),
      ).kind,
      Visual.table,
    );
    expect(
      ChartPlan.forResult(
        sample([
          ['东', '1'],
          ['东', '3'],
        ]),
      ).kind,
      Visual.table,
    );
    expect(
      ChartPlan.forResult(
        Answer(
          81,
          ['人数'],
          [
            ['10'],
          ],
          true,
        ),
      ).kind,
      Visual.table,
    );
  });
  testWidgets('tap a bar for original digits then show source rows', (
    tester,
  ) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: ResultView(
            sample([
              ['华东', '12.10'],
              ['华北', '-4.500'],
            ]),
            title: '销售额',
          ),
        ),
      ),
    );
    expect(find.text('柱状图'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('point-1')));
    await tester.pumpAndSettle();
    expect(find.text('-4.500'), findsOneWidget);
    expect(find.text('金额（元）'), findsOneWidget);
    await tester.tap(find.text('查看明细'));
    await tester.pumpAndSettle();
    expect(find.text('12.10'), findsOneWidget);
    expect(find.textContaining('#81'), findsOneWidget);
  });
  testWidgets(
    'wide result pins first column, preserves long values, null and truncation',
    (tester) async {
      const exact = '12345678901234567890.000000005';
      final a = Answer(
        86,
        ['区域', '数值', '其他', '预算（元）', '状态'],
        [
          ['华南', '—', 'x', exact, '核对'],
        ],
        true,
        nulls: {(0, 1)},
      );
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SizedBox(width: 360, child: ResultView(a, title: '预算')),
          ),
        ),
      );
      expect(find.text('空值'), findsOneWidget);
      expect(find.textContaining('部分数据'), findsOneWidget);
      final label = find.text('华南'), first = tester.getTopLeft(label);
      await tester.drag(
        find.byKey(const Key('other-columns')),
        const Offset(-450, 0),
      );
      await tester.pumpAndSettle();
      expect(tester.getTopLeft(label), first);
      final cell = find.byKey(const ValueKey('cell-0-3'));
      await tester.ensureVisible(cell);
      await tester.pumpAndSettle();
      expect(cell.hitTestable(), findsOneWidget);
      await tester.tap(cell);
      await tester.pumpAndSettle();
      expect(find.textContaining('第 1 行 · $exact'), findsOneWidget);
    },
  );
}
