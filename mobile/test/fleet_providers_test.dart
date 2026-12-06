import 'dart:async';
import 'dart:convert';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/plan.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';

final _testSessions = [
  Session(
    id: 'claude-code:local:8492',
    agent: 'claude-code',
    host: 'local',
    nativeId: '8492',
    cwd: '~/Work/Ackbar/mobile',
    projectKey: 'Mobile Engineering',
    nodePath: 'Mobile Engineering/Flutter Client',
    gitBranch: 'feat/mobile-tabs',
    state: SessionState.working,
    activity: 'Compiling high-fidelity Flutter screens & theme widgets...',
    contextPct: 71,
    startedAt: DateTime.now().subtract(const Duration(minutes: 14)),
    lastEventAt: DateTime.now().subtract(const Duration(seconds: 40)),
    managed: true,
    tmuxName: 'ackbar-claude-8492',
    pid: 48210,
    customTitle: 'Scaffold mobile Flutter UI shell & Stitch theme tokens',
  ),
  Session(
    id: 'antigravity:devbox:8491',
    agent: 'antigravity',
    host: 'devbox',
    nativeId: '8491',
    cwd: '~/Development/ackbard/internal/daemon',
    projectKey: 'Infrastructure / ackbard',
    nodePath: 'Infrastructure / ackbard/Backend Server',
    gitBranch: 'feat/sqlite-sse',
    state: SessionState.blocked,
    blocked: Blocked(
      kind: BlockKind.question,
      reason: 'Database schema migration requires database driver confirmation',
      since: DateTime.now().subtract(const Duration(minutes: 8)),
      question:
          'Which SQLite driver implementation should be used for pure Go cross-compilation without CGO dependencies?',
      options: [
        'modernc.org/sqlite (Pure Go, no CGO, Recommended)',
        'mattn/go-sqlite3 (Requires CGO, faster on Linux)',
      ],
    ),
    activity: 'Waiting for user choice on SQLite driver...',
    contextPct: 88,
    startedAt: DateTime.now().subtract(const Duration(minutes: 48)),
    lastEventAt: DateTime.now().subtract(const Duration(minutes: 8)),
    managed: true,
    tmuxName: 'ackbar-agy-8491',
    pid: 59302,
    customTitle: 'SQLite schema migrations & multi-agent persistence',
  ),
  Session(
    id: 'codex:local:8488',
    agent: 'codex',
    host: 'local',
    nativeId: '8488',
    cwd: '~/Work/Ackbar/internal/tmux',
    projectKey: 'Infrastructure / ackbard',
    nodePath: 'Infrastructure / ackbard/Tmux Supervisor',
    gitBranch: 'refactor/tmux-pty',
    state: SessionState.idle,
    activity: 'Completed tmux pty session spawn wrapper tests',
    contextPct: 35,
    startedAt: DateTime.now().subtract(const Duration(hours: 1, minutes: 15)),
    lastEventAt: DateTime.now().subtract(const Duration(minutes: 22)),
    managed: true,
    tmuxName: 'ackbar-codex-8488',
    pid: 31044,
    customTitle: 'Refactor tmux process supervisor pty wrapper',
  ),
  Session(
    id: 'claude-code:devbox:8472',
    agent: 'claude-code',
    host: 'devbox',
    nativeId: '8472',
    cwd: '~/Work/AcmePlatform/billing',
    projectKey: 'Payment & Billing',
    nodePath: 'Payment & Billing/Stripe Webhooks',
    gitBranch: 'fix/webhook-retry',
    state: SessionState.working,
    activity: 'Running test: go test -v ./internal/billing/... (Step 3/5)',
    contextPct: 54,
    startedAt: DateTime.now().subtract(const Duration(minutes: 6)),
    lastEventAt: DateTime.now().subtract(const Duration(seconds: 15)),
    managed: true,
    tmuxName: 'ackbar-claude-8472',
    pid: 12049,
    customTitle: 'Stripe webhook idempotency and retry queue',
  ),
  Session(
    id: 'antigravity:local:8460',
    agent: 'antigravity',
    host: 'local',
    nativeId: '8460',
    cwd: '~/Work/AcmePlatform/web',
    projectKey: 'Acme Web Platform',
    nodePath: 'Acme Web Platform/Frontend React',
    gitBranch: 'main',
    state: SessionState.idle,
    activity: 'Waiting for new user prompt',
    contextPct: 22,
    startedAt: DateTime.now().subtract(const Duration(hours: 3)),
    lastEventAt: DateTime.now().subtract(const Duration(minutes: 45)),
    managed: false,
    pid: 29012,
    customTitle: 'React 19 Server Components Migration',
  ),
];

