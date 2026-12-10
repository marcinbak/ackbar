import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../../core/models/host.dart';
import '../../../core/models/session.dart';
import '../../../core/models/workspace.dart';
import '../../../core/providers/fleet_providers.dart';
import '../../../core/providers/spawn_preferences_provider.dart';
import '../../../core/providers/workspace_providers.dart';
import '../../../core/theme/app_colors.dart';
import '../../../core/theme/app_spacing.dart';
import '../../../core/theme/app_typography.dart';
import '../../../core/widgets/adaptive_side_sheet.dart';
import '../../../core/widgets/agent_logo.dart';
import '../../../core/navigation/session_navigator.dart';

/// Modal bottom sheet for configuring and spawning a new agent session on a supervised host.
class NewSessionSheet extends ConsumerStatefulWidget {
  final String? prefillCwd;
  final String? prefillFolder;
  final String? prefillHost;
  final String? initialNodePath;
  final String? initialWorkspaceId;
  final String? initialProjectId;
  final String? initialSubprojectId;

  const NewSessionSheet({
    super.key,
    this.prefillCwd,
    this.prefillFolder,
    this.prefillHost,
    this.initialNodePath,
    this.initialWorkspaceId,
    this.initialProjectId,
    this.initialSubprojectId,
  });

  static Future<Session?> show(
    BuildContext context, {
    String? prefillCwd,
    String? prefillFolder,
    String? prefillHost,
    String? initialNodePath,
    String? initialWorkspaceId,
    String? initialProjectId,
    String? initialSubprojectId,
  }) {
    return AdaptiveSideSheet.show<Session>(
      context,
      builder: (context) => NewSessionSheet(
        prefillCwd: prefillCwd,
        prefillFolder: prefillFolder,
        prefillHost: prefillHost,
        initialNodePath: initialNodePath,
        initialWorkspaceId: initialWorkspaceId,
        initialProjectId: initialProjectId,
        initialSubprojectId: initialSubprojectId,
      ),
    );
  }

  @override
  ConsumerState<NewSessionSheet> createState() => _NewSessionSheetState();
}

class _NewSessionSheetState extends ConsumerState<NewSessionSheet> {
  final _formKey = GlobalKey<FormState>();
  late final TextEditingController _cwdController;
  late final TextEditingController _titleController;
  late final TextEditingController _promptController;
  late final TextEditingController _groupController;

  String _selectedAgent = 'claude-code';
  String _selectedHost = 'local';
  String _engineType = 'headless';
  String? _selectedWorkspaceId;
  String? _selectedProjectId;
  String? _selectedSubprojectId;
  bool _hierarchyInitialized = false;
  bool _defaultsInitialized = false;
  String? _lastDefaultsWorkspaceId;
  bool _agentManuallySelected = false;
  bool _engineManuallySelected = false;
  bool _hostManuallySelected = false;
  bool _showAdvanced = false;
  bool _isLaunching = false;
  String? _errorMessage;

  bool _supportsHeadlessFor(String agent) =>
      agent == 'claude-code' || agent == 'antigravity' || agent == 'grok';

  bool get _supportsHeadless => _supportsHeadlessFor(_selectedAgent);

  static const List<Map<String, String>> _defaultAgents = [
    {
      'id': 'claude-code',
      'name': 'Claude Code',
      'desc': 'Anthropic Opus / Sonnet'
    },
    {
      'id': 'antigravity',
      'name': 'Antigravity',
      'desc': 'Google Gemini Coding Agent'
    },
    {'id': 'codex', 'name': 'Codex', 'desc': 'OpenAI Codex Engine'},
    {'id': 'grok', 'name': 'Grok', 'desc': 'xAI Grok Build Engine'},
  ];

  @override
  void initState() {
    super.initState();
    final initialCwd = widget.prefillCwd ?? '';
    final initialGroup = widget.initialNodePath ?? widget.prefillFolder ?? '';
    _cwdController = TextEditingController(text: initialCwd);
    _titleController = TextEditingController();
    _promptController = TextEditingController();
    _groupController = TextEditingController(text: initialGroup);
    if (initialCwd.isNotEmpty) {
      _showAdvanced = true;
    }

    if (widget.prefillHost != null && widget.prefillHost!.isNotEmpty) {
      _selectedHost = widget.prefillHost!;
    }
  }

  @override
  void dispose() {
    _cwdController.dispose();
    _titleController.dispose();
    _promptController.dispose();
    _groupController.dispose();
    super.dispose();
  }

  ({Workspace? ws, WorkspaceProject? proj, WorkspaceSubproject? sub})
      _resolveCurrentSelection(List<Workspace> workspaces) {
    Workspace? ws;
    if (_selectedWorkspaceId != null && _selectedWorkspaceId!.isNotEmpty) {
      for (final w in workspaces) {
        if (w.id == _selectedWorkspaceId) {
          ws = w;
          break;
        }
      }
    }
    WorkspaceProject? proj;
    if (ws != null &&
        _selectedProjectId != null &&
        _selectedProjectId!.isNotEmpty) {
      for (final p in ws.projects) {
        if (p.id == _selectedProjectId) {
          proj = p;
          break;
        }
      }
    }
    WorkspaceSubproject? sub;
    if (proj != null &&
        _selectedSubprojectId != null &&
        _selectedSubprojectId!.isNotEmpty) {
      for (final s in proj.subprojects) {
        if (s.id == _selectedSubprojectId) {
          sub = s;
          break;
        }
      }
    }
    return (ws: ws, proj: proj, sub: sub);
  }

  bool get _hasSelectedHierarchy =>
      (_selectedWorkspaceId?.isNotEmpty ?? false) ||
      (_selectedProjectId?.isNotEmpty ?? false) ||
      (_selectedSubprojectId?.isNotEmpty ?? false);

