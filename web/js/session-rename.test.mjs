import test from 'node:test';
import assert from 'node:assert/strict';

function createFakeElement(tag = 'div', id = '') {
  const listeners = new Map();
  return {
    tagName: tag.toUpperCase(),
    id,
    value: '',
    disabled: false,
    textContent: '',
    style: {},
    focused: false,
    selected: false,
    focusCalls: 0,
    selectCalls: 0,
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    async dispatchEvent(event) {
      const list = listeners.get(event.type) || [];
      for (const fn of [...list]) {
        await fn(event);
      }
    },
    click() {
      return this.dispatchEvent({ type: 'click', target: this, preventDefault() {} });
    },
    focus() {
      this.focused = true;
      this.focusCalls += 1;
    },
    select() {
      this.selected = true;
      this.selectCalls += 1;
    }
  };
}

function createModalHarness() {
  const elements = new Map();
  let shown = null;
  let hideCalls = 0;

  const doc = {
    getElementById(id) {
      return elements.get(id) || null;
    }
  };

  function showModal(title, bodyHtml, footerHtml, options = {}) {
    shown = { title, bodyHtml, footerHtml, options };
    elements.clear();

    const input = createFakeElement('input', 'mRenameSessionInput');
    const valueMatch = bodyHtml.match(/id="mRenameSessionInput"\s+value="([^"]*)"/);
    if (valueMatch) {
      input.value = valueMatch[1]
        .replace(/&quot;/g, '"')
        .replace(/&#039;/g, "'")
        .replace(/&lt;/g, '<')
        .replace(/&gt;/g, '>')
        .replace(/&amp;/g, '&');
    }

    const errorEl = createFakeElement('div', 'mRenameSessionError');
    errorEl.style.display = 'none';

    const cancelBtn = createFakeElement('button', 'mBtnRenameCancel');
    const submitBtn = createFakeElement('button', 'mBtnRenameSubmit');
    submitBtn.textContent = 'Rename';

    elements.set('mRenameSessionInput', input);
    elements.set('mRenameSessionError', errorEl);
    elements.set('mBtnRenameCancel', cancelBtn);
    elements.set('mBtnRenameSubmit', submitBtn);
  }

  function hideModal() {
    hideCalls += 1;
    if (shown?.options?.onClose) {
      const cb = shown.options.onClose;
      shown.options.onClose = null;
      cb();
    }
  }

  function triggerOnClose() {
    if (shown?.options?.onClose) {
      const cb = shown.options.onClose;
      shown.options.onClose = null;
      cb();
    }
  }

  return {
    doc,
    showModal,
    hideModal,
    triggerOnClose,
    getShown: () => shown,
    getHideCalls: () => hideCalls,
    el: (id) => elements.get(id)
  };
}

globalThis.window = globalThis;
globalThis.window.location = new URL('http://127.0.0.1:7777/');
globalThis.window.addEventListener = () => {};
globalThis.window.removeEventListener = () => {};
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.document = {
  getElementById: () => null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: () => {},
  createElement: (tag) => createFakeElement(tag),
  body: createFakeElement('body')
};

const { renameSession, showRenameSessionModal } = await import('./session-rename.js');

test('showRenameSessionModal guards missing session and prefills custom_title || name with focus and select', () => {
  const harness = createModalHarness();
  showRenameSessionModal(null, { showModal: harness.showModal, hideModal: harness.hideModal, document: harness.doc });
  assert.equal(harness.getShown(), null);

  showRenameSessionModal(
    { id: 'claude-code:local:s1', name: 'Fallback Name', custom_title: '  Custom "Title"  ' },
    { showModal: harness.showModal, hideModal: harness.hideModal, document: harness.doc }
  );

  const shown = harness.getShown();
  assert.equal(shown.title, '✏️ Rename Session');
  assert.ok(shown.bodyHtml.includes('value="Custom &quot;Title&quot;"'));
  const input = harness.el('mRenameSessionInput');
  assert.equal(input.value, 'Custom "Title"');
  assert.equal(input.focused, true);
  assert.equal(input.selected, true);

  showRenameSessionModal(
    { id: 'claude-code:local:s2', name: 'Primary Name' },
    { showModal: harness.showModal, hideModal: harness.hideModal, document: harness.doc }
  );
  assert.equal(harness.el('mRenameSessionInput').value, 'Primary Name');
});

