import 'package:flutter/material.dart';

import 'headless_models.dart';
import '../theme/app_colors.dart';
import '../widgets/status_badge.dart';

/// Enum representing session lifecycle states
enum SessionState {
  unknown(0),
  working(1),
  blocked(2),
  idle(3),
  ended(4),
  failed(5);

  final int value;
  const SessionState(this.value);

  static SessionState fromInt(int val) {
    return SessionState.values.firstWhere(
      (s) => s.value == val,
      orElse: () => SessionState.unknown,
    );
  }

  static SessionState fromString(String str) {
    switch (str.toLowerCase()) {
      case 'working':
        return SessionState.working;
      case 'blocked':
        return SessionState.blocked;
      case 'idle':
        return SessionState.idle;
      case 'ended':
        return SessionState.ended;
      case 'failed':
        return SessionState.failed;
      default:
        return SessionState.unknown;
    }
  }

  String get label {
    switch (this) {
      case SessionState.working:
        return 'WORKING';
      case SessionState.blocked:
        return 'BLOCKED';
      case SessionState.idle:
        return 'IDLE';
      case SessionState.ended:
        return 'ENDED';
      case SessionState.failed:
        return 'FAILED';
      case SessionState.unknown:
        return 'UNKNOWN';
    }
  }

  AckbarSessionStatus toBadgeStatus() {
    switch (this) {
      case SessionState.working:
        return AckbarSessionStatus.working;
      case SessionState.blocked:
        return AckbarSessionStatus.blocked;
      case SessionState.idle:
        return AckbarSessionStatus.idle;
      case SessionState.ended:
        return AckbarSessionStatus.ended;
      case SessionState.failed:
        return AckbarSessionStatus.failed;
      case SessionState.unknown:
        return AckbarSessionStatus.unknown;
    }
  }
}

/// Block reason kind
enum BlockKind {
  permission,
  question,
  approval,
  rateLimit,
  auth,
  unknown;

  static BlockKind fromString(String? val) {
    if (val == null) return BlockKind.unknown;
    switch (val.toLowerCase()) {
      case 'permission':
        return BlockKind.permission;
      case 'question':
        return BlockKind.question;
      case 'approval':
        return BlockKind.approval;
      case 'rate_limit':
      case 'ratelimit':
        return BlockKind.rateLimit;
      case 'auth':
        return BlockKind.auth;
      default:
        return BlockKind.unknown;
    }
  }

  String get label {
    switch (this) {
      case BlockKind.permission:
        return 'PERMISSION';
      case BlockKind.question:
        return 'QUESTION';
      case BlockKind.approval:
        return 'APPROVAL';
      case BlockKind.rateLimit:
        return 'RATE LIMIT';
      case BlockKind.auth:
        return 'AUTH';
      case BlockKind.unknown:
        return 'BLOCKED';
    }
  }
}

class BlockedQuestion {
  final String question;
  final String? header;
  final List<String> options;
  final bool multiSelect;

  const BlockedQuestion({
    required this.question,
    this.header,
    this.options = const [],
    this.multiSelect = false,
  });

  factory BlockedQuestion.fromJson(Map<String, dynamic> json) {
    final opts = <String>[];
    if (json['options'] is List) {
      for (final o in (json['options'] as List)) {
        if (o is Map) {
          final label = o['label'] ?? o['text'] ?? o['title'];
          if (label != null && label.toString().isNotEmpty) {
            opts.add(label.toString());
          }
        } else if (o != null && o.toString().isNotEmpty) {
          opts.add(o.toString());
        }
      }
    }
    return BlockedQuestion(
      question: json['question']?.toString() ?? '',
      header: json['header']?.toString(),
      options: opts,
      multiSelect: json['multi_select'] == true ||
          json['multiSelect'] == true ||
          json['is_multi_select'] == true,
    );
  }

  Map<String, dynamic> toJson() => {
        'question': question,
        if (header != null && header!.isNotEmpty) 'header': header,
        if (options.isNotEmpty) 'options': options,
        if (multiSelect) 'multi_select': true,
      };
}

/// Information on why a session is blocked
class Blocked {
  final BlockKind kind;
  final String reason;
  final DateTime since;
  final String? question;
  final List<String> options;
  final List<BlockedQuestion> questions;
  final String? command;
  final DateTime? resetAt;
  final String? authTarget;
  final String? authKind;
  final String? authServer;
  final String? authUrl;
  final String? authHint;
  final String? flowId;
  final String? toolName;
  final String? requestId;

  const Blocked({
    required this.kind,
    required this.reason,
    required this.since,
    this.question,
    this.options = const [],
    this.questions = const [],
    this.command,
    this.resetAt,
    this.authTarget,
    this.authKind,
    this.authServer,
    this.authUrl,
    this.authHint,
    this.flowId,
    this.toolName,
    this.requestId,
  });

