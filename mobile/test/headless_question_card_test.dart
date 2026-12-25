import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_markdown/flutter_markdown.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/services/external_url_launcher.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/features/chat/presentation/chat_screen.dart';
import 'package:ackbar_mobile/features/headless/presentation/headless_question_card.dart';

class _FakeHostsNotifier extends StateNotifier<List<HostRecord>>
    implements HostsNotifier {
  _FakeHostsNotifier([super.initial = const []]);
  @override
  void setHosts(List<HostRecord> hosts) => state = hosts;
  @override
  void addHost(HostRecord host) => state = [...state, host];
  @override
  void updateHost(HostRecord updatedHost) => state =
      state.map((h) => h.name == updatedHost.name ? updatedHost : h).toList();
  @override
  void removeHost(String name) =>
      state = state.where((h) => h.name != name).toList();
  @override
  Future<void> refreshHosts() async {}
}

class _EmptySSEClient extends SSEClient {
  @override
  Stream<Session> subscribeHost(
    HostRecord host, {
    void Function(HostRecord host)? onHostReconnected,
    bool? includeArchived,
    bool? includeDone,
  }) =>
      const Stream.empty();

  @override
  Stream<Session> subscribeMultipleHosts(
    List<HostRecord> hosts, {
    bool includeOffline = false,
    void Function(HostRecord host)? onHostReconnected,
    bool? includeArchived,
    bool? includeDone,
  }) =>
      const Stream.empty();
}

