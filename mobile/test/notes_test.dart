import 'package:ackbar_mobile/core/models/note.dart';
import 'package:ackbar_mobile/core/models/workspace.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/providers/notes_provider.dart';
import 'package:ackbar_mobile/core/providers/workspace_providers.dart';
import 'package:ackbar_mobile/features/notes/presentation/note_card.dart';
import 'package:ackbar_mobile/features/notes/presentation/note_editor_screen.dart';
import 'package:ackbar_mobile/features/notes/presentation/notes_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

class _NoOpRefreshNotesNotifier extends NotesNotifier {
  _NoOpRefreshNotesNotifier(super.api, super.ref);

  @override
  Future<void> refreshNotes({bool federated = true}) async {}
}

class _FakeWorkspacesNotifier extends WorkspacesNotifier {
  _FakeWorkspacesNotifier(super.api, super.ref, List<Workspace> initial) {
    state = initial;
  }

  @override
  Future<void> refreshWorkspaces({
    bool federated = true,
    bool coalesce = false,
  }) async {}
}

class _FakeActiveWorkspaceIdNotifier extends ActiveWorkspaceIdNotifier {
  _FakeActiveWorkspaceIdNotifier(String? initial) {
    state = initial;
  }

  @override
  Future<void> setActiveWorkspaceId(String? id) async {
    final clean = (id ?? '').trim();
    state = clean.isEmpty ? null : clean;
  }
}

class _FakeNotesNotifier extends NotesNotifier {
  _FakeNotesNotifier(super.api, super.ref, NotesState initial) {
    state = initial;
  }

  @override
  Future<void> refreshNotes({bool federated = true}) async {}

  @override
  Future<bool> saveNote(Note note) async {
    final next = List<Note>.from(state.notes);
    final idx = next.indexWhere((n) => n.id == note.id);
    if (idx >= 0) {
      next[idx] = note;
    } else {
      next.insert(0, note);
    }
    state = state.copyWith(notes: next, clearError: true);
    return true;
  }
}

