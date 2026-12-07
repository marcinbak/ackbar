import test from 'node:test';
import assert from 'node:assert/strict';

class ClassList {
  constructor(el) {
    this.el = el;
    this.set = new Set();
  }
  add(...classes) {
    for (const c of classes) {
      if (c) this.set.add(c);
    }
    this._sync();
  }
  remove(...classes) {
    for (const c of classes) {
      this.set.delete(c);
    }
    this._sync();
  }
  contains(cls) {
    return this.set.has(cls);
  }
  _sync() {
    this.el._className = Array.from(this.set).join(' ');
  }
}

class MockElement {
  constructor(tagName = 'div') {
    this.tagName = tagName.toUpperCase();
    this._className = '';
    this.classList = new ClassList(this);
    this.dataset = {};
    this.style = {};
    this.children = [];
    this.parentNode = null;
    this._innerHTML = '';
    this._textContent = '';
    this.scrollTop = 0;
    this.scrollHeight = 100;
    this.clientHeight = 100;
    this.listeners = new Map();
  }

  get className() {
    return this._className;
  }
  set className(val) {
    this._className = val || '';
    this.classList.set.clear();
    for (const c of this._className.split(/\s+/)) {
      if (c) this.classList.set.add(c);
    }
  }

  get isConnected() {
    return Boolean(this.parentNode);
  }

  get innerHTML() {
    return this._innerHTML;
  }
  set innerHTML(html) {
    this._innerHTML = html;
    for (const c of this.children) c.parentNode = null;
    this.children = html ? parseHtmlFragment(html, this) : [];
  }

  get textContent() {
    if (this.children.length === 0) return this._textContent;
    return this.children.map((c) => c.textContent).join(' ');
  }
  set textContent(txt) {
    this._textContent = txt;
    for (const c of this.children) c.parentNode = null;
    this.children = [];
  }

