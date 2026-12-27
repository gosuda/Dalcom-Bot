import 'dart:async';

import 'package:clock/clock.dart';
import 'package:material_ui/material_ui.dart';

import '../state/comfort.dart';

/// FocusDock offers neurodivergent executive-function support right above the
/// chat composer: one micro-step at a time, a zero-tick body-doubling presence
/// block, and a parking lot for fleeting side thoughts.
class FocusDock extends StatefulWidget {
  const FocusDock({
    super.key,
    required this.comfort,
    required this.askBotBreakdown,
    required this.sendParkedThought,
    required this.onClose,
  });

  final ComfortPreferences comfort;
  final void Function(String goal) askBotBreakdown;
  final void Function(String thought) sendParkedThought;
  final VoidCallback onClose;

  @override
  State<FocusDock> createState() => _FocusDockState();
}

class _FocusDockState extends State<FocusDock> {
  final _stepInput = TextEditingController();
  final _parkInput = TextEditingController();
  Timer? _minuteRefresh;

  @override
  void initState() {
    super.initState();
    // Coarse minute check only, so no ticking second-hand causes urgency.
    _minuteRefresh = Timer.periodic(const Duration(minutes: 1), (_) {
      if (mounted && widget.comfort.focusBlock != null) {
        setState(() {});
      }
    });
  }

  @override
  void dispose() {
    _minuteRefresh?.cancel();
    _stepInput.dispose();
    _parkInput.dispose();
    super.dispose();
  }

  void _addStep() {
    final text = _stepInput.text.trim();
    if (text.isEmpty) {
      return;
    }
    widget.comfort.addStep(text);
    _stepInput.clear();
  }

