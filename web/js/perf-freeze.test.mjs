import test from 'node:test';
import assert from 'node:assert/strict';

class MockTextNode {
  constructor(text = '') {
    this.nodeType = 3;
    this.data = String(text);
    this.parentNode = null;
    this.appendDataCalls = 0;
  }
  appendData(chunk) {
    this.appendDataCalls += 1;
    this.data += String(chunk);
  }
  get textContent() {
    return this.data;
  }
  set textContent(v) {
    this.data = String(v);
  }
}

class MockClassList {
  constructor(el) {
    this.el = el;
    this.set = new Set();
  }
  _syncFromClassName(str) {
    this.set = new Set(String(str || '').split(/\s+/).filter(Boolean));
  }
  _syncToClassName() {
    this.el._className = Array.from(this.set).join(' ');
  }
  add(...tokens) {
    for (const t of tokens) if (t) this.set.add(t);
    this._syncToClassName();
  }
  remove(...tokens) {
    for (const t of tokens) this.set.delete(t);
    this._syncToClassName();
  }
  contains(token) {
    return this.set.has(token);
  }
  toggle(token, force) {
    if (force === true) this.add(token);
    else if (force === false) this.remove(token);
    else if (this.contains(token)) this.remove(token);
    else this.add(token);
  }
}

function parseSimpleHtml(html, parent) {
  const out = [];
  const tagRe = /<([a-zA-Z0-9-]+)([^>]*)>([\s\S]*?)<\/\1>/g;
  let m;
  while ((m = tagRe.exec(html)) !== null) {
    const [, tag, attrs, inner] = m;
    const el = new MockElement(tag);
    el.parentNode = parent;
    const clsMatch = attrs.match(/class=["']([^"']*)["']/);
    if (clsMatch) el.className = clsMatch[1];
    if (inner && /<[a-zA-Z0-9-]+/.test(inner)) {
      el.children = parseSimpleHtml(inner, el);
    } else if (inner) {
      el._textContent = inner;
    }
    out.push(el);
  }
  return out;
}

function matchesSelector(el, selector) {
  if (!el || el.nodeType === 3) return false;
  const parts = selector.trim().split('.');
  const tagPart = parts[0];
  const classParts = parts.slice(1);
  if (tagPart && el.tagName.toLowerCase() !== tagPart.toLowerCase()) return false;
  for (const c of classParts) {
    if (!el.classList.contains(c)) return false;
  }
  return true;
}