  appendChild(child) {
    if (!child) return child;
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  insertBefore(newChild, refChild) {
    if (!newChild) return newChild;
    if (!refChild) return this.appendChild(newChild);
    if (newChild.parentNode) newChild.parentNode.removeChild(newChild);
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

  replaceWith(...nodes) {
    if (!this.parentNode) return;
    for (const node of nodes) {
      this.parentNode.insertBefore(node, this);
    }
    this.remove();
  }

  remove() {
    if (this.parentNode) this.parentNode.removeChild(this);
  }

  addEventListener(event, fn) {
    if (!this.listeners.has(event)) this.listeners.set(event, []);
    this.listeners.get(event).push(fn);
  }
  click() {
    const list = this.listeners.get('click');
    if (list) {
      for (const fn of [...list]) {
        fn({ target: this, preventDefault() {}, stopPropagation() {} });
      }
    }
  }
  setAttribute(name, val) {
    this[name] = val;
  }
  getAttribute(name) {
    return this[name] ?? null;
  }
  hasAttribute(name) {
    return Boolean(this[name]);
  }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (matchesSelector(cur, sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }

  querySelector(sel) {
    const all = this.querySelectorAll(sel);
    return all.length > 0 ? all[0] : null;
  }

  querySelectorAll(sel) {
    const res = [];
    const walk = (node) => {
      for (const child of node.children) {
        if (matchesSelector(child, sel)) res.push(child);
        walk(child);
      }
    };
    walk(this);
    return res;
  }
}

function matchesSelector(el, sel) {
  if (!el || !sel) return false;
  for (const part of sel.split(/(?=[.#])/)) {
    if (!part) continue;
    if (part.startsWith('.')) {
      if (!el.classList.contains(part.slice(1))) return false;
    } else if (part.startsWith('#')) {
      if (el.id !== part.slice(1)) return false;
    } else if (el.tagName !== part.toUpperCase()) {
      return false;
    }
  }
  return true;
}

function parseHtmlFragment(html, parent) {
  const elements = [];
  let i = 0;
  while (i < html.length) {
    const openIdx = html.indexOf('<', i);
    if (openIdx === -1) {
      const text = html.slice(i).trim();
      if (text && elements.length === 0) {
        const textNode = new MockElement('span');
        textNode.parentNode = parent;
        textNode._textContent = text;
        elements.push(textNode);
      }
      break;
    }
    const closeAngle = html.indexOf('>', openIdx);
    if (closeAngle === -1) break;
    const tagContent = html.slice(openIdx + 1, closeAngle).trim();
    if (tagContent.startsWith('/') || tagContent.startsWith('!')) {
      i = closeAngle + 1;
      continue;
    }
    const spaceIdx = tagContent.search(/\s/);
    const tagName = (spaceIdx === -1 ? tagContent : tagContent.slice(0, spaceIdx)).toLowerCase();
    const attrs = spaceIdx === -1 ? '' : tagContent.slice(spaceIdx);

    const el = new MockElement(tagName);
    el.parentNode = parent;
    const classMatch = attrs.match(/class=["']([^"']+)["']/);
    if (classMatch) el.className = classMatch[1];
    const styleMatch = attrs.match(/style=["']([^"']+)["']/);
    if (styleMatch) {
      for (const part of styleMatch[1].split(';')) {
        const colon = part.indexOf(':');
        if (colon !== -1) {
          const k = part.slice(0, colon).trim();
          const v = part.slice(colon + 1).trim();
          if (k && v) el.style[k] = v;
        }
      }
    }

    let depth = 1;
    let searchPos = closeAngle + 1;
    let endTagPos = -1;
    const openRegex = new RegExp('<' + tagName + '(\\s[^>]*)?>', 'gi');
    const closeRegex = new RegExp('</' + tagName + '\\s*>', 'gi');
    while (depth > 0) {
      openRegex.lastIndex = searchPos;
      closeRegex.lastIndex = searchPos;
      const nextOpen = openRegex.exec(html);
      const nextClose = closeRegex.exec(html);
      if (!nextClose) {
        endTagPos = html.length;
        break;
      }
      if (nextOpen && nextOpen.index < nextClose.index) {
        depth++;
        searchPos = openRegex.lastIndex;
      } else {
        depth--;
        if (depth === 0) {
          endTagPos = nextClose.index;
          searchPos = closeRegex.lastIndex;
        } else {
          searchPos = closeRegex.lastIndex;
        }
      }
    }
    const inner = html.slice(closeAngle + 1, endTagPos);
    el._innerHTML = inner;
    if (inner && inner.includes('<')) {
      el.children = parseHtmlFragment(inner, el);
    } else if (inner) {
      el._textContent = inner.trim();
    }
    elements.push(el);
    i = searchPos;
  }
  return elements;
}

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
globalThis.window.marked = {
  use() {},
  setOptions() {},
  parse(md) { return `<p>${md || ''}</p>`; }
};
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.document = {
  body: new MockElement('body'),
  createElement: (tag) => new MockElement(tag),
  createDocumentFragment: () => new MockElement('div'),
  getElementById: () => null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: () => {},
  removeEventListener: () => {}
};

const {
  normalizeChecklistItems,
  renderChecklistCard,
  upsertTurnChecklistCard,
  deriveSessionChecklist,
  syncSessionProgressPanel,
  toggleSessionProgressPanel
} = await import('./chat-checklist.js');
const chat = await import('./chat.js');
const { rotateSessionTabInPlace } = await import('./chat-commands.js');
const { state } = await import('./state.js');

test('renderChecklistCard renders all 5 statuses, active_form, progress percentage, and escapes XSS', () => {
  const card = renderChecklistCard([
    { id: '1', title: 'Read files', status: 'done' },
    { id: '2', title: 'Implement fix', active_form: 'Implementing <script>fix</script>', status: 'in_progress' },
    { id: '3', title: 'Run tests', status: 'pending' },
    { id: '4', title: 'Optional docs', status: 'skipped' },
    { id: '5', title: '<img src=x onerror=alert(1)>', status: 'failed' }
  ]);

  assert.ok(card, 'expected non-null checklist card');
  assert.equal(card.className, 'chat-todo-card');
  assert.ok(card.querySelector('.chat-todo-header').textContent.includes('Task Progress (1/5)'));
  assert.equal(card.querySelector('.chat-todo-pct').textContent.trim(), '20%');
  assert.equal(card.querySelector('.chat-todo-progress-fill').style.width, '20%');

  const rows = card.querySelectorAll('.chat-todo-item');
  assert.equal(rows.length, 5);

  const expectations = [
    { cls: 'done', iconCls: 'todo-icon-completed', icon: '✓', text: 'Read files' },
    { cls: 'in_progress', iconCls: 'todo-icon-inprogress', icon: '▶', text: 'Implementing &lt;script&gt;fix&lt;/script&gt;' },
    { cls: 'pending', iconCls: 'todo-icon-pending', icon: '○', text: 'Run tests' },
    { cls: 'skipped', iconCls: 'todo-icon-skipped', icon: '–', text: 'Optional docs' },
    { cls: 'failed', iconCls: 'todo-icon-failed', icon: '✕', text: '&lt;img src=x onerror=alert(1)&gt;' }
  ];

  expectations.forEach((exp, idx) => {
    const row = rows[idx];
    assert.ok(row.classList.contains(exp.cls), `row ${idx} missing class ${exp.cls}`);
    const icon = row.querySelector('.chat-todo-status-icon');
    assert.ok(icon.classList.contains(exp.iconCls), `row ${idx} missing icon class ${exp.iconCls}`);
    assert.equal(icon.textContent.trim(), exp.icon);
    const txt = row.querySelector('.chat-todo-text').textContent.trim();
    assert.equal(txt, exp.text);
  });

  assert.equal(card.innerHTML.includes('<script>'), false);
  assert.equal(card.innerHTML.includes('<img '), false);
  assert.equal(renderChecklistCard([]), null);
  assert.equal(normalizeChecklistItems([{ title: '   ', status: 'pending' }]).length, 0);
});

test('upsertTurnChecklistCard replaces existing card in-place instead of stacking duplicates', () => {
  const msgEl = new MockElement('div');
  msgEl.className = 'chat-msg assistant-msg in-flight';
  const slot = new MockElement('div');
  slot.className = 'chat-tools-slot';
  const body = new MockElement('div');
  body.className = 'chat-msg-body';
  msgEl.appendChild(slot);
  msgEl.appendChild(body);

  upsertTurnChecklistCard(msgEl, [
    { title: 'Step 1', active_form: 'Running Step 1', status: 'in_progress' },
    { title: 'Step 2', status: 'pending' }
  ]);
  assert.equal(msgEl.querySelectorAll('.chat-todo-card').length, 1);
  assert.equal(slot.querySelectorAll('.chat-todo-card').length, 1);
  assert.equal(slot.querySelector('.chat-todo-pct').textContent.trim(), '0%');

  upsertTurnChecklistCard(msgEl, [
    { title: 'Step 1', status: 'done' },
    { title: 'Step 2', status: 'done' }
  ]);
  assert.equal(msgEl.querySelectorAll('.chat-todo-card').length, 1);
  assert.equal(slot.querySelectorAll('.chat-todo-card').length, 1);
  assert.ok(slot.querySelector('.chat-todo-header').textContent.includes('Task Progress (2/2)'));
  assert.equal(slot.querySelector('.chat-todo-pct').textContent.trim(), '100%');
});

test('chat.js createChatMessageElement and tool_start stream events render checklist-only and live updates', () => {
  const container = new MockElement('div');
  const tabObj = {
    id: 'tab-cl',
    session: { id: 'antigravity:local:sess-cl', agent: 'antigravity' },
    chatMessagesEl: container,
    activeTurnTools: []
  };

  // Historical checklist-only assistant turn (empty content & tool_calls)
  const histEl = chat.createChatMessageElement(tabObj, {
    role: 'assistant',
    content: '',
    tool_calls: [],
    checklist: [
      { title: 'Analyze', status: 'done' },
      { title: 'Verify', status: 'pending' }
    ],
    timestamp: '2026-11-25T08:00:00Z'
  });
  assert.ok(histEl);
  assert.equal(histEl.querySelectorAll('.chat-todo-card').length, 1);
  assert.ok(histEl.querySelector('.chat-tools').querySelector('.chat-todo-card'));
  assert.ok(histEl.querySelector('.chat-todo-header').textContent.includes('Task Progress (1/2)'));

  // Live SSE tool_start updates checklist in-place across two events in one turn
  chat.handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    turn_id: 't-1',
    seq: 1,
    tool_name: 'progress',
    checklist: [
      { title: 'Step A', active_form: 'Working A', status: 'in_progress' },
      { title: 'Step B', status: 'pending' }
    ]
  });
  assert.ok(tabObj.activeTurnMsgEl);
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-todo-card').length, 1);
  assert.ok(tabObj.activeTurnMsgEl.querySelector('.chat-todo-text').textContent.includes('Working A'));

  chat.handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    turn_id: 't-1',
    seq: 2,
    tool_name: 'progress',
    checklist: [
      { title: 'Step A', status: 'done' },
      { title: 'Step B', status: 'done' }
    ]
  });
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-todo-card').length, 1);
  assert.ok(tabObj.activeTurnMsgEl.querySelector('.chat-todo-header').textContent.includes('Task Progress (2/2)'));

  // Explicit clear via checklist_cleared removes active turn's checklist card in-place
  chat.handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    turn_id: 't-1',
    seq: 3,
    tool_name: 'progress',
    checklist_cleared: true
  });
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-todo-card').length, 0);
  assert.equal(tabObj.activeTurnChecklist, null);
  assert.equal(tabObj.activeTurnChecklistCleared, true);
});

