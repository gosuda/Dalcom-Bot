import 'package:dalbang/state/comfort.dart';
import 'package:dalbang/ui/focus_dock.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../fakes.dart';

List<String> _longThoughts() => [
  for (var i = 0; i < 11; i++)
    'Parked thought $i with a long label that keeps going and going',
  'Last parked thought with an even longer label that keeps going '
      'and going and going',
];

Future<TextEditingController> _pumpDock(
  WidgetTester tester,
  ComfortPreferences comfort,
  List<String> sent, {
  required Size size,
  required double textScale,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final composer = TextEditingController();
  addTearDown(composer.dispose);
  await tester.pumpWidget(
    MaterialApp(
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context)
            .copyWith(textScaler: TextScaler.linear(textScale)),
        child: child ?? const SizedBox.shrink(),
      ),
      home: Scaffold(
        body: Column(
          children: [
            const Expanded(child: SizedBox.expand()),
            FocusDock(
              comfort: comfort,
              askBotBreakdown: (_) {},
              sendParkedThought: sent.add,
              onClose: () {},
            ),
            Padding(
              padding: const EdgeInsets.all(8),
              child: TextField(
                controller: composer,
                decoration: const InputDecoration(labelText: 'Message'),
              ),
            ),
          ],
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return composer;
}

void main() {
  setUp(useMemoryPrefs);

  testWidgets(
    'parked thoughts are bounded and scrollable on a compact screen and '
    'the last one sends without losing the composer',
    (tester) async {
      final comfort = ComfortPreferences();
      comfort.addStep('First tiny step');
      final thoughts = _longThoughts();
      for (final thought in thoughts) {
        comfort.parkThought(thought);
      }
      final sent = <String>[];
      final composer = await _pumpDock(
        tester,
        comfort,
        sent,
        size: const Size(720, 600),
        textScale: 1.4,
      );

      expect(tester.takeException(), isNull);
      final composerFinder = find.widgetWithText(TextField, 'Message');
      expect(composerFinder, findsOneWidget);
      expect(tester.getRect(composerFinder).bottom, lessThanOrEqualTo(600));
      expect(tester.getRect(find.text('Park')).bottom, lessThanOrEqualTo(600));
      expect(find.byType(SingleChildScrollView), findsOneWidget);

      final last = thoughts.last;
      await tester.ensureVisible(find.text(last));
      await tester.pumpAndSettle();
      expect(find.text(last).hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.tap(find.text(last));
      await tester.pumpAndSettle();
      expect(sent, [last]);
      expect(comfort.parkedThoughts, isNot(contains(last)));
      expect(tester.takeException(), isNull);
      expect(tester.getRect(composerFinder).bottom, lessThanOrEqualTo(600));

      await tester.enterText(
        find.widgetWithText(TextField, 'Park a side thought for later'),
        'a fresh side thought',
      );
      await tester.tap(find.text('Park'));
      await tester.pumpAndSettle();
      expect(comfort.parkedThoughts, contains('a fresh side thought'));

      await tester.enterText(composerFinder, 'draft after sending');
      expect(composer.text, 'draft after sending');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('a scrolled-to parked thought dismisses on a compact screen at '
      'larger text without overflow', (tester) async {
    final comfort = ComfortPreferences();
    comfort.addStep('First tiny step');
    final thoughts = _longThoughts();
    for (final thought in thoughts) {
      comfort.parkThought(thought);
    }
    final sent = <String>[];
    await _pumpDock(
      tester,
      comfort,
      sent,
      size: const Size(680, 560),
      textScale: 1.3,
    );

    expect(tester.takeException(), isNull);
    final last = thoughts.last;
    await tester.ensureVisible(find.text(last));
    await tester.pumpAndSettle();
    expect(find.text(last).hitTestable(), findsOneWidget);
    expect(tester.takeException(), isNull);

    await tester.tap(
      find.descendant(
        of: find.widgetWithText(InputChip, last),
        matching: find.byTooltip('Dismiss parked thought'),
      ),
    );
    await tester.pumpAndSettle();
    expect(sent, isEmpty);
    expect(comfort.parkedThoughts, isNot(contains(last)));
    expect(comfort.parkedThoughts.length, thoughts.length - 1);
    expect(tester.takeException(), isNull);
    expect(
      tester.getRect(find.widgetWithText(TextField, 'Message')).bottom,
      lessThanOrEqualTo(560),
    );
  });

  testWidgets(
    'empty-steps parked thoughts stay bounded at portrait phone width '
    'and the last one sends',
    (tester) async {
      final comfort = ComfortPreferences();
      final thoughts = _longThoughts();
      for (final thought in thoughts) {
        comfort.parkThought(thought);
      }
      final sent = <String>[];
      await _pumpDock(
        tester,
        comfort,
        sent,
        size: const Size(390, 844),
        textScale: 1.3,
      );

      expect(tester.takeException(), isNull);
      expect(
        tester.getRect(find.text('Add step')).bottom,
        lessThanOrEqualTo(844),
      );
      expect(
        tester.getRect(find.text('Break down')).bottom,
        lessThanOrEqualTo(844),
      );
      expect(tester.getRect(find.text('Park')).bottom, lessThanOrEqualTo(844));
      final composerFinder = find.widgetWithText(TextField, 'Message');
      expect(composerFinder, findsOneWidget);
      expect(tester.getRect(composerFinder).bottom, lessThanOrEqualTo(844));

      final last = thoughts.last;
      await tester.ensureVisible(find.text(last));
      await tester.pumpAndSettle();
      expect(find.text(last).hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.tap(find.text(last));
      await tester.pumpAndSettle();
      expect(sent, [last]);
      expect(comfort.parkedThoughts, isNot(contains(last)));
      expect(tester.takeException(), isNull);
      expect(tester.getRect(composerFinder).bottom, lessThanOrEqualTo(844));
    },
  );
}