class MockElement {
  constructor(tagName = 'div') {
    this.nodeType = 1;
    this.tagName = tagName.toUpperCase();
    this._className = '';
    this.classList = new MockClassList(this);
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.style = {};
    this.attributes = new Map();
    this.listeners = new Map();
    this._innerHTML = '';
    this._textContent = '';
    this.scrollTop = 0;
    this.scrollHeight = 100;
    this.clientHeight = 100;
    this.title = '';
    this.value = '';
    this.open = false;
  }
  get className() {
    return this._className;
  }
  set className(val) {
    this._className = String(val || '');
    this.classList._syncFromClassName(this._className);
  }
  get isConnected() {
    return this.parentNode !== null;
  }
  get lastChild() {
    return this.children.length > 0 ? this.children[this.children.length - 1] : null;
  }
  get firstElementChild() {
    return this.children.find(c => c.nodeType === 1) || null;
  }
  get lastElementChild() {
    for (let i = this.children.length - 1; i >= 0; i--) {
      if (this.children[i].nodeType === 1) return this.children[i];
    }
    return null;
  }
  get innerHTML() {
    if (this._innerHTML) return this._innerHTML;
    return this.children.map(c => c.textContent).join('');
  }
  set innerHTML(html) {
    this._innerHTML = String(html || '');
    this.children.forEach(c => { c.parentNode = null; });
    this.children = this._innerHTML ? parseSimpleHtml(this._innerHTML, this) : [];
  }
  get textContent() {
    if (this.children.length === 0) return this._textContent;
    return this.children.map(c => c.textContent).join('');
  }
  set textContent(v) {
    this._textContent = String(v || '');
    this.children.forEach(c => { c.parentNode = null; });
    this.children = [];
  }
  setAttribute(k, v) { this.attributes.set(k, String(v)); }
  getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null; }
  hasAttribute(k) { return this.attributes.has(k); }
  removeAttribute(k) { this.attributes.delete(k); }
  appendChild(child) {
    if (!child) return child;
    if (child.isFragment) {
      const items = [...child.children];
      child.children = [];
      for (const item of items) this.appendChild(item);
      return child;
    }
    if (child.parentNode && typeof child.parentNode.removeChild === 'function') {
      child.parentNode.removeChild(child);
    }
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  insertBefore(newChild, refChild) {
    if (!newChild) return newChild;
    if (newChild.isFragment) {
      const items = [...newChild.children];
      newChild.children = [];
      for (const item of items) this.insertBefore(item, refChild);
      return newChild;
    }
    if (!refChild) return this.appendChild(newChild);
    const idx = this.children.indexOf(refChild);
    if (idx === -1) return this.appendChild(newChild);
    newChild.parentNode = this;
    this.children.splice(idx, 0, newChild);
    return newChild;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx !== -1) {
      this.children.splice(idx, 1);
      child.parentNode = null;
    }
    return child;
  }
  replaceChild(newChild, oldChild) {
    const idx = this.children.indexOf(oldChild);
    if (idx === -1) return oldChild;
    if (newChild.parentNode && typeof newChild.parentNode.removeChild === 'function') {
      newChild.parentNode.removeChild(newChild);
    }
    newChild.parentNode = this;
    oldChild.parentNode = null;
    this.children.splice(idx, 1, newChild);
    return oldChild;
  }
  replaceChildren(...nodes) {
    this.replaceChildrenCalls = (this.replaceChildrenCalls || 0) + 1;
    this.children.forEach(c => { c.parentNode = null; });
    this.children = [];
    for (const n of nodes) this.appendChild(n);
  }
  remove() {
    if (this.parentNode && typeof this.parentNode.removeChild === 'function') {
      this.parentNode.removeChild(this);
    }
  }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }
  dispatchEvent(evt) {
    const list = this.listeners.get(evt.type) || [];
    for (const fn of list) fn(evt);
  }
  click() {
    this.dispatchEvent({ type: 'click', target: this, stopPropagation: () => {}, preventDefault: () => {} });
  }
  contains(node) {
    if (node === this) return true;
    return this.children.some(c => typeof c.contains === 'function' && c.contains(node));
  }
  closest(selector) {
    let cur = this;
    while (cur) {
      if (matchesSelector(cur, selector)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }
  replaceWith(...nodes) {
    if (!this.parentNode) return;
    for (const n of nodes) this.parentNode.insertBefore(n, this);
    this.remove();
  }
  querySelectorAll(selector) {
    const selectors = selector.split(',').map(s => s.trim()).filter(Boolean);
    const results = [];
    const walk = (node) => {
      for (const c of node.children || []) {
        if (c.nodeType === 1) {
          if (selectors.some(sel => {
            const chain = sel.split(/\s+/);
            return matchesSelector(c, chain[chain.length - 1]);
          })) {
            results.push(c);
          }
          walk(c);
        }
      }
    };
    walk(this);
    return results;
  }
  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null;
  }
}

const docListeners = new Map();
const origSetTimeout = globalThis.setTimeout;
globalThis.setTimeout = (fn, ms, ...args) => {
  const t = origSetTimeout(fn, ms, ...args);
  if (t && typeof t.unref === 'function') t.unref();
  return t;
};

const origSetInterval = globalThis.setInterval;
globalThis.setInterval = (fn, ms, ...args) => {
  const t = origSetInterval(fn, ms, ...args);
  if (t && typeof t.unref === 'function') t.unref();
  return t;
};