  void _park() {
    final text = _parkInput.text.trim();
    if (text.isEmpty) {
      return;
    }
    widget.comfort.parkThought(text);
    _parkInput.clear();
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: widget.comfort,
    builder: (context, _) {
      final theme = Theme.of(context);
      final comfort = widget.comfort;
      final steps = comfort.steps;
      final activeIndex = comfort.activeStepIndex;
      final doneCount = comfort.completedStepCount;
      final focus = comfort.focusBlock;
      final now = clock.now();
      return LayoutBuilder(
        builder: (context, constraints) {
          final visibleHeight =
              (MediaQuery.sizeOf(context).height -
                      MediaQuery.viewInsetsOf(context).bottom)
                  .clamp(0.0, double.infinity);
          final available = constraints.maxHeight.isFinite
              ? constraints.maxHeight
              : visibleHeight * 0.72;
          final dockMaxHeight = (available - 28).clamp(0.0, double.infinity);
          return Card(
            margin: const EdgeInsets.fromLTRB(12, 4, 12, 0),
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: ConstrainedBox(
                constraints: BoxConstraints(maxHeight: dockMaxHeight),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Row(
                      children: [
                        const Icon(Icons.spa_outlined, size: 18),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            'Focus & micro-steps',
                            style: theme.textTheme.titleSmall,
                          ),
                        ),
                        if (steps.isNotEmpty)
                          TextButton(
                            onPressed: comfort.clearSteps,
                            child: const Text('Clear steps'),
                          ),
                        IconButton(
                          tooltip: 'Close focus dock',
                          icon: const Icon(Icons.expand_more),
                          onPressed: widget.onClose,
                        ),
                      ],
                    ),
                    _buildStepSection(
                      theme,
                      comfort,
                      steps,
                      activeIndex,
                      doneCount,
                    ),
                    const SizedBox(height: 8),
                    _buildBodyDoublingRow(theme, comfort, focus, now),
                    const SizedBox(height: 8),
                    _buildParkRow(),
                    if (comfort.parkedThoughts.isNotEmpty)
                      Flexible(child: _buildParkedChips(comfort)),
                  ],
                ),
              ),
            ),
          );
        },
      );
    },
  );

  Widget _buildStepSection(
    ThemeData theme,
    ComfortPreferences comfort,
    List<FocusMicroStep> steps,
    int activeIndex,
    int doneCount,
  ) {
    if (steps.isEmpty) {
      final stepField = TextField(
        controller: _stepInput,
        decoration: const InputDecoration(
          labelText: 'First tiny step (or goal to break down)',
        ),
        onSubmitted: (_) => _addStep(),
      );
      final addStepButton = FilledButton.tonal(
        onPressed: _addStep,
        child: const Text('Add step'),
      );
      final breakDownButton = OutlinedButton(
        onPressed: () {
          final goal = _stepInput.text.trim();
          widget.askBotBreakdown(goal.isEmpty ? 'my current task' : goal);
          _stepInput.clear();
        },
        child: const Text('Break down'),
      );
      return LayoutBuilder(
        builder: (context, constraints) {
          if (constraints.maxWidth >= 440) {
            return Row(
              children: [
                Expanded(child: stepField),
                const SizedBox(width: 8),
                addStepButton,
                const SizedBox(width: 8),
                breakDownButton,
              ],
            );
          }
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              stepField,
              const SizedBox(height: 8),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [addStepButton, breakDownButton],
              ),
            ],
          );
        },
      );
    }
    if (activeIndex < 0) {
      return Row(
        children: [
          Expanded(
            child: Text(
              'All ${steps.length} micro-steps finished. Take a breather.',
              style: theme.textTheme.bodyMedium,
            ),
          ),
          OutlinedButton(
            onPressed: comfort.clearSteps,
            child: const Text('Start fresh'),
          ),
        ],
      );
    }
    final current = steps[activeIndex];
    final laterCount = steps.length - doneCount - 1;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'Step ${activeIndex + 1} of ${steps.length} · '
          '$doneCount done · $laterCount held for later',
          style: theme.textTheme.labelMedium,
        ),
        const SizedBox(height: 4),
        Row(
          children: [
            Expanded(
              child: Text(current.text, style: theme.textTheme.titleMedium),
            ),
            FilledButton.icon(
              onPressed: comfort.completeActiveStep,
              icon: const Icon(Icons.check),
              label: const Text('Done — next'),
            ),
          ],
        ),
      ],
    );
  }

  Widget _buildBodyDoublingRow(
    ThemeData theme,
    ComfortPreferences comfort,
    BodyDoublingBlock? focus,
    DateTime now,
  ) {
    if (focus == null) {
      return Wrap(
        spacing: 8,
        runSpacing: 4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          Text('Body-doubling:', style: theme.textTheme.labelLarge),
          for (final mins in [15, 25, 45])
            ActionChip(
              label: Text('$mins min'),
              onPressed: () => comfort.startBodyDoubling(minutes: mins),
            ),
        ],
      );
    }
    final left = focus.minutesRemaining(now);
    final hh = focus.endsAt.hour.toString().padLeft(2, '0');
    final mm = focus.endsAt.minute.toString().padLeft(2, '0');
    final status = left == 0
        ? 'Body-doubling window complete — stretch or hydrate'
        : 'Body-doubling active · ~$left min window (until $hh:$mm)';
    return Row(
      children: [
        Expanded(child: Text(status, style: theme.textTheme.labelLarge)),
        TextButton(
          onPressed: comfort.stopBodyDoubling,
          child: const Text('End block'),
        ),
      ],
    );
  }

  Widget _buildParkRow() {
    return Row(
      children: [
        Expanded(
          child: TextField(
            controller: _parkInput,
            decoration: const InputDecoration(
              labelText: 'Park a side thought for later',
            ),
            onSubmitted: (_) => _park(),
          ),
        ),
        const SizedBox(width: 8),
        OutlinedButton(onPressed: _park, child: const Text('Park')),
      ],
    );
  }

  Widget _buildParkedChips(ComfortPreferences comfort) {
    final parked = comfort.parkedThoughts;
    return LayoutBuilder(
      builder: (context, constraints) {
        return Padding(
          padding: const EdgeInsets.only(top: 8),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 132),
            child: SingleChildScrollView(
              child: Wrap(
                spacing: 8,
                runSpacing: 6,
                children: [
                  for (var i = 0; i < parked.length; i++)
                    ConstrainedBox(
                      constraints: BoxConstraints(
                        maxWidth: constraints.maxWidth,
                      ),
                      child: InputChip(
                        label: Text(
                          parked[i],
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                        ),
                        tooltip: 'Send parked thought to chat',
                        onPressed: () {
                          final note = parked[i];
                          comfort.removeParkedThoughtAt(i);
                          widget.sendParkedThought(note);
                        },
                        onDeleted: () => comfort.removeParkedThoughtAt(i),
                        deleteButtonTooltipMessage: 'Dismiss parked thought',
                      ),
                    ),
                ],
              ),
            ),
          ),
        );
      },
    );
  }
}
