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
