export const ACTIVE_WORKSPACE_STORAGE_KEY = 'ackbar.active_workspace_id';

let workspaceSelectorRenderer = null;

export function registerWorkspaceSelectorRenderer(fn) {
  workspaceSelectorRenderer = typeof fn === 'function' ? fn : null;
}

export function notifyWorkspaceSelectorRender() {
  if (typeof workspaceSelectorRenderer === 'function') {
    workspaceSelectorRenderer();
  }
}

export function loadStoredWorkspaceId(storage = typeof localStorage !== 'undefined' ? localStorage : null) {
  if (!storage) return '';
  try {
    return (storage.getItem(ACTIVE_WORKSPACE_STORAGE_KEY) || '').trim();
  } catch (_) {
    return '';
  }
}

export function saveStoredWorkspaceId(id, storage = typeof localStorage !== 'undefined' ? localStorage : null) {
  if (!storage) return;
  try {
    if (id) {
      storage.setItem(ACTIVE_WORKSPACE_STORAGE_KEY, String(id));
    } else {
      storage.removeItem(ACTIVE_WORKSPACE_STORAGE_KEY);
    }
  } catch (_) {}
}

export function resolveActiveWorkspace(workspaces, preferredId) {
  if (!Array.isArray(workspaces) || workspaces.length === 0) {
    return null;
  }
  const cleanPref = (preferredId || '').trim();
  if (cleanPref) {
    const byId = workspaces.find(w => w && w.id === cleanPref);
    if (byId) return byId;
    const byName = workspaces.find(w => w && w.name && w.name.toLowerCase() === cleanPref.toLowerCase());
    if (byName) return byName;
  }
  return workspaces[0];
}

export function getActiveWorkspace(state) {
  if (!state) return null;
  return resolveActiveWorkspace(state.workspaces, state.activeWorkspaceId);
}

export function sessionMatchesWorkspace(sess, ws) {
  if (!sess || !ws) return false;
  if (sess.workspace_id && ws.id) {
    return sess.workspace_id === ws.id;
  }
  const nodePath = (sess.node_path || '').trim();
  if (!nodePath || !ws.name) return false;
  const top = nodePath.split('/')[0].trim();
  return top.toLowerCase() === ws.name.toLowerCase();
}

export function nodePathMatchesWorkspace(nodePath, ws) {
  if (!nodePath || !ws || !ws.name) return false;
  const top = String(nodePath).trim().split('/')[0].trim();
  return top.toLowerCase() === ws.name.toLowerCase();
}

export function rewritePathForWorkspace(nodePath, wsName) {
  const clean = String(nodePath || '').trim().replace(/^\/+|\/+$/g, '');
  if (!clean || !wsName) return clean;
  const parts = clean.split('/');
  if (parts.length === 1) return wsName;
  return [wsName, ...parts.slice(1)].join('/');
}

export function resolveWorkspaceSpawnDefaultsUI(ws, requestedAgent = '') {
  if (!ws) {
    return { agent: requestedAgent || '', accountId: '' };
  }
  const agent = (requestedAgent || ws.default_agent || '').trim();
  const accounts = ws.agent_accounts && typeof ws.agent_accounts === 'object' ? ws.agent_accounts : {};
  const accountId = agent && accounts[agent] ? String(accounts[agent]).trim() : '';
  return { agent, accountId };
}

function buildCanonicalTaskPathFromFields(input) {
  if (!input || typeof input !== 'object') return '';
  const g = String(input.group_name ?? input.groupName ?? '').trim();
  let p = String(input.project_name ?? input.projectName ?? '').trim();
  const sub = String(input.subproject_name ?? input.subprojectName ?? '').trim();
  if (g && p.toLowerCase().startsWith(g.toLowerCase() + '/')) {
    p = p.slice(g.length + 1).trim();
  }
  if (sub) {
    const subLower = sub.toLowerCase();
    const pLower = p.toLowerCase();
    if (!pLower.endsWith('/' + subLower) && pLower !== subLower) {
      p = p ? `${p}/${sub}` : sub;
    }
  }
  return [g, p].filter(Boolean).join('/');
}

function splitHierarchyPath(rawPath) {
  return String(rawPath || '')
    .trim()
    .replace(/^\/+|\/+$/g, '')
    .split('/')
    .map(s => s.trim())
    .filter(Boolean);
}

