import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../models/host.dart';
import '../models/plan.dart';
import '../models/session.dart';
import '../models/tree_node.dart';
import '../models/work_task.dart';
import '../models/workspace.dart';
import 'workspace_providers.dart';
import '../network/api_client.dart';
import '../network/sse_client.dart';
import '../services/audio_companion_service.dart';
import '../utils/node_path_resolver.dart';
import 'fleet_tree_collapse_provider.dart';

export 'fleet_tree_collapse_provider.dart';

// --- View Modes ---

enum FleetViewMode { all, supervisors }

final fleetViewModeProvider = StateProvider<FleetViewMode>(
  (ref) => FleetViewMode.all,
);

/// Checks if a session host matches a configured host that is currently offline
bool isSessionHostOffline(Session session, List<HostRecord> hosts) {
  if (hosts.isEmpty) return false;
  final sHost = session.host.toLowerCase();
  for (final h in hosts) {
    if (h.name.toLowerCase() == sHost || h.url.toLowerCase().contains(sHost)) {
      return !h.online;
    }
  }
  return false;
}

/// Checks if host connection parameters (name, url, authToken, online) changed.
/// Ignores volatile telemetry (latency, uptime, sessionsCount) to prevent reference-equality churn.
bool didHostsConnectionChange(
  List<HostRecord>? previous,
  List<HostRecord> next,
) {
  if (previous == null) return true;
  if (previous.length != next.length) return true;
  for (var i = 0; i < previous.length; i++) {
    final a = previous[i];
    final b = next[i];
    if (a.name != b.name ||
        a.url != b.url ||
        a.authToken != b.authToken ||
        a.online != b.online) {
      return true;
    }
  }
  return false;
}

// --- Client Providers ---

final apiClientProvider = Provider<ApiClient>((ref) {
  final client = ApiClient();
  ref.onDispose(() => client.dispose());
  return client;
});

final sseClientProvider = Provider<SSEClient>((ref) {
  final sse = SSEClient();
  ref.onDispose(() => sse.dispose());
  return sse;
});

// --- Navigation & Filter State Providers ---

final mainTabNavIndexProvider = StateProvider<int>((ref) => 0);
final fleetSearchQueryProvider = StateProvider<String>((ref) => '');
final fleetFilterIndexProvider = StateProvider<int>((ref) => 0);
final attentionFilterIndexProvider = StateProvider<int>((ref) => 0);
final plansFilterIndexProvider = StateProvider<int>((ref) => 0);

// --- Decision Audit Entry for History Sub-View ---

class DecisionAuditEntry {
  final String id;
  final String sessionId;
  final String sessionTitle;
  final String agent;
  final String host;
  final String
      actionType; // 'allowed' | 'denied' | 'answered' | 'approved_plan'
  final String summary;
  final DateTime timestamp;

  const DecisionAuditEntry({
    required this.id,
    required this.sessionId,
    required this.sessionTitle,
    required this.agent,
    required this.host,
    required this.actionType,
    required this.summary,
    required this.timestamp,
  });
}

class DecisionAuditNotifier extends StateNotifier<List<DecisionAuditEntry>> {
  DecisionAuditNotifier() : super(const []);

  void recordDecision({
    required String sessionId,
    required String sessionTitle,
    required String agent,
    required String host,
    required String actionType,
    required String summary,
  }) {
    final entry = DecisionAuditEntry(
      id: 'dec-${DateTime.now().millisecondsSinceEpoch}',
      sessionId: sessionId,
      sessionTitle: sessionTitle,
      agent: agent,
      host: host,
      actionType: actionType,
      summary: summary,
      timestamp: DateTime.now(),
    );
    state = [entry, ...state];
  }
}

final decisionAuditProvider =
    StateNotifierProvider<DecisionAuditNotifier, List<DecisionAuditEntry>>((
  ref,
) {
  return DecisionAuditNotifier();
});

// --- Hosts Provider ---

class HostsNotifier extends StateNotifier<List<HostRecord>> {
  final ApiClient _apiClient;
  static const String _kHostsKey = 'ackbar_persisted_hosts';

  HostsNotifier(this._apiClient) : super(const []) {
    _loadPersistedHosts();
  }

  Future<void> _loadPersistedHosts() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final jsonStr = prefs.getString(_kHostsKey);
      if (jsonStr != null && jsonStr.isNotEmpty) {
        final List<dynamic> list = jsonDecode(jsonStr);
        final loaded = list
            .map((item) => HostRecord.fromJson(item as Map<String, dynamic>))
            .toList();
        if (mounted && loaded.isNotEmpty) {
          state = loaded;
          refreshHosts();
        }
      }
    } catch (_) {}
  }

  Future<void>? _inFlightRefresh;

  Future<void> _savePersistedHosts() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final list = state.map((h) => h.toJson()).toList();
      await prefs.setString(_kHostsKey, jsonEncode(list));
    } catch (_) {}
  }

  Future<void> refreshHosts() {
    final active = _inFlightRefresh;
    if (active != null) return active;
    final future = _doRefreshHosts();
    _inFlightRefresh = future;
    return future.whenComplete(() {
      _inFlightRefresh = null;
    });
  }

  Future<void> _doRefreshHosts() async {
    final updated = <HostRecord>[];
    for (final h in state) {
      final health = await _apiClient.checkHostHealth(
        h.url,
        authToken: h.authToken,
      );
      if (!mounted) return;
      if (health != null) {
        final sessions = await _apiClient.getSessionsOrNull(
          h.url,
          authToken: h.authToken,
          hostName: h.name,
          includeArchived: false,
          includeDone: false,
        );
        if (!mounted) return;
        updated.add(
          h.copyWith(
            online: true,
            latencyMs: health['latency_ms'] as int? ?? 1,
            version: health['version'] as String? ?? '',
            uptime: health['uptime'] as String? ?? 'Active',
            sessionsCount: sessions != null
                ? sessions
                    .where((s) => !s.archived && !s.deleted && !s.isDone)
                    .length
                : h.sessionsCount,
          ),
        );
      } else {
        updated.add(h.copyWith(online: false));
      }
    }
    if (mounted) {
      final result = <HostRecord>[];
      for (final h in state) {
        final refreshed = updated
            .where((u) => u.name == h.name && u.url == h.url)
            .firstOrNull;
        result.add(refreshed ?? h);
      }
      state = result;
    }
  }

  void setHosts(List<HostRecord> hosts) {
    state = hosts;
  }

  void addHost(HostRecord host) {
    state = [...state, host];
    _savePersistedHosts();
    refreshHosts();
  }

  void updateHost(HostRecord updatedHost) {
    state = state
        .map(
          (h) => h.name == updatedHost.name || h.url == updatedHost.url
              ? updatedHost
              : h,
        )
        .toList();
    _savePersistedHosts();
    refreshHosts();
  }

  void removeHost(String name) {
    state = state.where((h) => h.name != name && h.url != name).toList();
    _savePersistedHosts();
  }
}

final hostsListProvider =
    StateNotifierProvider<HostsNotifier, List<HostRecord>>((ref) {
  final api = ref.watch(apiClientProvider);
  return HostsNotifier(api);
});

// --- Plans Provider ---

class PlansNotifier extends StateNotifier<List<PlanDocument>> {
  PlansNotifier() : super(const []);

  void setPlans(List<PlanDocument> plans) {
    state = plans;
  }