void main() {
  group('Navigation & Filter State Providers Tests', () {
    test('Initial filter and navigation index states', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);

      expect(container.read(mainTabNavIndexProvider), equals(0));
      expect(container.read(fleetSearchQueryProvider), equals(''));
      expect(container.read(fleetFilterIndexProvider), equals(0));
      expect(container.read(attentionFilterIndexProvider), equals(0));
      expect(container.read(plansFilterIndexProvider), equals(0));

      // Test state mutation
      container.read(mainTabNavIndexProvider.notifier).state = 2;
      container.read(fleetSearchQueryProvider.notifier).state = 'Stripe';
      container.read(fleetFilterIndexProvider.notifier).state = 1;

      expect(container.read(mainTabNavIndexProvider), equals(2));
      expect(container.read(fleetSearchQueryProvider), equals('Stripe'));
      expect(container.read(fleetFilterIndexProvider), equals(1));
    });
  });

  group('DecisionAuditNotifier & decisionAuditProvider Tests', () {
    test('Initial state starts empty (pure live state)', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);

      final audits = container.read(decisionAuditProvider);
      expect(audits, isEmpty);
    });

    test('recordDecision prepends new entry to list', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);

      final notifier = container.read(decisionAuditProvider.notifier);

      notifier.recordDecision(
        sessionId: 'claude-code:local:9999',
        sessionTitle: 'Test Feature Unit Tests',
        agent: 'Claude Code',
        host: 'local',
        actionType: 'allowed',
        summary: 'Allowed execution: flutter test',
      );

      final updated = container.read(decisionAuditProvider);
      expect(updated.length, equals(1));
      expect(updated.first.sessionId, equals('claude-code:local:9999'));
      expect(updated.first.actionType, equals('allowed'));
      expect(updated.first.summary, equals('Allowed execution: flutter test'));
    });
  });

  group('HostsNotifier & hostsListProvider Tests', () {
    late ApiClient mockApiClient;

    setUp(() {
      SharedPreferences.setMockInitialValues({});
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/version') {
          return http.Response(jsonEncode({'version': 'v0.2.2'}), 200);
        }
        return http.Response('[]', 200);
      });
      mockApiClient = ApiClient(client: mockClient);
    });

    tearDown(() {
      mockApiClient.dispose();
    });

    test('Initial state starts empty (pure live state)', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
        ],
      );
      addTearDown(container.dispose);

      final hosts = container.read(hostsListProvider);
      expect(hosts, isEmpty);
    });

    test('addHost adds host to state', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
        ],
      );
      addTearDown(container.dispose);

      final notifier = container.read(hostsListProvider.notifier);
      final newHost = HostRecord(
        name: 'staging-node',
        url: 'http://10.0.0.99:7777',
        tailscaleIp: '100.99.1.1',
        createdAt: DateTime.now(),
      );

      notifier.addHost(newHost);
      final hosts = container.read(hostsListProvider);
      expect(hosts.length, equals(1));
      expect(hosts.first.name, equals('staging-node'));
    });

    test('removeHost removes host by name or url', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
        ],
      );
      addTearDown(container.dispose);

      final notifier = container.read(hostsListProvider.notifier);
      notifier.addHost(HostRecord(
        name: 'test-host',
        url: 'http://100.117.71.84:7777',
        createdAt: DateTime.now(),
      ));
      expect(container.read(hostsListProvider).length, equals(1));

      notifier.removeHost('test-host');
      expect(container.read(hostsListProvider), isEmpty);
    });
  });

  group('PlansNotifier & plansListProvider Tests', () {
    test('Initial state starts empty and quickApprovePlan updates plan', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);

      final notifier = container.read(plansListProvider.notifier);
      notifier.setPlans([
        PlanDocument(
          id: 'PLAN-TEST-1',
          title: 'Test Plan',
          agent: 'Claude Code',
          host: 'local',
          project: 'Ackbar',
          goal: 'Test goal',
          userReviewCallout: 'Warning',
          filesChanged: 2,
          addedLines: 50,
          deletedLines: 10,
          status: PlanStatus.pendingReview,
          createdAt: DateTime.now(),
        ),
      ]);

      expect(container.read(plansListProvider).length, equals(1));
      notifier.quickApprovePlan('PLAN-TEST-1');

      final approvedPlan = container.read(plansListProvider).first;
      expect(approvedPlan.status, equals(PlanStatus.approved));
      expect(approvedPlan.isApproved, isTrue);
    });
  });

  group('FleetSessionsNotifier & fleetSessionsProvider Tests', () {
    late ApiClient mockApiClient;
    late SSEClient mockSseClient;

    setUp(() {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions') {
          return http.Response(jsonEncode([]), 200);
        }
        if (request.url.path == '/v1/sessions/respond') {
          return http.Response(jsonEncode({'status': 'ok'}), 200);
        }
        if (request.url.path == '/v1/sessions/control') {
          return http.Response(jsonEncode({'status': 'ok'}), 200);
        }
        return http.Response('', 200);
      });
      mockApiClient = ApiClient(client: mockClient);
      mockSseClient = SSEClient(client: mockClient);
    });

    tearDown(() {
      mockApiClient.dispose();
      mockSseClient.dispose();
    });

    test(
        'respondToSession unblocks session optimistically and adds audit entry',
        () async {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions(_testSessions);

      final ok = await notifier.respondToSession(
        sessionId: 'antigravity:devbox:8491',
        action: 'allow',
        value: 'modernc.org/sqlite',
        answerSummary: 'Selected modernc.org/sqlite driver',
      );

      expect(ok, isTrue);

      final sessions = container.read(fleetSessionsProvider);
      final session =
          sessions.firstWhere((s) => s.id == 'antigravity:devbox:8491');
      expect(session.state, equals(SessionState.working));
      expect(session.blocked, isNull);

      final audits = container.read(decisionAuditProvider);
      expect(audits.first.sessionId, equals('antigravity:devbox:8491'));
      expect(
          audits.first.summary, equals('Selected modernc.org/sqlite driver'));
    });

    test(
        'respondToSession supports optimistic: false, forwards blocked.requestId, and keeps rateLimit blocked',
        () async {
      final recordedBodies = <Map<String, dynamic>>[];
      var failHttp = true;
      final delayedClient = ApiClient(
        client: MockClient((request) async {
          if (request.url.path == '/v1/sessions/respond') {
            recordedBodies
                .add(jsonDecode(request.body) as Map<String, dynamic>);
            return failHttp
                ? http.Response('err', 500)
                : http.Response('{"status":"scheduled"}', 200);
          }
          return http.Response('[]', 200);
        }),
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(delayedClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      final rlSess = Session(
        id: 'claude-code:devbox:rl-1',
        agent: 'claude-code',
        host: 'devbox',
        nativeId: 'rl-1',
        cwd: '/repo',
        state: SessionState.blocked,
        blocked: Blocked(
          kind: BlockKind.rateLimit,
          reason: 'Limit hit',
          since: DateTime.utc(2026, 12, 4),
          requestId: 'req_rl_7',
          resetAt: DateTime.utc(2026, 12, 4, 15, 0),
          options: const ['Resume at 15:00', 'Resume in 1h'],
        ),
        startedAt: DateTime.utc(2026, 12, 4),
        lastEventAt: DateTime.utc(2026, 12, 4),
        managed: true,
        engineType: 'headless',
      );
      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions([rlSess]);

      final okFail = await notifier.respondToSession(
        sessionId: rlSess.id,
        action: 'resume',
        value: 'Resume in 1h',
        optimistic: false,
      );
      expect(okFail, isFalse);
      final unchanged = container
          .read(fleetSessionsProvider)
          .firstWhere((s) => s.id == rlSess.id);
      expect(unchanged.blocked?.options, hasLength(2));
      expect(recordedBodies.last['request_id'], equals('req_rl_7'));

      failHttp = false;
      final okPass = await notifier.respondToSession(
        sessionId: rlSess.id,
        action: 'resume',
        value: 'Resume in 1h',
        optimistic: false,
      );
      expect(okPass, isTrue);
      final scheduled = container
          .read(fleetSessionsProvider)
          .firstWhere((s) => s.id == rlSess.id);
      expect(scheduled.state, equals(SessionState.blocked));
      expect(scheduled.blocked?.options, isEmpty);
      expect(scheduled.activity, contains('Scheduled auto-resume:'));
    });

    test(
        'respondToSession with optimistic: false preserves SSE state change even with older host timestamp',
        () async {
      final httpCompleter = Completer<http.Response>();
      final delayedClient = ApiClient(
        client: MockClient((request) async {
          if (request.url.path == '/v1/sessions/respond') {
            return httpCompleter.future;
          }
          return http.Response('[]', 200);
        }),
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(delayedClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      final blockedSess = Session(
        id: 'claude-code:devbox:skew-1',
        agent: 'claude-code',
        host: 'devbox',
        nativeId: 'skew-1',
        cwd: '/repo',
        state: SessionState.blocked,
        blocked: Blocked(
          kind: BlockKind.question,
          reason: 'Pick',
          question: 'Pick?',
          requestId: 'req_skew_1',
          options: const ['A'],
          since: DateTime.utc(2026, 12, 4),
        ),
        startedAt: DateTime.utc(2026, 12, 4),
        lastEventAt: DateTime.utc(2026, 12, 4),
        managed: true,
        engineType: 'headless',
      );
      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions([blockedSess]);

      final fut = notifier.respondToSession(
        sessionId: blockedSess.id,
        action: 'answer',
        value: 'A',
        optimistic: false,
      );

      // Simulate SSE transitioning session to idle with an older host clock timestamp mid-request
      notifier.upsertSession(
        blockedSess.copyWith(
          state: SessionState.idle,
          clearBlocked: true,
          activity: 'Completed on host',
          lastEventAt: DateTime.utc(2025, 1, 1),
        ),
      );

      httpCompleter.complete(http.Response('{"status":"ok"}', 200));
      expect(await fut, isTrue);

      final current = container
          .read(fleetSessionsProvider)
          .firstWhere((s) => s.id == blockedSess.id);
      expect(current.state, equals(SessionState.idle));
      expect(current.activity, equals('Completed on host'));
    });

    test(
        'respondToSessionWithResult sets SessionState.working for stdio_control dismiss and SessionState.idle for non-control dismissed',
        () async {
      var respondBody = '{"status":"dismissed","state":"idle"}';
      final client = ApiClient(
        client: MockClient((request) async {
          if (request.url.path == '/v1/sessions/respond') {
            return http.Response(respondBody, 200);
          }
          return http.Response('[]', 200);
        }),
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(client),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      final nonCtrlSess = Session(
        id: 'antigravity:devbox:q-nonctrl',
        agent: 'antigravity',
        host: 'devbox',
        nativeId: 'q-nonctrl',
        cwd: '/repo',
        state: SessionState.blocked,
        blocked: Blocked(
          kind: BlockKind.question,
          reason: 'Need input',
          question: 'Pick?',
          requestId: 'req_q_nonctrl',
          options: const ['A', 'B'],
          since: DateTime.utc(2026, 12, 4),
        ),
        startedAt: DateTime.utc(2026, 12, 4),
        lastEventAt: DateTime.utc(2026, 12, 4),
        managed: true,
        engineType: 'headless',
      );
      final ctrlSess = nonCtrlSess.copyWith(
        id: 'claude-code:devbox:q-ctrl',
        agent: 'claude-code',
        nativeId: 'q-ctrl',
      );
      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions([nonCtrlSess, ctrlSess]);

      final resIdle = await notifier.respondToSessionWithResult(
        sessionId: nonCtrlSess.id,
        action: 'dismiss',
        optimistic: false,
      );
      expect(resIdle.ok, isTrue);
      expect(resIdle.isDismissedIdle, isTrue);
      final afterIdle = container
          .read(fleetSessionsProvider)
          .firstWhere((s) => s.id == nonCtrlSess.id);
      expect(afterIdle.state, equals(SessionState.idle));
      expect(afterIdle.blocked, isNull);

      respondBody = '{"status":"ok","mode":"stdio_control","state":"working"}';
      final resWorking = await notifier.respondToSessionWithResult(
        sessionId: ctrlSess.id,
        action: 'dismiss',
        optimistic: true,
      );
      expect(resWorking.ok, isTrue);
      expect(resWorking.isDismissedIdle, isFalse);
      expect(resWorking.mode, equals('stdio_control'));
      final afterWorking = container
          .read(fleetSessionsProvider)
          .firstWhere((s) => s.id == ctrlSess.id);
      expect(afterWorking.state, equals(SessionState.working));
      expect(afterWorking.blocked, isNull);
    });
  });

  group('filteredSessionsProvider & groupedSessionsProvider Tests', () {
    late ApiClient mockApiClient;
    late SSEClient mockSseClient;

    setUp(() {
      final mockClient =
          MockClient((request) async => http.Response('[]', 200));
      mockApiClient = ApiClient(client: mockClient);
      mockSseClient = SSEClient(client: mockClient);
    });

    tearDown(() {
      mockApiClient.dispose();
      mockSseClient.dispose();
    });

    test('Filter tabs work correctly with seeded sessions', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      container.read(fleetSessionsProvider.notifier).setSessions(_testSessions);

      // Tab 0: All
      container.read(fleetFilterIndexProvider.notifier).state = 0;
      expect(container.read(filteredSessionsProvider).length, equals(5));

      // Tab 1: Working
      container.read(fleetFilterIndexProvider.notifier).state = 1;
      final working = container.read(filteredSessionsProvider);
      expect(working.length, equals(2));
      expect(working.every((s) => s.state == SessionState.working), isTrue);

      // Tab 2: Blocked / Attention
      container.read(fleetFilterIndexProvider.notifier).state = 2;
      final blocked = container.read(filteredSessionsProvider);
      expect(blocked.length, equals(1));
      expect(blocked.first.isBlocked, isTrue);

      // Tab 3: Idle
      container.read(fleetFilterIndexProvider.notifier).state = 3;
      final idle = container.read(filteredSessionsProvider);
      expect(idle.length, equals(2));
      expect(idle.every((s) => s.state == SessionState.idle), isTrue);
    });

    test('Search query matches title, agent, and branch', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      container.read(fleetSessionsProvider.notifier).setSessions(_testSessions);

      // Search for 'Stripe'
      container.read(fleetSearchQueryProvider.notifier).state = 'Stripe';
      final matchStripe = container.read(filteredSessionsProvider);
      expect(matchStripe.length, equals(1));
      expect(matchStripe.first.id, equals('claude-code:devbox:8472'));
    });

    test('groupedSessionsProvider groups by projectDisplayName', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      container.read(fleetSessionsProvider.notifier).setSessions(_testSessions);

      final grouped = container.read(groupedSessionsProvider);
      expect(grouped.containsKey('Mobile Engineering'), isTrue);
      expect(grouped.containsKey('ackbard'), isTrue);
      expect(grouped.containsKey('Payment & Billing'), isTrue);
      expect(grouped.containsKey('Acme Web Platform'), isTrue);
    });

    test(
        'filteredSessionsProvider sorts sessions by latest interaction descending',
        () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      container.read(fleetSessionsProvider.notifier).setSessions(_testSessions);

      final sessions = container.read(filteredSessionsProvider);
      expect(sessions.length, equals(5));
      // First session should be the one with lastEventAt 15s ago: 'claude-code:devbox:8472'
      expect(sessions.first.id, equals('claude-code:devbox:8472'));
      // Second session should be the one with lastEventAt 40s ago: 'claude-code:local:8492'
      expect(sessions[1].id, equals('claude-code:local:8492'));
    });

    test('knownProjectPathsProvider extracts unique working directories', () {
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(mockApiClient),
          sseClientProvider.overrideWithValue(mockSseClient),
        ],
      );
      addTearDown(container.dispose);

      container.read(fleetSessionsProvider.notifier).setSessions(_testSessions);

      final paths = container.read(knownProjectPathsProvider);
      expect(paths.contains('~/Work/Ackbar/mobile'), isTrue);
      expect(paths.contains('~/Work/AcmePlatform/billing'), isTrue);
    });

    test(
        'FleetSessionsNotifier.spawnSession delegates to ApiClient and refreshes sessions',
        () async {
      bool spawnCalled = false;
      bool getSessionsCalled = false;

      final customMock = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          spawnCalled = true;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'new-sess-1',
              'id': 'claude-code:local:new-sess-1',
            }),
            200,
          );
        } else if (request.url.path == '/v1/sessions') {
          getSessionsCalled = true;
          return http.Response(
            jsonEncode([
              {
                'id': 'claude-code:local:new-sess-1',
                'agent': 'claude-code',
                'host': 'local',
                'native_id': 'new-sess-1',
                'cwd': '/my/project',
                'state': 1,
                'activity': 'Started',
              }
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: customMock);
      final testSse = SSEClient(client: customMock);
      addTearDown(() {
        testApi.dispose();
        testSse.dispose();
      });

      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(testApi),
          sseClientProvider.overrideWithValue(testSse),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).addHost(
            HostRecord(
              name: 'local',
              url: 'http://127.0.0.1:7777',
              online: true,
              latencyMs: 1,
              version: 'v0.2.1',
              uptime: 'Active',
              sessionsCount: 0,
              createdAt: DateTime.now(),
            ),
          );

      final result =
          await container.read(fleetSessionsProvider.notifier).spawnSession(
                hostName: 'local',
                agent: 'claude-code',
                cwd: '/my/project',
                name: 'New Session Test',
              );

      expect(spawnCalled, isTrue);
      expect(result, isNotNull);
      expect(result!['status'], equals('spawned'));
      expect(getSessionsCalled, isTrue);

      final sessions = container.read(fleetSessionsProvider);
      expect(
          sessions.any((s) => s.id == 'claude-code:local:new-sess-1'), isTrue);
    });

    test(
        'FleetSessionsNotifier.spawnSession forwards workspaceId, projectId, subprojectId and omits empty cwd',
        () async {
      Map<String, dynamic>? capturedBody;

      final customMock = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          capturedBody = jsonDecode(request.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'managed-sess-1',
              'id': 'claude-code:local:managed-sess-1',
              'cwd': '/Users/dev/Ackbar/workspaces/Modemobile/ngl-app/ios',
            }),
            200,
          );
        } else if (request.url.path == '/v1/sessions') {
          return http.Response('[]', 200);
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: customMock);
      final testSse = SSEClient(client: customMock);
      addTearDown(() {
        testApi.dispose();
        testSse.dispose();
      });

      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(testApi),
          sseClientProvider.overrideWithValue(testSse),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).addHost(
            HostRecord(
              name: 'local',
              url: 'http://127.0.0.1:7777',
              online: true,
              latencyMs: 1,
              version: 'v0.2.1',
              uptime: 'Active',
              sessionsCount: 0,
              createdAt: DateTime.now(),
            ),
          );

      final result =
          await container.read(fleetSessionsProvider.notifier).spawnSession(
                hostName: 'local',
                agent: 'claude-code',
                cwd: '',
                nodePath: 'Modemobile/ngl-app/ios',
                workspaceId: 'ws_mode',
                projectId: 'prj_ngl',
                subprojectId: 'sub_ios',
              );

      expect(result, isNotNull);
      expect(capturedBody, isNotNull);
      expect(capturedBody!.containsKey('cwd'), isFalse);
      expect(capturedBody!['workspace_id'], equals('ws_mode'));
      expect(capturedBody!['project_id'], equals('prj_ngl'));
      expect(capturedBody!['subproject_id'], equals('sub_ios'));
      expect(capturedBody!['node_path'], equals('Modemobile/ngl-app/ios'));

      final sessions = container.read(fleetSessionsProvider);
      final spawned = sessions.firstWhere(
        (s) => s.id == 'claude-code:local:managed-sess-1',
      );
      expect(spawned.workspaceId, equals('ws_mode'));
      expect(spawned.projectId, equals('prj_ngl'));
      expect(spawned.subprojectId, equals('sub_ios'));
      expect(spawned.cwd,
          equals('/Users/dev/Ackbar/workspaces/Modemobile/ngl-app/ios'));
    });

    test(
        'hostAgentDiscoveryProvider fetches agent discovery using matching host url and token',
        () async {
      SharedPreferences.setMockInitialValues({});
      String? requestedUrl;
      String? authHeader;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/agents/discovery') {
          requestedUrl = request.url.toString();
          authHeader = request.headers['Authorization'];
          return http.Response(
            jsonEncode([
              {
                'agent': 'claude-code',
                'display_name': 'Claude Code',
                'installed': true
              },
              {'agent': 'codex', 'display_name': 'Codex', 'installed': false},
              {
                'agent': 'antigravity',
                'display_name': 'Antigravity',
                'installed': true
              },
            ]),
            200,
          );
        }
        return http.Response(jsonEncode({'status': 'ok'}), 200);
      });

      final testApi = ApiClient(client: mockClient);
      addTearDown(testApi.dispose);

      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(testApi),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).addHost(
            HostRecord(
              name: 'Legion',
              url: 'http://legion.local:7777',
              authToken: 'secret-token-123',
              online: true,
              latencyMs: 12,
              version: 'v0.2.1',
              uptime: 'Active',
              sessionsCount: 0,
              createdAt: DateTime.now(),
            ),
          );

      final discovery =
          await container.read(hostAgentDiscoveryProvider('Legion').future);

      expect(
          requestedUrl, equals('http://legion.local:7777/v1/agents/discovery'));
      expect(authHeader, equals('Bearer secret-token-123'));
      expect(discovery.length, equals(3));
      expect(discovery.where((d) => d['installed'] == true).length, equals(2));
      expect(
          discovery
              .any((d) => d['agent'] == 'codex' && d['installed'] == false),
          isTrue);
    });

    test(
        'FleetSessionsNotifier.refreshSessions preserves existing host sessions when getSessionsOrNull fails instead of wiping state',
        () async {
      SharedPreferences.setMockInitialValues({});
      var failSessionsFetch = false;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/version') {
          return http.Response(jsonEncode({'version': 'v0.2.2'}), 200);
        }
        if (request.url.path == '/v1/sessions') {
          if (failSessionsFetch) {
            return http.Response('Gateway Timeout', 504);
          }
          return http.Response(
            jsonEncode([
              {
                'id': 'antigravity:local:conv-777',
                'agent': 'antigravity',
                'host': 'local',
                'native_id': 'conv-777',
                'cwd': '/home/dev/ackbar',
                'state': 1,
                'activity': 'Working',
              }
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);
      addTearDown(() {
        testApi.dispose();
        testSse.dispose();
      });

      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(testApi),
          sseClientProvider.overrideWithValue(testSse),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).addHost(
            HostRecord(
              name: 'Legion',
              url: 'http://100.64.0.1:7777',
              online: true,
              createdAt: DateTime.now(),
            ),
          );

      await container.read(fleetSessionsProvider.notifier).refreshSessions();
      final initial = container.read(fleetSessionsProvider);
      expect(initial.length, equals(1));
      expect(initial.first.host, equals('Legion'));

      // Now simulate a timeout / 504 on /v1/sessions
      failSessionsFetch = true;
      await container.read(fleetSessionsProvider.notifier).refreshSessions();
      final afterFailure = container.read(fleetSessionsProvider);
      expect(afterFailure.length, equals(1));
      expect(afterFailure.first.id, equals('antigravity:local:conv-777'));
    });
  });
}
