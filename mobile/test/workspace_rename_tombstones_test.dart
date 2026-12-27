import 'dart:async';
import 'dart:convert';

import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/workspace.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/providers/workspace_providers.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:shared_preferences/shared_preferences.dart';

class _FakeSSEClient extends SSEClient {
  final StreamController<void> workspacesCtrl =
      StreamController<void>.broadcast();
  final StreamController<Session> sessionsCtrl =
      StreamController<Session>.broadcast();

  @override
  Stream<void> get workspacesUpdatedStream => workspacesCtrl.stream;

  @override
  Stream<Session> subscribeMultipleHosts(
    List<HostRecord> hosts, {
    bool includeOffline = false,
    void Function(HostRecord host)? onHostReconnected,
    bool? includeArchived,
    bool? includeDone,
  }) {
    return sessionsCtrl.stream;
  }

  @override
  void dispose() {
    workspacesCtrl.close();
    sessionsCtrl.close();
    super.dispose();
  }
}

class _StubWorkspacesApi extends ApiClient {
  FutureOr<List<Workspace>?> Function(String hostUrl) handler;
  int calls = 0;

  _StubWorkspacesApi(this.handler);

  @override
  Future<List<Workspace>?> getWorkspacesOrNull(
    String hostUrl, {
    String? authToken,
    bool includeTree = true,
    bool federated = true,
  }) async {
    calls++;
    return await handler(hostUrl);
  }
}

class _ControlledFleetApi extends ApiClient {
  Future<List<Session>?> Function(String hostUrl) sessionsHandler;
  Future<bool> Function(String hostUrl, String sessionId, String action)
      controlHandler;

  _ControlledFleetApi({
    required this.sessionsHandler,
    required this.controlHandler,
  });

  @override
  Future<List<Session>?> getSessionsOrNull(
    String hostUrl, {
    String? authToken,
    String? hostName,
    bool? includeArchived,
    bool? includeDone,
  }) {
    return sessionsHandler(hostUrl);
  }

  @override
  Future<bool> controlSession(
    String hostUrl,
    String sessionID,
    String action, {
    Map<String, String>? params,
    String? authToken,
  }) {
    return controlHandler(hostUrl, sessionID, action);
  }
}