  void quickApprovePlan(String planId) {
    state = state.map((plan) {
      if (plan.id == planId) {
        return plan.copyWith(
          status: PlanStatus.approved,
          userReviewCallout: '',
          progressPct: 0.50,
          currentStep: 'Plan approved by user. Beginning execution...',
        );
      }
      return plan;
    }).toList();
  }
}

final plansListProvider =
    StateNotifierProvider<PlansNotifier, List<PlanDocument>>((ref) {
  return PlansNotifier();
});

// --- Fleet Sessions Provider with Pure Live State ---

String _normalizeHostUrlBase(String raw) {
  var s = raw.trim().toLowerCase();
  while (s.endsWith('/')) {
    s = s.substring(0, s.length - 1);
  }
  return s;
}

String? _extractHostOnly(HostRecord host) {
  final rawHostUrl = host.url.trim();
  if (rawHostUrl.isEmpty) return null;
  final hostUri = Uri.tryParse(
    rawHostUrl.contains('://') ? rawHostUrl : 'http://$rawHostUrl',
  );
  if (hostUri == null || hostUri.host.isEmpty) return null;
  return hostUri.host.toLowerCase();
}

bool _isBareHostUnique(String rawSessionHost, List<HostRecord> hosts) {
  final sh = _normalizeHostUrlBase(rawSessionHost);
  if (sh.isEmpty || sh.contains(':')) return false;
  var count = 0;
  for (final h in hosts) {
    if (_extractHostOnly(h) == sh) {
      count++;
      if (count > 1) return false;
    }
  }
  return count == 1;
}

bool _sessionHostMatchesRecord(
  String rawSessionHost,
  HostRecord host, {
  bool allowBareHost = true,
}) {
  final sh = _normalizeHostUrlBase(rawSessionHost);
  if (sh.isEmpty) return false;
  final hn = host.name.trim().toLowerCase();
  if (sh == hn) return true;
  if (sh == 'local' && host.isLocal) return true;
  final hu = _normalizeHostUrlBase(host.url);
  if (hu.isNotEmpty && sh == hu) return true;
  final rawHostUrl = host.url.trim();
  if (rawHostUrl.isEmpty) return false;
  final hostUri = Uri.tryParse(
    rawHostUrl.contains('://') ? rawHostUrl : 'http://$rawHostUrl',
  );
  if (hostUri != null && hostUri.host.isNotEmpty) {
    final hostOnly = hostUri.host.toLowerCase();
    final authority = hostUri.hasPort ? '$hostOnly:${hostUri.port}' : hostOnly;
    if (sh == authority) return true;
    if (allowBareHost && !sh.contains(':') && sh == hostOnly) return true;
  }
  return false;
}

/// Checks if a session belongs to the given host record without substring or multi-port collisions.
bool sessionBelongsToHost(
  Session s,
  HostRecord host,
  int totalHosts, {
  List<HostRecord>? allHosts,
}) {
  if (s.host.trim().isEmpty) return totalHosts == 1;
  final allowBare =
      allHosts == null ? true : _isBareHostUnique(s.host, allHosts);
  return _sessionHostMatchesRecord(s.host, host, allowBareHost: allowBare);
}

class FleetSessionsNotifier extends StateNotifier<List<Session>> {
  static const Duration _recentlyDeletedTtl = Duration(seconds: 30);

  final ApiClient _apiClient;
  final Ref _ref;
  StreamSubscription<Session>? _sseSub;
  ProviderSubscription<List<HostRecord>>? _hostsSub;
  ProviderSubscription<bool>? _showDoneSub;
  Future<void>? _inFlightRefresh;
  int _refreshEpoch = 0;
  int _syncEpoch = 0;
  final Map<String, DateTime> _recentlyDeleted = {};

