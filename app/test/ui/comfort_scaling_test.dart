import 'package:dalbang/main.dart';
import 'package:dalbang/state/comfort.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../fakes.dart';
import '../harness.dart';
import '../team_fakes.dart';

/// _NonlinearTextScaler doubles small text and grows larger text by half
/// of the excess over 12, so its scale factor depends on the font size:
/// 8 grows to 16, 12 to 24, 20 to 28 and 36 to 36.
final class _NonlinearTextScaler extends TextScaler {
  const _NonlinearTextScaler();

  @override
  double scale(double fontSize) =>
      fontSize <= 12 ? fontSize * 2 : 24 + (fontSize - 12) * 0.5;

  @override
  double get textScaleFactor => scale(1);
}

Future<TextScaler> _pumpedScaler(
  WidgetTester tester, {
  required TextScaler inherited,
  required double factor,
}) async {
  TextScaler? seen;
  await tester.pumpWidget(
    MediaQuery(
      data: MediaQueryData.fromView(tester.view)
          .copyWith(textScaler: inherited),
      child: ComfortTextScaling(
        factor: factor,
        child: Builder(
          builder: (context) {
            seen = MediaQuery.of(context).textScaler;
            return const SizedBox();
          },
        ),
      ),
    ),
  );
  return seen!;
}

void main() {
  setUp(useMemoryPrefs);

  const inherited = _NonlinearTextScaler();

  testWidgets(
    'the comfort factor multiplies the inherited nonlinear scale at every '
    'font size instead of replacing it',
    (tester) async {
      final scaler = await _pumpedScaler(
        tester,
        inherited: inherited,
        factor: 1.25,
      );

      expect(scaler.scale(8), closeTo(20, 1e-9));
      expect(scaler.scale(12), closeTo(30, 1e-9));
      expect(scaler.scale(20), closeTo(35, 1e-9));
      expect(scaler.scale(36), closeTo(45, 1e-9));
    },
  );

  testWidgets('rebuilding with the same comfort factor does not compound the '
      'inherited scale, and returning to 1 restores it', (tester) async {
    for (var pump = 0; pump < 3; pump++) {
      final scaler = await _pumpedScaler(
        tester,
        inherited: inherited,
        factor: 1.25,
      );
      expect(scaler.scale(8), closeTo(20, 1e-9));
      expect(scaler.scale(20), closeTo(35, 1e-9));
    }

    final restored = await _pumpedScaler(
      tester,
      inherited: inherited,
      factor: 1.0,
    );
    expect(restored.scale(8), closeTo(16, 1e-9));
    expect(restored.scale(20), closeTo(28, 1e-9));
  });

  testWidgets('the default comfort factor leaves the inherited scaler '
      'untouched', (tester) async {
    final scaler = await _pumpedScaler(
      tester,
      inherited: inherited,
      factor: 1.0,
    );

    expect(scaler, same(inherited));
    expect(scaler.scale(20), closeTo(28, 1e-9));
  });

  testWidgets(
    'DalbangApp composes its comfort factor with the MediaQuery above it',
    (tester) async {
      tester.view.physicalSize = const Size(1600, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final comfort = ComfortPreferences()..setTextScale(1.25);

      await tester.pumpWidget(
        MediaQuery(
          data: MediaQueryData.fromView(tester.view)
              .copyWith(textScaler: inherited),
          child: DalbangApp(
            gateway: FakeGateway(FakeApi()..botList = [scout]),
            notifier: FakeNotifier(),
            marks: (_) => memoryMarks(),
            local: FakeLocalFiles(),
            browser: FakeBrowser(),
            voice: FakeVoice().devices,
            ssoReturns: FakeSsoReturns(),
            comfort: comfort,
          ),
        ),
      );
      await tester.pumpAndSettle();

      final element = tester.element(
        find.widgetWithText(TextField, 'Server address'),
      );
      final scaler = MediaQuery.of(element).textScaler;
      expect(scaler.scale(8), closeTo(20, 1e-9));
      expect(scaler.scale(20), closeTo(35, 1e-9));
    },
  );
}
