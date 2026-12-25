import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';
import '../models/host.dart';
import '../models/workspace.dart';
import '../network/api_client.dart';
import 'fleet_providers.dart';

const String activeWorkspaceStorageKey = 'ackbar.active_workspace_id';

class ActiveWorkspaceIdNotifier extends StateNotifier<String?> {
  late final Future<void> _loadFuture;
  bool _explicitlySet = false;

  ActiveWorkspaceIdNotifier() : super(null) {
    _loadFuture = _load();
  }

  Future<void> ensureLoaded() => _loadFuture;

  Future<void> _load() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final stored = prefs.getString(activeWorkspaceStorageKey)?.trim();
      if (!_explicitlySet && stored != null && stored.isNotEmpty && mounted) {
        state = stored;
      }
    } catch (_) {}
  }

  Future<void> setActiveWorkspaceId(String? id) async {
    _explicitlySet = true;
    final clean = (id ?? '').trim();
    state = clean.isEmpty ? null : clean;
    try {
      final prefs = await SharedPreferences.getInstance();
      if (clean.isEmpty) {
        await prefs.remove(activeWorkspaceStorageKey);
      } else {
        await prefs.setString(activeWorkspaceStorageKey, clean);
      }
    } catch (_) {}
  }
}

final activeWorkspaceIdProvider =
    StateNotifierProvider<ActiveWorkspaceIdNotifier, String?>((ref) {
  return ActiveWorkspaceIdNotifier();
});

class WorkspacesNotifier extends StateNotifier<List<Workspace>> {
  final ApiClient _api;
  final Ref _ref;
  ProviderSubscription<List<HostRecord>>? _hostsSub;
  StreamSubscription<void>? _sseWorkspacesSub;
  int _refreshEpoch = 0;

  WorkspacesNotifier(this._api, this._ref) : super(const []) {
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (next.isEmpty) {
        _refreshEpoch++;
        if (mounted) state = const [];
      } else if (didHostsConnectionChange(prev, next)) {
        refreshWorkspaces();
      }
    });
    _sseWorkspacesSub =
        _ref.read(sseClientProvider).workspacesUpdatedStream.listen((_) {
      if (mounted) refreshWorkspaces();
    });
    if (_ref.read(hostsListProvider).isNotEmpty) {
      Future.microtask(() {
        if (mounted) refreshWorkspaces();
      });
    }
  }

  @override
  void dispose() {
    _refreshEpoch++;
    _hostsSub?.close();
    _sseWorkspacesSub?.cancel();
    super.dispose();
  }

  Future<void> refreshWorkspaces() async {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) {
      _refreshEpoch++;
      if (mounted) state = const [];
      return;
    }

    final epoch = ++_refreshEpoch;
    final merged = <String, Workspace>{};
    var anyHostSucceeded = false;
    final loadPrefsFuture =
        _ref.read(activeWorkspaceIdProvider.notifier).ensureLoaded();
    await Future.wait([
      loadPrefsFuture,
      ...hosts.map((host) async {
        if (host.url.isEmpty) return;
        final list = await _api.getWorkspacesOrNull(
          host.url,
          authToken: host.authToken,
        );
        if (list == null) return;
        anyHostSucceeded = true;
        for (final ws in list) {
          if (ws.id.isEmpty) continue;
          final existing = merged[ws.id];
          if (existing == null ||
              (ws.updatedAt != null &&
                  (existing.updatedAt == null ||
                      ws.updatedAt!.isAfter(existing.updatedAt!)))) {
            merged[ws.id] = ws;
          }
        }
      }),
    ]);

    if (!mounted || epoch != _refreshEpoch) return;
    if (!anyHostSucceeded) return;

    final sorted = merged.values.toList()
      ..sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
    state = sorted;

    final preferredId = _ref.read(activeWorkspaceIdProvider);
    final resolved = resolveActiveWorkspace(sorted, preferredId);
    if (resolved != null && resolved.id != preferredId) {
      await _ref
          .read(activeWorkspaceIdProvider.notifier)
          .setActiveWorkspaceId(resolved.id);
    }
  }
}

final workspacesProvider =
    StateNotifierProvider<WorkspacesNotifier, List<Workspace>>((ref) {
  final api = ref.watch(apiClientProvider);
  return WorkspacesNotifier(api, ref);
});

final activeWorkspaceProvider = Provider<Workspace?>((ref) {
  final workspaces = ref.watch(workspacesProvider);
  final preferredId = ref.watch(activeWorkspaceIdProvider);
  return resolveActiveWorkspace(workspaces, preferredId);
});