function findHierarchyById(list, { subprojectId = '', projectId = '', workspaceId = '' }) {
  if (subprojectId) {
    for (const ws of list) {
      for (const proj of (ws?.projects || [])) {
        const sub = (proj?.subprojects || []).find(s => s && s.id === subprojectId);
        if (sub) return { ws, proj, sub };
      }
    }
  }
  if (projectId) {
    for (const ws of list) {
      const proj = (ws?.projects || []).find(p => p && p.id === projectId);
      if (proj) return { ws, proj, sub: null };
    }
  }
  if (workspaceId) {
    const ws = list.find(w => w && w.id === workspaceId) || null;
    if (ws) return { ws, proj: null, sub: null };
  }
  return { ws: null, proj: null, sub: null };
}

function matchProjectAndSubproject(ws, projName, subName) {
  if (!ws || !projName) return { proj: null, sub: null };
  const proj = (ws.projects || []).find(p => p && p.name && p.name.toLowerCase() === projName.toLowerCase()) || null;
  if (!proj || !subName) return { proj, sub: null };
  const sub = (proj.subprojects || []).find(s => s && s.name && s.name.toLowerCase() === subName.toLowerCase()) || null;
  return { proj, sub };
}

export function resolveWorkspaceHierarchyTarget(workspaces, activeWorkspaceId, nodePathOrIds = '') {
  const list = Array.isArray(workspaces) ? workspaces : [];
  const activeWs = resolveActiveWorkspace(list, activeWorkspaceId);
  const input = (nodePathOrIds && typeof nodePathOrIds === 'object') ? nodePathOrIds : { nodePath: nodePathOrIds };

  const rawWsId = String(input.workspaceId ?? input.workspace_id ?? '').trim();
  const rawProjId = String(input.projectId ?? input.project_id ?? '').trim();
  const rawSubId = String(input.subprojectId ?? input.subproject_id ?? '').trim();
  const explicitIdsPassed = (input.workspaceId !== undefined || input.workspace_id !== undefined ||
    input.projectId !== undefined || input.project_id !== undefined ||
    input.subprojectId !== undefined || input.subproject_id !== undefined);

  let rawPath = String(input.nodePath ?? input.node_path ?? '').trim();
  if (!rawPath) {
    rawPath = buildCanonicalTaskPathFromFields(input);
  }
  const parts = splitHierarchyPath(rawPath);

  const byId = findHierarchyById(list, { subprojectId: rawSubId, projectId: rawProjId, workspaceId: rawWsId });
  if (byId.sub) {
    return {
      workspaceId: byId.ws.id,
      projectId: byId.proj.id,
      subprojectId: byId.sub.id,
      nodePath: `${byId.ws.name}/${byId.proj.name}/${byId.sub.name}`,
    };
  }
  if (byId.proj) {
    let sub = null;
    if (!rawSubId && parts.length >= 3) {
      sub = (byId.proj.subprojects || []).find(s => s && s.name && s.name.toLowerCase() === parts[2].toLowerCase()) || null;
    }
    return {
      workspaceId: byId.ws.id,
      projectId: byId.proj.id,
      subprojectId: sub ? sub.id : '',
      nodePath: sub ? `${byId.ws.name}/${byId.proj.name}/${sub.name}` : `${byId.ws.name}/${byId.proj.name}`,
    };
  }
  if (byId.ws) {
    const matchesWsPrefix = parts.length > 0 && parts[0].toLowerCase() === byId.ws.name.toLowerCase();
    const relParts = matchesWsPrefix ? parts.slice(1) : parts;
    let { proj, sub } = matchProjectAndSubproject(byId.ws, relParts[0] || '', relParts[1] || '');
    let tailSource = relParts;
    if (!proj && !matchesWsPrefix && parts.length >= 2) {
      const fallbackMatch = matchProjectAndSubproject(byId.ws, parts[1], parts[2] || '');
      if (fallbackMatch.proj) {
        proj = fallbackMatch.proj;
        sub = fallbackMatch.sub;
        tailSource = parts.slice(1);
      }
    }
    if (proj) {
      const tail = sub ? [sub.name] : tailSource.slice(1);
      return {
        workspaceId: byId.ws.id,
        projectId: proj.id,
        subprojectId: sub ? sub.id : '',
        nodePath: [byId.ws.name, proj.name, ...tail].join('/'),
      };
    }
    return {
      workspaceId: byId.ws.id,
      projectId: '',
      subprojectId: '',
      nodePath: parts.length > 0 ? parts.join('/') : byId.ws.name,
    };
  }

  if (parts.length > 0) {
    const matchedWs = list.find(w => w && w.name && w.name.toLowerCase() === parts[0].toLowerCase()) || null;
    if (matchedWs) {
      if (parts.length === 1) {
        return { workspaceId: matchedWs.id, projectId: '', subprojectId: '', nodePath: matchedWs.name };
      }
      const { proj, sub } = matchProjectAndSubproject(matchedWs, parts[1], parts[2] || '');
      if (proj) {
        const tail = sub ? [sub.name] : parts.slice(2);
        return {
          workspaceId: matchedWs.id,
          projectId: proj.id,
          subprojectId: sub ? sub.id : '',
          nodePath: [matchedWs.name, proj.name, ...tail].join('/'),
        };
      }
      return {
        workspaceId: matchedWs.id,
        projectId: '',
        subprojectId: '',
        nodePath: [matchedWs.name, ...parts.slice(1)].join('/'),
      };
    }

    if (activeWs) {
      const { proj, sub } = matchProjectAndSubproject(activeWs, parts[0], parts[1] || '');
      if (proj) {
        const tail = sub ? [sub.name] : parts.slice(1);
        return {
          workspaceId: activeWs.id,
          projectId: proj.id,
          subprojectId: sub ? sub.id : '',
          nodePath: [activeWs.name, proj.name, ...tail].join('/'),
        };
      }
    }

    return {
      workspaceId: '',
      projectId: '',
      subprojectId: '',
      nodePath: parts.join('/'),
    };
  }

  if (explicitIdsPassed && !rawWsId && !rawProjId && !rawSubId) {
    return {
      workspaceId: '',
      projectId: '',
      subprojectId: '',
      nodePath: '',
    };
  }

  return {
    workspaceId: activeWs ? activeWs.id : '',
    projectId: '',
    subprojectId: '',
    nodePath: '',
  };
}

