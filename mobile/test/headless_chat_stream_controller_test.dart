import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ackbar_mobile/core/models/chat_stream_event.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/subagent.dart';
import 'package:ackbar_mobile/core/models/transcript.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/chat_stream_client.dart';
import 'package:ackbar_mobile/features/transcript/application/headless_chat_stream_controller.dart';

class _FakeApiClient extends ApiClient {
  TranscriptData? structuredResponse;
  PromptDispatchResult promptResult = PromptDispatchResult.success(
    status: 'running',
  );
  int promptCalls = 0;
  String? lastClientTurnId;

  _FakeApiClient();

  @override
  Future<TranscriptData?> getStructuredTranscript(
    String hostUrl,
    String sessionID, {
    String? authToken,
  }) async {
    return structuredResponse;
  }

  @override
  Future<String?> getTranscriptOrNull(
    String hostUrl,
    String sessionID, {
    String format = 'markdown',
    String? authToken,
  }) async {
    return null;
  }

  @override
  Future<List<SubagentInfo>> getSubagents(
    String hostUrl,
    String sessionID, {
    String? authToken,
  }) async {
    return const [];
  }

  @override
  Future<PromptDispatchResult> sendPromptDetailed(
    String hostUrl,
    String sessionID,
    String prompt, {
    int delaySeconds = 0,
    String? clientTurnId,
    String? authToken,
  }) async {
    promptCalls++;
    lastClientTurnId = clientTurnId;
    return promptResult;
  }
}

class _FakeChatStreamClient extends ChatStreamClient {
  final StreamController<ChatStreamEvent> streamCtrl =
      StreamController<ChatStreamEvent>.broadcast();

  @override
  Stream<ChatStreamEvent> connect(
    HostRecord host,
    String sessionId, {
    String initialTurnId = '',
    int initialAfterSeq = 0,
  }) {
    return streamCtrl.stream;
  }
}

HostRecord _testHost() {
  return HostRecord(
    name: 'local',
    url: 'http://127.0.0.1:7777',
    createdAt: DateTime.utc(2026, 11, 1),
  );
}

Session _testSession({String engine = 'headless'}) {
  return Session(
    id: 'claude-code:local:sess-1',
    agent: 'claude-code',
    host: 'local',
    nativeId: 'sess-1',
    cwd: '/workspace',
    state: SessionState.working,
    startedAt: DateTime.utc(2026, 11, 1),
    lastEventAt: DateTime.utc(2026, 11, 1),
    managed: true,
    engineType: engine,
  );
}

