import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

class SpawnHistoryBucket {
  final List<String> agents;
  final List<String> engines;
  final List<String> hosts;

  const SpawnHistoryBucket({
    this.agents = const [],
    this.engines = const [],
    this.hosts = const [],
  });

  factory SpawnHistoryBucket.fromJson(Map<String, dynamic> json) {
    List<String> decodeList(dynamic raw) {
      if (raw is! List) return const [];
      return raw
          .map((e) => e.toString().trim())
          .where((e) => e.isNotEmpty)
          .toList();
    }

    return SpawnHistoryBucket(
      agents: decodeList(json['agents']),
      engines: decodeList(json['engines']),
      hosts: decodeList(json['hosts']),
    );
  }

  Map<String, dynamic> toJson() => {
        if (agents.isNotEmpty) 'agents': agents,
        if (engines.isNotEmpty) 'engines': engines,
        if (hosts.isNotEmpty) 'hosts': hosts,
      };

  SpawnHistoryBucket appendEntry({
    required String agent,
    required String engineType,
    required String host,
    int maxEntries = SpawnPreferencesNotifier.maxHistoryPerField,
  }) {
    List<String> appendTrimmed(List<String> current, String value) {
      final clean = value.trim();
      if (clean.isEmpty) return current;
      final next = [...current, clean];
      if (next.length > maxEntries) {
        return next.sublist(next.length - maxEntries);
      }
      return next;
    }

    return SpawnHistoryBucket(
      agents: appendTrimmed(agents, agent),
      engines: appendTrimmed(engines, engineType),
      hosts: appendTrimmed(hosts, host),
    );
  }
}

class SpawnPreferencesState {
  static const String globalBucketKey = '__global__';

  final Map<String, SpawnHistoryBucket> buckets;
  final bool isLoaded;

  const SpawnPreferencesState({
    this.buckets = const {},
    this.isLoaded = false,
  });

  SpawnHistoryBucket? bucketFor(String? workspaceId) {
    final clean = (workspaceId ?? '').trim();
    if (clean.isEmpty) return null;
    return buckets[clean];
  }

  SpawnHistoryBucket? get globalBucket => buckets[globalBucketKey];

  String? _matchCandidate(
    String raw,
    List<String> available, {
    bool caseInsensitive = false,
  }) {
    final clean = raw.trim();
    if (clean.isEmpty) return null;
    if (available.isEmpty) return clean;
    for (final item in available) {
      if (caseInsensitive
          ? item.toLowerCase() == clean.toLowerCase()
          : item == clean) {
        return item;
      }
    }
    return null;
  }

  String? _mostFrequentAvailable(
    List<String> history,
    List<String> available, {
    int minCount = 1,
    bool caseInsensitive = false,
  }) {
    final counts = <String, int>{};
    final lastIndex = <String, int>{};
    for (var i = 0; i < history.length; i++) {
      final matched = _matchCandidate(
        history[i],
        available,
        caseInsensitive: caseInsensitive,
      );
      if (matched == null) continue;
      counts[matched] = (counts[matched] ?? 0) + 1;
      lastIndex[matched] = i;
    }

    String? best;
    var bestCount = 0;
    var bestIdx = -1;
    for (final entry in counts.entries) {
      if (entry.value < minCount) continue;
      final idx = lastIndex[entry.key]!;
      if (entry.value > bestCount ||
          (entry.value == bestCount && idx > bestIdx)) {
        best = entry.key;
        bestCount = entry.value;
        bestIdx = idx;
      }
    }
    return best;
  }