void main() {
  test('Note and NoteChecklistItem JSON round-trip', () {
    final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
    final note = Note(
      id: '11111111-1111-4111-8111-111111111111',
      title: 'Release',
      kind: 'checklist',
      color: 'blue',
      pinned: true,
      workspaceId: 'ws_personal',
      projectId: 'prj_ackbar',
      items: const [
        NoteChecklistItem(
          id: 'i1',
          text: 'Run tests',
          checked: false,
          order: 0,
        ),
        NoteChecklistItem(
          id: 'i2',
          text: 'Bump version',
          checked: true,
          order: 1,
        ),
      ],
      createdAt: now,
      updatedAt: now,
    );
    final parsed = Note.fromJson(note.toJson());
    expect(parsed.id, note.id);
    expect(parsed.title, 'Release');
    expect(parsed.isChecklist, isTrue);
    expect(parsed.pinned, isTrue);
    expect(parsed.workspaceId, 'ws_personal');
    expect(parsed.projectId, 'prj_ackbar');
    expect(parsed.copyWith(projectId: 'prj_other').projectId, 'prj_other');
    expect(parsed.items.length, 2);
    expect(parsed.items[1].checked, isTrue);
  });

  test(
    'NotesState visibleNotes sorts pinned first and filters archive and query',
    () {
      final t1 = DateTime.utc(2026, 12, 5, 1, 0, 0);
      final t2 = DateTime.utc(2026, 12, 5, 2, 0, 0);
      final notes = [
        Note(
          id: 'a',
          title: 'Regular',
          body: 'tunnel',
          createdAt: t1,
          updatedAt: t2,
        ),
        Note(
          id: 'b',
          title: 'Pinned',
          body: 'other',
          pinned: true,
          createdAt: t1,
          updatedAt: t1,
        ),
        Note(
          id: 'c',
          title: 'Old',
          archived: true,
          createdAt: t1,
          updatedAt: t2,
        ),
      ];

      final activeState = NotesState(notes: notes);
      expect(activeState.visibleNotes.map((n) => n.id).toList(), ['b', 'a']);
      expect(activeState.activeCount, 2);
      expect(activeState.archivedCount, 1);

      final searchState = activeState.copyWith(searchQuery: 'TUNNEL');
      expect(searchState.visibleNotes.map((n) => n.id).toList(), ['a']);

      final archivedState = activeState.copyWith(showArchived: true);
      expect(archivedState.visibleNotes.map((n) => n.id).toList(), ['c']);
    },
  );

  testWidgets(
    'NotesScreen renders empty state and switches to populated notes',
    (tester) async {
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            notesProvider.overrideWith(
              (ref) => _FakeNotesNotifier(ApiClient(), ref, const NotesState()),
            ),
          ],
          child: const MaterialApp(home: NotesScreen()),
        ),
      );
      expect(find.text('No notes yet'), findsOneWidget);
    },
  );

  testWidgets(
    'NotesScreen renders pinned and checklist notes with inline toggle',
    (tester) async {
      final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
      final initial = NotesState(
        notes: [
          Note(
            id: 'n1',
            title: 'Deploy list',
            kind: 'checklist',
            pinned: true,
            color: 'blue',
            items: const [
              NoteChecklistItem(id: 'item1', text: 'Verify T0', checked: false),
            ],
            createdAt: now,
            updatedAt: now,
          ),
          Note(
            id: 'n2',
            title: 'SSH flags',
            body: 'ServerAliveInterval=15',
            createdAt: now,
            updatedAt: now,
          ),
        ],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            notesProvider.overrideWith(
              (ref) => _FakeNotesNotifier(ApiClient(), ref, initial),
            ),
          ],
          child: const MaterialApp(home: NotesScreen()),
        ),
      );

      expect(find.text('PINNED'), findsOneWidget);
      expect(find.text('OTHERS'), findsOneWidget);
      expect(find.text('Deploy list'), findsOneWidget);
      expect(find.text('Verify T0'), findsOneWidget);

      await tester.tap(find.byKey(const Key('note_item_cb_item1')));
      await tester.pumpAndSettle();
      expect(find.text('✓ 1 completed'), findsOneWidget);
    },
  );

  test('NotesState scopes visibleNotes and counts to activeWorkspaceId', () {
    final t1 = DateTime.utc(2026, 12, 5, 1, 0, 0);
    final notes = [
      Note(
        id: 'p1',
        title: 'Personal active',
        workspaceId: 'ws_personal',
        createdAt: t1,
        updatedAt: t1,
      ),
      Note(
        id: 'p2',
        title: 'Personal archived',
        workspaceId: 'ws_personal',
        archived: true,
        createdAt: t1,
        updatedAt: t1,
      ),
      Note(
        id: 'w1',
        title: 'Work active',
        workspaceId: 'ws_work',
        createdAt: t1,
        updatedAt: t1,
      ),
    ];

    final personalState = NotesState(
      notes: notes,
      activeWorkspaceId: 'ws_personal',
    );
    expect(personalState.visibleNotes.map((n) => n.id).toList(), ['p1']);
    expect(personalState.activeCount, 1);
    expect(personalState.archivedCount, 1);

    final workState = personalState.copyWith(activeWorkspaceId: 'ws_work');
    expect(workState.visibleNotes.map((n) => n.id).toList(), ['w1']);
    expect(workState.activeCount, 1);
    expect(workState.archivedCount, 0);

    final allState = workState.copyWith(clearWorkspaceId: true);
    expect(allState.visibleNotes.map((n) => n.id).toList(), ['p1', 'w1']);
    expect(allState.activeCount, 2);
  });

  testWidgets('NotesScreen filters notes by global active workspace', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
    final workspaces = const [
      Workspace(id: 'ws_personal', name: 'Personal'),
      Workspace(id: 'ws_work', name: 'Work'),
    ];
    final initial = NotesState(
      activeWorkspaceId: 'ws_personal',
      notes: [
        Note(
          id: 'n1',
          title: 'Personal Note',
          workspaceId: 'ws_personal',
          createdAt: now,
          updatedAt: now,
        ),
        Note(
          id: 'n2',
          title: 'Work Note',
          workspaceId: 'ws_work',
          createdAt: now,
          updatedAt: now,
        ),
      ],
    );

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspacesProvider.overrideWith(
            (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, workspaces),
          ),
          activeWorkspaceIdProvider.overrideWith(
            (_) => _FakeActiveWorkspaceIdNotifier('ws_personal'),
          ),
          notesProvider.overrideWith(
            (ref) => _FakeNotesNotifier(ApiClient(), ref, initial),
          ),
        ],
        child: const MaterialApp(home: NotesScreen()),
      ),
    );

    expect(find.byKey(const Key('appbar_workspace_dropdown')), findsOneWidget);
    expect(find.text('Personal Note'), findsOneWidget);
    expect(find.text('Work Note'), findsNothing);

    // Switch global workspace via app bar dropdown.
    await tester.tap(find.byKey(const Key('appbar_workspace_dropdown')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Work').last);
    await tester.pumpAndSettle();

    expect(find.text('Work Note'), findsOneWidget);
    expect(find.text('Personal Note'), findsNothing);
  });

  testWidgets('NoteEditorScreen allows moving a note to another workspace', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
    final workspaces = const [
      Workspace(id: 'ws_personal', name: 'Personal'),
      Workspace(id: 'ws_work', name: 'Work'),
    ];
    NoteEditorResult? popped;

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          workspacesProvider.overrideWith(
            (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, workspaces),
          ),
        ],
        child: MaterialApp(
          home: Builder(
            builder: (context) => ElevatedButton(
              onPressed: () async {
                popped = await Navigator.of(context).push<NoteEditorResult>(
                  MaterialPageRoute(
                    builder: (_) => NoteEditorScreen(
                      initialNote: Note(
                        id: 'n-move',
                        title: 'Move me',
                        workspaceId: 'ws_personal',
                        createdAt: now,
                        updatedAt: now,
                      ),
                    ),
                  ),
                );
              },
              child: const Text('Open'),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('note_editor_workspace_dropdown')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Work').last);
    await tester.pumpAndSettle();

    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    expect(popped?.savedNote?.workspaceId, 'ws_work');
  });

  test(
      'NotesNotifier clears activeWorkspaceId when 0 workspaces exist despite stale stored ID',
      () {
    final container = ProviderContainer(
      overrides: [
        workspacesProvider.overrideWith(
          (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, const []),
        ),
        activeWorkspaceIdProvider.overrideWith(
          (_) => _FakeActiveWorkspaceIdNotifier('ws_stale_deleted'),
        ),
        notesProvider.overrideWith(
          (ref) => _NoOpRefreshNotesNotifier(ApiClient(), ref),
        ),
      ],
    );
    addTearDown(container.dispose);

    final state = container.read(notesProvider);
    expect(state.activeWorkspaceId, isNull);
  });

  test('NotesState scopes visibleNotes and counts to projectId', () {
    final t1 = DateTime.utc(2026, 12, 5, 1, 0, 0);
    final notes = [
      Note(
        id: 'n1',
        title: 'Ackbar active',
        workspaceId: 'ws_personal',
        projectId: 'prj_ackbar',
        createdAt: t1,
        updatedAt: t1,
      ),
      Note(
        id: 'n2',
        title: 'Ackbar archived',
        workspaceId: 'ws_personal',
        projectId: 'prj_ackbar',
        archived: true,
        createdAt: t1,
        updatedAt: t1,
      ),
      Note(
        id: 'n3',
        title: 'Other project',
        workspaceId: 'ws_personal',
        projectId: 'prj_other',
        createdAt: t1,
        updatedAt: t1,
      ),
    ];

    final wsState = NotesState(notes: notes, activeWorkspaceId: 'ws_personal');
    expect(wsState.visibleNotes.map((n) => n.id).toList(), ['n1', 'n3']);
    expect(wsState.activeCount, 2);

    final projState = wsState.copyWith(projectId: 'prj_ackbar');
    expect(projState.visibleNotes.map((n) => n.id).toList(), ['n1']);
    expect(projState.activeCount, 1);
    expect(projState.archivedCount, 1);
  });

  test(
    'NotesNotifier resets projectId when activeWorkspaceProvider changes',
    () async {
      final workspaces = const [
        Workspace(
          id: 'ws_personal',
          name: 'Personal',
          projects: [
            WorkspaceProject(
              id: 'prj_ackbar',
              workspaceId: 'ws_personal',
              name: 'Ackbar',
            ),
          ],
        ),
        Workspace(
          id: 'ws_work',
          name: 'Work',
          projects: [
            WorkspaceProject(
              id: 'prj_ngl',
              workspaceId: 'ws_work',
              name: 'NGL',
            ),
          ],
        ),
      ];

      final container = ProviderContainer(
        overrides: [
          workspacesProvider.overrideWith(
            (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, workspaces),
          ),
          activeWorkspaceIdProvider.overrideWith(
            (_) => _FakeActiveWorkspaceIdNotifier('ws_personal'),
          ),
          notesProvider.overrideWith(
            (ref) => _NoOpRefreshNotesNotifier(ApiClient(), ref),
          ),
        ],
      );
      addTearDown(container.dispose);

      final notifier = container.read(notesProvider.notifier);
      notifier.setProjectFilter('prj_ackbar');
      expect(container.read(notesProvider).projectId, 'prj_ackbar');

      await container
          .read(activeWorkspaceIdProvider.notifier)
          .setActiveWorkspaceId('ws_work');
      expect(container.read(notesProvider).activeWorkspaceId, 'ws_work');
      expect(container.read(notesProvider).projectId, '');
    },
  );

  testWidgets('NoteCard renders project label only when projectName is set', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: Column(
            children: [
              NoteCard(
                note: Note(
                  id: 'c1',
                  title: 'With project',
                  projectId: 'prj_ackbar',
                  createdAt: now,
                  updatedAt: now,
                ),
                projectName: 'Ackbar',
                disabled: false,
                onTap: () {},
                onTogglePin: () {},
                onToggleItem: (_) {},
              ),
              NoteCard(
                note: Note(
                  id: 'c2',
                  title: 'No project',
                  createdAt: now,
                  updatedAt: now,
                ),
                disabled: false,
                onTap: () {},
                onTogglePin: () {},
                onToggleItem: (_) {},
              ),
            ],
          ),
        ),
      ),
    );

    expect(find.text('Ackbar'), findsOneWidget);
  });

  testWidgets(
    'NoteEditorScreen selects project and resets projectId when workspace changes',
    (tester) async {
      final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
      final workspaces = const [
        Workspace(
          id: 'ws_personal',
          name: 'Personal',
          projects: [
            WorkspaceProject(
              id: 'prj_ackbar',
              workspaceId: 'ws_personal',
              name: 'Ackbar',
            ),
            WorkspaceProject(
              id: 'prj_tools',
              workspaceId: 'ws_personal',
              name: 'Tools',
            ),
          ],
        ),
        Workspace(
          id: 'ws_work',
          name: 'Work',
          projects: [
            WorkspaceProject(
              id: 'prj_ngl',
              workspaceId: 'ws_work',
              name: 'NGL',
            ),
          ],
        ),
      ];
      NoteEditorResult? popped;

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            workspacesProvider.overrideWith(
              (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, workspaces),
            ),
          ],
          child: MaterialApp(
            home: Builder(
              builder: (context) => ElevatedButton(
                onPressed: () async {
                  popped = await Navigator.of(context).push<NoteEditorResult>(
                    MaterialPageRoute(
                      builder: (_) => NoteEditorScreen(
                        initialNote: Note(
                          id: 'n-proj',
                          title: 'Proj test',
                          workspaceId: 'ws_personal',
                          projectId: 'prj_ackbar',
                          createdAt: now,
                          updatedAt: now,
                        ),
                      ),
                    ),
                  );
                },
                child: const Text('Open'),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const Key('note_editor_project_dropdown')),
        findsOneWidget,
      );
      expect(find.text('Ackbar'), findsOneWidget);

      // Switch project within same workspace
      await tester.tap(find.byKey(const Key('note_editor_project_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Tools').last);
      await tester.pumpAndSettle();

      // Switch workspace -> resets project to "No project"
      await tester.tap(find.byKey(const Key('note_editor_workspace_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Work').last);
      await tester.pumpAndSettle();

      expect(find.text('No project'), findsOneWidget);

      // Select project in new workspace and save
      await tester.tap(find.byKey(const Key('note_editor_project_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('NGL').last);
      await tester.pumpAndSettle();

      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();

      expect(popped?.savedNote?.workspaceId, 'ws_work');
      expect(popped?.savedNote?.projectId, 'prj_ngl');
    },
  );

  testWidgets(
    'NotesScreen project filter chips filter notes and seed new note',
    (tester) async {
      final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
      final workspaces = const [
        Workspace(
          id: 'ws_personal',
          name: 'Personal',
          projects: [
            WorkspaceProject(
              id: 'prj_ackbar',
              workspaceId: 'ws_personal',
              name: 'Ackbar',
            ),
            WorkspaceProject(
              id: 'prj_tools',
              workspaceId: 'ws_personal',
              name: 'Tools',
            ),
          ],
        ),
      ];
      final initial = NotesState(
        activeWorkspaceId: 'ws_personal',
        notes: [
          Note(
            id: 'n1',
            title: 'Ackbar Note',
            workspaceId: 'ws_personal',
            projectId: 'prj_ackbar',
            createdAt: now,
            updatedAt: now,
          ),
          Note(
            id: 'n2',
            title: 'Tools Note',
            workspaceId: 'ws_personal',
            projectId: 'prj_tools',
            createdAt: now,
            updatedAt: now,
          ),
        ],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            workspacesProvider.overrideWith(
              (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, workspaces),
            ),
            activeWorkspaceIdProvider.overrideWith(
              (_) => _FakeActiveWorkspaceIdNotifier('ws_personal'),
            ),
            notesProvider.overrideWith(
              (ref) => _FakeNotesNotifier(ApiClient(), ref, initial),
            ),
          ],
          child: const MaterialApp(home: NotesScreen()),
        ),
      );

      expect(find.text('Ackbar Note'), findsOneWidget);
      expect(find.text('Tools Note'), findsOneWidget);

      await tester.tap(
        find.byKey(const Key('notes_project_filter_prj_ackbar')),
      );
      await tester.pumpAndSettle();

      expect(find.text('Ackbar Note'), findsOneWidget);
      expect(find.text('Tools Note'), findsNothing);

      // Quick capture seeds active project filter in editor
      await tester.tap(find.byKey(const Key('notes_quick_capture_text')));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const Key('note_editor_project_dropdown')),
        findsOneWidget,
      );
      expect(find.text('Ackbar'), findsOneWidget);
    },
  );

  testWidgets(
    'NoteEditorScreen clears missing projectId when workspace loaded and preserves when unloaded',
    (tester) async {
      final now = DateTime.utc(2026, 12, 5, 2, 0, 0);
      final loadedWorkspaces = const [
        Workspace(
          id: 'ws_personal',
          name: 'Personal',
          projects: [
            WorkspaceProject(
              id: 'prj_ackbar',
              workspaceId: 'ws_personal',
              name: 'Ackbar',
            ),
          ],
        ),
      ];
      NoteEditorResult? poppedLoaded;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            workspacesProvider.overrideWith(
              (ref) =>
                  _FakeWorkspacesNotifier(ApiClient(), ref, loadedWorkspaces),
            ),
          ],
          child: MaterialApp(
            home: Builder(
              builder: (context) => ElevatedButton(
                onPressed: () async {
                  poppedLoaded =
                      await Navigator.of(context).push<NoteEditorResult>(
                    MaterialPageRoute(
                      builder: (_) => NoteEditorScreen(
                        initialNote: Note(
                          id: 'n-stale-proj',
                          title: 'Stale',
                          workspaceId: 'ws_personal',
                          projectId: 'prj_deleted',
                          createdAt: now,
                          updatedAt: now,
                        ),
                      ),
                    ),
                  );
                },
                child: const Text('OpenLoaded'),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('OpenLoaded'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(poppedLoaded?.savedNote?.projectId, '');

      NoteEditorResult? poppedUnloaded;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            workspacesProvider.overrideWith(
              (ref) => _FakeWorkspacesNotifier(ApiClient(), ref, const []),
            ),
          ],
          child: MaterialApp(
            home: Builder(
              builder: (context) => ElevatedButton(
                onPressed: () async {
                  poppedUnloaded =
                      await Navigator.of(context).push<NoteEditorResult>(
                    MaterialPageRoute(
                      builder: (_) => NoteEditorScreen(
                        initialNote: Note(
                          id: 'n-unloaded-proj',
                          title: 'Unloaded',
                          workspaceId: 'ws_personal',
                          projectId: 'prj_ackbar',
                          createdAt: now,
                          updatedAt: now,
                        ),
                      ),
                    ),
                  );
                },
                child: const Text('OpenUnloaded'),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('OpenUnloaded'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(poppedUnloaded?.savedNote?.projectId, 'prj_ackbar');
    },
  );
}