test('empty or whitespace input is rejected with inline error and zero fetch calls', async () => {
  let fetchCalls = 0;
  const direct = await renameSession(
    { id: 'claude-code:local:s1', name: 'Old' },
    '   \t ',
    { fetch: async () => { fetchCalls += 1; return { ok: true }; } }
  );
  assert.deepEqual(direct, { ok: false, error: 'Session name cannot be empty.' });
  assert.equal(fetchCalls, 0);

  const harness = createModalHarness();
  const session = { id: 'claude-code:local:s1', name: 'Old Name' };
  showRenameSessionModal(session, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    fetch: async () => { fetchCalls += 1; return { ok: true }; }
  });

  const input = harness.el('mRenameSessionInput');
  const errorEl = harness.el('mRenameSessionError');
  input.value = '   ';
  input.focused = false;

  await harness.el('mBtnRenameSubmit').click();
  assert.equal(fetchCalls, 0);
  assert.equal(errorEl.style.display, 'block');
  assert.equal(errorEl.textContent, 'Session name cannot be empty.');
  assert.equal(input.focused, true);
  assert.equal(harness.getHideCalls(), 0);
});

test('unchanged name and cancel button close modal without fetch calls', async () => {
  let fetchCalls = 0;
  const harness = createModalHarness();
  const session = { id: 'claude-code:local:s1', name: 'Original', custom_title: 'Original' };

  showRenameSessionModal(session, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    fetch: async () => { fetchCalls += 1; return { ok: true }; }
  });

  harness.el('mRenameSessionInput').value = '  Original  ';
  await harness.el('mBtnRenameSubmit').click();
  assert.equal(fetchCalls, 0);
  assert.equal(harness.getHideCalls(), 1);

  await harness.el('mBtnRenameCancel').click();
  assert.equal(fetchCalls, 0);
  assert.equal(harness.getHideCalls(), 2);
});

test('button click and Enter key submit POST rename to local and remote baseUrl with optimistic updates', async () => {
  const requests = [];
  let treeRenders = 0;
  let badgeUpdates = 0;
  let sessionFetches = 0;

  const harness = createModalHarness();
  const localSession = { id: 'claude-code:local:a/b?c', name: 'Old Local', custom_title: '' };

  showRenameSessionModal(localSession, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    getSessionBaseUrl: () => '',
    renderTree: () => { treeRenders += 1; },
    updateOpenTabBadges: () => { badgeUpdates += 1; },
    fetchSessions: async () => { sessionFetches += 1; },
    fetch: async (url, init) => {
      assert.equal(localSession.name, 'New Local');
      assert.equal(localSession.custom_title, 'New Local');
      assert.equal(treeRenders, 1);
      assert.equal(badgeUpdates, 1);
      requests.push({ url, init });
      return { ok: true };
    }
  });

  const input = harness.el('mRenameSessionInput');
  input.value = '  New Local  ';
  await harness.el('mBtnRenameSubmit').click();

  assert.equal(requests.length, 1);
  assert.equal(requests[0].url, '/v1/sessions/control?id=claude-code%3Alocal%3Aa%2Fb%3Fc&action=rename');
  assert.equal(requests[0].init.method, 'POST');
  assert.deepEqual(requests[0].init.headers, { 'Content-Type': 'application/json' });
  assert.equal(requests[0].init.body, JSON.stringify({ name: 'New Local' }));
  assert.equal(sessionFetches, 1);
  assert.equal(harness.getHideCalls(), 1);

  // Remote host submission via Enter key
  const remoteSession = { id: 'codex:legion:r1', name: 'Old Remote', host: 'legion' };
  let prevented = false;
  showRenameSessionModal(remoteSession, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    getSessionBaseUrl: () => 'http://127.0.0.1:7778',
    renderTree: () => { treeRenders += 1; },
    updateOpenTabBadges: () => { badgeUpdates += 1; },
    fetchSessions: async () => { sessionFetches += 1; },
    fetch: async (url, init) => {
      requests.push({ url, init });
      return { ok: true };
    }
  });

  const remoteInput = harness.el('mRenameSessionInput');
  remoteInput.value = 'Remote Renamed';
  await remoteInput.dispatchEvent({
    type: 'keydown',
    key: 'Enter',
    preventDefault() { prevented = true; }
  });

  assert.equal(prevented, true);
  assert.equal(requests.length, 2);
  assert.equal(requests[1].url, 'http://127.0.0.1:7778/v1/sessions/control?id=codex%3Alegion%3Ar1&action=rename');
  assert.equal(requests[1].init.body, JSON.stringify({ name: 'Remote Renamed' }));
  assert.equal(remoteSession.name, 'Remote Renamed');
  assert.equal(remoteSession.custom_title, 'Remote Renamed');
  assert.equal(treeRenders, 2);
  assert.equal(badgeUpdates, 2);
  assert.equal(sessionFetches, 2);
  assert.equal(harness.getHideCalls(), 2);
});