  String resolveDefaultAgent({
    String? workspaceId,
    String? workspaceDefaultAgent,
    List<String> availableAgents = const [],
  }) {
    final wsBucket = bucketFor(workspaceId);
    if (wsBucket != null) {
      // Require >= 2 workspace spawns before overriding an explicit workspace default.
      final dominant = _mostFrequentAvailable(
        wsBucket.agents,
        availableAgents,
        minCount: 2,
        caseInsensitive: true,
      );
      if (dominant != null) return dominant;
    }

    if (workspaceDefaultAgent != null &&
        workspaceDefaultAgent.trim().isNotEmpty) {
      final wsDefault = _matchCandidate(
        workspaceDefaultAgent,
        availableAgents,
        caseInsensitive: true,
      );
      if (wsDefault != null) return wsDefault;
    }

    if (wsBucket != null) {
      final recent = _mostFrequentAvailable(
        wsBucket.agents,
        availableAgents,
        minCount: 1,
        caseInsensitive: true,
      );
      if (recent != null) return recent;
    }

    final global = globalBucket;
    if (global != null) {
      final globalBest = _mostFrequentAvailable(
        global.agents,
        availableAgents,
        minCount: 1,
        caseInsensitive: true,
      );
      if (globalBest != null) return globalBest;
    }

    final claude = _matchCandidate(
      'claude-code',
      availableAgents,
      caseInsensitive: true,
    );
    if (claude != null) return claude;
    if (availableAgents.isNotEmpty) return availableAgents.first;
    return 'claude-code';
  }

  String resolveDefaultEngine({
    String? workspaceId,
    required bool supportsHeadless,
  }) {
    if (!supportsHeadless) return 'tmux';
    const allowed = ['headless', 'tmux'];

    final wsBucket = bucketFor(workspaceId);
    if (wsBucket != null) {
      final wsEngine = _mostFrequentAvailable(
        wsBucket.engines,
        allowed,
        minCount: 1,
        caseInsensitive: true,
      );
      if (wsEngine != null) return wsEngine;
    }

    final global = globalBucket;
    if (global != null) {
      final globalEngine = _mostFrequentAvailable(
        global.engines,
        allowed,
        minCount: 1,
        caseInsensitive: true,
      );
      if (globalEngine != null) return globalEngine;
    }

    return 'headless';
  }

  String resolveDefaultHost({
    String? workspaceId,
    String? prefillHost,
    required List<String> availableHosts,
  }) {
    if (prefillHost != null && prefillHost.trim().isNotEmpty) {
      if (availableHosts.isEmpty) return prefillHost.trim();
      final matchedPrefill = _matchCandidate(
        prefillHost,
        availableHosts,
        caseInsensitive: true,
      );
      if (matchedPrefill != null) return matchedPrefill;
    }

    final wsBucket = bucketFor(workspaceId);
    if (wsBucket != null) {
      final wsHost = _mostFrequentAvailable(
        wsBucket.hosts,
        availableHosts,
        minCount: 1,
        caseInsensitive: true,
      );
      if (wsHost != null) return wsHost;
    }

    final global = globalBucket;
    if (global != null) {
      final globalHost = _mostFrequentAvailable(
        global.hosts,
        availableHosts,
        minCount: 1,
        caseInsensitive: true,
      );
      if (globalHost != null) return globalHost;
    }

    if (availableHosts.isNotEmpty) return availableHosts.first;
    return 'local';
  }

  factory SpawnPreferencesState.fromJson(
    Map<String, dynamic> json, {
    bool isLoaded = true,
  }) {
    final parsed = <String, SpawnHistoryBucket>{};
    for (final entry in json.entries) {
      if (entry.value is Map) {
        parsed[entry.key] = SpawnHistoryBucket.fromJson(
          Map<String, dynamic>.from(entry.value as Map),
        );
      }
    }
    return SpawnPreferencesState(buckets: parsed, isLoaded: isLoaded);
  }

  Map<String, dynamic> toJson() {
    return {
      for (final entry in buckets.entries) entry.key: entry.value.toJson(),
    };
  }
}

class SpawnPreferencesNotifier extends StateNotifier<SpawnPreferencesState> {
  static const String storageKey = 'ackbar_spawn_preferences_v1';
  static const int maxHistoryPerField = 5;

