import 'package:agentsql_mobile/monitor.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  Answer result(String n) => Answer(
    9,
    ['sum'],
    [
      [n],
    ],
    false,
    numeric: {0},
    definition: 'approved',
  );
  test(
    'threshold quiet window across midnight and rearm after normal sample',
    () {
      final rule = ThresholdWindow(metricDecimal('12.40')!, 2, 22, 7);
      bool fire(int h, String n) =>
          rule.update(result(n), DateTime(2026, 1, 3, h));
      expect(fire(22, '13'), false);
      expect(fire(1, '13'), false);
      expect(fire(7, '13'), true);
      expect(fire(8, '30'), false);
      expect(fire(9, '12.4'), false);
      expect(fire(10, '13'), false);
      expect(fire(11, '19'), true);
    },
  );
  test('no silent rounding or conversion of missing data to zero', () {
    final rule = ThresholdWindow(
      metricDecimal('9007199254740992.123456789123456789')!,
      1,
      0,
      0,
    );
    expect(
      rule.update(
        result('9007199254740992.123456789123456790'),
        DateTime(2026),
      ),
      true,
    );
    for (final a in [
      Answer(2, ['sum'], [], false),
      Answer(
        2,
        ['sum'],
        [
          ['0'],
        ],
        false,
        numeric: {0},
        nulls: {(0, 0)},
        definition: 'approved',
      ),
      result('NaN'),
      result('1e12'),
      result('12.0000000000000000001'),
      Answer(
        2,
        ['sum'],
        [
          ['0'],
        ],
        true,
        numeric: {0},
        definition: 'approved',
      ),
    ]) {
      expect(() => rule.update(a, DateTime(2026)), throwsA(isA<Problem>()));
    }
  });
}
