import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/workspace.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/providers/spawn_preferences_provider.dart';
import 'package:ackbar_mobile/core/providers/workspace_providers.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/features/fleet/presentation/new_session_sheet.dart';

Widget _wrapWithScope(Widget child, {List<Override> overrides = const []}) {
  return ProviderScope(
    overrides: overrides,
    child: MaterialApp(theme: AppTheme.darkTheme, home: Scaffold(body: child)),
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  GoogleFonts.config.allowRuntimeFetching = false;

  setUp(() {
    SharedPreferences.setMockInitialValues({});
  });

  group('NewSessionSheet Widget Tests', () {
    testWidgets('renders all core fields, agent choices, and launch button',
        (tester) async {
      await tester.pumpWidget(_wrapWithScope(const NewSessionSheet()));
      await tester.pumpAndSettle();

      expect(find.text('LAUNCH AGENT SESSION'), findsOneWidget);
      expect(find.text('Claude Code'), findsOneWidget);
      expect(find.text('Antigravity'), findsOneWidget);
      expect(find.text('Codex'), findsOneWidget);
      expect(find.text('TMUX (Live PTY)'), findsOneWidget);
      expect(find.text('HEADLESS (Chat)'), findsOneWidget);
      expect(find.text('ADVANCED (Custom Directory, Title, Prompt)'),
          findsOneWidget);
      expect(find.text('LAUNCH SESSION'), findsOneWidget);
    });

    testWidgets(
        'validates missing hierarchy target and empty working directory on submission',
        (tester) async {
      await tester.pumpWidget(_wrapWithScope(const NewSessionSheet()));
      await tester.pumpAndSettle();

      final launchBtn = find.text('LAUNCH SESSION');
      expect(launchBtn, findsOneWidget);
      await tester.tap(launchBtn);
      await tester.pumpAndSettle();

      expect(
        find.text(
            'Select a workspace/project or enter a custom working directory.'),
        findsOneWidget,
      );
      expect(find.byKey(const Key('new_session_cwd_input')), findsOneWidget);
    });

    testWidgets('honors prefilled cwd and folder parameters', (tester) async {
      await tester.pumpWidget(_wrapWithScope(const NewSessionSheet(
        prefillCwd: '~/Work/Ackbar/mobile',
        prefillFolder: 'Ackbar Mobile',
        prefillHost: 'gpu-box',
      )));
      await tester.pumpAndSettle();

      expect(find.text('~/Work/Ackbar/mobile'), findsOneWidget);
      expect(find.text('Ackbar Mobile'), findsOneWidget);
    });

    testWidgets(
        'renders workspace, project, and subproject selectors and spawns with empty cwd',
        (tester) async {
      Map<String, dynamic>? spawnBody;
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          spawnBody = jsonDecode(request.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'sess-managed-99',
              'id': 'claude-code:local:sess-managed-99',
              'cwd': '/Users/dev/Ackbar/workspaces/Modemobile/ngl-app/ios',
            }),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      const sampleWorkspaces = [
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
                WorkspaceSubproject(
                  id: 'sub_android',
                  projectId: 'prj_ngl',
                  name: 'android',
                  subpath: 'apps/android',
                ),
              ],
            ),
          ],
        ),
        Workspace(id: 'ws_pers', name: 'Personal'),
      ];

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          Builder(
            builder: (context) => ElevatedButton(
              onPressed: () => NewSessionSheet.show(
                context,
                initialNodePath: 'Modemobile/ngl-app',
              ),
              child: const Text('OPEN MANAGED'),
            ),
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
            workspacesProvider.overrideWith((ref) {
              final notifier = WorkspacesNotifier(testApi, ref);
              // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
              notifier.state = sampleWorkspaces;
              return notifier;
            }),
            activeWorkspaceProvider.overrideWithValue(sampleWorkspaces.last),
          ],
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('OPEN MANAGED'));
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('new_session_workspace_dropdown')),
          findsOneWidget);
      expect(find.byKey(const Key('new_session_project_dropdown')),
          findsOneWidget);
      expect(find.byKey(const Key('new_session_subproject_dropdown')),
          findsOneWidget);

      await tester
          .tap(find.byKey(const Key('new_session_subproject_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('ios').last);
      await tester.pumpAndSettle();

      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(spawnBody, isNotNull);
      expect(spawnBody!.containsKey('cwd'), isFalse);
      expect(spawnBody!['workspace_id'], equals('ws_mode'));
      expect(spawnBody!['project_id'], equals('prj_ngl'));
      expect(spawnBody!['subproject_id'], equals('sub_ios'));
      expect(spawnBody!['node_path'], equals('Modemobile/ngl-app/ios'));
    });

    testWidgets(
        'prefills from initial IDs and supports custom cwd override in Advanced',
        (tester) async {
      Map<String, dynamic>? spawnBody;
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          spawnBody = jsonDecode(request.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'sess-custom-1',
              'id': 'claude-code:local:sess-custom-1',
            }),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      const sampleWorkspaces = [
        Workspace(
          id: 'ws_pers',
          name: 'Personal',
          projects: [
            WorkspaceProject(
              id: 'prj_ackbar',
              workspaceId: 'ws_pers',
              name: 'ackbar',
            ),
          ],
        ),
      ];

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          const NewSessionSheet(
            initialWorkspaceId: 'ws_pers',
            initialProjectId: 'prj_ackbar',
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
            workspacesProvider.overrideWith((ref) {
              final notifier = WorkspacesNotifier(testApi, ref);
              // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
              notifier.state = sampleWorkspaces;
              return notifier;
            }),
            activeWorkspaceProvider.overrideWithValue(sampleWorkspaces.first),
          ],
        ),
      );
      await tester.pumpAndSettle();

      await tester.ensureVisible(
          find.text('ADVANCED (Custom Directory, Title, Prompt)'));
      await tester.tap(find.text('ADVANCED (Custom Directory, Title, Prompt)'));
      await tester.pumpAndSettle();

      expect(find.text('Managed workspace (auto)'), findsOneWidget);
      await tester.enterText(
          find.byKey(const Key('new_session_cwd_input')), '/custom/override');

      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(spawnBody, isNotNull);
      expect(spawnBody!['cwd'], equals('/custom/override'));
      expect(spawnBody!['workspace_id'], equals('ws_pers'));
      expect(spawnBody!['project_id'], equals('prj_ackbar'));
    });

    testWidgets(
        'selecting (Unassigned) clears prefilled folder and rejects empty cwd without stale node_path',
        (tester) async {
      bool spawnCalled = false;
      Map<String, dynamic>? spawnBody;
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          spawnCalled = true;
          spawnBody = jsonDecode(request.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'sess-unassigned-1',
              'id': 'claude-code:local:sess-unassigned-1',
            }),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      const sampleWorkspaces = [
        Workspace(
          id: 'ws_mode',
          name: 'Modemobile',
          projects: [
            WorkspaceProject(
              id: 'prj_ngl',
              workspaceId: 'ws_mode',
              name: 'ngl-app',
            ),
          ],
        ),
      ];

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          const NewSessionSheet(
            initialNodePath: 'Modemobile/ngl-app',
            prefillFolder: 'Modemobile/ngl-app',
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
            workspacesProvider.overrideWith((ref) {
              final notifier = WorkspacesNotifier(testApi, ref);
              // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
              notifier.state = sampleWorkspaces;
              return notifier;
            }),
            activeWorkspaceProvider.overrideWithValue(sampleWorkspaces.first),
          ],
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('new_session_workspace_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('(Unassigned)').last);
      await tester.pumpAndSettle();

      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(spawnCalled, isFalse);
      expect(
        find.text(
            'Select a workspace/project or enter a custom working directory.'),
        findsOneWidget,
      );

      await tester.enterText(
          find.byKey(const Key('new_session_cwd_input')), '/tmp/unassigned');
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(spawnCalled, isTrue);
      expect(spawnBody, isNotNull);
      expect(spawnBody!['cwd'], equals('/tmp/unassigned'));
      expect(spawnBody!.containsKey('node_path'), isFalse);
    });

    testWidgets('allows toggling execution engine between tmux and headless',
        (tester) async {
      await tester.pumpWidget(_wrapWithScope(const NewSessionSheet()));
      await tester.pumpAndSettle();

      final headlessToggle = find.text('HEADLESS (Chat)');
      expect(headlessToggle, findsOneWidget);
      await tester.tap(headlessToggle);
      await tester.pumpAndSettle();

      // Tapping tmux toggle switches back
      final tmuxToggle = find.text('TMUX (Live PTY)');
      await tester.tap(tmuxToggle);
      await tester.pumpAndSettle();
    });

    testWidgets('successful launch calls spawnSession and dismisses',
        (tester) async {
      bool spawnCalled = false;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          spawnCalled = true;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'sess-100',
              'id': 'claude-code:local:sess-100',
            }),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          Builder(
            builder: (context) => ElevatedButton(
              onPressed: () => NewSessionSheet.show(
                context,
                prefillCwd: '/my/test/project',
              ),
              child: const Text('OPEN'),
            ),
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
          ],
        ),
      );
      await tester.pumpAndSettle();

      // Open sheet
      await tester.tap(find.text('OPEN'));
      await tester.pumpAndSettle();

      expect(find.text('LAUNCH AGENT SESSION'), findsOneWidget);
      expect(find.text('/my/test/project'), findsOneWidget);

      // Tap Launch Session
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(spawnCalled, isTrue);
      // Sheet should now be popped
      expect(find.text('LAUNCH AGENT SESSION'), findsNothing);
    });

    testWidgets(
        'filters agent choices based on host discovery (omits Codex when not installed)',
        (tester) async {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/agents/discovery') {
          return http.Response(
            jsonEncode([
              {
                'agent': 'claude-code',
                'display_name': 'Claude Code',
                'installed': true
              },
              {
                'agent': 'antigravity',
                'display_name': 'Antigravity',
                'installed': true
              },
              {'agent': 'codex', 'display_name': 'Codex', 'installed': false},
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          const NewSessionSheet(prefillHost: 'Legion'),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
          ],
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Claude Code'), findsOneWidget);
      expect(find.text('Antigravity'), findsOneWidget);
      expect(find.text('Codex'), findsNothing);
    });

    testWidgets(
        'auto-adjusts selected agent if default selection is not installed',
        (tester) async {
      String? spawnedAgent;
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/agents/discovery') {
          return http.Response(
            jsonEncode([
              {
                'agent': 'claude-code',
                'display_name': 'Claude Code',
                'installed': false
              },
              {
                'agent': 'antigravity',
                'display_name': 'Antigravity',
                'installed': true
              },
              {'agent': 'codex', 'display_name': 'Codex', 'installed': false},
            ]),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/spawn') {
          final body = jsonDecode(request.body) as Map<String, dynamic>;
          spawnedAgent = body['agent'] as String?;
          return http.Response(
            jsonEncode({'status': 'spawned', 'session_id': 'sess-101'}),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          const NewSessionSheet(
            prefillCwd: '/my/test/project',
            prefillHost: 'devbox',
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
          ],
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Antigravity'), findsOneWidget);
      expect(find.text('Claude Code'), findsNothing);
      expect(find.text('Codex'), findsNothing);

      // Launch session and verify it spawned antigravity
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(spawnedAgent, equals('antigravity'));
    });

    testWidgets(
        'shows warning banner and disables launch when no agents installed',
        (tester) async {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/agents/discovery') {
          return http.Response(
            jsonEncode([
              {
                'agent': 'claude-code',
                'display_name': 'Claude Code',
                'installed': false
              },
              {
                'agent': 'antigravity',
                'display_name': 'Antigravity',
                'installed': false
              },
              {'agent': 'codex', 'display_name': 'Codex', 'installed': false},
            ]),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          const NewSessionSheet(
            prefillCwd: '/my/test/project',
            prefillHost: 'remote-vm',
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
          ],
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('No supported agents detected on remote-vm.'),
          findsOneWidget);
      final launchBtn = tester.widget<ElevatedButton>(
          find.widgetWithText(ElevatedButton, 'LAUNCH SESSION'));
      expect(launchBtn.onPressed, isNull);
    });

    testWidgets(
        'matches prefillHost case-insensitively against hostsListProvider and normalizes local session host to selected host',
        (tester) async {
      Map<String, dynamic>? spawnBody;
      String? transcriptRequestedHost;
      Session? poppedSession;
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/agents/discovery') {
          return http.Response(
            jsonEncode([
              {
                'agent': 'antigravity',
                'display_name': 'Antigravity',
                'installed': true,
              },
            ]),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/spawn') {
          spawnBody = jsonDecode(request.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'agy-uuid-77',
              'id': 'antigravity:local:agy-uuid-77',
              'host': 'local',
              'engine_type': 'headless',
              'session': {
                'id': 'antigravity:local:agy-uuid-77',
                'agent': 'antigravity',
                'host': 'local',
                'native_id': 'agy-uuid-77',
                'cwd': '/home/dev/ackbar',
                'state': 3,
                'managed': true,
                'engine_type': 'headless',
                'name': 'Antigravity Chat',
              },
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/transcript') {
          transcriptRequestedHost = request.url.host;
          return http.Response(
            jsonEncode({
              'session_id': 'antigravity:local:agy-uuid-77',
              'native_id': 'agy-uuid-77',
              'agent': 'antigravity',
              'title': 'Antigravity Chat',
              'cwd': '/home/dev/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      final hostsNotifier = HostsNotifier(testApi);
      hostsNotifier.addHost(
        HostRecord(
          name: 'MacBook',
          url: 'http://100.100.10.2:7777',
          online: true,
          latencyMs: 8,
          version: 'v0.3.0',
          uptime: 'Active',
          sessionsCount: 0,
          createdAt: DateTime.now(),
        ),
      );
      hostsNotifier.addHost(
        HostRecord(
          name: 'Legion',
          url: 'http://100.125.180.4:7777',
          online: true,
          latencyMs: 5,
          version: 'v0.3.0',
          uptime: 'Active',
          sessionsCount: 1,
          createdAt: DateTime.now(),
        ),
      );

      await tester.pumpWidget(
        _wrapWithScope(
          Builder(
            builder: (context) => ElevatedButton(
              onPressed: () async {
                poppedSession = await NewSessionSheet.show(
                  context,
                  prefillCwd: '/home/dev/ackbar',
                  prefillHost: 'legion', // lowercase vs 'Legion' in hosts list
                );
              },
              child: const Text('OPEN SHEET'),
            ),
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
            hostsListProvider.overrideWith((_) => hostsNotifier),
          ],
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('OPEN SHEET'));
      await tester.pumpAndSettle();

      // Host dropdown should normalize 'legion' to 'Legion'
      expect(find.text('Legion'), findsWidgets);

      // Select Headless engine
      await tester.ensureVisible(find.text('HEADLESS (Chat)'));
      await tester.tap(find.text('HEADLESS (Chat)'));
      await tester.pumpAndSettle();

      // Tap Launch Session
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 600));

      expect(spawnBody, isNotNull);
      expect(spawnBody!['agent'], equals('antigravity'));
      expect(spawnBody!['engine_type'], equals('headless'));
      expect(spawnBody!['host'], equals('local'));

      // Resulting session host should be normalized from 'local' to 'Legion'
      expect(poppedSession, isNotNull);
      expect(poppedSession!.host, equals('Legion'));
      expect(transcriptRequestedHost, equals('100.125.180.4'));

      // Should have navigated to TranscriptScreen showing session title
      expect(find.text('Antigravity Chat'), findsOneWidget);
    });

    testWidgets('displays error banner inside NewSessionSheet when spawn fails',
        (tester) async {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          return http.Response('Remote host not found', 404);
        }
        return http.Response('[]', 200);
      });

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      await tester.pumpWidget(
        _wrapWithScope(
          const NewSessionSheet(
            prefillCwd: '/home/dev/ackbar',
            prefillHost: 'legion',
          ),
          overrides: [
            apiClientProvider.overrideWithValue(testApi),
            sseClientProvider.overrideWithValue(testSse),
          ],
        ),
      );
      await tester.pumpAndSettle();

      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pumpAndSettle();

      expect(
        find.text(
          'Failed to launch session on legion. Check daemon connection and directory path.',
        ),
        findsOneWidget,
      );
      // Sheet remains open so user can see error and retry
      expect(find.text('LAUNCH AGENT SESSION'), findsOneWidget);
    });

    testWidgets(
        'defaults engine to headless, resolves workspace defaults, preserves manual overrides, forwards account_id, and learns spawn choices',
        (tester) async {
      final spawnedPayloads = <Map<String, dynamic>>[];
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          final decoded = jsonDecode(request.body) as Map<String, dynamic>;
          spawnedPayloads.add(decoded);
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'sess-learned-${spawnedPayloads.length}',
              'id':
                  '${decoded['agent']}:local:sess-learned-${spawnedPayloads.length}',
            }),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      const sampleWorkspaces = [
        Workspace(
          id: 'ws_work',
          name: 'Work',
          defaultAgent: 'claude-code',
          agentAccounts: {
            'claude-code': 'work-claude',
            'antigravity': 'work-agy',
          },
        ),
        Workspace(
          id: 'ws_personal',
          name: 'Personal',
          defaultAgent: 'grok',
          agentAccounts: {
            'grok': 'personal-grok',
          },
        ),
      ];

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      Future<void> openSheet(WidgetTester tester, {String? initialWs}) async {
        await tester.pumpWidget(
          ProviderScope(
            key: UniqueKey(),
            overrides: [
              apiClientProvider.overrideWithValue(testApi),
              sseClientProvider.overrideWithValue(testSse),
              workspacesProvider.overrideWith((ref) {
                final notifier = WorkspacesNotifier(testApi, ref);
                // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
                notifier.state = sampleWorkspaces;
                return notifier;
              }),
              activeWorkspaceProvider.overrideWithValue(sampleWorkspaces.first),
            ],
            child: MaterialApp(
              theme: AppTheme.darkTheme,
              home: Scaffold(
                body: Builder(
                  builder: (ctx) => ElevatedButton(
                    onPressed: () => NewSessionSheet.show(
                      ctx,
                      prefillCwd: '/work/proj',
                      initialWorkspaceId: initialWs,
                    ),
                    child: const Text('OPEN LAUNCH SHEET'),
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.text('OPEN LAUNCH SHEET'));
        await tester.pumpAndSettle();
      }

      // 1) Switching workspace updates agent to ws_personal's defaultAgent ('grok') and keeps headless default
      await openSheet(tester, initialWs: 'ws_work');
      await tester.tap(find.byKey(const Key('new_session_workspace_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Personal').last);
      await tester.pumpAndSettle();

      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));

      expect(spawnedPayloads.length, equals(1));
      expect(spawnedPayloads.first['agent'], equals('grok'));
      expect(spawnedPayloads.first['engine_type'], equals('headless'));
      expect(spawnedPayloads.first['account_id'], equals('personal-grok'));

      // 2) Manual tap on agent in ws_work is NOT clobbered when switching workspace back and forth
      await openSheet(tester, initialWs: 'ws_work');
      await tester.tap(find.text('Antigravity'));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('new_session_workspace_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Personal').last);
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('new_session_workspace_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Work').last);
      await tester.pumpAndSettle();

      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));

      expect(spawnedPayloads.length, equals(2));
      expect(spawnedPayloads[1]['agent'], equals('antigravity'));
      expect(spawnedPayloads[1]['account_id'], equals('work-agy'));

      // Spawn Antigravity a 2nd time in ws_work so the 3rd open learns Antigravity over workspace default 'claude-code'.
      await openSheet(tester, initialWs: 'ws_work');
      await tester.tap(find.text('Antigravity'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));
      expect(spawnedPayloads.length, equals(3));

      // Wait for SharedPreferences write and verify 3rd open preselects Antigravity without manual tap.
      await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)));
      await openSheet(tester, initialWs: 'ws_work');
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));

      expect(spawnedPayloads.length, equals(4));
      expect(spawnedPayloads[3]['agent'], equals('antigravity'));
      expect(spawnedPayloads[3]['engine_type'], equals('headless'));
      expect(spawnedPayloads[3]['account_id'], equals('work-agy'));

      // Verify storage key exists in SharedPreferences.
      final prefs = await SharedPreferences.getInstance();
      expect(
        prefs.getString(SpawnPreferencesNotifier.storageKey),
        contains('antigravity'),
      );
    });

    testWidgets(
        'spawning tmux-only agent records agent and host without recording tmux into engine history',
        (tester) async {
      final spawnedPayloads = <Map<String, dynamic>>[];
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/spawn') {
          final decoded = jsonDecode(request.body) as Map<String, dynamic>;
          spawnedPayloads.add(decoded);
          return http.Response(
            jsonEncode({
              'status': 'spawned',
              'session_id': 'sess-codex-${spawnedPayloads.length}',
              'id':
                  '${decoded['agent']}:local:sess-codex-${spawnedPayloads.length}',
            }),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      const sampleWorkspaces = [
        Workspace(id: 'ws_work', name: 'Work'),
      ];

      final testApi = ApiClient(client: mockClient);
      final testSse = SSEClient(client: mockClient);

      Future<void> openSheet(WidgetTester tester) async {
        await tester.pumpWidget(
          ProviderScope(
            key: UniqueKey(),
            overrides: [
              apiClientProvider.overrideWithValue(testApi),
              sseClientProvider.overrideWithValue(testSse),
              workspacesProvider.overrideWith((ref) {
                final notifier = WorkspacesNotifier(testApi, ref);
                // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
                notifier.state = sampleWorkspaces;
                return notifier;
              }),
              activeWorkspaceProvider.overrideWithValue(sampleWorkspaces.first),
            ],
            child: MaterialApp(
              theme: AppTheme.darkTheme,
              home: Scaffold(
                body: Builder(
                  builder: (ctx) => ElevatedButton(
                    onPressed: () => NewSessionSheet.show(
                      ctx,
                      prefillCwd: '/work/proj',
                      initialWorkspaceId: 'ws_work',
                    ),
                    child: const Text('OPEN CODEX SHEET'),
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.text('OPEN CODEX SHEET'));
        await tester.pumpAndSettle();
      }

      // 1) Spawn tmux-only Codex.
      await openSheet(tester);
      await tester.tap(find.text('Codex'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));

      expect(spawnedPayloads.length, equals(1));
      expect(spawnedPayloads.first['agent'], equals('codex'));
      expect(spawnedPayloads.first['engine_type'], equals('tmux'));

      await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)));
      final prefs = await SharedPreferences.getInstance();
      final saved =
          jsonDecode(prefs.getString(SpawnPreferencesNotifier.storageKey)!)
              as Map<String, dynamic>;
      final wsBucket = saved['ws_work'] as Map<String, dynamic>;
      final globalBucket =
          saved[SpawnPreferencesState.globalBucketKey] as Map<String, dynamic>;
      expect(wsBucket['agents'], equals(['codex']));
      expect(wsBucket['hosts'], equals(['local']));
      expect(wsBucket.containsKey('engines'), isFalse);
      expect(globalBucket.containsKey('engines'), isFalse);

      // 2) Switching back to Claude Code on next open still defaults to headless.
      await openSheet(tester);
      await tester.tap(find.text('Claude Code'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('LAUNCH SESSION'));
      await tester.tap(find.text('LAUNCH SESSION'));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));

      expect(spawnedPayloads.length, equals(2));
      expect(spawnedPayloads[1]['agent'], equals('claude-code'));
      expect(spawnedPayloads[1]['engine_type'], equals('headless'));
    });
  });
}
