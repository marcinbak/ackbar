import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/work_task.dart';
import 'package:ackbar_mobile/core/models/workspace.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/providers/workspace_providers.dart';
import 'package:ackbar_mobile/core/widgets/workspace_dropdown.dart';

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
}
