import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/host.dart';
import '../models/note.dart';
import '../models/workspace.dart';
import '../network/api_client.dart';
import 'fleet_providers.dart';
import 'workspace_providers.dart';

class NotesState {
  final List<Note> notes;
  final bool isLoading;
  final bool isOffline;
  final String? errorMessage;
  final bool showArchived;
  final String searchQuery;
  final String? activeWorkspaceId;
  final String projectId;

  const NotesState({
    this.notes = const [],
    this.isLoading = false,
    this.isOffline = false,
    this.errorMessage,
    this.showArchived = false,
    this.searchQuery = '',
    this.activeWorkspaceId,
    this.projectId = '',
  });

  bool _matchesWorkspace(Note n) {
    final wsId = activeWorkspaceId;
    if (wsId == null || wsId.isEmpty) return true;
    return n.workspaceId == wsId;
  }

  bool _matchesProject(Note n) {
    if (projectId.isEmpty) return true;
    return n.projectId == projectId;
  }

  List<Note> get visibleNotes {
    final q = searchQuery.trim().toLowerCase();
    final filtered = notes.where((n) {
      if (n.deletedAt != null) return false;
      if (!_matchesWorkspace(n)) return false;
      if (!_matchesProject(n)) return false;
      if (n.archived != showArchived) return false;
      if (q.isEmpty) return true;
      if (n.title.toLowerCase().contains(q)) return true;
      if (n.body.toLowerCase().contains(q)) return true;
      return n.items.any((i) => i.text.toLowerCase().contains(q));
    }).toList();

    filtered.sort((a, b) {
      if (a.pinned != b.pinned) return a.pinned ? -1 : 1;
      return b.updatedAt.compareTo(a.updatedAt);
    });
    return filtered;
  }

  int get activeCount => notes
      .where(
        (n) =>
            n.deletedAt == null &&
            _matchesWorkspace(n) &&
            _matchesProject(n) &&
            !n.archived,
      )
      .length;

  int get archivedCount => notes
      .where(
        (n) =>
            n.deletedAt == null &&
            _matchesWorkspace(n) &&
            _matchesProject(n) &&
            n.archived,
      )
      .length;

  NotesState copyWith({
    List<Note>? notes,
    bool? isLoading,
    bool? isOffline,
    String? errorMessage,
    bool clearError = false,
    bool? showArchived,
    String? searchQuery,
    String? activeWorkspaceId,
    bool clearWorkspaceId = false,
    String? projectId,
  }) {
    return NotesState(
      notes: notes ?? this.notes,
      isLoading: isLoading ?? this.isLoading,
      isOffline: isOffline ?? this.isOffline,
      errorMessage: clearError ? null : (errorMessage ?? this.errorMessage),
      showArchived: showArchived ?? this.showArchived,
      searchQuery: searchQuery ?? this.searchQuery,
      activeWorkspaceId: clearWorkspaceId
          ? null
          : (activeWorkspaceId ?? this.activeWorkspaceId),
      projectId: projectId ?? this.projectId,
    );
  }
}

class NotesNotifier extends StateNotifier<NotesState> {
  final ApiClient _apiClient;
  final Ref _ref;
  ProviderSubscription<List<HostRecord>>? _hostsSub;
  ProviderSubscription<Workspace?>? _workspaceSub;
  StreamSubscription<void>? _sseNotesSub;
  Timer? _sseDebounce;

