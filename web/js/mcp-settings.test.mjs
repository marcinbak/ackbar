import test from 'node:test';
import assert from 'node:assert/strict';

const bootStorageMap = new Map();
if (!globalThis.window) {
  globalThis.window = globalThis;
}
if (!globalThis.window.location) {
  globalThis.window.location = new URL('http://localhost:7777/');
}
if (!globalThis.window.addEventListener) {
  globalThis.window.addEventListener = () => {};
}
if (!globalThis.window.removeEventListener) {
  globalThis.window.removeEventListener = () => {};
}
globalThis.localStorage = {
  getItem: (k) => (bootStorageMap.has(k) ? bootStorageMap.get(k) : null),
  setItem: (k, v) => bootStorageMap.set(k, String(v)),
  removeItem: (k) => bootStorageMap.delete(k)
};
if (!globalThis.document) {
  globalThis.document = {
    documentElement: { dataset: {}, style: {} },
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener: () => {}
  };
}

const {
  fetchMCPTokens,
  createMCPToken,
  revokeMCPToken,
  fetchOAuthGrants,
  revokeOAuthGrant,
  revokeAllOAuthTokens
} = await import('./api.js');

const {
  renderMCPSettingsSection,
  formatWorkspaceAllowlist,
  buildMCPTokenPayload,
  formatMCPError,
  normalizeHostOptions,
  escapeHtml
} = await import('./mcp-settings.js');

function createMockElement(tag = 'div', id = '') {
  const attrs = new Map();
  const listeners = new Map();
  let innerHtml = '';
  let childNodes = [];

  function parseHtmlIntoNodes(html) {
    const nodes = [];
    const tagRegex = /<(button|input|select|div|span|code|option)\b([^>]*)>([\s\S]*?)<\/\1>|<(input)\b([^>]*)\/?>/gi;
    let m;
    while ((m = tagRegex.exec(html)) !== null) {
      const t = (m[1] || m[4] || 'div').toLowerCase();
      const attrStr = m[2] !== undefined ? m[2] : (m[5] || '');
      const inner = m[3] || '';
      const node = createMockElement(t);
      const attrRegex = /([a-zA-Z0-9_-]+)(?:="([^"]*)")?/g;
      let am;
      while ((am = attrRegex.exec(attrStr)) !== null) {
        const k = am[1];
        const v = am[2] !== undefined ? am[2] : '';
        node.setAttribute(k, v);
        if (k === 'id') node.id = v;
        if (k === 'value') node.value = v;
        if (k === 'checked') node.checked = true;
        if (k === 'disabled') node.disabled = true;
        if (k === 'hidden') node.hidden = true;
      }
      if (inner && t !== 'input') {
        node._rawInner = inner;
        if (t === 'div' || t === 'select') {
          node._setParsedChildren(parseHtmlIntoNodes(inner));
        } else {
          node.textContent = inner.replace(/<[^>]+>/g, '');
        }
      }
      nodes.push(node);
    }
    return nodes;
  }

  function matchesSelector(node, selector) {
    if (selector.startsWith('#')) {
      return node.id === selector.slice(1);
    }
    if (selector.startsWith('.')) {
      const cls = selector.slice(1);
      const classAttr = node.getAttribute('class') || '';
      return classAttr.split(/\s+/).includes(cls);
    }
    return node.tagName.toLowerCase() === selector.toLowerCase();
  }

  function collectMatching(nodes, selector, out = []) {
    for (const n of nodes) {
      if (matchesSelector(n, selector)) out.push(n);
      if (n._children && n._children.length > 0) {
        collectMatching(n._children, selector, out);
      }
    }
    return out;
  }

  const el = {
    tagName: tag.toUpperCase(),
    id,
    value: '',
    checked: false,
    disabled: false,
    hidden: false,
    className: '',
    textContent: '',
    _rawInner: '',
    _children: childNodes,
    _setParsedChildren(list) {
      childNodes = list;
      el._children = list;
    },
    setAttribute(k, v) {
      attrs.set(k, String(v));
      if (k === 'class') el.className = String(v);
      if (k === 'hidden') el.hidden = true;
    },
    removeAttribute(k) {
      attrs.delete(k);
      if (k === 'hidden') el.hidden = false;
    },
    getAttribute(k) {
      return attrs.has(k) ? attrs.get(k) : null;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    async dispatch(type) {
      for (const fn of listeners.get(type) || []) {
        await fn({ target: el, preventDefault() {}, stopPropagation() {} });
      }
    },
    querySelector(selector) {
      return collectMatching(childNodes, selector)[0] || null;
    },
    querySelectorAll(selector) {
      return collectMatching(childNodes, selector);
    }
  };

  Object.defineProperty(el, 'innerHTML', {
    get: () => innerHtml,
    set: (val) => {
      innerHtml = String(val || '');
      childNodes = parseHtmlIntoNodes(innerHtml);
      el._children = childNodes;
    }
  });

  return el;
}