  FleetSessionsNotifier(this._apiClient, this._ref) : super(const []) {
    _initLiveSync();
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (
      previous,
      next,
    ) {
      if (didHostsConnectionChange(previous, next)) {
        _syncWithHosts(next);
      }
    });
    _showDoneSub = _ref.listen<bool>(fleetShowDoneProvider, (previous, next) {
      if (previous != next) {
        if (!next) {
          state = state
              .where((s) => !s.archived && !s.deleted && !s.isDone)
              .toList();
        }
        _syncWithHosts(_ref.read(hostsListProvider));
      }
    });
  }

  @override
  void dispose() {
    _syncEpoch++;
    _sseSub?.cancel();
    _hostsSub?.close();
    _showDoneSub?.close();
    super.dispose();
  }

  void setSessions(List<Session> sessions) {
    state = sessions;
  }

  void _initLiveSync() {
    final hosts = _ref.read(hostsListProvider);
    _syncWithHosts(hosts);
  }

  void _syncWithHosts(List<HostRecord> hosts) async {
    _syncEpoch++;
    _refreshEpoch++;
    _inFlightRefresh = null;
    _sseSub?.cancel();
    if (hosts.isNotEmpty) {
      final sse = _ref.read(sseClientProvider);
      final showDone = _ref.read(fleetShowDoneProvider);
      _sseSub = sse.subscribeMultipleHosts(
        hosts,
        includeArchived: false,
        includeDone: showDone,
        onHostReconnected: (_) {
          if (!mounted) return;
          refreshSessions();
          _ref.read(fleetNodesProvider.notifier).refreshNodes();
          _ref.read(workspacesProvider.notifier).refreshWorkspaces();
        },
      ).listen((liveSess) {
        if (mounted) {
          _upsertSession(liveSess);
        }
      });
    }

    await refreshSessions();
  }

  void _pruneRecentlyDeleted([DateTime? now]) {
    final cutoff = now ?? DateTime.now();
    _recentlyDeleted.removeWhere((_, expiresAt) => !expiresAt.isAfter(cutoff));
  }

  String _nativeDeleteKey(Session s) {
    if (s.nativeId.isEmpty) return '';
    return 'native:${s.host.trim().toLowerCase()}|${s.agent.trim().toLowerCase()}|${s.nativeId}';
  }

  void _recordRecentlyDeleted(Session s) {
    final now = DateTime.now();
    _pruneRecentlyDeleted(now);
    final expiresAt = now.add(_recentlyDeletedTtl);
    if (s.id.isNotEmpty) _recentlyDeleted['id:${s.id}'] = expiresAt;
    if (s.oldId.isNotEmpty) _recentlyDeleted['id:${s.oldId}'] = expiresAt;
    final nativeKey = _nativeDeleteKey(s);
    if (nativeKey.isNotEmpty) _recentlyDeleted[nativeKey] = expiresAt;
  }

  void _clearRecentlyDeleted(Session s) {
    if (s.id.isNotEmpty) _recentlyDeleted.remove('id:${s.id}');
    if (s.oldId.isNotEmpty) _recentlyDeleted.remove('id:${s.oldId}');
    final nativeKey = _nativeDeleteKey(s);
    if (nativeKey.isNotEmpty) _recentlyDeleted.remove(nativeKey);
  }

  bool _isRecentlyDeleted(Session s) {
    _pruneRecentlyDeleted();
    if (s.id.isNotEmpty && _recentlyDeleted.containsKey('id:${s.id}')) {
      return true;
    }
    if (s.oldId.isNotEmpty && _recentlyDeleted.containsKey('id:${s.oldId}')) {
      return true;
    }
    final nativeKey = _nativeDeleteKey(s);
    if (nativeKey.isNotEmpty && _recentlyDeleted.containsKey(nativeKey)) {
      return true;
    }
    return false;
  }

  bool _sessionBelongsToHost(Session s, HostRecord host, int totalHosts) {
    return sessionBelongsToHost(
      s,
      host,
      totalHosts,
      allHosts: _ref.read(hostsListProvider),
    );
  }

  Future<void> refreshSessions({bool force = false}) {
    final active = _inFlightRefresh;
    if (!force && active != null) return active;
    if (force) {
      _refreshEpoch++;
    }
    final epoch = _refreshEpoch;
    late final Future<void> future;
    future = _doRefreshSessions(epoch).whenComplete(() {
      if (identical(_inFlightRefresh, future)) {
        _inFlightRefresh = null;
      }
    });
    _inFlightRefresh = future;
    return future;
  }

  Future<void> _doRefreshSessions(int epoch) async {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) {
      if (mounted && epoch == _refreshEpoch) state = const [];
      return;
    }

    final showDone = _ref.read(fleetShowDoneProvider);
    final allFetched = <Session>[];
    final seenIds = <String>{};
    for (final host in hosts) {
      final remoteSessions = await _apiClient.getSessionsOrNull(
        host.url,
        authToken: host.authToken,
        hostName: host.name,
        includeArchived: false,
        includeDone: showDone,
      );
      if (!mounted || epoch != _refreshEpoch) return;
      final hostSessions = remoteSessions ??
          state.where((s) => _sessionBelongsToHost(s, host, hosts.length));
      for (final s in hostSessions) {
        if (s.deleted ||
            s.activity == 'Deleted' ||
            s.archived ||
            (!showDone && s.isDone) ||
            _isRecentlyDeleted(s)) {
          continue;
        }
        if (seenIds.add(s.id)) {
          allFetched.add(s);
        }
      }
    }

    if (mounted && epoch == _refreshEpoch) {
      _pruneRecentlyDeleted();
      state = allFetched;
    }
  }

  Session? _findSession(String targetId) {
    if (targetId.isEmpty) return null;
    for (final s in state) {
      if (s.id == targetId ||
          (s.nativeId.isNotEmpty && s.nativeId == targetId)) {
        return s;
      }
    }
    return null;
  }

  void _upsertSession(Session s) {
    final showDone = _ref.read(fleetShowDoneProvider);
    bool matchesSession(Session item) =>
        item.id == s.id ||
        (s.nativeId.isNotEmpty &&
            item.nativeId == s.nativeId &&
            item.host.toLowerCase() == s.host.toLowerCase()) ||
        (s.oldId.isNotEmpty && item.id == s.oldId);

    if (s.deleted ||
        s.activity == 'Deleted' ||
        s.archived ||
        (!showDone && s.isDone)) {
      if (s.deleted || s.activity == 'Deleted') {
        _recordRecentlyDeleted(s);
      }
      final next = state.where((item) => !matchesSession(item)).toList();
      if (next.length != state.length) {
        state = next;
      }
      return;
    }

    if (_isRecentlyDeleted(s)) {
      return;
    }

    final index = state.indexWhere(matchesSession);
    if (index != -1) {
      final updated = List<Session>.from(state);
      updated[index] = s;
      state = updated;
    } else {
      state = [s, ...state];
    }
  }

  void upsertSession(Session s) {
    _upsertSession(s);
  }

  @visibleForTesting
  void upsertSessionForTesting(Session s) {
    _upsertSession(s);
  }

  /// Real-time response action to unblock a session
  Future<bool> respondToSession({
    String? sessionId,
    Session? session,
    required String action,
    String value = '',
    String? answerSummary,
    String? requestId,
    bool optimistic = true,
  }) async {
    final res = await respondToSessionWithResult(
      sessionId: sessionId,
      session: session,
      action: action,
      value: value,
      answerSummary: answerSummary,
      requestId: requestId,
      optimistic: optimistic,
    );
    return res.ok;
  }

  /// Real-time response action returning parsed daemon response metadata.
  Future<SessionRespondResult> respondToSessionWithResult({
    String? sessionId,
    Session? session,
    required String action,
    String value = '',
    String? answerSummary,
    String? requestId,
    bool optimistic = true,
  }) async {
    final targetId = sessionId ?? session?.id ?? '';
    final targetSession = session ?? _findSession(targetId);
    if (targetSession == null) return const SessionRespondResult(ok: false);

    final host = _getHostRecord(targetSession.host);
    if (_hasUnmatchedHost(targetSession.host, host)) {
      return const SessionRespondResult(ok: false);
    }
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    final isDismiss = action == 'dismiss';
    final original = targetSession;
    final initialFleet = _findSession(original.id);
    final effectiveRequestId = requestId ?? original.blocked?.requestId;
    final isRateLimit = original.blocked?.kind == BlockKind.rateLimit;
    final requestStartedAt = DateTime.now();
    final DateTime? scheduledResetAt = isRateLimit
        ? ((value.toLowerCase().contains('1h') ||
                value.toLowerCase().contains('1 hour') ||
                original.blocked!.resetAt == null)
            ? DateTime.now().add(const Duration(hours: 1))
            : original.blocked!.resetAt!)
        : null;
    final Session postState = isRateLimit
        ? targetSession.copyWith(
            state: SessionState.blocked,
            blocked: original.blocked!.copyWith(
              options: const [],
              resetAt: scheduledResetAt,
            ),
            activity: value.trim().isNotEmpty
                ? 'Scheduled auto-resume: $value'
                : 'Scheduled auto-resume',
            lastEventAt: requestStartedAt,
          )
        : targetSession.copyWith(
            state: isDismiss ? SessionState.idle : SessionState.working,
            clearBlocked: true,
            activity: isDismiss
                ? 'Dismissed block'
                : (action == 'allow'
                    ? 'Permission allowed: $value'
                    : (action == 'deny'
                        ? 'Permission denied'
                        : (action == 'retry'
                            ? 'Retrying turn'
                            : 'Answer submitted: $value'))),
            lastEventAt: requestStartedAt,
          );
    if (optimistic) {
      _upsertSession(postState);
    }

    SessionRespondResult res = const SessionRespondResult(ok: false);
    try {
      res = await _apiClient.respondToSessionDetailed(
        hostUrl,
        id: targetSession.id,
        action: action,
        value: value,
        requestId: effectiveRequestId,
        authToken: host?.authToken,
      );
    } catch (_) {
      res = const SessionRespondResult(ok: false);
    }

    if (!res.ok) {
      if (optimistic && mounted) {
        final current = _findSession(original.id);
        if (identical(current, postState) ||
            (current != null && current.lastEventAt == postState.lastEventAt)) {
          _upsertSession(original);
        }
      }
      return const SessionRespondResult(ok: false);
    }

    final resumesWorkingOnDismiss =
        isDismiss && (res.mode == 'stdio_control' || res.state == 'working');
    final Session resolvedPostState = resumesWorkingOnDismiss
        ? postState.copyWith(
            state: SessionState.working,
            activity: 'Question dismissed',
          )
        : postState;

    if (mounted) {
      final current = _findSession(original.id);
      if (!optimistic) {
        final supersededBySse = current != null &&
            !identical(current, initialFleet) &&
            (current.state != SessionState.blocked ||
                current.blocked?.requestId != original.blocked?.requestId ||
                current.blocked?.since != original.blocked?.since ||
                current.blocked?.kind != original.blocked?.kind);
        if (!supersededBySse) {
          _upsertSession(resolvedPostState);
        }
      } else if (resumesWorkingOnDismiss &&
          (identical(current, postState) ||
              (current != null &&
                  current.lastEventAt == postState.lastEventAt))) {
        _upsertSession(resolvedPostState);
      }
    }

    // Record in decision audit log only after success
    _ref.read(decisionAuditProvider.notifier).recordDecision(
          sessionId: targetSession.id,
          sessionTitle: targetSession.displayTitle,
          agent: targetSession.agentDisplayName,
          host: targetSession.host,
          actionType: action,
          summary: answerSummary ??
              (isDismiss ? 'Dismissed block' : '$action: $value'),
        );
    return res;
  }

  /// Mark unread session state as read
  Future<void> markSessionRead(String sessionId, String hostName) async {
    final host = _getHostRecord(hostName);
    if (_hasUnmatchedHost(hostName, host)) return;

    final index = state.indexWhere(
      (s) => s.id == sessionId || s.nativeId == sessionId,
    );
    if (index != -1 && state[index].isUnread) {
      final updated = List<Session>.from(state);
      updated[index] = updated[index].copyWith(isUnread: false);
      state = updated;
    }

    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';
    await _apiClient.markSessionRead(
      hostUrl,
      sessionId,
      authToken: host?.authToken,
    );
  }

  bool _hasUnmatchedHost(String hostName, HostRecord? host) {
    return host == null &&
        hostName.trim().isNotEmpty &&
        _ref.read(hostsListProvider).length > 1;
  }

  HostRecord? _getHostRecord(String hostName) {
    final hosts = _ref.read(hostsListProvider);
    final trimmed = hostName.trim();
    if (trimmed.isNotEmpty) {
      final allowBare = _isBareHostUnique(trimmed, hosts);
      final match = hosts.where(
        (h) => _sessionHostMatchesRecord(trimmed, h, allowBareHost: allowBare),
      );
      if (match.isNotEmpty) return match.first;
      if (hosts.length > 1) return null;
    }
    final online = hosts.where((h) => h.online);
    if (online.isNotEmpty) return online.first;
    if (hosts.isNotEmpty) return hosts.first;
    return null;
  }

  String _getHostUrl(String hostName) {
    final h = _getHostRecord(hostName);
    return h?.url ?? 'http://127.0.0.1:7777';
  }

  Future<bool> resumeSession(String sessionId) async {
    final session = _findSession(sessionId);
    if (session == null) return false;
    final host = _getHostRecord(session.host);
    if (_hasUnmatchedHost(session.host, host)) return false;
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    final isPureHeadless = session.isHeadless && session.tmuxName.isEmpty;
    final optimistic = session.copyWith(
      state: isPureHeadless ? SessionState.idle : SessionState.working,
      clearBlocked: true,
      isDone: false,
      activity:
          isPureHeadless ? 'Session resumed' : 'Resuming session in tmux...',
      lastEventAt: DateTime.now(),
    );
    _upsertSession(optimistic);

    bool ok = false;
    try {
      ok = await _apiClient.controlSession(
        hostUrl,
        session.id,
        'resume',
        authToken: host?.authToken,
      );
    } catch (_) {
      ok = false;
    }
    if (!ok && mounted) {
      final current = _findSession(session.id);
      if (identical(current, optimistic) ||
          (current != null && current.lastEventAt == optimistic.lastEventAt)) {
        _upsertSession(session);
      }
    }
    return ok;
  }

  Future<bool> restartSession(String sessionId) async {
    final session = _findSession(sessionId);
    if (session == null) return false;
    final host = _getHostRecord(session.host);
    if (_hasUnmatchedHost(session.host, host)) return false;
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    final isPureHeadless = session.isHeadless && session.tmuxName.isEmpty;
    final optimistic = session.copyWith(
      state: isPureHeadless ? SessionState.idle : SessionState.working,
      clearBlocked: true,
      isDone: false,
      activity: isPureHeadless
          ? 'Session restarted (MCP reloaded)'
          : 'Restarting session...',
      lastEventAt: DateTime.now(),
    );
    _upsertSession(optimistic);

    bool ok = false;
    try {
      ok = await _apiClient.controlSession(
        hostUrl,
        session.id,
        'restart',
        authToken: host?.authToken,
      );
    } catch (_) {
      ok = false;
    }
    if (!ok && mounted) {
      final current = _findSession(session.id);
      if (identical(current, optimistic) ||
          (current != null && current.lastEventAt == optimistic.lastEventAt)) {
        _upsertSession(session);
      }
    }
    return ok;
  }

  Future<bool> handoverSession(
    String sessionId, {
    String strategy = 'in_place',
    String? customInstruction,
  }) async {
    final session = _findSession(sessionId);
    if (session == null) return false;
    final host = _getHostRecord(session.host);
    if (_hasUnmatchedHost(session.host, host)) return false;
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    final optimistic = session.copyWith(
      state: SessionState.working,
      activity: 'Handover: Generating briefing...',
      lastEventAt: DateTime.now(),
    );
    _upsertSession(optimistic);

    bool ok = false;
    try {
      ok = await _apiClient.handoverSession(
        hostUrl,
        session.id,
        strategy: strategy,
        customInstruction: customInstruction,
        authToken: host?.authToken,
      );
    } catch (_) {
      ok = false;
    }
    if (!ok && mounted) {
      final current = _findSession(session.id);
      if (identical(current, optimistic) ||
          (current != null && current.lastEventAt == optimistic.lastEventAt)) {
        _upsertSession(session);
      }
    }
    return ok;
  }

  Future<bool> terminateSession(String sessionId) async {
    final session = _findSession(sessionId);
    if (session == null) return false;
    final host = _getHostRecord(session.host);
    if (_hasUnmatchedHost(session.host, host)) return false;
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    final optimistic = session.copyWith(
      state: SessionState.ended,
      activity: 'Terminated by user',
      lastEventAt: DateTime.now(),
    );
    _upsertSession(optimistic);

    bool ok = false;
    try {
      ok = await _apiClient.controlSession(
        hostUrl,
        session.id,
        'kill',
        authToken: host?.authToken,
      );
    } catch (_) {
      ok = false;
    }
    if (!ok && mounted) {
      final current = _findSession(session.id);
      if (identical(current, optimistic) ||
          (current != null && current.lastEventAt == optimistic.lastEventAt)) {
        _upsertSession(session);
      }
    }
    return ok;
  }

  Future<void> _reconcileFailedDelete(
    Session session,
    HostRecord? host,
  ) async {
    if (host == null) {
      if (mounted && _findSession(session.id) == null) {
        _upsertSession(session);
      }
      return;
    }
    final syncEpoch = _syncEpoch;
    final showDone = _ref.read(fleetShowDoneProvider);
    final remote = await _apiClient.getSessionsOrNull(
      host.url,
      authToken: host.authToken,
      hostName: host.name,
      includeArchived: false,
      includeDone: showDone,
    );
    if (!mounted || syncEpoch != _syncEpoch) return;
    final hosts = _ref.read(hostsListProvider);
    final hostStillConfigured = hosts.any(
      (h) =>
          h.name.trim().toLowerCase() == host.name.trim().toLowerCase() &&
          _normalizeHostUrlBase(h.url) == _normalizeHostUrlBase(host.url),
    );
    if (!hostStillConfigured) return;
    if (remote == null) {
      if (_findSession(session.id) == null) {
        _upsertSession(session);
      }
      return;
    }
    _refreshEpoch++;
    _inFlightRefresh = null;
    final hostMatches = remote.where(
      (s) =>
          !s.deleted &&
          s.activity != 'Deleted' &&
          !s.archived &&
          (showDone || !s.isDone) &&
          !_isRecentlyDeleted(s),
    );
    final others = state.where(
      (s) => !sessionBelongsToHost(s, host, hosts.length, allHosts: hosts),
    );
    final seenIds = <String>{};
    final next = <Session>[];
    for (final s in [...others, ...hostMatches]) {
      if (seenIds.add(s.id)) next.add(s);
    }
    state = next;
  }

  Future<bool> deleteSession(String sessionId) async {
    final session = _findSession(sessionId);
    if (session == null) return false;
    final host = _getHostRecord(session.host);
    if (_hasUnmatchedHost(session.host, host)) return false;
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    _recordRecentlyDeleted(session);
    final sessionHostLower = session.host.toLowerCase();
    state = state
        .where(
          (s) => !(s.id == sessionId ||
              s.id == session.id ||
              (session.nativeId.isNotEmpty &&
                  s.nativeId == session.nativeId &&
                  s.host.toLowerCase() == sessionHostLower) ||
              (session.oldId.isNotEmpty && s.id == session.oldId)),
        )
        .toList();

    bool ok = false;
    try {
      ok = await _apiClient.controlSession(
        hostUrl,
        session.id,
        'delete',
        authToken: host?.authToken,
      );
    } catch (_) {
      ok = false;
    }
    if (!ok && mounted) {
      _clearRecentlyDeleted(session);
      unawaited(_reconcileFailedDelete(session, host));
    }
    return ok;
  }

  Future<bool> archiveSession(String sessionId) async {
    final session = _findSession(sessionId);
    if (session == null) return false;
    final host = _getHostRecord(session.host);
    if (_hasUnmatchedHost(session.host, host)) return false;
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';

    final optimistic = session.copyWith(
      archived: true,
      lastEventAt: DateTime.now(),
    );
    _upsertSession(optimistic);

    bool ok = false;
    try {
      ok = await _apiClient.controlSession(
        hostUrl,
        session.id,
        'archive',
        authToken: host?.authToken,
      );
    } catch (_) {
      ok = false;
    }
    if (!ok && mounted) {
      final current = _findSession(session.id);
      if (current == null ||
          identical(current, optimistic) ||
          current.lastEventAt == optimistic.lastEventAt) {
        _upsertSession(session);
      }
    }
    return ok;
  }

  /// Spawn a new agent session on a specified host
  Future<Map<String, dynamic>?> spawnSession({
    required String hostName,
    required String agent,
    String cwd = '',
    String? nodePath,
    String? workspaceId,
    String? projectId,
    String? subprojectId,
    String? name,
    String? accountId,
    String engineType = 'tmux',
    String? prompt,
  }) async {
    final host = _getHostRecord(hostName);
    final hostUrl = host?.url ?? 'http://127.0.0.1:7777';
    final resolvedHostName =
        host?.name ?? (hostName.isNotEmpty ? hostName : 'local');

    final result = await _apiClient.spawnSession(
      hostUrl,
      agent: agent,
      cwd: cwd,
      host: 'local',
      nodePath: nodePath,
      workspaceId: workspaceId,
      projectId: projectId,
      subprojectId: subprojectId,
      name: name,
      accountId: accountId,
      engineType: engineType,
      prompt: prompt,
      authToken: host?.authToken,
    );

    if (result != null) {
      Session spawnedSession;
      if (result['session'] is Map<String, dynamic>) {
        final parsed = Session.fromJson(
          result['session'] as Map<String, dynamic>,
        );
        spawnedSession = (parsed.host.isEmpty || parsed.host == 'local') &&
                resolvedHostName != 'local'
            ? parsed.copyWith(host: resolvedHostName)
            : parsed;
      } else {
        final nativeId = result['session_id']?.toString() ?? '';
        final sessionId =
            result['id']?.toString() ?? '$agent:$resolvedHostName:$nativeId';
        final now = DateTime.now();
        final resolvedCwd = result['cwd']?.toString() ?? cwd;
        final resolvedNodePath =
            result['node_path']?.toString() ?? nodePath ?? '';
        final pathBasis =
            resolvedCwd.isNotEmpty ? resolvedCwd : resolvedNodePath;
        final fallbackTitle = (name != null && name.trim().isNotEmpty)
            ? name.trim()
            : pathBasis.split('/').where((p) => p.isNotEmpty).lastOrNull ??
                agent;
        spawnedSession = Session(
          id: sessionId,
          agent: agent,
          host: resolvedHostName,
          nativeId: nativeId,
          cwd: resolvedCwd,
          nodePath: resolvedNodePath,
          workspaceId: result['workspace_id']?.toString() ?? workspaceId ?? '',
          projectId: result['project_id']?.toString() ?? projectId ?? '',
          subprojectId:
              result['subproject_id']?.toString() ?? subprojectId ?? '',
          name: fallbackTitle,
          customTitle: name ?? '',
          firstPrompt: prompt ?? '',
          lastPrompt: prompt ?? '',
          state: engineType == 'headless'
              ? SessionState.idle
              : SessionState.working,
          activity: engineType == 'headless'
              ? 'Headless chat session ready'
              : 'Spawning session...',
          startedAt: now,
          lastEventAt: now,
          managed: true,
          engineType: engineType,
        );
      }
      if (mounted) {
        _upsertSession(spawnedSession);
      }
      await refreshSessions();
      if (mounted &&
          !state.any(
            (s) =>
                s.id == spawnedSession.id ||
                (spawnedSession.nativeId.isNotEmpty &&
                    s.nativeId == spawnedSession.nativeId &&
                    s.host.toLowerCase() == spawnedSession.host.toLowerCase()),
          )) {
        _upsertSession(spawnedSession);
      }
    }
    return result;
  }

  /// 1-tap Zero-Input Supervisor Creation on connected host
  Future<Session?> spawnZeroInputSupervisor({String? hostName}) async {
    final hosts = _ref.read(hostsListProvider);
    final targetHost = hostName != null && hostName.isNotEmpty
        ? _getHostRecord(hostName)
        : hosts.firstWhere(
            (h) => h.online,
            orElse: () => hosts.isNotEmpty
                ? hosts.first
                : HostRecord(
                    name: 'local',
                    url: 'http://127.0.0.1:7777',
                    createdAt: DateTime.fromMillisecondsSinceEpoch(0),
                  ),
          );
    final hostUrl = targetHost?.url ?? 'http://127.0.0.1:7777';
    final resolvedHostName = targetHost?.name ?? 'local';

    final result = await _apiClient.spawnSession(
      hostUrl,
      agent: 'claude-code',
      cwd: '',
      host: 'local',
      name: '⚓ New Supervisor',
      engineType: 'tmux',
      isSupervisor: true,
      authToken: targetHost?.authToken,
    );

    if (result != null) {
      Session spawned;
      if (result['session'] is Map<String, dynamic>) {
        final parsed = Session.fromJson(
          result['session'] as Map<String, dynamic>,
        );
        spawned = (parsed.host.isEmpty || parsed.host == 'local') &&
                resolvedHostName != 'local'
            ? parsed.copyWith(host: resolvedHostName)
            : parsed;
      } else {
        final nativeId = result['session_id']?.toString() ?? '';
        final sessionId = result['id']?.toString() ??
            'claude-code:$resolvedHostName:$nativeId';
        final now = DateTime.now();
        spawned = Session(
          id: sessionId,
          agent: 'claude-code',
          host: resolvedHostName,
          nativeId: nativeId,
          cwd: '~',
          name: '⚓ New Supervisor',
          customTitle: '⚓ New Supervisor',
          state: SessionState.working,
          activity: 'Spawning supervisor session...',
          startedAt: now,
          lastEventAt: now,
          managed: true,
          isSupervisor: true,
        );
      }
      if (mounted) {
        _upsertSession(spawned);
      }
      await refreshSessions();
      return spawned;
    }
    return null;
  }
}