test('deriveSessionChecklist walks messages and inFlightTurn in order', () => {
  assert.deepEqual(deriveSessionChecklist([], null), []);

  const msgs = [
    { role: 'user', content: 'hi' },
    {
      role: 'assistant',
      checklist: [
        { id: '1', title: 'Old step', status: 'done' },
        { id: '2', title: 'Second step', status: 'pending' }
      ]
    },
    { role: 'assistant', checklist: [] },
    { role: 'assistant', checklist_cleared: true },
    {
      role: 'assistant',
      checklist: [
        { id: '3', title: 'New step', active_form: 'Doing new step', status: 'in_progress' }
      ]
    }
  ];

  const derived = deriveSessionChecklist(msgs, null);
  assert.equal(derived.length, 1);
  assert.equal(derived[0].title, 'New step');
  assert.equal(derived[0].activeForm, 'Doing new step');
  assert.equal(derived[0].status, 'in_progress');

  const withInFlight = deriveSessionChecklist(msgs, {
    active: true,
    checklist: [
      { id: '3', title: 'New step', status: 'done' },
      { id: '4', title: 'Final step', status: 'pending' }
    ]
  });
  assert.equal(withInFlight.length, 2);
  assert.equal(withInFlight[0].status, 'done');
  assert.equal(withInFlight[1].title, 'Final step');

  const clearedByInFlight = deriveSessionChecklist(msgs, {
    active: true,
    checklist_cleared: true
  });
  assert.deepEqual(clearedByInFlight, []);
});