test('api.js MCP & OAuth helpers send expected URLs, methods, host params, and parse errors', async () => {
  const calls = [];
  const prevFetch = globalThis.fetch;

  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url: String(url), method: init.method || 'GET', body: init.body || null, headers: init.headers || {} });
    if (String(url).includes('trigger_403')) {
      return {
        ok: false,
        status: 403,
        text: async () => JSON.stringify({ error: 'oauth_disabled', error_description: 'OAuth requires ACKBAR_TOKEN' })
      };
    }
    return {
      ok: true,
      status: 200,
      json: async () => ({ ok: true })
    };
  };

  try {
    await fetchMCPTokens('');
    await fetchMCPTokens('macmini');
    await createMCPToken({ label: 'Gemini', scope: 'ackbar:read', allowed_workspaces: [] }, 'macmini');
    await revokeMCPToken('cred_1/2', 'macmini');
    await fetchOAuthGrants('dev4u@macmini.local');
    await revokeOAuthGrant('fam_abc', 'macmini');
    await revokeAllOAuthTokens('macmini');

    assert.deepEqual(
      calls.map(c => [c.method, c.url]),
      [
        ['GET', '/v1/mcp/tokens'],
        ['GET', '/v1/mcp/tokens?host=macmini'],
        ['POST', '/v1/mcp/tokens?host=macmini'],
        ['DELETE', '/v1/mcp/tokens/cred_1%2F2?host=macmini'],
        ['GET', '/v1/oauth/grants?host=dev4u%40macmini.local'],
        ['DELETE', '/v1/oauth/grants/fam_abc?host=macmini'],
        ['DELETE', '/v1/oauth/tokens?host=macmini']
      ]
    );
    assert.deepEqual(JSON.parse(calls[2].body), {
      label: 'Gemini',
      scope: 'ackbar:read',
      allowed_workspaces: []
    });

    await assert.rejects(
      () => fetchMCPTokens('trigger_403'),
      (err) => err.status === 403 && err.code === 'oauth_disabled' && /ACKBAR_TOKEN/.test(err.message)
    );
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('pure helpers format workspace allowlists, build payloads, format errors, and escape XSS', () => {
  const workspaces = [
    { id: 'ws_1', name: 'Personal' },
    { id: 'ws_2', name: 'Work <Admin>' }
  ];

  assert.equal(formatWorkspaceAllowlist([], workspaces), 'All Workspaces');
  assert.equal(formatWorkspaceAllowlist(null, workspaces), 'All Workspaces');
  assert.equal(formatWorkspaceAllowlist(['ws_1', 'ws_2', 'ws_unknown'], workspaces), 'Personal, Work <Admin>, ws_unknown');

  assert.deepEqual(
    buildMCPTokenPayload({ label: '  Gemini Phone  ', scope: 'ackbar:read', allWorkspaces: true, selectedWorkspaceIds: ['ws_1'] }),
    { label: 'Gemini Phone', scope: 'ackbar:read', allowed_workspaces: [] }
  );
  assert.deepEqual(
    buildMCPTokenPayload({ label: 'Claude', scope: 'ackbar:read ackbar:control', allWorkspaces: false, selectedWorkspaceIds: ['ws_1', 'ws_1', ' ws_2 '] }),
    { label: 'Claude', scope: 'ackbar:read ackbar:control', allowed_workspaces: ['ws_1', 'ws_2'] }
  );

  assert.match(formatMCPError({ status: 403, code: 'oauth_disabled', message: 'disabled' }, 'MacMini'), /ACKBAR_TOKEN/);
  assert.match(formatMCPError({ status: 404, message: 'not found' }, 'MacMini'), /latest version/);
  assert.match(formatMCPError({ status: 502, code: 'upstream_unreachable', message: 'down' }, 'MacMini'), /offline or unreachable/);

  const escaped = escapeHtml('<script>alert("xss")</script>');
  assert.equal(escaped.includes('<script>'), false);
  assert.equal(escaped.includes('&lt;script&gt;'), true);
});

test('renderMCPSettingsSection handles host switching, XSS escaping, create/copy/dismiss, and revocations', async () => {
  const prevStorage = globalThis.localStorage;
  const storageMap = new Map();
  globalThis.localStorage = {
    getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
    setItem: (k, v) => storageMap.set(k, String(v)),
    removeItem: (k) => storageMap.delete(k)
  };

  try {
    const container = createMockElement('div', 'settingsMCPContainer');
    const copiedTexts = [];
    const apiLog = [];

    let tokensByHost = {
      '': [
        {
          id: 'cred_local_1',
          token_prefix: 'ackbar_mcp_11111',
          label: '<img src=x onerror=alert(1)> Local',
          scope: 'ackbar:read',
          allowed_workspaces: ['ws_personal'],
          revoked: false,
          last_used_at: 1734500000
        }
      ],
      'macmini': []
    };

    let grantsByHost = {
      '': [
        {
          family_id: 'fam_local_1',
          client_id: 'cli_1',
          client_name: 'Gemini <script>evil()</script>',
          label: 'Phone',
          scope: 'ackbar:read ackbar:control',
          allowed_workspaces: [],
          last_used_at: 1734500000,
          expires_at: 1737000000
        }
      ],
      'macmini': [
        {
          family_id: 'fam_mini_1',
          client_id: 'cli_2',
          client_name: 'Claude Desktop',
          label: 'Workstation',
          scope: 'ackbar:read',
          allowed_workspaces: ['ws_personal'],
          last_used_at: 0,
          expires_at: 1737000000
        }
      ]
    };

    const controller = await renderMCPSettingsSection(container, {
      workspaces: [
        { id: 'ws_personal', name: 'Personal' },
        { id: 'ws_work', name: 'Work' }
      ],
      fetchFn: async (url) => {
        if (String(url) === '/v1/hosts?include_local=true') {
          return {
            ok: true,
            json: async () => [
              { name: 'macbook', display_name: 'MacBook', online: true, is_local: true },
              { name: 'macmini', display_name: 'MacMini', online: true, is_local: false }
            ]
          };
        }
        return { ok: true, json: async () => [] };
      },
      fetchMCPTokens: async (host) => {
        apiLog.push(['fetchMCPTokens', host]);
        return tokensByHost[host] || [];
      },
      createMCPToken: async (payload, host) => {
        apiLog.push(['createMCPToken', host, payload]);
        const cred = {
          id: 'cred_new_99',
          token_prefix: 'ackbar_mcp_99999',
          label: payload.label,
          scope: payload.scope,
          allowed_workspaces: payload.allowed_workspaces,
          revoked: false,
          last_used_at: 0
        };
        tokensByHost[host] = [cred, ...(tokensByHost[host] || [])];
        return { token: 'ackbar_mcp_99999secretvalue', credential: cred };
      },
      revokeMCPToken: async (id, host) => {
        apiLog.push(['revokeMCPToken', host, id]);
        tokensByHost[host] = (tokensByHost[host] || []).map(t => t.id === id ? { ...t, revoked: true } : t);
        return { revoked: true, id };
      },
      fetchOAuthGrants: async (host) => {
        apiLog.push(['fetchOAuthGrants', host]);
        return grantsByHost[host] || [];
      },
      revokeOAuthGrant: async (familyId, host) => {
        apiLog.push(['revokeOAuthGrant', host, familyId]);
        grantsByHost[host] = (grantsByHost[host] || []).filter(g => g.family_id !== familyId);
        return { revoked: 1, family_id: familyId };
      },
      revokeAllOAuthTokens: async (host) => {
        apiLog.push(['revokeAllOAuthTokens', host]);
        grantsByHost[host] = [];
        return { revoked: 1 };
      },
      clipboard: {
        writeText: async (text) => {
          copiedTexts.push(text);
        }
      },
      confirmFn: () => true
    });

    assert.equal(controller.getSelectedHost(), '');

    // Verify XSS strings are escaped in rendered HTML
    const tokensListEl = container.querySelector('#mcpTokensList');
    const grantsListEl = container.querySelector('#mcpOAuthGrantsList');
    assert.equal(tokensListEl.innerHTML.includes('<img src=x'), false);
    assert.equal(tokensListEl.innerHTML.includes('&lt;img src=x onerror=alert(1)&gt; Local'), true);
    assert.equal(tokensListEl.innerHTML.includes('Workspaces: Personal'), true);
    assert.equal(grantsListEl.innerHTML.includes('<script>'), false);
    assert.equal(grantsListEl.innerHTML.includes('Gemini &lt;script&gt;evil()&lt;/script&gt;'), true);

    // Switch target host to macmini
    const hostSelect = container.querySelector('#mcpSettingsHostSelect');
    hostSelect.value = 'macmini';
    await hostSelect.dispatch('change');
    assert.equal(controller.getSelectedHost(), 'macmini');
    assert.equal(grantsListEl.innerHTML.includes('Claude Desktop'), true);

    // Select specific workspace -> All Workspaces unchecks
    const allCb = container.querySelector('#mcpWsAllCheckbox');
    const wsCbs = container.querySelectorAll('.mcp-ws-checkbox');
    assert.equal(allCb.checked, true);
    assert.equal(wsCbs.length, 2);
    wsCbs[0].checked = true;
    await wsCbs[0].dispatch('change');
    assert.equal(allCb.checked, false);

    // Create MCP token on macmini
    const labelInput = container.querySelector('#mcpTokenLabelInput');
    const scopeSelect = container.querySelector('#mcpTokenScopeSelect');
    const createBtn = container.querySelector('#btnCreateMCPToken');
    labelInput.value = 'Gemini Personal';
    scopeSelect.value = 'ackbar:read';
    await createBtn.dispatch('click');

    const createCall = apiLog.find(entry => entry[0] === 'createMCPToken');
    assert.ok(createCall);
    assert.equal(createCall[1], 'macmini');
    assert.deepEqual(createCall[2], {
      label: 'Gemini Personal',
      scope: 'ackbar:read',
      allowed_workspaces: ['ws_personal']
    });

    // Secret banner displays plaintext token, supports Copy & Dismiss, never persists token to localStorage
    const secretBanner = container.querySelector('#mcpTokenSecretBanner');
    assert.equal(secretBanner.hidden, false);
    assert.equal(secretBanner.innerHTML.includes('ackbar_mcp_99999secretvalue'), true);
    for (const val of storageMap.values()) {
      assert.equal(val.includes('ackbar_mcp_99999secretvalue'), false);
    }

    const copyBtn = secretBanner.querySelector('#btnCopyMCPToken');
    await copyBtn.dispatch('click');
    assert.deepEqual(copiedTexts, ['ackbar_mcp_99999secretvalue']);
    assert.equal(copyBtn.textContent, 'Copied!');

    const dismissBtn = secretBanner.querySelector('#btnDismissMCPToken');
    await dismissBtn.dispatch('click');
    assert.equal(secretBanner.hidden, true);

    // Revoke MCP token refreshes both tokens and grants
    const revokeTokenBtn = tokensListEl.querySelector('.btn-revoke-mcp-token');
    assert.ok(revokeTokenBtn);
    await revokeTokenBtn.dispatch('click');
    assert.ok(apiLog.some(e => e[0] === 'revokeMCPToken' && e[1] === 'macmini' && e[2] === 'cred_new_99'));
    assert.equal(tokensListEl.innerHTML.includes('Gemini &lt;img src=x onerror=alert(1)&gt;'), false);
    assert.equal(tokensListEl.innerHTML.includes('No MCP tokens created on this host yet.'), true);

    // Revoke individual OAuth grant
    const revokeGrantBtn = grantsListEl.querySelector('.btn-revoke-oauth-grant');
    assert.ok(revokeGrantBtn);
    await revokeGrantBtn.dispatch('click');
    assert.ok(apiLog.some(e => e[0] === 'revokeOAuthGrant' && e[1] === 'macmini' && e[2] === 'fam_mini_1'));
    assert.equal(grantsListEl.innerHTML.includes('No active OAuth grants'), true);

    // Switch back to local host and test Revoke All
    hostSelect.value = '';
    await hostSelect.dispatch('change');
    const revokeAllBtn = container.querySelector('#btnRevokeAllOAuthGrants');
    assert.equal(revokeAllBtn.disabled, false);
    await revokeAllBtn.dispatch('click');
    assert.ok(apiLog.some(e => e[0] === 'revokeAllOAuthTokens' && e[1] === ''));
    assert.equal(grantsListEl.innerHTML.includes('No active OAuth grants'), true);
  } finally {
    globalThis.localStorage = prevStorage;
  }
});

test('renderMCPSettingsSection displays friendly message on 403 oauth_disabled', async () => {
  const container = createMockElement('div', 'settingsMCPContainer');
  const err403 = Object.assign(new Error('OAuth requires ACKBAR_TOKEN'), { status: 403, code: 'oauth_disabled' });

  await renderMCPSettingsSection(container, {
    workspaces: [],
    fetchFn: async () => ({ ok: true, json: async () => [{ name: 'local', display_name: 'MacBook', online: true, is_local: true }] }),
    fetchMCPTokens: async () => { throw err403; },
    fetchOAuthGrants: async () => { throw err403; }
  });

  const tokensListEl = container.querySelector('#mcpTokensList');
  assert.match(tokensListEl.innerHTML, /ACKBAR_TOKEN is not configured/);
});

test('Fix 7 & 8: normalizeHostOptions treats omitted online as offline, and empty workspace selection is rejected', async () => {
  const hosts = normalizeHostOptions([
    { name: 'macbook', display_name: 'MacBook', is_local: true },
    { name: 'macmini', display_name: 'MacMini', is_local: false },
    { name: 'devbox', display_name: 'DevBox', online: true, is_local: false }
  ]);
  assert.equal(hosts.find(h => h.isLocal).online, true);
  assert.equal(hosts.find(h => h.name === 'macmini').online, false);
  assert.equal(hosts.find(h => h.name === 'devbox').online, true);

  let createCalled = false;
  const container = createMockElement('div', 'settingsMCPContainer');
  await renderMCPSettingsSection(container, {
    workspaces: [{ id: 'ws_1', name: 'Personal' }],
    fetchFn: async () => ({ ok: true, json: async () => [{ name: 'macbook', is_local: true, online: true }] }),
    fetchMCPTokens: async () => [],
    fetchOAuthGrants: async () => [],
    createMCPToken: async () => {
      createCalled = true;
      return { token: 'ackbar_mcp_should_not_happen' };
    }
  });

  const allCb = container.querySelector('#mcpWsAllCheckbox');
  const labelInput = container.querySelector('#mcpTokenLabelInput');
  const createBtn = container.querySelector('#btnCreateMCPToken');
  const statusEl = container.querySelector('#mcpCreateStatus');

  allCb.checked = false;
  labelInput.value = 'Scoped Token';
  await createBtn.dispatch('click');

  assert.equal(createCalled, false);
  assert.match(statusEl.textContent, /Select at least one workspace or check All Workspaces/);
});

test('Fix 9 & 10: stale host responses are discarded on fast host switch and clearSecretBanner wipes banner', async () => {
  const container = createMockElement('div', 'settingsMCPContainer');
  let resolveSlowLocal;
  let callCount = 0;

  const controller = await renderMCPSettingsSection(container, {
    workspaces: [],
    fetchFn: async () => ({
      ok: true,
      json: async () => [
        { name: 'macbook', display_name: 'MacBook', online: true, is_local: true },
        { name: 'macmini', display_name: 'MacMini', online: true, is_local: false }
      ]
    }),
    fetchMCPTokens: async (host) => {
      callCount++;
      if (host === '' && callCount > 1) {
        return new Promise((resolve) => { resolveSlowLocal = resolve; });
      }
      if (host === 'macmini') {
        return [{ id: 'cred_mini', token_prefix: 'ackbar_mcp_mini', label: 'MacMini Fresh', scope: 'ackbar:read', allowed_workspaces: [], revoked: false, last_used_at: 0 }];
      }
      return [];
    },
    fetchOAuthGrants: async () => [],
    createMCPToken: async (payload) => ({
      token: 'ackbar_mcp_onetime_secret',
      credential: { id: 'cred_1', token_prefix: 'ackbar_mcp_onet', label: payload.label, scope: payload.scope, allowed_workspaces: [], revoked: false, last_used_at: 0 }
    })
  });

  // Trigger a slow reload on local host, then immediately switch to macmini before it resolves
  const slowReloadPromise = controller.refreshAll();
  const hostSelect = container.querySelector('#mcpSettingsHostSelect');
  hostSelect.value = 'macmini';
  await hostSelect.dispatch('change');

  // Now resolve the stale local request
  resolveSlowLocal([{ id: 'cred_stale', token_prefix: 'ackbar_mcp_stal', label: 'Stale Local Token', scope: 'ackbar:read', allowed_workspaces: [], revoked: false, last_used_at: 0 }]);
  await slowReloadPromise;

  const tokensListEl = container.querySelector('#mcpTokensList');
  assert.equal(tokensListEl.innerHTML.includes('MacMini Fresh'), true);
  assert.equal(tokensListEl.innerHTML.includes('Stale Local Token'), false);

  // Create token -> banner shown -> controller.clearSecretBanner() clears it (Fix 10)
  const labelInput = container.querySelector('#mcpTokenLabelInput');
  const createBtn = container.querySelector('#btnCreateMCPToken');
  labelInput.value = 'Ephemeral Secret';
  await createBtn.dispatch('click');

  const secretBanner = container.querySelector('#mcpTokenSecretBanner');
  assert.equal(secretBanner.hidden, false);
  assert.equal(secretBanner.innerHTML.includes('ackbar_mcp_onetime_secret'), true);

  controller.clearSecretBanner();
  assert.equal(secretBanner.hidden, true);
  assert.equal(secretBanner.innerHTML, '');
});
