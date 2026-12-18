import 'package:agentsql_mobile/brief.dart';
import 'package:agentsql_mobile/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  Answer yearly(List<List<String>> rows) => Answer(
    1,
    ['dimension', 'value'],
    rows,
    false,
    numeric: {1},
    definition: 'approved',
  );
  test('complete calendar years, exact half-up and no invented base', () {
    String diff(String a, String b) => summarizeMetric(
      yearly([
        ['2024', b],
        ['2026', '3300'],
        ['2025', a],
      ]),
      true,
      2026,
    );
    expect(diff('1.11115', '1'), contains('11.12%'));
    expect(diff('90', '100'), contains('-10.00%'));
    expect(diff('1', '0'), isNot(contains('%')));
    expect(diff('7', '-3'), isNot(contains('%')));
    for (final rows in [
      [
        ['2024', '4'],
      ],
      [
        ['2024', '4'],
        ['2025', '6'],
        ['2025', '7'],
      ],
      [
        ['2025', '1e5'],
        ['2024', '1'],
      ],
    ]) {
      expect(
        () => summarizeMetric(yearly(rows), true, 2026),
        throwsA(isA<Problem>()),
      );
    }
    expect(
      () => summarizeMetric(
        yearly([
          ['2024', '1'],
          ['2025', '2'],
        ]),
        false,
        2026,
      ),
      throwsA(isA<Problem>()),
    );
  });
}
