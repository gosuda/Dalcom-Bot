import 'dart:async';

import 'package:clock/clock.dart';
import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// The calm visual palettes offered across desktop, mobile and web.
enum CalmPalette {
  system('Auto'),
  day('Warm day'),
  softDay('Soft paper'),
  night('Calm night'),
  softNight('Soft night'),
  highContrast('High contrast');

  const CalmPalette(this.label);

  final String label;
}

/// One tiny, concrete action in the person's micro-step focus deck.
final class FocusMicroStep {
  const FocusMicroStep({required this.text, this.done = false});

  final String text;
  final bool done;

  FocusMicroStep copyWith({String? text, bool? done}) =>
      FocusMicroStep(text: text ?? this.text, done: done ?? this.done);
}

/// A zero-tick body-doubling focus window.
final class BodyDoublingBlock {
  const BodyDoublingBlock({
    required this.label,
    required this.minutes,
    required this.endsAt,
  });

  final String label;
  final int minutes;
  final DateTime endsAt;

  int minutesRemaining(DateTime now) {
    final diff = endsAt.difference(now);
    if (diff <= Duration.zero) {
      return 0;
    }
    final mins = (diff.inSeconds / 60).ceil();
    return mins < 1 ? 1 : mins;
  }
}

/// Sensory, reading and executive-function preferences kept on this device.
final class ComfortPreferences extends ChangeNotifier {
  ComfortPreferences([SharedPreferencesAsync? prefs])
    : _prefs = prefs ?? SharedPreferencesAsync();

  static const _keyPalette = 'dalbang.comfort.palette';
  static const _keyScale = 'dalbang.comfort.text_scale';
  static const _keySpacious = 'dalbang.comfort.spacious';
  static const _keyCalmTimers = 'dalbang.comfort.calm_timers';
  static const _keyQuietMode = 'dalbang.comfort.quiet_mode';
  static const _keyEnterToSend = 'dalbang.comfort.enter_to_send';

  final SharedPreferencesAsync _prefs;

  CalmPalette _palette = CalmPalette.system;
  double _textScale = 1.0;
  bool _spaciousReading = false;
  bool _calmTimers = false;
  bool _quietMode = false;
  bool _enterToSend = false;

  final List<FocusMicroStep> _steps = [];
  final List<String> _parkedThoughts = [];
  BodyDoublingBlock? _focusBlock;

  CalmPalette get palette => _palette;
  double get textScale => _textScale;
  bool get spaciousReading => _spaciousReading;
  bool get calmTimers => _calmTimers;
  bool get quietMode => _quietMode;
  bool get enterToSend => _enterToSend;

  List<FocusMicroStep> get steps => List.unmodifiable(_steps);
  List<String> get parkedThoughts => List.unmodifiable(_parkedThoughts);
  BodyDoublingBlock? get focusBlock => _focusBlock;

  /// Loads saved preferences from the device store, ignoring missing values.
  Future<void> load() async {
    try {
      final rawPalette = await _prefs.getString(_keyPalette);
      if (rawPalette != null) {
        for (final candidate in CalmPalette.values) {
          if (candidate.name == rawPalette) {
            _palette = candidate;
            break;
          }
        }
      }
      final scale = await _prefs.getDouble(_keyScale);
      if (scale != null && scale >= 0.9 && scale <= 1.4) {
        _textScale = scale;
      }
      _spaciousReading = await _prefs.getBool(_keySpacious) ?? false;
      _calmTimers = await _prefs.getBool(_keyCalmTimers) ?? false;
      _quietMode = await _prefs.getBool(_keyQuietMode) ?? false;
      _enterToSend = await _prefs.getBool(_keyEnterToSend) ?? false;
      notifyListeners();
    } on Object {
      // Keep calm defaults when device storage is unavailable.
    }
  }

  void _save(Future<void> Function(SharedPreferencesAsync prefs) write) {
    try {
      unawaited(write(_prefs).catchError((Object _) {}));
    } on Object {
      // Keep in-memory state when device storage is unavailable.
    }
  }

  void setPalette(CalmPalette next) {
    if (_palette == next) {
      return;
    }
    _palette = next;
    notifyListeners();
    _save((p) => p.setString(_keyPalette, next.name));
  }

