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
  Timer? _sseDebounce;
  int _refreshEpoch = 0;
  final Map<String, List<Workspace>> _workspacesByHost = {};
  Future<void>? _inFlightRefresh;
  bool _rerunRequested = false;
  bool _pendingFederated = false;

  String _hostCacheKey(HostRecord host) => '${host.name}|${host.url.trim()}';

  WorkspacesNotifier(this._api, this._ref) : super(const []) {
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (next.isEmpty) {
        _refreshEpoch++;
        _rerunRequested = false;
        _pendingFederated = false;
        _sseDebounce?.cancel();
        _workspacesByHost.clear();
        if (mounted) state = const [];
      } else if (didHostsConnectionChange(prev, next)) {
        _refreshEpoch++;
        refreshWorkspaces();
      }
    });
    _sseWorkspacesSub =
        _ref.read(sseClientProvider).workspacesUpdatedStream.listen((_) {
      _sseDebounce?.cancel();
      _sseDebounce = Timer(const Duration(milliseconds: 200), () {
        if (mounted) refreshWorkspaces(federated: false);
      });
    });
    if (_ref.read(hostsListProvider).isNotEmpty) {
      Future.microtask(() {
        if (mounted) refreshWorkspaces(coalesce: true);
      });
    }
  }

  @override
  void dispose() {
    _refreshEpoch++;
    _rerunRequested = false;
    _pendingFederated = false;
    _sseDebounce?.cancel();
    _hostsSub?.close();
    _sseWorkspacesSub?.cancel();
    super.dispose();
  }

  Future<void> refreshWorkspaces({
    bool federated = true,
    bool coalesce = false,
  }) {
    if (_inFlightRefresh != null) {
      if (!coalesce) {
        _rerunRequested = true;
        _pendingFederated = _pendingFederated || federated;
      }
      return _inFlightRefresh!;
    }
    final future = _runRefreshLoop(initialFederated: federated);
    _inFlightRefresh = future;
    return future.whenComplete(() {
      if (identical(_inFlightRefresh, future)) {
        _inFlightRefresh = null;
      }
    });
  }

  Future<void> _runRefreshLoop({required bool initialFederated}) async {
    var nextFederated = initialFederated;
    do {
      _rerunRequested = false;
      _pendingFederated = false;
      await _doRefreshWorkspaces(federated: nextFederated);
      nextFederated = _pendingFederated;
    } while (_rerunRequested && mounted);
  }

  Future<void> _doRefreshWorkspaces({required bool federated}) async {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) {
      _refreshEpoch++;
      _workspacesByHost.clear();
      if (mounted) state = const [];
      return;
    }

    final epoch = ++_refreshEpoch;
    final activeKeys = hosts.map(_hostCacheKey).toSet();
    _workspacesByHost.removeWhere((k, _) => !activeKeys.contains(k));

    var anyHostSucceeded = false;
    var allHostsSucceeded = true;
    final fetched = <String, List<Workspace>>{};
    final loadPrefsFuture =
        _ref.read(activeWorkspaceIdProvider.notifier).ensureLoaded();
    await Future.wait([
      loadPrefsFuture,
      ...hosts.map((host) async {
        if (!host.online || host.url.isEmpty) {
          allHostsSucceeded = false;
          return;
        }
        final list = await _api.getWorkspacesOrNull(
          host.url,
          authToken: host.authToken,
          federated: federated,
        );
        if (list == null) {
          allHostsSucceeded = false;
          return;
        }
        anyHostSucceeded = true;
        fetched[_hostCacheKey(host)] = list;
      }),
    ]);

    if (!mounted || epoch != _refreshEpoch) return;
    if (!anyHostSucceeded) return;

    for (final entry in fetched.entries) {
      _workspacesByHost[entry.key] = entry.value;
    }

    final merged = <String, Workspace>{};
    for (final hostList in _workspacesByHost.values) {
      for (final ws in hostList) {
        if (ws.id.isEmpty) continue;
        final existing = merged[ws.id];
        if (existing == null ||
            (ws.updatedAt != null &&
                (existing.updatedAt == null ||
                    ws.updatedAt!.isAfter(existing.updatedAt!)))) {
          merged[ws.id] = ws;
        }
      }
    }

    final sorted = merged.values.toList()
      ..sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
    state = sorted;

    final preferredId = _ref.read(activeWorkspaceIdProvider);
    final resolved = resolveActiveWorkspace(sorted, preferredId);
    if (resolved != null &&
        resolved.id != preferredId &&
        !_rerunRequested &&
        (allHostsSucceeded || preferredId == null || preferredId.isEmpty)) {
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
