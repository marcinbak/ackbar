import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:ackbar_mobile/core/models/headless_models.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/features/transcript/presentation/headless_autocomplete_strip.dart';
import 'package:ackbar_mobile/features/transcript/presentation/headless_command_cards.dart';
import 'package:ackbar_mobile/features/transcript/presentation/headless_command_dispatcher.dart';

class FakeCommandHttpClient extends http.BaseClient {
  http.Response Function(http.BaseRequest request)? handler;
  FakeCommandHttpClient([this.handler]);

  @override
  Future<http.StreamedResponse> send(http.BaseRequest request) async {
    final response = handler != null
        ? handler!(request)
        : http.Response(
            jsonEncode({'status': 'ok'}),
            200,
            headers: {'content-type': 'application/json'},
          );
    return http.StreamedResponse(
      Stream.value(response.bodyBytes),
      response.statusCode,
      headers: response.headers,
    );
  }
}

void main() {
  group('detectComposerTrigger Tests', () {
    test('detects shell mode with leading exclamation mark', () {
      final t1 = detectComposerTrigger('! git status', 12);
      expect(t1?.kind, ComposerTriggerKind.shell);
      expect(t1?.query, 'git status');

      final t2 = detectComposerTrigger('!', 1);
      expect(t2?.kind, ComposerTriggerKind.shell);
      expect(t2?.query, '');
    });

    test('detects slash command at start of text', () {
      final t1 = detectComposerTrigger('/con', 4);
      expect(t1?.kind, ComposerTriggerKind.command);
      expect(t1?.query, 'con');

      final t2 = detectComposerTrigger('/config please', 4);
      expect(t2?.kind, ComposerTriggerKind.command);
      expect(t2?.query, 'config');

      final t3 = detectComposerTrigger('/config please', 10);
      expect(t3, isNull);
    });

    test('detects @ file mention token', () {
      final t1 = detectComposerTrigger('@main.dart', 10);
      expect(t1?.kind, ComposerTriggerKind.file);
      expect(t1?.query, 'main.dart');

      final t2 = detectComposerTrigger('Check @lib/api', 14);
      expect(t2?.kind, ComposerTriggerKind.file);
      expect(t2?.query, 'lib/api');

      final t3 = detectComposerTrigger('email@example.com', 10);
      expect(t3, isNull);
    });

    test(
        'detects @ file mention token before newline without skipping into next line',
        () {
      final t = detectComposerTrigger('Review @file\nand test', 12);
      expect(t?.kind, ComposerTriggerKind.file);
      expect(t?.query, 'file');
      expect(t?.replaceStart, 7);
      expect(t?.replaceEnd, 12);
    });

    test('returns null for standard messages', () {
      expect(detectComposerTrigger('Hello world', 5), isNull);
      expect(detectComposerTrigger('', 0), isNull);
    });

    test('detects /model argument trigger', () {
      final t1 = detectComposerTrigger('/model arg', 10);
      expect(t1?.kind, ComposerTriggerKind.model);
      expect(t1?.query, 'arg');
      expect(t1?.replaceStart, 0);
      expect(t1?.replaceEnd, 10);

      final t2 = detectComposerTrigger('/model ', 7);
      expect(t2?.kind, ComposerTriggerKind.model);
      expect(t2?.query, '');
    });

    testWidgets(
        'HeadlessAutocompleteStrip fetches model suggestions and applies /model <id>',
        (tester) async {
      Uri? capturedUri;
      final client = FakeCommandHttpClient((req) {
        capturedUri = req.url;
        return http.Response(
          jsonEncode([
            {'id': 'claude-sonnet-4-6', 'label': 'Claude Sonnet 4.6'},
          ]),
          200,
          headers: {'content-type': 'application/json'},
        );
      });

      final controller = TextEditingController();
      addTearDown(controller.dispose);
      final sess = Session(
        id: 's-ac-model',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'n1',
        cwd: '/work',
        state: SessionState.idle,
        startedAt: DateTime.now(),
        lastEventAt: DateTime.now(),
        engineType: 'headless',
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            apiClientProvider.overrideWithValue(ApiClient(client: client)),
          ],
          child: MaterialApp(
            home: Scaffold(
              body: HeadlessAutocompleteStrip(
                controller: controller,
                session: sess,
                resolveHost: () async =>
                    (url: 'http://127.0.0.1:7777', authToken: null),
              ),
            ),
          ),
        ),
      );

      controller.value = const TextEditingValue(
        text: '/model ',
        selection: TextSelection.collapsed(offset: 7),
      );
      await tester.pump(const Duration(milliseconds: 180));
      await tester.pump();

      expect(capturedUri?.queryParameters['kind'], 'models');
      expect(find.text('Default Model'), findsOneWidget);
      expect(find.text('Claude Sonnet 4.6'), findsOneWidget);

      await tester.tap(find.text('Claude Sonnet 4.6'));
      await tester.pump();

      expect(controller.text, '/model claude-sonnet-4-6');
    });

    testWidgets(
        'tapping /model command chip transitions to model suggestions and tapping model chip closes strip',
        (tester) async {
      final client = FakeCommandHttpClient((req) {
        final kind = req.url.queryParameters['kind'];
        if (kind == 'commands') {
          return http.Response(
            jsonEncode([
              {
                'name': 'model',
                'trigger': '/model',
                'description': 'Set or switch LLM model',
                'category': 'Session Control',
                'execution_mode': 'slash_arg',
              },
            ]),
            200,
            headers: {'content-type': 'application/json'},
          );
        }
        return http.Response(
          jsonEncode([
            {'id': 'claude-sonnet-4-6', 'label': 'Claude Sonnet 4.6'},
          ]),
          200,
          headers: {'content-type': 'application/json'},
        );
      });

      final controller = TextEditingController();
      addTearDown(controller.dispose);
      final sess = Session(
        id: 's-ac-transition',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'n1',
        cwd: '/work',
        state: SessionState.idle,
        startedAt: DateTime.now(),
        lastEventAt: DateTime.now(),
        engineType: 'headless',
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            apiClientProvider.overrideWithValue(ApiClient(client: client)),
          ],
          child: MaterialApp(
            home: Scaffold(
              body: HeadlessAutocompleteStrip(
                controller: controller,
                session: sess,
                resolveHost: () async =>
                    (url: 'http://127.0.0.1:7777', authToken: null),
              ),
            ),
          ),
        ),
      );

      controller.value = const TextEditingValue(
        text: '/mo',
        selection: TextSelection.collapsed(offset: 3),
      );
      await tester.pump(const Duration(milliseconds: 180));
      await tester.pump();

      expect(find.text('/model'), findsOneWidget);
      await tester.tap(find.text('/model'));
      await tester.pump();
      expect(controller.text, '/model ');

      await tester.pump(const Duration(milliseconds: 180));
      await tester.pump();

      expect(find.text('Default Model'), findsOneWidget);
      expect(find.text('Claude Sonnet 4.6'), findsOneWidget);

      await tester.tap(find.text('Claude Sonnet 4.6'));
      await tester.pump();
      expect(controller.text, '/model claude-sonnet-4-6');
      expect(
        find.byKey(const ValueKey('headless_autocomplete_strip')),
        findsNothing,
      );

      await tester.pump(const Duration(milliseconds: 180));
      await tester.pump();
      expect(
        find.byKey(const ValueKey('headless_autocomplete_strip')),
        findsNothing,
      );
    });
  });

  group('HeadlessCommandDispatcher Tests', () {
    final host = HostRecord(
      name: 'local',
      url: 'http://127.0.0.1:7777',
      createdAt: DateTime.now(),
    );
    final session = Session(
      id: 's-cmd-1',
      agent: 'claude-code',
      host: 'local',
      nativeId: 'n1',
      cwd: '/work',
      state: SessionState.working,
      startedAt: DateTime.now(),
      lastEventAt: DateTime.now(),
      engineType: 'headless',
    );

    test('intercepts ! and executes shell', () async {
      final client = FakeCommandHttpClient((req) {
        return http.Response(
          jsonEncode({
            'command': 'git status',
            'cwd': '/work',
            'stdout': 'On branch main',
            'stderr': '',
            'exit_code': 0,
            'duration_ms': 10,
            'timed_out': false,
            'truncated': false,
          }),
          200,
        );
      });

      final dispatcher = HeadlessCommandDispatcher(
        apiClient: ApiClient(client: client),
        host: host,
      );

      final res = await dispatcher.dispatch(session, '! git status');
      expect(res.intercepted, isTrue);
      expect(res.card?.kind, 'shell');
      expect(res.card?.shell?.stdout, 'On branch main');
    });

    test(
      '/effort on antigravity returns info card without network call',
      () async {
        var callMade = false;
        final client = FakeCommandHttpClient((req) {
          callMade = true;
          return http.Response(jsonEncode({}), 200);
        });

        final agySession = session.copyWith(agent: 'antigravity');
        final dispatcher = HeadlessCommandDispatcher(
          apiClient: ApiClient(client: client),
          host: host,
        );

        final res = await dispatcher.dispatch(agySession, '/effort high');
        expect(res.intercepted, isTrue);
        expect(callMade, isFalse);
        expect(res.card?.statusBody, contains('Antigravity model IDs'));
      },
    );

    test(
      '/model default updates config and displays Default (<Model>) in notice card',
      () async {
        final client = FakeCommandHttpClient((req) {
          if (req.url.path.endsWith('/config')) {
            return http.Response(
              jsonEncode({
                'id': session.id,
                'agent': session.agent,
                'model': '',
                'resolved_model': 'claude-fable-5-1',
              }),
              200,
              headers: {'content-type': 'application/json'},
            );
          }
          return http.Response(jsonEncode({}), 200);
        });

        final dispatcher = HeadlessCommandDispatcher(
          apiClient: ApiClient(client: client),
          host: host,
        );

        final res = await dispatcher.dispatch(session, '/model default');
        expect(res.intercepted, isTrue);
        expect(
          res.card?.statusBody,
          equals('Model set to Default (Claude Fable 5.1)'),
        );
      },
    );

    test('/commit passes through to normal prompt dispatch', () async {
      final dispatcher = HeadlessCommandDispatcher(
        apiClient: ApiClient(client: FakeCommandHttpClient()),
        host: host,
      );

      final res = await dispatcher.dispatch(
        session,
        '/commit feat: new feature',
      );
      expect(res.intercepted, isFalse);
    });

    test(
      '/restart invokes session control restart and updates session state',
      () async {
        Uri? capturedUri;
        Session? updatedSession;
        final client = FakeCommandHttpClient((req) {
          capturedUri = req.url;
          return http.Response(jsonEncode({'status': 'restarted'}), 200);
        });

        final blockedSess = session.copyWith(
          state: SessionState.blocked,
          blocked: Blocked(
            kind: BlockKind.auth,
            reason: 'MCP needs auth',
            options: const [],
            since: DateTime.now(),
          ),
        );
        final dispatcher = HeadlessCommandDispatcher(
          apiClient: ApiClient(client: client),
          host: host,
          onSessionUpdated: (s) => updatedSession = s,
        );

        final res = await dispatcher.dispatch(blockedSess, '/restart');
        expect(res.intercepted, isTrue);
        expect(capturedUri?.path, '/v1/sessions/control');
        expect(capturedUri?.queryParameters['action'], 'restart');
        expect(capturedUri?.queryParameters['id'], blockedSess.id);
        expect(updatedSession?.state, SessionState.idle);
        expect(updatedSession?.isBlocked, isFalse);
        expect(res.card?.statusTitle, 'Session Restarted');
      },
    );
  });

  group('HeadlessCommandCardView Tests', () {
    testWidgets('Shell card renders stdout and triggers attach to prompt', (
      tester,
    ) async {
      String? attachedText;
      final card = HeadlessEphemeralCardEntry(
        id: 'shell-1',
        kind: 'shell',
        createdAt: DateTime.now(),
        shell: const ShellExecResult(
          command: 'ls',
          cwd: '/work',
          stdout: 'file1.dart\nfile2.dart',
          stderr: '',
          exitCode: 0,
          durationMs: 8,
          timedOut: false,
          truncated: false,
        ),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: HeadlessCommandCardView(
              entry: card,
              onDismiss: () {},
              onAttachToPrompt: (t) => attachedText = t,
            ),
          ),
        ),
      );
      await tester.pump();

      expect(find.text('\$ ls'), findsOneWidget);
      expect(find.text('exit 0'), findsOneWidget);
      expect(find.text('8ms'), findsOneWidget);
      expect(find.text('file1.dart\nfile2.dart'), findsOneWidget);

      await tester.tap(
        find.byKey(const ValueKey('headless_attach_to_prompt_shell-1')),
      );
      await tester.pump();

      expect(
        attachedText,
        contains('```shell\n\$ ls\nfile1.dart\nfile2.dart\n```'),
      );
    });

    testWidgets('Rewind card renders interactive turn buttons', (tester) async {
      int? selectedTurn;
      final card = HeadlessEphemeralCardEntry(
        id: 'rewind-1',
        kind: 'rewind',
        createdAt: DateTime.now(),
        rewind: RewindPreviewResult(
          sessionId: 's-1',
          agent: 'claude-code',
          totalTurns: 2,
          turns: [
            RewindTurnItem(
              turn: 1,
              timestamp: DateTime.now(),
              preview: 'Initial setup',
            ),
            RewindTurnItem(
              turn: 2,
              timestamp: DateTime.now(),
              preview: 'Add models',
            ),
          ],
        ),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: HeadlessCommandCardView(
              entry: card,
              onDismiss: () {},
              onRewindToTurn: (t) => selectedTurn = t,
            ),
          ),
        ),
      );
      await tester.pump();

      expect(
        find.byKey(const ValueKey('headless_rewind_turn_1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('headless_rewind_turn_2')),
        findsOneWidget,
      );

      await tester.tap(find.byKey(const ValueKey('headless_rewind_turn_2')));
      await tester.pump();

      expect(selectedTurn, 2);
    });

    testWidgets('Inspect card formats context and cost structured output', (
      tester,
    ) async {
      final card = HeadlessEphemeralCardEntry(
        id: 'inspect-1',
        kind: 'inspect',
        createdAt: DateTime.now(),
        inspect: HeadlessInspectData(
          kind: 'context',
          raw: {
            'model': 'claude-3-7-sonnet',
            'turn_count': 5,
            'context_limit_tokens': 200000,
            'context_used_tokens': 12000,
            'context_pct': 6.0,
            'input_tokens': 8000,
            'output_tokens': 1500,
            'cache_read_tokens': 2000,
            'thinking_tokens': 500,
            'estimated_usd': 0.035,
            'billing_note': 'Claude token rates',
          },
        ),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: HeadlessCommandCardView(entry: card, onDismiss: () {}),
          ),
        ),
      );
      await tester.pump();

      expect(find.textContaining('Model: claude-3-7-sonnet'), findsOneWidget);
      expect(
        find.textContaining('Context: 12000 / 200000 (6.0%)'),
        findsOneWidget,
      );
      expect(
        find.textContaining('Est. API: \$0.0350 (Claude token rates)'),
        findsOneWidget,
      );
    });

    testWidgets('Inspect card formats resolved_model when model is empty', (
      tester,
    ) async {
      final card = HeadlessEphemeralCardEntry(
        id: 'inspect-res',
        kind: 'inspect',
        createdAt: DateTime.now(),
        inspect: HeadlessInspectData(
          kind: 'context',
          raw: {
            'agent': 'claude-code',
            'model': '',
            'resolved_model': 'claude-fable-5-1',
            'turn_count': 1,
            'context_limit_tokens': 1000000,
            'context_used_tokens': 5000,
            'context_pct': 0.5,
          },
        ),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: HeadlessCommandCardView(entry: card, onDismiss: () {}),
          ),
        ),
      );
      await tester.pump();

      expect(
        find.textContaining('Model: Default (Claude Fable 5.1)'),
        findsOneWidget,
      );
    });

    testWidgets('Inspect card formats resolved_effort when effort is empty', (
      tester,
    ) async {
      final card = HeadlessEphemeralCardEntry(
        id: 'inspect-eff',
        kind: 'inspect',
        createdAt: DateTime.now(),
        inspect: HeadlessInspectData(
          kind: 'context',
          raw: {
            'agent': 'claude-code',
            'model': '',
            'resolved_model': 'claude-opus-4-6',
            'effort': '',
            'resolved_effort': 'high',
            'turn_count': 1,
            'context_limit_tokens': 200000,
            'context_used_tokens': 5000,
            'context_pct': 2.5,
          },
        ),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: HeadlessCommandCardView(entry: card, onDismiss: () {}),
          ),
        ),
      );
      await tester.pump();

      expect(find.textContaining('Effort: Default (high)'), findsOneWidget);
    });

    test(
        '/effort command reports resolvedEffort when effort is empty and on reset',
        () async {
      final client = FakeCommandHttpClient((req) {
        return http.Response(
          jsonEncode({
            'id': 's-eff-cmd',
            'agent': 'claude-code',
            'host': 'local',
            'native_id': 'n1',
            'cwd': '/work',
            'state': 3,
            'started_at': DateTime.now().toIso8601String(),
            'last_event_at': DateTime.now().toIso8601String(),
            'engine_type': 'headless',
            'effort': '',
            'resolved_effort': 'medium',
          }),
          200,
          headers: {'content-type': 'application/json'},
        );
      });

      final host = HostRecord(
        name: 'local',
        url: 'http://127.0.0.1:7777',
        online: true,
        createdAt: DateTime.utc(2026, 11, 1),
      );
      final sess = Session(
        id: 's-eff-cmd',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'n1',
        cwd: '/work',
        state: SessionState.idle,
        startedAt: DateTime.now(),
        lastEventAt: DateTime.now(),
        engineType: 'headless',
        effort: '',
        resolvedEffort: 'xhigh',
      );
      final dispatcher = HeadlessCommandDispatcher(
        apiClient: ApiClient(client: client),
        host: host,
      );

      final res1 = await dispatcher.dispatch(sess, '/effort');
      expect(res1.intercepted, isTrue);
      expect(res1.card?.statusBody,
          equals('Current effort tier: default (xhigh)'));

      final res2 = await dispatcher.dispatch(sess, '/effort default');
      expect(res2.intercepted, isTrue);
      expect(
          res2.card?.statusBody, equals('Effort tier set to default (medium)'));
    });
  });
}
