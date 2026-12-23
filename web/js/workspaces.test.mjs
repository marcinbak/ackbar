import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {
  ACTIVE_WORKSPACE_STORAGE_KEY,
  loadStoredWorkspaceId,
  saveStoredWorkspaceId,
  resolveActiveWorkspace,
  sessionMatchesWorkspace,
  nodePathMatchesWorkspace,
  rewritePathForWorkspace,
  resolveWorkspaceSpawnDefaultsUI,
  resolveWorkspaceHierarchyTarget,
  resolveNewGroupModalTarget,
  collectWorkspaceHierarchyPaths,
  buildSessionSpawnPayload,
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

const sampleWorkspaces = [
  {
    id: 'ws_mode',
    name: 'Modemobile',
    projects: [
      {
        id: 'prj_ngl',
        workspace_id: 'ws_mode',
        name: 'ngl-app',
        git_url: 'git@github.com:modemobile/ngl-app.git',
        subprojects: [
          { id: 'sub_ios', project_id: 'prj_ngl', name: 'ios', subpath: 'apps/ios' },
          { id: 'sub_android', project_id: 'prj_ngl', name: 'android', subpath: 'apps/android' },
        ],
      },
    ],
  },
  {
    id: 'ws_pers',
    name: 'Personal',
    projects: [
      {
        id: 'prj_ackbar',
        workspace_id: 'ws_pers',
        name: 'ackbar',
        subprojects: [],
      },
    ],
  },
];

test('resolveWorkspaceHierarchyTarget resolves workspace, project, and subproject from nodePath', () => {
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', 'Modemobile/ngl-app/ios'),
    {
      workspaceId: 'ws_mode',
      projectId: 'prj_ngl',
      subprojectId: 'sub_ios',
      nodePath: 'Modemobile/ngl-app/ios',
    },
  );
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', 'modemobile/NGL-APP'),
    {
      workspaceId: 'ws_mode',
      projectId: 'prj_ngl',
      subprojectId: '',
      nodePath: 'Modemobile/ngl-app',
    },
  );
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', 'Modemobile'),
    {
      workspaceId: 'ws_mode',
      projectId: '',
      subprojectId: '',
      nodePath: 'Modemobile',
    },
  );
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', 'ackbar'),
    {
      workspaceId: 'ws_pers',
      projectId: 'prj_ackbar',
      subprojectId: '',
      nodePath: 'Personal/ackbar',
    },
  );
});

test('resolveWorkspaceHierarchyTarget prefers explicit IDs and handles renamed paths and empty input', () => {
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', {
      subprojectId: 'sub_android',
      nodePath: 'OldWorkspace/old-app/android',
    }),
    {
      workspaceId: 'ws_mode',
      projectId: 'prj_ngl',
      subprojectId: 'sub_android',
      nodePath: 'Modemobile/ngl-app/android',
    },
  );
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', {
      workspaceId: 'ws_mode',
      projectId: 'prj_ngl',
      subprojectId: '',
    }),
    {
      workspaceId: 'ws_mode',
      projectId: 'prj_ngl',
      subprojectId: '',
      nodePath: 'Modemobile/ngl-app',
    },
  );
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', {
      workspace_id: 'ws_mode',
      group_name: 'OldName',
      project_name: 'ngl-app',
      subproject_name: 'ios',
    }),
    {
      workspaceId: 'ws_mode',
      projectId: 'prj_ngl',
      subprojectId: 'sub_ios',
      nodePath: 'Modemobile/ngl-app/ios',
    },
  );
  assert.deepEqual(
    resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', ''),
    {
      workspaceId: 'ws_pers',
      projectId: '',
      subprojectId: '',
      nodePath: '',
    },
  );
});

test('resolveNewGroupModalTarget switches between project and subproject mode based on prefillPath', () => {
  const subTarget = resolveNewGroupModalTarget(sampleWorkspaces, 'ws_pers', 'Modemobile/ngl-app/');
  assert.equal(subTarget.mode, 'subproject');
  assert.equal(subTarget.workspace.id, 'ws_mode');
  assert.equal(subTarget.project.id, 'prj_ngl');

  const projFromWs = resolveNewGroupModalTarget(sampleWorkspaces, 'ws_pers', 'Modemobile/');
  assert.equal(projFromWs.mode, 'project');
  assert.equal(projFromWs.workspace.id, 'ws_mode');
  assert.equal(projFromWs.project, null);

  const projDefault = resolveNewGroupModalTarget(sampleWorkspaces, 'ws_pers', '');
  assert.equal(projDefault.mode, 'project');
  assert.equal(projDefault.workspace.id, 'ws_pers');
  assert.equal(projDefault.project, null);
});