  bool get isQuestion =>
      kind == BlockKind.question || (question != null && question!.isNotEmpty);
  bool get isPermission =>
      kind == BlockKind.permission || (command != null && command!.isNotEmpty);
  bool get isAuth => kind == BlockKind.auth;

  factory Blocked.fromJson(Map<String, dynamic> json) {
    DateTime sinceDate;
    if (json['since'] != null) {
      sinceDate = DateTime.tryParse(json['since'].toString()) ?? DateTime.now();
    } else {
      sinceDate = DateTime.now();
    }

    DateTime? resetDate;
    if (json['reset_at'] != null) {
      resetDate = DateTime.tryParse(json['reset_at'].toString());
    }

    List<String> parsedOptions = [];
    if (json['options'] != null && json['options'] is List) {
      parsedOptions =
          (json['options'] as List).map((e) => e.toString()).toList();
    }

    final parsedQuestions = <BlockedQuestion>[];
    if (json['questions'] is List) {
      for (final q in (json['questions'] as List)) {
        if (q is Map) {
          parsedQuestions.add(
            BlockedQuestion.fromJson(Map<String, dynamic>.from(q)),
          );
        }
      }
    }

    return Blocked(
      kind: BlockKind.fromString(json['kind']?.toString()),
      reason: json['reason']?.toString() ?? '',
      since: sinceDate,
      question: json['question']?.toString(),
      options: parsedOptions,
      questions: parsedQuestions,
      command: json['command']?.toString(),
      resetAt: resetDate,
      authTarget: json['auth_target']?.toString(),
      authKind: json['auth_kind']?.toString(),
      authServer: json['auth_server']?.toString(),
      authUrl: json['auth_url']?.toString(),
      authHint: json['auth_hint']?.toString(),
      flowId: json['flow_id']?.toString(),
      toolName: json['tool_name']?.toString(),
      requestId: json['request_id']?.toString(),
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'kind': kind == BlockKind.rateLimit ? 'rate_limit' : kind.name,
      'reason': reason,
      'since': since.toIso8601String(),
      if (question != null) 'question': question,
      if (options.isNotEmpty) 'options': options,
      if (questions.isNotEmpty)
        'questions': questions.map((q) => q.toJson()).toList(),
      if (command != null) 'command': command,
      if (resetAt != null) 'reset_at': resetAt!.toIso8601String(),
      if (authTarget != null) 'auth_target': authTarget,
      if (authKind != null) 'auth_kind': authKind,
      if (authServer != null) 'auth_server': authServer,
      if (authUrl != null) 'auth_url': authUrl,
      if (authHint != null) 'auth_hint': authHint,
      if (flowId != null) 'flow_id': flowId,
      if (toolName != null) 'tool_name': toolName,
      if (requestId != null) 'request_id': requestId,
    };
  }

  Blocked copyWith({
    BlockKind? kind,
    String? reason,
    DateTime? since,
    String? question,
    List<String>? options,
    List<BlockedQuestion>? questions,
    String? command,
    DateTime? resetAt,
    String? authTarget,
    String? authKind,
    String? authServer,
    String? authUrl,
    String? authHint,
    String? flowId,
    String? toolName,
    String? requestId,
  }) {
    return Blocked(
      kind: kind ?? this.kind,
      reason: reason ?? this.reason,
      since: since ?? this.since,
      question: question ?? this.question,
      options: options ?? this.options,
      questions: questions ?? this.questions,
      command: command ?? this.command,
      resetAt: resetAt ?? this.resetAt,
      authTarget: authTarget ?? this.authTarget,
      authKind: authKind ?? this.authKind,
      authServer: authServer ?? this.authServer,
      authUrl: authUrl ?? this.authUrl,
      authHint: authHint ?? this.authHint,
      flowId: flowId ?? this.flowId,
      toolName: toolName ?? this.toolName,
      requestId: requestId ?? this.requestId,
    );
  }
}

/// Agent session model representing an active or historical agentic session
class Session {
  final String id;
  final String agent;
  final String host;
  final String nativeId;
  final String cwd;
  final List<String> roots;
  final String projectKey;
  final SessionState state;
  final Blocked? blocked;
  final String activity;
  final DateTime startedAt;
  final DateTime lastEventAt;
  final bool managed;
  final String tmuxName;
  final int pid;
  final bool archived;
  final String nodePath;
  final String workspaceId;
  final String projectId;
  final String subprojectId;
  final String name;
  final String entrypoint;
  final String kind;
  final String version;
  final int contextPct;
  final String gitBranch;
  final bool deleted;
  final String customTitle;
  final String aiTitle;
  final String aiDescription;
  final String firstPrompt;
  final String lastPrompt;
  final bool isUnread;
  final DateTime? lastStateChangeAt;
  final String engineType;
  final int runningSubagents;
  final String oldId;
  final bool isSupervisor;
  final String currentTaskId;
  final bool isDone;
  final bool isLater;
  final String gitRemote;
  final String model;
  final String resolvedModel;
  final String effort;
  final String resolvedEffort;
  final String permissionMode;
  final List<String> extraDirs;