test('HTTP error and network failure revert optimistic name/custom_title and show inline error', async () => {
  const harness = createModalHarness();
  let treeRenders = 0;
  let badgeUpdates = 0;
  let sessionFetches = 0;
  const session = { id: 'claude-code:local:err1', name: 'Before Name', custom_title: 'Before Custom' };

  showRenameSessionModal(session, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    getSessionBaseUrl: () => '',
    renderTree: () => { treeRenders += 1; },
    updateOpenTabBadges: () => { badgeUpdates += 1; },
    fetchSessions: async () => { sessionFetches += 1; },
    fetch: async () => ({
      ok: false,
      status: 500,
      text: async () => 'database locked\n'
    })
  });

  const input = harness.el('mRenameSessionInput');
  const submitBtn = harness.el('mBtnRenameSubmit');
  const errorEl = harness.el('mRenameSessionError');

  input.value = 'Should Revert';
  input.focused = false;
  await submitBtn.click();

  assert.equal(session.name, 'Before Name');
  assert.equal(session.custom_title, 'Before Custom');
  assert.equal(treeRenders, 2);
  assert.equal(badgeUpdates, 2);
  assert.equal(sessionFetches, 0);
  assert.equal(harness.getHideCalls(), 0);
  assert.equal(submitBtn.disabled, false);
  assert.equal(submitBtn.textContent, 'Rename');
  assert.equal(errorEl.style.display, 'block');
  assert.equal(errorEl.textContent, 'database locked');
  assert.equal(input.focused, true);

  // Network rejection
  const netResult = await renameSession(session, 'Another Attempt', {
    getSessionBaseUrl: () => '',
    renderTree: () => { treeRenders += 1; },
    updateOpenTabBadges: () => { badgeUpdates += 1; },
    fetchSessions: async () => { sessionFetches += 1; },
    fetch: async () => { throw new Error('ECONNREFUSED'); }
  });

  assert.deepEqual(netResult, { ok: false, error: 'ECONNREFUSED' });
  assert.equal(session.name, 'Before Name');
  assert.equal(session.custom_title, 'Before Custom');
  assert.equal(treeRenders, 4);
  assert.equal(badgeUpdates, 4);
  assert.equal(sessionFetches, 0);
});

test('in-flight double-submit prevention blocks concurrent rename requests', async () => {
  const harness = createModalHarness();
  let resolveFetch;
  let fetchCalls = 0;
  const session = { id: 'claude-code:local:inflight', name: 'Initial' };

  showRenameSessionModal(session, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    getSessionBaseUrl: () => '',
    renderTree: () => {},
    updateOpenTabBadges: () => {},
    fetchSessions: async () => {},
    fetch: () => {
      fetchCalls += 1;
      return new Promise((resolve) => {
        resolveFetch = resolve;
      });
    }
  });

  const input = harness.el('mRenameSessionInput');
  const submitBtn = harness.el('mBtnRenameSubmit');
  input.value = 'Updated Once';

  const firstClick = submitBtn.click();
  assert.equal(submitBtn.disabled, true);
  assert.equal(submitBtn.textContent, 'Renaming...');
  assert.equal(fetchCalls, 1);

  await submitBtn.click();
  await input.dispatchEvent({ type: 'keydown', key: 'Enter', preventDefault() {} });
  assert.equal(fetchCalls, 1);

  resolveFetch({ ok: true });
  await firstClick;
  assert.equal(harness.getHideCalls(), 1);
});

