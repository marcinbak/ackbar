import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/models/note.dart';
import '../../../core/models/workspace.dart';
import '../../../core/providers/notes_provider.dart';
import '../../../core/providers/workspace_providers.dart';
import '../../../core/theme/app_colors.dart';
import '../../../core/widgets/ackbar_app_bar.dart';
import '../../../core/widgets/workspace_dropdown.dart';
import 'note_card.dart';
import 'note_editor_screen.dart';

class NotesScreen extends ConsumerStatefulWidget {
  const NotesScreen({super.key});

  @override
  ConsumerState<NotesScreen> createState() => _NotesScreenState();
}

class _NotesScreenState extends ConsumerState<NotesScreen> {
  final TextEditingController _searchController = TextEditingController();

  @override
  void dispose() {
    _searchController.dispose();
    super.dispose();
  }

  Future<void> _openEditor({
    Note? existing,
    String defaultKind = 'text',
  }) async {
    final now = DateTime.now().toUtc();
    final activeWorkspace = ref.read(activeWorkspaceProvider);
    final activeWorkspaceId = activeWorkspace?.id ?? '';
    final activeProjectId = ref.read(notesProvider).projectId;
    final seededProjectId = activeProjectId.isNotEmpty &&
            (activeWorkspace?.projects.any((p) => p.id == activeProjectId) ??
                false)
        ? activeProjectId
        : '';
    final initial = existing ??
        Note(
          id: generateNoteUuid(),
          kind: defaultKind,
          workspaceId: activeWorkspaceId,
          projectId: seededProjectId,
          items: defaultKind == 'checklist'
              ? [NoteChecklistItem(id: generateNoteUuid(), text: '', order: 0)]
              : const [],
          createdAt: now,
          updatedAt: now,
        );

    final isOffline = ref.read(notesProvider).isOffline;
    final result = await Navigator.of(context).push<NoteEditorResult>(
      MaterialPageRoute(
        builder: (_) => NoteEditorScreen(
          initialNote: initial,
          isNew: existing == null,
          readOnly: isOffline,
        ),
      ),
    );
    if (!mounted || result == null) return;
    final notifier = ref.read(notesProvider.notifier);
    if (result.deleted && existing != null) {
      await notifier.deleteNote(existing.id);
    } else if (result.savedNote != null) {
      await notifier.saveNote(result.savedNote!);
    }
  }