  List<Map<String, String>> _resolveActiveAgents(
    AsyncValue<List<Map<String, dynamic>>> discoveryAsync,
  ) {
    if (discoveryAsync.hasValue &&
        discoveryAsync.value != null &&
        discoveryAsync.value!.isNotEmpty) {
      final installedRaw =
          discoveryAsync.value!.where((d) => d['installed'] == true).toList();
      final installedMap = <String, Map<String, String>>{};
      for (final raw in installedRaw) {
        final id = raw['agent']?.toString() ?? '';
        if (id.isEmpty) continue;
        final defaultMatch = _defaultAgents.firstWhere(
          (a) => a['id'] == id,
          orElse: () => {
            'id': id,
            'name': raw['display_name']?.toString() ?? id,
            'desc': 'Agent Engine',
          },
        );
        installedMap[id] = defaultMatch;
      }
      return installedMap.values.toList();
    }
    return _defaultAgents;
  }

  void _applyResolvedDefaults({
    required SpawnPreferencesState prefs,
    required Workspace? workspace,
    required List<HostRecord> hosts,
    required List<String> availableAgents,
  }) {
    final wsId = workspace?.id;
    if (!_hostManuallySelected) {
      _selectedHost = prefs.resolveDefaultHost(
        workspaceId: wsId,
        prefillHost: widget.prefillHost,
        availableHosts: hosts.map((h) => h.name).toList(),
      );
    }
    if (!_agentManuallySelected && availableAgents.isNotEmpty) {
      _selectedAgent = prefs.resolveDefaultAgent(
        workspaceId: wsId,
        workspaceDefaultAgent: workspace?.defaultAgent,
        availableAgents: availableAgents,
      );
    }
    if (!_engineManuallySelected) {
      _engineType = prefs.resolveDefaultEngine(
        workspaceId: wsId,
        supportsHeadless: _supportsHeadless,
      );
    } else if (!_supportsHeadless && _engineType == 'headless') {
      _engineType = 'tmux';
    }
  }

  void _selectAgentManually(String agentId) {
    setState(() {
      _agentManuallySelected = true;
      _selectedAgent = agentId;
      if (!_supportsHeadless && _engineType == 'headless') {
        _engineType = 'tmux';
      } else if (!_engineManuallySelected) {
        _engineType = ref.read(spawnPreferencesProvider).resolveDefaultEngine(
              workspaceId: _selectedWorkspaceId,
              supportsHeadless: _supportsHeadless,
            );
      }
    });
  }