  NotesNotifier(this._apiClient, this._ref)
      : super(
          NotesState(activeWorkspaceId: _ref.read(activeWorkspaceProvider)?.id),
        ) {
    refreshNotes();
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (didHostsConnectionChange(prev, next)) {
        refreshNotes();
      }
    });
    _workspaceSub = _ref.listen<Workspace?>(activeWorkspaceProvider, (
      prev,
      next,
    ) {
      final nextId = next?.id;
      if (nextId == null || nextId.isEmpty) {
        state = state.copyWith(clearWorkspaceId: true, projectId: '');
      } else {
        final wsChanged =
            prev?.id != nextId || state.activeWorkspaceId != nextId;
        final projectMissing = state.projectId.isNotEmpty &&
            !next!.projects.any((p) => p.id == state.projectId);
        state = state.copyWith(
          activeWorkspaceId: nextId,
          projectId: (wsChanged || projectMissing) ? '' : state.projectId,
        );
      }
    });
    _sseNotesSub = _ref.read(sseClientProvider).onNotesChanged.listen((_) {
      _sseDebounce?.cancel();
      _sseDebounce = Timer(const Duration(milliseconds: 200), () {
        if (mounted) refreshNotes(federated: false);
      });
    });
  }

  @override
  void dispose() {
    _sseDebounce?.cancel();
    _sseNotesSub?.cancel();
    _hostsSub?.close();
    _workspaceSub?.close();
    super.dispose();
  }

  HostRecord? _primaryHost() {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) return null;
    for (final h in hosts) {
      if (h.online) return h;
    }
    return hosts.first;
  }

  Future<void> refreshNotes({bool federated = true}) async {
    final host = _primaryHost();
    if (host == null) {
      state = state.copyWith(isLoading: false, isOffline: true);
      return;
    }

    if (state.notes.isEmpty) {
      state = state.copyWith(isLoading: true, clearError: true);
    }

    final result = await _apiClient.getNotes(
      host.url,
      includeArchived: true,
      federated: federated,
      authToken: host.authToken,
    );
    if (!mounted) return;
    if (result == null) {
      state = state.copyWith(isLoading: false, isOffline: true);
      return;
    }
    state = state.copyWith(
      notes: result,
      isLoading: false,
      isOffline: false,
      clearError: true,
    );
  }

  Future<bool> saveNote(Note note) async {
    final host = _primaryHost();
    if (host == null) {
      state = state.copyWith(
        isOffline: true,
        errorMessage: 'No Ackbar host connected.',
      );
      return false;
    }

    final effectiveWorkspaceId = note.workspaceId.isNotEmpty
        ? note.workspaceId
        : (state.activeWorkspaceId ?? '');
    final optimistic = note.copyWith(
      workspaceId: effectiveWorkspaceId,
      updatedAt: DateTime.now().toUtc(),
    );
    _upsertLocal(optimistic);

    final saved = await _apiClient.saveNote(
      host.url,
      optimistic,
      authToken: host.authToken,
    );
    if (!mounted) return false;
    if (saved == null) {
      state = state.copyWith(
        errorMessage: 'Failed to save note. Your changes are kept locally.',
      );
      return false;
    }
    _upsertLocal(saved);
    state = state.copyWith(isOffline: false, clearError: true);
    return true;
  }

  Future<bool> deleteNote(String id) async {
    final host = _primaryHost();
    if (host == null) {
      state = state.copyWith(isOffline: true);
      return false;
    }
    final ok = await _apiClient.deleteNote(
      host.url,
      id,
      authToken: host.authToken,
    );
    if (!mounted) return false;
    if (!ok) {
      state = state.copyWith(errorMessage: 'Failed to delete note.');
      return false;
    }
    state = state.copyWith(
      notes: state.notes.where((n) => n.id != id).toList(),
      clearError: true,
    );
    return true;
  }

  Future<void> toggleChecklistItem(Note note, String itemId) async {
    final nextItems = note.items
        .map((i) => i.id == itemId ? i.copyWith(checked: !i.checked) : i)
        .toList();
    await saveNote(note.copyWith(items: nextItems));
  }

  void setShowArchived(bool archived) {
    state = state.copyWith(showArchived: archived);
  }

  void setSearchQuery(String query) {
    state = state.copyWith(searchQuery: query);
  }

  void setProjectFilter(String projectId) {
    state = state.copyWith(projectId: projectId.trim());
  }

  void clearError() {
    state = state.copyWith(clearError: true);
  }

  void _upsertLocal(Note note) {
    final list = List<Note>.from(state.notes);
    final idx = list.indexWhere((n) => n.id == note.id);
    if (idx >= 0) {
      list[idx] = note;
    } else {
      list.insert(0, note);
    }
    state = state.copyWith(notes: list);
  }
}

final notesProvider = StateNotifierProvider<NotesNotifier, NotesState>((ref) {
  final api = ref.watch(apiClientProvider);
  return NotesNotifier(api, ref);
});
