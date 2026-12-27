import 'dart:async';

import 'package:dalbang/api/api.dart';
import 'package:dalbang/state/workspace.dart';
import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';

import '../fakes.dart';
import '../team_fakes.dart';

const _poll = Duration(minutes: 1);

const _github = McpServer(
  id: 'mcp-1',
  name: 'github',
  transport: RemoteTransport(
    RemoteKind.streamableHttp,
    'https://mcp.example.com/mcp',
  ),
  auth: NoAuth(),
  enabled: true,
  state: McpState.ready,
);

const _channel = Channel(
  id: 'ch-1',
  botId: 'bot-1',
  spec: SlackSettings(appTokenItem: 'app', botTokenItem: 'bot'),
  enabled: true,
  state: ChannelState.ready,
);

const _fullDisk = ServerStatus(
  voice: VoiceSupport.pipeline,
  diskNearlyFull: true,
);

void main() {
  late FakeApi api;
  late FakeNotifier notifier;
  late Workspace workspace;
  var disposed = false;

  setUp(() {
    useMemoryPrefs();
    disposed = false;
    api = FakeApi()
      ..teamView = TeamView(research, member('acc-1', 'Ada', TeamRole.owner))
      ..memberList = [member('acc-1', 'Ada', TeamRole.owner)];
    notifier = FakeNotifier();
    workspace = Workspace(
      api: api,
      marks: memoryMarks(),
      browser: FakeBrowser(),
      notifier: notifier,
    );
  });

  tearDown(() {
    if (!disposed) {
      workspace.dispose();
    }
  });

  void started(FakeAsync time) {
    unawaited(workspace.start());
    time.flushMicrotasks();
  }

  test('hidden: the periodic poll reads the team and shows the removal '
      'notice, and reads no server, MCP server or channel; coming back '
      'reads them again', () {
    fakeAsync((time) {
      started(time);
      expect(workspace.team, isNotNull);

      workspace.foreground = false;
      api.teamView = null;
      api.status = _fullDisk;
      api.mcpList = [_github];
      api.channelList = [_channel];
      time.elapse(_poll);
      time.flushMicrotasks();

      expect(notifier.texts, ['You were removed from Research']);
      expect(workspace.team, isNull);
      expect(workspace.lostTeam, 'Research');
      expect(workspace.server?.diskNearlyFull, isFalse);
      expect(workspace.mcpServers, isEmpty);
      expect(workspace.channels, isEmpty);

      workspace.foreground = true;
      time.flushMicrotasks();

      expect(workspace.server?.diskNearlyFull, isTrue);
      expect(workspace.mcpServers, hasLength(1));
      expect(workspace.channels, hasLength(1));
    });
  });

  test('a poll still running drops the polls that come due while it runs', () {
    fakeAsync((time) {
      started(time);
      final gate = Completer<void>();
      api.channelGate = gate;
      time.elapse(_poll);
      time.flushMicrotasks();

      api.teamView = null;
      api.status = _fullDisk;
      time.elapse(_poll * 2);
      time.flushMicrotasks();

      expect(workspace.team, isNotNull, reason: 'no second poll read it');
      expect(workspace.lostTeam, isNull);
      expect(workspace.server?.diskNearlyFull, isFalse);

      gate.complete();
      time.flushMicrotasks();
      api.channelGate = null;
      time.elapse(_poll);
      time.flushMicrotasks();

      expect(workspace.team, isNull);
      expect(workspace.lostTeam, 'Research');
      expect(workspace.server?.diskNearlyFull, isTrue);
      expect(notifier.texts, isEmpty, reason: 'the removal was in front');
    });
  });

  test('disposing stops the periodic poll, and a poll running at dispose '
      'reads nothing more', () {
    fakeAsync((time) {
      started(time);
      final gate = Completer<void>();
      api.channelGate = gate;
      time.elapse(_poll);
      time.flushMicrotasks();

      api.teamView = null;
      api.status = _fullDisk;
      workspace.dispose();
      disposed = true;
      gate.complete();
      time.flushMicrotasks();
      time.elapse(_poll * 2);
      time.flushMicrotasks();

      expect(workspace.team, isNotNull, reason: 'no read after dispose');
      expect(workspace.lostTeam, isNull);
      expect(workspace.server?.diskNearlyFull, isFalse);
      expect(notifier.texts, isEmpty);
      api.channelGate = null;
    });
  });
}