  String? _resolveProjectName(List<Workspace> workspaces, String projectId) {
    if (projectId.isEmpty) return null;
    for (final ws in workspaces) {
      for (final p in ws.projects) {
        if (p.id == projectId) return p.name;
      }
    }
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final brightness = Theme.of(context).brightness;
    final notesState = ref.watch(notesProvider);
    final notifier = ref.read(notesProvider.notifier);
    final workspaces = ref.watch(workspacesProvider);
    final activeWorkspace = ref.watch(activeWorkspaceProvider);
    final projects = activeWorkspace?.projects ?? const <WorkspaceProject>[];
    final visible = notesState.visibleNotes;
    final pinned = visible.where((n) => n.pinned).toList();
    final others = visible.where((n) => !n.pinned).toList();

    return Scaffold(
      backgroundColor: AppColors.background,
      appBar: AckbarAppBar(
        title: 'NOTES',
        titleTrailing: const WorkspaceDropdown(),
        actions: [
          IconButton(
            icon: const Icon(
              Icons.refresh_rounded,
              size: 18,
              color: AppColors.infoCyan,
            ),
            tooltip: 'Refresh notes',
            onPressed: () => notifier.refreshNotes(federated: true),
          ),
        ],
      ),
      body: RefreshIndicator(
        onRefresh: () => notifier.refreshNotes(federated: true),
        child: ListView(
          padding: const EdgeInsets.fromLTRB(14, 12, 14, 88),
          children: [
            TextField(
              key: const Key('notes_search_input'),
              controller: _searchController,
              onChanged: notifier.setSearchQuery,
              style: const TextStyle(color: AppColors.textPrimary),
              decoration: InputDecoration(
                hintText: 'Search notes...',
                hintStyle: const TextStyle(color: AppColors.textMuted),
                prefixIcon: const Icon(
                  Icons.search,
                  size: 20,
                  color: AppColors.textMuted,
                ),
                suffixIcon: notesState.searchQuery.isNotEmpty
                    ? IconButton(
                        icon: const Icon(Icons.close, size: 18),
                        onPressed: () {
                          _searchController.clear();
                          notifier.setSearchQuery('');
                        },
                      )
                    : null,
                filled: true,
                fillColor: AppColors.surface,
                contentPadding: const EdgeInsets.symmetric(vertical: 10),
                border: OutlineInputBorder(
                  borderRadius: BorderRadius.circular(10),
                  borderSide: const BorderSide(color: AppColors.outlineSubtle),
                ),
                enabledBorder: OutlineInputBorder(
                  borderRadius: BorderRadius.circular(10),
                  borderSide: const BorderSide(color: AppColors.outlineSubtle),
                ),
              ),
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                ChoiceChip(
                  key: const Key('notes_filter_active'),
                  label: Text('Active (${notesState.activeCount})'),
                  selected: !notesState.showArchived,
                  onSelected: (_) => notifier.setShowArchived(false),
                ),
                ChoiceChip(
                  key: const Key('notes_filter_archived'),
                  label: Text('Archived (${notesState.archivedCount})'),
                  selected: notesState.showArchived,
                  onSelected: (_) => notifier.setShowArchived(true),
                ),
              ],
            ),
            if (projects.isNotEmpty) ...[
              const SizedBox(height: 8),
              SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: Row(
                  children: [
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: ChoiceChip(
                        key: const Key('notes_project_filter_all'),
                        label: const Text('All projects'),
                        selected: notesState.projectId.isEmpty,
                        onSelected: (_) => notifier.setProjectFilter(''),
                      ),
                    ),
                    for (final proj in projects)
                      Padding(
                        padding: const EdgeInsets.only(right: 8),
                        child: ChoiceChip(
                          key: Key('notes_project_filter_${proj.id}'),
                          label: Text(proj.name),
                          selected: notesState.projectId == proj.id,
                          onSelected: (_) => notifier.setProjectFilter(
                            notesState.projectId == proj.id ? '' : proj.id,
                          ),
                        ),
                      ),
                  ],
                ),
              ),
            ],
            const SizedBox(height: 12),
            if (notesState.errorMessage != null)
              _Banner(
                key: const Key('notes_error_banner'),
                color: NoteColorTokens.cardBackground('red', brightness),
                borderColor: NoteColorTokens.cardBorder('red', brightness),
                textColor: NoteColorTokens.textPrimary(brightness),
                message: notesState.errorMessage!,
                actionLabel: 'Retry',
                onAction: () {
                  notifier.clearError();
                  notifier.refreshNotes(federated: true);
                },
              ),
            if (notesState.isOffline)
              _Banner(
                key: const Key('notes_offline_banner'),
                color: NoteColorTokens.cardBackground('yellow', brightness),
                borderColor: NoteColorTokens.cardBorder('yellow', brightness),
                textColor: NoteColorTokens.textPrimary(brightness),
                message: 'Daemon offline — showing cached notes.',
                actionLabel: 'Retry',
                onAction: () => notifier.refreshNotes(federated: true),
              ),
            Container(
              decoration: BoxDecoration(
                color: AppColors.surface,
                borderRadius: BorderRadius.circular(12),
                border: Border.all(color: AppColors.outlineSubtle),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: InkWell(
                      key: const Key('notes_quick_capture_text'),
                      onTap: notesState.isOffline
                          ? null
                          : () => _openEditor(defaultKind: 'text'),
                      borderRadius: BorderRadius.circular(12),
                      child: const Padding(
                        padding: EdgeInsets.symmetric(
                          horizontal: 14,
                          vertical: 14,
                        ),
                        child: Text(
                          'Take a note...',
                          style: TextStyle(
                            color: AppColors.textSecondary,
                            fontSize: 14.5,
                          ),
                        ),
                      ),
                    ),
                  ),
                  IconButton(
                    key: const Key('notes_quick_capture_list'),
                    icon: const Icon(
                      Icons.check_box_outlined,
                      color: AppColors.textSecondary,
                    ),
                    tooltip: 'New checklist',
                    onPressed: notesState.isOffline
                        ? null
                        : () => _openEditor(defaultKind: 'checklist'),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 16),
            if (notesState.isLoading)
              _buildSkeletons()
            else if (visible.isEmpty)
              _buildEmptyState(notesState, notifier)
            else ...[
              if (pinned.isNotEmpty) ...[
                const Padding(
                  padding: EdgeInsets.only(bottom: 8),
                  child: Text(
                    'PINNED',
                    style: TextStyle(
                      color: AppColors.textMuted,
                      fontSize: 11,
                      fontWeight: FontWeight.w700,
                      letterSpacing: 1.0,
                    ),
                  ),
                ),
                _buildTwoColumnGrid(
                  pinned,
                  notesState.isOffline,
                  notifier,
                  workspaces,
                ),
                if (others.isNotEmpty) const SizedBox(height: 16),
              ],
              if (others.isNotEmpty) ...[
                if (pinned.isNotEmpty)
                  const Padding(
                    padding: EdgeInsets.only(bottom: 8),
                    child: Text(
                      'OTHERS',
                      style: TextStyle(
                        color: AppColors.textMuted,
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        letterSpacing: 1.0,
                      ),
                    ),
                  ),
                _buildTwoColumnGrid(
                  others,
                  notesState.isOffline,
                  notifier,
                  workspaces,
                ),
              ],
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildTwoColumnGrid(
    List<Note> list,
    bool disabled,
    NotesNotifier notifier,
    List<Workspace> workspaces,
  ) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final cols = constraints.maxWidth >= 600 ? 3 : 2;
        final columns = List.generate(cols, (_) => <Widget>[]);
        for (var i = 0; i < list.length; i++) {
          final note = list[i];
          columns[i % cols].add(
            Padding(
              padding: const EdgeInsets.only(bottom: 10),
              child: NoteCard(
                note: note,
                projectName: _resolveProjectName(workspaces, note.projectId),
                disabled: disabled,
                onTap: () => _openEditor(existing: note),
                onTogglePin: () =>
                    notifier.saveNote(note.copyWith(pinned: !note.pinned)),
                onToggleItem: (itemId) =>
                    notifier.toggleChecklistItem(note, itemId),
              ),
            ),
          );
        }
        return Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (var c = 0; c < cols; c++) ...[
              if (c > 0) const SizedBox(width: 10),
              Expanded(child: Column(children: columns[c])),
            ],
          ],
        );
      },
    );
  }

  Widget _buildSkeletons() {
    return Column(
      children: List.generate(
        4,
        (_) => Container(
          height: 96,
          margin: const EdgeInsets.only(bottom: 10),
          decoration: BoxDecoration(
            color: AppColors.surface,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: AppColors.outlineSubtle),
          ),
        ),
      ),
    );
  }

  Widget _buildEmptyState(NotesState state, NotesNotifier notifier) {
    final hasQuery = state.searchQuery.trim().isNotEmpty;
    final title = hasQuery
        ? 'No notes match "${state.searchQuery.trim()}"'
        : (state.showArchived ? 'No archived notes' : 'No notes yet');
    final actionLabel = hasQuery
        ? 'Clear search'
        : (state.showArchived ? 'Back to Active' : 'Take a note');

    return Container(
      padding: const EdgeInsets.symmetric(vertical: 40, horizontal: 20),
      decoration: BoxDecoration(
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: AppColors.outlineSubtle),
      ),
      child: Column(
        children: [
          Text(
            title,
            style: const TextStyle(
              color: AppColors.textPrimary,
              fontSize: 16,
              fontWeight: FontWeight.w600,
            ),
          ),
          const SizedBox(height: 12),
          FilledButton(
            onPressed: () {
              if (hasQuery) {
                _searchController.clear();
                notifier.setSearchQuery('');
              } else if (state.showArchived) {
                notifier.setShowArchived(false);
              } else if (!state.isOffline) {
                _openEditor(defaultKind: 'text');
              }
            },
            child: Text(actionLabel),
          ),
        ],
      ),
    );
  }
}

class _Banner extends StatelessWidget {
  final Color color;
  final Color borderColor;
  final Color textColor;
  final String message;
  final String actionLabel;
  final VoidCallback onAction;

  const _Banner({
    super.key,
    required this.color,
    required this.borderColor,
    required this.textColor,
    required this.message,
    required this.actionLabel,
    required this.onAction,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(bottom: 12),
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
      decoration: BoxDecoration(
        color: color,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: borderColor),
      ),
      child: Row(
        children: [
          Expanded(
            child: Text(
              message,
              style: TextStyle(color: textColor, fontSize: 13),
            ),
          ),
          TextButton(onPressed: onAction, child: Text(actionLabel)),
        ],
      ),
    );
  }
}