  void _onLaunch() async {
    final cwd = _cwdController.text.trim();
    final title = _titleController.text.trim();
    final prompt = _promptController.text.trim();
    final group = _groupController.text.trim();

    final workspaces = ref.read(workspacesProvider);
    final sel = _resolveCurrentSelection(workspaces);
    final effectiveGroup = workspaces.isEmpty ? group : '';
    final hasTarget = sel.ws != null ||
        sel.proj != null ||
        sel.sub != null ||
        effectiveGroup.isNotEmpty;

    if (!hasTarget && cwd.isEmpty) {
      setState(() {
        _showAdvanced = true;
        _errorMessage =
            'Select a workspace/project or enter a custom working directory.';
      });
      return;
    }

    if (_showAdvanced && !(_formKey.currentState?.validate() ?? true)) return;

    final resolvedNodePath = sel.ws != null
        ? [
            sel.ws!.name,
            if (sel.proj != null) sel.proj!.name,
            if (sel.sub != null) sel.sub!.name,
          ].join('/')
        : effectiveGroup;

    final messenger = ScaffoldMessenger.of(context);
    setState(() {
      _isLaunching = true;
      _errorMessage = null;
    });

    Map<String, dynamic>? result;
    try {
      final notifier = ref.read(fleetSessionsProvider.notifier);
      result = await notifier.spawnSession(
        hostName: _selectedHost,
        agent: _selectedAgent,
        cwd: cwd,
        name: title.isNotEmpty ? title : null,
        prompt: prompt.isNotEmpty ? prompt : null,
        nodePath: resolvedNodePath.isNotEmpty ? resolvedNodePath : null,
        workspaceId: sel.ws?.id,
        projectId: sel.proj?.id,
        subprojectId: sel.sub?.id,
        accountId: sel.ws?.agentAccounts[_selectedAgent],
        engineType: _engineType,
      );
    } catch (_) {
      result = null;
    }

    if (!mounted) return;

    if (result != null) {
      setState(() => _isLaunching = false);
      ref.read(spawnPreferencesProvider.notifier).recordSpawn(
            workspaceId: sel.ws?.id,
            host: _selectedHost,
            agent: _selectedAgent,
            engineType: _supportsHeadless ? _engineType : '',
          );

      Session? spawnedSession;
      if (result['session'] is Map<String, dynamic>) {
        spawnedSession =
            Session.fromJson(result['session'] as Map<String, dynamic>);
      } else {
        final resId = result['id']?.toString() ?? '';
        final resNativeId = result['session_id']?.toString() ?? '';
        final sessions = ref.read(fleetSessionsProvider);
        for (final s in sessions) {
          if ((resId.isNotEmpty && s.id == resId) ||
              (resNativeId.isNotEmpty && s.nativeId == resNativeId)) {
            spawnedSession = s;
            break;
          }
        }
      }

      if (spawnedSession != null &&
          (spawnedSession.host.isEmpty || spawnedSession.host == 'local') &&
          _selectedHost.isNotEmpty &&
          _selectedHost != 'local') {
        spawnedSession = spawnedSession.copyWith(host: _selectedHost);
      }

      final resolvedCwd = result['cwd']?.toString() ?? cwd;
      final fallbackNameBasis =
          resolvedCwd.isNotEmpty ? resolvedCwd : resolvedNodePath;
      spawnedSession ??= Session(
        id: result['id']?.toString() ??
            '$_selectedAgent-$_selectedHost-${result['session_id'] ?? ''}',
        nativeId: result['session_id']?.toString() ?? '',
        agent: _selectedAgent,
        cwd: resolvedCwd,
        nodePath: resolvedNodePath,
        workspaceId: sel.ws?.id ?? '',
        projectId: sel.proj?.id ?? '',
        subprojectId: sel.sub?.id ?? '',
        name: title.isNotEmpty
            ? title
            : fallbackNameBasis
                    .split('/')
                    .where((p) => p.isNotEmpty)
                    .lastOrNull ??
                _selectedAgent,
        host: _selectedHost.isNotEmpty ? _selectedHost : 'local',
        engineType: _engineType,
        state: _engineType == 'headless'
            ? SessionState.idle
            : SessionState.working,
        managed: true,
        startedAt: DateTime.now(),
        lastEventAt: DateTime.now(),
      );

      messenger.showSnackBar(
        SnackBar(
          content: Text('🚀 Session spawned on $_selectedHost'),
          backgroundColor: AppColors.statusEmerald,
          behavior: SnackBarBehavior.floating,
        ),
      );

      final nav = Navigator.of(context);
      final canPopSheet = nav.canPop();
      final navContext = nav.context;
      if (spawnedSession.isUnread) {
        ref
            .read(fleetSessionsProvider.notifier)
            .markSessionRead(spawnedSession.id, spawnedSession.host);
      }
      nav.pop(spawnedSession);
      if (canPopSheet && navContext.mounted) {
        SessionNavigator.openSession(navContext, null, spawnedSession);
      }
    } else {
      setState(() {
        _isLaunching = false;
        _errorMessage =
            'Failed to launch session on $_selectedHost. Check daemon connection and directory path.';
      });
      messenger.showSnackBar(
        SnackBar(
          content: Text(
              'Failed to spawn session on $_selectedHost. Check connection.'),
          backgroundColor: AppColors.statusCoral,
          behavior: SnackBarBehavior.floating,
        ),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final hosts = ref.watch(hostsListProvider);
    final knownPaths = ref.watch(knownProjectPathsProvider);
    final workspaces = ref.watch(workspacesProvider);
    final activeWorkspace = ref.watch(activeWorkspaceProvider);
    final spawnPrefs = ref.watch(spawnPreferencesProvider);

    if (!_hierarchyInitialized && workspaces.isNotEmpty) {
      final resolved = resolveWorkspaceHierarchyTarget(
        workspaces,
        activeWorkspace?.id,
        nodePath: widget.initialNodePath ?? widget.prefillFolder,
        workspaceId: widget.initialWorkspaceId,
        projectId: widget.initialProjectId,
        subprojectId: widget.initialSubprojectId,
      );
      _selectedWorkspaceId =
          resolved.workspaceId.isNotEmpty ? resolved.workspaceId : null;
      _selectedProjectId =
          resolved.projectId.isNotEmpty ? resolved.projectId : null;
      _selectedSubprojectId =
          resolved.subprojectId.isNotEmpty ? resolved.subprojectId : null;
      _hierarchyInitialized = true;
    }

    final selection = _resolveCurrentSelection(workspaces);
    final selectedWs = selection.ws;
    final selectedProj = selection.proj;
    final selectedSub = selection.sub;
    _selectedWorkspaceId = selectedWs?.id;
    _selectedProjectId = selectedProj?.id;
    _selectedSubprojectId = selectedSub?.id;

    if (!_defaultsInitialized || _lastDefaultsWorkspaceId != selectedWs?.id) {
      final preHostDiscovery =
          ref.read(hostAgentDiscoveryProvider(_selectedHost));
      final initialAgents =
          _resolveActiveAgents(preHostDiscovery).map((a) => a['id']!).toList();
      _applyResolvedDefaults(
        prefs: spawnPrefs,
        workspace: selectedWs,
        hosts: hosts,
        availableAgents: initialAgents,
      );
      _defaultsInitialized = true;
      _lastDefaultsWorkspaceId = selectedWs?.id;
    }

    // Ensure selected host is valid and normalized case-insensitively before watching discovery
    if (hosts.isNotEmpty) {
      final target = _selectedHost.toLowerCase();
      final matching = hosts.where((h) =>
          h.name.toLowerCase() == target ||
          h.url.toLowerCase().contains(target));
      if (matching.isNotEmpty) {
        _selectedHost = matching.first.name;
      } else {
        _selectedHost = hosts.first.name;
      }
    }

    ref.listen<SpawnPreferencesState>(spawnPreferencesProvider, (prev, next) {
      if (!mounted || prev == next) return;
      final disc = ref.read(hostAgentDiscoveryProvider(_selectedHost));
      final agents = _resolveActiveAgents(disc).map((a) => a['id']!).toList();
      final ws = _resolveCurrentSelection(ref.read(workspacesProvider)).ws;
      setState(() {
        _applyResolvedDefaults(
          prefs: next,
          workspace: ws,
          hosts: ref.read(hostsListProvider),
          availableAgents: agents,
        );
      });
    });

    ref.listen<List<HostRecord>>(hostsListProvider, (prev, next) {
      if (!mounted || _hostManuallySelected || next.isEmpty) return;
      final ws = _resolveCurrentSelection(ref.read(workspacesProvider)).ws;
      final prefs = ref.read(spawnPreferencesProvider);
      final resolvedHost = prefs.resolveDefaultHost(
        workspaceId: ws?.id,
        prefillHost: widget.prefillHost,
        availableHosts: next.map((h) => h.name).toList(),
      );
      if (resolvedHost != _selectedHost) {
        setState(() {
          _selectedHost = resolvedHost;
        });
      }
    });

    ref.listen<AsyncValue<List<Map<String, dynamic>>>>(
      hostAgentDiscoveryProvider(_selectedHost),
      (prev, next) {
        if (!mounted || next.isLoading || !next.hasValue) return;
        final agents = _resolveActiveAgents(next).map((a) => a['id']!).toList();
        if (agents.isEmpty) return;
        final ws = _resolveCurrentSelection(ref.read(workspacesProvider)).ws;
        final prefs = ref.read(spawnPreferencesProvider);
        setState(() {
          if (!_agentManuallySelected) {
            _selectedAgent = prefs.resolveDefaultAgent(
              workspaceId: ws?.id,
              workspaceDefaultAgent: ws?.defaultAgent,
              availableAgents: agents,
            );
          } else if (!agents.contains(_selectedAgent)) {
            _selectedAgent =
                agents.contains('claude-code') ? 'claude-code' : agents.first;
          }
          if (!_engineManuallySelected) {
            _engineType = prefs.resolveDefaultEngine(
              workspaceId: ws?.id,
              supportsHeadless: _supportsHeadless,
            );
          } else if (!_supportsHeadless && _engineType == 'headless') {
            _engineType = 'tmux';
          }
        });
      },
    );

    final discoveryAsync = ref.watch(hostAgentDiscoveryProvider(_selectedHost));

    // Determine available installed agents on _selectedHost
    final activeAgents = _resolveActiveAgents(discoveryAsync);
    final isDetectingAgents = discoveryAsync.isLoading;

    // Auto-adjust selected agent if current selection is not installed on this host
    if (!isDetectingAgents &&
        activeAgents.isNotEmpty &&
        !activeAgents.any((a) => a['id'] == _selectedAgent)) {
      final availableIds = activeAgents.map((a) => a['id']!).toList();
      final nextAgent = !_agentManuallySelected
          ? spawnPrefs.resolveDefaultAgent(
              workspaceId: selectedWs?.id,
              workspaceDefaultAgent: selectedWs?.defaultAgent,
              availableAgents: availableIds,
            )
          : (availableIds.contains('claude-code')
              ? 'claude-code'
              : availableIds.first);
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _selectedAgent != nextAgent) {
          setState(() {
            _selectedAgent = nextAgent;
            if (!_engineManuallySelected) {
              _engineType =
                  ref.read(spawnPreferencesProvider).resolveDefaultEngine(
                        workspaceId: _selectedWorkspaceId,
                        supportsHeadless: _supportsHeadlessFor(nextAgent),
                      );
            } else if (!_supportsHeadlessFor(nextAgent) &&
                _engineType == 'headless') {
              _engineType = 'tmux';
            }
          });
        }
      });
    }

