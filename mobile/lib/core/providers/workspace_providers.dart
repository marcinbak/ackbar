import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';
import '../models/workspace.dart';
import '../network/api_client.dart';
import 'fleet_providers.dart';

const String activeWorkspaceStorageKey = 'ackbar.active_workspace_id';

class ActiveWorkspaceIdNotifier extends StateNotifier<String?> {
  ActiveWorkspaceIdNotifier() : super(null) {
    _load();
  }

  Future<void> _load() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final stored = prefs.getString(activeWorkspaceStorageKey)?.trim();
      if (stored != null && stored.isNotEmpty && mounted) {
        state = stored;
      }
    } catch (_) {}
  }

  Future<void> setActiveWorkspaceId(String? id) async {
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

  WorkspacesNotifier(this._api, this._ref) : super(const []);

  Future<void> refreshWorkspaces() async {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) return;

    final merged = <String, Workspace>{};
    await Future.wait(hosts.map((host) async {
      if (host.url.isEmpty) return;
      final list =
          await _api.getWorkspaces(host.url, authToken: host.authToken);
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
    }));

    final sorted = merged.values.toList()
      ..sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
    if (!mounted) return;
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