globalThis.window = globalThis;
globalThis.window.location = new URL('http://localhost:7777/');
globalThis.window.addEventListener = () => {};
globalThis.window.removeEventListener = () => {};
globalThis.window.requestAnimationFrame = (fn) => setTimeout(fn, 0);
globalThis.window.cancelAnimationFrame = (id) => clearTimeout(id);
globalThis.window.matchMedia = () => ({ matches: false, addEventListener: () => {} });
globalThis.window.mermaid = {
  initialize: () => {},
  render: async (id) => ({ svg: `<svg data-id="${id}"></svg>` })
};
globalThis.window.marked = {
  use() {},
  setOptions() {},
  parse(md) {
    const text = String(md || '');
    const out = text.replace(/```(\w*)\n([\s\S]*?)```/g, (_, lang, code) =>
      `<pre><code class="language-${lang}">${code}</code></pre>`
    );
    return out === text ? `<p>${text}</p>` : out;
  }
};
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.document = {
  hidden: false,
  body: new MockElement('body'),
  createElement: (tag) => new MockElement(tag),
  createTextNode: (text) => new MockTextNode(text),
  createDocumentFragment: () => {
    const frag = new MockElement('#document-fragment');
    frag.isFragment = true;
    return frag;
  },
  getElementById: () => null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: (type, fn, opts) => {
    if (!docListeners.has(type)) docListeners.set(type, new Set());
    const set = docListeners.get(type);
    set.add(fn);
    if (opts && opts.signal) {
      if (opts.signal.aborted) {
        set.delete(fn);
      } else {
        opts.signal.addEventListener('abort', () => set.delete(fn), { once: true });
      }
    }
  },
  removeEventListener: (type, fn) => {
    const set = docListeners.get(type);
    if (set) set.delete(fn);
  }
};

const chat = await import('./chat.js');
const tree = await import('./tree.js');
const tabs = await import('./tabs.js');
const { state, el } = await import('./state.js');
const utils = await import('./utils.js');
const transcriptCache = await import('./transcript-cache.js');

test('scheduleActiveTurnStreamRender throttles mid-stream renders (~100ms) and skips linkify/mermaid when non-mermaid, while final flush runs full pipeline', async () => {
  const container = new MockElement('div');
  const msgEl = new MockElement('div');
  msgEl.className = 'chat-msg assistant-msg in-flight';
  const bodyEl = new MockElement('div');
  bodyEl.className = 'chat-msg-body';
  msgEl.appendChild(bodyEl);
  container.appendChild(msgEl);

  const tabObj = {
    id: 'tab-throttle-stream',
    chatMessagesEl: container,
    activeTurnMsgEl: msgEl,
    activeTurnBuffer: '',
    session: { id: 'claude-code:local:throttle-1', agent: 'claude-code', cwd: '/repo', state: 1 }
  };

  let parseCalls = 0;
  const origParse = globalThis.window.marked.parse;
  let mermaidRenderCalls = 0;
  const origMermaidRender = globalThis.window.mermaid.render;
  globalThis.window.marked.parse = (md) => {
    parseCalls += 1;
    return origParse(md);
  };
  globalThis.window.mermaid.render = async (id) => {
    mermaidRenderCalls += 1;
    return origMermaidRender(id);
  };

  try {
    let linkifyAnchorQueries = 0;
    const origQsa = bodyEl.querySelectorAll.bind(bodyEl);
    bodyEl.querySelectorAll = (sel) => {
      if (sel === 'a') linkifyAnchorQueries += 1;
      return origQsa(sel);
    };

    tabObj.activeTurnBuffer = 'Hello `web/js/chat.js` ';
    chat.scheduleActiveTurnStreamRender(tabObj);
    await new Promise(r => setTimeout(r, 15));
    assert.equal(parseCalls, 1, 'leading edge renders immediately on rAF');
    assert.equal(linkifyAnchorQueries, 0, 'mid-stream leading render must skip linkifyChatFiles');

    tabObj.activeTurnBuffer += 'chunk2 ';
    chat.scheduleActiveTurnStreamRender(tabObj);
    tabObj.activeTurnBuffer += 'chunk3 ';
    chat.scheduleActiveTurnStreamRender(tabObj);
    tabObj.activeTurnBuffer += '```js\nconst a = 1;\n```';
    chat.scheduleActiveTurnStreamRender(tabObj);

    await new Promise(r => setTimeout(r, 30));
    assert.equal(parseCalls, 1, 'rapid mid-stream updates within 100ms must stay throttled');

    await new Promise(r => setTimeout(r, 100));
    assert.equal(parseCalls, 2, 'throttled trailing render flushes once after ~100ms');
    assert.equal(mermaidRenderCalls, 0, 'non-mermaid code fence must not invoke mermaid renderer mid-stream');
    assert.equal(linkifyAnchorQueries, 0, 'linkifyChatFiles deferred until final flush');

    tabObj.activeTurnBuffer = 'See `web/js/chat.js`\n```mermaid\nflowchart TD\nA-->B\n```';
    chat.flushActiveTurnStreamRender(tabObj);
    await new Promise(r => setTimeout(r, 10));
    assert.equal(parseCalls, 3);
    assert.equal(linkifyAnchorQueries, 1, 'final flush runs linkifyChatFiles');
    assert.equal(mermaidRenderCalls, 1, 'final flush renders mermaid diagram when mermaid fence exists');
  } finally {
    chat.resetActiveTurnState(tabObj);
    globalThis.window.marked.parse = origParse;
    globalThis.window.mermaid.render = origMermaidRender;
  }
});

