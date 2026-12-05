import 'session.dart';
import 'work_task.dart';

class WorkspaceSubproject {
  final String id;
  final String projectId;
  final String name;
  final String projectDir;
  final String gitUrl;
  final DateTime? updatedAt;

  const WorkspaceSubproject({
    required this.id,
    required this.projectId,
    required this.name,
    this.projectDir = '',
    this.gitUrl = '',
    this.updatedAt,
  });

  factory WorkspaceSubproject.fromJson(Map<String, dynamic> json) {
    return WorkspaceSubproject(
      id: json['id']?.toString() ?? '',
      projectId: json['project_id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      projectDir: json['project_dir']?.toString() ?? '',
      gitUrl: json['git_url']?.toString() ?? '',
      updatedAt: json['updated_at'] != null
          ? DateTime.tryParse(json['updated_at'].toString())
          : null,
    );
  }
}

class WorkspaceProject {
  final String id;
  final String workspaceId;
  final String name;
  final String projectDir;
  final String gitUrl;
  final DateTime? updatedAt;
  final List<WorkspaceSubproject> subprojects;

  const WorkspaceProject({
    required this.id,
    required this.workspaceId,
    required this.name,
    this.projectDir = '',
    this.gitUrl = '',
    this.updatedAt,
    this.subprojects = const [],
  });

  factory WorkspaceProject.fromJson(Map<String, dynamic> json) {
    final rawSubs = json['subprojects'];
    final subs = rawSubs is List
        ? rawSubs
            .whereType<Map<String, dynamic>>()
            .map(WorkspaceSubproject.fromJson)
            .toList()
        : const <WorkspaceSubproject>[];
    return WorkspaceProject(
      id: json['id']?.toString() ?? '',
      workspaceId: json['workspace_id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      projectDir: json['project_dir']?.toString() ?? '',
      gitUrl: json['git_url']?.toString() ?? '',
      updatedAt: json['updated_at'] != null
          ? DateTime.tryParse(json['updated_at'].toString())
          : null,
      subprojects: subs,
    );
  }
}

class Workspace {
  final String id;
  final String name;
  final String defaultAgent;
  final Map<String, String> agentAccounts;
  final DateTime? updatedAt;
  final List<WorkspaceProject> projects;

  const Workspace({
    required this.id,
    required this.name,
    this.defaultAgent = '',
    this.agentAccounts = const {},
    this.updatedAt,
    this.projects = const [],
  });

  factory Workspace.fromJson(Map<String, dynamic> json) {
    final rawAccounts = json['agent_accounts'];
    final accounts = <String, String>{};
    if (rawAccounts is Map) {
      rawAccounts.forEach((k, v) {
        final key = k.toString().trim();
        final val = v?.toString().trim() ?? '';
        if (key.isNotEmpty && val.isNotEmpty) {
          accounts[key] = val;
        }
      });
    }
    final rawProjects = json['projects'];
    final projs = rawProjects is List
        ? rawProjects
            .whereType<Map<String, dynamic>>()
            .map(WorkspaceProject.fromJson)
            .toList()
        : const <WorkspaceProject>[];
    return Workspace(
      id: json['id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      defaultAgent: json['default_agent']?.toString() ?? '',
      agentAccounts: accounts,
      updatedAt: json['updated_at'] != null
          ? DateTime.tryParse(json['updated_at'].toString())
          : null,
      projects: projs,
    );
  }
}

Workspace? resolveActiveWorkspace(
  List<Workspace> workspaces,
  String? preferredId,
) {
  if (workspaces.isEmpty) return null;
  final clean = (preferredId ?? '').trim();
  if (clean.isNotEmpty) {
    for (final w in workspaces) {
      if (w.id == clean) return w;
    }
    final lower = clean.toLowerCase();
    for (final w in workspaces) {
      if (w.name.toLowerCase() == lower) return w;
    }
  }
  return workspaces.first;
}

bool sessionMatchesWorkspace(Session session, Workspace workspace) {
  if (session.workspaceId.isNotEmpty && workspace.id.isNotEmpty) {
    return session.workspaceId == workspace.id;
  }
  final path = session.nodePath.trim();
  if (path.isEmpty || workspace.name.isEmpty) return false;
  final top = path.split('/').first.trim();
  return top.toLowerCase() == workspace.name.toLowerCase();
}

bool taskMatchesWorkspace(WorkTask task, Workspace workspace) {
  if (task.workspaceId.isNotEmpty && workspace.id.isNotEmpty) {
    return task.workspaceId == workspace.id;
  }
  return task.groupName.trim().toLowerCase() ==
      workspace.name.trim().toLowerCase();
}

bool nodePathMatchesWorkspace(String nodePath, Workspace workspace) {
  final path = nodePath.trim();
  if (path.isEmpty || workspace.name.isEmpty) return false;
  final top = path.split('/').first.trim();
  return top.toLowerCase() == workspace.name.toLowerCase();
}