  const Session({
    required this.id,
    required this.agent,
    required this.host,
    required this.nativeId,
    required this.cwd,
    this.roots = const [],
    this.projectKey = '',
    required this.state,
    this.blocked,
    this.activity = '',
    required this.startedAt,
    required this.lastEventAt,
    this.managed = false,
    this.tmuxName = '',
    this.pid = 0,
    this.archived = false,
    this.nodePath = '',
    this.workspaceId = '',
    this.projectId = '',
    this.subprojectId = '',
    this.name = '',
    this.entrypoint = '',
    this.kind = '',
    this.version = '',
    this.contextPct = 0,
    this.gitBranch = '',
    this.deleted = false,
    this.customTitle = '',
    this.aiTitle = '',
    this.aiDescription = '',
    this.firstPrompt = '',
    this.lastPrompt = '',
    this.isUnread = false,
    this.lastStateChangeAt,
    this.engineType = 'tmux',
    this.runningSubagents = 0,
    this.oldId = '',
    this.isSupervisor = false,
    this.currentTaskId = '',
    this.isDone = false,
    this.isLater = false,
    this.gitRemote = '',
    this.model = '',
    this.resolvedModel = '',
    this.effort = '',
    this.resolvedEffort = '',
    this.permissionMode = '',
    this.extraDirs = const [],
  });

  bool get isBlocked => state == SessionState.blocked || blocked != null;
  bool get isWorking => state == SessionState.working;
  bool get isIdle => state == SessionState.idle;
  bool get isWaitingBackground =>
      state == SessionState.idle && runningSubagents > 0;
  AckbarSessionStatus get effectiveBadgeStatus =>
      isWaitingBackground ? AckbarSessionStatus.waiting : state.toBadgeStatus();
  String get displayActivity => activity.isNotEmpty
      ? activity
      : (isWaitingBackground
          ? 'Waiting on $runningSubagents background task(s)'
          : '');
  bool get isEnded => state == SessionState.ended;
  bool get isHeadless => engineType == 'headless';

  /// High-priority resolved human-friendly session title
  String get displayTitle {
    if (customTitle.isNotEmpty) return customTitle;
    if (aiTitle.isNotEmpty) return aiTitle;
    if (name.isNotEmpty && name != agent && !name.startsWith('<')) return name;
    if (firstPrompt.isNotEmpty) {
      final firstLine = firstPrompt.split('\n').first.trim();
      if (firstLine.isNotEmpty) {
        return firstLine.length > 60
            ? '${firstLine.substring(0, 57)}...'
            : firstLine;
      }
    }
    if (nativeId.isNotEmpty) return '$agentDisplayName ($nativeId)';
    return '$agentDisplayName session';
  }

  /// Formatted agent provider name
  String get agentDisplayName {
    switch (agent.toLowerCase()) {
      case 'claude-code':
      case 'claude':
        return 'Claude Code';
      case 'antigravity':
      case 'gemini':
        return 'Antigravity';
      case 'codex':
      case 'openai-codex':
        return 'OpenAI Codex';
      case 'grok':
      case 'xai':
        return 'xAI Grok';
      default:
        return agent.isNotEmpty ? agent : 'Agent';
    }
  }

  /// Agent icon/symbol
  String get agentSymbol {
    switch (agent.toLowerCase()) {
      case 'claude-code':
      case 'claude':
        return '🤖';
      case 'antigravity':
      case 'gemini':
        return '✨';
      case 'codex':
      case 'openai-codex':
        return '⚡';
      case 'grok':
      case 'xai':
        return '𝕏';
      default:
        return '💻';
    }
  }

  /// Agent theme color
  Color get agentColor {
    switch (agent.toLowerCase()) {
      case 'claude-code':
      case 'claude':
        return const Color(0xFFD97706); // Warm Amber/Orange
      case 'antigravity':
      case 'gemini':
        return AppColors.infoCyan; // Cyan
      case 'codex':
      case 'openai-codex':
        return AppColors.statusEmerald; // Emerald
      case 'grok':
      case 'xai':
        return const Color(0xFFE5E7EB); // xAI Silver / Off-White
      default:
        return AppColors.textSecondary;
    }
  }

  /// Short host display tag (e.g. "@local", "@devbox")
  String get hostTag => host.startsWith('@') ? host : '@$host';

  /// Human-readable duration since last event or start
  String get timeElapsedFormatted {
    final now = DateTime.now();
    final duration = now.difference(
      startedAt.isBefore(lastEventAt) ? lastEventAt : startedAt,
    );
    if (duration.inMinutes < 1) {
      return '${duration.inSeconds}s ago';
    } else if (duration.inHours < 1) {
      return '${duration.inMinutes}m ago';
    } else if (duration.inDays < 1) {
      return '${duration.inHours}h ${duration.inMinutes % 60}m';
    } else {
      return '${duration.inDays}d ago';
    }
  }

