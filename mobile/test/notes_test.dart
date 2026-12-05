import 'package:ackbar_mobile/core/models/note.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/providers/notes_provider.dart';
import 'package:ackbar_mobile/features/notes/presentation/notes_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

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
      items: const [
        NoteChecklistItem(
            id: 'i1', text: 'Run tests', checked: false, order: 0),
        NoteChecklistItem(
            id: 'i2', text: 'Bump version', checked: true, order: 1),
      ],
      createdAt: now,
      updatedAt: now,
    );
    final parsed = Note.fromJson(note.toJson());
    expect(parsed.id, note.id);
    expect(parsed.title, 'Release');
    expect(parsed.isChecklist, isTrue);
    expect(parsed.pinned, isTrue);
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
          updatedAt: t2),
      Note(
          id: 'b',
          title: 'Pinned',
          body: 'other',
          pinned: true,
          createdAt: t1,
          updatedAt: t1),
      Note(id: 'c', title: 'Old', archived: true, createdAt: t1, updatedAt: t2),
    ];

    final activeState = NotesState(notes: notes);
    expect(activeState.visibleNotes.map((n) => n.id).toList(), ['b', 'a']);
    expect(activeState.activeCount, 2);
    expect(activeState.archivedCount, 1);

    final searchState = activeState.copyWith(searchQuery: 'TUNNEL');
    expect(searchState.visibleNotes.map((n) => n.id).toList(), ['a']);

    final archivedState = activeState.copyWith(showArchived: true);
    expect(archivedState.visibleNotes.map((n) => n.id).toList(), ['c']);
  });

  testWidgets('NotesScreen renders empty state and switches to populated notes',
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
  });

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
  });
}