final fleetSessionsProvider =
    StateNotifierProvider<FleetSessionsNotifier, List<Session>>((ref) {
  final api = ref.watch(apiClientProvider);
  return FleetSessionsNotifier(api, ref);
});

/// Unique list of working directory paths known from existing sessions to suggest in New Session sheet
final knownProjectPathsProvider = Provider<List<String>>((ref) {
  final sessions = ref.watch(fleetSessionsProvider);
  final paths = <String>{};
  for (final s in sessions) {
    if (s.cwd.isNotEmpty) {
      paths.add(s.cwd);
    }
  }
  return paths.toList();
});

/// Fetches and caches supported agent discovery for a given host
final hostAgentDiscoveryProvider = FutureProvider.autoDispose
    .family<List<Map<String, dynamic>>, String>((ref, hostName) async {
  final hostConfig = ref.watch(
    hostsListProvider.select((hosts) {
      HostRecord? host;
      final target = hostName.toLowerCase();
      final exactName = hosts.where((h) => h.name.toLowerCase() == target);
      if (exactName.isNotEmpty) {
        host = exactName.first;
      } else {
        final urlMatch = hosts.where(
          (h) =>
              h.url.toLowerCase() == target ||
              h.url.toLowerCase().contains(target),
        );
        if (urlMatch.isNotEmpty) {
          host = urlMatch.first;
        }
      }
      return (host?.url ?? 'http://127.0.0.1:7777', host?.authToken);
    }),
  );

  final api = ref.watch(apiClientProvider);
  return api.getAgentsDiscovery(hostConfig.$1, authToken: hostConfig.$2);
});

