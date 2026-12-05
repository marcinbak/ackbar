import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/host.dart';
import '../models/note.dart';
import '../network/api_client.dart';
import 'fleet_providers.dart';

class NotesState {
  final List<Note> notes;
  final bool isLoading;
  final bool isOffline;
  final String? errorMessage;
  final bool showArchived;
  final String searchQuery;

  const NotesState({
    this.notes = const [],
    this.isLoading = false,
    this.isOffline = false,
    this.errorMessage,
    this.showArchived = false,
    this.searchQuery = '',
  });

  List<Note> get visibleNotes {
    final q = searchQuery.trim().toLowerCase();
    final filtered = notes.where((n) {
      if (n.deletedAt != null) return false;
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

  int get activeCount =>
      notes.where((n) => n.deletedAt == null && !n.archived).length;

  int get archivedCount =>
      notes.where((n) => n.deletedAt == null && n.archived).length;

  NotesState copyWith({
    List<Note>? notes,
    bool? isLoading,
    bool? isOffline,
    String? errorMessage,
    bool clearError = false,
    bool? showArchived,
    String? searchQuery,
  }) {
    return NotesState(
      notes: notes ?? this.notes,
      isLoading: isLoading ?? this.isLoading,
      isOffline: isOffline ?? this.isOffline,
      errorMessage: clearError ? null : (errorMessage ?? this.errorMessage),
      showArchived: showArchived ?? this.showArchived,
      searchQuery: searchQuery ?? this.searchQuery,
    );
  }
}

class NotesNotifier extends StateNotifier<NotesState> {
  final ApiClient _apiClient;
  final Ref _ref;
  ProviderSubscription<List<HostRecord>>? _hostsSub;
  StreamSubscription<void>? _sseNotesSub;
  Timer? _sseDebounce;

  NotesNotifier(this._apiClient, this._ref) : super(const NotesState()) {
    refreshNotes();
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (didHostsConnectionChange(prev, next)) {
        refreshNotes();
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
      state = state.copyWith(
        isLoading: false,
        isOffline: true,
      );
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

    final optimistic = note.copyWith(updatedAt: DateTime.now().toUtc());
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
