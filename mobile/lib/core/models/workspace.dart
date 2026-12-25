import 'session.dart';
import 'work_task.dart';

class WorkspaceSubproject {
  final String id;
  final String projectId;
  final String name;
  final String projectDir;
  final String gitUrl;
  final String subpath;
  final DateTime? updatedAt;

  const WorkspaceSubproject({
    required this.id,
    required this.projectId,
    required this.name,
    this.projectDir = '',
    this.gitUrl = '',
    this.subpath = '',
    this.updatedAt,
  });

  factory WorkspaceSubproject.fromJson(Map<String, dynamic> json) {
    return WorkspaceSubproject(
      id: json['id']?.toString() ?? '',
      projectId: json['project_id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      projectDir: json['project_dir']?.toString() ?? '',
      gitUrl: json['git_url']?.toString() ?? '',
      subpath: json['subpath']?.toString() ?? '',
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

class WorkspaceHierarchyTarget {
  final String workspaceId;
  final String projectId;
  final String subprojectId;
  final String nodePath;

  const WorkspaceHierarchyTarget({
    this.workspaceId = '',
    this.projectId = '',
    this.subprojectId = '',
    this.nodePath = '',
  });

  bool get hasTarget =>
      workspaceId.isNotEmpty || projectId.isNotEmpty || subprojectId.isNotEmpty;
}

WorkspaceHierarchyTarget resolveWorkspaceHierarchyTarget(
  List<Workspace> workspaces,
  String? preferredWorkspaceId, {
  String? nodePath,
  String? workspaceId,
  String? projectId,
  String? subprojectId,
}) {
  final activeWs = resolveActiveWorkspace(workspaces, preferredWorkspaceId);
  final rawWsId = (workspaceId ?? '').trim();
  final rawProjId = (projectId ?? '').trim();
  final rawSubId = (subprojectId ?? '').trim();
  final parts = (nodePath ?? '')
      .trim()
      .split('/')
      .map((s) => s.trim())
      .where((s) => s.isNotEmpty)
      .toList();

  WorkspaceProject? findProj(Workspace ws, String name) {
    final lower = name.toLowerCase();
    for (final p in ws.projects) {
      if (p.name.toLowerCase() == lower) return p;
    }
    return null;
  }

  WorkspaceSubproject? findSub(WorkspaceProject proj, String name) {
    final lower = name.toLowerCase();
    for (final s in proj.subprojects) {
      if (s.name.toLowerCase() == lower) return s;
    }
    return null;
  }

  if (rawSubId.isNotEmpty) {
    for (final ws in workspaces) {
      for (final proj in ws.projects) {
        for (final sub in proj.subprojects) {
          if (sub.id == rawSubId) {
            return WorkspaceHierarchyTarget(
              workspaceId: ws.id,
              projectId: proj.id,
              subprojectId: sub.id,
              nodePath: '${ws.name}/${proj.name}/${sub.name}',
            );
          }
        }
      }
    }
  }

  if (rawProjId.isNotEmpty) {
    for (final ws in workspaces) {
      for (final proj in ws.projects) {
        if (proj.id == rawProjId) {
          WorkspaceSubproject? sub;
          var extra = const <String>[];
          if (parts.length >= 3) {
            sub = findSub(proj, parts[2]);
            extra = sub != null ? parts.sublist(3) : parts.sublist(2);
          }
          return WorkspaceHierarchyTarget(
            workspaceId: ws.id,
            projectId: proj.id,
            subprojectId: sub?.id ?? '',
            nodePath: [
              ws.name,
              proj.name,
              if (sub != null) sub.name,
              ...extra,
            ].join('/'),
          );
        }
      }
    }
  }

  if (rawWsId.isNotEmpty) {
    for (final ws in workspaces) {
      if (ws.id == rawWsId) {
        final matchesPrefix = parts.isNotEmpty &&
            parts.first.toLowerCase() == ws.name.toLowerCase();
        final rel = matchesPrefix ? parts.sublist(1) : parts;
        WorkspaceProject? proj =
            rel.isNotEmpty ? findProj(ws, rel.first) : null;
        var tail = rel;
        if (proj == null && !matchesPrefix && parts.length >= 2) {
          proj = findProj(ws, parts[1]);
          tail = parts.sublist(1);
        }
        if (proj != null) {
          final sub = tail.length >= 2 ? findSub(proj, tail[1]) : null;
          final pathParts = <String>[
            ws.name,
            proj.name,
            if (sub != null) ...[
              sub.name,
              ...tail.skip(2),
            ] else
              ...tail.skip(1),
          ];
          return WorkspaceHierarchyTarget(
            workspaceId: ws.id,
            projectId: proj.id,
            subprojectId: sub?.id ?? '',
            nodePath: pathParts.join('/'),
          );
        }
        return WorkspaceHierarchyTarget(
          workspaceId: ws.id,
          nodePath: parts.length >= 2
              ? [
                  ws.name,
                  ...(matchesPrefix ? rel : parts.sublist(1)),
                ].join('/')
              : ws.name,
        );
      }
    }
  }

  if (parts.isNotEmpty) {
    final topLower = parts.first.toLowerCase();
    for (final ws in workspaces) {
      if (ws.name.toLowerCase() == topLower) {
        if (parts.length == 1) {
          return WorkspaceHierarchyTarget(
            workspaceId: ws.id,
            nodePath: ws.name,
          );
        }
        final proj = findProj(ws, parts[1]);
        if (proj != null) {
          final sub = parts.length >= 3 ? findSub(proj, parts[2]) : null;
          final pathParts = <String>[
            ws.name,
            proj.name,
            if (sub != null) sub.name else ...parts.skip(2),
          ];
          return WorkspaceHierarchyTarget(
            workspaceId: ws.id,
            projectId: proj.id,
            subprojectId: sub?.id ?? '',
            nodePath: pathParts.join('/'),
          );
        }
        return WorkspaceHierarchyTarget(
          workspaceId: ws.id,
          nodePath: [ws.name, ...parts.skip(1)].join('/'),
        );
      }
    }

    if (activeWs != null) {
      final proj = findProj(activeWs, parts.first);
      if (proj != null) {
        final sub = parts.length >= 2 ? findSub(proj, parts[1]) : null;
        final pathParts = <String>[
          activeWs.name,
          proj.name,
          if (sub != null) sub.name else ...parts.skip(1),
        ];
        return WorkspaceHierarchyTarget(
          workspaceId: activeWs.id,
          projectId: proj.id,
          subprojectId: sub?.id ?? '',
          nodePath: pathParts.join('/'),
        );
      }
    }

    return WorkspaceHierarchyTarget(nodePath: parts.join('/'));
  }

  return WorkspaceHierarchyTarget(workspaceId: activeWs?.id ?? '');
}