// --- Fleet Nodes Provider ---

class FleetNodesNotifier extends StateNotifier<List<TreeNode>> {
  final ApiClient _apiClient;
  final Ref _ref;
  ProviderSubscription<List<HostRecord>>? _hostsSub;
  Future<void>? _inFlightRefresh;

  FleetNodesNotifier(this._apiClient, this._ref) : super(const []) {
    _initNodes();
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (didHostsConnectionChange(prev, next)) {
        refreshNodes();
      }
    });
  }

  @override
  void dispose() {
    _hostsSub?.close();
    super.dispose();
  }

  void setNodes(List<TreeNode> nodes) {
    state = nodes;
  }

  void _initNodes() {
    refreshNodes();
  }

  Future<void> refreshNodes() {
    final active = _inFlightRefresh;
    if (active != null) return active;
    final future = _doRefreshNodes();
    _inFlightRefresh = future;
    return future.whenComplete(() {
      _inFlightRefresh = null;
    });
  }

  Future<void> _doRefreshNodes() async {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) {
      if (mounted) state = const [];
      return;
    }

    final merged = <String, TreeNode>{};
    for (final host in hosts) {
      if (!host.online) continue;
      final hostNodes = await _apiClient.getNodes(
        host.url,
        federated: true,
        authToken: host.authToken,
      );
      if (!mounted) return;
      if (hostNodes != null) {
        for (final node in hostNodes) {
          if (!merged.containsKey(node.path)) {
            merged[node.path] = node;
          } else {
            final existing = merged[node.path]!;
            final combinedHostPaths = List<NodeHostPath>.from(
              existing.hostPaths,
            );
            for (final hp in node.hostPaths) {
              if (!combinedHostPaths.any(
                (p) => p.host == hp.host && p.projectDir == hp.projectDir,
              )) {
                combinedHostPaths.add(hp);
              }
            }
            merged[node.path] = TreeNode(
              path: existing.path,
              projectDir: existing.projectDir.isNotEmpty
                  ? existing.projectDir
                  : node.projectDir,
              gitUrl:
                  existing.gitUrl.isNotEmpty ? existing.gitUrl : node.gitUrl,
              createdAt: existing.createdAt,
              updatedAt: node.updatedAt.isAfter(existing.updatedAt)
                  ? node.updatedAt
                  : existing.updatedAt,
              hostPaths: combinedHostPaths,
            );
          }
        }
      }
    }

    if (mounted) {
      state = merged.values.toList();
    }
  }
}

