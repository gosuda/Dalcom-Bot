import 'package:clock/clock.dart';
import 'package:dalbang/api/api.dart';
import 'package:dalbang/state/bot_feed.dart';
import 'package:dalbang/state/comfort.dart';
import 'package:dalbang/ui/approval_card.dart';
import 'package:dalbang/ui/settings.dart';
import 'package:dalbang/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../fakes.dart';
import '../team_fakes.dart';

void main() {
  test('extracts checklist micro-steps and advances one at a time', () {
    final comfort = ComfortPreferences();
    final extracted = extractMicroStepsFromMarkdown(
      'Focus plan:\n- [ ] Open the draft\n- [ ] Write two bullets\n- [x] Done',
    );
    expect(extracted.length, 3);

    comfort.replaceSteps(extracted);
    expect(comfort.activeStepIndex, 0);
    expect(comfort.completedStepCount, 1);

    comfort.completeActiveStep();
    expect(comfort.activeStepIndex, 1);
    expect(comfort.completedStepCount, 2);

    comfort.parkThought('Check tea kettle');
    expect(comfort.parkedThoughts, ['Check tea kettle']);
    comfort.removeParkedThoughtAt(0);
    expect(comfort.parkedThoughts, isEmpty);
  });

  testWidgets('Settings toggles notifications both on and off and updates '
      'comfort controls', (tester) async {
    final api = FakeApi()
      ..usageAnswer = Usage(
        from: DateTime.utc(2026, 12),
        to: DateTime.utc(2027),
        input: 100,
        cachedInput: 0,
        output: 50,
        budget: 1000,
        reached: false,
      );
    final notifier = FakeNotifier();
    final comfort = ComfortPreferences();

    tester.view.physicalSize = const Size(1000, 2200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      ComfortScope(
        comfort: comfort,
        child: MaterialApp(
          home: SettingsScreen(
            api: api,
            notifier: notifier,
            signOut: () async {},
            browser: FakeBrowser(),
            ssoReturns: FakeSsoReturns(),
            inTeam: false,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    Finder notifTile() =>
        find.widgetWithText(SwitchListTile, 'Notifications');

    await tester.tap(find.text('Notifications'));
    await tester.pumpAndSettle();
    expect(tester.widget<SwitchListTile>(notifTile()).value, isTrue);
    expect(notifier.muted, isFalse);

    await tester.tap(find.text('Notifications'));
    await tester.pumpAndSettle();
    expect(tester.widget<SwitchListTile>(notifTile()).value, isFalse);
    expect(notifier.muted, isTrue);

    await tester.tap(find.text('Calm approval timers'));
    await tester.pumpAndSettle();
    expect(comfort.calmTimers, isTrue);

    await tester.tap(find.text('Soft night'));
    await tester.pumpAndSettle();
    expect(comfort.palette, CalmPalette.softNight);
  });

  testWidgets('calm timers replace 1-second approval countdowns with a gentle '
      'window', (tester) async {
    final comfort = ComfortPreferences()..setCalmTimers(true);
    final entry = CardEntry(
      ApprovalRequested(
        approvalId: 'ap-calm',
        taskId: 'task-1',
        tool: 'browser',
        action: 'Open calendar',
        target: 'calendar.example.com',
        expiresAt: clock.now().add(const Duration(minutes: 5)),
      ),
    );

    await tester.pumpWidget(
      ComfortScope(
        comfort: comfort,
        child: MaterialApp(
          home: Scaffold(
            body: ApprovalCard(card: entry, decide: (_) async {}),
          ),
        ),
      ),
    );

    expect(
      find.text('Open for about 5 min · take your time'),
      findsOneWidget,
    );
    await tester.pump(const Duration(seconds: 15));
    expect(
      find.text('Open for about 5 min · take your time'),
      findsOneWidget,
    );
  });
}