test('renameSession syncs and reverts cloned state.sessions entries when replaced mid-flight', async () => {
  const original = { id: 'claude-code:local:clone1', name: 'Original Name', custom_title: 'Original Custom' };
  let currentSessions = [{ ...original }];
  let treeRenders = 0;
  let badgeUpdates = 0;

  const result = await renameSession(original, 'Optimistic Name', {
    getSessionBaseUrl: () => '',
    getSessions: () => currentSessions,
    renderTree: () => { treeRenders += 1; },
    updateOpenTabBadges: () => { badgeUpdates += 1; },
    fetchSessions: async () => {},
    fetch: async () => {
      assert.equal(original.name, 'Optimistic Name');
      assert.equal(currentSessions[0].name, 'Optimistic Name');
      assert.equal(currentSessions[0].custom_title, 'Optimistic Name');

      // Simulate SSE applySessionUpdateBatch / deduplicateSessions cloning state.sessions mid-flight
      currentSessions = [{ ...currentSessions[0] }];
      return { ok: false, status: 500, text: async () => 'rename failed' };
    }
  });

  assert.deepEqual(result, { ok: false, error: 'rename failed' });
  assert.equal(original.name, 'Original Name');
  assert.equal(original.custom_title, 'Original Custom');
  assert.equal(currentSessions[0].name, 'Original Name');
  assert.equal(currentSessions[0].custom_title, 'Original Custom');
  assert.equal(treeRenders, 2);
  assert.equal(badgeUpdates, 2);
});

test('showRenameSessionModal does not hide newly opened modal or touch DOM if closed while in flight', async () => {
  const harness = createModalHarness();
  let resolveFetch;
  const session = { id: 'claude-code:local:close-guard', name: 'Initial' };

  showRenameSessionModal(session, {
    showModal: harness.showModal,
    hideModal: harness.hideModal,
    document: harness.doc,
    getSessionBaseUrl: () => '',
    renderTree: () => {},
    updateOpenTabBadges: () => {},
    fetchSessions: async () => {},
    fetch: () => new Promise((resolve) => {
      resolveFetch = resolve;
    })
  });

  const input = harness.el('mRenameSessionInput');
  const submitBtn = harness.el('mBtnRenameSubmit');
  input.value = 'Renamed While Closing';

  const pendingSubmit = submitBtn.click();
  // Simulate user closing modal / another modal replacing it via onClose before request settles
  harness.triggerOnClose();

  resolveFetch({ ok: true });
  await pendingSubmit;
  assert.equal(harness.getHideCalls(), 0);

  // Also verify failed settlement after onClose does not mutate DOM or focus input
  const harnessErr = createModalHarness();
  let rejectFetch;
  const sessionErr = { id: 'claude-code:local:close-guard-err', name: 'Initial' };

  showRenameSessionModal(sessionErr, {
    showModal: harnessErr.showModal,
    hideModal: harnessErr.hideModal,
    document: harnessErr.doc,
    getSessionBaseUrl: () => '',
    renderTree: () => {},
    updateOpenTabBadges: () => {},
    fetchSessions: async () => {},
    fetch: () => new Promise((_, reject) => {
      rejectFetch = reject;
    })
  });

  const inputErr = harnessErr.el('mRenameSessionInput');
  const submitBtnErr = harnessErr.el('mBtnRenameSubmit');
  const errorEl = harnessErr.el('mRenameSessionError');
  inputErr.value = 'Renamed Fail While Closing';
  inputErr.focused = false;

  const pendingErr = submitBtnErr.click();
  harnessErr.triggerOnClose();

  rejectFetch(new Error('network boom'));
  await pendingErr;
  assert.equal(harnessErr.getHideCalls(), 0);
  assert.equal(errorEl.style.display, 'none');
  assert.equal(errorEl.textContent, '');
  assert.equal(submitBtnErr.disabled, true);
  assert.equal(inputErr.focused, false);
});
