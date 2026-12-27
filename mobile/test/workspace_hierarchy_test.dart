import 'dart:async';
import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/tree_node.dart';
import 'package:ackbar_mobile/core/models/work_task.dart';
import 'package:ackbar_mobile/core/models/workspace.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/providers/workspace_providers.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/core/widgets/workspace_dropdown.dart';
import 'package:ackbar_mobile/features/fleet/presentation/fleet_screen.dart';

void main() {
  test('Workspace.fromJson parses defaults, projects, and subprojects', () {
    final ws = Workspace.fromJson({
      'id': 'ws_mode',
      'name': 'Modemobile',
      'default_agent': 'claude-code',
      'agent_accounts': {'claude-code': 'claude-code:work'},
      'projects': [
        {
          'id': 'prj_app',
          'workspace_id': 'ws_mode',
          'name': 'mode-mobile-app',
          'subprojects': [
            {
              'id': 'sub_ios',
              'project_id': 'prj_app',
              'name': 'ios',
              'subpath': 'apps/ios',
            },
            {
              'id': 'sub_android',
              'project_id': 'prj_app',
              'name': 'android',
            },
          ],
        },
      ],
    });
    expect(ws.id, 'ws_mode');
    expect(ws.defaultAgent, 'claude-code');
    expect(ws.agentAccounts['claude-code'], 'claude-code:work');
    expect(ws.projects.length, 1);
    expect(ws.projects.first.subprojects.first.name, 'ios');
    expect(ws.projects.first.subprojects.first.subpath, 'apps/ios');
    expect(ws.projects.first.subprojects.last.subpath, '');
  });

  test('resolveWorkspaceHierarchyTarget resolves IDs and node paths', () {
    const workspaces = [
      Workspace(
        id: 'ws_mode',
        name: 'Modemobile',
        projects: [
          WorkspaceProject(
            id: 'prj_ngl',
            workspaceId: 'ws_mode',
            name: 'ngl-app',
            subprojects: [
              WorkspaceSubproject(
                id: 'sub_ios',
                projectId: 'prj_ngl',
                name: 'ios',
                subpath: 'apps/ios',
              ),
            ],
          ),
        ],
      ),
      Workspace(id: 'ws_pers', name: 'Personal'),
    ];

    final byPath = resolveWorkspaceHierarchyTarget(
      workspaces,
      'ws_pers',
      nodePath: 'modemobile/ngl-app/ios',
    );
    expect(byPath.workspaceId, 'ws_mode');
    expect(byPath.projectId, 'prj_ngl');
    expect(byPath.subprojectId, 'sub_ios');
    expect(byPath.nodePath, 'Modemobile/ngl-app/ios');

    final byIds = resolveWorkspaceHierarchyTarget(
      workspaces,
      'ws_pers',
      subprojectId: 'sub_ios',
      nodePath: 'OldName/old-proj/ios',
    );
    expect(byIds.workspaceId, 'ws_mode');
    expect(byIds.projectId, 'prj_ngl');
    expect(byIds.subprojectId, 'sub_ios');
    expect(byIds.nodePath, 'Modemobile/ngl-app/ios');

    final fallback = resolveWorkspaceHierarchyTarget(workspaces, 'ws_pers');
    expect(fallback.workspaceId, 'ws_pers');
    expect(fallback.projectId, '');
    expect(fallback.subprojectId, '');
  });

  test('resolveActiveWorkspace restores persisted ID or falls back to first',
      () {
    const list = [
      Workspace(id: 'ws_1', name: 'Enuialabs'),
      Workspace(id: 'ws_2', name: 'Modemobile'),
    ];
    expect(resolveActiveWorkspace(list, 'ws_2')?.id, 'ws_2');
    expect(resolveActiveWorkspace(list, 'ws_deleted')?.id, 'ws_1');
    expect(resolveActiveWorkspace(const [], 'ws_2'), isNull);
  });

  test('sessionMatchesWorkspace and taskMatchesWorkspace prefer workspaceId',
      () {
    const ws = Workspace(id: 'ws_mode', name: 'Modemobile');
    final now = DateTime.now();
    final renamedSession = Session(
      id: 's1',
      agent: 'claude-code',
      host: 'mac',
      nativeId: 's1',
      cwd: '/work',
      state: SessionState.working,
      startedAt: now,
      lastEventAt: now,
      nodePath: 'OldName/app',
      workspaceId: 'ws_mode',
    );
    final otherSession = Session(
      id: 's2',
      agent: 'claude-code',
      host: 'mac',
      nativeId: 's2',
      cwd: '/work',
      state: SessionState.working,
      startedAt: now,
      lastEventAt: now,
      nodePath: 'Personal/ackbar',
    );
    expect(sessionMatchesWorkspace(renamedSession, ws), isTrue);
    expect(sessionMatchesWorkspace(otherSession, ws), isFalse);

    final renamedTask = WorkTask(
      id: 't1',
      title: 'Fix',
      groupName: 'OldName',
      workspaceId: 'ws_mode',
      createdAt: now,
      updatedAt: now,
    );
    expect(taskMatchesWorkspace(renamedTask, ws), isTrue);
  });

  testWidgets('WorkspaceDropdown renders active workspace and persists switch',
      (tester) async {
    SharedPreferences.setMockInitialValues({
      activeWorkspaceStorageKey: 'ws_2',
    });

    const workspaces = [
      Workspace(id: 'ws_1', name: 'Enuialabs'),
      Workspace(id: 'ws_2', name: 'Modemobile'),
    ];

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspacesProvider.overrideWith((ref) {
            final notifier = WorkspacesNotifier(
              ref.read(apiClientProvider),
              ref,
            );
            // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
            notifier.state = workspaces;
            return notifier;
          }),
        ],
        child: const MaterialApp(
          home: Scaffold(
            body: Center(child: WorkspaceDropdown()),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsOneWidget);
    expect(find.text('Modemobile'), findsOneWidget);

    await tester.tap(find.byKey(const Key('appbar_workspace_dropdown')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Enuialabs').last);
    await tester.pumpAndSettle();

    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getString(activeWorkspaceStorageKey), 'ws_1');
  });

  test(
      'SSE onHostReconnected refreshes workspaces and nodes after initial transient failure',
      () async {
    SharedPreferences.setMockInitialValues({});
    var failWorkspaces = true;
    var failNodes = true;
    var workspacesHits = 0;
    var nodesHits = 0;
    void Function(HostRecord)? reconnectedCallback;

    final mockClient = MockClient((request) async {
      switch (request.url.path) {
        case '/v1/workspaces':
          workspacesHits++;
          if (failWorkspaces) {
            return http.Response('temporary error', 503);
          }
          return http.Response(
            jsonEncode([
              {
                'id': 'ws_mode',
                'name': 'Modemobile',
                'projects': [
                  {
                    'id': 'prj_ngl',
                    'workspace_id': 'ws_mode',
                    'name': 'ngl-app',
                  }
                ],
              }
            ]),
            200,
          );
        case '/v1/nodes':
          nodesHits++;
          if (failNodes) {
            return http.Response('temporary error', 503);
          }
          return http.Response(
            jsonEncode([
              {
                'path': 'Modemobile/ngl-app',
                'project_dir': '/work/ngl-app',
                'created_at': '2026-11-01T10:00:00Z',
                'updated_at': '2026-11-01T10:00:00Z',
              }
            ]),
            200,
          );
        case '/v1/sessions':
          return http.Response('[]', 200);
        default:
          return http.Response('{}', 200);
      }
    });

    final host = HostRecord(
      name: 'mac.local',
      url: 'http://127.0.0.1:7777',
      online: true,
      createdAt: DateTime.utc(2026, 11, 20),
    );

    final sse = _TestSSEClient(
      onSubscribe: (cb) => reconnectedCallback = cb,
    );
    final api = ApiClient(client: mockClient);
    final container = ProviderContainer(
      overrides: [
        apiClientProvider.overrideWithValue(api),
        sseClientProvider.overrideWithValue(sse),
        hostsListProvider.overrideWith((_) => _StaticHostsNotifier([host])),
      ],
    );
    addTearDown(() {
      container.dispose();
      api.dispose();
      sse.dispose();
    });

    container.read(fleetSessionsProvider);
    container.read(fleetNodesProvider);
    container.read(workspacesProvider);
    await Future<void>.delayed(const Duration(milliseconds: 50));

    expect(container.read(workspacesProvider), isEmpty);
    expect(container.read(fleetNodesProvider), isEmpty);
    expect(reconnectedCallback, isNotNull);

    final initialWsHits = workspacesHits;
    final initialNodesHits = nodesHits;
    failWorkspaces = false;
    failNodes = false;

    reconnectedCallback!(host);
    await Future<void>.delayed(const Duration(milliseconds: 50));

    expect(workspacesHits, greaterThan(initialWsHits));
    expect(nodesHits, greaterThan(initialNodesHits));
    expect(container.read(workspacesProvider).map((w) => w.id), ['ws_mode']);
    expect(
      container.read(fleetNodesProvider).map((n) => n.path),
      ['Modemobile/ngl-app'],
    );
  });

  testWidgets(
      'FleetScreen on 360x800 phone viewport renders WorkspaceDropdown and promoted project folders without overflow',
      (tester) async {
    GoogleFonts.config.allowRuntimeFetching = false;
    SharedPreferences.setMockInitialValues({});
    tester.view.devicePixelRatio = 1.0;
    tester.view.physicalSize = const Size(360, 800);
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    final now = DateTime.utc(2026, 11, 20, 12, 0);
    final host = HostRecord(
      name: 'mac.local',
      url: 'http://127.0.0.1:7777',
      online: true,
      createdAt: now,
    );
    final workspacesJson = [
      {
        'id': 'ws_mode',
        'name': 'Modemobile Engineering',
        'projects': [
          {'id': 'prj_ngl', 'workspace_id': 'ws_mode', 'name': 'ngl-app'},
        ],
      }
    ];
    final nodes = [
      TreeNode(
        path: 'Modemobile Engineering/ngl-app',
        projectDir: '/work/ngl-app',
        createdAt: now,
        updatedAt: now,
      ),
    ];
    final sessions = [
      Session(
        id: 'sess-1',
        agent: 'claude-code',
        host: 'mac.local',
        nativeId: 's1',
        cwd: '/work/ngl-app',
        nodePath: 'Modemobile Engineering/ngl-app',
        workspaceId: 'ws_mode',
        projectId: 'prj_ngl',
        name: 'Build Fix',
        state: SessionState.working,
        startedAt: now,
        lastEventAt: now,
        managed: true,
      ),
    ];

    final api = ApiClient(
      client: MockClient((req) async {
        switch (req.url.path) {
          case '/v1/workspaces':
            return http.Response(jsonEncode(workspacesJson), 200);
          case '/v1/nodes':
            return http.Response(
              jsonEncode(nodes.map((n) => n.toJson()).toList()),
              200,
            );
          case '/v1/sessions':
            return http.Response(
              jsonEncode(sessions.map((s) => s.toJson()).toList()),
              200,
            );
          case '/v1/version':
            return http.Response(jsonEncode({'version': '0.1.0'}), 200);
          default:
            return http.Response('[]', 200);
        }
      }),
    );
    final sse = _TestSSEClient();
    final container = ProviderContainer(
      overrides: [
        apiClientProvider.overrideWithValue(api),
        sseClientProvider.overrideWithValue(sse),
        hostsListProvider.overrideWith((_) => _StaticHostsNotifier([host])),
      ],
    );
    addTearDown(() {
      container.dispose();
      api.dispose();
      sse.dispose();
    });

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          theme: AppTheme.darkTheme,
          home: const FleetScreen(),
        ),
      ),
    );
    await tester.pump(const Duration(milliseconds: 500));

    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsOneWidget);
    expect(find.text('NGL-APP'), findsOneWidget);
    expect(find.text('MODEMOBILE ENGINEERING'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'cold-start async host load + SSE reconnect recovers FleetScreen and promotes projects',
      (tester) async {
    GoogleFonts.config.allowRuntimeFetching = false;
    SharedPreferences.setMockInitialValues({});
    tester.view.devicePixelRatio = 1.0;
    tester.view.physicalSize = const Size(390, 844);
    addTearDown(() {
      tester.view.resetPhysicalSize();
      tester.view.resetDevicePixelRatio();
    });

    final now = DateTime.utc(2026, 11, 20, 12, 0);
    final host = HostRecord(
      name: 'mac.local',
      url: 'http://127.0.0.1:7777',
      online: true,
      createdAt: now,
    );
    var failWorkspaces = true;
    void Function(HostRecord)? reconnectedCallback;

    final nodes = [
      TreeNode(
        path: 'Modemobile/ngl-app',
        projectDir: '/work/ngl-app',
        createdAt: now,
        updatedAt: now,
      ),
    ];
    final sessions = [
      Session(
        id: 'sess-cold',
        agent: 'claude-code',
        host: 'mac.local',
        nativeId: 's-cold',
        cwd: '/work/ngl-app',
        nodePath: 'Modemobile/ngl-app',
        name: 'Cold Start Session',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
        managed: true,
      ),
    ];

    final api = ApiClient(
      client: MockClient((req) async {
        switch (req.url.path) {
          case '/v1/workspaces':
            if (failWorkspaces) {
              return http.Response('unavailable', 503);
            }
            return http.Response(
              jsonEncode([
                {
                  'id': 'ws_mode',
                  'name': 'Modemobile',
                  'projects': [
                    {
                      'id': 'prj_ngl',
                      'workspace_id': 'ws_mode',
                      'name': 'ngl-app',
                    },
                  ],
                },
              ]),
              200,
            );
          case '/v1/nodes':
            return http.Response(
              jsonEncode(nodes.map((n) => n.toJson()).toList()),
              200,
            );
          case '/v1/sessions':
            return http.Response(
              jsonEncode(sessions.map((s) => s.toJson()).toList()),
              200,
            );
          default:
            return http.Response('[]', 200);
        }
      }),
    );
    final sse = _TestSSEClient(
      onSubscribe: (cb) => reconnectedCallback = cb,
    );
    final hostsNotifier = _StaticHostsNotifier(const []);
    final container = ProviderContainer(
      overrides: [
        apiClientProvider.overrideWithValue(api),
        sseClientProvider.overrideWithValue(sse),
        hostsListProvider.overrideWith((_) => hostsNotifier),
      ],
    );
    addTearDown(() {
      container.dispose();
      api.dispose();
      sse.dispose();
    });

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          theme: AppTheme.darkTheme,
          home: const FleetScreen(),
        ),
      ),
    );
    await tester.pump(const Duration(milliseconds: 100));

    hostsNotifier.setHosts([host]);
    await tester.pump(const Duration(milliseconds: 200));

    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsNothing);
    expect(find.text('MODEMOBILE'), findsOneWidget);
    expect(reconnectedCallback, isNotNull);

    failWorkspaces = false;
    reconnectedCallback!(host);
    await tester.pump(const Duration(milliseconds: 300));

    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsOneWidget);
    expect(find.text('NGL-APP'), findsOneWidget);
    expect(find.text('MODEMOBILE'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  test('SSE workspacesUpdatedStream debounces and fetches federated=false',
      () async {
    SharedPreferences.setMockInitialValues({});
    final recordedFederated = <String?>[];
    final host = HostRecord(
      name: 'mac.local',
      url: 'http://127.0.0.1:7777',
      online: true,
      createdAt: DateTime.utc(2026, 11, 20),
    );

    final api = ApiClient(
      client: MockClient((req) async {
        if (req.url.path == '/v1/workspaces') {
          recordedFederated.add(req.url.queryParameters['federated']);
          return http.Response(
            jsonEncode([
              {'id': 'ws_1', 'name': 'Personal'},
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      }),
    );
    final sse = _TestSSEClient();
    final container = ProviderContainer(
      overrides: [
        apiClientProvider.overrideWithValue(api),
        sseClientProvider.overrideWithValue(sse),
        hostsListProvider.overrideWith((_) => _StaticHostsNotifier([host])),
      ],
    );
    addTearDown(() {
      container.dispose();
      api.dispose();
      sse.dispose();
    });

    container.read(workspacesProvider);
    await Future<void>.delayed(const Duration(milliseconds: 50));
    expect(recordedFederated, ['true']);

    sse.emitWorkspacesUpdated();
    sse.emitWorkspacesUpdated();
    await Future<void>.delayed(const Duration(milliseconds: 300));

    expect(recordedFederated, ['true', 'false']);
  });

  test('concurrent refreshWorkspaces(coalesce: true) deduplicates in-flight',
      () async {
    SharedPreferences.setMockInitialValues({});
    var workspaceCalls = 0;
    final gate = Completer<void>();
    final host = HostRecord(
      name: 'mac.local',
      url: 'http://127.0.0.1:7777',
      online: true,
      createdAt: DateTime.utc(2026, 11, 20),
    );

    final api = ApiClient(
      client: MockClient((req) async {
        if (req.url.path == '/v1/workspaces') {
          workspaceCalls++;
          await gate.future;
          return http.Response(
            jsonEncode([
              {'id': 'ws_1', 'name': 'Personal'},
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      }),
    );
    final sse = _TestSSEClient();
    final container = ProviderContainer(
      overrides: [
        apiClientProvider.overrideWithValue(api),
        sseClientProvider.overrideWithValue(sse),
        hostsListProvider.overrideWith((_) => _StaticHostsNotifier(const [])),
      ],
    );
    addTearDown(() {
      container.dispose();
      api.dispose();
      sse.dispose();
    });

    final notifier = container.read(workspacesProvider.notifier);
    container.read(hostsListProvider.notifier).setHosts([host]);
    await Future<void>.delayed(const Duration(milliseconds: 20));
    expect(workspaceCalls, 1);

    final coalescedA = notifier.refreshWorkspaces(coalesce: true);
    final coalescedB = notifier.refreshWorkspaces(coalesce: true);
    gate.complete();
    await Future.wait([coalescedA, coalescedB]);

    expect(workspaceCalls, 1);
    expect(container.read(workspacesProvider).map((w) => w.id), ['ws_1']);
  });

  test(
      'refreshWorkspaces skips offline hosts and preserves persisted activeWorkspaceId',
      () async {
    SharedPreferences.setMockInitialValues({
      activeWorkspaceStorageKey: 'ws_offline',
    });
    final requestedHosts = <String>[];
    final onlineHost = HostRecord(
      name: 'mac.local',
      url: 'http://127.0.0.1:7777',
      online: true,
      createdAt: DateTime.utc(2026, 11, 20),
    );
    final offlineHost = HostRecord(
      name: 'linux.local',
      url: 'http://127.0.0.1:7778',
      online: false,
      createdAt: DateTime.utc(2026, 11, 20),
    );

    final api = ApiClient(
      client: MockClient((req) async {
        requestedHosts.add('${req.url.host}:${req.url.port}');
        if (req.url.path == '/v1/workspaces') {
          return http.Response(
            jsonEncode([
              {'id': 'ws_online', 'name': 'Online Workspace'},
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      }),
    );
    final sse = _TestSSEClient();
    final container = ProviderContainer(
      overrides: [
        apiClientProvider.overrideWithValue(api),
        sseClientProvider.overrideWithValue(sse),
        hostsListProvider.overrideWith(
          (_) => _StaticHostsNotifier([onlineHost, offlineHost]),
        ),
      ],
    );
    addTearDown(() {
      container.dispose();
      api.dispose();
      sse.dispose();
    });

    container.read(workspacesProvider);
    await Future<void>.delayed(const Duration(milliseconds: 50));

    expect(requestedHosts, ['127.0.0.1:7777']);
    expect(container.read(workspacesProvider).map((w) => w.id), ['ws_online']);
    expect(container.read(activeWorkspaceIdProvider), 'ws_offline');
  });

  testWidgets(
      'WorkspaceDropdown truncates closed label in narrow parent while menu shows full readable width',
      (tester) async {
    const longName = 'Very Long Organization Workspace Name';
    const workspaces = [
      Workspace(id: 'ws_1', name: longName),
      Workspace(id: 'ws_2', name: 'Personal'),
    ];

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspacesProvider.overrideWith((ref) {
            final notifier = WorkspacesNotifier(
              ref.read(apiClientProvider),
              ref,
            );
            // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
            notifier.state = workspaces;
            return notifier;
          }),
        ],
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 90,
              child: WorkspaceDropdown(maxWidth: 96),
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsOneWidget);
    final closedLabelText = tester.widget<Text>(
      find
          .descendant(
            of: find.byKey(const Key('appbar_workspace_dropdown')),
            matching: find.text(longName),
          )
          .first,
    );
    expect(closedLabelText.maxLines, 1);
    expect(closedLabelText.softWrap, isFalse);
    expect(tester.takeException(), isNull);

    await tester.tap(find.byKey(const Key('appbar_workspace_dropdown')));
    await tester.pumpAndSettle();

    final menuItemText = tester.widget<Text>(find.text(longName).last);
    final menuConstrainedBox = tester.widget<ConstrainedBox>(
      find
          .ancestor(
            of: find.text(longName).last,
            matching: find.byType(ConstrainedBox),
          )
          .first,
    );
    expect(menuItemText.data, longName);
    expect(menuItemText.maxLines, 1);
    expect(menuItemText.softWrap, isFalse);
    expect(menuConstrainedBox.constraints.maxWidth, 200.0);

    await tester.tapAt(const Offset(5, 5));
    await tester.pumpAndSettle();

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspacesProvider.overrideWith((ref) {
            final notifier = WorkspacesNotifier(
              ref.read(apiClientProvider),
              ref,
            );
            // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
            notifier.state = workspaces;
            return notifier;
          }),
        ],
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 44,
              child: WorkspaceDropdown(maxWidth: 96),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsNothing);
    expect(tester.takeException(), isNull);
  });
}

class _StaticHostsNotifier extends StateNotifier<List<HostRecord>>
    implements HostsNotifier {
  _StaticHostsNotifier(super.initial);

  @override
  void setHosts(List<HostRecord> hosts) {
    state = hosts;
  }

  @override
  Future<void> refreshHosts() async {}

  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

class _TestSSEClient extends SSEClient {
  final void Function(void Function(HostRecord)? onHostReconnected)?
      onSubscribe;
  final StreamController<void> _workspacesCtrl =
      StreamController<void>.broadcast();

  _TestSSEClient({this.onSubscribe});

  @override
  Stream<void> get workspacesUpdatedStream => _workspacesCtrl.stream;

  void emitWorkspacesUpdated() => _workspacesCtrl.add(null);

  @override
  Stream<Session> subscribeMultipleHosts(
    List<HostRecord> hosts, {
    bool includeOffline = false,
    void Function(HostRecord host)? onHostReconnected,
    bool? includeArchived,
    bool? includeDone,
  }) {
    onSubscribe?.call(onHostReconnected);
    return const Stream.empty();
  }

  @override
  void dispose() {
    _workspacesCtrl.close();
    super.dispose();
  }
}