test('thought_delta batches DOM updates via Text.appendData, avoids repeated showInStreamActivity, and flushes before tool_start', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabObj = {
    id: 'tab-thought-batch',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: { id: 'claude-code:local:thought-batch', agent: 'claude-code', engine_type: 'headless', state: 1 }
  };

  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'Step 1 ' });
  const initialActivityEl = tabObj.activeInStreamActivityEl;
  assert.ok(initialActivityEl && initialActivityEl.isConnected);
  const textEl = initialActivityEl.querySelector('.chat-activity-text');
  let textWrites = 0;
  const origDesc = Object.getOwnPropertyDescriptor(MockElement.prototype, 'textContent');
  Object.defineProperty(textEl, 'textContent', {
    get() { return origDesc.get.call(this); },
    set(v) { textWrites += 1; origDesc.set.call(this, v); }
  });

  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'Step 2 ' });
  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'Step 3 ' });
  assert.equal(textWrites, 0, 'repeated thought_delta must not re-update existing thinking activity indicator');

  const msgEl = new MockElement('div');
  msgEl.className = 'chat-msg assistant-msg in-flight';
  const thinkSlot = new MockElement('div');
  thinkSlot.className = 'chat-thinking-slot';
  const bodyEl = new MockElement('div');
  bodyEl.className = 'chat-msg-body';
  msgEl.appendChild(thinkSlot);
  msgEl.appendChild(bodyEl);
  container.appendChild(msgEl);
  tabObj.activeTurnMsgEl = msgEl;
  tabObj.activeTurnId = 't1';

  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'Alpha ' });
  await new Promise(r => setTimeout(r, 15));

  const thinkTextEl = thinkSlot.querySelector('.thinking-text');
  assert.ok(thinkTextEl);
  assert.equal(thinkTextEl.lastChild.nodeType, 3, 'thinking-text must use a Text node');
  assert.equal(thinkTextEl.lastChild.data, 'Alpha ');

  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'Beta ' });
  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'Gamma ' });
  assert.equal(tabObj._pendingThinkingDelta, 'Beta Gamma ');

  await new Promise(r => setTimeout(r, 100));
  assert.equal(tabObj._pendingThinkingDelta, '');
  assert.equal(thinkTextEl.lastChild.data, 'Alpha Beta Gamma ');
  assert.equal(thinkTextEl.lastChild.appendDataCalls, 1, 'batched flush uses single appendData on Text node');

  chat.handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 't1', thinking: 'FinalThought' });
  const toolsSlot = new MockElement('div');
  toolsSlot.className = 'chat-tools-slot';
  msgEl.appendChild(toolsSlot);
  chat.handleChatStreamEvent(tabObj, { type: 'tool_start', turn_id: 't1', tool_name: 'read_file', tool_input: { path: 'a.js' } });
  assert.equal(tabObj._pendingThinkingDelta, '');
  assert.equal(thinkTextEl.lastChild.data, 'Alpha Beta Gamma FinalThought');

  chat.resetChatComposer(tabObj);
});