final fleetNodesProvider =
    StateNotifierProvider<FleetNodesNotifier, List<TreeNode>>((ref) {
  final api = ref.watch(apiClientProvider);
  return FleetNodesNotifier(api, ref);
});

// --- Filtered Sessions Provider ---

final filteredSessionsProvider = Provider<List<Session>>((ref) {
  final allSessions = ref.watch(fleetSessionsProvider);
  final showDone = ref.watch(fleetShowDoneProvider);
  final filterIndex = ref.watch(fleetFilterIndexProvider);
  final viewMode = ref.watch(fleetViewModeProvider);
  final query = ref.watch(fleetSearchQueryProvider).toLowerCase().trim();

  final list = allSessions.where((s) {
    if (s.deleted ||
        s.activity == 'Deleted' ||
        s.archived ||
        (!showDone && s.isDone)) {
      return false;
    }

    if (viewMode == FleetViewMode.supervisors &&
        (!s.isSupervisor || s.isDone)) {
      return false;
    }

    if (filterIndex == 1 &&
        (s.isDone || (!s.isWorking && !s.isWaitingBackground))) {
      return false;
    }
    if (filterIndex == 2 && (s.isDone || !s.isBlocked)) return false;
    if (filterIndex == 3 && (s.isDone || !s.isIdle || s.isWaitingBackground)) {
      return false;
    }

    // Search query filter
    if (query.isNotEmpty) {
      final matchesTitle = s.displayTitle.toLowerCase().contains(query);
      final matchesAgent = s.agent.toLowerCase().contains(query);
      final matchesHost = s.host.toLowerCase().contains(query);
      final matchesProject = s.projectDisplayName.toLowerCase().contains(query);
      final matchesActivity = s.activity.toLowerCase().contains(query);
      final matchesBranch = s.gitBranch.toLowerCase().contains(query);
      if (!matchesTitle &&
          !matchesAgent &&
          !matchesHost &&
          !matchesProject &&
          !matchesActivity &&
          !matchesBranch) {
        return false;
      }
    }
    return true;
  }).toList();

  // Sort sessions descending by latest interaction (newest / active first)
  list.sort((a, b) {
    final timeA =
        a.lastEventAt.millisecondsSinceEpoch > 0 ? a.lastEventAt : a.startedAt;
    final timeB =
        b.lastEventAt.millisecondsSinceEpoch > 0 ? b.lastEventAt : b.startedAt;
    final cmp = timeB.compareTo(timeA);
    if (cmp != 0) return cmp;
    return a.id.compareTo(b.id);
  });

  return list;
});

// --- Hierarchical Tree Model & Providers ---

class FleetTreeFolderNode {
  final String path;
  final String name;
  final int depth;
  final List<Session> supervisors;
  final List<Session> tasks;
  final List<Session> manualSessions;
  final List<Session> laterSessions;
  final List<Session> doneSessions;
  final List<FleetTreeFolderNode> children;

  const FleetTreeFolderNode({
    required this.path,
    required this.name,
    this.depth = 0,
    this.supervisors = const [],
    this.tasks = const [],
    this.manualSessions = const [],
    this.laterSessions = const [],
    this.doneSessions = const [],
    this.children = const [],
  });

  int get directCount =>
      supervisors.length +
      tasks.length +
      manualSessions.length +
      laterSessions.length +
      doneSessions.length;