void main() {
  setUp(() {
    SharedPreferences.setMockInitialValues({});
  });

  group('Workspace cold start and SSE refresh', () {
    test(
        'loads asynchronously when hostsListProvider populates, preserves persisted active ID, refreshes on workspaces_updated, and resets on empty hosts',
        () async {
      SharedPreferences.setMockInitialValues({
        activeWorkspaceStorageKey: 'ws_2',
      });
      var wsVersion = 1;
      final api = _StubWorkspacesApi((_) => [
            const Workspace(id: 'ws_1', name: 'Alpha'),
            Workspace(
              id: 'ws_2',
              name: wsVersion == 1 ? 'Beta' : 'BetaRenamed',
            ),
          ]);
      final sse = _FakeSSEClient();
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(sse),
        ],
      );
      addTearDown(container.dispose);

      // Instantiate both providers while hosts are still empty.
      container.read(workspacesProvider);
      container.read(activeWorkspaceIdProvider);
      expect(container.read(workspacesProvider), isEmpty);

      // Populate hosts asynchronously; WorkspacesNotifier must load and preserve ws_2.
      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'mac',
          url: 'http://mac.local:7777',
          createdAt: DateTime(2026),
        ),
      ]);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      await Future<void>.delayed(Duration.zero);

      expect(container.read(workspacesProvider).map((w) => w.id).toList(),
          ['ws_1', 'ws_2']);
      expect(container.read(activeWorkspaceIdProvider), 'ws_2');
      expect(container.read(activeWorkspaceProvider)?.name, 'Beta');
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getString(activeWorkspaceStorageKey), 'ws_2');

      // Failed refresh does not wipe loaded workspaces.
      api.handler = (_) => null;
      await container.read(workspacesProvider.notifier).refreshWorkspaces();
      expect(container.read(workspacesProvider).length, 2);

      // SSE workspaces_updated triggers refresh.
      wsVersion = 2;
      api.handler = (_) => [
            const Workspace(id: 'ws_1', name: 'Alpha'),
            Workspace(id: 'ws_2', name: 'BetaRenamed'),
          ];
      sse.workspacesCtrl.add(null);
      await Future<void>.delayed(const Duration(milliseconds: 250));
      expect(container.read(activeWorkspaceProvider)?.name, 'BetaRenamed');

      // Clearing hosts resets loaded workspaces.
      container.read(hostsListProvider.notifier).setHosts(const []);
      await Future<void>.delayed(Duration.zero);
      expect(container.read(workspacesProvider), isEmpty);
    });

    test('SSEClient emits workspacesUpdatedStream on workspaces_updated event',
        () async {
      final controller = StreamController<List<int>>();
      final client = MockClient.streaming((request, _) async {
        return http.StreamedResponse(controller.stream, 200);
      });
      final sse = SSEClient(client: client);
      addTearDown(() async {
        await controller.close();
        sse.dispose();
      });

      var updatedCount = 0;
      final wsSub = sse.workspacesUpdatedStream.listen((_) => updatedCount++);
      addTearDown(wsSub.cancel);

      final hostSub = sse
          .subscribeHost(
            HostRecord(
              name: 'mac',
              url: 'http://mac.local:7777',
              createdAt: DateTime(2026),
            ),
          )
          .listen((_) {});
      addTearDown(hostSub.cancel);

      controller.add(utf8.encode(
          'event: workspaces_updated\ndata: {"workspace_id":"ws_1","action":"update"}\n\n'));
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(updatedCount, 1);
    });

    test('fleetTreeProvider resolves renamed projectId and subprojectId', () {
      const ws = Workspace(
        id: 'ws_1',
        name: 'KeeperV2',
        projects: [
          WorkspaceProject(
            id: 'prj_1',
            workspaceId: 'ws_1',
            name: 'new-app',
            subprojects: [
              WorkspaceSubproject(
                id: 'sub_1',
                projectId: 'prj_1',
                name: 'new-sub',
              ),
            ],
          ),
        ],
      );
      final now = DateTime(2026);
      final sess = Session(
        id: 'claude-code:mac:1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: '1',
        cwd: '/work/dk',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
        nodePath: 'DungeonKeeper/old-app/old-sub',
        workspaceId: 'ws_1',
        projectId: 'prj_1',
        subprojectId: 'sub_1',
      );
      final container = ProviderContainer(
        overrides: [
          workspacesProvider.overrideWith((ref) {
            final n = WorkspacesNotifier(ref.read(apiClientProvider), ref);
            // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
            n.state = const [ws];
            return n;
          }),
          fleetSessionsProvider.overrideWith((ref) {
            final n = FleetSessionsNotifier(ref.read(apiClientProvider), ref);
            n.setSessions([sess]);
            return n;
          }),
        ],
      );
      addTearDown(container.dispose);

      final tree = container.read(fleetTreeProvider);
      expect(tree.length, 1);
      expect(tree.first.path, 'KeeperV2/new-app');
      expect(tree.first.children.single.path, 'KeeperV2/new-app/new-sub');
      expect(tree.first.children.single.manualSessions.single.id, sess.id);
    });
  });

  group('Fleet session reconciliation', () {
    test('sessionBelongsToHost avoids substring collisions across hosts', () {
      final hostA = HostRecord(
        name: 'alpha',
        url: 'http://devbox.local:7777/',
        createdAt: DateTime(2026),
      );
      final hostB = HostRecord(
        name: 'dev',
        url: 'http://10.0.0.2:7777',
        createdAt: DateTime(2026),
      );
      Session makeSession(String host) => Session(
            id: 's-$host',
            agent: 'claude-code',
            host: host,
            nativeId: 'n1',
            cwd: '/tmp',
            state: SessionState.idle,
            startedAt: DateTime(2026),
            lastEventAt: DateTime(2026),
          );

      expect(sessionBelongsToHost(makeSession('dev'), hostA, 2), isFalse);
      expect(sessionBelongsToHost(makeSession('dev'), hostB, 2), isTrue);
      expect(sessionBelongsToHost(makeSession('devbox.local:7777'), hostA, 2),
          isTrue);
      expect(
          sessionBelongsToHost(makeSession('devbox.local'), hostA, 2), isTrue);
      expect(
          sessionBelongsToHost(
              makeSession('http://devbox.local:7777'), hostA, 2),
          isTrue);
      expect(sessionBelongsToHost(makeSession('10.0.0.2:8888'), hostB, 2),
          isFalse);
      expect(sessionBelongsToHost(makeSession(''), hostA, 2), isFalse);
      expect(sessionBelongsToHost(makeSession(''), hostA, 1), isTrue);
    });

    test('in-flight refresh does not resurrect concurrently deleted session',
        () async {
      final now = DateTime(2026);
      final sess = Session(
        id: 'claude-code:mac:del-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'del-1',
        oldId: 'claude-code:mac:temp-1',
        cwd: '/tmp',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
      );
      final oldAlias = sess.copyWith(id: 'claude-code:mac:temp-1');
      final otherHostSameNative = sess.copyWith(
        id: 'claude-code:linux:del-1',
        host: 'linux',
        oldId: '',
      );
      final unrelated = Session(
        id: 'claude-code:mac:keep-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'keep-1',
        cwd: '/tmp',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
      );
      final refreshCompleter = Completer<List<Session>?>();
      final api = _ControlledFleetApi(
        sessionsHandler: (_) => refreshCompleter.future,
        controlHandler: (_, __, ___) async => true,
      );
      final sse = _FakeSSEClient();
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(sse),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'mac',
          url: 'http://mac.local:7777',
          createdAt: now,
        ),
      ]);
      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions([sess, oldAlias, otherHostSameNative, unrelated]);

      final refreshFuture = notifier.refreshSessions();
      final ok = await notifier.deleteSession(sess.id);
      expect(ok, isTrue);
      expect(
        container.read(fleetSessionsProvider).map((s) => s.id).toList(),
        [otherHostSameNative.id, unrelated.id],
      );

      // In-flight refresh resolves with the pre-delete snapshot; same nativeId on another host survives.
      refreshCompleter.complete([sess, otherHostSameNative, unrelated]);
      await refreshFuture;
      expect(
        container.read(fleetSessionsProvider).map((s) => s.id).toList(),
        [otherHostSameNative.id, unrelated.id],
      );

      // Late non-deleted SSE event for recently deleted session is dropped; other host/agent passes.
      notifier.upsertSession(sess.copyWith(activity: 'Late SSE'));
      notifier.upsertSession(otherHostSameNative.copyWith(activity: 'Other'));
      expect(
        container.read(fleetSessionsProvider).map((s) => s.id).toList(),
        [otherHostSameNative.id, unrelated.id],
      );
      expect(
        container
            .read(fleetSessionsProvider)
            .firstWhere((s) => s.id == otherHostSameNative.id)
            .activity,
        'Other',
      );
    });

    test(
        'partial multi-host workspace refresh preserves cached host, avoids overwriting persisted active ID, and coalesces SSE bursts',
        () async {
      SharedPreferences.setMockInitialValues({
        activeWorkspaceStorageKey: 'ws_b',
      });
      var hostACalls = 0;
      var hostBCalls = 0;
      final hostACompleter = Completer<List<Workspace>?>();
      var failHostB = false;
      final api = _StubWorkspacesApi((hostUrl) {
        if (hostUrl.contains('host-a')) {
          hostACalls++;
          if (hostACalls == 1) return hostACompleter.future;
          return const [Workspace(id: 'ws_a', name: 'Alpha')];
        }
        hostBCalls++;
        if (failHostB) return null;
        return const [Workspace(id: 'ws_b', name: 'Beta')];
      });
      final sse = _FakeSSEClient();
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(sse),
        ],
      );
      addTearDown(container.dispose);

      container.read(workspacesProvider);
      container.read(activeWorkspaceIdProvider);
      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'host-a',
          url: 'http://host-a.local:7777',
          createdAt: DateTime(2026),
        ),
        HostRecord(
          name: 'host-b',
          url: 'http://host-b.local:7777',
          createdAt: DateTime(2026),
        ),
      ]);

      // Burst of rapid SSE events while first refresh is in flight coalesces to one rerun.
      sse.workspacesCtrl.add(null);
      sse.workspacesCtrl.add(null);
      sse.workspacesCtrl.add(null);
      await Future<void>.delayed(Duration.zero);
      hostACompleter.complete(const [Workspace(id: 'ws_a', name: 'Alpha')]);
      await Future<void>.delayed(const Duration(milliseconds: 250));

      expect(hostACalls, 2);
      expect(hostBCalls, 2);
      expect(container.read(workspacesProvider).map((w) => w.id).toList(),
          ['ws_a', 'ws_b']);
      expect(container.read(activeWorkspaceIdProvider), 'ws_b');

      // Partial failure on host-b preserves cached ws_b and persisted active ID.
      failHostB = true;
      await container.read(workspacesProvider.notifier).refreshWorkspaces();
      expect(container.read(workspacesProvider).map((w) => w.id).toList(),
          ['ws_a', 'ws_b']);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getString(activeWorkspaceStorageKey), 'ws_b');

      // Cold start partial failure does not overwrite persisted ws_b with fallback ws_a.
      final coldApi = _StubWorkspacesApi((hostUrl) {
        if (hostUrl.contains('host-a')) {
          return const [Workspace(id: 'ws_a', name: 'Alpha')];
        }
        return null;
      });
      final coldContainer = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(coldApi),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(coldContainer.dispose);
      coldContainer.read(workspacesProvider);
      coldContainer.read(activeWorkspaceIdProvider);
      coldContainer.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'host-a',
          url: 'http://host-a.local:7777',
          createdAt: DateTime(2026),
        ),
        HostRecord(
          name: 'host-b',
          url: 'http://host-b.local:7777',
          createdAt: DateTime(2026),
        ),
      ]);
      await Future<void>.delayed(const Duration(milliseconds: 30));
      expect(coldContainer.read(activeWorkspaceIdProvider), 'ws_b');
      expect(prefs.getString(activeWorkspaceStorageKey), 'ws_b');
    });

    test('fleetTreeProvider preserves trailing unregistered segments', () {
      const ws = Workspace(
        id: 'ws_1',
        name: 'KeeperV2',
        projects: [
          WorkspaceProject(
            id: 'prj_1',
            workspaceId: 'ws_1',
            name: 'new-app',
          ),
        ],
      );
      final now = DateTime(2026);
      final projTrailing = Session(
        id: 'claude-code:mac:pt-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'pt-1',
        cwd: '/work/dk',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
        nodePath: 'DungeonKeeper/old-app/scratch',
        workspaceId: 'ws_1',
        projectId: 'prj_1',
      );
      final wsTrailing = Session(
        id: 'claude-code:mac:wt-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'wt-1',
        cwd: '/work/dk',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
        nodePath: 'DungeonKeeper/sandbox',
        workspaceId: 'ws_1',
      );
      final container = ProviderContainer(
        overrides: [
          workspacesProvider.overrideWith((ref) {
            final n = WorkspacesNotifier(ref.read(apiClientProvider), ref);
            // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
            n.state = const [ws];
            return n;
          }),
          fleetSessionsProvider.overrideWith((ref) {
            final n = FleetSessionsNotifier(ref.read(apiClientProvider), ref);
            n.setSessions([projTrailing, wsTrailing]);
            return n;
          }),
        ],
      );
      addTearDown(container.dispose);

      final tree = container.read(fleetTreeProvider);
      expect(tree.map((n) => n.path).toList(),
          ['KeeperV2/new-app', 'KeeperV2/sandbox']);
      expect(tree.first.children.single.path, 'KeeperV2/new-app/scratch');
      expect(
          tree.first.children.single.manualSessions.single.id, projTrailing.id);
      expect(tree.last.manualSessions.single.id, wsTrailing.id);
    });

    test(
        'multi-port host disambiguation and unmatched host fail-safe on delete',
        () async {
      final tunnelA = HostRecord(
        name: 'tunnel-a',
        url: 'http://127.0.0.1:7777',
        createdAt: DateTime(2026),
      );
      final tunnelB = HostRecord(
        name: 'tunnel-b',
        url: 'http://127.0.0.1:7778',
        createdAt: DateTime(2026),
      );
      final hosts = [tunnelA, tunnelB];
      Session makeSession(String host) => Session(
            id: 's-$host',
            agent: 'claude-code',
            host: host,
            nativeId: 'n1',
            cwd: '/tmp',
            state: SessionState.idle,
            startedAt: DateTime(2026),
            lastEventAt: DateTime(2026),
          );

      expect(
          sessionBelongsToHost(makeSession('127.0.0.1'), tunnelA, 2,
              allHosts: hosts),
          isFalse);
      expect(
          sessionBelongsToHost(makeSession('127.0.0.1'), tunnelB, 2,
              allHosts: hosts),
          isFalse);
      expect(
          sessionBelongsToHost(makeSession('127.0.0.1:7777'), tunnelA, 2,
              allHosts: hosts),
          isTrue);
      expect(
          sessionBelongsToHost(makeSession('127.0.0.1:7778'), tunnelB, 2,
              allHosts: hosts),
          isTrue);

      final controlCalls = <String>[];
      final api = _ControlledFleetApi(
        sessionsHandler: (_) async => const [],
        controlHandler: (hostUrl, _, __) async {
          controlCalls.add(hostUrl);
          return true;
        },
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts(hosts);
      await Future<void>.delayed(Duration.zero);
      final orphan = makeSession('unknown-host');
      container.read(fleetSessionsProvider.notifier).setSessions([orphan]);

      final ok = await container
          .read(fleetSessionsProvider.notifier)
          .deleteSession(orphan.id);
      expect(ok, isFalse);
      expect(controlCalls, isEmpty);
      expect(container.read(fleetSessionsProvider).single.id, orphan.id);
    });

    test(
        'deleteSession failure restores local snapshot when target host is unreachable',
        () async {
      final now = DateTime(2026);
      final sess = Session(
        id: 'claude-code:mac:off-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'off-1',
        cwd: '/tmp',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
      );
      final api = _ControlledFleetApi(
        sessionsHandler: (_) async => null,
        controlHandler: (_, __, ___) async => false,
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'mac',
          url: 'http://mac.local:7777',
          createdAt: now,
        ),
      ]);
      await Future<void>.delayed(Duration.zero);
      container.read(fleetSessionsProvider.notifier).setSessions([sess]);

      final ok = await container
          .read(fleetSessionsProvider.notifier)
          .deleteSession(sess.id);
      expect(ok, isFalse);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(container.read(fleetSessionsProvider).single.id, sess.id);
    });

    test(
        'deleteSession failure invalidates stale in-flight refresh and applies authoritative server list',
        () async {
      final now = DateTime(2026);
      final sess = Session(
        id: 'claude-code:mac:race-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'race-1',
        cwd: '/tmp',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
      );
      final staleRefresh = Completer<List<Session>?>();
      var callCount = 0;
      final api = _ControlledFleetApi(
        sessionsHandler: (_) {
          callCount++;
          if (callCount == 1) return staleRefresh.future;
          return Future.value(const []);
        },
        controlHandler: (_, __, ___) async => false,
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'mac',
          url: 'http://mac.local:7777',
          createdAt: now,
        ),
      ]);
      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions([sess]);

      final inFlight = notifier.refreshSessions();
      final ok = await notifier.deleteSession(sess.id);
      expect(ok, isFalse);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(container.read(fleetSessionsProvider), isEmpty);

      // Late pre-delete refresh must not resurrect sess after reconciliation bumped epoch.
      staleRefresh.complete([sess]);
      await inFlight;
      expect(container.read(fleetSessionsProvider), isEmpty);
    });

    test(
        'reconcileFailedDelete discards response when host is removed or refresh epoch advances',
        () async {
      final now = DateTime(2026);
      final sess = Session(
        id: 'claude-code:mac:rem-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'rem-1',
        cwd: '/tmp',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
      );
      final reconcileCompleter = Completer<List<Session>?>();
      final deleteFailed = Completer<bool>();
      var calls = 0;
      final api = _ControlledFleetApi(
        sessionsHandler: (_) {
          calls++;
          if (calls == 1) return Future.value([sess]);
          return reconcileCompleter.future;
        },
        controlHandler: (_, __, ___) => deleteFailed.future,
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'mac',
          url: 'http://mac.local:7777',
          createdAt: now,
        ),
      ]);
      await Future<void>.delayed(Duration.zero);
      final notifier = container.read(fleetSessionsProvider.notifier);
      final delFuture = notifier.deleteSession(sess.id);
      deleteFailed.complete(false);
      expect(await delFuture, isFalse);

      // Remove host while reconciliation fetch is in flight; stale result must not repopulate state.
      container.read(hostsListProvider.notifier).setHosts(const []);
      reconcileCompleter.complete([sess]);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(container.read(fleetSessionsProvider), isEmpty);
    });

    test(
        'concurrent failed deleteSession calls on different hosts both reconcile and syncEpoch change still discards stale result',
        () async {
      final now = DateTime(2026);
      final sessA = Session(
        id: 'claude-code:host-a:a-1',
        agent: 'claude-code',
        host: 'host-a',
        nativeId: 'a-1',
        cwd: '/tmp/a',
        state: SessionState.working,
        activity: 'Local A',
        startedAt: now,
        lastEventAt: now,
      );
      final sessB = Session(
        id: 'claude-code:host-b:b-1',
        agent: 'claude-code',
        host: 'host-b',
        nativeId: 'b-1',
        cwd: '/tmp/b',
        state: SessionState.working,
        activity: 'Local B',
        startedAt: now,
        lastEventAt: now,
      );
      final serverA = sessA.copyWith(activity: 'Server A');
      final serverB = sessB.copyWith(activity: 'Server B');

      final hostAReconcile = Completer<List<Session>?>();
      final hostBReconcile = Completer<List<Session>?>();
      var hostACalls = 0;
      var hostBCalls = 0;

      final api = _ControlledFleetApi(
        sessionsHandler: (hostUrl) {
          if (hostUrl.contains('host-a')) {
            hostACalls++;
            if (hostACalls == 1) return Future.value([sessA]);
            return hostAReconcile.future;
          }
          hostBCalls++;
          if (hostBCalls == 1) return Future.value([sessB]);
          return hostBReconcile.future;
        },
        controlHandler: (_, __, ___) async => false,
      );
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'host-a',
          url: 'http://host-a.local:7777',
          createdAt: now,
        ),
        HostRecord(
          name: 'host-b',
          url: 'http://host-b.local:7777',
          createdAt: now,
        ),
      ]);
      await Future<void>.delayed(Duration.zero);
      final notifier = container.read(fleetSessionsProvider.notifier);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(container.read(fleetSessionsProvider).length, 2);

      final delA = notifier.deleteSession(sessA.id);
      final delB = notifier.deleteSession(sessB.id);
      expect(await delA, isFalse);
      expect(await delB, isFalse);

      // host-b finishes first (bumping _refreshEpoch), then host-a finishes second.
      hostBReconcile.complete([serverB]);
      await Future<void>.delayed(Duration.zero);
      hostAReconcile.complete([serverA]);
      await Future<void>.delayed(const Duration(milliseconds: 20));

      final byId = {
        for (final s in container.read(fleetSessionsProvider)) s.id: s,
      };
      expect(byId[sessA.id]?.activity, 'Server A');
      expect(byId[sessB.id]?.activity, 'Server B');

      // Now verify a _syncEpoch bump (fleetShowDoneProvider toggle) discards a stale reconcile.
      final staleReconcile = Completer<List<Session>?>();
      var hostACalls2 = 0;
      var returnEmptyOnNextSync2 = false;
      final api2 = _ControlledFleetApi(
        sessionsHandler: (hostUrl) {
          if (returnEmptyOnNextSync2) return Future.value(const []);
          if (hostUrl.contains('host-a')) {
            hostACalls2++;
            if (hostACalls2 == 2) return staleReconcile.future;
          }
          return Future.value(const []);
        },
        controlHandler: (_, __, ___) async => false,
      );
      final container2 = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api2),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container2.dispose);
      container2.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'host-a',
          url: 'http://host-a.local:7777',
          createdAt: now,
        ),
      ]);
      await Future<void>.delayed(Duration.zero);
      final notifier2 = container2.read(fleetSessionsProvider.notifier);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      notifier2.setSessions([sessA]);
      expect(await notifier2.deleteSession(sessA.id), isFalse);

      returnEmptyOnNextSync2 = true;
      container2.read(fleetShowDoneProvider.notifier).state = true;
      staleReconcile.complete([serverA]);
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(container2.read(fleetSessionsProvider), isEmpty);
    });

    test(
        'WorkspacesNotifier skips fallback active workspace persistence while rerun is queued and discards stale host-list refresh',
        () async {
      SharedPreferences.setMockInitialValues({});
      final hostARefresh1 = Completer<List<Workspace>?>();
      var hostACalls = 0;
      final api = _StubWorkspacesApi((hostUrl) {
        if (hostUrl.contains('host-a')) {
          hostACalls++;
          if (hostACalls == 1) return hostARefresh1.future;
          return const [Workspace(id: 'ws_a', name: 'Alpha')];
        }
        return const [Workspace(id: 'ws_b', name: 'Beta')];
      });
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(_FakeSSEClient()),
        ],
      );
      addTearDown(container.dispose);

      container.read(workspacesProvider);
      container.read(activeWorkspaceIdProvider);
      final hostsNotifier = container.read(hostsListProvider.notifier);
      hostsNotifier.setHosts([
        HostRecord(
          name: 'host-a',
          url: 'http://host-a.local:7777',
          createdAt: DateTime(2026),
        ),
      ]);
      await Future<void>.delayed(Duration.zero);

      // Host list changes mid-flight: epoch increments and rerun queues; stale host-a result is discarded.
      hostsNotifier.setHosts([
        HostRecord(
          name: 'host-a',
          url: 'http://host-a.local:7777',
          createdAt: DateTime(2026),
        ),
        HostRecord(
          name: 'host-b',
          url: 'http://host-b.local:7777',
          createdAt: DateTime(2026),
        ),
      ]);
      hostARefresh1.complete(const [Workspace(id: 'ws_stale', name: 'Stale')]);
      await Future<void>.delayed(const Duration(milliseconds: 30));

      expect(container.read(workspacesProvider).map((w) => w.id).toList(),
          ['ws_a', 'ws_b']);
      expect(container.read(activeWorkspaceIdProvider), 'ws_a');
    });

    test(
        'deleteSession failure reconciles via refresh instead of blind snapshot rollback',
        () async {
      final now = DateTime(2026);
      final staleLocal = Session(
        id: 'claude-code:mac:fail-1',
        agent: 'claude-code',
        host: 'mac',
        nativeId: 'fail-1',
        cwd: '/tmp',
        state: SessionState.working,
        activity: 'Stale local',
        startedAt: now,
        lastEventAt: now,
      );
      final serverAuthoritative = staleLocal.copyWith(
          state: SessionState.idle, activity: 'From server');

      var refreshCalls = 0;
      final api = _ControlledFleetApi(
        sessionsHandler: (_) async {
          refreshCalls++;
          return [serverAuthoritative];
        },
        controlHandler: (_, __, ___) async => false,
      );
      final sse = _FakeSSEClient();
      final container = ProviderContainer(
        overrides: [
          apiClientProvider.overrideWithValue(api),
          sseClientProvider.overrideWithValue(sse),
        ],
      );
      addTearDown(container.dispose);

      container.read(hostsListProvider.notifier).setHosts([
        HostRecord(
          name: 'mac',
          url: 'http://mac.local:7777',
          createdAt: now,
        ),
      ]);
      await Future<void>.delayed(Duration.zero);
      final notifier = container.read(fleetSessionsProvider.notifier);
      notifier.setSessions([staleLocal]);

      final ok = await notifier.deleteSession(staleLocal.id);
      expect(ok, isFalse);
      await Future<void>.delayed(const Duration(milliseconds: 20));

      expect(refreshCalls, greaterThanOrEqualTo(2));
      final sessions = container.read(fleetSessionsProvider);
      expect(sessions.length, 1);
      expect(sessions.single.activity, 'From server');
    });
  });
}