  void setTextScale(double next) {
    final clamped = (next.clamp(0.9, 1.4) * 20).round() / 20;
    if (_textScale == clamped) {
      return;
    }
    _textScale = clamped;
    notifyListeners();
    _save((p) => p.setDouble(_keyScale, clamped));
  }

  void setSpaciousReading(bool value) {
    if (_spaciousReading == value) {
      return;
    }
    _spaciousReading = value;
    notifyListeners();
    _save((p) => p.setBool(_keySpacious, value));
  }

  void setCalmTimers(bool value) {
    if (_calmTimers == value) {
      return;
    }
    _calmTimers = value;
    notifyListeners();
    _save((p) => p.setBool(_keyCalmTimers, value));
  }

  void setQuietMode(bool value) {
    if (_quietMode == value) {
      return;
    }
    _quietMode = value;
    notifyListeners();
    _save((p) => p.setBool(_keyQuietMode, value));
  }

  void setEnterToSend(bool value) {
    if (_enterToSend == value) {
      return;
    }
    _enterToSend = value;
    notifyListeners();
    _save((p) => p.setBool(_keyEnterToSend, value));
  }

  /// The index of the current next micro-step, or -1 when none is pending.
  int get activeStepIndex {
    for (var i = 0; i < _steps.length; i++) {
      if (!_steps[i].done) {
        return i;
      }
    }
    return -1;
  }

  int get completedStepCount => _steps.where((s) => s.done).length;

  void addStep(String raw) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty) {
      return;
    }
    _steps.add(FocusMicroStep(text: trimmed));
    notifyListeners();
  }

  void replaceSteps(List<FocusMicroStep> items) {
    _steps
      ..clear()
      ..addAll(items);
    notifyListeners();
  }

  void completeActiveStep() {
    final index = activeStepIndex;
    if (index < 0) {
      return;
    }
    _steps[index] = _steps[index].copyWith(done: true);
    notifyListeners();
  }

  void clearSteps() {
    if (_steps.isEmpty) {
      return;
    }
    _steps.clear();
    notifyListeners();
  }

  void startBodyDoubling({
    required int minutes,
    String label = 'Steady focus',
  }) {
    final safeMinutes = minutes.clamp(1, 180);
    _focusBlock = BodyDoublingBlock(
      label: label.trim().isEmpty ? 'Steady focus' : label.trim(),
      minutes: safeMinutes,
      endsAt: clock.now().add(Duration(minutes: safeMinutes)),
    );
    notifyListeners();
  }

  void stopBodyDoubling() {
    if (_focusBlock == null) {
      return;
    }
    _focusBlock = null;
    notifyListeners();
  }

  void parkThought(String raw) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty) {
      return;
    }
    _parkedThoughts.add(trimmed);
    notifyListeners();
  }

  void removeParkedThoughtAt(int index) {
    if (index < 0 || index >= _parkedThoughts.length) {
      return;
    }
    _parkedThoughts.removeAt(index);
    notifyListeners();
  }

  /// Clears session-bound focus steps, body-doubling blocks and parked
  /// thoughts when signing out or switching accounts.
  void clearSessionData() {
    if (_steps.isEmpty && _parkedThoughts.isEmpty && _focusBlock == null) {
      return;
    }
    _steps.clear();
    _parkedThoughts.clear();
    _focusBlock = null;
    notifyListeners();
  }
}

/// Extracts Markdown checklist items (`- [ ]` or `- [x]`) from assistant text.
List<FocusMicroStep> extractMicroStepsFromMarkdown(String markdown) {
  final found = <FocusMicroStep>[];
  for (final rawLine in markdown.split('\n')) {
    final line = rawLine.trim();
    if (line.startsWith('- [ ] ')) {
      final text = line.substring(6).trim();
      if (text.isNotEmpty) {
        found.add(FocusMicroStep(text: text));
      }
    } else if (line.startsWith('- [x] ') || line.startsWith('- [X] ')) {
      final text = line.substring(6).trim();
      if (text.isNotEmpty) {
        found.add(FocusMicroStep(text: text, done: true));
      }
    }
  }
  return found;
}