test('renderTree uses single swap, skips row DOM creation for collapsed Done/Later/groups, and populates on expand', () => {
  const prevSessions = state.sessions;
  const prevTreeNodes = state.treeNodes;
  const prevCollapsedGroups = new Set(state.collapsedGroups);
  const prevCollapsedDone = new Set(state.collapsedDoneGroups);
  const prevExpandedDone = new Set(state.expandedDoneGroups);
  const prevCollapsedLater = new Set(state.collapsedLaterGroups);
  const prevExpandedLater = new Set(state.expandedLaterGroups);
  const prevQuery = state.searchQuery;
  const prevWorkspaceId = state.activeWorkspaceId;
  const prevWorkspaces = state.workspaces;
  const prevSettings = state.settings;
  const prevTreeContainer = el.treeContainer;

  const container = new MockElement('div');
  el.treeContainer = container;

  try {
    state.workspaces = [];
    state.activeWorkspaceId = null;
    state.searchQuery = '';
    state.settings = { done_collapsed_by_default: 'true', later_collapsed_by_default: 'true' };
    state.collapsedGroups = new Set(['ProjCollapsed']);
    state.collapsedDoneGroups = new Set();
    state.expandedDoneGroups = new Set();
    state.collapsedLaterGroups = new Set();
    state.expandedLaterGroups = new Set();
    state.treeNodes = [{ path: 'ProjOpen' }, { path: 'ProjCollapsed' }];
    state.sessions = [
      { id: 's-active', name: 'Active Session', node_path: 'ProjOpen', state: 1, last_event_at: new Date().toISOString() },
      { id: 's-done-1', name: 'Done 1', node_path: 'ProjOpen', is_done: true, state: 3, last_event_at: new Date().toISOString() },
      { id: 's-done-2', name: 'Done 2', node_path: 'ProjOpen', is_done: true, state: 3, last_event_at: new Date().toISOString() },
      { id: 's-later-1', name: 'Later 1', node_path: 'ProjOpen', is_later: true, state: 3, last_event_at: new Date().toISOString() },
      { id: 's-hidden-group', name: 'Hidden Group Session', node_path: 'ProjCollapsed', state: 1, last_event_at: new Date().toISOString() }
    ];

    tree.renderTree();

    assert.equal(container.replaceChildrenCalls, 1, 'renderTree swaps built DocumentFragment in a single replaceChildren call');
    const rows = container.querySelectorAll('.session-item');
    assert.equal(rows.length, 1);
    assert.equal(rows[0].dataset.sessionId, 's-active');

    assert.equal(container.querySelector('.tree-done-count').textContent, '(2)');
    assert.equal(container.querySelector('.tree-later-count').textContent, '(1)');

    const doneHeader = container.querySelector('.tree-done-header');
    doneHeader.click();
    assert.equal(container.querySelectorAll('.session-item').length, 3, 'expanding Done renders its 2 rows');

    const laterHeader = container.querySelector('.tree-later-header');
    laterHeader.click();
    assert.equal(container.querySelectorAll('.session-item').length, 4, 'expanding Later renders its 1 row');

    state.searchQuery = 'Hidden';
    tree.renderTree();
    const searchRows = container.querySelectorAll('.session-item');
    assert.equal(searchRows.length, 1);
    assert.equal(searchRows[0].dataset.sessionId, 's-hidden-group');
  } finally {
    el.treeContainer = prevTreeContainer;
    state.sessions = prevSessions;
    state.treeNodes = prevTreeNodes;
    state.collapsedGroups = prevCollapsedGroups;
    state.collapsedDoneGroups = prevCollapsedDone;
    state.expandedDoneGroups = prevExpandedDone;
    state.collapsedLaterGroups = prevCollapsedLater;
    state.expandedLaterGroups = prevExpandedLater;
    state.searchQuery = prevQuery;
    state.activeWorkspaceId = prevWorkspaceId;
    state.workspaces = prevWorkspaces;
    state.settings = prevSettings;
  }
});