  int get totalCount =>
      directCount + children.fold(0, (sum, child) => sum + child.totalCount);

  bool get isEmpty => totalCount == 0;
}

final fleetTreeProvider = Provider<List<FleetTreeFolderNode>>((ref) {
  final filteredSessions = ref.watch(filteredSessionsProvider);
  final nodes = ref.watch(fleetNodesProvider);
  final viewMode = ref.watch(fleetViewModeProvider);
  final activeWs = ref.watch(activeWorkspaceProvider);
  final workspaces = ref.watch(workspacesProvider);

  // 1. Group sessions by resolved node path
  final sessionsByPath = <String, List<Session>>{};
  final unassigned = <Session>[];

  for (final s in filteredSessions) {
    var resolved = resolveSessionNodePath(s, nodes, s.host);
    var resolvedWorkspaceId = s.workspaceId;
    if (workspaces.isNotEmpty &&
        (s.workspaceId.isNotEmpty ||
            s.projectId.isNotEmpty ||
            s.subprojectId.isNotEmpty)) {
      final target = resolveWorkspaceHierarchyTarget(
        workspaces,
        activeWs?.id,
        nodePath: resolved.isNotEmpty ? resolved : s.nodePath,
        workspaceId: s.workspaceId,
        projectId: s.projectId,
        subprojectId: s.subprojectId,
      );
      if (target.hasTarget) {
        if (target.nodePath.isNotEmpty) {
          resolved = target.nodePath;
        }
        if (resolvedWorkspaceId.isEmpty && target.workspaceId.isNotEmpty) {
          resolvedWorkspaceId = target.workspaceId;
        }
      }
    }
    if (activeWs != null) {
      final candidate = (resolved.isNotEmpty && s.nodePath != resolved) ||
              (resolvedWorkspaceId != s.workspaceId)
          ? s.copyWith(
              nodePath: resolved.isNotEmpty ? resolved : s.nodePath,
              workspaceId: resolvedWorkspaceId,
            )
          : s;
      if (!sessionMatchesWorkspace(candidate, activeWs)) {
        continue;
      }
      if (resolved.isNotEmpty &&
          !nodePathMatchesWorkspace(resolved, activeWs)) {
        final parts = resolved.split('/');
        resolved = parts.length > 1
            ? '${activeWs.name}/${parts.sublist(1).join('/')}'
            : activeWs.name;
      }
    }
    if (resolved.isNotEmpty) {
      sessionsByPath.putIfAbsent(resolved, () => []).add(s);
    } else if (activeWs == null) {
      unassigned.add(s);
    }
  }

  // 2. Discover all known group paths and their ancestor prefixes
  final allGroupPaths = <String>{};
  if (viewMode != FleetViewMode.supervisors) {
    for (final node in nodes) {
      if (node.path.isNotEmpty) {
        if (activeWs != null &&
            !nodePathMatchesWorkspace(node.path, activeWs)) {
          continue;
        }
        final parts = node.path.split('/');
        for (int i = 1; i <= parts.length; i++) {
          allGroupPaths.add(parts.sublist(0, i).join('/'));
        }
      }
    }
    if (activeWs != null) {
      allGroupPaths.add(activeWs.name);
      for (final p in activeWs.projects) {
        if (p.name.isEmpty) continue;
        final projPath = '${activeWs.name}/${p.name}';
        allGroupPaths.add(projPath);
        for (final sp in p.subprojects) {
          if (sp.name.isNotEmpty) {
            allGroupPaths.add('$projPath/${sp.name}');
          }
        }
      }
    }
  }

  for (final path in sessionsByPath.keys) {
    final parts = path.split('/');
    for (int i = 1; i <= parts.length; i++) {
      allGroupPaths.add(parts.sublist(0, i).join('/'));
    }
  }

  // Helper to partition direct sessions into the 5 subsections
  (List<Session>, List<Session>, List<Session>, List<Session>, List<Session>)
      partitionSessions(List<Session> direct) {
    final sups = <Session>[];
    final tsks = <Session>[];
    final manuals = <Session>[];
    final laters = <Session>[];
    final dones = <Session>[];

    for (final s in direct) {
      if (s.isLater) {
        laters.add(s);
      } else if (s.isDone) {
        dones.add(s);
      } else if (s.isSupervisor) {
        sups.add(s);
      } else if (s.currentTaskId.isNotEmpty) {
        tsks.add(s);
      } else {
        manuals.add(s);
      }
    }
    return (sups, tsks, manuals, laters, dones);
  }

  // Recursive tree builder
  FleetTreeFolderNode buildNode(String path, int depth) {
    final direct = sessionsByPath[path] ?? const [];
    final (sups, tsks, manuals, laters, dones) = partitionSessions(direct);

    // Find direct child paths
    final directChildren = <FleetTreeFolderNode>[];
    final prefix = '$path/';
    for (final candidate in allGroupPaths) {
      if (candidate.startsWith(prefix)) {
        final sub = candidate.substring(prefix.length);
        if (!sub.contains('/')) {
          directChildren.add(buildNode(candidate, depth + 1));
        }
      }
    }
    directChildren.sort(
      (a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()),
    );

    final leafName = path.split('/').last;
    return FleetTreeFolderNode(
      path: path,
      name: leafName,
      depth: depth,
      supervisors: sups,
      tasks: tsks,
      manualSessions: manuals,
      laterSessions: laters,
      doneSessions: dones,
      children: directChildren,
    );
  }

  // Build root nodes (promote depth-2 Projects when a Workspace is active)
  final List<String> sortedRootPaths;
  if (activeWs != null) {
    final prefix = '${activeWs.name.toLowerCase()}/';
    sortedRootPaths = allGroupPaths.where((p) {
      final lower = p.toLowerCase();
      if (!lower.startsWith(prefix)) return false;
      final rel = p.substring(prefix.length);
      return rel.isNotEmpty && !rel.contains('/');
    }).toList()
      ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
  } else {
    sortedRootPaths = allGroupPaths.where((p) => !p.contains('/')).toList()
      ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
  }

  final rootFolders = <FleetTreeFolderNode>[];
  for (final rootPath in sortedRootPaths) {
    final node = buildNode(rootPath, 0);
    if (viewMode == FleetViewMode.supervisors) {
      bool hasSupervisor(FleetTreeFolderNode n) {
        if (n.supervisors.isNotEmpty) return true;
        return n.children.any(hasSupervisor);
      }

      if (hasSupervisor(node)) {
        rootFolders.add(node);
      }
    } else {
      rootFolders.add(node);
    }
  }

  // Unassigned folder if any unassigned sessions
  if (unassigned.isNotEmpty) {
    final (sups, tsks, manuals, laters, dones) = partitionSessions(unassigned);
    rootFolders.add(
      FleetTreeFolderNode(
        path: 'Unassigned',
        name: 'Unassigned',
        depth: 0,
        supervisors: sups,
        tasks: tsks,
        manualSessions: manuals,
        laterSessions: laters,
        doneSessions: dones,
        children: const [],
      ),
    );
  }

  return rootFolders;
});

/// Grouped sessions by project / category folder (upgraded with fallback to projectDisplayName)
final groupedSessionsProvider = Provider<Map<String, List<Session>>>((ref) {
  final filtered = ref.watch(filteredSessionsProvider);
  final nodes = ref.watch(fleetNodesProvider);
  final groups = <String, List<Session>>{};

  for (final s in filtered) {
    String groupKey = '';
    if (nodes.isNotEmpty) {
      groupKey = resolveSessionNodePath(s, nodes, s.host);
    }
    if (groupKey.isEmpty) {
      groupKey = s.projectDisplayName.isNotEmpty
          ? s.projectDisplayName
          : (s.nodePath.isNotEmpty ? s.nodePath : 'Unassigned');
    }
    groups.putIfAbsent(groupKey, () => []).add(s);
  }
  return groups;
});