void main() {
  test(
    'HeadlessChatStreamController accumulates deltas into streaming message',
    () async {
      final fakeApi = _FakeApiClient();
      final fakeStream = _FakeChatStreamClient();

      final controller = HeadlessChatStreamController(
        session: _testSession(),
        host: _testHost(),
        apiClient: fakeApi,
        chatStreamClient: fakeStream,
      );
      addTearDown(() => controller.dispose());

      controller.init();
      await Future<void>.delayed(const Duration(milliseconds: 20));

      expect(controller.transcriptData?.messages ?? [], isEmpty);

      // Emit turn_start
      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 1,
          'turn_id': 'turn-1',
          'type': 'turn_start',
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));

      expect(controller.awaitingTurnCompletion, isTrue);

      // Emit text_delta
      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 2,
          'turn_id': 'turn-1',
          'type': 'text_delta',
          'text': 'Streaming text...',
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));

      final msgs = controller.transcriptData?.messages ?? [];
      expect(msgs, hasLength(1));
      expect(msgs.first.content, 'Streaming text...');
      expect(msgs.first.inFlight, isTrue);

      // Emit tool_start
      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 3,
          'turn_id': 'turn-1',
          'type': 'tool_start',
          'tool_name': 'grep',
          'tool_input': {'pattern': 'test'},
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));

      expect(
        controller.transcriptData?.messages.first.toolCalls,
        contains('grep(test)'),
      );

      // Emit done
      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 4,
          'turn_id': 'turn-1',
          'type': 'done',
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));

      expect(controller.awaitingTurnCompletion, isFalse);
      expect(controller.transcriptData?.messages.first.inFlight, isFalse);
    },
  );

  test(
    'HeadlessChatStreamController submits prompt with generated client_turn_id',
    () async {
      final fakeApi = _FakeApiClient();
      final fakeStream = _FakeChatStreamClient();

      final controller = HeadlessChatStreamController(
        session: _testSession(),
        host: _testHost(),
        apiClient: fakeApi,
        chatStreamClient: fakeStream,
      );
      addTearDown(() => controller.dispose());

      controller.init();
      await Future<void>.delayed(const Duration(milliseconds: 20));

      final res = await controller.submitPrompt('Fix the parser bug');
      expect(res.ok, isTrue);
      expect(fakeApi.promptCalls, 1);
      expect(fakeApi.lastClientTurnId, startsWith('ct_'));

      expect(controller.pendingUserMessage?.content, 'Fix the parser bug');
    },
  );

  test(
    'HeadlessChatStreamController retries once on transport failure',
    () async {
      final fakeApi = _FakeApiClient();
      fakeApi.promptResult = PromptDispatchResult.failure('Connection reset');
      final fakeStream = _FakeChatStreamClient();

      final controller = HeadlessChatStreamController(
        session: _testSession(),
        host: _testHost(),
        apiClient: fakeApi,
        chatStreamClient: fakeStream,
      );
      addTearDown(() => controller.dispose());

      controller.init();
      await Future<void>.delayed(const Duration(milliseconds: 20));

      final res = await controller.submitPrompt('Hello');
      expect(res.ok, isFalse);
      expect(fakeApi.promptCalls, 2); // 1 initial + 1 retry
    },
  );

  test(
      'HeadlessChatStreamController preserves earlier historical message turnId when submitting repeated prompt',
      () async {
    final fakeApi = _FakeApiClient();
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'continue',
          turnId: 'turn-historical-1',
          timestamp: DateTime.utc(2026, 11, 1),
        ),
        TranscriptMessage(
          role: 'assistant',
          content: 'Working on it',
          turnId: 'turn-historical-1',
          timestamp: DateTime.utc(2026, 11, 1),
        ),
      ],
      rawMarkdown: '',
    );
    final fakeStream = _FakeChatStreamClient();

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());

    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    await controller.submitPrompt('continue');

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-new-2',
        'type': 'turn_start',
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 10));

    final msgs = controller.transcriptData!.messages;
    expect(msgs.first.turnId, 'turn-historical-1');
    expect(msgs.first.content, 'continue');
    final userMsgs = msgs.where((m) => m.isUser).toList();
    expect(userMsgs, hasLength(2));
    expect(userMsgs[0].turnId, 'turn-historical-1');
    expect(userMsgs[1].turnId, 'turn-new-2');
  });

  test(
    'HeadlessChatStreamController isolates state across session rotations',
    () async {
      final fakeApi = _FakeApiClient();
      final fakeStream = _FakeChatStreamClient();

      final controller = HeadlessChatStreamController(
        session: _testSession(),
        host: _testHost(),
        apiClient: fakeApi,
        chatStreamClient: fakeStream,
      );
      addTearDown(() => controller.dispose());

      controller.init();
      await Future<void>.delayed(const Duration(milliseconds: 20));

      final sess2 = Session(
        id: 'claude-code:local:sess-2',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'sess-2',
        cwd: '/workspace',
        state: SessionState.idle,
        startedAt: DateTime.utc(2026, 11, 1),
        lastEventAt: DateTime.utc(2026, 11, 1),
        managed: true,
        engineType: 'headless',
      );

      controller.rotateToSession(sess2, _testHost());
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(controller.session.id, 'claude-code:local:sess-2');
      expect(controller.transcriptData?.messages ?? [], isEmpty);
      expect(controller.awaitingTurnCompletion, isFalse);
    },
  );

  test(
      'disposing controller does not close shared ApiClient client and default ApiClient creates owned ChatStreamClient',
      () async {
    final mockHttpClient = MockClient(
      (req) async => http.Response('{"ok":true}', 200),
    );
    final sharedApiClient = ApiClient(client: mockHttpClient);
    expect(sharedApiClient.hasInjectedClient, isTrue);

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: sharedApiClient,
    );

    controller.init();
    controller.dispose();

    final res = await sharedApiClient.client.get(
      Uri.parse('http://127.0.0.1:7777/health'),
    );
    expect(res.statusCode, 200);

    final defaultApiClient = ApiClient();
    expect(defaultApiClient.hasInjectedClient, isFalse);
    final defaultController = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: defaultApiClient,
    );
    defaultController.dispose();
  });

  test(
      'interleaved tool events do not inject double newlines into streaming assistant text',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());

    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-tool-test',
        'type': 'turn_start',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 2,
        'turn_id': 'turn-tool-test',
        'type': 'text_delta',
        'text': 'Point 3 controls **what shopping, pricing, and t',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 3,
        'turn_id': 'turn-tool-test',
        'type': 'tool_start',
        'tool_name': 'inspect',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 4,
        'turn_id': 'turn-tool-test',
        'type': 'tool_result',
        'tool_name': 'inspect',
        'tool_output': 'ok',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 5,
        'turn_id': 'turn-tool-test',
        'type': 'text_delta',
        'text': 'echnical build data**',
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 20));

    final msgs = controller.transcriptData!.messages;
    final assistantMsg = msgs.firstWhere((m) => m.isAssistant);
    expect(
      assistantMsg.content,
      'Point 3 controls **what shopping, pricing, and technical build data**',
    );
  });

  test(
      'formatToolCallSummary extracts compacted question text and InFlightTurnMeta parses blocked',
      () {
    final evt = ChatStreamEvent.fromJson({
      'session_id': 'claude-code:local:sess-1',
      'type': 'tool_start',
      'tool_name': 'AskUserQuestion',
      'tool_input': {
        'questions': [
          {
            'question': 'Which\n  database engine should we\tuse?',
            'options': ['SQLite', 'Postgres'],
          },
        ],
      },
    });
    expect(
      evt.formatToolCallSummary(),
      'AskUserQuestion: Which database engine should we use?',
    );

    final meta = InFlightTurnMeta.fromJson({
      'turn_id': 'turn-blk-1',
      'last_seq': 5,
      'active': false,
      'blocked': {
        'kind': 'question',
        'reason': 'Waiting for input',
        'question': 'Pick one?',
        'questions': [
          {
            'question': 'Pick one?',
            'header': 'Choice',
            'options': ['A', 'B'],
            'multi_select': true,
          },
        ],
      },
    });
    expect(meta.active, isFalse);
    expect(meta.lastSeq, 5);
    expect(meta.blocked, isNotNull);
    expect(meta.blocked!.kind, BlockKind.question);
    expect(meta.blocked!.questions, hasLength(1));
    expect(meta.blocked!.questions.first.multiSelect, isTrue);
  });

  test(
      'preserves empty-messages transcript when inFlightTurn is present and hydrates blocked state',
      () async {
    final fakeApi = _FakeApiClient();
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: const [],
      rawMarkdown: '',
      inFlightTurn: InFlightTurnMeta(
        turnId: 'turn-blk-empty',
        lastSeq: 3,
        active: false,
        blocked: Blocked(
          kind: BlockKind.question,
          reason: 'Need answer',
          since: DateTime.utc(2026, 12, 4),
          question: 'Continue?',
          options: const ['Yes', 'No'],
        ),
      ),
    );
    final fakeStream = _FakeChatStreamClient();

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());

    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    expect(controller.transcriptData?.inFlightTurn?.turnId, 'turn-blk-empty');
    expect(controller.session.state, SessionState.blocked);
    expect(controller.session.blocked?.question, 'Continue?');
    expect(controller.awaitingTurnCompletion, isFalse);
  });

  test(
    'handles interactive_block and control_resolved stream events cleanly',
    () async {
      final fakeApi = _FakeApiClient();
      final fakeStream = _FakeChatStreamClient();

      final controller = HeadlessChatStreamController(
        session: _testSession(),
        host: _testHost(),
        apiClient: fakeApi,
        chatStreamClient: fakeStream,
      );
      addTearDown(() => controller.dispose());

      controller.init();
      await Future<void>.delayed(const Duration(milliseconds: 20));

      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 1,
          'turn_id': 'turn-blk-stream',
          'type': 'turn_start',
        }),
      );
      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 2,
          'turn_id': 'turn-blk-stream',
          'type': 'text_delta',
          'text': 'Let me ask first.',
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));
      expect(controller.awaitingTurnCompletion, isTrue);
      expect(controller.transcriptData!.messages.first.inFlight, isTrue);

      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 3,
          'turn_id': 'turn-blk-stream',
          'type': 'interactive_block',
          'blocked': {
            'kind': 'question',
            'reason': 'Waiting',
            'question': 'Choose env?',
            'options': ['Dev', 'Prod'],
          },
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));

      expect(controller.awaitingTurnCompletion, isFalse);
      expect(controller.session.state, SessionState.blocked);
      expect(controller.session.blocked?.question, 'Choose env?');
      expect(controller.transcriptData!.messages.first.inFlight, isFalse);

      fakeStream.streamCtrl.add(
        ChatStreamEvent.fromJson({
          'session_id': 'claude-code:local:sess-1',
          'seq': 4,
          'turn_id': 'turn-blk-stream',
          'type': 'control_resolved',
        }),
      );
      await Future<void>.delayed(const Duration(milliseconds: 10));

      expect(controller.awaitingTurnCompletion, isTrue);
      expect(controller.session.state, SessionState.working);
      expect(controller.session.blocked, isNull);
    },
  );

  test(
      'turnStart, terminal stream events, and transcript reconcile clear stale blocked state while preserving streamResolvedBlock across stale external blocks',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();
    final since1 = DateTime.utc(2026, 12, 4, 12, 0, 0);
    final block1 = Blocked(
      kind: BlockKind.question,
      reason: 'Need input',
      since: since1,
      requestId: 'req_1',
      question: 'First question?',
      options: const ['A', 'B'],
    );
    final blockedExternal = _testSession().copyWith(
      state: SessionState.blocked,
      blocked: block1,
    );

    final controller = HeadlessChatStreamController(
      session: blockedExternal,
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());

    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    // Resolved block stays suppressed while external session is still blocked across turnStart and stale transcript refresh.
    controller.markBlockResolved();
    expect(controller.streamResolvedBlock, isTrue);
    expect(controller.session.state, SessionState.working);
    expect(controller.session.blocked, isNull);

    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: const [],
      rawMarkdown: '',
      inFlightTurn: InFlightTurnMeta(
        turnId: 'turn-1',
        lastSeq: 3,
        active: false,
        blocked: block1,
      ),
    );
    await controller.refreshTranscriptSilently();
    expect(controller.streamResolvedBlock, isTrue);
    expect(controller.session.blocked, isNull);
    expect(controller.transcriptData?.inFlightTurn?.blocked, isNull);

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 4,
        'turn_id': 'turn-1',
        'type': 'turn_start',
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 10));
    expect(controller.streamResolvedBlock, isTrue);

    // Identical stale external rebuild does not re-block or drop streamResolvedBlock.
    controller.updateSession(
      blockedExternal.copyWith(model: 'sonnet'),
      notify: false,
    );
    expect(controller.streamResolvedBlock, isTrue);
    expect(controller.session.state, SessionState.working);
    expect(controller.session.blocked, isNull);

    // Different block from transcript clears streamResolvedBlock and hydrates the new block.
    final block2 = Blocked(
      kind: BlockKind.question,
      reason: 'Need second input',
      since: since1.add(const Duration(seconds: 10)),
      requestId: 'req_2',
      question: 'Second question?',
      options: const ['X', 'Y'],
    );
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: const [],
      rawMarkdown: '',
      inFlightTurn: InFlightTurnMeta(
        turnId: 'turn-1',
        lastSeq: 6,
        active: false,
        blocked: block2,
      ),
    );
    await controller.refreshTranscriptSilently();
    expect(controller.streamResolvedBlock, isFalse);
    expect(controller.session.state, SessionState.blocked);
    expect(controller.session.blocked?.requestId, 'req_2');

    // Direct turnStart without prior control_resolved clears hydrated block and inFlightTurn.blocked.
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 7,
        'turn_id': 'turn-2',
        'type': 'turn_start',
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 10));
    expect(controller.session.state, SessionState.working);
    expect(controller.session.blocked, isNull);
    expect(controller.transcriptData?.inFlightTurn?.blocked, isNull);

    // Out-of-band interactive_block followed by terminal event or unblocked transcript clears block.
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 8,
        'turn_id': 'turn-2',
        'type': 'interactive_block',
        'blocked': {
          'kind': 'question',
          'reason': 'Again?',
          'question': 'Third?',
        },
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 10));
    expect(controller.session.state, SessionState.blocked);

    fakeApi.structuredResponse = null;
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 9,
        'turn_id': 'turn-2',
        'type': 'turn_complete',
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 20));
    expect(controller.session.state, SessionState.idle);
    expect(controller.session.blocked, isNull);
  });

  test(
      'markBlockResolved without snapshot never wildcard-matches subsequent blocks, while markBlockResolved(submittedBlock) suppresses only the submitted block',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();
    final since1 = DateTime.utc(2026, 12, 4, 12, 0, 0);
    final block1 = Blocked(
      kind: BlockKind.question,
      reason: 'Need input 1',
      since: since1,
      requestId: 'req_1',
      question: 'Q1?',
      options: const ['A'],
    );
    final block2 = Blocked(
      kind: BlockKind.question,
      reason: 'Need input 2',
      since: since1.add(const Duration(seconds: 5)),
      requestId: 'req_2',
      question: 'Q2?',
      options: const ['B'],
    );

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());
    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    // Calling markBlockResolved() when no active block exists must not arm a null-key wildcard
    controller.markBlockResolved();
    expect(controller.streamResolvedBlock, isFalse);

    controller.updateSession(
      _testSession().copyWith(state: SessionState.blocked, blocked: block2),
      notify: false,
    );
    expect(controller.session.state, SessionState.blocked);
    expect(controller.session.blocked?.requestId, 'req_2');

    // Simulate respondToSession already clearing controller.session.blocked before markBlockResolved(submittedBlocked)
    controller.updateSession(
      _testSession().copyWith(state: SessionState.working, clearBlocked: true),
      notify: false,
    );
    controller.markBlockResolved(block1);
    expect(controller.streamResolvedBlock, isTrue);

    // Stale block1 in transcript is suppressed, while new block2 hydrates normally
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: const [],
      rawMarkdown: '',
      inFlightTurn: InFlightTurnMeta(
        turnId: 'turn-1',
        lastSeq: 3,
        active: false,
        blocked: block1,
      ),
    );
    await controller.refreshTranscriptSilently();
    expect(controller.session.state, SessionState.working);
    expect(controller.transcriptData?.inFlightTurn?.blocked, isNull);

    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: const [],
      rawMarkdown: '',
      inFlightTurn: InFlightTurnMeta(
        turnId: 'turn-1',
        lastSeq: 5,
        active: false,
        blocked: block2,
      ),
    );
    await controller.refreshTranscriptSilently();
    expect(controller.streamResolvedBlock, isFalse);
    expect(controller.session.state, SessionState.blocked);
    expect(controller.session.blocked?.requestId, 'req_2');
  });

  test(
      'refreshTranscriptSilently preserves un-flushed in-flight assistant content on working -> blocked / idle',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();
    final now = DateTime.now().toUtc();

    // Initial disk transcript has only the user prompt (assistant not flushed yet)
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'Set up storage',
          timestamp: now.subtract(const Duration(seconds: 2)),
        ),
      ],
      rawMarkdown: '',
    );

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());

    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    // Stream live assistant content for turn-unflushed
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-unflushed',
        'type': 'turn_start',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 2,
        'turn_id': 'turn-unflushed',
        'type': 'thought_delta',
        'thinking': 'Checking database options',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 3,
        'turn_id': 'turn-unflushed',
        'type': 'text_delta',
        'text': 'Let me ask you a quick question first.',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 4,
        'turn_id': 'turn-unflushed',
        'type': 'tool_start',
        'tool_name': 'AskUserQuestion',
        'tool_input': {'question': 'Which DB?'},
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 20));

    expect(controller.transcriptData?.messages.length, 2);

    // Transition working -> blocked and trigger silent refresh before JSONL flushes to disk
    controller.updateSession(
      _testSession().copyWith(
        state: SessionState.blocked,
        blocked: Blocked(
          kind: BlockKind.question,
          reason: 'Waiting for user response',
          question: 'Which DB?',
          options: const ['SQLite', 'Postgres'],
          since: now,
        ),
      ),
    );
    await controller.refreshTranscriptSilently();

    final msgsAfterRefresh = controller.transcriptData?.messages ?? [];
    expect(msgsAfterRefresh.length, 2);
    expect(msgsAfterRefresh.last.isAssistant, isTrue);
    expect(
      msgsAfterRefresh.last.content,
      'Let me ask you a quick question first.',
    );
    expect(msgsAfterRefresh.last.thinking, 'Checking database options');
    expect(msgsAfterRefresh.last.toolCalls, isNotEmpty);
    expect(msgsAfterRefresh.last.turnId, 'turn-unflushed');
    expect(msgsAfterRefresh.last.inFlight, isTrue);
  });

  test(
      'refreshTranscriptSilently does not match short delta against prior turn or overwrite mid-turn Q&A post-answer bubble',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();
    final now = DateTime.now().toUtc();

    // (a) Prior turn on disk has assistant('I checked it.'), turn 2 streams short delta 'I'
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'Turn 1',
          timestamp: now.subtract(const Duration(seconds: 20)),
        ),
        TranscriptMessage(
          role: 'assistant',
          content: 'I checked it.',
          timestamp: now.subtract(const Duration(seconds: 15)),
        ),
        TranscriptMessage(
          role: 'user',
          content: 'Turn 2',
          timestamp: now.subtract(const Duration(seconds: 2)),
        ),
      ],
      rawMarkdown: '',
    );

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());
    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-2',
        'type': 'turn_start',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 2,
        'turn_id': 'turn-2',
        'type': 'text_delta',
        'text': 'I',
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 20));

    await controller.refreshTranscriptSilently();
    final turn2Msgs = controller.transcriptData?.messages ?? [];
    expect(turn2Msgs.length, 4);
    expect(turn2Msgs[1].content, 'I checked it.');
    expect(turn2Msgs[1].inFlight, isFalse);
    expect(turn2Msgs[3].content, 'I');
    expect(turn2Msgs[3].inFlight, isTrue);

    // (b) Mid-turn Q&A: interactiveBlock settles 'Before', then disk returns
    // [user, assistant('Before'), user('Postgres'), assistant('After')]
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'Set up storage',
          timestamp: now.subtract(const Duration(seconds: 10)),
        ),
      ],
      rawMarkdown: '',
    );
    await controller.refreshTranscriptSilently();

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-qa',
        'type': 'turn_start',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 2,
        'turn_id': 'turn-qa',
        'type': 'text_delta',
        'text': 'Before question detailed',
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 3,
        'turn_id': 'turn-qa',
        'type': 'interactive_block',
        'blocked': {
          'kind': 'question',
          'reason': 'Waiting',
          'question': 'Which DB?',
          'options': ['SQLite', 'Postgres'],
          'since': now.toIso8601String(),
        },
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 20));

    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'Set up storage',
          timestamp: now.subtract(const Duration(seconds: 10)),
        ),
        TranscriptMessage(
          role: 'assistant',
          content: 'Before question detailed',
          timestamp: now.subtract(const Duration(seconds: 8)),
        ),
        TranscriptMessage(
          role: 'user',
          content: 'Postgres',
          timestamp: now.subtract(const Duration(seconds: 5)),
        ),
        TranscriptMessage(
          role: 'assistant',
          content: 'After',
          turnId: 'turn-qa',
          timestamp: now.subtract(const Duration(seconds: 3)),
        ),
      ],
      rawMarkdown: '',
    );
    await controller.refreshTranscriptSilently();

    final qaMsgs = controller.transcriptData?.messages ?? [];
    expect(qaMsgs.length, 4);
    expect(qaMsgs[1].content, 'Before question detailed');
    expect(qaMsgs[2].content, 'Postgres');
    expect(qaMsgs[3].content, 'After');
  });

  test(
      'refreshTranscriptSilently preserves short settled reply across turns (n1) and 150ms user timestamp skew (n2)',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();
    final now = DateTime.now().toUtc();

    // (n1) Turn 1 has 'Done! All tests pass.' on disk; Turn 2 streams and settles 'Done'
    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'Turn 1',
          timestamp: now.subtract(const Duration(seconds: 20)),
        ),
        TranscriptMessage(
          role: 'assistant',
          content: 'Done! All tests pass.',
          timestamp: now.subtract(const Duration(seconds: 15)),
        ),
        TranscriptMessage(
          role: 'user',
          content: 'Turn 2',
          // (n2) Same-turn user entry written to JSONL 150ms after turn_start/live timestamp
          timestamp: now.add(const Duration(milliseconds: 150)),
        ),
      ],
      rawMarkdown: '',
    );

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());
    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-done-2',
        'type': 'turn_start',
        'timestamp': now.toIso8601String(),
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 2,
        'turn_id': 'turn-done-2',
        'type': 'text_delta',
        'text': 'Done',
        'timestamp': now.toIso8601String(),
      }),
    );
    // Settle the turn (inFlight becomes false) before disk flushes assistant reply
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 3,
        'turn_id': 'turn-done-2',
        'type': 'turn_complete',
        'timestamp': now.toIso8601String(),
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 30));

    await controller.refreshTranscriptSilently();
    final msgs = controller.transcriptData?.messages ?? [];
    expect(msgs.length, 4);
    expect(msgs[1].content, 'Done! All tests pass.');
    expect(msgs[3].isAssistant, isTrue);
    expect(msgs[3].content, 'Done');
  });

  test(
      'refreshTranscriptSilently preserves settled Turn 2 reply identical to Turn 1 reply before Turn 2 flushes to disk',
      () async {
    final fakeApi = _FakeApiClient();
    final fakeStream = _FakeChatStreamClient();
    final now = DateTime.now().toUtc();

    fakeApi.structuredResponse = TranscriptData(
      sessionId: 'claude-code:local:sess-1',
      nativeId: 'sess-1',
      agent: 'claude-code',
      title: 'Session 1',
      cwd: '/workspace',
      messages: [
        TranscriptMessage(
          role: 'user',
          content: 'Turn 1',
          timestamp: now.subtract(const Duration(seconds: 20)),
        ),
        TranscriptMessage(
          role: 'assistant',
          content: 'Done.',
          timestamp: now.subtract(const Duration(seconds: 15)),
        ),
        TranscriptMessage(
          role: 'user',
          content: 'Turn 2',
          timestamp: now.subtract(const Duration(milliseconds: 500)),
        ),
      ],
      rawMarkdown: '',
    );

    final controller = HeadlessChatStreamController(
      session: _testSession(),
      host: _testHost(),
      apiClient: fakeApi,
      chatStreamClient: fakeStream,
    );
    addTearDown(() => controller.dispose());
    controller.init();
    await Future<void>.delayed(const Duration(milliseconds: 20));

    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 1,
        'turn_id': 'turn-identical-2',
        'type': 'turn_start',
        'timestamp': now.toIso8601String(),
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 2,
        'turn_id': 'turn-identical-2',
        'type': 'text_delta',
        'text': 'Done.',
        'timestamp': now.toIso8601String(),
      }),
    );
    fakeStream.streamCtrl.add(
      ChatStreamEvent.fromJson({
        'session_id': 'claude-code:local:sess-1',
        'seq': 3,
        'turn_id': 'turn-identical-2',
        'type': 'turn_complete',
        'timestamp': now.toIso8601String(),
      }),
    );
    await Future<void>.delayed(const Duration(milliseconds: 30));

    await controller.refreshTranscriptSilently();
    final msgs = controller.transcriptData?.messages ?? [];
    expect(msgs.length, 4);
    expect(msgs[1].content, 'Done.');
    expect(msgs[3].isAssistant, isTrue);
    expect(msgs[3].content, 'Done.');
    expect(msgs[3].turnId, 'turn-identical-2');
  });

  test('updateSession syncs resolvedModel and resolvedEffort changes', () {
    final base = _testSession().copyWith(
      resolvedModel: 'opus',
      resolvedEffort: '',
    );
    final controller = HeadlessChatStreamController(
      session: base,
      host: _testHost(),
      apiClient: _FakeApiClient(),
      chatStreamClient: _FakeChatStreamClient(),
    );
    addTearDown(() => controller.dispose());

    int notifications = 0;
    controller.addListener(() => notifications++);

    controller.updateSession(base);
    expect(notifications, 0);

    final withModel = base.copyWith(resolvedModel: 'claude-opus-5-6');
    controller.updateSession(withModel);
    expect(notifications, 1);
    expect(controller.session.resolvedModel, 'claude-opus-5-6');

    final withEffort = withModel.copyWith(resolvedEffort: 'medium');
    controller.updateSession(withEffort);
    expect(notifications, 2);
    expect(controller.session.resolvedEffort, 'medium');

    controller.updateSession(withEffort);
    expect(notifications, 2);
  });
}