    return Container(
      decoration: const BoxDecoration(
        color: AppColors.background,
        borderRadius:
            BorderRadius.vertical(top: Radius.circular(AppSpacing.radiusXl)),
        border: Border(
          top: BorderSide(color: AppColors.outline, width: 1.5),
        ),
      ),
      padding: EdgeInsets.only(
        left: AppSpacing.lg,
        right: AppSpacing.lg,
        top: AppSpacing.md,
        bottom: MediaQuery.of(context).viewInsets.bottom + AppSpacing.xl,
      ),
      child: SingleChildScrollView(
        child: Form(
          key: _formKey,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Drag Handle
              Center(
                child: Container(
                  width: 36,
                  height: 4,
                  decoration: BoxDecoration(
                    color: AppColors.outline,
                    borderRadius: BorderRadius.circular(2),
                  ),
                ),
              ),
              AppSpacing.gapH12,

              // Header Row
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Row(
                    children: [
                      Container(
                        padding: const EdgeInsets.all(6),
                        decoration: BoxDecoration(
                          color: AppColors.infoCyan.withOpacity(0.12),
                          borderRadius: AppSpacing.roundedSm,
                          border: Border.all(
                              color: AppColors.infoCyan.withOpacity(0.3),
                              width: 1),
                        ),
                        child: const Icon(Icons.rocket_launch_rounded,
                            size: 16, color: AppColors.infoCyan),
                      ),
                      const SizedBox(width: 8),
                      Text(
                        'LAUNCH AGENT SESSION',
                        style: AppTypography.codeSm.copyWith(
                          color: AppColors.textPrimary,
                          fontWeight: FontWeight.w700,
                          letterSpacing: 0.8,
                        ),
                      ),
                    ],
                  ),
                  IconButton(
                    icon: const Icon(Icons.close_rounded,
                        size: 20, color: AppColors.textMuted),
                    onPressed: () => Navigator.of(context).pop(),
                  ),
                ],
              ),
              AppSpacing.gapH16,

              // Target Host Row (if multiple hosts or show host badge)
              if (hosts.length > 1) ...[
                Text('TARGET HOST',
                    style: AppTypography.codeXs.copyWith(
                        color: AppColors.textSecondary,
                        fontWeight: FontWeight.w700)),
                const SizedBox(height: 6),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12),
                  decoration: BoxDecoration(
                    color: AppColors.surface,
                    borderRadius: AppSpacing.roundedMd,
                    border:
                        Border.all(color: AppColors.outlineSubtle, width: 1),
                  ),
                  child: DropdownButtonHideUnderline(
                    child: DropdownButton<String>(
                      value: _selectedHost,
                      isExpanded: true,
                      dropdownColor: AppColors.surface,
                      items: hosts.map((h) {
                        return DropdownMenuItem<String>(
                          value: h.name,
                          child: Row(
                            children: [
                              Container(
                                width: 8,
                                height: 8,
                                decoration: BoxDecoration(
                                  color: h.online
                                      ? AppColors.statusEmerald
                                      : AppColors.statusCoral,
                                  shape: BoxShape.circle,
                                ),
                              ),
                              const SizedBox(width: 8),
                              Text(h.name,
                                  style: AppTypography.bodySmall
                                      .copyWith(color: AppColors.textPrimary)),
                              if (h.tailscaleIp.isNotEmpty) ...[
                                const SizedBox(width: 6),
                                Text('(${h.tailscaleIp})',
                                    style: AppTypography.codeXs.copyWith(
                                        color: AppColors.textMuted,
                                        fontSize: 10)),
                              ],
                            ],
                          ),
                        );
                      }).toList(),
                      onChanged: (val) {
                        if (val != null) {
                          setState(() {
                            _hostManuallySelected = true;
                            _selectedHost = val;
                          });
                        }
                      },
                    ),
                  ),
                ),
                AppSpacing.gapH16,
              ] else if (hosts.length == 1) ...[
                Row(
                  children: [
                    Text('TARGET HOST:',
                        style: AppTypography.codeXs.copyWith(
                            color: AppColors.textSecondary,
                            fontWeight: FontWeight.w700)),
                    const SizedBox(width: 8),
                    Container(
                      padding: const EdgeInsets.symmetric(
                          horizontal: 8, vertical: 2),
                      decoration: BoxDecoration(
                        color: AppColors.surface,
                        borderRadius: AppSpacing.roundedSm,
                        border: Border.all(
                            color: AppColors.outlineSubtle, width: 0.8),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Container(
                            width: 6,
                            height: 6,
                            decoration: BoxDecoration(
                              color: hosts.first.online
                                  ? AppColors.statusEmerald
                                  : AppColors.statusCoral,
                              shape: BoxShape.circle,
                            ),
                          ),
                          const SizedBox(width: 5),
                          Text(
                            hosts.first.name,
                            style: AppTypography.codeXs.copyWith(
                              color: AppColors.textPrimary,
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
                AppSpacing.gapH16,
              ],

              // Agent Selection
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text('SELECT AGENT',
                      style: AppTypography.codeXs.copyWith(
                          color: AppColors.textSecondary,
                          fontWeight: FontWeight.w700)),
                  if (isDetectingAgents)
                    Row(
                      children: [
                        const SizedBox(
                          width: 10,
                          height: 10,
                          child: CircularProgressIndicator(
                            strokeWidth: 1.5,
                            color: AppColors.infoCyan,
                          ),
                        ),
                        const SizedBox(width: 6),
                        Text(
                          'Detecting...',
                          style: AppTypography.codeXs.copyWith(
                            color: AppColors.textSecondary,
                            fontSize: 10,
                          ),
                        ),
                      ],
                    ),
                ],
              ),
              const SizedBox(height: 6),
              if (activeAgents.isEmpty)
                Container(
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: AppColors.statusCoral.withOpacity(0.08),
                    borderRadius: AppSpacing.roundedMd,
                    border: Border.all(
                      color: AppColors.statusCoral.withOpacity(0.3),
                    ),
                  ),
                  child: Row(
                    children: [
                      const Icon(Icons.warning_amber_rounded,
                          size: 16, color: AppColors.statusCoral),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          'No supported agents detected on $_selectedHost.',
                          style: AppTypography.codeXs.copyWith(
                            color: AppColors.statusCoral,
                          ),
                        ),
                      ),
                    ],
                  ),
                )
              else if (activeAgents.length > 3)
                LayoutBuilder(
                  builder: (context, constraints) {
                    final itemWidth = (constraints.maxWidth - 8) / 2;
                    return Wrap(
                      spacing: 8,
                      runSpacing: 8,
                      children: activeAgents.map((ag) {
                        final isSelected = _selectedAgent == ag['id'];
                        return SizedBox(
                          width: itemWidth,
                          child: InkWell(
                            onTap: () => _selectAgentManually(ag['id']!),
                            borderRadius: AppSpacing.roundedMd,
                            child: AnimatedContainer(
                              duration: const Duration(milliseconds: 150),
                              padding: const EdgeInsets.symmetric(
                                  vertical: 10, horizontal: 8),
                              decoration: BoxDecoration(
                                color: isSelected
                                    ? AppColors.infoCyan.withOpacity(0.12)
                                    : AppColors.surface,
                                borderRadius: AppSpacing.roundedMd,
                                border: Border.all(
                                  color: isSelected
                                      ? AppColors.infoCyan
                                      : AppColors.outlineSubtle,
                                  width: isSelected ? 1.5 : 1,
                                ),
                              ),
                              child: Row(
                                mainAxisAlignment: MainAxisAlignment.center,
                                children: [
                                  AgentLogo(agent: ag['id']!, size: 18),
                                  const SizedBox(width: 8),
                                  Flexible(
                                    child: Text(
                                      ag['name']!,
                                      style: AppTypography.codeXs.copyWith(
                                        fontSize: 11,
                                        color: isSelected
                                            ? AppColors.infoCyan
                                            : AppColors.textPrimary,
                                        fontWeight: isSelected
                                            ? FontWeight.w700
                                            : FontWeight.w500,
                                      ),
                                      textAlign: TextAlign.center,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        );
                      }).toList(),
                    );
                  },
                )
              else
                Row(
                  children: activeAgents.map((ag) {
                    final isSelected = _selectedAgent == ag['id'];
                    return Expanded(
                      child: Padding(
                        padding: const EdgeInsets.symmetric(horizontal: 3.0),
                        child: InkWell(
                          onTap: () => _selectAgentManually(ag['id']!),
                          borderRadius: AppSpacing.roundedMd,
                          child: AnimatedContainer(
                            duration: const Duration(milliseconds: 150),
                            padding: const EdgeInsets.symmetric(
                                vertical: 10, horizontal: 8),
                            decoration: BoxDecoration(
                              color: isSelected
                                  ? AppColors.infoCyan.withOpacity(0.12)
                                  : AppColors.surface,
                              borderRadius: AppSpacing.roundedMd,
                              border: Border.all(
                                color: isSelected
                                    ? AppColors.infoCyan
                                    : AppColors.outlineSubtle,
                                width: isSelected ? 1.5 : 1,
                              ),
                            ),
                            child: Column(
                              children: [
                                AgentLogo(agent: ag['id']!, size: 20),
                                const SizedBox(height: 6),
                                Text(
                                  ag['name']!,
                                  style: AppTypography.codeXs.copyWith(
                                    fontSize: 10.5,
                                    color: isSelected
                                        ? AppColors.infoCyan
                                        : AppColors.textPrimary,
                                    fontWeight: isSelected
                                        ? FontWeight.w700
                                        : FontWeight.w500,
                                  ),
                                  textAlign: TextAlign.center,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ],
                            ),
                          ),
                        ),
                      ),
                    );
                  }).toList(),
                ),
              AppSpacing.gapH16,

              if (workspaces.isNotEmpty) ...[
                Text('WORKSPACE',
                    style: AppTypography.codeXs.copyWith(
                        color: AppColors.textSecondary,
                        fontWeight: FontWeight.w700)),
                const SizedBox(height: 6),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12),
                  decoration: BoxDecoration(
                    color: AppColors.surface,
                    borderRadius: AppSpacing.roundedMd,
                    border:
                        Border.all(color: AppColors.outlineSubtle, width: 1),
                  ),
                  child: DropdownButtonHideUnderline(
                    child: DropdownButton<String>(
                      key: const Key('new_session_workspace_dropdown'),
                      value: selectedWs?.id ?? '',
                      isExpanded: true,
                      dropdownColor: AppColors.surface,
                      items: [
                        DropdownMenuItem<String>(
                          value: '',
                          child: Text('(Unassigned)',
                              style: AppTypography.bodySmall
                                  .copyWith(color: AppColors.textMuted)),
                        ),
                        ...workspaces.map((ws) {
                          return DropdownMenuItem<String>(
                            value: ws.id,
                            child: Text(ws.name,
                                style: AppTypography.bodySmall
                                    .copyWith(color: AppColors.textPrimary)),
                          );
                        }),
                      ],
                      onChanged: (val) {
                        setState(() {
                          _hierarchyInitialized = true;
                          _selectedWorkspaceId =
                              (val != null && val.isNotEmpty) ? val : null;
                          _selectedProjectId = null;
                          _selectedSubprojectId = null;
                          _groupController.clear();
                          _errorMessage = null;
                          final nextSel = _resolveCurrentSelection(workspaces);
                          _lastDefaultsWorkspaceId = nextSel.ws?.id;
                          _applyResolvedDefaults(
                            prefs: ref.read(spawnPreferencesProvider),
                            workspace: nextSel.ws,
                            hosts: hosts,
                            availableAgents:
                                activeAgents.map((a) => a['id']!).toList(),
                          );
                        });
                      },
                    ),
                  ),
                ),
                AppSpacing.gapH12,
                if (selectedWs != null) ...[
                  Text('PROJECT',
                      style: AppTypography.codeXs.copyWith(
                          color: AppColors.textSecondary,
                          fontWeight: FontWeight.w700)),
                  const SizedBox(height: 6),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 12),
                    decoration: BoxDecoration(
                      color: AppColors.surface,
                      borderRadius: AppSpacing.roundedMd,
                      border:
                          Border.all(color: AppColors.outlineSubtle, width: 1),
                    ),
                    child: DropdownButtonHideUnderline(
                      child: DropdownButton<String>(
                        key: const Key('new_session_project_dropdown'),
                        value: selectedProj?.id ?? '',
                        isExpanded: true,
                        dropdownColor: AppColors.surface,
                        items: [
                          DropdownMenuItem<String>(
                            value: '',
                            child: Text('(Workspace root)',
                                style: AppTypography.bodySmall
                                    .copyWith(color: AppColors.textMuted)),
                          ),
                          ...selectedWs.projects.map((proj) {
                            return DropdownMenuItem<String>(
                              value: proj.id,
                              child: Text(proj.name,
                                  style: AppTypography.bodySmall
                                      .copyWith(color: AppColors.textPrimary)),
                            );
                          }),
                        ],
                        onChanged: (val) {
                          setState(() {
                            _selectedProjectId =
                                (val != null && val.isNotEmpty) ? val : null;
                            _selectedSubprojectId = null;
                            _errorMessage = null;
                          });
                        },
                      ),
                    ),
                  ),
                  AppSpacing.gapH12,
                ],
                if (selectedProj != null &&
                    selectedProj.subprojects.isNotEmpty) ...[
                  Text('SUBPROJECT (OPTIONAL)',
                      style: AppTypography.codeXs.copyWith(
                          color: AppColors.textSecondary,
                          fontWeight: FontWeight.w700)),
                  const SizedBox(height: 6),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 12),
                    decoration: BoxDecoration(
                      color: AppColors.surface,
                      borderRadius: AppSpacing.roundedMd,
                      border:
                          Border.all(color: AppColors.outlineSubtle, width: 1),
                    ),
                    child: DropdownButtonHideUnderline(
                      child: DropdownButton<String>(
                        key: const Key('new_session_subproject_dropdown'),
                        value: selectedSub?.id ?? '',
                        isExpanded: true,
                        dropdownColor: AppColors.surface,
                        items: [
                          DropdownMenuItem<String>(
                            value: '',
                            child: Text('(Project root)',
                                style: AppTypography.bodySmall
                                    .copyWith(color: AppColors.textMuted)),
                          ),
                          ...selectedProj.subprojects.map((sub) {
                            return DropdownMenuItem<String>(
                              value: sub.id,
                              child: Text(sub.name,
                                  style: AppTypography.bodySmall
                                      .copyWith(color: AppColors.textPrimary)),
                            );
                          }),
                        ],
                        onChanged: (val) {
                          setState(() {
                            _selectedSubprojectId =
                                (val != null && val.isNotEmpty) ? val : null;
                            _errorMessage = null;
                          });
                        },
                      ),
                    ),
                  ),
                  AppSpacing.gapH12,
                ],
                AppSpacing.gapH4,
              ],

              // Engine Type Toggle (Tmux vs Headless)
              Text('EXECUTION ENGINE',
                  style: AppTypography.codeXs.copyWith(
                      color: AppColors.textSecondary,
                      fontWeight: FontWeight.w700)),
              const SizedBox(height: 6),
              Row(
                children: [
                  Expanded(
                    child: InkWell(
                      onTap: () => setState(() {
                        _engineManuallySelected = true;
                        _engineType = 'tmux';
                      }),
                      borderRadius: AppSpacing.roundedMd,
                      child: Container(
                        padding: const EdgeInsets.symmetric(
                            vertical: 8, horizontal: 10),
                        decoration: BoxDecoration(
                          color: _engineType == 'tmux'
                              ? AppColors.infoCyan.withOpacity(0.12)
                              : AppColors.surface,
                          borderRadius: AppSpacing.roundedMd,
                          border: Border.all(
                            color: _engineType == 'tmux'
                                ? AppColors.infoCyan
                                : AppColors.outlineSubtle,
                            width: _engineType == 'tmux' ? 1.5 : 1,
                          ),
                        ),
                        child: Row(
                          mainAxisAlignment: MainAxisAlignment.center,
                          children: [
                            Icon(Icons.terminal_rounded,
                                size: 16,
                                color: _engineType == 'tmux'
                                    ? AppColors.infoCyan
                                    : AppColors.textMuted),
                            const SizedBox(width: 6),
                            Text(
                              'TMUX (Live PTY)',
                              style: AppTypography.codeXs.copyWith(
                                color: _engineType == 'tmux'
                                    ? AppColors.infoCyan
                                    : AppColors.textPrimary,
                                fontWeight: _engineType == 'tmux'
                                    ? FontWeight.w700
                                    : FontWeight.w500,
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Opacity(
                      opacity: _supportsHeadless ? 1.0 : 0.4,
                      child: InkWell(
                        onTap: _supportsHeadless
                            ? () => setState(() {
                                  _engineManuallySelected = true;
                                  _engineType = 'headless';
                                })
                            : null,
                        borderRadius: AppSpacing.roundedMd,
                        child: Container(
                          padding: const EdgeInsets.symmetric(
                              vertical: 8, horizontal: 10),
                          decoration: BoxDecoration(
                            color: _engineType == 'headless'
                                ? AppColors.infoCyan.withOpacity(0.12)
                                : AppColors.surface,
                            borderRadius: AppSpacing.roundedMd,
                            border: Border.all(
                              color: _engineType == 'headless'
                                  ? AppColors.infoCyan
                                  : AppColors.outlineSubtle,
                              width: _engineType == 'headless' ? 1.5 : 1,
                            ),
                          ),
                          child: Row(
                            mainAxisAlignment: MainAxisAlignment.center,
                            children: [
                              Icon(Icons.chat_bubble_outline_rounded,
                                  size: 16,
                                  color: _engineType == 'headless'
                                      ? AppColors.infoCyan
                                      : AppColors.textMuted),
                              const SizedBox(width: 6),
                              Text(
                                'HEADLESS (Chat)',
                                style: AppTypography.codeXs.copyWith(
                                  color: _engineType == 'headless'
                                      ? AppColors.infoCyan
                                      : AppColors.textPrimary,
                                  fontWeight: _engineType == 'headless'
                                      ? FontWeight.w700
                                      : FontWeight.w500,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ),
                ],
              ),
              AppSpacing.gapH12,

              // Advanced / Optional toggle
              InkWell(
                onTap: () => setState(() => _showAdvanced = !_showAdvanced),
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 4.0),
                  child: Row(
                    children: [
                      Icon(
                        _showAdvanced
                            ? Icons.expand_less_rounded
                            : Icons.expand_more_rounded,
                        size: 18,
                        color: AppColors.textMuted,
                      ),
                      const SizedBox(width: 4),
                      Text(
                        _showAdvanced
                            ? 'HIDE ADVANCED OPTIONS'
                            : 'ADVANCED (Custom Directory, Title, Prompt)',
                        style: AppTypography.codeXs
                            .copyWith(color: AppColors.textMuted, fontSize: 10),
                      ),
                    ],
                  ),
                ),
              ),

              if (_showAdvanced) ...[
                AppSpacing.gapH12,
                Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    Text('CUSTOM WORKING DIRECTORY (OPTIONAL)',
                        style: AppTypography.codeXs.copyWith(
                            color: AppColors.textSecondary,
                            fontWeight: FontWeight.w700)),
                    if (_cwdController.text.isNotEmpty)
                      InkWell(
                        onTap: () => setState(() => _cwdController.clear()),
                        child: Text('CLEAR',
                            style: AppTypography.codeXs.copyWith(
                                color: AppColors.infoCyan, fontSize: 10)),
                      ),
                  ],
                ),
                const SizedBox(height: 6),
                TextFormField(
                  key: const Key('new_session_cwd_input'),
                  controller: _cwdController,
                  style: AppTypography.bodySmall.copyWith(
                      color: AppColors.textPrimary, fontFamily: 'monospace'),
                  validator: (val) {
                    final hasTarget = _hasSelectedHierarchy ||
                        (workspaces.isEmpty &&
                            _groupController.text.trim().isNotEmpty);
                    if (!hasTarget && (val == null || val.trim().isEmpty)) {
                      return 'Select a workspace/project or enter a custom working directory.';
                    }
                    return null;
                  },
                  decoration: InputDecoration(
                    hintText: 'Managed workspace (auto)',
                    hintStyle: AppTypography.bodySmall
                        .copyWith(color: AppColors.textMuted),
                    isDense: true,
                    prefixIcon: const Icon(Icons.folder_open_rounded,
                        size: 18, color: AppColors.infoCyan),
                    suffixIcon: _cwdController.text.isNotEmpty
                        ? IconButton(
                            icon: const Icon(Icons.clear_rounded,
                                size: 16, color: AppColors.textMuted),
                            onPressed: () =>
                                setState(() => _cwdController.clear()),
                          )
                        : null,
                  ),
                ),
                if (knownPaths.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  SizedBox(
                    height: 28,
                    child: ListView.separated(
                      scrollDirection: Axis.horizontal,
                      itemCount: knownPaths.length,
                      separatorBuilder: (_, __) => const SizedBox(width: 6),
                      itemBuilder: (context, idx) {
                        final path = knownPaths[idx];
                        final basename = path
                                .split('/')
                                .where((p) => p.isNotEmpty)
                                .lastOrNull ??
                            path;
                        return ActionChip(
                          label: Text(basename,
                              style: AppTypography.codeXs.copyWith(
                                  fontSize: 10,
                                  color: AppColors.textSecondary)),
                          backgroundColor: AppColors.surfaceHighlight,
                          side: const BorderSide(
                              color: AppColors.outlineSubtle, width: 0.8),
                          padding: const EdgeInsets.symmetric(horizontal: 4),
                          onPressed: () {
                            setState(() {
                              _cwdController.text = path;
                            });
                          },
                        );
                      },
                    ),
                  ),
                ],
                AppSpacing.gapH12,
                Text('SESSION TITLE (OPTIONAL)',
                    style: AppTypography.codeXs
                        .copyWith(color: AppColors.textSecondary)),
                const SizedBox(height: 4),
                TextFormField(
                  controller: _titleController,
                  style: AppTypography.bodySmall,
                  decoration: const InputDecoration(
                    hintText: 'e.g. Refactor auth module',
                    isDense: true,
                  ),
                ),
                AppSpacing.gapH12,
                Text('INITIAL PROMPT (OPTIONAL)',
                    style: AppTypography.codeXs
                        .copyWith(color: AppColors.textSecondary)),
                const SizedBox(height: 4),
                TextFormField(
                  controller: _promptController,
                  maxLines: 2,
                  style: AppTypography.bodySmall,
                  decoration: const InputDecoration(
                    hintText: 'e.g. Inspect test failures and fix imports',
                    isDense: true,
                  ),
                ),
                if (workspaces.isEmpty) ...[
                  AppSpacing.gapH12,
                  Text('PROJECT GROUP (OPTIONAL)',
                      style: AppTypography.codeXs
                          .copyWith(color: AppColors.textSecondary)),
                  const SizedBox(height: 4),
                  TextFormField(
                    controller: _groupController,
                    style: AppTypography.bodySmall,
                    decoration: const InputDecoration(
                      hintText: 'e.g. Ackbar / Mobile',
                      isDense: true,
                    ),
                  ),
                ],
              ],
              AppSpacing.gapH20,

              if (_errorMessage != null) ...[
                Container(
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: AppColors.statusCoral.withOpacity(0.1),
                    borderRadius: AppSpacing.roundedMd,
                    border: Border.all(
                      color: AppColors.statusCoral.withOpacity(0.4),
                    ),
                  ),
                  child: Row(
                    children: [
                      const Icon(
                        Icons.error_outline_rounded,
                        size: 16,
                        color: AppColors.statusCoral,
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          _errorMessage!,
                          style: AppTypography.codeXs.copyWith(
                            color: AppColors.statusCoral,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
                AppSpacing.gapH12,
              ],

              // Launch Submit Button
              ElevatedButton(
                onPressed:
                    (_isLaunching || activeAgents.isEmpty) ? null : _onLaunch,
                style: ElevatedButton.styleFrom(
                  backgroundColor: AppColors.infoCyan,
                  foregroundColor: AppColors.terminalBlack,
                  padding: const EdgeInsets.symmetric(vertical: 14),
                  shape: RoundedRectangleBorder(
                      borderRadius: AppSpacing.roundedMd),
                ),
                child: _isLaunching
                    ? const SizedBox(
                        width: 18,
                        height: 18,
                        child: CircularProgressIndicator(
                            strokeWidth: 2, color: AppColors.terminalBlack),
                      )
                    : Row(
                        mainAxisAlignment: MainAxisAlignment.center,
                        children: [
                          const Icon(Icons.bolt_rounded, size: 18),
                          const SizedBox(width: 6),
                          Text(
                            'LAUNCH SESSION',
                            style: AppTypography.codeSm.copyWith(
                              fontWeight: FontWeight.w800,
                              color: AppColors.terminalBlack,
                              letterSpacing: 0.8,
                            ),
                          ),
                        ],
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