test('teardownChatInTab aborts document listeners and clears all stream, thought, and queue timers', () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => ({ items: [], paused: false, models: [] }) });
  docListeners.clear();
  const chatView = new MockElement('div');
  const tabObj = {
    id: 'tab-teardown-1',
    viewMode: 'chat',
    session: { id: 'claude-code:local:teardown-1', agent: 'claude-code', engine_type: 'headless', state: 1 }
  };

  try {
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    assert.ok(tabObj._chatAbortController, 'setupChatInterface creates _chatAbortController');
    const clickSet = docListeners.get('click');
    assert.equal(clickSet.size, 3, 'setupChatInterface registers 3 abortable document click listeners');

    let fired = 0;
    tabObj.scheduledQueueTimer = setInterval(() => { fired += 1; }, 20);
    tabObj._streamRenderTimerId = setTimeout(() => { fired += 1; }, 20);
    tabObj._streamRenderRafId = setTimeout(() => { fired += 1; }, 20);
    tabObj._thoughtRenderTimerId = setTimeout(() => { fired += 1; }, 20);
    tabObj._thoughtRenderRafId = setTimeout(() => { fired += 1; }, 20);
    tabObj._pendingThinkingDelta = 'buffered-before-teardown';

    tabs.teardownChatInTab(tabObj);

    assert.equal(tabObj._chatAbortController, null);
    assert.equal(clickSet.size, 0, 'aborting _chatAbortController removes all document click listeners');
    assert.equal(tabObj.scheduledQueueTimer, null);
    assert.equal(tabObj._streamRenderTimerId, null);
    assert.equal(tabObj._streamRenderRafId, null);
    assert.equal(tabObj._thoughtRenderTimerId, null);
    assert.equal(tabObj._thoughtRenderRafId, null);
    assert.equal(tabObj._pendingThinkingDelta, '');
    assert.equal(fired, 0);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('processNDJSONTranscript yields via setTimeout when document.hidden is true without hanging on rAF', async () => {
  const prevFetch = globalThis.fetch;
  const prevRaf = globalThis.requestAnimationFrame;
  const prevHidden = globalThis.document.hidden;
  transcriptCache.clearAllCachedTranscriptTails();

  let rafFired = false;
  globalThis.requestAnimationFrame = () => {
    // Intentionally never invoke callback to simulate background tab rAF pause;
    // processNDJSONTranscript must yield via setTimeout instead of awaiting rAF.
    rafFired = false;
    return 999;
  };
  globalThis.document.hidden = true;

  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabObj = {
    id: 'tab-hidden-ndjson',
    session: { id: 'claude-code:local:hidden-ndjson', agent: 'claude-code' },
    chatMessagesEl: container,
    ephemeralCards: []
  };

  // Build 10 NDJSON messages so startIndex (0) < firstBatchStart (5), triggering the mid-load yield
  const lines = [JSON.stringify({ type: 'meta', total: 10, window_start: 0, window_end: 10, has_more: false })];
  for (let i = 9; i >= 0; i--) {
    lines.push(JSON.stringify({
      type: 'msg',
      index: i,
      message: { role: i % 2 === 0 ? 'user' : 'assistant', content: `Hidden msg ${i}` }
    }));
  }

  globalThis.fetch = async (url) => {
    if (String(url).includes('/v1/sessions/transcript')) {
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson' }),
        text: async () => lines.join('\n')
      };
    }
    return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
  };

  try {
    let timedOut = false;
    await Promise.race([
      chat.loadChatTranscript(tabObj),
      new Promise((_, reject) => setTimeout(() => {
        timedOut = true;
        reject(new Error('loadChatTranscript hung in hidden tab'));
      }, 500))
    ]);

    assert.equal(timedOut, false);
    assert.equal(rafFired, false);
    assert.equal(container.querySelectorAll('.chat-msg').length, 10);
  } finally {
    globalThis.document.hidden = prevHidden;
    globalThis.requestAnimationFrame = prevRaf;
    globalThis.fetch = prevFetch;
    transcriptCache.clearAllCachedTranscriptTails();
  }
});

test('formatFullDateTime and formatRelativeTime produce valid formatted strings using cached Intl.DateTimeFormat', () => {
  const iso = '2025-01-15T12:30:45.000Z';
  const full1 = utils.formatFullDateTime(iso);
  const full2 = utils.formatFullDateTime(iso);
  assert.ok(full1.length > 0);
  assert.equal(full1, full2);
  assert.ok(utils.formatRelativeTime(iso).length > 0);
});