export function resolveNewGroupModalTarget(workspaces, activeWorkspaceId, prefillPath = '') {
  const list = Array.isArray(workspaces) ? workspaces : [];
  const activeWs = resolveActiveWorkspace(list, activeWorkspaceId);
  const parts = splitHierarchyPath(typeof prefillPath === 'string' ? prefillPath : '');

  if (parts.length >= 2) {
    const ws = list.find(w => w && w.name && w.name.toLowerCase() === parts[0].toLowerCase()) || null;
    if (ws) {
      const proj = (ws.projects || []).find(p => p && p.name && p.name.toLowerCase() === parts[1].toLowerCase()) || null;
      if (proj) {
        return {
          mode: 'subproject',
          workspace: ws,
          project: proj,
          prefillName: parts.slice(2).join('/'),
        };
      }
      return {
        mode: 'project',
        workspace: ws,
        project: null,
        prefillName: parts.slice(1).join('/'),
      };
    }
  }

  if (parts.length === 1) {
    const ws = list.find(w => w && w.name && w.name.toLowerCase() === parts[0].toLowerCase()) || null;
    if (ws) {
      return {
        mode: 'project',
        workspace: ws,
        project: null,
        prefillName: '',
      };
    }
  }

  return {
    mode: 'project',
    workspace: activeWs,
    project: null,
    prefillName: parts.join('/'),
  };
}

export function collectWorkspaceHierarchyPaths(workspaces) {
  const paths = [];
  for (const ws of (Array.isArray(workspaces) ? workspaces : [])) {
    if (!ws || !ws.name) continue;
    paths.push(ws.name);
    for (const proj of (ws.projects || [])) {
      if (!proj || !proj.name) continue;
      const projPath = `${ws.name}/${proj.name}`;
      paths.push(projPath);
      for (const sub of (proj.subprojects || [])) {
        if (!sub || !sub.name) continue;
        paths.push(`${projPath}/${sub.name}`);
      }
    }
  }
  return paths;
}

export function buildSessionSpawnPayload({
  host = '',
  agent = '',
  cwd = '',
  hierarchy = null,
  nodePath = '',
  workspaceId = '',
  projectId = '',
  subprojectId = '',
  accountId,
  engineType,
  name,
  prompt,
  taskId,
  currentTaskId,
} = {}) {
  const h = hierarchy || {};
  const payload = {
    host: String(host || '').trim(),
    agent: String(agent || '').trim(),
    cwd: String(cwd || '').trim(),
    node_path: String(nodePath || h.nodePath || '').trim(),
    workspace_id: String(workspaceId || h.workspaceId || '').trim(),
    project_id: String(projectId || h.projectId || '').trim(),
    subproject_id: String(subprojectId || h.subprojectId || '').trim(),
  };
  if (accountId !== undefined) payload.account_id = String(accountId || '').trim();
  if (engineType !== undefined) payload.engine_type = String(engineType || '').trim();
  if (name !== undefined && String(name).trim()) payload.name = String(name).trim();
  if (prompt !== undefined && String(prompt).trim()) payload.prompt = String(prompt).trim();
  if (taskId !== undefined && String(taskId).trim()) payload.task_id = String(taskId).trim();
  if (currentTaskId !== undefined && String(currentTaskId).trim()) payload.current_task_id = String(currentTaskId).trim();
  return payload;
}