  /// Project display name derived from projectKey or nodePath or directory
  String get projectDisplayName {
    if (projectKey.isNotEmpty) {
      final parts = projectKey.split('/');
      if (parts.isNotEmpty) return parts.last.replaceAll('.git', '').trim();
    }
    if (nodePath.isNotEmpty) {
      final parts = nodePath.split('/');
      if (parts.isNotEmpty) return parts.first.trim();
    }
    if (cwd.isNotEmpty) {
      final parts = cwd.split('/');
      if (parts.isNotEmpty && parts.last.isNotEmpty) return parts.last;
    }
    return 'Default Project';
  }

  factory Session.fromJson(Map<String, dynamic> json) {
    SessionState parseState(dynamic val) {
      if (val is int) return SessionState.fromInt(val);
      if (val is String) return SessionState.fromString(val);
      return SessionState.unknown;
    }

    DateTime parseDate(dynamic val) {
      if (val == null) return DateTime.now();
      return DateTime.tryParse(val.toString()) ?? DateTime.now();
    }

    List<String> parseStringList(dynamic val) {
      if (val is List) {
        return val.map((e) => e.toString()).toList();
      }
      return const [];
    }

    return Session(
      id: json['id']?.toString() ?? '',
      agent: json['agent']?.toString() ?? '',
      host: json['host']?.toString() ?? 'local',
      nativeId: json['native_id']?.toString() ?? '',
      cwd: json['cwd']?.toString() ?? '',
      roots: parseStringList(json['roots']),
      projectKey: json['project_key']?.toString() ?? '',
      state: parseState(json['state']),
      blocked:
          json['blocked'] != null && json['blocked'] is Map<String, dynamic>
              ? Blocked.fromJson(json['blocked'] as Map<String, dynamic>)
              : null,
      activity: json['activity']?.toString() ?? '',
      startedAt: parseDate(json['started_at']),
      lastEventAt: parseDate(json['last_event_at']),
      managed: json['managed'] == true,
      tmuxName: json['tmux_name']?.toString() ?? '',
      pid: json['pid'] is int
          ? json['pid'] as int
          : int.tryParse(json['pid']?.toString() ?? '') ?? 0,
      archived: json['archived'] == true || json['archived'] == 1,
      nodePath: json['node_path']?.toString() ?? '',
      workspaceId: json['workspace_id']?.toString() ?? '',
      projectId: json['project_id']?.toString() ?? '',
      subprojectId: json['subproject_id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      entrypoint: json['entrypoint']?.toString() ?? '',
      kind: json['kind']?.toString() ?? '',
      version: json['version']?.toString() ?? '',
      contextPct: json['context_pct'] is int
          ? json['context_pct'] as int
          : int.tryParse(json['context_pct']?.toString() ?? '') ?? 0,
      gitBranch: json['git_branch']?.toString() ?? '',
      deleted: json['deleted'] == true || json['deleted'] == 1,
      customTitle: json['custom_title']?.toString() ?? '',
      aiTitle: json['ai_title']?.toString() ?? '',
      aiDescription: json['ai_description']?.toString() ?? '',
      firstPrompt: json['first_prompt']?.toString() ?? '',
      lastPrompt: json['last_prompt']?.toString() ?? '',
      isUnread: json['is_unread'] == true || json['is_unread'] == 1,
      lastStateChangeAt: json['last_state_change_at'] != null
          ? DateTime.tryParse(json['last_state_change_at'].toString())
          : null,
      engineType: json['engine_type']?.toString() ?? 'tmux',
      runningSubagents: json['running_subagents'] is int
          ? json['running_subagents'] as int
          : int.tryParse(json['running_subagents']?.toString() ?? '') ?? 0,
      oldId: json['old_id'] as String? ?? json['old_id']?.toString() ?? '',
      isSupervisor: json['is_supervisor'] == true || json['is_supervisor'] == 1,
      currentTaskId: json['current_task_id']?.toString() ?? '',
      isDone: json['is_done'] == true || json['is_done'] == 1,
      isLater: json['is_later'] == true || json['is_later'] == 1,
      gitRemote: json['git_remote']?.toString() ?? '',
      model: json['model']?.toString() ?? '',
      resolvedModel: json['resolved_model']?.toString() ?? '',
      effort: json['effort']?.toString() ?? '',
      resolvedEffort: json['resolved_effort']?.toString() ?? '',
      permissionMode: json['permission_mode']?.toString() ?? '',
      extraDirs: parseStringList(json['extra_dirs']),
    );
  }

  Map<String, dynamic> toJson() {
    return {
      'id': id,
      'agent': agent,
      'host': host,
      'native_id': nativeId,
      'cwd': cwd,
      'roots': roots,
      'project_key': projectKey,
      'state': state.value,
      if (blocked != null) 'blocked': blocked!.toJson(),
      'activity': activity,
      'started_at': startedAt.toIso8601String(),
      'last_event_at': lastEventAt.toIso8601String(),
      'managed': managed,
      'tmux_name': tmuxName,
      'pid': pid,
      'archived': archived,
      'node_path': nodePath,
      if (workspaceId.isNotEmpty) 'workspace_id': workspaceId,
      if (projectId.isNotEmpty) 'project_id': projectId,
      if (subprojectId.isNotEmpty) 'subproject_id': subprojectId,
      'name': name,
      'entrypoint': entrypoint,
      'kind': kind,
      'version': version,
      'context_pct': contextPct,
      'git_branch': gitBranch,
      'deleted': deleted,
      'custom_title': customTitle,
      'ai_title': aiTitle,
      'ai_description': aiDescription,
      'first_prompt': firstPrompt,
      'last_prompt': lastPrompt,
      'is_unread': isUnread,
      if (lastStateChangeAt != null)
        'last_state_change_at': lastStateChangeAt!.toIso8601String(),
      'engine_type': engineType,
      'running_subagents': runningSubagents,
      if (oldId.isNotEmpty) 'old_id': oldId,
      'is_supervisor': isSupervisor,
      if (currentTaskId.isNotEmpty) 'current_task_id': currentTaskId,
      'is_done': isDone,
      'is_later': isLater,
      if (gitRemote.isNotEmpty) 'git_remote': gitRemote,
      if (model.isNotEmpty) 'model': model,
      if (resolvedModel.isNotEmpty) 'resolved_model': resolvedModel,
      if (effort.isNotEmpty) 'effort': effort,
      if (resolvedEffort.isNotEmpty) 'resolved_effort': resolvedEffort,
      if (permissionMode.isNotEmpty) 'permission_mode': permissionMode,
      if (extraDirs.isNotEmpty) 'extra_dirs': extraDirs,
    };
  }

  Session copyWith({
    String? id,
    String? agent,
    String? host,
    String? nativeId,
    String? cwd,
    List<String>? roots,
    String? projectKey,
    SessionState? state,
    Blocked? blocked,
    bool clearBlocked = false,
    String? activity,
    DateTime? startedAt,
    DateTime? lastEventAt,
    bool? managed,
    String? tmuxName,
    int? pid,
    bool? archived,
    String? nodePath,
    String? workspaceId,
    String? projectId,
    String? subprojectId,
    String? name,
    String? entrypoint,
    String? kind,
    String? version,
    int? contextPct,
    String? gitBranch,
    bool? deleted,
    String? customTitle,
    String? aiTitle,
    String? aiDescription,
    String? firstPrompt,
    String? lastPrompt,
    bool? isUnread,
    DateTime? lastStateChangeAt,
    String? engineType,
    int? runningSubagents,
    String? oldId,
    bool? isSupervisor,
    String? currentTaskId,
    bool? isDone,
    bool? isLater,
    String? gitRemote,
    String? model,
    String? resolvedModel,
    String? effort,
    String? resolvedEffort,
    String? permissionMode,
    List<String>? extraDirs,
  }) {
    return Session(
      id: id ?? this.id,
      agent: agent ?? this.agent,
      host: host ?? this.host,
      nativeId: nativeId ?? this.nativeId,
      cwd: cwd ?? this.cwd,
      roots: roots ?? this.roots,
      projectKey: projectKey ?? this.projectKey,
      state: state ?? this.state,
      blocked: clearBlocked ? null : (blocked ?? this.blocked),
      activity: activity ?? this.activity,
      startedAt: startedAt ?? this.startedAt,
      lastEventAt: lastEventAt ?? this.lastEventAt,
      managed: managed ?? this.managed,
      tmuxName: tmuxName ?? this.tmuxName,
      pid: pid ?? this.pid,
      archived: archived ?? this.archived,
      nodePath: nodePath ?? this.nodePath,
      workspaceId: workspaceId ?? this.workspaceId,
      projectId: projectId ?? this.projectId,
      subprojectId: subprojectId ?? this.subprojectId,
      name: name ?? this.name,
      entrypoint: entrypoint ?? this.entrypoint,
      kind: kind ?? this.kind,
      version: version ?? this.version,
      contextPct: contextPct ?? this.contextPct,
      gitBranch: gitBranch ?? this.gitBranch,
      deleted: deleted ?? this.deleted,
      customTitle: customTitle ?? this.customTitle,
      aiTitle: aiTitle ?? this.aiTitle,
      aiDescription: aiDescription ?? this.aiDescription,
      firstPrompt: firstPrompt ?? this.firstPrompt,
      lastPrompt: lastPrompt ?? this.lastPrompt,
      isUnread: isUnread ?? this.isUnread,
      lastStateChangeAt: lastStateChangeAt ?? this.lastStateChangeAt,
      engineType: engineType ?? this.engineType,
      runningSubagents: runningSubagents ?? this.runningSubagents,
      oldId: oldId ?? this.oldId,
      isSupervisor: isSupervisor ?? this.isSupervisor,
      currentTaskId: currentTaskId ?? this.currentTaskId,
      isDone: isDone ?? this.isDone,
      isLater: isLater ?? this.isLater,
      gitRemote: gitRemote ?? this.gitRemote,
      model: model ?? this.model,
      resolvedModel: resolvedModel ?? this.resolvedModel,
      effort: effort ?? this.effort,
      resolvedEffort: resolvedEffort ?? this.resolvedEffort,
      permissionMode: permissionMode ?? this.permissionMode,
      extraDirs: extraDirs ?? this.extraDirs,
    );
  }

  static String formatModelLabel(
    String rawModel,
    String agent, [
    dynamic suggestions = const [],
  ]) {
    final rawClean = rawModel.trim();
    if (rawClean.isEmpty) return 'Default Model';

    final clean =
        rawClean.contains('[') ? rawClean.split('[').first.trim() : rawClean;
    final lower = clean.toLowerCase();

    if (lower == 'opus') return 'Claude Opus';
    if (lower == 'sonnet') return 'Claude Sonnet';
    if (lower == 'haiku') return 'Claude Haiku';
    if (lower == 'opusplan') return 'Claude Opus (Plan)';

    // Pass 1: exact match in suggestions
    if (suggestions is Iterable) {
      for (final s in suggestions) {
        String sId = '';
        String sLabel = '';
        if (s is Map) {
          sId = s['id']?.toString() ?? '';
          sLabel = s['label']?.toString() ?? '';
        } else {
          try {
            sId = (s as dynamic).id?.toString() ?? '';
            sLabel = (s as dynamic).label?.toString() ?? '';
          } catch (_) {}
        }
        if (sId.isNotEmpty && sId == clean) {
          if (sLabel.isNotEmpty) return sLabel;
        }
        if (sLabel.isNotEmpty && sLabel.toLowerCase() == lower) {
          return sLabel;
        }
      }
    }

    const staticCatalog = <String, String>{
      'claude-fable-5-2': 'Claude Fable 5.2',
      'claude-fable-5-1': 'Claude Fable 5.1',
      'claude-opus-5-5-high': 'Claude Opus 5.5 (High)',
      'claude-opus-5-5-medium': 'Claude Opus 5.5 (Medium)',
      'claude-opus-5-5-low': 'Claude Opus 5.5 (Low)',
      'claude-opus-5-5': 'Claude Opus 5.5',
      'claude-sonnet-5-5-high': 'Claude Sonnet 5.5 (High)',
      'claude-sonnet-5-5-medium': 'Claude Sonnet 5.5 (Medium)',
      'claude-sonnet-5-5-low': 'Claude Sonnet 5.5 (Low)',
      'claude-sonnet-5-5': 'Claude Sonnet 5.5',
      'claude-haiku-5-5': 'Claude Haiku 5.5',
      'claude-opus-4-6': 'Claude Opus 4.6',
      'claude-sonnet-4-6': 'Claude Sonnet 4.6',
      'claude-haiku-4-5': 'Claude Haiku 4.5',
      'claude-3-7-sonnet-20250219': 'Claude 3.7 Sonnet',
      'claude-3-5-sonnet-20241022': 'Claude 3.5 Sonnet',
      'claude-3-5-haiku': 'Claude 3.5 Haiku',
      'claude-3-opus': 'Claude 3 Opus',
      'gemini-4-carbon-high': 'Gemini 4 Carbon (High)',
      'gemini-4-carbon-medium': 'Gemini 4 Carbon (Medium)',
      'gemini-4-carbon-low': 'Gemini 4 Carbon (Low)',
      'gemini-4-hydrogen-xhigh': 'Gemini 4 Hydrogen (XHigh)',
      'gemini-4-hydrogen-high': 'Gemini 4 Hydrogen (High)',
      'gemini-4-hydrogen-medium': 'Gemini 4 Hydrogen (Medium)',
      'gemini-4-hydrogen-low': 'Gemini 4 Hydrogen (Low)',
      'gemini-pro-orchestrator-argon': 'Orchestrator (Argon)',
      'gemini-pro-orchestrator': 'Orchestrator (Carbon)',
      'gemini-4-argon-high': 'Gemini 4 Argon (High)',
      'gemini-4-argon-medium': 'Gemini 4 Argon (Medium)',
      'gemini-4-argon-low': 'Gemini 4 Argon (Low)',
      'gemini-4-neon-xhigh': 'Gemini 4 Neon (XHigh)',
      'gemini-4-neon-high': 'Gemini 4 Neon (High)',
      'gemini-4-neon-medium': 'Gemini 4 Neon (Medium)',
      'gemini-4-neon-low': 'Gemini 4 Neon (Low)',
      'gemini-3.8-flash-high': 'Gemini 3.8 Flash (High)',
      'gemini-3.8-flash-medium': 'Gemini 3.8 Flash (Medium)',
      'gemini-3.8-flash-low': 'Gemini 3.8 Flash (Low)',
      'gpt-oss-120b-medium': 'GPT-OSS 120B (Medium)',
      'grok-4.7': 'Grok 4.7',
      'grok-4.6': 'Grok 4.6',
      'grok-build': 'Grok Build',
    };

    // Pass 1: exact match in static catalog
    if (staticCatalog.containsKey(clean)) {
      return staticCatalog[clean]!;
    }

    final claudeMatch = RegExp(
      r'^claude-(fable|opus|sonnet|haiku)-(\d{1,2})(?:-(\d{1,2}))?(?:-(high|medium|low|xhigh|max))?$',
      caseSensitive: false,
    ).firstMatch(clean);
    if (claudeMatch != null) {
      final fam = claudeMatch.group(1)!.toLowerCase();
      final family = '${fam[0].toUpperCase()}${fam.substring(1)}';
      final major = claudeMatch.group(2)!;
      final minor = claudeMatch.group(3);
      final version = minor != null ? '$major.$minor' : major;
      final effortRaw = claudeMatch.group(4)?.toLowerCase();
      final effort = effortRaw == null
          ? ''
          : effortRaw == 'xhigh'
              ? ' (XHigh)'
              : ' (${effortRaw[0].toUpperCase()}${effortRaw.substring(1)})';
      return 'Claude $family $version$effort';
    }

    // Pass 2: substring match in suggestions picking longest matching id
    if (suggestions is Iterable) {
      String bestSuggestionId = '';
      String bestSuggestionLabel = '';
      for (final s in suggestions) {
        String sId = '';
        String sLabel = '';
        if (s is Map) {
          sId = s['id']?.toString() ?? '';
          sLabel = s['label']?.toString() ?? '';
        } else {
          try {
            sId = (s as dynamic).id?.toString() ?? '';
            sLabel = (s as dynamic).label?.toString() ?? '';
          } catch (_) {}
        }
        if (sId.isNotEmpty && clean.contains(sId)) {
          if (sId.length > bestSuggestionId.length) {
            bestSuggestionId = sId;
            bestSuggestionLabel = sLabel;
          }
        }
      }
      if (bestSuggestionLabel.isNotEmpty) {
        return bestSuggestionLabel;
      }
    }

    // Pass 2: substring match in static catalog picking longest matching key
    String bestCatalogKey = '';
    String bestCatalogVal = '';
    for (final entry in staticCatalog.entries) {
      if (clean.contains(entry.key)) {
        if (entry.key.length > bestCatalogKey.length) {
          bestCatalogKey = entry.key;
          bestCatalogVal = entry.value;
        }
      }
    }
    if (bestCatalogVal.isNotEmpty) {
      return bestCatalogVal;
    }

    if (clean.startsWith('claude-') || clean.startsWith('gemini-')) {
      var humanized = clean;
      var effortSuffix = '';
      if (humanized.endsWith('-xhigh')) {
        humanized = humanized.substring(0, humanized.length - 6);
        effortSuffix = ' (XHigh)';
      } else if (humanized.endsWith('-high')) {
        humanized = humanized.substring(0, humanized.length - 5);
        effortSuffix = ' (High)';
      } else if (humanized.endsWith('-medium')) {
        humanized = humanized.substring(0, humanized.length - 7);
        effortSuffix = ' (Medium)';
      } else if (humanized.endsWith('-low')) {
        humanized = humanized.substring(0, humanized.length - 4);
        effortSuffix = ' (Low)';
      } else if (humanized.endsWith('-max')) {
        humanized = humanized.substring(0, humanized.length - 4);
        effortSuffix = ' (Max)';
      }
      if (clean.startsWith('claude-')) {
        humanized = humanized.replaceFirst(RegExp(r'-\d{8}$'), '');
        final tokens = humanized.split('-').where((w) => w.isNotEmpty).toList();
        final numeric = RegExp(r'^\d+$');
        final formatted = <String>[];
        for (final t in tokens) {
          if (numeric.hasMatch(t) &&
              formatted.isNotEmpty &&
              numeric.hasMatch(formatted.last.split('.').last)) {
            formatted[formatted.length - 1] = '${formatted.last}.$t';
          } else {
            formatted.add('${t[0].toUpperCase()}${t.substring(1)}');
          }
        }
        return '${formatted.join(' ')}$effortSuffix';
      }
      final words = humanized
          .split('-')
          .map(
            (w) => w.isNotEmpty ? '${w[0].toUpperCase()}${w.substring(1)}' : '',
          )
          .join(' ');
      return '$words$effortSuffix';
    }

    return clean;
  }

  static List<ModelSuggestion> defaultModelsForAgent(String agent) {
    final ag = agent.toLowerCase().trim();
    if (ag == 'antigravity') {
      return const [
        ModelSuggestion(
          id: 'gemini-4-carbon-high',
          label: 'Gemini 4 Carbon (High)',
        ),
        ModelSuggestion(
          id: 'gemini-4-carbon-medium',
          label: 'Gemini 4 Carbon (Medium)',
        ),
        ModelSuggestion(
          id: 'gemini-4-carbon-low',
          label: 'Gemini 4 Carbon (Low)',
        ),
        ModelSuggestion(
          id: 'gemini-4-hydrogen-xhigh',
          label: 'Gemini 4 Hydrogen (XHigh)',
        ),
        ModelSuggestion(
          id: 'gemini-4-hydrogen-high',
          label: 'Gemini 4 Hydrogen (High)',
        ),
        ModelSuggestion(
          id: 'gemini-4-hydrogen-medium',
          label: 'Gemini 4 Hydrogen (Medium)',
        ),
        ModelSuggestion(
          id: 'gemini-4-hydrogen-low',
          label: 'Gemini 4 Hydrogen (Low)',
        ),
        ModelSuggestion(
          id: 'gemini-pro-orchestrator',
          label: 'Orchestrator (Carbon)',
        ),
        ModelSuggestion(
          id: 'gemini-pro-orchestrator-argon',
          label: 'Orchestrator (Argon)',
        ),
        ModelSuggestion(
          id: 'gemini-4-argon-high',
          label: 'Gemini 4 Argon (High)',
        ),
        ModelSuggestion(
          id: 'gemini-4-argon-medium',
          label: 'Gemini 4 Argon (Medium)',
        ),
        ModelSuggestion(
          id: 'gemini-4-argon-low',
          label: 'Gemini 4 Argon (Low)',
        ),
        ModelSuggestion(
          id: 'gemini-4-neon-xhigh',
          label: 'Gemini 4 Neon (XHigh)',
        ),
        ModelSuggestion(
          id: 'gemini-4-neon-high',
          label: 'Gemini 4 Neon (High)',
        ),
        ModelSuggestion(
          id: 'gemini-4-neon-medium',
          label: 'Gemini 4 Neon (Medium)',
        ),
        ModelSuggestion(id: 'gemini-4-neon-low', label: 'Gemini 4 Neon (Low)'),
        ModelSuggestion(
          id: 'gemini-3.8-flash-high',
          label: 'Gemini 3.8 Flash (High)',
        ),
        ModelSuggestion(
          id: 'gemini-3.8-flash-medium',
          label: 'Gemini 3.8 Flash (Medium)',
        ),
        ModelSuggestion(
          id: 'gemini-3.8-flash-low',
          label: 'Gemini 3.8 Flash (Low)',
        ),
        ModelSuggestion(
          id: 'claude-opus-5-5-high',
          label: 'Claude Opus 5.5 (High)',
        ),
        ModelSuggestion(
          id: 'claude-opus-5-5-medium',
          label: 'Claude Opus 5.5 (Medium)',
        ),
        ModelSuggestion(
          id: 'claude-opus-5-5-low',
          label: 'Claude Opus 5.5 (Low)',
        ),
        ModelSuggestion(
          id: 'claude-sonnet-5-5-high',
          label: 'Claude Sonnet 5.5 (High)',
        ),
        ModelSuggestion(
          id: 'claude-sonnet-5-5-medium',
          label: 'Claude Sonnet 5.5 (Medium)',
        ),
        ModelSuggestion(
          id: 'claude-sonnet-5-5-low',
          label: 'Claude Sonnet 5.5 (Low)',
        ),
        ModelSuggestion(
          id: 'gpt-oss-120b-medium',
          label: 'GPT-OSS 120B (Medium)',
        ),
      ];
    }
    if (ag == 'grok' || ag == 'grok-cli') {
      return const [
        ModelSuggestion(id: 'grok-4.7', label: 'Grok 4.7'),
        ModelSuggestion(id: 'grok-4.6', label: 'Grok 4.6'),
        ModelSuggestion(id: 'grok-build', label: 'Grok Build'),
      ];
    }
    return const [
      ModelSuggestion(id: 'claude-fable-5-2', label: 'Claude Fable 5.2'),
      ModelSuggestion(id: 'claude-fable-5-1', label: 'Claude Fable 5.1'),
      ModelSuggestion(id: 'claude-opus-5-5', label: 'Claude Opus 5.5'),
      ModelSuggestion(id: 'claude-sonnet-5-5', label: 'Claude Sonnet 5.5'),
      ModelSuggestion(id: 'claude-haiku-5-5', label: 'Claude Haiku 5.5'),
      ModelSuggestion(id: 'claude-opus-4-6', label: 'Claude Opus 4.6'),
      ModelSuggestion(id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6'),
      ModelSuggestion(id: 'claude-haiku-4-5', label: 'Claude Haiku 4.5'),
      ModelSuggestion(
        id: 'claude-3-7-sonnet-20250219',
        label: 'Claude 3.7 Sonnet',
      ),
      ModelSuggestion(
        id: 'claude-3-5-sonnet-20241022',
        label: 'Claude 3.5 Sonnet',
      ),
    ];
  }
}
