import test from 'node:test';
import assert from 'node:assert/strict';
import {
  ACTIVE_WORKSPACE_STORAGE_KEY,
  loadStoredWorkspaceId,
  saveStoredWorkspaceId,
  resolveActiveWorkspace,
  sessionMatchesWorkspace,
  nodePathMatchesWorkspace,
  rewritePathForWorkspace,
  resolveWorkspaceSpawnDefaultsUI,
} from './workspaces.js';

function createMemoryStorage() {
  const map = new Map();
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, String(v)),
    removeItem: (k) => map.delete(k),
  };
}

test('loadStoredWorkspaceId and saveStoredWorkspaceId persist and clear active workspace', () => {
  const storage = createMemoryStorage();
  assert.equal(loadStoredWorkspaceId(storage), '');
  saveStoredWorkspaceId('ws_123', storage);
  assert.equal(storage.getItem(ACTIVE_WORKSPACE_STORAGE_KEY), 'ws_123');
  assert.equal(loadStoredWorkspaceId(storage), 'ws_123');
  saveStoredWorkspaceId('', storage);
  assert.equal(loadStoredWorkspaceId(storage), '');
});

test('resolveActiveWorkspace restores persisted id or falls back to first available workspace', () => {
  const workspaces = [
    { id: 'ws_1', name: 'Enuialabs' },
    { id: 'ws_2', name: 'Modemobile' },
    { id: 'ws_3', name: 'Personal' },
  ];
  assert.equal(resolveActiveWorkspace(workspaces, 'ws_2').id, 'ws_2');
  assert.equal(resolveActiveWorkspace(workspaces, 'ws_deleted').id, 'ws_1');
  assert.equal(resolveActiveWorkspace([], 'ws_2'), null);
});

test('sessionMatchesWorkspace matches by workspace_id first and falls back to node_path prefix', () => {
  const ws = { id: 'ws_mode', name: 'Modemobile' };
  assert.equal(sessionMatchesWorkspace({ workspace_id: 'ws_mode', node_path: 'Renamed/app' }, ws), true);
  assert.equal(sessionMatchesWorkspace({ workspace_id: 'ws_other', node_path: 'Modemobile/app' }, ws), false);
  assert.equal(sessionMatchesWorkspace({ node_path: 'Modemobile/app/ios' }, ws), true);
  assert.equal(sessionMatchesWorkspace({ node_path: 'Personal/ackbar' }, ws), false);
});

test('nodePathMatchesWorkspace and rewritePathForWorkspace preserve paths across renames', () => {
  const ws = { id: 'ws_mode', name: 'Modemobile' };
  assert.equal(nodePathMatchesWorkspace('Modemobile/app/ios', ws), true);
  assert.equal(nodePathMatchesWorkspace('Personal/ackbar', ws), false);
  assert.equal(rewritePathForWorkspace('OldName/app/ios', 'Modemobile'), 'Modemobile/app/ios');
  assert.equal(rewritePathForWorkspace('OldName', 'Modemobile'), 'Modemobile');
});

test('resolveWorkspaceSpawnDefaultsUI resolves default_agent and per-agent account profile', () => {
  const ws = {
    id: 'ws_mode',
    name: 'Modemobile',
    default_agent: 'claude-code',
    agent_accounts: { 'claude-code': 'claude-code:work' },
  };
  assert.deepEqual(resolveWorkspaceSpawnDefaultsUI(ws, ''), {
    agent: 'claude-code',
    accountId: 'claude-code:work',
  });
  assert.deepEqual(resolveWorkspaceSpawnDefaultsUI(ws, 'antigravity'), {
    agent: 'antigravity',
    accountId: '',
  });
});