  final List<
      ({
        String? workspaceId,
        String host,
        String agent,
        String engineType,
      })> _pendingRecords = [];
  late final Future<void> _loadFuture = _load();

  SpawnPreferencesNotifier() : super(const SpawnPreferencesState()) {
    _loadFuture;
  }

  Future<void> ensureLoaded() => _loadFuture;

  SpawnPreferencesState _applyRecord(
    SpawnPreferencesState current, {
    String? workspaceId,
    required String host,
    required String agent,
    required String engineType,
  }) {
    final nextBuckets = Map<String, SpawnHistoryBucket>.from(current.buckets);
    final cleanWs = (workspaceId ?? '').trim();
    if (cleanWs.isNotEmpty) {
      final prevWs = nextBuckets[cleanWs] ?? const SpawnHistoryBucket();
      nextBuckets[cleanWs] = prevWs.appendEntry(
        agent: agent,
        engineType: engineType,
        host: host,
      );
    }
    final prevGlobal = nextBuckets[SpawnPreferencesState.globalBucketKey] ??
        const SpawnHistoryBucket();
    nextBuckets[SpawnPreferencesState.globalBucketKey] = prevGlobal.appendEntry(
      agent: agent,
      engineType: engineType,
      host: host,
    );
    return SpawnPreferencesState(
      buckets: nextBuckets,
      isLoaded: current.isLoaded,
    );
  }

  Future<void> _load() async {
    var loaded = const SpawnPreferencesState(isLoaded: true);
    try {
      final prefs = await SharedPreferences.getInstance();
      final raw = prefs.getString(storageKey);
      if (raw != null && raw.isNotEmpty) {
        final decoded = jsonDecode(raw);
        if (decoded is Map) {
          loaded = SpawnPreferencesState.fromJson(
            Map<String, dynamic>.from(decoded),
            isLoaded: true,
          );
        }
      }
    } catch (_) {}
    if (!mounted) return;
    for (final rec in _pendingRecords) {
      loaded = _applyRecord(
        loaded,
        workspaceId: rec.workspaceId,
        host: rec.host,
        agent: rec.agent,
        engineType: rec.engineType,
      );
    }
    _pendingRecords.clear();
    state = loaded;
  }

  String resolveDefaultAgent({
    String? workspaceId,
    String? workspaceDefaultAgent,
    List<String> availableAgents = const [],
  }) =>
      state.resolveDefaultAgent(
        workspaceId: workspaceId,
        workspaceDefaultAgent: workspaceDefaultAgent,
        availableAgents: availableAgents,
      );

  String resolveDefaultEngine({
    String? workspaceId,
    required bool supportsHeadless,
  }) =>
      state.resolveDefaultEngine(
        workspaceId: workspaceId,
        supportsHeadless: supportsHeadless,
      );

  String resolveDefaultHost({
    String? workspaceId,
    String? prefillHost,
    required List<String> availableHosts,
  }) =>
      state.resolveDefaultHost(
        workspaceId: workspaceId,
        prefillHost: prefillHost,
        availableHosts: availableHosts,
      );

  Future<void> recordSpawn({
    String? workspaceId,
    required String host,
    required String agent,
    required String engineType,
  }) async {
    if (!state.isLoaded) {
      _pendingRecords.add((
        workspaceId: workspaceId,
        host: host,
        agent: agent,
        engineType: engineType,
      ));
    }
    state = _applyRecord(
      state,
      workspaceId: workspaceId,
      host: host,
      agent: agent,
      engineType: engineType,
    );
    await _loadFuture;
    if (!mounted) return;
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setString(storageKey, jsonEncode(state.toJson()));
    } catch (_) {}
  }
}

final spawnPreferencesProvider =
    StateNotifierProvider<SpawnPreferencesNotifier, SpawnPreferencesState>(
  (ref) => SpawnPreferencesNotifier(),
);