test('scheduleCachedTranscriptTail defers writes and cancels cleanly on clearCachedTranscriptTail', async () => {
  transcriptCache.clearAllCachedTranscriptTails();
  const sid = 'claude-code:local:deferred-cache-1';
  transcriptCache.scheduleCachedTranscriptTail(sid, {
    total: 1,
    startIndex: 0,
    messages: [{ role: 'user', content: 'hi' }],
    savedAt: Date.now()
  });
  transcriptCache.clearCachedTranscriptTail(sid);
  await new Promise(r => setTimeout(r, 20));
  assert.equal(transcriptCache.getCachedTranscriptTail(sid), null);

  transcriptCache.scheduleCachedTranscriptTail(sid, {
    total: 1,
    startIndex: 0,
    messages: [{ role: 'user', content: 'persisted' }],
    savedAt: Date.now()
  });
  await new Promise(r => setTimeout(r, 20));
  assert.equal(transcriptCache.getCachedTranscriptTail(sid).messages[0].content, 'persisted');
  transcriptCache.clearAllCachedTranscriptTails();
});

test('ensureActiveAssistantMessage clears _pendingThinkingDelta so rebuilt bubbles do not duplicate thinking', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabObj = {
    id: 'tab-rebuild-thinking',
    viewMode: 'chat',
    chatMessagesEl: container,
    activeTurnId: 'turn-rebuild',
    activeTurnThinking: 'Initial thought. Pending thought.',
    _pendingThinkingDelta: 'Pending thought.',
    activeTurnBuffer: '',
    session: { id: 'claude-code:local:rebuild-thinking', agent: 'claude-code', engine_type: 'headless', state: 1 }
  };

  chat.ensureActiveAssistantMessage(tabObj);
  assert.equal(tabObj._pendingThinkingDelta, '');

  chat.handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    turn_id: 'turn-rebuild',
    text: 'Answer text'
  });
  chat.handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    turn_id: 'turn-rebuild',
    tool_name: 'read_file',
    tool_input: { path: 'a.js' }
  });

  const thinkEl = container.querySelector('.chat-thinking .thinking-text');
  assert.equal(thinkEl.textContent, 'Initial thought. Pending thought.');
  chat.resetChatComposer(tabObj);
});

test('disconnectChatStream flushes pending stream and thinking deltas into connected bubble before clearing timers', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabObj = {
    id: 'tab-disconnect-flush',
    viewMode: 'chat',
    chatMessagesEl: container,
    activeTurnId: 'turn-dc',
    session: { id: 'claude-code:local:disconnect-flush', agent: 'claude-code', engine_type: 'headless', state: 1 }
  };

  chat.handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    turn_id: 'turn-dc',
    seq: 1,
    text: 'Leading'
  });
  await new Promise(r => setTimeout(r, 15));

  chat.handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    turn_id: 'turn-dc',
    seq: 2,
    text: ' Trailing'
  });
  chat.handleChatStreamEvent(tabObj, {
    type: 'thought_delta',
    turn_id: 'turn-dc',
    seq: 3,
    thinking: 'QueuedThought'
  });

  assert.ok(tabObj._streamRenderTimerId || tabObj._streamRenderRafId);
  assert.equal(tabObj._pendingThinkingDelta, 'QueuedThought');

  chat.disconnectChatStream(tabObj);

  assert.equal(tabObj._streamRenderTimerId, null);
  assert.equal(tabObj._streamRenderRafId, null);
  assert.equal(tabObj._thoughtRenderTimerId, null);
  assert.equal(tabObj._thoughtRenderRafId, null);
  assert.equal(tabObj._pendingThinkingDelta, '');
  assert.equal(tabObj.activeTurnMsgEl.querySelector('.thinking-text').textContent, 'QueuedThought');
  assert.ok(tabObj.activeTurnMsgEl.querySelector('.chat-msg-body').innerHTML.includes('Leading Trailing'));

  chat.resetChatComposer(tabObj);
});