Session _makeBlockedSession({
  required BlockKind kind,
  Blocked? blocked,
  SessionState state = SessionState.blocked,
}) {
  final now = DateTime.utc(2026, 12, 4, 12, 0, 0);
  return Session(
    id: 'claude-code:local:sess-q-1',
    agent: 'claude-code',
    host: 'local',
    nativeId: 'sess-q-1',
    cwd: '/workspace/ackbar',
    state: state,
    blocked: blocked ??
        Blocked(
          kind: kind,
          reason: 'Need decision',
          since: now,
          question: 'Continue?',
        ),
    startedAt: now,
    lastEventAt: now,
    managed: true,
    engineType: 'headless',
    name: 'Question Test Session',
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  GoogleFonts.config.allowRuntimeFetching = false;

  group('HeadlessQuestionCard Widget Tests', () {
    testWidgets(
        'submits multi-question multi-select and custom Other answers via respondToSession',
        (tester) async {
      final recordedRequests = <Map<String, dynamic>>[];
      var resolvedCalled = false;
      final api = ApiClient(
        client: MockClient((req) async {
          if (req.url.path == '/v1/sessions/respond') {
            recordedRequests.add(jsonDecode(req.body) as Map<String, dynamic>);
            return http.Response('{"status":"ok"}', 200);
          }
          return http.Response('{}', 200);
        }),
      );
      final blocked = Blocked(
        kind: BlockKind.question,
        reason: 'Choose options',
        since: DateTime.utc(2026, 12, 4),
        question: 'Configure setup',
        questions: const [
          BlockedQuestion(
            question: 'Select modules',
            header: 'Modules',
            options: ['Auth', 'Metrics', 'Cache'],
            multiSelect: true,
          ),
          BlockedQuestion(
            question: 'Deployment target?',
            header: 'Target',
            options: ['Staging', 'Prod'],
            multiSelect: false,
          ),
        ],
      );
      final sess =
          _makeBlockedSession(kind: BlockKind.question, blocked: blocked);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: sess,
                blocked: blocked,
                onResolved: () => resolvedCalled = true,
              ),
            ),
          ),
        ),
      );
      await tester.pump();

      expect(
          find.byKey(const ValueKey('headless_question_card')), findsOneWidget);
      await tester
          .tap(find.byKey(const ValueKey('headless_question_option_0_0')));
      await tester
          .tap(find.byKey(const ValueKey('headless_question_option_0_2')));
      final otherFinder =
          find.byKey(const ValueKey('headless_question_other_option_1'));
      await tester.ensureVisible(otherFinder);
      await tester.tap(otherFinder);
      await tester.pump();

      final customInputFinder =
          find.byKey(const ValueKey('headless_question_custom_input_1'));
      await tester.ensureVisible(customInputFinder);
      await tester.enterText(customInputFinder, 'Canary');
      await tester.pump();

      final submitFinder =
          find.byKey(const ValueKey('headless_question_submit_btn'));
      await tester.ensureVisible(submitFinder);
      await tester.tap(submitFinder);
      await tester.pumpAndSettle();

      expect(resolvedCalled, isTrue);
      expect(recordedRequests, hasLength(1));
      expect(recordedRequests.first['action'], 'answer');
      expect(recordedRequests.first['value'], 'Auth, Cache; Canary');

      // Verify request_id propagation when present on Blocked
      final reqBlocked = Blocked(
        kind: BlockKind.question,
        reason: 'Pick env',
        since: DateTime.utc(2026, 12, 4),
        question: 'Env?',
        options: const ['Dev', 'Prod'],
        requestId: 'req_mobile_99',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.question, blocked: reqBlocked),
                blocked: reqBlocked,
              ),
            ),
          ),
        ),
      );
      await tester
          .tap(find.byKey(const ValueKey('headless_question_submit_btn')));
      await tester.pumpAndSettle();
      expect(recordedRequests.last['request_id'], 'req_mobile_99');
    });

    testWidgets(
        'supports approval, permission, rateLimit actions/scheduled badge, and error snackbar',
        (tester) async {
      final actions = <Map<String, dynamic>>[];
      var failRespond = false;
      final api = ApiClient(
        client: MockClient((req) async {
          if (req.url.path == '/v1/sessions/respond') {
            if (failRespond) {
              return http.Response('err', 500);
            }
            actions.add(jsonDecode(req.body) as Map<String, dynamic>);
            return http.Response('{"status":"ok"}', 200);
          }
          return http.Response('{}', 200);
        }),
      );

      // 1. Approval (Reject with feedback)
      final approvalBlock = Blocked(
        kind: BlockKind.approval,
        reason: '## Plan\n1. Update DB',
        since: DateTime.utc(2026, 12, 4),
        question: 'Approve Implementation Plan?',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.approval, blocked: approvalBlock),
                blocked: approvalBlock,
              ),
            ),
          ),
        ),
      );
      await tester
          .tap(find.byKey(const ValueKey('headless_approval_reject_btn')));
      await tester.pump();
      final feedbackFinder =
          find.byKey(const ValueKey('headless_approval_feedback_input'));
      await tester.ensureVisible(feedbackFinder);
      await tester.enterText(feedbackFinder, 'Keep SQLite');
      final sendFeedbackFinder =
          find.byKey(const ValueKey('headless_approval_submit_feedback_btn'));
      await tester.ensureVisible(sendFeedbackFinder);
      await tester.tap(sendFeedbackFinder);
      await tester.pumpAndSettle();
      expect(actions.last['action'], 'reject');
      expect(actions.last['value'], 'Keep SQLite');

      // 2. Permission (Allow) + error snackbar on failure
      final permBlock = Blocked(
        kind: BlockKind.permission,
        reason: 'Run command',
        command: 'go test ./...',
        toolName: 'Bash',
        since: DateTime.utc(2026, 12, 4),
      );
      failRespond = true;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.permission, blocked: permBlock),
                blocked: permBlock,
              ),
            ),
          ),
        ),
      );
      await tester
          .tap(find.byKey(const ValueKey('headless_permission_allow_btn')));
      await tester.pumpAndSettle();
      expect(find.text('Failed to submit response'), findsWidgets);

      failRespond = false;
      await tester
          .tap(find.byKey(const ValueKey('headless_permission_allow_btn')));
      await tester.pumpAndSettle();
      expect(actions.last['action'], 'allow');

      // 3. Rate limit (Options with action='resume', no Retry button)
      final rlOptionsBlock = Blocked(
        kind: BlockKind.rateLimit,
        reason: 'Quota reached',
        resetAt: DateTime.utc(2026, 12, 4, 15, 0),
        options: const ['Resume at 15:00', 'Resume in 1h'],
        since: DateTime.utc(2026, 12, 4),
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.rateLimit, blocked: rlOptionsBlock),
                blocked: rlOptionsBlock,
              ),
            ),
          ),
        ),
      );
      expect(find.byKey(const ValueKey('headless_rate_limit_retry_btn')),
          findsNothing);
      await tester
          .tap(find.byKey(const ValueKey('headless_rate_limit_option_1')));
      await tester.pumpAndSettle();
      expect(actions.last['action'], 'resume');
      expect(actions.last['value'], 'Resume in 1h');
      expect(find.byKey(const ValueKey('headless_rate_limit_scheduled_badge')),
          findsOneWidget);

      // 4. Rate limit already scheduled (options empty + resetAt != null) shows status badge without buttons
      final rlScheduledBlock = Blocked(
        kind: BlockKind.rateLimit,
        reason: 'Quota reached',
        resetAt: DateTime.utc(2026, 12, 4, 16, 0),
        options: const [],
        since: DateTime.utc(2026, 12, 4),
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.rateLimit, blocked: rlScheduledBlock),
                blocked: rlScheduledBlock,
              ),
            ),
          ),
        ),
      );
      expect(find.byKey(const ValueKey('headless_rate_limit_scheduled_badge')),
          findsOneWidget);
      expect(find.byKey(const ValueKey('headless_rate_limit_resume_1h_btn')),
          findsNothing);

      // 5. Rate limit fallback without options/resetAt renders Resume in 1h
      final rlFallbackBlock = Blocked(
        kind: BlockKind.rateLimit,
        reason: 'Quota reached',
        since: DateTime.utc(2026, 12, 4),
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.rateLimit, blocked: rlFallbackBlock),
                blocked: rlFallbackBlock,
              ),
            ),
          ),
        ),
      );
      await tester
          .tap(find.byKey(const ValueKey('headless_rate_limit_resume_1h_btn')));
      await tester.pumpAndSettle();
      expect(actions.last['action'], 'resume');
      expect(actions.last['value'], 'Resume in 1h');
    });

    testWidgets(
        'headless_question_dismiss_btn is enabled with no option selected, sends dismiss, and disables card on success',
        (tester) async {
      final recordedRequests = <Map<String, dynamic>>[];
      var resolvedCalled = false;
      final api = ApiClient(
        client: MockClient((req) async {
          if (req.url.path == '/v1/sessions/respond') {
            recordedRequests.add(jsonDecode(req.body) as Map<String, dynamic>);
            return http.Response('{"status":"dismissed"}', 200);
          }
          return http.Response('{}', 200);
        }),
      );
      final blocked = Blocked(
        kind: BlockKind.question,
        reason: 'Waiting for answer',
        since: DateTime.utc(2026, 12, 4),
        question: 'Provide optional notes',
        options: const [],
        requestId: 'req_mobile_dismiss_1',
      );
      final sess =
          _makeBlockedSession(kind: BlockKind.question, blocked: blocked);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: sess,
                blocked: blocked,
                onResolved: () => resolvedCalled = true,
              ),
            ),
          ),
        ),
      );
      await tester.pump();

      final submitBtnBefore = tester.widget<FilledButton>(
        find.byKey(const ValueKey('headless_question_submit_btn')),
      );
      final dismissBtnBefore = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('headless_question_dismiss_btn')),
      );
      expect(submitBtnBefore.onPressed, isNull);
      expect(dismissBtnBefore.onPressed, isNotNull);

      await tester
          .tap(find.byKey(const ValueKey('headless_question_dismiss_btn')));
      await tester.pumpAndSettle();

      expect(resolvedCalled, isTrue);
      expect(recordedRequests, hasLength(1));
      expect(recordedRequests.first['action'], 'dismiss');
      expect(recordedRequests.first['value'], '');
      expect(recordedRequests.first['request_id'], 'req_mobile_dismiss_1');

      final submitBtnAfter = tester.widget<FilledButton>(
        find.byKey(const ValueKey('headless_question_submit_btn')),
      );
      final dismissBtnAfter = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('headless_question_dismiss_btn')),
      );
      expect(submitBtnAfter.onPressed, isNull);
      expect(dismissBtnAfter.onPressed, isNull);
      expect(find.text('Dismissed'), findsOneWidget);
    });

    testWidgets(
        'single-question card deduplicates header to Input Required and renders MarkdownBody with softLineBreak',
        (tester) async {
      final api = ApiClient(
        client: MockClient((_) async => http.Response('{}', 200)),
      );
      const prompt = 'Choose **database** engine?';
      final blocked = Blocked(
        kind: BlockKind.question,
        reason: 'Waiting',
        since: DateTime.utc(2026, 12, 4),
        question: prompt,
        questions: const [
          BlockedQuestion(
            question: prompt,
            options: ['SQLite', 'Postgres'],
          ),
        ],
      );
      final sess =
          _makeBlockedSession(kind: BlockKind.question, blocked: blocked);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(session: sess, blocked: blocked),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Input Required'), findsOneWidget);
      expect(find.text(prompt), findsNothing);
      expect(find.textContaining('**'), findsNothing);

      expect(find.byType(SelectionArea), findsOneWidget);
      final mdFinder = find.byType(MarkdownBody);
      expect(mdFinder, findsOneWidget);
      final md = tester.widget<MarkdownBody>(mdFinder);
      expect(md.data, prompt);
      expect(md.softLineBreak, isTrue);
      expect(md.selectable, isFalse);
      expect(
        find.textContaining('database', findRichText: true),
        findsOneWidget,
      );
      final richTexts = tester.widgetList<RichText>(
        find.descendant(of: mdFinder, matching: find.byType(RichText)),
      );
      expect(
        richTexts.any((rt) => rt.text.toPlainText().contains('database')),
        isTrue,
      );
    });

    testWidgets(
        'multi-question card deduplicates first question to count header and keeps distinct summary headers',
        (tester) async {
      final api = ApiClient(
        client: MockClient((_) async => http.Response('{}', 200)),
      );
      final mirroredBlocked = Blocked(
        kind: BlockKind.question,
        reason: 'Need decisions',
        since: DateTime.utc(2026, 12, 4),
        question: 'Select primary region',
        questions: const [
          BlockedQuestion(
            header: 'Region',
            question: 'Select primary region',
            options: ['us-east', 'eu-west'],
          ),
          BlockedQuestion(
            header: 'Replica',
            question: 'Enable read replica?',
            options: ['Yes', 'No'],
          ),
        ],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.question, blocked: mirroredBlocked),
                blocked: mirroredBlocked,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('2 Questions'), findsOneWidget);
      expect(find.byType(MarkdownBody), findsNWidgets(2));
      expect(
        find.text('Select primary region', findRichText: true),
        findsOneWidget,
      );
      expect(
        find.text('Enable read replica?', findRichText: true),
        findsOneWidget,
      );

      // Distinct summary title continues to display in header
      final distinctBlocked = Blocked(
        kind: BlockKind.question,
        reason: 'Need decisions',
        since: DateTime.utc(2026, 12, 4),
        question: 'Cluster Topology',
        questions: mirroredBlocked.questions,
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.question, blocked: distinctBlocked),
                blocked: distinctBlocked,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Cluster Topology'), findsOneWidget);
      expect(find.text('2 Questions'), findsNothing);
    });

    testWidgets(
        'multi-line Markdown question renders via MarkdownBody without collapsing lines',
        (tester) async {
      final api = ApiClient(
        client: MockClient((_) async => http.Response('{}', 200)),
      );
      const multilinePrompt =
          'Configure **runtime**:\nFirst line\nSecond line\n- `alpha`\n- `beta`\n\n> Keep timeout under 30s';
      final blocked = Blocked(
        kind: BlockKind.question,
        reason: 'Waiting',
        since: DateTime.utc(2026, 12, 4),
        question: multilinePrompt,
        options: const ['Proceed'],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.question, blocked: blocked),
                blocked: blocked,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(tester.takeException(), isNull);
      expect(find.text('Input Required'), findsOneWidget);
      final mdFinder = find.byType(MarkdownBody);
      expect(mdFinder, findsOneWidget);
      final md = tester.widget<MarkdownBody>(mdFinder);
      expect(md.data, multilinePrompt);
      expect(md.softLineBreak, isTrue);

      final renderedPlain = tester
          .widgetList<RichText>(
            find.descendant(
              of: mdFinder,
              matching: find.byType(RichText),
            ),
          )
          .map((rt) => rt.text.toPlainText())
          .join('\n');
      expect(find.byType(SelectionArea), findsOneWidget);
      expect(renderedPlain, contains('First line\nSecond line'));
      expect(renderedPlain, contains('alpha'));
      expect(renderedPlain, contains('beta'));
      expect(renderedPlain, contains('Keep timeout under 30s'));
      expect(renderedPlain, isNot(contains('**')));
    });

    testWidgets(
        'taps Markdown link inside question card table and opens external URL',
        (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async {},
      );
      final api = ApiClient(
        client: MockClient((_) async => http.Response('{}', 200)),
      );
      const tablePrompt = '| Check | Link |\n'
          '| --- | --- |\n'
          '| Runbook | [Open Runbook](https://example.com/runbook) |';
      final blocked = Blocked(
        kind: BlockKind.question,
        reason: 'Waiting',
        since: DateTime.utc(2026, 12, 4),
        question: tablePrompt,
        options: const ['Approve'],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            apiClientProvider.overrideWithValue(api),
            externalUrlLauncherProvider.overrideWithValue(launcher),
          ],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: _makeBlockedSession(
                    kind: BlockKind.question, blocked: blocked),
                blocked: blocked,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      final richFinder = find.descendant(
        of: find.byType(SelectionArea),
        matching: find.byType(RichText),
      );
      var tapped = false;
      for (final element in richFinder.evaluate()) {
        final renderObj = element.renderObject;
        if (renderObj is! RenderParagraph) continue;
        final plain = renderObj.text.toPlainText();
        final start = plain.indexOf('Open Runbook');
        if (start == -1) continue;
        final boxes = renderObj.getBoxesForSelection(
          TextSelection(
            baseOffset: start,
            extentOffset: start + 'Open Runbook'.length,
          ),
        );
        await tester
            .tapAt(renderObj.localToGlobal(boxes.first.toRect().center));
        await tester.pumpAndSettle();
        tapped = true;
        break;
      }
      expect(tapped, isTrue);
      expect(tester.takeException(), isNull);
      expect(opened, ['https://example.com/runbook']);
    });
  });

  group('ChatScreen Blocked Question Hydration Tests', () {
    testWidgets(
        'renders HeadlessQuestionCard instead of Working indicator when transcript in_flight_turn has blocked even if session state is working',
        (tester) async {
      final responded = <Map<String, dynamic>>[];
      var failRespond = false;
      final mockClient = MockClient((req) async {
        if (req.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-q-1',
              'native_id': 'sess-q-1',
              'agent': 'claude-code',
              'title': 'Question Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [
                {
                  'role': 'user',
                  'content': 'Configure DB',
                  'turn_id': 'turn-q-1',
                  'timestamp': '2026-12-04T12:00:00Z',
                },
                {
                  'role': 'assistant',
                  'content': 'Before configuring:',
                  'tool_calls': ['AskUserQuestion: Pick engine?'],
                  'turn_id': 'turn-q-1',
                  'in_flight': false,
                  'timestamp': '2026-12-04T12:00:01Z',
                },
              ],
              'in_flight_turn': {
                'turn_id': 'turn-q-1',
                'last_seq': 4,
                'active': false,
                'blocked': {
                  'kind': 'question',
                  'request_id': 'req_chat_1',
                  'reason': 'Waiting for input',
                  'question': 'Pick engine?',
                  'options': ['SQLite', 'Postgres'],
                },
              },
            }),
            200,
          );
        }
        if (req.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (req.url.path == '/v1/sessions/respond') {
          if (failRespond) {
            return http.Response('err', 500);
          }
          responded.add(jsonDecode(req.body) as Map<String, dynamic>);
          return http.Response('{"status":"ok"}', 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      // Stale working state in fleetSessionsProvider / initial session
      final staleSession = Session(
        id: 'claude-code:local:sess-q-1',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'sess-q-1',
        cwd: '/workspace/ackbar',
        state: SessionState.working,
        startedAt: DateTime.utc(2026, 12, 4, 12, 0, 0),
        lastEventAt: DateTime.utc(2026, 12, 4, 12, 0, 0),
        managed: true,
        engineType: 'headless',
        name: 'Question Test Session',
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            apiClientProvider.overrideWithValue(api),
            sseClientProvider.overrideWithValue(_EmptySSEClient()),
            hostsListProvider.overrideWith((_) => _FakeHostsNotifier([
                  HostRecord(
                    name: 'local',
                    url: 'http://127.0.0.1:7777',
                    online: true,
                    createdAt: DateTime.utc(2026, 12, 4),
                  ),
                ])),
          ],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: ChatScreen(session: staleSession),
          ),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(
          find.byKey(const ValueKey('headless_question_card')), findsOneWidget);
      expect(find.text('Working...'), findsNothing);
      expect(find.byIcon(Icons.stop_circle_rounded), findsNothing);
      expect(find.text('Postgres'), findsOneWidget);

      // Select Postgres and fail HTTP once -> card stays mounted with error & preserves selection
      await tester
          .tap(find.byKey(const ValueKey('headless_question_option_0_1')));
      await tester.pump();
      failRespond = true;
      await tester
          .tap(find.byKey(const ValueKey('headless_question_submit_btn')));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(
          find.byKey(const ValueKey('headless_question_card')), findsOneWidget);
      expect(find.text('Failed to submit response'), findsWidgets);
      expect(find.text('Working...'), findsNothing);

      // Retry submit -> succeeds with preserved selection ('Postgres') and forwards request_id
      failRespond = false;
      final retrySubmitFinder =
          find.byKey(const ValueKey('headless_question_submit_btn'));
      await tester.ensureVisible(retrySubmitFinder);
      await tester.tap(retrySubmitFinder);
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(responded, hasLength(1));
      expect(responded.first['action'], 'answer');
      expect(responded.first['value'], 'Postgres');
      expect(responded.first['request_id'], 'req_chat_1');
      expect(
          find.byKey(const ValueKey('headless_question_card')), findsNothing);
      expect(find.text('Working...'), findsOneWidget);
    });

    testWidgets(
        'scheduling rateLimit in ChatScreen keeps session blocked and shows scheduled badge',
        (tester) async {
      final responded = <Map<String, dynamic>>[];
      final rlSession = Session(
        id: 'claude-code:local:sess-rl-1',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'sess-rl-1',
        cwd: '/workspace/ackbar',
        state: SessionState.blocked,
        blocked: Blocked(
          kind: BlockKind.rateLimit,
          reason: 'Quota exceeded',
          resetAt: DateTime.utc(2026, 12, 4, 15, 0),
          options: const ['Resume at 15:00', 'Resume in 1h'],
          since: DateTime.utc(2026, 12, 4),
        ),
        startedAt: DateTime.utc(2026, 12, 4),
        lastEventAt: DateTime.utc(2026, 12, 4),
        managed: true,
        engineType: 'headless',
        name: 'Rate Limit Session',
      );
      final mockClient = MockClient((req) async {
        if (req.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': rlSession.id,
              'messages': const [],
              'in_flight_turn': {
                'turn_id': 'turn-rl-1',
                'last_seq': 1,
                'active': false,
                'blocked': rlSession.blocked!.toJson(),
              },
            }),
            200,
          );
        }
        if (req.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (req.url.path == '/v1/sessions/respond') {
          responded.add(jsonDecode(req.body) as Map<String, dynamic>);
          return http.Response('{"status":"scheduled"}', 200);
        }
        return http.Response('[]', 200);
      });

      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(ApiClient(client: mockClient)),
          sseClientProvider.overrideWithValue(_EmptySSEClient()),
          hostsListProvider.overrideWith((_) => _FakeHostsNotifier([
                HostRecord(
                  name: 'local',
                  url: 'http://127.0.0.1:7777',
                  online: true,
                  createdAt: DateTime.utc(2026, 12, 4),
                ),
              ])),
        ],
      );
      addTearDown(container.dispose);
      container.read(fleetSessionsProvider.notifier).setSessions([rlSession]);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: ChatScreen(session: rlSession),
          ),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      await tester
          .tap(find.byKey(const ValueKey('headless_rate_limit_option_1')));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(responded, hasLength(1));
      expect(responded.first['action'], 'resume');
      expect(responded.first['value'], 'Resume in 1h');
      final updated = container
          .read(fleetSessionsProvider)
          .firstWhere((s) => s.id == rlSession.id);
      expect(updated.state, SessionState.blocked);
      expect(updated.blocked?.options, isEmpty);
      expect(find.byKey(const ValueKey('headless_rate_limit_scheduled_badge')),
          findsOneWidget);
      expect(find.text('Working...'), findsNothing);
    });

    testWidgets(
        'dismissing non-control question returns ChatScreen to idle while stdio_control dismiss keeps working state',
        (tester) async {
      final responded = <Map<String, dynamic>>[];
      var respondBody = '{"status":"dismissed","state":"idle"}';
      final qSession = _makeBlockedSession(
        kind: BlockKind.question,
        blocked: Blocked(
          kind: BlockKind.question,
          requestId: 'req_chat_dismiss_1',
          reason: 'Need input',
          question: 'Pick engine?',
          options: const ['SQLite', 'Postgres'],
          since: DateTime.utc(2026, 12, 4),
        ),
      );
      Blocked? activeBlocked = qSession.blocked!;
      final mockClient = MockClient((req) async {
        if (req.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': qSession.id,
              'messages': const [],
              'in_flight_turn': activeBlocked == null
                  ? null
                  : {
                      'turn_id': 'turn-q-dismiss',
                      'last_seq': 2,
                      'active': false,
                      'blocked': activeBlocked!.toJson(),
                    },
            }),
            200,
          );
        }
        if (req.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (req.url.path == '/v1/sessions/respond') {
          responded.add(jsonDecode(req.body) as Map<String, dynamic>);
          activeBlocked = null;
          return http.Response(respondBody, 200);
        }
        return http.Response('[]', 200);
      });

      final container1 = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(ApiClient(client: mockClient)),
          sseClientProvider.overrideWithValue(_EmptySSEClient()),
          hostsListProvider.overrideWith((_) => _FakeHostsNotifier([
                HostRecord(
                  name: 'local',
                  url: 'http://127.0.0.1:7777',
                  online: true,
                  createdAt: DateTime.utc(2026, 12, 4),
                ),
              ])),
        ],
      );
      addTearDown(container1.dispose);
      container1.read(fleetSessionsProvider.notifier).setSessions([qSession]);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container1,
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: ChatScreen(
              key: const ValueKey('chat_dismiss_idle'),
              session: qSession,
            ),
          ),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      await tester
          .tap(find.byKey(const ValueKey('headless_question_dismiss_btn')));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(responded, hasLength(1));
      expect(responded.first['action'], 'dismiss');
      expect(
          find.byKey(const ValueKey('headless_question_card')), findsNothing);
      expect(find.text('Working...'), findsNothing);
      expect(find.byIcon(Icons.stop_circle_rounded), findsNothing);
      expect(
        container1
            .read(fleetSessionsProvider)
            .firstWhere((s) => s.id == qSession.id)
            .state,
        SessionState.idle,
      );

      // stdio_control dismiss keeps working state and cancel button
      respondBody = '{"status":"ok","mode":"stdio_control","state":"working"}';
      final ctrlSession = _makeBlockedSession(
        kind: BlockKind.question,
        blocked: Blocked(
          kind: BlockKind.question,
          requestId: 'req_chat_dismiss_2',
          reason: 'Need input',
          question: 'Pick engine?',
          options: const ['SQLite', 'Postgres'],
          since: DateTime.utc(2026, 12, 4),
        ),
      );
      activeBlocked = ctrlSession.blocked!;
      final container2 = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(ApiClient(client: mockClient)),
          sseClientProvider.overrideWithValue(_EmptySSEClient()),
          hostsListProvider.overrideWith((_) => _FakeHostsNotifier([
                HostRecord(
                  name: 'local',
                  url: 'http://127.0.0.1:7777',
                  online: true,
                  createdAt: DateTime.utc(2026, 12, 4),
                ),
              ])),
        ],
      );
      addTearDown(container2.dispose);
      container2
          .read(fleetSessionsProvider.notifier)
          .setSessions([ctrlSession]);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container2,
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: ChatScreen(
              key: const ValueKey('chat_dismiss_ctrl'),
              session: ctrlSession,
            ),
          ),
        ),
      );
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      await tester
          .tap(find.byKey(const ValueKey('headless_question_dismiss_btn')));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(responded, hasLength(2));
      expect(
          find.byKey(const ValueKey('headless_question_card')), findsNothing);
      expect(find.text('Working...'), findsOneWidget);
      expect(find.byIcon(Icons.stop_circle_rounded), findsOneWidget);
      expect(
        container2
            .read(fleetSessionsProvider)
            .firstWhere((s) => s.id == ctrlSession.id)
            .state,
        SessionState.working,
      );
    });
  });

  group('HeadlessQuestionCard In-Flight Supersession Tests', () {
    testWidgets(
        'does not mark new block answered or call onResolved when previous submit completes after block replacement',
        (tester) async {
      final firstResponse = Completer<http.Response>();
      var respondCount = 0;
      var resolvedCalls = 0;
      final api = ApiClient(
        client: MockClient((req) async {
          if (req.url.path == '/v1/sessions/respond') {
            respondCount++;
            return firstResponse.future;
          }
          return http.Response('{}', 200);
        }),
      );

      final block1 = Blocked(
        kind: BlockKind.question,
        reason: 'Q1',
        requestId: 'req_sub_1',
        since: DateTime.utc(2026, 12, 4, 12, 0),
        question: 'First?',
        options: const ['One'],
      );
      final block2 = Blocked(
        kind: BlockKind.question,
        reason: 'Q2',
        requestId: 'req_sub_2',
        since: DateTime.utc(2026, 12, 4, 12, 1),
        question: 'Second?',
        options: const ['Two'],
      );
      final sess =
          _makeBlockedSession(kind: BlockKind.question, blocked: block1);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: sess,
                blocked: block1,
                onResolved: () => resolvedCalls++,
              ),
            ),
          ),
        ),
      );

      await tester
          .tap(find.byKey(const ValueKey('headless_question_submit_btn')));
      await tester.pump();
      expect(respondCount, 1);

      // Replace card with block2 while block1 submit is still in-flight
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: sess.copyWith(blocked: block2),
                blocked: block2,
                onResolved: () => resolvedCalls++,
              ),
            ),
          ),
        ),
      );
      await tester.pump();

      firstResponse.complete(http.Response('{"status":"ok"}', 200));
      await tester.pumpAndSettle();
      expect(resolvedCalls, 0);
      expect(find.text('Second?'), findsOneWidget);
      final submitBtn = tester.widget<FilledButton>(
        find.byKey(const ValueKey('headless_question_submit_btn')),
      );
      expect(submitBtn.onPressed, isNotNull);
    });

    testWidgets(
        'does not show error or snackbar on new block when superseded submit fails',
        (tester) async {
      final firstResponse = Completer<http.Response>();
      final api = ApiClient(
        client: MockClient((req) async {
          if (req.url.path == '/v1/sessions/respond') {
            return firstResponse.future;
          }
          return http.Response('{}', 200);
        }),
      );

      final block1 = Blocked(
        kind: BlockKind.question,
        reason: 'Q1',
        requestId: 'req_fail_1',
        since: DateTime.utc(2026, 12, 4, 12, 0),
        question: 'First?',
        options: const ['One'],
      );
      final block2 = Blocked(
        kind: BlockKind.question,
        reason: 'Q2',
        requestId: 'req_fail_2',
        since: DateTime.utc(2026, 12, 4, 12, 1),
        question: 'Second?',
        options: const ['Two'],
      );
      final sess =
          _makeBlockedSession(kind: BlockKind.question, blocked: block1);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(session: sess, blocked: block1),
            ),
          ),
        ),
      );
      await tester
          .tap(find.byKey(const ValueKey('headless_question_submit_btn')));
      await tester.pump();

      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiClientProvider.overrideWithValue(api)],
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: Scaffold(
              body: HeadlessQuestionCard(
                session: sess.copyWith(blocked: block2),
                blocked: block2,
              ),
            ),
          ),
        ),
      );
      await tester.pump();

      firstResponse.complete(http.Response('err', 500));
      await tester.pumpAndSettle();
      expect(find.text('Failed to submit response'), findsNothing);
      expect(find.text('Second?'), findsOneWidget);
    });
  });
}