test('syncSessionProgressPanel and toggleSessionProgressPanel manage rail, scroll preservation, storage, and narrow overlay', () => {
  const store = new Map();
  const prevStorage = globalThis.localStorage;
  globalThis.localStorage = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: (k) => store.delete(k)
  };

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ messages: [], queue: [], models: [] }), text: async () => '' });
  try {
    const chatView = new MockElement('div');
    chatView.clientWidth = 1100;
    const tabObj = {
      id: 'tab-panel',
      session: { id: 'claude-code:local:sess-panel', agent: 'claude-code', engine_type: 'headless' }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);

    const panel = tabObj.chatProgressPanelEl;
    const toggleBtn = tabObj.chatProgressToggleBtn;
    const listEl = panel.querySelector('.chat-progress-panel-list');
    assert.ok(panel);
    assert.ok(toggleBtn);
    assert.equal(panel.style.display, 'none');
    assert.equal(toggleBtn.style.display, 'none');

    // Sync non-empty items shows rail + toggle
    const items = [
      { id: '1', title: 'Inspect', status: 'done' },
      { id: '2', title: 'Edit <script>x</script>', active_form: 'Editing <img src=x>', status: 'in_progress' }
    ];
    syncSessionProgressPanel(tabObj, items);
    assert.equal(panel.style.display, 'flex');
    assert.equal(toggleBtn.style.display, 'inline-flex');
    assert.equal(toggleBtn.textContent, '📋 1/2');
    assert.equal(panel.querySelector('.chat-progress-panel-count').textContent, '1/2');
    assert.equal(panel.querySelector('.chat-progress-panel-pct').textContent, '50%');
    assert.equal(panel.querySelector('.chat-progress-panel-fill').style.width, '50%');
    assert.equal(listEl.querySelectorAll('.chat-todo-item').length, 2);
    assert.equal(listEl.innerHTML.includes('<img '), false);

    // Same signature short-circuits DOM rewrite and preserves list scrollTop
    listEl.scrollTop = 42;
    const prevFirstRow = listEl.children[0];
    syncSessionProgressPanel(tabObj, [
      { id: '1', title: 'Inspect', status: 'done' },
      { id: '2', title: 'Edit <script>x</script>', active_form: 'Editing <img src=x>', status: 'in_progress' }
    ]);
    assert.equal(listEl.scrollTop, 42);
    assert.equal(listEl.children[0], prevFirstRow);

    // Wide toggle collapses and persists to localStorage
    toggleBtn.click();
    assert.equal(tabObj.isProgressPanelCollapsed, true);
    assert.equal(panel.style.display, 'none');
    assert.equal(store.get('ackbar.chat_progress_collapsed'), 'true');

    // Re-expand via toggleSessionProgressPanel
    toggleSessionProgressPanel(tabObj);
    assert.equal(tabObj.isProgressPanelCollapsed, false);
    assert.equal(panel.style.display, 'flex');
    assert.equal(store.get('ackbar.chat_progress_collapsed'), 'false');

    // Narrow viewport (<= 820px) toggles .panel-force-open overlay without mutating wide collapse preference
    chatView.clientWidth = 720;
    toggleBtn.click();
    assert.equal(panel.classList.contains('panel-force-open'), true);
    assert.equal(panel.style.display, 'flex');
    assert.equal(tabObj.isProgressPanelCollapsed, false);

    tabObj.chatProgressCloseBtn.click();
    assert.equal(panel.classList.contains('panel-force-open'), false);
    assert.equal(tabObj.isProgressPanelCollapsed, false);

    // Empty checklist hides panel, hides toggle, and clears .panel-force-open
    panel.classList.add('panel-force-open');
    syncSessionProgressPanel(tabObj, []);
    assert.equal(panel.style.display, 'none');
    assert.equal(toggleBtn.style.display, 'none');
    assert.equal(panel.classList.contains('panel-force-open'), false);

    // Works safely when localStorage is unavailable
    globalThis.localStorage = undefined;
    chatView.clientWidth = 1100;
    syncSessionProgressPanel(tabObj, items);
    assert.equal(panel.style.display, 'flex');
    toggleSessionProgressPanel(tabObj);
    assert.equal(panel.style.display, 'none');
  } finally {
    globalThis.localStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('handleChatStreamEvent checklist_update updates inline card and side panel without adding tool pills', () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ messages: [], queue: [], models: [] }), text: async () => '' });
  try {
  const chatView = new MockElement('div');
  chatView.clientWidth = 1200;
  const tabObj = {
    id: 'tab-claude-cu',
    session: { id: 'claude-code:local:sess-cu', agent: 'claude-code', engine_type: 'headless' }
  };
  chat.setupChatInterface(tabObj, chatView, tabObj.session);

  // Initial empty TodoWrite tool_start adds 1 tool call (no checklist yet)
  chat.handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    turn_id: 't-cu',
    seq: 1,
    tool_name: 'TodoWrite',
    tool_input: {}
  });
  assert.equal(tabObj.activeTurnTools.length, 1);
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-tool-call-item').length, 1);
  assert.equal(tabObj.chatProgressPanelEl.style.display, 'none');

  // checklist_update updates inline card + side panel without adding another tool entry
  chat.handleChatStreamEvent(tabObj, {
    type: 'checklist_update',
    turn_id: 't-cu',
    seq: 2,
    tool_name: 'TodoWrite',
    checklist: [
      { id: '1', title: 'Step 1', status: 'done' },
      { id: '2', title: 'Step 2', active_form: 'Working Step 2', status: 'in_progress' }
    ]
  });
  assert.equal(tabObj.activeTurnTools.length, 1);
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-tool-call-item').length, 1);
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-todo-card').length, 1);
  const todoTexts = tabObj.activeTurnMsgEl.querySelectorAll('.chat-todo-text');
  assert.equal(todoTexts.length, 2);
  assert.ok(todoTexts[1].textContent.includes('Working Step 2'));
  assert.equal(tabObj.activeTurnChecklist.length, 2);
  assert.equal(tabObj.activeTurnChecklistCleared, false);
  assert.equal(tabObj.chatProgressPanelEl.style.display, 'flex');
  assert.equal(tabObj.chatProgressToggleBtn.textContent, '📋 1/2');

  // resetActiveTurnState clears turn checklist state without wiping sessionChecklist
  chat.resetActiveTurnState(tabObj);
  assert.equal(tabObj.activeTurnChecklist, null);
  assert.equal(tabObj.activeTurnChecklistCleared, false);
  assert.equal(tabObj.sessionChecklist.length, 2);
  assert.equal(tabObj.chatProgressPanelEl.style.display, 'flex');

  // checklist_update with checklist_cleared clears both inline card and side panel
  chat.handleChatStreamEvent(tabObj, {
    type: 'checklist_update',
    turn_id: 't-cu',
    seq: 3,
    tool_name: 'TodoWrite',
    checklist_cleared: true
  });
  assert.equal(tabObj.activeTurnTools.length, 0);
  assert.equal(tabObj.activeTurnChecklist, null);
  assert.equal(tabObj.activeTurnChecklistCleared, true);
  assert.equal(tabObj.activeTurnMsgEl.querySelectorAll('.chat-todo-card').length, 0);
  assert.equal(tabObj.chatProgressPanelEl.style.display, 'none');
  assert.equal(tabObj.chatProgressToggleBtn.style.display, 'none');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('loadChatTranscript syncs progress panel for transcript messages, in-flight restore, and empty transcripts', async () => {
  const prevFetch = globalThis.fetch;
  let mockPayload = {
    messages: [
      { role: 'user', content: 'Implement feature', turn_id: 't1', timestamp: '2026-12-07T10:00:00Z' },
      { role: 'assistant', content: 'Working', turn_id: 't1', in_flight: true, timestamp: '2026-12-07T10:00:01Z' }
    ],
    in_flight_turn: {
      turn_id: 't1',
      active: true,
      assistant_text: 'Working',
      checklist: [
        { id: '1', title: 'Read files', status: 'done' },
        { id: '2', title: 'Wire side panel', active_form: 'Wiring side panel', status: 'in_progress' }
      ]
    }
  };
  globalThis.fetch = async () => ({
    ok: true,
    headers: { get: () => 'application/json' },
    json: async () => mockPayload,
    text: async () => ''
  });

  try {
    const chatView = new MockElement('div');
    chatView.clientWidth = 1200;
    const tabObj = {
      id: 'tab-transcript-cl',
      session: { id: 'claude-code:local:sess-tr', agent: 'claude-code', engine_type: 'headless' }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    await tabObj._inFlightTranscriptPromise;

    assert.equal(tabObj.chatProgressPanelEl.style.display, 'flex');
    assert.equal(tabObj.chatProgressToggleBtn.textContent, '📋 1/2');
    assert.equal(tabObj.activeTurnChecklist.length, 2);
    assert.equal(tabObj.activeTurnChecklistCleared, false);

    // Empty transcript clears stale progress panel
    tabObj.activeTurnMsgEl = null;
    mockPayload = { messages: [] };
    await chat.loadChatTranscript(tabObj);
    assert.equal(tabObj.sessionChecklist.length, 0);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'none');
    assert.equal(tabObj.chatProgressToggleBtn.style.display, 'none');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('finalizeTranscriptLoad and rotateSessionTabInPlace do not override inFlightTurn or leak expired checklists', async () => {
  const prevFetch = globalThis.fetch;
  let mockPayload = {
    messages: [],
    in_flight_turn: {
      turn_id: 't-active',
      active: true,
      checklist: [{ id: '1', title: 'Daemon active step', status: 'in_progress' }]
    }
  };
  globalThis.fetch = async () => ({
    ok: true,
    headers: { get: () => 'application/json' },
    json: async () => mockPayload,
    text: async () => ''
  });

  try {
    const chatView = new MockElement('div');
    chatView.clientWidth = 1200;
    const oldSess = { id: 'claude-code:local:sess-old', agent: 'claude-code', engine_type: 'headless' };
    const tabObj = { id: oldSess.id, session: oldSess };
    chat.setupChatInterface(tabObj, chatView, oldSess);
    await tabObj._inFlightTranscriptPromise;

    // 1. Active daemon inFlightTurn takes precedence over recent lastCompletedTurn
    tabObj.activeTurnMsgEl = null;
    tabObj.lastCompletedTurn = {
      checklist: [{ id: '9', title: 'Old completed step', status: 'done' }],
      checklistCleared: false,
      timestamp: Date.now()
    };
    await chat.loadChatTranscript(tabObj);
    assert.equal(tabObj.sessionChecklist.length, 1);
    assert.equal(tabObj.sessionChecklist[0].title, 'Daemon active step');

    // 2. Expired lastCompletedTurn (>10s old) is ignored and cleared
    tabObj.lastCompletedTurn = {
      checklist: [{ id: '9', title: 'Expired step', status: 'done' }],
      checklistCleared: false,
      timestamp: Date.now() - 15000
    };
    mockPayload = { messages: [] };
    await chat.loadChatTranscript(tabObj);
    assert.equal(tabObj.lastCompletedTurn, null);
    assert.equal(tabObj.sessionChecklist.length, 0);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'none');

    // 3. rotateSessionTabInPlace clears checklist state so new session starts empty
    tabObj.lastCompletedTurn = {
      checklist: [{ id: '5', title: 'Rotated stale step', status: 'done' }],
      checklistCleared: false,
      timestamp: Date.now()
    };
    tabObj.activeTurnChecklist = [{ id: '5', title: 'Rotated stale step', status: 'done' }];
    tabObj.activeTurnChecklistCleared = true;
    syncSessionProgressPanel(tabObj, [{ id: '5', title: 'Rotated stale step', status: 'done' }]);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'flex');

    const newSess = { id: 'claude-code:local:sess-new', agent: 'claude-code', engine_type: 'headless' };
    state.openTabs.set(oldSess.id, tabObj);
    await rotateSessionTabInPlace(tabObj, oldSess.id, newSess, null);
    assert.equal(tabObj.lastCompletedTurn, null);
    assert.equal(tabObj.activeTurnChecklist, null);
    assert.equal(tabObj.activeTurnChecklistCleared, false);
    assert.equal(tabObj.sessionChecklist.length, 0);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'none');
    state.openTabs.delete(newSess.id);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('interactive_block resets activeTurnChecklist and activeTurnChecklistCleared via resetActiveTurnState', () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ messages: [], queue: [], models: [] }), text: async () => '' });

  try {
    const chatView = new MockElement('div');
    chatView.clientWidth = 1100;
    const tabObj = {
      id: 'tab-ib-cl',
      session: { id: 'claude-code:local:sess-ib', agent: 'claude-code', engine_type: 'headless' }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);

    chat.handleChatStreamEvent(tabObj, {
      type: 'checklist_update',
      turn_id: 't-ib',
      seq: 1,
      tool_name: 'TodoWrite',
      checklist: [{ id: '1', title: 'Step before prompt', status: 'in_progress' }]
    });
    assert.equal(tabObj.activeTurnChecklist.length, 1);
    assert.equal(tabObj.activeTurnChecklistCleared, false);

    chat.handleChatStreamEvent(tabObj, {
      type: 'interactive_block',
      turn_id: 't-ib',
      seq: 2,
      tool_name: 'AskUserQuestion',
      blocked: { request_id: 'req-1', kind: 'question', prompt: 'Pick one', options: ['A', 'B'] }
    });
    assert.equal(tabObj.activeTurnChecklist, null);
    assert.equal(tabObj.activeTurnChecklistCleared, false);

    // Also verify activeTurnChecklistCleared resets cleanly on interactive_block
    tabObj.activeTurnChecklistCleared = true;
    chat.handleChatStreamEvent(tabObj, {
      type: 'interactive_block',
      turn_id: 't-ib-2',
      seq: 3,
      tool_name: 'AskUserQuestion',
      blocked: { request_id: 'req-2', kind: 'question', prompt: 'Next?', options: ['Yes'] }
    });
    assert.equal(tabObj.activeTurnChecklist, null);
    assert.equal(tabObj.activeTurnChecklistCleared, false);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('widening past 820px clears panel-force-open and reconciles aria-expanded and display', () => {
  const prevFetch = globalThis.fetch;
  const prevRO = globalThis.ResizeObserver;
  const prevStorage = globalThis.localStorage;
  const store = new Map();
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ messages: [], queue: [], models: [] }), text: async () => '' });
  globalThis.localStorage = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: (k) => store.delete(k)
  };

  let observerCb = null;
  let disconnectCount = 0;
  globalThis.ResizeObserver = class MockResizeObserver {
    constructor(cb) {
      observerCb = cb;
    }
    observe() {}
    disconnect() {
      disconnectCount++;
    }
  };

  try {
    // 1. Collapsed on wide, then opened as narrow overlay, then widened past 820px
    store.set('ackbar.chat_progress_collapsed', 'true');
    const chatView = new MockElement('div');
    chatView.clientWidth = 700;
    const tabObj = {
      id: 'tab-resize-1',
      session: { id: 'claude-code:local:sess-rz1', agent: 'claude-code', engine_type: 'headless' }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    assert.ok(tabObj.progressPanelResizeObserver);

    const items = [{ id: '1', title: 'Track resize', status: 'in_progress' }];
    syncSessionProgressPanel(tabObj, items);
    tabObj.chatProgressToggleBtn.click();
    assert.equal(tabObj.chatProgressPanelEl.classList.contains('panel-force-open'), true);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'flex');
    assert.equal(tabObj.chatProgressToggleBtn.getAttribute('aria-expanded'), 'true');

    chatView.clientWidth = 1000;
    observerCb([{ target: chatView, contentRect: { width: 1000 } }]);
    assert.equal(tabObj.chatProgressPanelEl.classList.contains('panel-force-open'), false);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'none');
    assert.equal(tabObj.chatProgressToggleBtn.getAttribute('aria-expanded'), 'false');

    // 2. Expanded on wide, opened as narrow overlay, then widened past 820px -> becomes flex rail with aria-expanded=true
    store.set('ackbar.chat_progress_collapsed', 'false');
    chatView.clientWidth = 700;
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    assert.equal(disconnectCount, 1);

    syncSessionProgressPanel(tabObj, items);
    tabObj.chatProgressToggleBtn.click();
    assert.equal(tabObj.chatProgressPanelEl.classList.contains('panel-force-open'), true);

    chatView.clientWidth = 960;
    observerCb([{ target: chatView, contentRect: { width: 960 } }]);
    assert.equal(tabObj.chatProgressPanelEl.classList.contains('panel-force-open'), false);
    assert.equal(tabObj.chatProgressPanelEl.style.display, 'flex');
    assert.equal(tabObj.chatProgressToggleBtn.getAttribute('aria-expanded'), 'true');
  } finally {
    globalThis.ResizeObserver = prevRO;
    globalThis.localStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});
