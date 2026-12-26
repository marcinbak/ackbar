import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ackbar_mobile/app.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/plan.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/work_task.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/features/chat/presentation/chat_screen.dart';
import 'package:ackbar_mobile/features/main_navigation_shell.dart';
import 'package:ackbar_mobile/features/plans/presentation/plan_diff_viewer_modal.dart';
import 'package:ackbar_mobile/features/tasks/presentation/deliverable_markdown_modal.dart';
import 'package:ackbar_mobile/features/terminal/presentation/terminal_screen.dart';

class TestFleetSessionsNotifier extends StateNotifier<List<Session>>
    implements FleetSessionsNotifier {
  TestFleetSessionsNotifier(super.initial);

  @override
  void setSessions(List<Session> sessions) {
    state = sessions;
  }

  @override
  Future<void> refreshSessions({bool force = false}) async {}

  @override
  Future<void> markSessionRead(String sessionId, String hostName) async {}

  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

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

class _MockSSEClient extends SSEClient {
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

ApiClient _buildMockApiClient({List<WorkTask> tasks = const []}) {
  final mockClient = MockClient((request) async {
    if (request.url.path == '/v1/tasks') {
      return http.Response(
        jsonEncode(tasks.map((t) => t.toJson()).toList()),
        200,
      );
    }
    if (request.url.path.contains('transcript')) {
      return http.Response(
        jsonEncode({'session_id': '', 'messages': []}),
        200,
      );
    }
    if (request.url.path.contains('/v1/')) {
      return http.Response('[]', 200);
    }
    return http.Response('{}', 200);
  });
  return ApiClient(client: mockClient);
}

final _testHost = HostRecord(
  name: 'local',
  url: 'http://127.0.0.1:7777',
  online: true,
  createdAt: DateTime.utc(2026, 1, 1),
);

final _testSession = Session(
  id: 'claude-code:local:8492',
  agent: 'claude-code',
  host: 'local',
  nativeId: '8492',
  cwd: '/home/user/project',
  projectKey: 'Personal / ackbar',
  state: SessionState.working,
  activity: 'Building features...',
  contextPct: 50,
  startedAt: DateTime.now().subtract(const Duration(minutes: 10)),
  lastEventAt: DateTime.now().subtract(const Duration(seconds: 30)),
  managed: true,
  name: 'Feature Implementation',
);

final _testHeadlessSession = Session(
  id: 'claude-code:local:7771',
  agent: 'claude-code',
  host: 'local',
  nativeId: '7771',
  cwd: '/home/user/headless',
  projectKey: 'Personal / ackbar',
  engineType: 'headless',
  state: SessionState.working,
  activity: 'Streaming response...',
  contextPct: 40,
  startedAt: DateTime.now().subtract(const Duration(minutes: 5)),
  lastEventAt: DateTime.now().subtract(const Duration(seconds: 10)),
  managed: true,
  name: 'Headless Session',
);

final _testBlockedSession = Session(
  id: 'codex:local:9999',
  agent: 'codex',
  host: 'local',
  nativeId: '9999',
  cwd: '/home/user/backend',
  projectKey: 'Backend',
  state: SessionState.blocked,
  blocked: Blocked(
    kind: BlockKind.question,
    reason: 'Database port selection',
    since: DateTime.now().subtract(const Duration(minutes: 2)),
    question: 'Select database port to bind:',
    options: ['5432', '5433'],
  ),
  activity: 'Waiting for port decision',
  contextPct: 65,
  startedAt: DateTime.now().subtract(const Duration(minutes: 20)),
  lastEventAt: DateTime.now().subtract(const Duration(minutes: 2)),
  managed: true,
  name: 'Backend Microservice',
);

final _testPlan = PlanDocument(
  id: 'plan_123',
  title: 'Add ntfy push notifications',
  agent: 'claude-code',
  host: 'local',
  project: 'Ackbar',
  goal: 'Implement ntfy.sh and mobile deep-linking',
  userReviewCallout: 'Please review proposed diff',
  filesChanged: 5,
  addedLines: 200,
  deletedLines: 15,
  status: PlanStatus.pendingReview,
  createdAt: DateTime.now(),
  diffContent: 'diff --git a/main.go b/main.go\n+ // new line',
);

List<Override> _baseOverrides({
  List<Session>? sessions,
  List<PlanDocument>? plans,
  ApiClient? apiClient,
}) {
  return [
    apiClientProvider.overrideWithValue(apiClient ?? _buildMockApiClient()),
    sseClientProvider.overrideWithValue(_MockSSEClient()),
    hostsListProvider.overrideWith((_) => _FakeHostsNotifier([_testHost])),
    fleetSessionsProvider.overrideWith(
      (ref) => TestFleetSessionsNotifier(
        sessions ?? [_testSession, _testHeadlessSession, _testBlockedSession],
      ),
    ),
    plansListProvider.overrideWith((ref) {
      final notifier = PlansNotifier();
      notifier.setPlans(plans ?? [_testPlan]);
      return notifier;
    }),
  ];
}

Widget _buildApp({
  String? initialRoute,
  List<Session>? sessions,
  List<PlanDocument>? plans,
}) {
  return ProviderScope(
    overrides: _baseOverrides(sessions: sessions, plans: plans),
    child: MaterialApp(
      theme: AppTheme.darkTheme,
      home: MainNavigationShell(initialRoute: initialRoute),
    ),
  );
}

Widget _buildRealAckbarApp({
  List<Session>? sessions,
  List<PlanDocument>? plans,
}) {
  return ProviderScope(
    overrides: _baseOverrides(sessions: sessions, plans: plans),
    child: const AckbarApp(),
  );
}

Future<void> _dispatchPlatformPushRouteInformation(String location) async {
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
  final message = const JSONMethodCodec().encodeMethodCall(
    MethodCall('pushRouteInformation', <String, dynamic>{
      'location': location,
    }),
  );
  await messenger.handlePlatformMessage(
    'flutter/navigation',
    message,
    (_) {},
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  GoogleFonts.config.allowRuntimeFetching = false;

  group('Mobile Deep-Linking Tests', () {
    testWidgets(
        'Cold start with ackbar://session?id=... switches to Fleet tab and opens TerminalScreen',
        (tester) async {
      await tester.pumpWidget(
        _buildApp(initialRoute: 'ackbar://session?id=claude-code:local:8492'),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final element = tester.element(
        find.byType(MainNavigationShell, skipOffstage: false),
      );
      final container = ProviderScope.containerOf(element);
      expect(container.read(mainTabNavIndexProvider), equals(0));

      expect(find.byType(TerminalScreen), findsOneWidget);
      expect(find.text('Feature Implementation'), findsWidgets);
    });

    testWidgets(
        'Cold start with headless ackbar://session?id=... switches to Fleet tab and opens ChatScreen',
        (tester) async {
      await tester.pumpWidget(
        _buildApp(initialRoute: 'ackbar://session?id=claude-code:local:7771'),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final element = tester.element(
        find.byType(MainNavigationShell, skipOffstage: false),
      );
      final container = ProviderScope.containerOf(element);
      expect(container.read(mainTabNavIndexProvider), equals(0));

      expect(find.byType(ChatScreen), findsOneWidget);
      expect(find.text('Headless Session'), findsWidgets);
    });

    testWidgets(
        'Warm start with ackbar://attention?session_id=... switches to Attention tab and opens TerminalScreen',
        (tester) async {
      await tester.pumpWidget(_buildApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final state = tester.state(find.byType(MainNavigationShell)) as dynamic;
      await state.didPushRouteInformation(
        RouteInformation(
            uri: Uri.parse('ackbar://attention?session_id=codex:local:9999')),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final element = tester.element(
        find.byType(MainNavigationShell, skipOffstage: false),
      );
      final container = ProviderScope.containerOf(element);
      expect(container.read(mainTabNavIndexProvider), equals(1));

      expect(find.byType(TerminalScreen), findsOneWidget);
      expect(find.text('Backend Microservice'), findsWidgets);
    });

    testWidgets(
        'Warm start with ackbar://task?id=... switches to Plans tab and opens PlanDiffViewerModal',
        (tester) async {
      await tester.pumpWidget(_buildApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final state = tester.state(find.byType(MainNavigationShell)) as dynamic;
      await state.didPushRouteInformation(
        RouteInformation(uri: Uri.parse('ackbar://task?id=plan_123')),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final element = tester.element(
        find.byType(MainNavigationShell, skipOffstage: false),
      );
      final container = ProviderScope.containerOf(element);
      expect(container.read(mainTabNavIndexProvider), equals(2));

      expect(find.byType(PlanDiffViewerModal), findsOneWidget);
      expect(find.text('Add ntfy push notifications'), findsWidgets);
    });

    testWidgets(
        'Warm start with ackbar://task?id=... resolves WorkTask and opens DeliverableMarkdownModal',
        (tester) async {
      final taskWithDeliverable = WorkTask(
        id: 'TASK-555',
        title: 'Deep Linked WorkTask',
        status: 'REVIEW',
        deliverables: [
          TaskDeliverable(
            id: 'del-555',
            taskId: 'TASK-555',
            kind: 'markdown',
            title: 'Task Deliverable',
            contentMd: '# Markdown Content for Deep Link',
            createdAt: DateTime.now(),
          ),
        ],
        createdAt: DateTime.now(),
        updatedAt: DateTime.now(),
      );

      final container = ProviderContainer(
        overrides: _baseOverrides(
          sessions: [_testSession],
          plans: const [],
          apiClient: _buildMockApiClient(tasks: [taskWithDeliverable]),
        ),
      );
      addTearDown(container.dispose);
      container.read(tasksProvider.notifier).setTasks([taskWithDeliverable]);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: AppTheme.darkTheme,
            home: const MainNavigationShell(),
          ),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final state = tester.state(find.byType(MainNavigationShell)) as dynamic;
      await state.didPushRouteInformation(
        RouteInformation(uri: Uri.parse('ackbar://task?id=TASK-555')),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(container.read(mainTabNavIndexProvider), equals(2));
      expect(find.byType(DeliverableMarkdownModal), findsOneWidget);
      expect(find.text('Markdown Content for Deep Link'), findsWidgets);
    });

    testWidgets('Pending session is resolved once fleet sessions are populated',
        (tester) async {
      final sessionNotifier = TestFleetSessionsNotifier([]);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            apiClientProvider.overrideWithValue(_buildMockApiClient()),
            sseClientProvider.overrideWithValue(_MockSSEClient()),
            hostsListProvider
                .overrideWith((_) => _FakeHostsNotifier([_testHost])),
            fleetSessionsProvider.overrideWith((ref) => sessionNotifier),
            plansListProvider.overrideWith((ref) => PlansNotifier()),
          ],
          child: const MaterialApp(
            home: MainNavigationShell(
                initialRoute: 'ackbar://session?id=delayed_sess'),
          ),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(find.byType(TerminalScreen), findsNothing);

      final delayedSession =
          _testSession.copyWith(id: 'delayed_sess', name: 'Delayed Session');
      sessionNotifier.setSessions([delayedSession]);
      await tester.pump();
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(find.byType(TerminalScreen), findsOneWidget);
      expect(find.text('Delayed Session'), findsWidgets);
    });

    testWidgets(
        'AckbarApp intercepts flutter/navigation pushRouteInformation without stacking MainNavigationShell',
        (tester) async {
      await tester.pumpWidget(_buildRealAckbarApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );

      await _dispatchPlatformPushRouteInformation(
        'ackbar://session?id=claude-code:local:8492',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(TerminalScreen), findsOneWidget);
      expect(find.text('Feature Implementation'), findsWidgets);
    });

    testWidgets(
        'AckbarApp pops an existing open session before opening a new deep-linked session',
        (tester) async {
      await tester.pumpWidget(_buildRealAckbarApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      await _dispatchPlatformPushRouteInformation(
        'ackbar://session?id=claude-code:local:7771',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(ChatScreen), findsOneWidget);
      expect(find.text('Headless Session'), findsWidgets);

      await _dispatchPlatformPushRouteInformation(
        'ackbar://attention?session_id=codex:local:9999',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(ChatScreen), findsNothing);
      expect(find.byType(TerminalScreen), findsOneWidget);
      expect(find.text('Backend Microservice'), findsWidgets);
    });

    testWidgets(
        'AckbarApp handles tapping the same session notification twice cleanly',
        (tester) async {
      await tester.pumpWidget(_buildRealAckbarApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      await _dispatchPlatformPushRouteInformation(
        'ackbar://session?id=claude-code:local:7771',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(ChatScreen), findsOneWidget);
      final firstChatState = tester.state(find.byType(ChatScreen));

      await _dispatchPlatformPushRouteInformation(
        'ackbar://session?id=claude-code:local:7771',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(ChatScreen), findsOneWidget);
      expect(
        identical(firstChatState, tester.state(find.byType(ChatScreen))),
        isFalse,
      );
    });

    testWidgets(
        'AckbarApp safely ignores unknown or malformed deep links without stacking MainNavigationShell',
        (tester) async {
      await tester.pumpWidget(_buildRealAckbarApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      await _dispatchPlatformPushRouteInformation('ackbar://unknown?id=123');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(TerminalScreen), findsNothing);
      expect(find.byType(ChatScreen), findsNothing);

      await _dispatchPlatformPushRouteInformation('/?id=123');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(TerminalScreen), findsNothing);
      expect(find.byType(ChatScreen), findsNothing);
    });

    testWidgets(
        'AckbarApp consumes root "/" pushRouteInformation without stacking MainNavigationShell',
        (tester) async {
      await tester.pumpWidget(_buildRealAckbarApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );

      await _dispatchPlatformPushRouteInformation('/');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(TerminalScreen), findsNothing);
      expect(find.byType(ChatScreen), findsNothing);
    });

    testWidgets(
        'AckbarApp pops an existing open session before presenting a deep-linked plan modal',
        (tester) async {
      await tester.pumpWidget(_buildRealAckbarApp());
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      await _dispatchPlatformPushRouteInformation(
        'ackbar://session?id=claude-code:local:7771',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(find.byType(ChatScreen), findsOneWidget);

      await _dispatchPlatformPushRouteInformation('ackbar://task?id=plan_123');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        find.byType(MainNavigationShell, skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(ChatScreen), findsNothing);
      expect(find.byType(PlanDiffViewerModal), findsOneWidget);
    });
  });
}
