import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:ackbar_mobile/core/providers/spawn_preferences_provider.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    SharedPreferences.setMockInitialValues({});
  });

  group('SpawnPreferencesState resolution', () {
    test(
        'resolveDefaultAgent prioritizes workspaceDefaultAgent over spawn history',
        () {
      const empty = SpawnPreferencesState();
      expect(
        empty.resolveDefaultAgent(
          workspaceId: 'ws1',
          workspaceDefaultAgent: 'grok',
          availableAgents: ['claude-code', 'antigravity', 'grok'],
        ),
        equals('grok'),
      );
      expect(
        empty.resolveDefaultAgent(
          workspaceId: 'ws1',
          availableAgents: ['antigravity', 'codex'],
        ),
        equals('antigravity'),
      );
      expect(
        empty.resolveDefaultAgent(
          workspaceId: 'ws1',
          availableAgents: ['claude-code', 'antigravity'],
        ),
        equals('claude-code'),
      );

      // Single workspace selection does not override explicit workspaceDefaultAgent.
      const oneSelect = SpawnPreferencesState(
        buckets: {
          'ws1': SpawnHistoryBucket(agents: ['antigravity']),
          SpawnPreferencesState.globalBucketKey: SpawnHistoryBucket(
            agents: ['codex', 'codex'],
          ),
        },
        isLoaded: true,
      );
      expect(
        oneSelect.resolveDefaultAgent(
          workspaceId: 'ws1',
          workspaceDefaultAgent: 'claude-code',
          availableAgents: ['claude-code', 'antigravity', 'codex'],
        ),
        equals('claude-code'),
      );
      // Without workspaceDefaultAgent, single workspace choice beats global.
      expect(
        oneSelect.resolveDefaultAgent(
          workspaceId: 'ws1',
          availableAgents: ['claude-code', 'antigravity', 'codex'],
        ),
        equals('antigravity'),
      );
      // Unseen workspace falls back to __global__ history.
      expect(
        oneSelect.resolveDefaultAgent(
          workspaceId: 'ws_other',
          availableAgents: ['claude-code', 'antigravity', 'codex'],
        ),
        equals('codex'),
      );

      // >= 2 selections in workspace do NOT override explicit workspaceDefaultAgent.
      const twoSelects = SpawnPreferencesState(
        buckets: {
          'ws1': SpawnHistoryBucket(agents: ['antigravity', 'antigravity']),
        },
        isLoaded: true,
      );
      expect(
        twoSelects.resolveDefaultAgent(
          workspaceId: 'ws1',
          workspaceDefaultAgent: 'claude-code',
          availableAgents: ['claude-code', 'antigravity'],
        ),
        equals('claude-code'),
      );

      // Without workspaceDefaultAgent, ties break by most recent entry.
      const tied = SpawnPreferencesState(
        buckets: {
          'ws1': SpawnHistoryBucket(
            agents: ['antigravity', 'grok', 'antigravity', 'grok'],
          ),
        },
        isLoaded: true,
      );
      expect(
        tied.resolveDefaultAgent(
          workspaceId: 'ws1',
          availableAgents: ['claude-code', 'antigravity', 'grok'],
        ),
        equals('grok'),
      );
      // Explicit workspaceDefaultAgent beats tied history too.
      expect(
        tied.resolveDefaultAgent(
          workspaceId: 'ws1',
          workspaceDefaultAgent: 'claude-code',
          availableAgents: ['claude-code', 'antigravity', 'grok'],
        ),
        equals('claude-code'),
      );

      // Unavailable workspaceDefaultAgent falls back to workspace history.
      expect(
        twoSelects.resolveDefaultAgent(
          workspaceId: 'ws1',
          workspaceDefaultAgent: 'grok',
          availableAgents: ['claude-code', 'antigravity'],
        ),
        equals('antigravity'),
      );

      // Unavailable learned agent is skipped cleanly.
      expect(
        twoSelects.resolveDefaultAgent(
          workspaceId: 'ws1',
          workspaceDefaultAgent: 'claude-code',
          availableAgents: ['claude-code', 'codex'],
        ),
        equals('claude-code'),
      );
    });

    test(
        'resolveDefaultEngine defaults to headless when supported and tmux when unsupported',
        () {
      const empty = SpawnPreferencesState();
      expect(
        empty.resolveDefaultEngine(workspaceId: 'ws1', supportsHeadless: true),
        equals('headless'),
      );
      expect(
        empty.resolveDefaultEngine(workspaceId: 'ws1', supportsHeadless: false),
        equals('tmux'),
      );

      const prefs = SpawnPreferencesState(
        buckets: {
          'ws1': SpawnHistoryBucket(engines: ['tmux', 'headless', 'tmux']),
          SpawnPreferencesState.globalBucketKey: SpawnHistoryBucket(
            engines: ['headless', 'tmux'],
          ),
        },
      );
      expect(
        prefs.resolveDefaultEngine(workspaceId: 'ws1', supportsHeadless: true),
        equals('tmux'),
      );
      // Global tie breaks by most recent ('tmux' at end).
      expect(
        prefs.resolveDefaultEngine(workspaceId: 'ws2', supportsHeadless: true),
        equals('tmux'),
      );
    });

    test(
        'resolveDefaultHost honors prefillHost, workspace history, global history, and first available',
        () {
      const prefs = SpawnPreferencesState(
        buckets: {
          'ws1': SpawnHistoryBucket(hosts: ['MacBook']),
          SpawnPreferencesState.globalBucketKey: SpawnHistoryBucket(
            hosts: ['Legion'],
          ),
        },
      );

      expect(
        prefs.resolveDefaultHost(
          workspaceId: 'ws1',
          prefillHost: 'legion',
          availableHosts: ['MacBook', 'Legion'],
        ),
        equals('Legion'),
      );
      expect(
        prefs.resolveDefaultHost(
          workspaceId: 'ws1',
          availableHosts: ['MacBook', 'Legion'],
        ),
        equals('MacBook'),
      );
      expect(
        prefs.resolveDefaultHost(
          workspaceId: 'ws2',
          availableHosts: ['MacBook', 'Legion'],
        ),
        equals('Legion'),
      );
      expect(
        const SpawnPreferencesState().resolveDefaultHost(
          workspaceId: 'ws2',
          availableHosts: ['MacBook', 'Legion'],
        ),
        equals('MacBook'),
      );
      expect(
        const SpawnPreferencesState().resolveDefaultHost(
          workspaceId: 'ws2',
          availableHosts: const [],
        ),
        equals('local'),
      );
    });
  });

  group('SpawnPreferencesNotifier persistence', () {
    test(
        'recordSpawn caps sliding window at 5 entries and persists JSON to SharedPreferences',
        () async {
      final container = ProviderContainer();
      addTearDown(container.dispose);
      final notifier = container.read(spawnPreferencesProvider.notifier);
      await notifier.ensureLoaded();

      final choices = [
        ('claude-code', 'headless', 'MacBook'),
        ('codex', 'tmux', 'Legion'),
        ('grok', 'headless', 'MacBook'),
        ('antigravity', 'headless', 'Legion'),
        ('antigravity', 'headless', 'Legion'),
        ('antigravity', 'headless', 'MacBook'),
      ];
      for (final (agent, engine, host) in choices) {
        await notifier.recordSpawn(
          workspaceId: 'ws_pers',
          host: host,
          agent: agent,
          engineType: engine,
        );
      }

      final state = container.read(spawnPreferencesProvider);
      expect(
        state.bucketFor('ws_pers')?.agents,
        equals(['codex', 'grok', 'antigravity', 'antigravity', 'antigravity']),
      );
      expect(
        state.globalBucket?.agents,
        equals(['codex', 'grok', 'antigravity', 'antigravity', 'antigravity']),
      );
      expect(state.bucketFor('ws_pers')?.hosts.length, equals(5));
      expect(state.bucketFor('ws_pers')?.engines.length, equals(5));

      final prefs = await SharedPreferences.getInstance();
      final savedRaw = prefs.getString(SpawnPreferencesNotifier.storageKey);
      expect(savedRaw, isNotNull);
      final decoded = jsonDecode(savedRaw!) as Map<String, dynamic>;
      expect(decoded.containsKey('ws_pers'), isTrue);
      expect(
        decoded.containsKey(SpawnPreferencesState.globalBucketKey),
        isTrue,
      );

      // Verify fresh provider instance restores persisted history.
      final container2 = ProviderContainer();
      addTearDown(container2.dispose);
      final notifier2 = container2.read(spawnPreferencesProvider.notifier);
      await notifier2.ensureLoaded();
      expect(
        notifier2.resolveDefaultAgent(
          workspaceId: 'ws_pers',
          workspaceDefaultAgent: 'claude-code',
          availableAgents: ['claude-code', 'antigravity', 'codex', 'grok'],
        ),
        equals('claude-code'),
      );
      expect(
        notifier2.resolveDefaultAgent(
          workspaceId: 'ws_pers',
          availableAgents: ['claude-code', 'antigravity', 'codex', 'grok'],
        ),
        equals('antigravity'),
      );
    });
  });
}