test('collectWorkspaceHierarchyPaths and buildSessionSpawnPayload shape managed workspace spawn payloads', () => {
  assert.deepEqual(collectWorkspaceHierarchyPaths(sampleWorkspaces), [
    'Modemobile',
    'Modemobile/ngl-app',
    'Modemobile/ngl-app/ios',
    'Modemobile/ngl-app/android',
    'Personal',
    'Personal/ackbar',
  ]);

  const hierarchy = resolveWorkspaceHierarchyTarget(sampleWorkspaces, 'ws_pers', 'Modemobile/ngl-app/ios');
  assert.deepEqual(
    buildSessionSpawnPayload({
      host: 'macbook',
      agent: 'claude-code',
      cwd: '',
      hierarchy,
      accountId: 'claude-code:work',
      engineType: 'headless',
    }),
    {
      host: 'macbook',
      agent: 'claude-code',
      cwd: '',
      node_path: 'Modemobile/ngl-app/ios',
      workspace_id: 'ws_mode',
      project_id: 'prj_ngl',
      subproject_id: 'sub_ios',
      account_id: 'claude-code:work',
      engine_type: 'headless',
    },
  );

  assert.deepEqual(
    buildSessionSpawnPayload({
      host: 'local',
      agent: 'codex',
      cwd: '/custom/dir',
      hierarchy,
      name: 'Fix bug',
      prompt: 'Check tests',
      taskId: 'tsk_123',
      currentTaskId: 'tsk_123',
    }),
    {
      host: 'local',
      agent: 'codex',
      cwd: '/custom/dir',
      node_path: 'Modemobile/ngl-app/ios',
      workspace_id: 'ws_mode',
      project_id: 'prj_ngl',
      subproject_id: 'sub_ios',
      name: 'Fix bug',
      prompt: 'Check tests',
      task_id: 'tsk_123',
      current_task_id: 'tsk_123',
    },
  );
});

test('web/index.html defines workspace/project/subproject selects and collapsed optional newSessionFolder', () => {
  const html = fs.readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  assert.match(html, /id="newSessionWorkspace"/);
  assert.match(html, /id="newSessionProject"/);
  assert.match(html, /id="newSessionSubproject"/);
  assert.match(html, /<details[^>]*id="newSessionAdvancedDetails"[^>]*>/);
  assert.doesNotMatch(html, /<details[^>]*id="newSessionAdvancedDetails"[^>]*\bopen\b/);
  const folderTag = html.match(/<input[^>]*id="newSessionFolder"[^>]*>/);
  assert.ok(folderTag, 'expected #newSessionFolder input');
  assert.doesNotMatch(folderTag[0], /\brequired\b/);
  assert.match(folderTag[0], /placeholder="Managed workspace \(auto\)"/);
});

