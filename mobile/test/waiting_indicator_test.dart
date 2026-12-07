import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/providers/workspace_providers.dart';
import 'package:ackbar_mobile/core/theme/app_colors.dart';
import 'package:ackbar_mobile/core/widgets/status_badge.dart';
import 'package:ackbar_mobile/features/attention/presentation/tablet_attention_detail_pane.dart';
import 'package:ackbar_mobile/features/fleet/presentation/fleet_session_card.dart';

class _TestFleetSessionsNotifier extends StateNotifier<List<Session>>
    implements FleetSessionsNotifier {
  _TestFleetSessionsNotifier(super.initial);

  @override
  dynamic noSuchMethod(Invocation invocation) => null;
}

Session _makeSession({
  required String id,
  required SessionState state,
  int runningSubagents = 0,
  String activity = '',
}) {
  final now = DateTime.now();
  return Session(
    id: id,
    agent: 'claude-code',
    host: 'local',
    nativeId: id,
    cwd: '/tmp/project',
    state: state,
    runningSubagents: runningSubagents,
    activity: activity,
    startedAt: now,
    lastEventAt: now,
    managed: true,
    engineType: 'headless',
    customTitle: 'Session $id',
  );
}

void main() {
  group('Session waiting background derivation', () {
    test('derives isWaitingBackground and effectiveBadgeStatus accurately', () {
      final waiting = _makeSession(
        id: 'wait-1',
        state: SessionState.idle,
        runningSubagents: 2,
      );
      final idle = _makeSession(
        id: 'idle-1',
        state: SessionState.idle,
        runningSubagents: 0,
      );
      final working = _makeSession(
        id: 'work-1',
        state: SessionState.working,
        runningSubagents: 2,
      );
      final ended = _makeSession(
        id: 'end-1',
        state: SessionState.ended,
        runningSubagents: 2,
      );

      expect(waiting.isWaitingBackground, isTrue);
      expect(waiting.effectiveBadgeStatus, AckbarSessionStatus.waiting);
      expect(waiting.displayActivity, 'Waiting on 2 background task(s)');
      expect(SessionState.idle.toBadgeStatus(), AckbarSessionStatus.idle);

      expect(idle.isWaitingBackground, isFalse);
      expect(idle.effectiveBadgeStatus, AckbarSessionStatus.idle);
      expect(idle.displayActivity, '');

      expect(working.isWaitingBackground, isFalse);
      expect(working.effectiveBadgeStatus, AckbarSessionStatus.working);

      expect(ended.isWaitingBackground, isFalse);
      expect(ended.effectiveBadgeStatus, AckbarSessionStatus.ended);
    });
  });

  group('StatusBadge.waiting', () {
    testWidgets('renders WAITING label and hourglass symbol with infoCyan',
        (tester) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: StatusBadge.waiting(),
          ),
        ),
      );

      expect(find.text('WAITING'), findsOneWidget);
      expect(find.text('⏳'), findsOneWidget);
      expect(AckbarSessionStatus.waiting.color, AppColors.infoCyan);
    });
  });

  group('Fleet & In-Progress providers with waiting sessions', () {
    test(
        'filteredSessionsProvider groups waiting under Working and excludes from Idle; inProgressSessionsProvider includes waiting',
        () {
      final sessions = [
        _makeSession(id: 'work-1', state: SessionState.working),
        _makeSession(
          id: 'wait-1',
          state: SessionState.idle,
          runningSubagents: 2,
        ),
        _makeSession(
          id: 'idle-1',
          state: SessionState.idle,
          runningSubagents: 0,
        ),
      ];

      final container = ProviderContainer(
        overrides: [
          fleetSessionsProvider
              .overrideWith((ref) => _TestFleetSessionsNotifier(sessions)),
          activeWorkspaceProvider.overrideWith((ref) => null),
        ],
      );
      addTearDown(container.dispose);

      // Working filter (index 1) includes working + waiting.
      container.read(fleetFilterIndexProvider.notifier).state = 1;
      final workingFiltered = container.read(filteredSessionsProvider);
      expect(
          workingFiltered.map((s) => s.id), containsAll(['work-1', 'wait-1']));
      expect(workingFiltered.map((s) => s.id), isNot(contains('idle-1')));

      // Idle filter (index 3) includes pure idle only.
      container.read(fleetFilterIndexProvider.notifier).state = 3;
      final idleFiltered = container.read(filteredSessionsProvider);
      expect(idleFiltered.map((s) => s.id), equals(['idle-1']));

      // inProgressSessionsProvider includes working + waiting.
      final inProgress = container.read(inProgressSessionsProvider);
      expect(inProgress.map((s) => s.id), containsAll(['work-1', 'wait-1']));
      expect(inProgress.map((s) => s.id), isNot(contains('idle-1')));
    });
  });

  group('FleetSessionCard waiting rendering', () {
    testWidgets('renders WAITING badge and fallback background task activity',
        (tester) async {
      final waiting = _makeSession(
        id: 'wait-card',
        state: SessionState.idle,
        runningSubagents: 2,
        activity: '',
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: FleetSessionCard(
              session: waiting,
              hosts: const [],
              onTap: (_) {},
            ),
          ),
        ),
      );

      expect(find.text('WAITING'), findsOneWidget);
      expect(find.text('⏳'), findsOneWidget);
      expect(find.text('Waiting on 2 background task(s)'), findsOneWidget);
      expect(find.byIcon(Icons.hourglass_top_rounded), findsOneWidget);
    });
  });

  group('TabletAttentionDetailPane waiting fallback rendering', () {
    testWidgets(
        'renders WAITING badge and fallback activity when activity is empty',
        (tester) async {
      final waiting = _makeSession(
        id: 'wait-attn',
        state: SessionState.idle,
        runningSubagents: 2,
        activity: '',
      );

      await tester.pumpWidget(
        ProviderScope(
          child: MaterialApp(
            home: Scaffold(
              body: TabletAttentionDetailPane(
                filterIndex: 1,
                selectedPending: null,
                selectedInProgress: waiting,
                selectedHistory: null,
              ),
            ),
          ),
        ),
      );

      expect(find.text('WAITING'), findsOneWidget);
      expect(find.text('Waiting on 2 background task(s)'), findsOneWidget);
      expect(find.byIcon(Icons.hourglass_top_rounded), findsOneWidget);
    });
  });
}
