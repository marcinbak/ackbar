import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../core/layout/responsive_breakpoints.dart';
import '../core/models/host.dart';
import '../core/models/plan.dart';
import '../core/models/session.dart';
import '../core/models/work_task.dart';
import '../core/providers/fleet_providers.dart';
import '../core/providers/workspace_providers.dart';
import '../core/services/app_lifecycle_sync_observer.dart';
import '../core/theme/app_colors.dart';
import '../core/widgets/ackbar_bottom_nav.dart';
import '../core/widgets/ackbar_nav_rail.dart';
import 'attention/presentation/attention_screen.dart';
import 'fleet/presentation/fleet_screen.dart';
import 'hosts/presentation/hosts_screen.dart';
import 'notes/presentation/notes_screen.dart';
import 'plans/presentation/plan_diff_viewer_modal.dart';
import 'plans/presentation/plans_screen.dart';
import 'tasks/presentation/deliverable_markdown_modal.dart';
import 'tasks/presentation/work_board_screen.dart';
import '../core/navigation/session_navigator.dart';

/// Root navigation shell managing bottom navigation state and preserved screens via IndexedStack.
class MainNavigationShell extends ConsumerStatefulWidget {
  final String? initialRoute;

  const MainNavigationShell({super.key, this.initialRoute});

  @override
  ConsumerState<MainNavigationShell> createState() =>
      _MainNavigationShellState();
}