// --- Work Board Tasks Provider ---

class TasksNotifier extends StateNotifier<List<WorkTask>> {
  final ApiClient _apiClient;
  final Ref _ref;
  ProviderSubscription<List<HostRecord>>? _hostsSub;

  TasksNotifier(this._apiClient, this._ref) : super(const []) {
    _initTasks();
    _hostsSub = _ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (didHostsConnectionChange(prev, next)) {
        refreshTasks();
      }
    });
  }

  @override
  void dispose() {
    _hostsSub?.close();
    super.dispose();
  }

  void setTasks(List<WorkTask> tasks) {
    state = tasks;
  }

  void _initTasks() {
    refreshTasks();
  }

  Future<void> refreshTasks() async {
    final hosts = _ref.read(hostsListProvider);
    if (hosts.isEmpty) {
      if (mounted) state = const [];
      return;
    }

    final merged = <String, WorkTask>{};
    for (final host in hosts) {
      if (!host.online) continue;
      final hostTasks = await _apiClient.getTasks(
        host.url,
        federated: true,
        authToken: host.authToken,
      );
      if (!mounted) return;
      if (hostTasks != null) {
        for (final task in hostTasks) {
          if (!merged.containsKey(task.id) ||
              task.updatedAt.isAfter(merged[task.id]!.updatedAt)) {
            merged[task.id] = task;
          }
        }
      }
    }

    if (mounted) {
      final list = merged.values.toList();
      list.sort((a, b) => b.updatedAt.compareTo(a.updatedAt));
      state = list;
    }
  }

  Future<bool> mergePR(String taskId, {String method = 'squash'}) async {
    final hosts = _ref.read(hostsListProvider);
    final taskIndex = state.indexWhere((t) => t.id == taskId);
    String preferredHostName = '';
    if (taskIndex != -1) {
      final task = state[taskIndex];
      for (final ws in task.workstreams) {
        if (ws.targetHost.isNotEmpty) {
          preferredHostName = ws.targetHost;
          break;
        }
      }
      if (preferredHostName.isEmpty) {
        for (final w in task.workers) {
          if (w.host.isNotEmpty) {
            preferredHostName = w.host;
            break;
          }
        }
      }
      if (preferredHostName.isEmpty) {
        for (final d in task.deliverables) {
          if (d.host.isNotEmpty) {
            preferredHostName = d.host;
            break;
          }
        }
      }
    }

    final targetHost = preferredHostName.isNotEmpty
        ? hosts.firstWhere(
            (h) =>
                h.name.toLowerCase() == preferredHostName.toLowerCase() ||
                h.url.toLowerCase() == preferredHostName.toLowerCase(),
            orElse: () => hosts.firstWhere(
              (h) => h.online,
              orElse: () => hosts.isNotEmpty
                  ? hosts.first
                  : HostRecord(
                      name: 'local',
                      url: 'http://127.0.0.1:7777',
                      createdAt: DateTime.fromMillisecondsSinceEpoch(0),
                    ),
            ),
          )
        : hosts.firstWhere(
            (h) => h.online,
            orElse: () => hosts.isNotEmpty
                ? hosts.first
                : HostRecord(
                    name: 'local',
                    url: 'http://127.0.0.1:7777',
                    createdAt: DateTime.fromMillisecondsSinceEpoch(0),
                  ),
          );
    final ok = await _apiClient.mergeTaskPR(
      targetHost.url,
      taskId: taskId,
      method: method,
      authToken: targetHost.authToken,
    );
    if (ok) {
      await refreshTasks();
    }
    return ok;
  }
}

final tasksProvider = StateNotifierProvider<TasksNotifier, List<WorkTask>>((
  ref,
) {
  final api = ref.watch(apiClientProvider);
  return TasksNotifier(api, ref);
});

final taskGroupFilterProvider = StateProvider<String>((ref) => 'all');

/// Discovered top-level group names from nodes and tasks (e.g. Modemobile, Personal)
final discoveredTaskGroupsProvider = Provider<List<String>>((ref) {
  final nodes = ref.watch(fleetNodesProvider);
  final tasks = ref.watch(tasksProvider);
  final groups = <String>{};

  for (final n in nodes) {
    if (n.path.isNotEmpty) {
      final top = n.path.split('/').first;
      if (top.isNotEmpty) groups.add(top);
    }
  }

  for (final t in tasks) {
    if (t.groupName.isNotEmpty) {
      groups.add(t.groupName);
    }
  }

  final sorted = groups.toList()
    ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
  return ['all', ...sorted];
});

/// Pillar-grouped tasks: 'NEW', 'IN_PROGRESS', 'REVIEW', 'DONE'
final pillarTasksProvider = Provider<Map<String, List<WorkTask>>>((ref) {
  final allTasks = ref.watch(tasksProvider);
  final groupFilter = ref.watch(taskGroupFilterProvider);
  final activeWs = ref.watch(activeWorkspaceProvider);

  final filtered = allTasks.where((t) {
    if (activeWs != null) {
      return taskMatchesWorkspace(t, activeWs);
    }
    if (groupFilter != 'all') {
      if (t.groupName.toLowerCase() != groupFilter.toLowerCase()) {
        return false;
      }
    }
    return true;
  }).toList();

  final pillars = <String, List<WorkTask>>{
    'NEW': [],
    'IN_PROGRESS': [],
    'REVIEW': [],
    'DONE': [],
  };

  for (final t in filtered) {
    final status = t.status.toUpperCase();
    if (pillars.containsKey(status)) {
      pillars[status]!.add(t);
    } else {
      pillars['NEW']!.add(t);
    }
  }

  return pillars;
});

final audioCompanionServiceProvider =
    StateNotifierProvider<AudioCompanionService, AudioCompanionState>((ref) {
  final api = ref.watch(apiClientProvider);
  return AudioCompanionService(api);
});

// --- Attention & Plans Badges Counts ---

final attentionPendingSessionsProvider = Provider<List<Session>>((ref) {
  final sessions = ref.watch(fleetSessionsProvider);
  final activeWs = ref.watch(activeWorkspaceProvider);
  return sessions.where((s) {
    if (s.deleted || s.archived || s.isDone || !s.isBlocked) return false;
    if (activeWs != null && !sessionMatchesWorkspace(s, activeWs)) return false;
    return true;
  }).toList();
});

final inProgressSessionsProvider = Provider<List<Session>>((ref) {
  final sessions = ref.watch(fleetSessionsProvider);
  final activeWs = ref.watch(activeWorkspaceProvider);
  return sessions.where((s) {
    if (s.deleted ||
        s.archived ||
        s.isDone ||
        (!s.isWorking && !s.isWaitingBackground)) {
      return false;
    }
    if (activeWs != null && !sessionMatchesWorkspace(s, activeWs)) return false;
    return true;
  }).toList();
});

final attentionBadgeCountProvider = Provider<int>((ref) {
  final pending = ref.watch(attentionPendingSessionsProvider);
  return pending.length;
});

final pendingPlansCountProvider = Provider<int>((ref) {
  final plans = ref.watch(plansListProvider);
  return plans.where((p) => p.isPendingReview).length;
});