test('api.js createProject/createSubproject and modals/tasks/palette managed workspace flows', async () => {
  const storageMap = new Map();
  const mockStorage = {
    getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
    setItem: (k, v) => storageMap.set(k, String(v)),
    removeItem: (k) => storageMap.delete(k),
  };

  function makeNode(tag = 'div', id = '') {
    const classes = new Set();
    const attrs = new Map();
    const listeners = new Map();
    const children = [];
    const node = {
      tagName: tag.toUpperCase(),
      id,
      value: '',
      checked: false,
      disabled: false,
      open: false,
      title: '',
      textContent: '',
      _innerHTML: '',
      style: {},
      dataset: {},
      children,
      classList: {
        add: (...cls) => cls.forEach(c => c && classes.add(c)),
        remove: (...cls) => cls.forEach(c => classes.delete(c)),
        toggle: (c, force) => {
          const on = force === undefined ? !classes.has(c) : Boolean(force);
          if (on) classes.add(c);
          else classes.delete(c);
          return on;
        },
        contains: (c) => classes.has(c),
      },
      appendChild: (child) => {
        children.push(child);
        if (node.tagName === 'SELECT' && child && child.tagName === 'OPTION') {
          if (child.selected || (children.length === 1 && !node.value)) {
            node.value = child.value;
          }
        }
        return child;
      },
      setAttribute: (k, v) => attrs.set(k, String(v)),
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
      addEventListener: (type, fn) => {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent: async (type) => {
        for (const fn of listeners.get(type) || []) {
          await fn({ target: node, preventDefault() {}, stopPropagation() {} });
        }
      },
      focus: () => {},
      scrollIntoView: () => {},
      querySelectorAll: () => [],
      querySelector: (sel) => {
        if (sel === 'option[value="headless"]') return { disabled: false };
        return null;
      },
    };
    return node;
  }

  const staticIds = new Map([
    ['modalOverlay', makeNode('div', 'modalOverlay')],
    ['modalCard', makeNode('div', 'modalCard')],
    ['modalTitle', makeNode('h3', 'modalTitle')],
    ['modalBody', makeNode('div', 'modalBody')],
    ['modalFooter', makeNode('div', 'modalFooter')],
    ['modalCloseBtn', makeNode('button', 'modalCloseBtn')],
    ['modalNewSession', makeNode('div', 'modalNewSession')],
    ['newSessionWorkspace', makeNode('select', 'newSessionWorkspace')],
    ['newSessionProject', makeNode('select', 'newSessionProject')],
    ['newSessionSubproject', makeNode('select', 'newSessionSubproject')],
    ['newSessionAdvancedDetails', makeNode('details', 'newSessionAdvancedDetails')],
    ['newSessionHost', makeNode('select', 'newSessionHost')],
    ['newSessionAgent', makeNode('select', 'newSessionAgent')],
    ['newSessionAccountGroup', makeNode('div', 'newSessionAccountGroup')],
    ['newSessionAccount', makeNode('select', 'newSessionAccount')],
    ['newSessionEngine', makeNode('select', 'newSessionEngine')],
    ['newSessionFolder', makeNode('input', 'newSessionFolder')],
    ['folderSuggestions', makeNode('datalist', 'folderSuggestions')],
    ['btnSubmitNewSession', makeNode('button', 'btnSubmitNewSession')],
    ['cmdPaletteOverlay', makeNode('div', 'cmdPaletteOverlay')],
    ['cmdPaletteResults', makeNode('div', 'cmdPaletteResults')],
    ['dispatchHost', makeNode('select', 'dispatchHost')],
    ['dispatchAgent', makeNode('select', 'dispatchAgent')],
    ['dispatchGroup', makeNode('select', 'dispatchGroup')],
    ['dispatchCwd', makeNode('input', 'dispatchCwd')],
    ['dispatchPrompt', makeNode('textarea', 'dispatchPrompt')],
    ['btnDispatchLaunch', makeNode('button', 'btnDispatchLaunch')],
  ]);
  staticIds.get('newSessionEngine').value = 'headless';
  staticIds.get('btnDispatchLaunch').disabled = false;

  let dynamicIds = new Map();
  function indexModalHtml(html) {
    dynamicIds = new Map();
    const elemRegex = /<(input|select|textarea|button)\b([^>]*\bid="([^"]+)"[^>]*)>/g;
    let m;
    while ((m = elemRegex.exec(html)) !== null) {
      const tag = m[1];
      const attrsStr = m[2];
      const id = m[3];
      const elNode = makeNode(tag, id);
      const valMatch = attrsStr.match(/\bvalue="([^"]*)"/);
      if (valMatch) elNode.value = valMatch[1];
      const phMatch = attrsStr.match(/\bplaceholder="([^"]*)"/);
      if (phMatch) elNode.setAttribute('placeholder', phMatch[1]);
      dynamicIds.set(id, elNode);
    }
    const selRegex = /<select\b([^>]*\bid="([^"]+)"[^>]*)>([\s\S]*?)<\/select>/g;
    while ((m = selRegex.exec(html)) !== null) {
      const id = m[2];
      const inner = m[3];
      const elNode = dynamicIds.get(id);
      if (elNode) {
        const selOpt = inner.match(/<option[^>]*\bvalue="([^"]*)"[^>]*\bselected\b/);
        if (selOpt) elNode.value = selOpt[1];
      }
    }
  }

  const modalBody = staticIds.get('modalBody');
  const modalFooter = staticIds.get('modalFooter');
  Object.defineProperty(modalBody, 'innerHTML', {
    get: () => modalBody._innerHTML,
    set: (val) => {
      modalBody._innerHTML = String(val || '');
      indexModalHtml(modalBody._innerHTML + modalFooter._innerHTML);
    },
  });
  Object.defineProperty(modalFooter, 'innerHTML', {
    get: () => modalFooter._innerHTML,
    set: (val) => {
      modalFooter._innerHTML = String(val || '');
      indexModalHtml(modalBody._innerHTML + modalFooter._innerHTML);
    },
  });

  const prevWindow = globalThis.window;
  const prevStorage = globalThis.localStorage;
  const prevDoc = globalThis.document;
  const prevFetch = globalThis.fetch;
  const prevAlert = globalThis.alert;
  const prevSetTimeout = globalThis.setTimeout;
  const prevEventSource = globalThis.EventSource;
  const prevCustomEvent = globalThis.CustomEvent;

  const alerts = [];
  const pendingTimers = [];
  globalThis.window = globalThis;
  globalThis.window.location = new URL('http://localhost:7777/');
  globalThis.window.addEventListener = () => {};
  globalThis.window.removeEventListener = () => {};
  globalThis.window.dispatchEvent = () => true;
  globalThis.CustomEvent = class CustomEvent { constructor(type, opts) { this.type = type; this.detail = opts?.detail; } };
  globalThis.EventSource = class EventSource { close() {} addEventListener() {} };
  globalThis.localStorage = mockStorage;
  globalThis.alert = (msg) => alerts.push(String(msg));
  globalThis.setTimeout = (fn, ms, ...args) => {
    const id = prevSetTimeout(fn, ms, ...args);
    pendingTimers.push(id);
    return id;
  };
  globalThis.document = {
    documentElement: { dataset: {}, style: {} },
    body: makeNode('body'),
    getElementById: (id) => staticIds.get(id) || dynamicIds.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener: () => {},
    createElement: (tag) => makeNode(tag),
  };

  try {
    const { state } = await import('./state.js');
    const { createProject, createSubproject } = await import('./api.js');
    const { showNewSessionModal, handleSpawnNewSession, showNewGroupModal } = await import('./modals.js');
    const { showStartTaskModal } = await import('./tasks.js');
    const { executeDispatchLaunch, renderCommandPaletteResults } = await import('./palette.js');

    state.workspaces = structuredClone(sampleWorkspaces);
    state.activeWorkspaceId = 'ws_mode';
    state.hosts = [];
    state.treeNodes = [];
    state.sessions = [];

    const calls = [];
    globalThis.fetch = async (url, opts) => {
      const u = String(url);
      const method = opts?.method || 'GET';
      const body = opts?.body ? JSON.parse(opts.body) : null;
      calls.push({ url: u, method, body });

      if (u.includes('/v1/agents/discovery')) {
        return { ok: true, json: async () => [{ agent: 'claude-code', installed: true }] };
      }
      if (u.includes('/v1/accounts')) {
        return { ok: true, json: async () => [] };
      }
      if (u === '/v1/workspaces?include_tree=true') {
        return { ok: true, json: async () => state.workspaces };
      }
      if (u.startsWith('/v1/workspaces/') && u.endsWith('/projects') && method === 'POST') {
        return { ok: true, json: async () => ({ id: 'prj_new', name: body.name }) };
      }
      if (u.startsWith('/v1/projects/') && u.endsWith('/subprojects') && method === 'POST') {
        return { ok: true, json: async () => ({ id: 'sub_new', name: body.name, subpath: body.subpath }) };
      }
      if (u === '/v1/sessions/spawn') {
        return {
          ok: true,
          json: async () => ({
            id: 'claude-code:local:sess_1',
            session_id: 'sess_1',
            cwd: '/Users/dev/Ackbar/workspaces/Modemobile/ngl-app/ios',
          }),
        };
      }
      if (u === '/v1/tasks' && method === 'POST') {
        return { ok: true, json: async () => body };
      }
      return { ok: true, json: async () => [] };
    };

    await createProject('ws_mode', { name: 'new-proj', git_url: 'https://github.com/org/repo.git' });
    await createSubproject('prj_ngl', { name: 'web', git_url: '', subpath: 'apps/web' });
    assert.deepEqual(
      calls.slice(0, 2),
      [
        {
          url: '/v1/workspaces/ws_mode/projects',
          method: 'POST',
          body: { name: 'new-proj', git_url: 'https://github.com/org/repo.git' },
        },
        {
          url: '/v1/projects/prj_ngl/subprojects',
          method: 'POST',
          body: { name: 'web', git_url: '', subpath: 'apps/web' },
        },
      ],
    );

    calls.length = 0;
    staticIds.get('newSessionFolder').value = '/stale/path';
    await showNewSessionModal('Modemobile/ngl-app/ios');
    assert.equal(staticIds.get('newSessionWorkspace').value, 'ws_mode');
    assert.equal(staticIds.get('newSessionProject').value, 'prj_ngl');
    assert.equal(staticIds.get('newSessionSubproject').value, 'sub_ios');
    assert.equal(staticIds.get('newSessionFolder').value, '');
    assert.equal(staticIds.get('newSessionAdvancedDetails').open, false);

    await handleSpawnNewSession();
    const modalSpawn = calls.find(c => c.url === '/v1/sessions/spawn');
    assert.ok(modalSpawn);
    assert.deepEqual(modalSpawn.body, {
      host: 'local',
      agent: 'claude-code',
      cwd: '',
      node_path: 'Modemobile/ngl-app/ios',
      workspace_id: 'ws_mode',
      project_id: 'prj_ngl',
      subproject_id: 'sub_ios',
      account_id: '',
      engine_type: 'headless',
    });

    calls.length = 0;
    state.workspaces.push({
      id: 'ws_xss',
      name: '<img src=x onerror=alert(1)>',
      projects: [{ id: 'prj_xss', workspace_id: 'ws_xss', name: '<svg onload=alert(2)>', subprojects: [] }],
    });
    await showNewGroupModal('<img src=x onerror=alert(1)>/<svg onload=alert(2)>');
    assert.ok(modalBody._innerHTML.includes('&lt;img src=x onerror=alert(1)&gt;'));
    assert.ok(modalBody._innerHTML.includes('&lt;svg onload=alert(2)&gt;'));
    assert.ok(!modalBody._innerHTML.includes('<img src=x'));
    assert.ok(!modalBody._innerHTML.includes('<svg onload='));
    assert.ok(dynamicIds.get('mSubprojectName'));
    assert.ok(dynamicIds.get('mSubprojectGitUrl'));
    assert.ok(dynamicIds.get('mSubprojectSubpath'));
    assert.equal(dynamicIds.get('mProjDir'), undefined);
    assert.equal(dynamicIds.get('mCloneRepo'), undefined);

    dynamicIds.get('mSubprojectName').value = 'api';
    dynamicIds.get('mSubprojectSubpath').value = 'services/api';
    await dynamicIds.get('mBtnSubmit').dispatchEvent('click');
    const subCall = calls.find(c => c.url === '/v1/projects/prj_xss/subprojects');
    assert.deepEqual(subCall.body, { name: 'api', git_url: '', subpath: 'services/api' });

    calls.length = 0;
    await showNewGroupModal('Personal/');
    assert.ok(dynamicIds.get('mProjectWorkspace'));
    assert.equal(dynamicIds.get('mProjectWorkspace').value, 'ws_pers');
    dynamicIds.get('mProjectName').value = 'cli-tool';
    dynamicIds.get('mProjectGitUrl').value = 'git@github.com:me/cli.git';
    await dynamicIds.get('mBtnSubmit').dispatchEvent('click');
    const projCall = calls.find(c => c.url === '/v1/workspaces/ws_pers/projects');
    assert.deepEqual(projCall.body, { name: 'cli-tool', git_url: 'git@github.com:me/cli.git' });

    calls.length = 0;
    showStartTaskModal({
      id: 'tsk_1',
      title: 'Fix iOS build',
      group_name: 'Modemobile',
      project_name: 'ngl-app',
      subproject_name: 'ios',
    });
    assert.equal(dynamicIds.get('mStartTaskCwd').value, '');
    assert.equal(dynamicIds.get('mStartTaskCwd').getAttribute('placeholder'), 'Managed workspace (auto)');
    await dynamicIds.get('mBtnConfirmStartTask').dispatchEvent('click');
    const taskSpawn = calls.find(c => c.url === '/v1/sessions/spawn');
    assert.equal(taskSpawn.body.cwd, '');
    assert.equal(taskSpawn.body.workspace_id, 'ws_mode');
    assert.equal(taskSpawn.body.project_id, 'prj_ngl');
    assert.equal(taskSpawn.body.subproject_id, 'sub_ios');
    assert.equal(taskSpawn.body.node_path, 'Modemobile/ngl-app/ios');

    calls.length = 0;
    staticIds.get('dispatchHost').value = 'local';
    staticIds.get('dispatchAgent').value = 'claude-code';
    staticIds.get('dispatchGroup').value = 'Modemobile/ngl-app/android';
    staticIds.get('dispatchCwd').value = '';
    staticIds.get('dispatchPrompt').value = 'Fix gradle';
    await executeDispatchLaunch();
    const dispatchSpawn = calls.find(c => c.url === '/v1/sessions/spawn');
    assert.equal(dispatchSpawn.body.cwd, '');
    assert.equal(dispatchSpawn.body.workspace_id, 'ws_mode');
    assert.equal(dispatchSpawn.body.project_id, 'prj_ngl');
    assert.equal(dispatchSpawn.body.subproject_id, 'sub_android');
    assert.equal(dispatchSpawn.body.node_path, 'Modemobile/ngl-app/android');

    // 7. executeDispatchLaunch rejects empty group + empty cwd without falling back to activeWorkspaceId
    calls.length = 0;
    alerts.length = 0;
    staticIds.get('btnDispatchLaunch').disabled = false;
    staticIds.get('dispatchGroup').value = '';
    staticIds.get('dispatchCwd').value = '';
    staticIds.get('dispatchPrompt').value = 'No target';
    await executeDispatchLaunch();
    assert.equal(calls.some(c => c.url === '/v1/sessions/spawn'), false);
    assert.equal(alerts.length, 1);
    alerts.length = 0;

    // 8. renderCommandPaletteResults escapes HTML in title and subtitle (prevents XSS)
    const cmdResultsEl = staticIds.get('cmdPaletteResults');
    state.sessions = [
      {
        id: 'sess_xss',
        name: '<img src=x onerror=alert(1)>',
        agent: 'claude-code',
        host: 'local',
        git_branch: '<script>alert(2)</script>',
        cwd: '/work/<b>dir</b>',
        state: 3,
      },
    ];
    state.treeNodes = [
      { path: 'Ws/<svg onload=alert(3)>', project_dir: '/tmp/<marquee>' },
    ];
    renderCommandPaletteResults('');
    const renderedEmptyQueryHtml = cmdResultsEl.children.map(c => c._innerHTML || c.innerHTML || '').join('\n');
    assert.ok(!renderedEmptyQueryHtml.includes('&lt;span'));
    assert.ok(renderedEmptyQueryHtml.includes('<span title="Idle (ready for prompt)">✅</span>'));
    assert.ok(!renderedEmptyQueryHtml.includes('<img src=x'));
    assert.ok(!renderedEmptyQueryHtml.includes('<script>'));
    assert.ok(!renderedEmptyQueryHtml.includes('<svg onload='));
    assert.ok(renderedEmptyQueryHtml.includes('&lt;img src=x onerror=alert(1)&gt;'));
    assert.ok(renderedEmptyQueryHtml.includes('&lt;script&gt;alert(2)&lt;/script&gt;'));
    assert.ok(renderedEmptyQueryHtml.includes('&lt;svg onload=alert(3)&gt;'));

    cmdResultsEl.children.length = 0;
    renderCommandPaletteResults('<script>q</script>');
    const renderedQueryHtml = cmdResultsEl.children.map(c => c._innerHTML || c.innerHTML || '').join('\n');
    assert.ok(!renderedQueryHtml.includes('<script>'));
    assert.ok(renderedQueryHtml.includes('&lt;script&gt;q&lt;/script&gt;'));
    assert.ok(!renderedQueryHtml.includes('&amp;lt;script&amp;gt;q'));

    // 9. handleSpawnNewSession and executeDispatchLaunch read nested spawnResult.session.cwd
    calls.length = 0;
    state.sessions = [];
    state.openTabs.clear();
    globalThis.fetch = async (url, opts) => {
      const u = String(url);
      const method = opts?.method || 'GET';
      const body = opts?.body ? JSON.parse(opts.body) : null;
      calls.push({ url: u, method, body });
      if (u.includes('/v1/agents/discovery')) {
        return { ok: true, json: async () => [{ agent: 'claude-code', installed: true }] };
      }
      if (u === '/v1/sessions/spawn') {
        return {
          ok: true,
          json: async () => ({
            id: 'claude-code:local:nested_cwd_1',
            session_id: 'nested_cwd_1',
            session: {
              id: 'claude-code:local:nested_cwd_1',
              cwd: '/managed/from/session',
            },
          }),
        };
      }
      return { ok: true, json: async () => [] };
    };
    await showNewSessionModal('Modemobile/ngl-app/ios');
    await handleSpawnNewSession();
    const modalTab = Array.from(state.openTabs.values()).pop();
    assert.equal(modalTab.session.cwd, '/managed/from/session');

    state.openTabs.clear();
    staticIds.get('btnDispatchLaunch').disabled = false;
    staticIds.get('dispatchGroup').value = 'Modemobile/ngl-app/ios';
    staticIds.get('dispatchCwd').value = '';
    await executeDispatchLaunch();
    const dispatchTab = Array.from(state.openTabs.values()).pop();
    assert.equal(dispatchTab.session.cwd, '/managed/from/session');

    // 10. showNewSessionModal opens Advanced when workspaces is empty and preserves legacy non-workspace prefillGroup
    calls.length = 0;
    state.workspaces = structuredClone(sampleWorkspaces);
    state.activeWorkspaceId = 'ws_mode';
    await showNewSessionModal('LegacyGroup/foo');
    assert.equal(staticIds.get('newSessionWorkspace').value, '');
    assert.equal(staticIds.get('newSessionAdvancedDetails').open, false);
    await handleSpawnNewSession();
    const legacySpawn = calls.find(c => c.url === '/v1/sessions/spawn');
    assert.equal(legacySpawn.body.workspace_id, '');
    assert.equal(legacySpawn.body.node_path, 'LegacyGroup/foo');

    staticIds.get('newSessionWorkspace').value = 'ws_mode';
    await staticIds.get('newSessionWorkspace').onchange();
    await handleSpawnNewSession();
    const switchedSpawn = calls.filter(c => c.url === '/v1/sessions/spawn').pop();
    assert.equal(switchedSpawn.body.workspace_id, 'ws_mode');
    assert.equal(switchedSpawn.body.node_path, 'Modemobile');

    state.workspaces = [];
    await showNewSessionModal('');
    assert.equal(staticIds.get('newSessionAdvancedDetails').open, true);

    // 11. ws.default_agent beats stored prefs, session history, and claude-code fallback on open and changes
    const { getGroupPreferences } = await import('./utils.js');
    const flushAsync = () => new Promise(resolve => prevSetTimeout(resolve, 0));

    state.workspaces = [
      {
        id: 'ws_codex',
        name: 'CodexWS',
        default_agent: 'codex',
        agent_accounts: { codex: 'codex:ws-acc' },
        projects: [
          {
            id: 'prj_c1',
            workspace_id: 'ws_codex',
            name: 'app',
            subprojects: [
              { id: 'sub_c1', project_id: 'prj_c1', name: 'web', subpath: 'web' },
            ],
          },
          { id: 'prj_c2', workspace_id: 'ws_codex', name: 'api', subprojects: [] },
        ],
      },
      {
        id: 'ws_plain',
        name: 'PlainWS',
        default_agent: '',
        projects: [
          { id: 'prj_p1', workspace_id: 'ws_plain', name: 'svc', subprojects: [] },
        ],
      },
    ];
    state.hosts = [{ name: 'remote-box', displayName: 'Remote', url: 'http://remote.test' }];
    state.sessions = [
      { node_path: 'CodexWS/app', host: 'local', agent: 'grok', last_interaction_at: 100 },
      { node_path: 'PlainWS/svc', host: 'local', agent: 'grok', last_interaction_at: 100 },
    ];
    mockStorage.setItem('ackbar_group_preferences_v1', JSON.stringify({
      'CodexWS/app': { preferred_host: 'local', by_host: { local: { agent: 'antigravity', account: 'work' }, 'remote-box': { agent: 'antigravity', account: 'work' } } },
      'CodexWS/app/web': { preferred_host: 'local', by_host: { local: { agent: 'antigravity', account: 'work' } } },
      'CodexWS/api': { preferred_host: 'local', by_host: { local: { agent: 'antigravity', account: 'work' } } },
      'CodexWS': { preferred_host: 'local', by_host: { local: { agent: 'antigravity', account: 'work' } } },
      'PlainWS': { preferred_host: 'local', by_host: { local: { agent: 'antigravity', account: 'work' } } },
    }));
    let installedAgents = ['claude-code', 'antigravity', 'codex', 'grok'];
    globalThis.fetch = async (url) => {
      const u = String(url);
      if (u.includes('/v1/agents/discovery')) {
        return {
          ok: true,
          json: async () => installedAgents.map(agent => ({ agent, installed: true })),
        };
      }
      if (u.includes('/v1/accounts')) {
        return {
          ok: true,
          json: async () => [
            { id: 'codex:default', agent: 'codex', name: 'default', is_default: true },
            { id: 'codex:work', agent: 'codex', name: 'work', is_default: false },
            { id: 'codex:ws-acc', agent: 'codex', name: 'ws-acc', is_default: false },
            { id: 'antigravity:work', agent: 'antigravity', name: 'work', is_default: true },
          ],
        };
      }
      return { ok: true, json: async () => [] };
    };

    assert.equal(getGroupPreferences('NeverSeen/node', 'local').preferredAgent, '');

    await showNewSessionModal('CodexWS/app');
    assert.equal(staticIds.get('newSessionAgent').value, 'codex');
    // Does not leak antigravity's stored 'work' account onto codex; uses codex's workspace account.
    assert.equal(staticIds.get('newSessionAccount').value, 'ws-acc');

    staticIds.get('newSessionHost').value = 'remote-box';
    staticIds.get('newSessionHost').onchange();
    await flushAsync();
    assert.equal(staticIds.get('newSessionAgent').value, 'codex');
    assert.equal(staticIds.get('newSessionAccount').value, 'ws-acc');

    staticIds.get('newSessionProject').value = 'prj_c2';
    staticIds.get('newSessionProject').onchange();
    await flushAsync();
    assert.equal(staticIds.get('newSessionAgent').value, 'codex');
    assert.equal(staticIds.get('newSessionAccount').value, 'ws-acc');

    staticIds.get('newSessionProject').value = 'prj_c1';
    staticIds.get('newSessionProject').onchange();
    await flushAsync();
    staticIds.get('newSessionSubproject').value = 'sub_c1';
    staticIds.get('newSessionSubproject').onchange();
    await flushAsync();
    assert.equal(staticIds.get('newSessionAgent').value, 'codex');
    assert.equal(staticIds.get('newSessionAccount').value, 'ws-acc');

    // When ws.default_agent is unavailable on host, falls back to groupPrefs.preferredAgent before claude-code.
    installedAgents = ['claude-code', 'antigravity'];
    await showNewSessionModal('CodexWS/app');
    assert.equal(staticIds.get('newSessionAgent').value, 'antigravity');
    installedAgents = ['claude-code', 'antigravity', 'codex', 'grok'];

    // Switching to workspace without default_agent preserves stored pref -> session history -> claude-code
    staticIds.get('newSessionWorkspace').value = 'ws_plain';
    staticIds.get('newSessionWorkspace').onchange();
    await flushAsync();
    assert.equal(staticIds.get('newSessionAgent').value, 'antigravity');

    mockStorage.removeItem('ackbar_group_preferences_v1');
    staticIds.get('newSessionProject').value = 'prj_p1';
    staticIds.get('newSessionProject').onchange();
    await flushAsync();
    assert.equal(staticIds.get('newSessionAgent').value, 'grok');

    state.sessions = [];
    staticIds.get('newSessionWorkspace').onchange();
    await flushAsync();
    assert.equal(staticIds.get('newSessionAgent').value, 'claude-code');

    assert.deepEqual(alerts, []);
  } finally {
    for (const id of pendingTimers) clearTimeout(id);
    globalThis.window = prevWindow;
    globalThis.localStorage = prevStorage;
    globalThis.document = prevDoc;
    globalThis.fetch = prevFetch;
    globalThis.alert = prevAlert;
    globalThis.setTimeout = prevSetTimeout;
    globalThis.EventSource = prevEventSource;
    globalThis.CustomEvent = prevCustomEvent;
  }
});