class _MainNavigationShellState extends ConsumerState<MainNavigationShell>
    with WidgetsBindingObserver {
  static const List<Widget> _screens = [
    FleetScreen(),
    AttentionScreen(),
    WorkBoardScreen(),
    HostsScreen(),
    NotesScreen(),
  ];

  String? _pendingSessionId;
  String? _pendingTaskId;
  AppLifecycleSyncObserver? _lifecycleObserver;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _lifecycleObserver = AppLifecycleSyncObserver(
      refreshHosts: () => ref.read(hostsListProvider.notifier).refreshHosts(),
      refreshSessions: () =>
          ref.read(fleetSessionsProvider.notifier).refreshSessions(),
      refreshNodes: () async {
        await Future.wait([
          ref.read(fleetNodesProvider.notifier).refreshNodes(),
          ref
              .read(workspacesProvider.notifier)
              .refreshWorkspaces(coalesce: true),
        ]);
      },
      getHosts: () => ref.read(hostsListProvider),
    );
    _lifecycleObserver!.start();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(workspacesProvider.notifier).refreshWorkspaces(coalesce: true);
    });
    if (widget.initialRoute != null &&
        widget.initialRoute!.isNotEmpty &&
        widget.initialRoute != '/') {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _handleRouteString(widget.initialRoute!);
      });
    }
    final pending = ref.read(pendingDeepLinkProvider);
    if (pending != null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _consumePendingDeepLink(pending);
      });
    }
  }

  @override
  void dispose() {
    _lifecycleObserver?.dispose();
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  Future<bool> didPushRouteInformation(RouteInformation routeInformation) {
    final location = routeInformation.uri.toString();
    if (location.isNotEmpty && location != '/') {
      _handleRouteString(location);
      return Future.value(true);
    }
    return super.didPushRouteInformation(routeInformation);
  }

  @override
  Future<bool> didPushRoute(String route) {
    if (route.isNotEmpty && route != '/') {
      _handleRouteString(route);
      return Future.value(true);
    }
    return super.didPushRoute(route);
  }

  void _consumePendingDeepLink(PendingDeepLink event) {
    if (ref.read(pendingDeepLinkProvider) == event) {
      ref.read(pendingDeepLinkProvider.notifier).state = null;
    }
    _handleRouteString(event.route);
  }

  void _handleRouteString(String routeStr) {
    final uri = Uri.tryParse(routeStr);
    if (uri != null) {
      _handleDeepLinkUri(uri);
    }
  }

  void _handleDeepLinkUri(Uri uri) {
    String target = uri.host.toLowerCase();
    if (target.isEmpty || target == 'localhost') {
      if (uri.pathSegments.isNotEmpty) {
        target = uri.pathSegments.first.toLowerCase();
      } else {
        target = uri.path.replaceAll('/', '').toLowerCase();
      }
    }

    if (target == 'session') {
      final id = uri.queryParameters['id'] ?? uri.queryParameters['session_id'];
      ref.read(mainTabNavIndexProvider.notifier).state = 0;
      if (id != null && id.isNotEmpty) {
        _openSessionOrQueue(id);
      }
    } else if (target == 'attention') {
      final sessionId =
          uri.queryParameters['session_id'] ?? uri.queryParameters['id'];
      ref.read(mainTabNavIndexProvider.notifier).state = 1;
      if (sessionId != null && sessionId.isNotEmpty) {
        _openSessionOrQueue(sessionId);
      }
    } else if (target == 'task' || target == 'plan') {
      final id = uri.queryParameters['id'] ?? uri.queryParameters['task_id'];
      ref.read(mainTabNavIndexProvider.notifier).state = 2;
      if (id != null && id.isNotEmpty) {
        _openTaskOrQueue(id);
      }
    }
  }

  void _presentDeepLinkSession(Session target) {
    Navigator.of(context).popUntil((route) => route.isFirst);
    SessionNavigator.openSession(context, ref, target);
  }

  void _presentDeepLinkPlan(PlanDocument plan) {
    Navigator.of(context).popUntil((route) => route.isFirst);
    PlanDiffViewerModal.show(context, plan);
  }

  void _openSessionOrQueue(String sessionId) {
    final sessions = ref.read(fleetSessionsProvider);
    Session? matching;
    for (final s in sessions) {
      if (s.id == sessionId) {
        matching = s;
        break;
      }
    }
    if (matching != null) {
      _pendingSessionId = null;
      _presentDeepLinkSession(matching);
    } else {
      _pendingSessionId = sessionId;
    }
  }

  void _openTaskOrQueue(String taskId) {
    final plans = ref.read(plansListProvider);
    PlanDocument? matchingPlan;
    for (final p in plans) {
      if (p.id == taskId) {
        matchingPlan = p;
        break;
      }
    }
    if (matchingPlan != null) {
      _pendingTaskId = null;
      _presentDeepLinkPlan(matchingPlan);
      return;
    }

    final tasks = ref.read(tasksProvider);
    WorkTask? matchingTask;
    for (final t in tasks) {
      if (t.id == taskId || t.externalRefs.any((r) => r.refKey == taskId)) {
        matchingTask = t;
        break;
      }
    }
    if (matchingTask != null) {
      _pendingTaskId = null;
      _handleOpenWorkTask(matchingTask);
    } else {
      _pendingTaskId = taskId;
    }
  }

  void _handleOpenWorkTask(WorkTask task) {
    if (task.deliverables.isNotEmpty) {
      final mdDeliv = task.deliverables
          .where((d) => d.isMarkdown || d.contentMd.isNotEmpty)
          .firstOrNull;
      if (mdDeliv != null) {
        Navigator.of(context).popUntil((route) => route.isFirst);
        DeliverableMarkdownModal.show(context, mdDeliv);
        return;
      }
    }
    if (task.workers.isNotEmpty) {
      final worker = task.workers.first;
      final allSessions = ref.read(fleetSessionsProvider);
      final match = allSessions
          .where((s) =>
              s.id == worker.sessionId ||
              (worker.sessionId.isNotEmpty && s.nativeId == worker.sessionId))
          .firstOrNull;
      if (match != null && !match.isEnded) {
        Navigator.of(context).popUntil((route) => route.isFirst);
        SessionNavigator.openSession(context, ref, match);
        return;
      }
      final targetSession = match ??
          Session(
            id: worker.sessionId.isNotEmpty
                ? worker.sessionId
                : 'worker-session',
            agent: worker.agent.isNotEmpty ? worker.agent : 'claude-code',
            host: worker.host.isNotEmpty ? worker.host : 'local',
            nativeId: worker.sessionId,
            cwd: worker.repoNodePath,
            state: SessionState.working,
            startedAt: worker.assignedAt,
            lastEventAt: DateTime.now(),
            managed: true,
            name: '${worker.agent} @ ${worker.host}',
          );
      Navigator.of(context).popUntil((route) => route.isFirst);
      SessionNavigator.openTranscript(context, targetSession,
          ref: ref, showOpenSessionAction: false);
      return;
    }
  }

  @override
  Widget build(BuildContext context) {
    ref.listen<PendingDeepLink?>(pendingDeepLinkProvider, (_, next) {
      if (next != null) {
        _consumePendingDeepLink(next);
      }
    });
    ref.listen<List<HostRecord>>(hostsListProvider, (_, __) {
      _lifecycleObserver?.checkProbeTimer();
    });
    final sessions = ref.watch(fleetSessionsProvider);
    final plans = ref.watch(plansListProvider);
    final tasks = ref.watch(tasksProvider);

    // Fulfill pending deep links if sessions/plans/tasks arrive or update
    if (_pendingSessionId != null) {
      for (final s in sessions) {
        if (s.id == _pendingSessionId) {
          final target = s;
          _pendingSessionId = null;
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted) {
              _presentDeepLinkSession(target);
            }
          });
          break;
        }
      }
    }

    if (_pendingTaskId != null) {
      for (final p in plans) {
        if (p.id == _pendingTaskId) {
          final target = p;
          _pendingTaskId = null;
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted) {
              _presentDeepLinkPlan(target);
            }
          });
          break;
        }
      }
      if (_pendingTaskId != null) {
        for (final t in tasks) {
          if (t.id == _pendingTaskId ||
              t.externalRefs.any((r) => r.refKey == _pendingTaskId)) {
            final target = t;
            _pendingTaskId = null;
            WidgetsBinding.instance.addPostFrameCallback((_) {
              if (mounted) {
                _handleOpenWorkTask(target);
              }
            });
            break;
          }
        }
      }
    }

    final currentIndex = ref.watch(mainTabNavIndexProvider);
    final attentionCount = ref.watch(attentionBadgeCountProvider);
    final plansCount = ref.watch(pendingPlansCountProvider);
    final hosts = ref.watch(hostsListProvider);
    final hostsCount = hosts.length;
    final hostsOnlineCount = hosts.where((h) => h.online).length;
    final isTablet = ResponsiveBreakpoints.isTablet(context);
    final stack = IndexedStack(
      index: currentIndex,
      children: _screens,
    );

    return Scaffold(
      backgroundColor: AppColors.background,
      resizeToAvoidBottomInset: !isTablet,
      body: isTablet
          ? Row(
              children: [
                AckbarNavRail(
                  currentIndex: currentIndex,
                  onTap: (index) =>
                      ref.read(mainTabNavIndexProvider.notifier).state = index,
                  attentionCount: attentionCount,
                  plansCount: plansCount,
                  hostsCount: hostsCount,
                  hostsOnlineCount: hostsOnlineCount,
                ),
                Expanded(child: stack),
              ],
            )
          : stack,
      bottomNavigationBar: isTablet
          ? null
          : AckbarBottomNav(
              currentIndex: currentIndex,
              onTap: (index) {
                ref.read(mainTabNavIndexProvider.notifier).state = index;
              },
              attentionCount: attentionCount,
              plansCount: plansCount,
              hostsCount: hostsCount,
              hostsOnlineCount: hostsOnlineCount,
            ),
    );
  }
}
