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
  toggle(cls, force) {
    if (force !== undefined) {
      if (force) this.add(cls);
      else this.remove(cls);
      return force;
    }
    if (this.contains(cls)) {
      this.remove(cls);
      return false;
    }
    this.add(cls);
    return true;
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
    this.id = '';
    this.type = '';
    this.name = '';
    this.value = '';
    this.checked = false;
    this.disabled = false;
    this.readOnly = false;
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

  get lastElementChild() {
    return this.children.length > 0 ? this.children[this.children.length - 1] : null;
  }

  get firstElementChild() {
    return this.children.length > 0 ? this.children[0] : null;
  }

  get nextElementSibling() {
    if (!this.parentNode) return null;
    const siblings = this.parentNode.children;
    const idx = siblings.indexOf(this);
    return (idx >= 0 && idx < siblings.length - 1) ? siblings[idx + 1] : null;
  }
  get nextSibling() {
    return this.nextElementSibling;
  }

  get previousElementSibling() {
    if (!this.parentNode) return null;
    const siblings = this.parentNode.children;
    const idx = siblings.indexOf(this);
    return idx > 0 ? siblings[idx - 1] : null;
  }
  get previousSibling() {
    return this.previousElementSibling;
  }

  get firstChild() {
    return this.firstElementChild;
  }

  get lastChild() {
    return this.lastElementChild;
  }

  get innerHTML() {
    return this._innerHTML;
  }
  set innerHTML(html) {
    this._innerHTML = html;
    for (const c of this.children) {
      c.parentNode = null;
    }
    this.children = [];
    if (!html) return;
    this.children = parseHtmlFragment(html, this);
  }

  get textContent() {
    if (this.children.length === 0) return this._textContent;
    return this.children.map(c => c.textContent).join(' ');
  }
  set textContent(txt) {
    this._textContent = txt;
    for (const c of this.children) {
      c.parentNode = null;
    }
    this.children = [];
  }

  appendChild(child) {
    if (!child) return child;
    if (child.isFragment) {
      const fragmentChildren = [...child.children];
      for (const fc of fragmentChildren) {
        this.appendChild(fc);
      }
      return child;
    }
    if (child.parentNode) {
      child.parentNode.removeChild(child);
    }
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  insertBefore(newChild, refChild) {
    if (!newChild) return newChild;
    if (newChild.isFragment) {
      const fragmentChildren = [...newChild.children];
      for (const fc of fragmentChildren) {
        this.insertBefore(fc, refChild);
      }
      return newChild;
    }
    if (!refChild) return this.appendChild(newChild);
    if (newChild.parentNode) {
      newChild.parentNode.removeChild(newChild);
    }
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
    if (newChild.parentNode) {
      newChild.parentNode.removeChild(newChild);
    }
    newChild.parentNode = this;
    oldChild.parentNode = null;
    this.children.splice(idx, 1, newChild);
    return oldChild;
  }

  replaceWith(...nodes) {
    if (!this.parentNode) return;
    for (const node of nodes) {
      this.parentNode.insertBefore(node, this);
    }
    this.remove();
  }

  remove() {
    if (this.parentNode) {
      this.parentNode.removeChild(this);
    }
  }

  cloneNode(deep = false) {
    const copy = new MockElement(this.tagName);
    copy.className = this.className;
    copy.dataset = { ...this.dataset };
    copy.style = { ...this.style };
    copy._innerHTML = this._innerHTML;
    copy._textContent = this._textContent;
    copy.id = this.id;
    copy.title = this.title;
    copy.type = this.type;
    copy.name = this.name;
    copy.value = this.value;
    copy.checked = this.checked;
    copy.disabled = this.disabled;
    copy.readOnly = this.readOnly;
    if (deep) {
      for (const child of this.children) {
        copy.appendChild(child.cloneNode(true));
      }
    }
    return copy;
  }

  addEventListener(event, fn) {
    if (!this.listeners.has(event)) {
      this.listeners.set(event, []);
    }
    this.listeners.get(event).push(fn);
  }

  removeEventListener(event, fn) {
    const list = this.listeners.get(event);
    if (list) {
      const idx = list.indexOf(fn);
      if (idx !== -1) list.splice(idx, 1);
    }
  }

  focus() {}
  blur() {}
  scrollIntoView() {}

  after(...nodes) {
    if (!this.parentNode) return;
    const siblings = this.parentNode.children;
    const idx = siblings.indexOf(this);
    if (idx === -1) return;
    let nextIdx = idx + 1;
    for (const node of nodes) {
      if (!node) continue;
      if (node.parentNode) node.parentNode.removeChild(node);
      node.parentNode = this.parentNode;
      siblings.splice(nextIdx, 0, node);
      nextIdx++;
    }
  }

  click() {
    if (this.disabled) return;
    if (this.tagName === 'INPUT' && this.type === 'checkbox') {
      this.checked = !this.checked;
      this.dispatchEvent({ type: 'change', target: this, preventDefault() {}, stopPropagation() {} });
    } else if (this.tagName === 'INPUT' && this.type === 'radio') {
      if (this.name) {
        let root = this;
        while (root.parentNode) root = root.parentNode;
        for (const r of root.querySelectorAll('input[type="radio"]')) {
          if (r.name === this.name) r.checked = false;
        }
      }
      this.checked = true;
      this.dispatchEvent({ type: 'change', target: this, preventDefault() {}, stopPropagation() {} });
    }
    const list = this.listeners.get('click');
    if (list) {
      for (const fn of [...list]) {
        fn({ target: this, preventDefault() {}, stopPropagation() {} });
      }
    }
  }

  dispatchEvent(evt) {
    const type = evt?.type || 'click';
    const list = this.listeners.get(type);
    if (list) {
      for (const fn of [...list]) {
        fn(evt);
      }
    }
  }

  closest(sel) {
    let cur = this;
    while (cur) {
      if (matchesSelector(cur, sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }

  contains(target) {
    let cur = target;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  hasAttribute(name) {
    if (name.startsWith('data-')) {
      const camel = name.slice(5).replace(/-([a-z])/g, (_, l) => l.toUpperCase());
      if (Object.prototype.hasOwnProperty.call(this.dataset, camel)) return true;
    }
    return Boolean(this.dataset[name] || this[name]);
  }
  getAttribute(name) {
    if (name.startsWith('data-')) {
      const camel = name.slice(5).replace(/-([a-z])/g, (_, l) => l.toUpperCase());
      if (Object.prototype.hasOwnProperty.call(this.dataset, camel)) return this.dataset[camel];
    }
    return this.dataset[name] || this[name] || null;
  }
  setAttribute(name, val) {
    this[name] = val;
  }
  removeAttribute(name) {
    delete this[name];
  }

  querySelector(sel) {
    const all = this.querySelectorAll(sel);
    return all.length > 0 ? all[0] : null;
  }

  querySelectorAll(sel) {
    const res = [];
    const traverse = (node) => {
      for (const child of node.children) {
        if (matchesSelector(child, sel)) {
          res.push(child);
        }
        traverse(child);
      }
    };
    traverse(this);
    return res;
  }
}

function matchesSelector(el, sel) {
  if (!el || !sel) return false;
  if (sel === '*') return true;
  if (sel.includes(',')) {
    return sel.split(',').some((sub) => matchesSelector(el, sub.trim()));
  }
  const notRegex = /:not\(([^)]+)\)/g;
  let notParts = [];
  let notMatch;
  while ((notMatch = notRegex.exec(sel)) !== null) {
    notParts.push(notMatch[1]);
  }
  const baseSel = sel.replace(notRegex, '');
  for (const notPart of notParts) {
    if (matchesSelector(el, notPart)) return false;
  }
  if (!baseSel) return true;

  const attrSelectors = [];
  let strippedSel = baseSel.replace(/\[([^\]]+)\]/g, (_, expr) => {
    attrSelectors.push(expr.trim());
    return '';
  });

  const pseudoSelectors = [];
  strippedSel = strippedSel.replace(/:([a-zA-Z0-9_-]+)/g, (_, pseudo) => {
    pseudoSelectors.push(pseudo);
    return '';
  });

  for (const expr of attrSelectors) {
    const eqMatch = expr.match(/^([a-zA-Z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s]+))$/);
    if (eqMatch) {
      const attrName = eqMatch[1];
      const expected = eqMatch[2] ?? eqMatch[3] ?? eqMatch[4];
      const actual = el[attrName] !== undefined ? String(el[attrName]) : el.getAttribute(attrName);
      if (actual !== expected) return false;
    } else if (!el.hasAttribute(expr)) {
      return false;
    }
  }

  for (const pseudo of pseudoSelectors) {
    if (pseudo === 'checked' && !el.checked) return false;
    if (pseudo === 'disabled' && !el.disabled) return false;
  }

  const parts = strippedSel.split(/(?=[.#])/);
  for (const p of parts) {
    if (!p) continue;
    if (p.startsWith('.')) {
      const cls = p.slice(1);
      if (!el.classList || !el.classList.contains(cls)) return false;
    } else if (p.startsWith('#')) {
      const id = p.slice(1);
      if (el.id !== id) return false;
    } else {
      if (el.tagName !== p.toUpperCase()) return false;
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

    const isSelfClosing = tagContent.endsWith('/') || /^(input|img|br|hr|source)\b/i.test(tagContent);
    const spaceIdx = tagContent.search(/\s/);
    const tagName = (spaceIdx === -1
      ? (isSelfClosing && tagContent.endsWith('/') ? tagContent.slice(0, -1) : tagContent)
      : tagContent.slice(0, spaceIdx)).toLowerCase();
    const attrs = spaceIdx === -1 ? '' : tagContent.slice(spaceIdx, isSelfClosing && tagContent.endsWith('/') ? -1 : undefined);

    const el = new MockElement(tagName);
    el.parentNode = parent;

    const classMatch = attrs.match(/class=["']([^"']+)["']/);
    if (classMatch) {
      el.className = classMatch[1];
    }
    const titleMatch = attrs.match(/title=["']([^"']*)["']/);
    if (titleMatch) {
      el.title = titleMatch[1];
    }
    const dataMatches = attrs.matchAll(/data-([a-zA-Z0-9-]+)=["']([^"']*)["']/g);
    for (const dm of dataMatches) {
      const camelKey = dm[1].replace(/-([a-z])/g, (_, l) => l.toUpperCase());
      el.dataset[camelKey] = dm[2];
    }
    const styleMatch = attrs.match(/style=["']([^"']+)["']/);
    if (styleMatch) {
      for (const part of styleMatch[1].split(';')) {
        const colon = part.indexOf(':');
        if (colon !== -1) {
          const k = part.slice(0, colon).trim().replace(/-([a-z])/g, (_, l) => l.toUpperCase());
          const v = part.slice(colon + 1).trim();
          if (k && v) el.style[k] = v;
        }
      }
    }
    const attrTokenRegex = /([a-zA-Z0-9_-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
    for (const am of attrs.matchAll(attrTokenRegex)) {
      const attrName = am[1].toLowerCase();
      const attrVal = am[2] ?? am[3] ?? am[4];
      if (attrName === 'id' && attrVal !== undefined) el.id = attrVal;
      else if (attrName === 'type' && attrVal !== undefined) el.type = attrVal;
      else if (attrName === 'name' && attrVal !== undefined) el.name = attrVal;
      else if (attrName === 'value' && attrVal !== undefined) el.value = attrVal;
      else if (attrName === 'accept' && attrVal !== undefined) el.accept = attrVal;
      else if (attrName === 'placeholder' && attrVal !== undefined) el.placeholder = attrVal;
      else if (attrName === 'src' && attrVal !== undefined) el.src = attrVal.replace(/&amp;/g, '&').replace(/&quot;/g, '"').replace(/&#39;/g, "'");
      else if (attrName === 'checked') el.checked = attrVal !== 'false';
      else if (attrName === 'disabled') el.disabled = attrVal !== 'false';
      else if (attrName === 'readonly') el.readOnly = attrVal !== 'false';
    }

    if (isSelfClosing) {
      elements.push(el);
      i = closeAngle + 1;
      continue;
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

// Global mocks setup
const origSetTimeout = globalThis.setTimeout;
globalThis.setTimeout = (fn, ms, ...args) => {
  const timer = origSetTimeout(fn, ms, ...args);
  if (timer && typeof timer.unref === 'function') {
    timer.unref();
  }
  return timer;
};

const origSetInterval = globalThis.setInterval;
globalThis.setInterval = (fn, ms, ...args) => {
  const timer = origSetInterval(fn, ms, ...args);
  if (timer && typeof timer.unref === 'function') {
    timer.unref();
  }
  return timer;
};

globalThis.window = globalThis;
globalThis.window.location = new URL('http://localhost:7777/');
globalThis.window.addEventListener = () => {};
globalThis.window.removeEventListener = () => {};
globalThis.window.requestAnimationFrame = (fn) => setTimeout(fn, 0);
globalThis.window.cancelAnimationFrame = (id) => clearTimeout(id);
globalThis.window.open = () => null;
globalThis.window.marked = {
  use(ext) {
    if (ext && ext.renderer) this._renderer = ext.renderer;
  },
  setOptions(opts) {
    if (opts && opts.renderer) this._renderer = opts.renderer;
  },
  parse(md) {
    let parsed = (md || '')
      .replace(/\[(.*?)\]\((.*?)\)/g, (_, text, href) => {
        if (this._renderer && typeof this._renderer.link === 'function') {
          return this._renderer.link(href, '', text);
        }
        return `<a href="${href}">${text}</a>`;
      })
      .replace(/\*\*(.*?)\*\*/g, '<strong>$1</strong>')
      .replace(/__(.*?)__/g, '<strong>$1</strong>');
    return `<p>${parsed}</p>`;
  }
};
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.document = {
  body: new MockElement('body'),
  createElement: (tag) => new MockElement(tag),
  createDocumentFragment: () => {
    const f = new MockElement('#document-fragment');
    f.isFragment = true;
    return f;
  },
  getElementById: () => null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: () => {},
  removeEventListener: () => {}
};

// Import chat module
const chat = await import('./chat.js');
const {
  isPromptInTranscriptTail,
  loadChatTranscript,
  loadOlderTranscriptMessages,
  sendChatPrompt,
  connectChatStream,
  disconnectChatStream,
  handleChatStreamEvent,
  renderInteractiveBlockCard,
  renderConfigPopoverContent,
  setChatSending,
  hideInStreamActivity,
  pauseInStreamActivity,
  resumeInStreamActivity,
  formatModelLabel,
  formatEffortLabel,
  getAgentModelOptions,
  GROK_DEFAULT_MODELS,
  updateStatusPills,
  toggleChatConfigPopover,
  createChatMessageElement,
  clearCachedTranscriptTail,
  clearAllCachedTranscriptTails
} = chat;

const transcriptCache = await import('./transcript-cache.js');

const chatAuth = await import('./chat-auth.js');
const {
  isSafeHTTPSUrl,
  renderAuthCard,
  mountMCPStatus,
  invalidateMCPStatusCache
} = chatAuth;

const {
  hasMarkdownSyntax,
  sanitizeRenderedMarkdownHtml,
  ensureExternalLinksTargetBlank,
  renderMarkdown
} = await import('./utils.js');
const { state, getChatDraft, clearChatDraft } = await import('./state.js');

test('isPromptInTranscriptTail validates tail message matching and timestamp sanity', () => {
  assert.equal(isPromptInTranscriptTail([], 'fix login', Date.now()), false);

  const t1 = [
    { role: 'user', content: 'fix login', rawPrompt: 'fix login' }
  ];
  assert.equal(isPromptInTranscriptTail(t1, 'fix login', Date.now()), true);

  const now = Date.now();
  const t2 = [
    { role: 'user', content: 'fix login', rawPrompt: 'fix login', timestamp: new Date(now - 1000).toISOString() },
    { role: 'assistant', content: 'checking files...', timestamp: new Date(now - 500).toISOString() }
  ];
  assert.equal(isPromptInTranscriptTail(t2, 'fix login', now), true);

  // Stale identical prompt from minutes ago should NOT match new prompt
  const staleTime = now - 120000;
  const t3 = [
    { role: 'user', content: 'fix login', rawPrompt: 'fix login', timestamp: new Date(staleTime).toISOString() },
    { role: 'assistant', content: 'done earlier', timestamp: new Date(staleTime + 5000).toISOString() }
  ];
  assert.equal(isPromptInTranscriptTail(t3, 'fix login', now), false);

  // Short prompt prefix in previous turn should NOT match new longer prompt starting with same prefix
  const t4 = [
    { role: 'user', content: 'run', rawPrompt: 'run', timestamp: new Date(now - 2000).toISOString() },
    { role: 'assistant', content: 'done', timestamp: new Date(now - 1000).toISOString() }
  ];
  assert.equal(isPromptInTranscriptTail(t4, 'run all benchmarks', now), false);
});

test('handleChatStreamEvent turn_start does not drop new user prompt when preceded by identical prompt in completed turn', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const userMsgEl = new MockElement('div');
  userMsgEl.className = 'chat-msg user-msg';
  userMsgEl.dataset.rawPrompt = 'continue';
  userMsgEl.innerHTML = '<div class="chat-msg-body">continue</div>';
  container.appendChild(userMsgEl);

  const assistantMsgEl = new MockElement('div');
  assistantMsgEl.className = 'chat-msg assistant-msg';
  assistantMsgEl.innerHTML = '<div class="chat-msg-body">Working on it</div>';
  container.appendChild(assistantMsgEl);

  const tabObj = {
    id: 'tab-test-identical-turn',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: { id: 'claude-code:local:sess-identical', agent: 'claude-code', state: 0 }
  };

  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    text: 'continue',
    timestamp: new Date().toISOString()
  });

  const userBubbles = container.querySelectorAll('.chat-msg.user-msg');
  assert.equal(userBubbles.length, 2, 'Must append a new user bubble for Turn 2 rather than dropping it');
});

test('preserves in-flight user prompt across session switch and avoids duplicate after turn_complete', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const inputEl = new MockElement('textarea');
  inputEl.value = 'Investigate memory leak';

  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const tabObj = {
    id: 'tab-test-1',
    viewMode: 'chat',
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatSendBtn: sendBtn,
    chatCancelBtn: cancelBtn,
    chatStatusBadge: statusBadge,
    pendingAttachments: [],
    session: {
      id: 'claude-code:local:sess-in-flight-test',
      agent: 'claude-code',
      state: 0
    }
  };

  let mockTranscriptMessages = [];
  globalThis.fetch = async (url, opts = {}) => {
    const urlStr = String(url);
    if (urlStr.includes('/v1/sessions/prompt')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({ status: 'started' })
      };
    }
    if (urlStr.includes('/v1/sessions/transcript')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          messages: mockTranscriptMessages
        })
      };
    }
    if (urlStr.includes('/v1/sessions/queue')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({ items: [], paused: false })
      };
    }
    if (urlStr.includes('/v1/sessions')) {
      return {
        ok: true,
        status: 200,
        json: async () => []
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  // 1. Send chat prompt
  await sendChatPrompt(tabObj);

  assert.ok(tabObj.inFlightPrompt, 'tabObj.inFlightPrompt should be set');
  assert.equal(tabObj.inFlightPrompt.text, 'Investigate memory leak');
  const userBubblesAfterSend = container.querySelectorAll('.chat-msg.user-msg');
  assert.equal(userBubblesAfterSend.length, 1, 'Should render optimistic user bubble');

  // 2. Receive turn_start SSE event
  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    text: 'Investigate memory leak',
    timestamp: new Date().toISOString()
  });

  assert.ok(tabObj.inFlightPrompt, 'tabObj.inFlightPrompt should remain alive after turn_start');
  assert.equal(tabObj.sending, true, 'tabObj.sending should be true');

  // 3. Switch away and switch back: call loadChatTranscript while transcript on disk only has prior messages (or empty)
  mockTranscriptMessages = [
    { role: 'user', content: 'Prior question', rawPrompt: 'Prior question', timestamp: new Date(Date.now() - 60000).toISOString() },
    { role: 'assistant', content: 'Prior answer', timestamp: new Date(Date.now() - 50000).toISOString() }
  ];

  await loadChatTranscript(tabObj);

  // Verify the sent user prompt bubble was preserved in chatMessagesEl
  const userBubblesAfterSwitch = container.querySelectorAll('.chat-msg.user-msg');
  assert.equal(userBubblesAfterSwitch.length, 2, 'Should contain prior user msg AND preserved in-flight user msg');
  assert.ok(userBubblesAfterSwitch[1].textContent.includes('Investigate memory leak'));

  // 4. Turn finishes: receive turn_complete SSE event and reload transcript with the completed turn
  mockTranscriptMessages = [
    { role: 'user', content: 'Prior question', rawPrompt: 'Prior question', timestamp: new Date(Date.now() - 60000).toISOString() },
    { role: 'assistant', content: 'Prior answer', timestamp: new Date(Date.now() - 50000).toISOString() },
    { role: 'user', content: 'Investigate memory leak', rawPrompt: 'Investigate memory leak', timestamp: new Date().toISOString() },
    { role: 'assistant', content: 'Identified leak in cache map.', timestamp: new Date().toISOString() }
  ];

  handleChatStreamEvent(tabObj, {
    type: 'turn_complete',
    text: 'Identified leak in cache map.',
    timestamp: new Date().toISOString()
  });

  // Verify tabObj.inFlightPrompt was cleared
  assert.equal(tabObj.inFlightPrompt, null, 'tabObj.inFlightPrompt should be null after turn_complete');

  // loadChatTranscript runs on turn_complete. Let us await an explicit load to ensure transcript is updated
  await loadChatTranscript(tabObj);

  const finalUserBubbles = container.querySelectorAll('.chat-msg.user-msg');
  assert.equal(finalUserBubbles.length, 2, 'Must not duplicate the in-flight user prompt bubble');
  const finalAssistantBubbles = container.querySelectorAll('.chat-msg.assistant-msg');
  assert.equal(finalAssistantBubbles.length, 2, 'Should have 2 assistant bubbles');
});

test('avoids duplicate assistant bubbles and DOM wipe when reconciling multi-block response and duplicate turn_complete', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const inputEl = new MockElement('textarea');
  inputEl.value = 'Check status';

  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const tabObj = {
    id: 'tab-test-no-blink-dup',
    viewMode: 'chat',
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatSendBtn: sendBtn,
    chatCancelBtn: cancelBtn,
    chatStatusBadge: statusBadge,
    pendingAttachments: [],
    session: {
      id: 'claude-code:local:sess-no-blink-dup',
      agent: 'claude-code',
      engine_type: 'headless',
      state: 0
    }
  };

  let mockTranscriptMessages = [];
  globalThis.fetch = async (url) => {
    const urlStr = String(url);
    if (urlStr.includes('/v1/sessions/prompt')) {
      return { ok: true, status: 200, json: async () => ({ status: 'running' }) };
    }
    if (urlStr.includes('/v1/sessions/transcript')) {
      return { ok: true, status: 200, json: async () => ({ messages: mockTranscriptMessages }) };
    }
    if (urlStr.includes('/v1/sessions/queue')) {
      return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
    }
    if (urlStr.includes('/v1/sessions')) {
      return { ok: true, status: 200, json: async () => [] };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  await sendChatPrompt(tabObj);

  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    text: 'Check status',
    timestamp: new Date().toISOString()
  });

  handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    text: 'Part 1.\n\nPart 2.'
  });

  // On-disk transcript uses single newline between text blocks
  mockTranscriptMessages = [
    { role: 'user', content: 'Check status', rawPrompt: 'Check status', timestamp: new Date().toISOString() },
    { role: 'assistant', content: 'Part 1.\nPart 2.', timestamp: new Date().toISOString() }
  ];

  handleChatStreamEvent(tabObj, {
    type: 'turn_complete',
    text: 'Part 1.\n\nPart 2.',
    timestamp: new Date().toISOString()
  });

  // Duplicate turn_complete must not create a second assistant bubble
  handleChatStreamEvent(tabObj, {
    type: 'turn_complete',
    text: 'Part 1.\n\nPart 2.',
    timestamp: new Date().toISOString()
  });

  const existingAssistantEl = container.querySelectorAll('.chat-msg.assistant-msg')[0];
  assert.ok(existingAssistantEl, 'Assistant bubble should exist');

  await loadChatTranscript(tabObj);

  const assistantBubbles = container.querySelectorAll('.chat-msg.assistant-msg');
  assert.equal(assistantBubbles.length, 1, 'Must have exactly 1 assistant bubble without duplication');
  assert.equal(assistantBubbles[0], existingAssistantEl, 'Should reuse existing assistant DOM node without wiping innerHTML');
  assert.ok(!tabObj._pendingTranscriptFollowup, 'Should not schedule 600ms follow-up reload loop when text matches');
});

test('does not duplicate in-flight user prompt when transcript has partial assistant output before turn_start SSE or with attachments after >5s', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const inputEl = new MockElement('textarea');
  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const turnStartIso = new Date(Date.now() - 25000).toISOString();
  const partialAssistantIso = new Date(Date.now() - 20000).toISOString();

  // Part A: Newly opened / switched tab loads transcript with [user, assistant(partial)] and active_prompt BEFORE turn_start SSE arrives
  const tabObj = {
    id: 'tab-test-partial-assistant-switch',
    viewMode: 'chat',
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatSendBtn: sendBtn,
    chatCancelBtn: cancelBtn,
    chatStatusBadge: statusBadge,
    pendingAttachments: [],
    session: {
      id: 'antigravity:local:sess-partial-switch',
      agent: 'antigravity',
      engine_type: 'headless',
      state: 1
    }
  };

  let mockTranscriptMessages = [
    { role: 'user', content: 'Fix duplicate prompt', rawPrompt: 'Fix duplicate prompt', timestamp: turnStartIso },
    { role: 'assistant', content: '', thinking: 'Analyzing...', tool_calls: ['Read (web/js/chat.js)'], timestamp: partialAssistantIso }
  ];
  let mockActivePrompt = {
    text: 'Fix duplicate prompt',
    timestamp: turnStartIso
  };

  globalThis.fetch = async (url) => {
    const urlStr = String(url);
    if (urlStr.includes('/v1/sessions/transcript')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          messages: mockTranscriptMessages,
          active_prompt: mockActivePrompt
        })
      };
    }
    if (urlStr.includes('/v1/sessions/queue')) {
      return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  await loadChatTranscript(tabObj);
  assert.equal(container.querySelectorAll('.chat-msg.user-msg').length, 1, 'Should render 1 user bubble from transcript');
  assert.ok(tabObj.inFlightPrompt, 'Should bind tabObj.inFlightPrompt from active_prompt metadata');

  // Initial turn_start SSE arrives after loadChatTranscript already rendered the partial assistant message
  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    text: 'Fix duplicate prompt',
    timestamp: turnStartIso
  });

  assert.equal(
    container.querySelectorAll('.chat-msg.user-msg').length,
    1,
    'Must not append a second user bubble when turn_start arrives after partial assistant output is on disk'
  );

  // Subsequent loadChatTranscript >25s into the turn with attachment prompt must also not duplicate the user prompt
  const attachPromptDaemon = 'Inspect screenshot\n\n[Attached file: "/tmp/screen.png"]\nPlease inspect the attached file.';
  const attachPromptDisk = 'Inspect screenshot\n\n[Attached file: "/tmp/screen.png"]';
  tabObj.inFlightPrompt = null;
  mockActivePrompt = {
    text: attachPromptDaemon,
    timestamp: turnStartIso
  };
  mockTranscriptMessages = [
    { role: 'user', content: attachPromptDisk, rawPrompt: attachPromptDisk, timestamp: turnStartIso },
    { role: 'assistant', content: '', thinking: 'Checking screenshot...', tool_calls: ['Read (/tmp/screen.png)'], timestamp: partialAssistantIso }
  ];

  // Simulate turn_start arriving BEFORE loadChatTranscript with Date.now() vs turnStartIso
  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    text: attachPromptDaemon,
    timestamp: turnStartIso
  });

  await loadChatTranscript(tabObj);

  assert.equal(
    container.querySelectorAll('.chat-msg.user-msg').length,
    1,
    'Must not duplicate attachment user prompt when reloading transcript mid-turn after >20s tool execution'
  );
});

test('restores in_flight_turn from spool on tab switch and continues streaming from last_seq without gaps or duplicates', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabEl = new MockElement('div');
  tabEl.className = 'tab active';
  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const openedUrls = [];
  class MockEventSource {
    static OPEN = 1;
    static CLOSED = 2;
    constructor(url) {
      this.url = url;
      this.readyState = MockEventSource.OPEN;
      openedUrls.push(url);
    }
    close() {
      this.readyState = MockEventSource.CLOSED;
    }
  }
  const prevEventSource = globalThis.EventSource;
  globalThis.EventSource = MockEventSource;

  try {
    const turnStartIso = new Date().toISOString();
    const tabObj = {
      id: 'tab-spool-restore',
      viewMode: 'chat',
      tabEl,
      chatMessagesEl: container,
      chatSendBtn: sendBtn,
      chatCancelBtn: cancelBtn,
      chatStatusBadge: statusBadge,
      session: {
        id: 'claude-code:local:sess-spool-restore',
        agent: 'claude-code',
        engine_type: 'headless',
        state: 1
      }
    };

    globalThis.fetch = async (url) => {
      const urlStr = String(url);
      if (urlStr.includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            messages: [
              {
                role: 'user',
                content: 'Explain worker reattachment',
                timestamp: turnStartIso,
                turn_id: 'turn-42',
                in_flight: true
              },
              {
                role: 'assistant',
                content: 'First chunk. ',
                thinking: 'Checking spool...',
                tool_calls: ['Read: internal/daemon/headless_worker.go'],
                timestamp: turnStartIso,
                turn_id: 'turn-42',
                in_flight: true
              }
            ],
            in_flight_turn: {
              turn_id: 'turn-42',
              last_seq: 4,
              active: true,
              prompt: 'Explain worker reattachment',
              assistant_text: 'First chunk. ',
              thinking: 'Checking spool...',
              tool_calls: ['Read: internal/daemon/headless_worker.go'],
              timestamp: turnStartIso
            },
            active_prompt: {
              text: 'Explain worker reattachment',
              timestamp: turnStartIso,
              turn_id: 'turn-42'
            }
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
    };

    await loadChatTranscript(tabObj);
    assert.equal(tabObj.activeTurnId, 'turn-42');
    assert.equal(tabObj.lastStreamSeq, 4);
    assert.equal(tabObj.sending, true);
    assert.equal(container.querySelectorAll('.chat-msg.user-msg').length, 1);
    assert.equal(container.querySelectorAll('.chat-msg.assistant-msg.in-flight').length, 1);

    connectChatStream(tabObj);
    assert.equal(openedUrls.length, 1);
    assert.ok(openedUrls[0].includes('turn_id=turn-42'), 'SSE URL must carry turn_id');
    assert.ok(openedUrls[0].includes('after_seq=4'), 'SSE URL must carry after_seq=4');

    handleChatStreamEvent(tabObj, {
      turn_id: 'turn-42',
      seq: 4,
      type: 'text_delta',
      text: 'First chunk. '
    });
    assert.equal(tabObj.activeTurnBuffer, 'First chunk. ');

    handleChatStreamEvent(tabObj, {
      turn_id: 'turn-42',
      seq: 5,
      type: 'text_delta',
      text: 'Second chunk.'
    });
    await new Promise((r) => setTimeout(r, 15));

    assert.equal(tabObj.lastStreamSeq, 5);
    assert.equal(tabObj.activeTurnBuffer, 'First chunk. Second chunk.');
    assert.equal(container.querySelectorAll('.chat-msg.assistant-msg').length, 1);
    assert.ok(container.querySelectorAll('.chat-msg.assistant-msg')[0].textContent.includes('First chunk. Second chunk.'));
  } finally {
    globalThis.EventSource = prevEventSource;
  }
});

test('connectChatStream reconnects with updated after_seq and deduplicates mid-turn and post-turn jsonl flushes by turn_id', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabEl = new MockElement('div');
  tabEl.className = 'tab active';
  const inputEl = new MockElement('textarea');
  inputEl.value = 'Run diagnostics';
  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const openedSources = [];
  class MockEventSource {
    static OPEN = 1;
    static CLOSED = 2;
    constructor(url) {
      this.url = url;
      this.readyState = MockEventSource.OPEN;
      openedSources.push(this);
    }
    close() {
      this.readyState = MockEventSource.CLOSED;
    }
  }
  const prevEventSource = globalThis.EventSource;
  globalThis.EventSource = MockEventSource;

  try {
    const turnIso = new Date().toISOString();
    const tabObj = {
      id: 'tab-sse-reconnect-dedup',
      viewMode: 'chat',
      tabEl,
      chatMessagesEl: container,
      chatInputEl: inputEl,
      chatSendBtn: sendBtn,
      chatCancelBtn: cancelBtn,
      chatStatusBadge: statusBadge,
      pendingAttachments: [],
      session: {
        id: 'claude-code:local:sess-reconnect-dedup',
        agent: 'claude-code',
        engine_type: 'headless',
        state: 0
      }
    };

    let transcriptPayload = { messages: [] };
    globalThis.fetch = async (url) => {
      const urlStr = String(url);
      if (urlStr.includes('/v1/sessions/prompt')) {
        return { ok: true, status: 200, json: async () => ({ status: 'running' }) };
      }
      if (urlStr.includes('/v1/sessions/transcript')) {
        return { ok: true, status: 200, json: async () => transcriptPayload };
      }
      if (urlStr.includes('/v1/sessions/queue')) {
        return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
      }
      if (urlStr.includes('/v1/sessions')) {
        return { ok: true, status: 200, json: async () => [] };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    };

    await sendChatPrompt(tabObj);
    assert.equal(openedSources.length, 1);

    handleChatStreamEvent(tabObj, {
      turn_id: 'turn-99',
      seq: 1,
      type: 'turn_start',
      text: 'Run diagnostics',
      timestamp: turnIso
    });
    handleChatStreamEvent(tabObj, {
      turn_id: 'turn-99',
      seq: 2,
      type: 'text_delta',
      text: 'Diagnostics: '
    });
    await new Promise((r) => setTimeout(r, 15));

    openedSources[0].close();
    connectChatStream(tabObj);
    assert.equal(openedSources.length, 2);
    assert.ok(openedSources[1].url.includes('turn_id=turn-99'));
    assert.ok(openedSources[1].url.includes('after_seq=2'));

    transcriptPayload = {
      messages: [
        { role: 'user', content: 'Run diagnostics', timestamp: turnIso, turn_id: 'turn-99', in_flight: true },
        { role: 'assistant', content: 'Diagnostics: ', timestamp: turnIso, turn_id: 'turn-99', in_flight: true }
      ],
      in_flight_turn: {
        turn_id: 'turn-99',
        last_seq: 2,
        active: true,
        prompt: 'Run diagnostics',
        assistant_text: 'Diagnostics: ',
        timestamp: turnIso
      }
    };
    await loadChatTranscript(tabObj);
    assert.equal(container.querySelectorAll('.chat-msg.user-msg').length, 1, 'Zero duplicate user bubbles on mid-turn flush');
    assert.equal(container.querySelectorAll('.chat-msg.assistant-msg').length, 1, 'Zero duplicate assistant bubbles on mid-turn flush');

    handleChatStreamEvent(tabObj, {
      turn_id: 'turn-99',
      seq: 3,
      type: 'text_delta',
      text: 'all green.'
    });
    transcriptPayload = {
      messages: [
        { role: 'user', content: 'Run diagnostics', timestamp: turnIso, turn_id: 'turn-99' },
        { role: 'assistant', content: 'Diagnostics: all green.', timestamp: turnIso, turn_id: 'turn-99' }
      ]
    };
    handleChatStreamEvent(tabObj, {
      turn_id: 'turn-99',
      seq: 4,
      type: 'turn_complete',
      text: 'Diagnostics: all green.',
      timestamp: turnIso
    });
    await loadChatTranscript(tabObj);

    assert.equal(container.querySelectorAll('.chat-msg.user-msg').length, 1, 'Zero duplicate user bubbles after post-turn flush');
    assert.equal(container.querySelectorAll('.chat-msg.assistant-msg').length, 1, 'Zero duplicate assistant bubbles after post-turn flush');
    assert.equal(tabObj.lastStreamSeq, 4);
  } finally {
    globalThis.EventSource = prevEventSource;
  }
});

test('isSafeHTTPSUrl blocks insecure schemes, credentials, whitespace, and control chars', () => {
  assert.equal(isSafeHTTPSUrl('https://accounts.google.com/o/oauth2/v2/auth?client_id=123'), true);
  assert.equal(isSafeHTTPSUrl('https://claude.ai/login?code=abc'), true);

  // Insecure schemes
  assert.equal(isSafeHTTPSUrl('http://localhost:8080/oauth'), false);
  assert.equal(isSafeHTTPSUrl('javascript:alert(1)'), false);
  assert.equal(isSafeHTTPSUrl('file:///etc/passwd'), false);
  assert.equal(isSafeHTTPSUrl('data:text/html,<script>alert(1)</script>'), false);

  // Credentials embedded in URL
  assert.equal(isSafeHTTPSUrl('https://user:pass@accounts.google.com/oauth'), false);
  assert.equal(isSafeHTTPSUrl('https://user@accounts.google.com/oauth'), false);

  // Whitespace and control characters
  assert.equal(isSafeHTTPSUrl('https://accounts.google.com/oauth\n'), false);
  assert.equal(isSafeHTTPSUrl('https://accounts.google.com/oauth\t'), false);
  assert.equal(isSafeHTTPSUrl('https://accounts.google.com/oauth\x00'), false);
  assert.equal(isSafeHTTPSUrl('https://accounts.google.com/oauth?q=foo bar'), false);

  // Non-string, empty, overly long
  assert.equal(isSafeHTTPSUrl(''), false);
  assert.equal(isSafeHTTPSUrl(null), false);
  assert.equal(isSafeHTTPSUrl(undefined), false);
  assert.equal(isSafeHTTPSUrl(12345), false);
  assert.equal(isSafeHTTPSUrl('https://example.com/' + 'a'.repeat(4100)), false);
});

test('handleChatStreamEvent renders live .card-auth on interactive_block event', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-auth-block',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: {
      id: 'claude-code:local:sess-auth',
      agent: 'claude-code',
      state: 1
    }
  };

  handleChatStreamEvent(tabObj, {
    type: 'interactive_block',
    tool_name: 'run_command',
    blocked: {
      kind: 'auth',
      auth_kind: 'plugin',
      auth_target: 'plugin:gslides',
      auth_server: 'gslides',
      reason: "Google Workspace plugin 'gslides' requires sign-in.",
      question: 'Sign in to gslides to continue?',
      options: ['Sign in', 'Retry', 'Dismiss']
    }
  });

  const authCard = container.querySelector('.chat-interactive-card.card-auth');
  assert.ok(authCard, 'Must render .chat-interactive-card.card-auth');
  assert.equal(tabObj.session.state, 2, 'Session state must become Blocked (2)');
  assert.equal(tabObj.session.blocked?.auth_server, 'gslides');

  const serverBadge = authCard.querySelector('.interactive-card-badge-server');
  assert.ok(serverBadge);
  assert.equal(serverBadge.textContent, 'gslides');

  const title = authCard.querySelector('.interactive-card-title');
  assert.ok(title);
  assert.equal(title.textContent, 'Sign in to gslides to continue?');

  const btnLaunch = authCard.querySelector('.btn-auth-launch');
  assert.ok(btnLaunch, 'Must render launch button');
  assert.ok(btnLaunch.textContent.includes('Sign in to gslides'));

  const btnRetry = authCard.querySelector('.btn-auth-retry');
  assert.ok(btnRetry, 'Must render retry button');

  const btnTerminal = authCard.querySelector('.btn-auth-terminal');
  assert.ok(btnTerminal, 'Must render terminal button');

  const btnDismiss = authCard.querySelector('.btn-auth-dismiss');
  assert.ok(btnDismiss, 'Must render dismiss button');
});

test('renderInteractiveBlockCard renders pre-expanded auth card when flow_id and auth_url exist on session reload', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-auth-reload',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: {
      id: 'antigravity:local:sess-auth-reload',
      agent: 'antigravity',
      state: 2,
      blocked: {
        kind: 'auth',
        auth_kind: 'plugin',
        auth_target: 'plugin:gdrive',
        auth_server: 'gdrive',
        auth_url: 'https://accounts.google.com/o/oauth2/v2/auth?flow_id=123',
        flow_id: 'flow-auth-456',
        reason: 'Google Workspace plugin gdrive requires authentication.',
        question: 'Sign in to gdrive to continue?'
      }
    }
  };

  renderInteractiveBlockCard(tabObj, tabObj.session.blocked);

  const authCard = container.querySelector('.chat-interactive-card.card-auth');
  assert.ok(authCard, 'Must render card-auth on reload');

  const btnLaunch = authCard.querySelector('.btn-auth-launch');
  assert.ok(btnLaunch.textContent.includes('Open Sign-In Link Again'), 'Launch button indicates existing flow');

  const callbackContainer = authCard.querySelector('.auth-callback-container');
  assert.ok(callbackContainer, 'Callback container must exist');
  assert.notEqual(callbackContainer.style.display, 'none', 'Callback container must be pre-expanded when flow exists');

  const callbackInput = authCard.querySelector('.auth-callback-input');
  assert.ok(callbackInput, 'Must have callback input for pasting redirect URL or code');
});

test('remote callback submission posts to /v1/sessions/auth-callback and marks card answered', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-auth-cb',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: {
      id: 'antigravity:local:sess-cb',
      agent: 'antigravity',
      state: 2,
      blocked: {
        kind: 'auth',
        auth_kind: 'plugin',
        auth_target: 'plugin:gsheets',
        auth_server: 'gsheets',
        auth_url: 'https://accounts.google.com/o/oauth2/v2/auth?client_id=gsheets',
        flow_id: 'flow-sheets-789'
      }
    }
  };

  renderInteractiveBlockCard(tabObj, tabObj.session.blocked);
  const authCard = container.querySelector('.card-auth');

  const callbackInput = authCard.querySelector('.auth-callback-input');
  callbackInput.value = 'http://127.0.0.1:8085/?code=4/0Abc123&state=xyz';

  let postedUrl = '';
  let postedBody = null;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    postedUrl = String(url);
    postedBody = opts.body ? JSON.parse(opts.body) : null;
    return {
      ok: true,
      status: 200,
      json: async () => ({ completed: true, message: 'Authentication successful' })
    };
  };

  try {
    const btnComplete = authCard.querySelector('.btn-auth-complete');
    btnComplete.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.ok(postedUrl.includes('/v1/sessions/auth-callback'), 'Must fetch /v1/sessions/auth-callback');
    assert.equal(postedBody?.session_id, 'antigravity:local:sess-cb');
    assert.equal(postedBody?.flow_id, 'flow-sheets-789');
    assert.equal(postedBody?.callback_url, 'http://127.0.0.1:8085/?code=4/0Abc123&state=xyz');

    assert.ok(authCard.classList.contains('answered'), 'Card must be marked answered upon completion');
    const actionsEl = authCard.querySelector('.interactive-card-actions');
    assert.ok(actionsEl.textContent.includes('Authentication Complete'));
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('auth card terminal, retry, and dismiss action triggers execute appropriate flows', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  let respondCalls = [];
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    const urlStr = String(url);
    if (urlStr.includes('/v1/sessions/respond')) {
      respondCalls.push(opts.body ? JSON.parse(opts.body) : {});
      return { ok: true, status: 200, json: async () => ({ status: 'resumed' }) };
    }
    if (urlStr.includes('/v1/sessions/take-wheel')) {
      respondCalls.push({ action: 'take-wheel' });
      return { ok: true, status: 200, json: async () => ({ status: 'detached' }) };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    // 1. Dismiss action
    const tabDismiss = {
      id: 'tab-dismiss',
      chatMessagesEl: container,
      session: { id: 'claude-code:local:sess-dismiss', agent: 'claude-code', state: 2 }
    };
    renderInteractiveBlockCard(tabDismiss, {
      kind: 'auth',
      auth_target: 'plugin:gslides',
      auth_server: 'gslides'
    });
    let card = container.querySelector('.card-auth');
    const btnDismiss = card.querySelector('.btn-auth-dismiss');
    btnDismiss.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(respondCalls.length, 1);
    assert.equal(respondCalls[0].action, 'dismiss');
    assert.equal(tabDismiss.session.state, 3, 'Dismiss updates session state to Running/Detached (3)');
    assert.equal(tabDismiss.session.blocked, null);
    assert.ok(card.classList.contains('answered'));

    // 2. Retry action
    respondCalls = [];
    const tabRetry = {
      id: 'tab-retry',
      chatMessagesEl: container,
      session: { id: 'claude-code:local:sess-retry', agent: 'claude-code', state: 2 }
    };
    renderInteractiveBlockCard(tabRetry, {
      kind: 'auth',
      auth_target: 'plugin:gdocs',
      auth_server: 'gdocs'
    });
    card = container.querySelector('.card-auth:not(.answered)');
    const btnRetry = card.querySelector('.btn-auth-retry');
    btnRetry.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(respondCalls.length, 1);
    assert.equal(respondCalls[0].action, 'retry');
    assert.equal(tabRetry.session.state, 1, 'Retry updates session state to Active (1)');
    assert.equal(tabRetry.session.blocked, null);
    assert.ok(card.classList.contains('answered'));

    // 3. Terminal action
    respondCalls = [];
    const tabTerminal = {
      id: 'tab-terminal',
      chatMessagesEl: container,
      session: { id: 'claude-code:local:sess-terminal', agent: 'claude-code', state: 2 }
    };
    renderInteractiveBlockCard(tabTerminal, {
      kind: 'auth',
      auth_target: 'agent:agy',
      auth_server: 'antigravity'
    });
    card = container.querySelector('.card-auth:not(.answered)');
    const btnTerminal = card.querySelector('.btn-auth-terminal');
    btnTerminal.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(respondCalls.length, 1);
    assert.equal(respondCalls[0].action, 'take-wheel');
    assert.equal(container.querySelector('.card-auth:not(.answered)'), null, 'Card removed when taking terminal wheel');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('mountMCPStatus renders server and plugin health pills with sign-in and inline callback flow', async () => {
  const container = new MockElement('div');
  const sessionId = 'antigravity:local:sess-popover';
  const tabObj = {
    id: 'tab-mcp-status',
    session: { id: sessionId, agent: 'antigravity' }
  };

  let fetchedUrls = [];
  let postCalls = [];
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    const urlStr = String(url);
    fetchedUrls.push(urlStr);
    if (urlStr.includes('/mcp-status')) {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          servers: [
            { name: 'stripe', target: 'mcp:stripe', transport: 'stdio', status: 'needs_auth', auth_supported: true }
          ],
          plugins: [
            { name: 'gslides', target: 'plugin:gslides', installed: true, authenticated: false },
            { name: 'gdocs', target: 'plugin:gdocs', installed: true, authenticated: true }
          ]
        })
      };
    }
    if (urlStr.includes('/auth-tool')) {
      postCalls.push({ url: urlStr, body: JSON.parse(opts.body) });
      return {
        ok: true,
        status: 200,
        json: async () => ({
          flow_id: 'flow-slides-999',
          auth_url: 'https://accounts.google.com/o/oauth2/v2/auth?scope=slides'
        })
      };
    }
    if (urlStr.includes('/auth-callback')) {
      postCalls.push({ url: urlStr, body: JSON.parse(opts.body) });
      return {
        ok: true,
        status: 200,
        json: async () => ({ completed: true })
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    await mountMCPStatus(container, sessionId, tabObj);

    assert.ok(fetchedUrls.some((u) => u.includes('/mcp-status')));
    const rows = container.querySelectorAll('.mcp-pill-row');
    assert.equal(rows.length, 3, 'Must render 1 MCP server + 2 plugin rows');

    const gdocsRow = rows.find((r) => r.dataset.target === 'plugin:gdocs');
    assert.ok(gdocsRow);
    const docsStatus = gdocsRow.querySelector('.status-ok');
    assert.ok(docsStatus);
    assert.ok(docsStatus.textContent.includes('Signed in'));

    const gslidesRow = rows.find((r) => r.dataset.target === 'plugin:gslides');
    assert.ok(gslidesRow);
    const slidesStatus = gslidesRow.querySelector('.status-warn');
    assert.ok(slidesStatus);
    assert.ok(slidesStatus.textContent.includes('Needs auth'));

    const btnPluginSignin = gslidesRow.querySelector('.btn-plugin-signin');
    assert.ok(btnPluginSignin, 'Unauthenticated plugin has sign in button');

    btnPluginSignin.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(postCalls.length, 1);
    assert.equal(postCalls[0].body.target, 'plugin:gslides');

    const inlineRow = container.querySelector('.mcp-inline-callback-row');
    assert.ok(inlineRow, 'Must inject inline callback row upon starting auth flow');

    const inInput = inlineRow.querySelector('.mcp-inline-input');
    inInput.value = 'http://127.0.0.1:8085/?code=4/authcode123';
    const subBtn = inlineRow.querySelector('.btn-mcp-submit-cb');
    subBtn.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(postCalls.length, 2);
    assert.equal(postCalls[1].body.flow_id, 'flow-slides-999');
    assert.equal(postCalls[1].body.callback_url, 'http://127.0.0.1:8085/?code=4/authcode123');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('updateShellModeHint toggles .chat-input-shell-mode badge when input begins with !', async () => {
  const { updateShellModeHint } = await import('./chat-commands.js');

  const composerBox = document.createElement('div');
  composerBox.className = 'chat-composer-box';
  const textarea = document.createElement('textarea');
  textarea.className = 'chat-composer-textarea';
  composerBox.appendChild(textarea);

  const tabObj = {
    chatComposerBox: composerBox,
    chatInputEl: textarea
  };

  // 1. Initial state: normal input -> no badge
  textarea.value = 'hello world';
  updateShellModeHint(tabObj);
  let badge = composerBox.querySelector('.chat-input-shell-mode');
  assert.ok(!badge || badge.style.display === 'none');

  // 2. Typing !ls -la -> shows shell mode badge
  textarea.value = '!ls -la';
  updateShellModeHint(tabObj);
  badge = composerBox.querySelector('.chat-input-shell-mode');
  assert.ok(badge, 'Badge element should be created');
  assert.equal(badge.style.display, 'inline-flex');
  assert.ok(badge.textContent.includes('SHELL'));

  // 3. Clear ! -> hides badge
  textarea.value = 'ls -la';
  updateShellModeHint(tabObj);
  assert.equal(badge.style.display, 'none');
});

test('interceptChatInput executes shell command and renders .chat-bash-card with attach action', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');

  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const tabObj = {
    id: 'claude-code:local:shell-test-1',
    session: { id: 'claude-code:local:shell-test-1', agent: 'claude-code' },
    chatMessagesEl: container,
    chatInputEl: inputEl,
    ephemeralCards: []
  };

  const prevFetch = globalThis.fetch;
  let shellCalled = false;
  globalThis.fetch = async (url, opts) => {
    if (String(url).includes('/shell')) {
      shellCalled = true;
      const body = JSON.parse(opts.body);
      assert.equal(body.command, 'git status -s');
      return {
        ok: true,
        status: 200,
        json: async () => ({
          command: 'git status -s',
          cwd: '/repo',
          stdout: 'M web/js/chat.js',
          stderr: '',
          exit_code: 0,
          duration_ms: 12,
          timed_out: false,
          truncated: false
        })
      };
    }
    return { ok: true, json: async () => ({}) };
  };

  try {
    inputEl.value = '! git status -s';
    const intercepted = await interceptChatInput(tabObj, '! git status -s');
    assert.equal(intercepted, true, 'Shell command should be intercepted');
    assert.equal(shellCalled, true, 'Shell API must be invoked');
    assert.equal(inputEl.value, '', 'Input should be cleared');

    const bashCard = container.querySelector('.chat-bash-card');
    assert.ok(bashCard, 'Should render .chat-bash-card');
    assert.ok(bashCard.textContent.includes('M web/js/chat.js'));

    const attachBtn = bashCard.querySelector('.btn-bash-attach');
    assert.ok(attachBtn, 'Must render [+ Attach to Prompt] button');
    attachBtn.click();

    assert.ok(inputEl.value.includes('```sh\n$ git status -s\nM web/js/chat.js\n```'));
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('interceptChatInput handles /effort on antigravity without PATCHing config', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');

  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const tabObj = {
    id: 'antigravity:local:agy-1',
    session: { id: 'antigravity:local:agy-1', agent: 'antigravity' },
    chatMessagesEl: container,
    chatInputEl: inputEl,
    ephemeralCards: []
  };

  let configPatchCalled = false;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    if (String(url).includes('/config')) {
      configPatchCalled = true;
    }
    return { ok: true, json: async () => ({}) };
  };

  try {
    inputEl.value = '/effort high';
    const intercepted = await interceptChatInput(tabObj, '/effort high');
    assert.equal(intercepted, true);
    assert.equal(configPatchCalled, false, 'Must not patch config on antigravity for effort');
    const notice = container.querySelector('.chat-config-notice');
    assert.ok(notice);
    assert.ok(notice.textContent.includes('Antigravity models encode reasoning effort in model tiers'));
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('interceptChatInput handles /mcp mounting status card', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');

  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const tabObj = {
    id: 'claude-code:local:mcp-test-1',
    session: { id: 'claude-code:local:mcp-test-1', agent: 'claude-code' },
    chatMessagesEl: container,
    chatInputEl: inputEl,
    ephemeralCards: []
  };

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => {
    return {
      ok: true,
      json: async () => ({
        configured_count: 1,
        active_count: 1,
        servers: [
          { name: 'sqlite', status: 'connected', scope: 'project', transport: 'stdio' }
        ]
      })
    };
  };

  try {
    inputEl.value = '/mcp';
    const intercepted = await interceptChatInput(tabObj, '/mcp');
    assert.equal(intercepted, true);
    const mcpCard = container.querySelector('.chat-inspect-mcp');
    assert.ok(mcpCard, 'Must append .chat-inspect-mcp ephemeral card');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('loadChatTranscript renders reverse-streamed NDJSON progressively with bottom-up order and load-more banner', async () => {
  const container = document.createElement('div');
  const tabObj = {
    id: 'claude-code:local:ndjson-sess',
    session: { id: 'claude-code:local:ndjson-sess', agent: 'claude-code' },
    chatMessagesEl: container,
    ephemeralCards: []
  };

  const total = 30;
  const encoder = new TextEncoder();
  const chunks = [];

  // Line 1: meta
  chunks.push(`{"type":"meta","total":${total},"session_id":"claude-code:local:ndjson-sess"}\n`);

  // Lines in reverse order from 29 down to 0
  for (let i = total - 1; i >= 0; i--) {
    const role = (i % 2 === 0) ? 'user' : 'assistant';
    const msg = { role, content: `Message ${i}` };
    chunks.push(`{"type":"msg","index":${i},"message":${JSON.stringify(msg)}}\n`);
  }

  const stream = new ReadableStream({
    start(controller) {
      for (const c of chunks) {
        controller.enqueue(encoder.encode(c));
      }
      controller.close();
    }
  });

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    if (String(url).includes('/v1/sessions/transcript')) {
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson; charset=utf-8' }),
        body: stream
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    await loadChatTranscript(tabObj);

    assert.equal(tabObj.allTranscriptMessages.length, 30, 'All 30 messages must be stored in tabObj.allTranscriptMessages');
    assert.equal(tabObj.loadedTranscriptStartIndex, 5, 'loadedTranscriptStartIndex must be 5 (30 - 25)');

    const domMsgs = container.querySelectorAll('.chat-msg');
    assert.equal(domMsgs.length, 25, 'Container must render exactly CHAT_PAGE_SIZE (25) visible messages');

    // First visible message in DOM must be message 5
    assert.equal(domMsgs[0].dataset.msgIndex, '5', 'First visible DOM node dataset.msgIndex must be 5');
    assert.equal(domMsgs[0].dataset.rawContent, 'Message 5', 'First visible DOM node dataset.rawContent must be Message 5');

    // Message 6 (user message) text content contains Message 6
    assert.ok(domMsgs[1].textContent.includes('Message 6'), 'Second visible message in DOM must be Message 6');
    assert.equal(domMsgs[1].dataset.msgIndex, '6');

    // Last visible message in DOM must be message 29
    assert.equal(domMsgs[domMsgs.length - 1].dataset.msgIndex, '29', 'Last visible DOM node dataset.msgIndex must be 29');
    assert.equal(domMsgs[domMsgs.length - 1].dataset.rawContent, 'Message 29', 'Last visible DOM node dataset.rawContent must be Message 29');

    // Load-more banner must be present with remaining count
    const banner = container.querySelector('.chat-load-more-container');
    assert.ok(banner, 'Must render .chat-load-more-container when total > CHAT_PAGE_SIZE');
    assert.ok(banner.textContent.includes('5 remaining'), 'Banner must indicate 5 remaining older messages');

    // Older messages 0-4 are stored in tabObj.allTranscriptMessages
    assert.equal(tabObj.allTranscriptMessages[0].content, 'Message 0');
    assert.equal(tabObj.allTranscriptMessages[4].content, 'Message 4');

    // Call loadOlderTranscriptMessages to page in messages 0-4
    loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 0, 'loadedTranscriptStartIndex must be 0 after loading older batch');
    assert.equal(container.querySelectorAll('.chat-msg').length, 30, 'Container must now have all 30 messages rendered');
    assert.equal(container.querySelector('.chat-load-more-container'), null, 'Load more banner must be removed when all messages are visible');

    // Subsequent loadChatTranscript call should reuse DOM and preserve loadedTranscriptStartIndex === 0
    const stream2 = new ReadableStream({
      start(controller) {
        for (const c of chunks) {
          controller.enqueue(encoder.encode(c));
        }
        controller.close();
      }
    });
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson; charset=utf-8' }),
          body: stream2
        };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    };

    await loadChatTranscript(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 0, 'Calling loadChatTranscript again must preserve loadedTranscriptStartIndex = 0 on DOM reuse');
    assert.equal(container.querySelectorAll('.chat-msg').length, 30, 'Container must still have exactly 30 messages without duplication');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('loadChatTranscript coalesces in-flight requests (<50ms coalesces; >50ms schedules reload)', async () => {
  const container = document.createElement('div');
  const tabObj = {
    id: 'claude-code:local:coalesce-sess',
    session: { id: 'claude-code:local:coalesce-sess', agent: 'claude-code' },
    chatMessagesEl: container,
    ephemeralCards: []
  };

  let fetchCount = 0;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    if (String(url).includes('/v1/sessions/transcript')) {
      fetchCount++;
      // Simulate network latency (e.g., 80ms)
      await new Promise(r => setTimeout(r, 80));
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/json' }),
        json: async () => ({ messages: [], total: 0 })
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    const p1 = loadChatTranscript(tabObj);
    assert.equal(fetchCount, 1, 'First call should immediately trigger fetch');

    // Call <50ms should coalesce into p1 without extra fetch
    const p2 = loadChatTranscript(tabObj);
    assert.equal(fetchCount, 1, 'Call <50ms should coalesce into same in-flight fetch');

    // Wait 60ms (>50ms after first call, but before p1 finishes at 80ms)
    await new Promise(r => setTimeout(r, 60));
    assert.equal(fetchCount, 1, 'Fetch should still be in flight at 60ms');
    const p3 = loadChatTranscript(tabObj);
    assert.equal(tabObj._pendingTranscriptReload, true, 'Call >50ms while fetch is pending should mark _pendingTranscriptReload');

    // Await all
    await Promise.all([p1, p2, p3]);

    assert.equal(fetchCount, 2, 'Follow-up fetch should have executed after first completed');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('async NDJSON stream race yields mid-load while SSE events trigger activity; strictly 1 activity bubble remains', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabEl = new MockElement('div');
  tabEl.className = 'tab active';
  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const tabObj = {
    id: 'tab-ndjson-race',
    viewMode: 'chat',
    tabEl,
    chatMessagesEl: container,
    chatSendBtn: sendBtn,
    chatCancelBtn: cancelBtn,
    chatStatusBadge: statusBadge,
    session: {
      id: 'claude-code:local:sess-race',
      agent: 'claude-code',
      engine_type: 'headless',
      state: 1
    }
  };

  const metaLine = JSON.stringify({
    type: 'meta',
    total: 1,
    session_id: 'claude-code:local:sess-race',
    in_flight_turn: {
      turn_id: 'turn-race',
      active: true,
      prompt: 'Refactor auth',
      timestamp: new Date().toISOString()
    }
  }) + '\n';

  const msgLine = JSON.stringify({
    type: 'msg',
    index: 0,
    message: {
      role: 'user',
      content: 'Refactor auth',
      turn_id: 'turn-race',
      timestamp: new Date().toISOString()
    }
  }) + '\n';

  const encoder = new TextEncoder();
  const stream = new ReadableStream({
    async start(controller) {
      controller.enqueue(encoder.encode(metaLine));
      // Simulate mid-stream asynchronous delay
      await new Promise(r => setTimeout(r, 20));
      controller.enqueue(encoder.encode(msgLine));
      controller.close();
    }
  });

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    if (String(url).includes('/v1/sessions/transcript')) {
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson; charset=utf-8' }),
        body: stream
      };
    }
    return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
  };

  try {
    const transcriptPromise = loadChatTranscript(tabObj);

    // During the mid-stream delay, SSE turn_start and thought_delta arrive
    await new Promise(r => setTimeout(r, 5));
    handleChatStreamEvent(tabObj, {
      type: 'turn_start',
      turn_id: 'turn-race',
      text: 'Refactor auth',
      seq: 1
    });
    handleChatStreamEvent(tabObj, {
      type: 'thought_delta',
      turn_id: 'turn-race',
      thinking: 'Analyzing module boundaries...',
      seq: 2
    });

    await transcriptPromise;

    const activityEls = container.querySelectorAll('.chat-instream-activity');
    assert.equal(activityEls.length, 1, 'Container must have strictly 1 .chat-instream-activity after NDJSON stream race');
    assert.ok(tabObj.activeInStreamActivityEl && tabObj.activeInStreamActivityEl.isConnected, 'Active activity element must remain connected');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('no dual Thinking bubbles: in_flight_turn + setChatSending + thought_delta preserves only thinking details and zero instream activity', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabEl = new MockElement('div');
  tabEl.className = 'tab active';
  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const tabObj = {
    id: 'tab-no-dual-thinking',
    viewMode: 'chat',
    tabEl,
    chatMessagesEl: container,
    chatSendBtn: sendBtn,
    chatCancelBtn: cancelBtn,
    chatStatusBadge: statusBadge,
    session: {
      id: 'claude-code:local:sess-no-dual',
      agent: 'claude-code',
      engine_type: 'headless',
      state: 1
    }
  };

  const prevFetch = globalThis.fetch;
  const turnTs = new Date().toISOString();
  globalThis.fetch = async (url) => {
    if (String(url).includes('/v1/sessions/transcript')) {
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/json' }),
        json: async () => ({
          messages: [
            {
              role: 'user',
              content: 'Check system health',
              timestamp: turnTs,
              turn_id: 'turn-health',
              in_flight: true
            },
            {
              role: 'assistant',
              content: '',
              thinking: 'Checking spool...',
              timestamp: turnTs,
              turn_id: 'turn-health',
              in_flight: true
            }
          ],
          in_flight_turn: {
            turn_id: 'turn-health',
            last_seq: 2,
            active: true,
            prompt: 'Check system health',
            assistant_text: '',
            thinking: 'Checking spool...',
            timestamp: turnTs
          }
        })
      };
    }
    return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
  };

  try {
    // 1. Initial prompt submission puts UI in sending mode (shows initial thinking bubble)
    setChatSending(tabObj, true);
    assert.equal(container.querySelectorAll('.chat-instream-activity').length, 1, 'Initial setChatSending creates thinking bubble');

    // 2. Transcript reloads and restores in_flight_turn with thinking details
    await loadChatTranscript(tabObj);

    // 3. Subsequent thought_delta arrives
    handleChatStreamEvent(tabObj, {
      type: 'thought_delta',
      turn_id: 'turn-health',
      thinking: 'Spool verified healthy.',
      seq: 3
    });

    const thinkingDetails = container.querySelectorAll('.chat-thinking');
    assert.equal(thinkingDetails.length, 1, 'Must have strictly 1 .chat-thinking details element');
    const activityEls = container.querySelectorAll('.chat-instream-activity');
    assert.equal(activityEls.length, 0, 'Must have 0 .chat-instream-activity bubbles when assistant thinking details exist');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('activity timer preservation across tab switches and thought_delta chunks', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';
  const tabEl = new MockElement('div');
  tabEl.className = 'tab active';
  const sendBtn = new MockElement('button');
  const cancelBtn = new MockElement('button');
  cancelBtn.style.display = 'none';
  const statusBadge = new MockElement('span');

  const tabObj = {
    id: 'tab-timer-preserve',
    viewMode: 'chat',
    tabEl,
    chatMessagesEl: container,
    chatSendBtn: sendBtn,
    chatCancelBtn: cancelBtn,
    chatStatusBadge: statusBadge,
    session: {
      id: 'claude-code:local:sess-timer',
      agent: 'claude-code',
      engine_type: 'headless',
      state: 1
    }
  };

  const started45sAgo = new Date(Date.now() - 45000).toISOString();

  // 1. Turn starts with a 45s-old timestamp
  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    turn_id: 'turn-timer',
    text: 'Long running task',
    timestamp: started45sAgo,
    seq: 1
  });

  assert.ok(tabObj.activeInStreamActivityEl, 'Activity element must be present');
  let timerEl = tabObj.activeInStreamActivityEl.querySelector('.chat-activity-timer');
  assert.ok(timerEl, 'Timer element must exist');
  let match = timerEl.textContent.match(/\((\d+)s\)/);
  assert.ok(match, 'Timer format must match (Ns)');
  assert.ok(parseInt(match[1], 10) >= 45, `Timer must display >= 45s, got: ${timerEl.textContent}`);

  // 2. Multiple thought_delta chunks arrive; timer must NOT reset to (0s)
  handleChatStreamEvent(tabObj, {
    type: 'thought_delta',
    turn_id: 'turn-timer',
    thinking: 'Step 1...',
    timestamp: new Date(Date.now() - 43000).toISOString(),
    seq: 2
  });
  handleChatStreamEvent(tabObj, {
    type: 'thought_delta',
    turn_id: 'turn-timer',
    thinking: 'Step 2...',
    timestamp: new Date(Date.now() - 40000).toISOString(),
    seq: 3
  });

  timerEl = tabObj.activeInStreamActivityEl.querySelector('.chat-activity-timer');
  match = timerEl.textContent.match(/\((\d+)s\)/);
  assert.ok(match && parseInt(match[1], 10) >= 45, `Timer must remain >= 45s after thought deltas, got: ${timerEl.textContent}`);

  // 3. Tab switch away: disconnectChatStream pauses the timer without wiping start time
  disconnectChatStream(tabObj);
  assert.equal(tabObj.activeActivityTimer, null, 'Timer interval must be cleared on disconnect');

  // 4. Tab switch back: setChatSending and resumeInStreamActivity resume the timer
  setChatSending(tabObj, true);
  resumeInStreamActivity(tabObj);

  timerEl = tabObj.activeInStreamActivityEl.querySelector('.chat-activity-timer');
  match = timerEl.textContent.match(/\((\d+)s\)/);
  assert.ok(match && parseInt(match[1], 10) >= 45, `Timer must resume with >= 45s, got: ${timerEl.textContent}`);

  // 5. Fresh tab object simulation (opening session with daemonActivityStartedAt)
  const container2 = new MockElement('div');
  container2.className = 'chat-messages-container';
  const tabObj2 = {
    id: 'tab-timer-fresh',
    viewMode: 'chat',
    chatMessagesEl: container2,
    chatSendBtn: new MockElement('button'),
    chatCancelBtn: new MockElement('button'),
    chatStatusBadge: new MockElement('span'),
    daemonActivityStartedAt: started45sAgo,
    session: {
      id: 'claude-code:local:sess-timer',
      agent: 'claude-code',
      engine_type: 'headless',
      state: 1
    }
  };

  setChatSending(tabObj2, true);
  assert.ok(tabObj2.activeInStreamActivityEl, 'Fresh tab activity element must be created');
  const timerEl2 = tabObj2.activeInStreamActivityEl.querySelector('.chat-activity-timer');
  const match2 = timerEl2.textContent.match(/\((\d+)s\)/);
  assert.ok(match2 && parseInt(match2[1], 10) >= 45, `Fresh tab timer must display >= 45s from daemon timestamp, got: ${timerEl2.textContent}`);
});

test('formatModelLabel resolves Carbon, Hydrogen XHigh, [1m], and Claude aliases', () => {
  assert.equal(formatModelLabel('gemini-4-carbon-medium', 'antigravity'), 'Gemini 4 Carbon (Medium)');
  assert.equal(formatModelLabel('gemini-4-hydrogen-xhigh', 'antigravity'), 'Gemini 4 Hydrogen (XHigh)');
  assert.equal(formatModelLabel('gemini-pro-orchestrator', 'antigravity'), 'Orchestrator (Carbon)');
  assert.equal(formatModelLabel('gemini-pro-orchestrator-argon', 'antigravity'), 'Orchestrator (Argon)');
  assert.equal(formatModelLabel('claude-opus-5-5-high', 'antigravity'), 'Claude Opus 5.5 (High)');
  assert.equal(formatModelLabel('claude-fable-5-1[1m]', 'claude-code'), 'Claude Fable 5.1');
  assert.equal(formatModelLabel('claude-fable-5-2', 'claude-code'), 'Claude Fable 5.2');
  assert.equal(formatModelLabel('claude-fable-5-2-xhigh', 'claude-code'), 'Claude Fable 5.2 (XHigh)');
  assert.equal(formatModelLabel('claude-haiku-5-5', 'claude-code'), 'Claude Haiku 5.5');
  assert.equal(formatModelLabel('claude-haiku-5-5-high', 'claude-code'), 'Claude Haiku 5.5 (High)');
  assert.equal(formatModelLabel('claude-fable-5-3', 'claude-code'), 'Claude Fable 5.3');
  assert.equal(formatModelLabel('claude-opus-5-6', 'claude-code'), 'Claude Opus 5.6');
  assert.equal(formatModelLabel('claude-opus-4-7', 'claude-code'), 'Claude Opus 4.7');
  assert.equal(formatModelLabel('claude-haiku-4-5-20251001', 'claude-code'), 'Claude Haiku 4.5');
  assert.equal(formatModelLabel('claude-opus-5', 'claude-code'), 'Claude Opus 5');
  assert.equal(formatModelLabel('claude-opus-6-0', 'claude-code'), 'Claude Opus 6.0');
  assert.equal(formatModelLabel('claude-fable-5-3-xhigh', 'claude-code'), 'Claude Fable 5.3 (XHigh)');
  assert.equal(formatModelLabel('claude-opus-4-20250514', 'claude-code'), 'claude-opus-4-20250514');
  assert.equal(formatModelLabel('opus', 'claude-code'), 'Claude Opus');
  assert.equal(formatModelLabel('sonnet', 'claude-code'), 'Claude Sonnet');
  assert.equal(formatModelLabel('haiku', 'claude-code'), 'Claude Haiku');
  assert.equal(formatModelLabel('opusplan', 'claude-code'), 'Claude Opus (Plan)');
  assert.equal(formatModelLabel('grok-4.7', 'grok'), 'Grok 4.7');
  assert.equal(formatModelLabel('grok-4.6', 'grok'), 'Grok 4.6');
  assert.equal(formatModelLabel('grok-build', 'grok'), 'Grok Build');
  assert.deepEqual(getAgentModelOptions('grok'), GROK_DEFAULT_MODELS);
  assert.equal(formatModelLabel('', 'claude-code'), 'Default Model');
});

test('updateStatusPills displays resolved_model when model is empty and caches default', () => {
  const pillEl = document.createElement('span');
  const tabObj = {
    session: {
      model: '',
      resolved_model: 'claude-fable-5-1',
      agent: 'claude-code'
    },
    chatPillModel: pillEl
  };

  updateStatusPills(tabObj);
  assert.equal(tabObj.chatPillModel.textContent, 'Claude Fable 5.1');
  assert.equal(tabObj.lastDefaultModel, 'claude-fable-5-1');

  tabObj.session.model = 'claude-opus-5-5';
  updateStatusPills(tabObj);
  assert.equal(tabObj.chatPillModel.textContent, 'Claude Opus 5.5');
  assert.equal(tabObj.lastDefaultModel, 'claude-fable-5-1');
});

test('renderConfigPopoverContent renders Default (<Model>) and handles model reset with omitempty merge', () => {
  const popover = document.createElement('div');
  const tabObj = {
    session: {
      id: 'sess-cfg-1',
      agent: 'claude-code',
      model: '',
      resolved_model: 'claude-fable-5-1'
    },
    chatConfigPopover: popover
  };

  renderConfigPopoverContent(tabObj);
  const selectModel = popover.querySelector('.config-select-model');
  assert.ok(selectModel);
  const defaultOption = selectModel.children[0];
  assert.equal(defaultOption.value, '');
  assert.equal(defaultOption.textContent, 'Default (Claude Fable 5.1)');

  tabObj.session.model = 'claude-opus-5-5';
  tabObj.lastDefaultModel = 'claude-fable-5-1';
  renderConfigPopoverContent(tabObj);
  const selectModel2 = popover.querySelector('.config-select-model');
  const defaultOption2 = selectModel2.children[0];
  assert.equal(defaultOption2.textContent, 'Default (Claude Fable 5.1)');
});

test('updateStatusPills displays resolved_effort when effort is empty and caches default', () => {
  const pillEffort = document.createElement('span');
  const tabObj = {
    session: {
      effort: '',
      resolved_effort: 'xhigh',
      agent: 'claude-code'
    },
    chatPillEffort: pillEffort
  };

  updateStatusPills(tabObj);
  assert.equal(tabObj.chatPillEffort.textContent, 'Effort: X-High');
  assert.equal(tabObj.lastDefaultEffort, 'xhigh');
  assert.equal(formatEffortLabel('xhigh'), 'X-High');
  assert.equal(formatEffortLabel('medium'), 'Medium');
  assert.equal(formatEffortLabel(''), 'Default');

  tabObj.session.effort = 'low';
  updateStatusPills(tabObj);
  assert.equal(tabObj.chatPillEffort.textContent, 'Effort: Low');
  assert.equal(tabObj.lastDefaultEffort, 'xhigh');
});

test('renderConfigPopoverContent renders Default (<Effort>) using resolved_effort and cached default', () => {
  const popover = document.createElement('div');
  const tabObj = {
    session: {
      id: 'sess-eff-1',
      agent: 'claude-code',
      effort: '',
      resolved_effort: 'high'
    },
    chatConfigPopover: popover
  };

  renderConfigPopoverContent(tabObj);
  const selectEffort = popover.querySelector('.config-select-effort');
  assert.ok(selectEffort);
  assert.equal(selectEffort.children[0].value, '');
  assert.equal(selectEffort.children[0].textContent, 'Default (High)');

  tabObj.session.effort = 'low';
  tabObj.lastDefaultEffort = 'high';
  renderConfigPopoverContent(tabObj);
  const selectEffort2 = popover.querySelector('.config-select-effort');
  assert.equal(selectEffort2.children[0].textContent, 'Default (High)');
});

test('interceptChatInput /effort displays resolved_effort and syncs PATCH response', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');
  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const pillEffort = document.createElement('span');
  const tabObj = {
    id: 'claude-code:local:effort-cmd-1',
    session: {
      id: 'claude-code:local:effort-cmd-1',
      agent: 'claude-code',
      effort: '',
      resolved_effort: 'xhigh'
    },
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatPillEffort: pillEffort,
    ephemeralCards: []
  };

  const handled1 = await interceptChatInput(tabObj, '/effort');
  assert.equal(handled1, true);
  assert.ok(container.textContent.includes('Default (X-High)'));

  const origFetch = globalThis.fetch;
  globalThis.fetch = async () => ({
    ok: true,
    json: async () => ({
      id: 'claude-code:local:effort-cmd-1',
      agent: 'claude-code',
      effort: '',
      resolved_effort: 'medium'
    })
  });
  try {
    const handled2 = await interceptChatInput(tabObj, '/effort default');
    assert.equal(handled2, true);
    assert.equal(tabObj.session.resolved_effort, 'medium');
    assert.equal(pillEffort.textContent, 'Effort: Medium');
    assert.ok(container.textContent.includes('Reasoning effort set to: Default (Medium)'));
  } finally {
    globalThis.fetch = origFetch;
  }
});

test('interceptChatInput handles /model status and reset to default', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');
  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const pillEl = document.createElement('span');
  const tabObj = {
    id: 'claude-code:local:model-cmd-1',
    session: {
      id: 'claude-code:local:model-cmd-1',
      agent: 'claude-code',
      model: '',
      resolved_model: 'claude-fable-5-1'
    },
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatPillModel: pillEl,
    ephemeralCards: []
  };

  updateStatusPills(tabObj);
  assert.equal(pillEl.textContent, 'Claude Fable 5.1');

  inputEl.value = '/model';
  const interceptedStatus = await interceptChatInput(tabObj, '/model');
  assert.equal(interceptedStatus, true);
  const notice = container.querySelector('.chat-config-notice');
  assert.ok(notice);
  assert.ok(notice.textContent.includes('Default (Claude Fable 5.1)'));

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => {
    return {
      ok: true,
      json: async () => ({
        id: tabObj.session.id,
        agent: 'claude-code',
        resolved_model: 'claude-fable-5-1'
      })
    };
  };

  try {
    inputEl.value = '/model default';
    const interceptedReset = await interceptChatInput(tabObj, '/model default');
    assert.equal(interceptedReset, true);
    assert.equal(tabObj.session.model, '');
    assert.equal(pillEl.textContent, 'Claude Fable 5.1');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('renderConfigPopoverContent renders compact MCP submenu button with count and toggles submenu view', async () => {
  const popover = document.createElement('div');
  popover.className = 'chat-config-popover';
  const tabObj = {
    id: 'tab-cfg-submenu',
    session: {
      id: 'sess-popover-mcp',
      agent: 'claude-code',
      model: 'claude-sonnet-4-5',
      resolved_model: 'claude-sonnet-4-5',
      permission_mode: 'bypassPermissions'
    },
    chatConfigPopover: popover
  };

  const mcpData = {
    servers: Array.from({ length: 12 }, (_, i) => ({
      name: `srv-${i + 1}`,
      target: `mcp:srv-${i + 1}`,
      transport: 'stdio',
      status: i < 2 ? 'needs_auth' : 'connected',
      auth_supported: i < 2
    })),
    plugins: [
      { name: 'plugin-auth', target: 'plugin:plugin-auth', installed: true, authenticated: true },
      { name: 'plugin-unauth', target: 'plugin:plugin-unauth', installed: true, authenticated: false },
      { name: 'plugin-uninstalled', target: 'plugin:plugin-uninstalled', installed: false, authenticated: false }
    ]
  };

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    const urlStr = String(url);
    if (urlStr.includes('/mcp-status')) {
      return {
        ok: true,
        status: 200,
        json: async () => mcpData
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    renderConfigPopoverContent(tabObj);
    const initialLabelEl = popover.querySelector('.config-mcp-submenu-label');
    assert.ok(initialLabelEl);
    assert.equal(initialLabelEl.textContent, '🔌 MCP (…)', 'Initial label must show loading state without text shift');

    await new Promise((r) => setTimeout(r, 10));

    const mainView = popover.querySelector('.config-main-view');
    const submenuView = popover.querySelector('.config-mcp-submenu-view');
    assert.ok(mainView, 'Main view container must exist');
    assert.ok(submenuView, 'Submenu view container must exist');

    assert.notEqual(mainView.style.display, 'none', 'Main view should be visible initially');
    assert.equal(submenuView.style.display, 'none', 'Submenu view should be hidden initially');
    assert.equal(tabObj.configSubmenuView, null, 'tabObj.configSubmenuView should be null initially');

    const submenuBtn = popover.querySelector('.config-mcp-submenu-btn');
    assert.ok(submenuBtn, 'Submenu button should be rendered');
    const labelEl = submenuBtn.querySelector('.config-mcp-submenu-label');
    assert.ok(labelEl);
    assert.equal(labelEl.textContent, '🔌 MCP (14)', 'Label must display total count (12 servers + 2 installed plugins)');

    const alertEl = submenuBtn.querySelector('.config-mcp-submenu-alert');
    assert.ok(alertEl);
    assert.equal(alertEl.style.display, '', 'Alert badge must be visible when auth is needed');
    assert.equal(alertEl.textContent, '3 need auth', 'Alert badge must count items needing auth (2 servers + 1 plugin)');

    submenuBtn.click();

    assert.equal(tabObj.configSubmenuView, 'mcp', 'tabObj.configSubmenuView must be "mcp" after clicking submenu button');
    assert.equal(mainView.style.display, 'none', 'Main view must be hidden in submenu view');
    assert.equal(submenuView.style.display, '', 'Submenu view must be visible');

    const headerTitleEl = popover.querySelector('.config-popover-title');
    assert.ok(headerTitleEl);
    const btnBack = headerTitleEl.querySelector('.btn-back-popover');
    assert.ok(btnBack, 'Back button must be rendered in header title');
    const headerCount = headerTitleEl.querySelector('.config-mcp-header-count');
    assert.ok(headerCount);
    assert.equal(headerCount.textContent, '14', 'Header title must show 14');

    const pillRows = submenuView.querySelectorAll('.mcp-pill-row');
    assert.equal(pillRows.length, 14, 'Submenu view must render all 14 rows');

    renderConfigPopoverContent(tabObj);
    await new Promise((r) => setTimeout(r, 10));

    const mainViewRe = popover.querySelector('.config-main-view');
    const submenuViewRe = popover.querySelector('.config-mcp-submenu-view');
    assert.equal(mainViewRe.style.display, 'none', 'Main view must stay hidden on re-render');
    assert.equal(submenuViewRe.style.display, '', 'Submenu view must stay visible on re-render');
    assert.equal(tabObj.configSubmenuView, 'mcp', 'tabObj.configSubmenuView must remain "mcp" on re-render');

    const btnBackRe = popover.querySelector('.btn-back-popover');
    assert.ok(btnBackRe, 'Back button must exist in re-rendered view');
    btnBackRe.click();

    assert.equal(tabObj.configSubmenuView, null, 'tabObj.configSubmenuView must be null after clicking back');
    assert.notEqual(mainViewRe.style.display, 'none', 'Main view must be visible after back');
    assert.equal(submenuViewRe.style.display, 'none', 'Submenu view must be hidden after back');

    const selectModel = mainViewRe.querySelector('.config-select-model');
    assert.ok(selectModel, 'Model selection in main view must be accessible');

    submenuBtn.click();
    assert.equal(tabObj.configSubmenuView, 'mcp');
    const btnClose = popover.querySelector('.btn-close-popover');
    btnClose.click();
    assert.equal(tabObj.configSubmenuView, null, 'Closing via close button must reset configSubmenuView');
    assert.equal(popover.style.display, 'none');

    tabObj.configSubmenuView = 'mcp';
    popover.style.display = 'none';
    toggleChatConfigPopover(tabObj);
    assert.equal(tabObj.configSubmenuView, null, 'toggleChatConfigPopover must reset configSubmenuView on open');
    assert.equal(popover.style.display, 'flex');

    tabObj.configSubmenuView = 'mcp';
    toggleChatConfigPopover(tabObj);
    assert.equal(tabObj.configSubmenuView, null, 'toggleChatConfigPopover must reset configSubmenuView on close');
    assert.equal(popover.style.display, 'none');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('handleChatStreamEvent keeps stream buffer intact across interleaved tool events and renders bold HTML', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-test-interleaved-tool',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: { id: 'claude-code:local:sess-tool-bold', agent: 'claude-code', state: 0 },
    activeTurnBuffer: '',
    activeTurnTools: []
  };

  handleChatStreamEvent(tabObj, {
    type: 'turn_start',
    turn_id: 'turn-1',
    text: 'do task'
  });

  handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    turn_id: 'turn-1',
    seq: 1,
    text: 'Point 3 controls **what shopping, pricing, and t'
  });

  handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    turn_id: 'turn-1',
    seq: 2,
    tool_name: 'inspect'
  });

  handleChatStreamEvent(tabObj, {
    type: 'tool_result',
    turn_id: 'turn-1',
    seq: 3,
    tool_name: 'inspect',
    tool_output: 'ok'
  });

  handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    turn_id: 'turn-1',
    seq: 4,
    text: 'echnical build data**'
  });
  await new Promise((r) => setTimeout(r, 120));

  assert.equal(
    tabObj.activeTurnBuffer,
    'Point 3 controls **what shopping, pricing, and technical build data**',
    'Active turn buffer must not have double-newlines injected mid-word'
  );

  const assistantMsg = container.querySelector('.chat-msg.assistant-msg');
  assert.ok(assistantMsg, 'Assistant message element must exist');
  const bodyEl = assistantMsg.querySelector('.chat-msg-body');
  assert.ok(bodyEl, 'Assistant body element must exist');
  assert.ok(
    bodyEl.innerHTML.includes('<strong>what shopping, pricing, and technical build data</strong>'),
    `Rendered HTML must contain strong tag, got: ${bodyEl.innerHTML}`
  );
});

test('createChatMessageElement renders markdown-body with strong tag for bold user message', () => {
  const tabObj = {
    id: 'tab-test-user-bold',
    session: { id: 'claude-code:local:sess-user-bold', agent: 'claude-code', state: 0 }
  };

  const userMsgEl = createChatMessageElement(tabObj, {
    role: 'user',
    content: 'Here is a **bold item** to inspect'
  });

  assert.ok(userMsgEl, 'User message element must be created');
  const bodyEl = userMsgEl.querySelector('.chat-msg-body.markdown-body');
  assert.ok(bodyEl, 'User message body must have .chat-msg-body.markdown-body class');
  assert.ok(
    bodyEl.innerHTML.includes('<strong>bold item</strong>'),
    `Body innerHTML must contain strong tag, got: ${bodyEl.innerHTML}`
  );
  assert.ok(
    !bodyEl.innerHTML.includes('**bold item**'),
    `Body innerHTML must not contain literal markdown asterisks, got: ${bodyEl.innerHTML}`
  );
});

test('createChatMessageElement and renderMarkdown neutralize dangerous URI schemes with control characters to href="#"', () => {
  const tabObj = {
    id: 'tab-test-dangerous-link',
    session: { id: 'claude-code:local:sess-danger-link', agent: 'claude-code', state: 0 }
  };

  const dangerousPrompts = [
    '[Click](jav\tascript:alert(1))',
    '[Click](jav\x00ascript:alert(2))',
    '[Click](vbscript:msgbox(1))',
    '[Click](data:text/html,<script>alert(1)</script>)'
  ];

  for (const prompt of dangerousPrompts) {
    const userMsgEl = createChatMessageElement(tabObj, {
      role: 'user',
      content: prompt
    });
    assert.ok(userMsgEl, 'User message element must be created');
    const bodyEl = userMsgEl.querySelector('.chat-msg-body.markdown-body');
    assert.ok(bodyEl, 'User message body must have .chat-msg-body.markdown-body class');
    assert.ok(
      bodyEl.innerHTML.includes('href="#"'),
      `Dangerous link must be sanitized to href="#", got: ${bodyEl.innerHTML}`
    );
    assert.ok(
      !bodyEl.innerHTML.includes('javascript:') && !bodyEl.innerHTML.includes('vbscript:') && !bodyEl.innerHTML.includes('data:text/html'),
      `Executable scheme must not be present, got: ${bodyEl.innerHTML}`
    );
    assert.ok(
      !bodyEl.innerHTML.includes('target="_blank"'),
      `Sanitized anchor must not have target="_blank", got: ${bodyEl.innerHTML}`
    );
  }
});

test('sanitizeRenderedMarkdownHtml strips dangerous HTML tags and SVG SMIL animation vectors', () => {
  const xssPayloads = [
    '*notice* <base href="https://attacker.com/">',
    '*notice* <style>body{display:none}</style>',
    '*notice* <form action="javascript:evil()"><input type="submit"></form>',
    '*notice* <meta http-equiv="refresh" content="0;url=http://attacker.com">',
    '*notice* <link rel="stylesheet" href="http://attacker.com/evil.css">',
    '*svg* <svg><a id="x"><animate attributeName="href" values="javascript:alert(1)" /></a></svg>',
    '*svg* <svg><a id="y"><set attributeName="href" to="jav\tascript:alert(2)" /></a></svg>',
    '*iframe* <iframe srcdoc="<script>alert(1)</script>"></iframe>',
    '<img src="javascript:alert(1)">',
    '<img src="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">',
    '<div onclick="alert(1)">click</div>'
  ];

  for (const payload of xssPayloads) {
    const clean = sanitizeRenderedMarkdownHtml(payload);
    assert.ok(!clean.includes('<base'), `Payload must not contain <base: ${clean}`);
    assert.ok(!clean.includes('<style'), `Payload must not contain <style: ${clean}`);
    assert.ok(!clean.includes('<form'), `Payload must not contain <form: ${clean}`);
    assert.ok(!clean.includes('<meta'), `Payload must not contain <meta: ${clean}`);
    assert.ok(!clean.includes('<link'), `Payload must not contain <link: ${clean}`);
    assert.ok(!clean.includes('<animate'), `Payload must not contain <animate: ${clean}`);
    assert.ok(!clean.includes('<set'), `Payload must not contain <set: ${clean}`);
    assert.ok(!clean.includes('<iframe'), `Payload must not contain <iframe: ${clean}`);
    assert.ok(!clean.includes('srcdoc'), `Payload must not contain srcdoc: ${clean}`);
    assert.ok(!clean.includes('onclick'), `Payload must not contain onclick: ${clean}`);
    assert.ok(!clean.includes('javascript:'), `Payload must not contain javascript:: ${clean}`);
  }

  // Safe raster data URI on img src must be preserved
  const safeRaster = '<img src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==" alt="dot">';
  const cleanedRaster = sanitizeRenderedMarkdownHtml(safeRaster);
  assert.ok(cleanedRaster.includes('data:image/png;base64,'), `Safe raster preview must be preserved: ${cleanedRaster}`);

  // Dangerous SVG data URI on img src must be stripped
  const dangerousSvg = '<img src="data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciPjxzY3JpcHQ+YWxlcnQoMSk8L3NjcmlwdD48L3N2Zz4=" alt="svg">';
  const cleanedSvg = sanitizeRenderedMarkdownHtml(dangerousSvg);
  assert.ok(!cleanedSvg.includes('data:image/svg+xml'), `Dangerous SVG data URI on src must be stripped: ${cleanedSvg}`);
});

test('sanitizeRenderedMarkdownHtml DOM template branch strips dangerous tags and neutralizes attributes', () => {
  const origCreateElement = globalThis.document.createElement;
  try {
    let removedTags = [];
    let setAttributes = [];
    let removedAttributes = [];

    globalThis.document.createElement = (tag) => {
      if (tag === 'template') {
        return {
          content: {
            querySelectorAll(sel) {
              if (sel.includes('script')) {
                return [
                  { tagName: 'BASE', remove() { removedTags.push('base'); } },
                  { tagName: 'STYLE', remove() { removedTags.push('style'); } },
                  { tagName: 'ANIMATE', remove() { removedTags.push('animate'); } }
                ];
              }
              return [
                {
                  attributes: [
                    { name: 'href', value: 'jav\tascript:alert(1)' },
                    { name: 'srcdoc', value: '<script>alert(1)</script>' },
                    { name: 'onclick', value: 'alert(1)' },
                    { name: 'src', value: 'data:text/html;base64,123' },
                    { name: 'values', value: 'url1; jav\tascript:alert(2)' }
                  ],
                  setAttribute(name, val) { setAttributes.push({ name, val }); },
                  removeAttribute(name) { removedAttributes.push(name); }
                }
              ];
            }
          },
          get innerHTML() { return '<p>clean-dom</p>'; },
          set innerHTML(_) {}
        };
      }
      return origCreateElement(tag);
    };

    const result = sanitizeRenderedMarkdownHtml('<div>dirty</div>');
    assert.equal(result, '<p>clean-dom</p>');
    assert.deepEqual(removedTags, ['base', 'style', 'animate']);
    assert.deepEqual(removedAttributes, ['srcdoc', 'onclick', 'src', 'values']);
    assert.deepEqual(setAttributes, [{ name: 'href', val: '#' }]);
  } finally {
    globalThis.document.createElement = origCreateElement;
  }
});

test('hasMarkdownSyntax supports single-character emphasis and ignores snake_case identifiers', () => {
  // Single-character and bounded emphasis
  assert.equal(hasMarkdownSyntax('*a*'), true, '*a* must be recognized as markdown');
  assert.equal(hasMarkdownSyntax('**a**'), true, '**a** must be recognized as markdown');
  assert.equal(hasMarkdownSyntax('_a_'), true, '_a_ must be recognized as markdown');
  assert.equal(hasMarkdownSyntax('__a__'), true, '__a__ must be recognized as markdown');
  assert.equal(hasMarkdownSyntax('~~a~~'), true, '~~a~~ must be recognized as markdown');

  // Multi-word emphasis
  assert.equal(hasMarkdownSyntax('*hello world*'), true);
  assert.equal(hasMarkdownSyntax('**bold phrase**'), true);
  assert.equal(hasMarkdownSyntax('_italic phrase_'), true);
  assert.equal(hasMarkdownSyntax('__bold phrase__'), true);

  // Snake_case identifiers in user prompt must NOT trigger markdown mode
  assert.equal(hasMarkdownSyntax('foo_bar_baz'), false, 'foo_bar_baz must not be treated as italic');
  assert.equal(hasMarkdownSyntax('inspect session_token_name here'), false, 'snake_case must not be treated as italic');
  assert.equal(hasMarkdownSyntax('run test_headless_stream_parser now'), false, 'snake_case must not be treated as italic');

  // Word-boundary underscores MUST trigger markdown mode
  assert.equal(hasMarkdownSyntax('hello _italic_ world'), true);
  assert.equal(hasMarkdownSyntax('(_italic_)'), true);

  // Plain text without markdown
  assert.equal(hasMarkdownSyntax('plain text prompt without markdown'), false);

  // Bounded scan does not freeze or falsely match on large unclosed input
  const largeUnclosed = 'plain text without closing markdown '.repeat(2000) + '** unclosed';
  const start = Date.now();
  assert.equal(hasMarkdownSyntax(largeUnclosed), false);
  const elapsed = Date.now() - start;
  assert.ok(elapsed < 100, `Bounded scan took ${elapsed}ms; must be under 100ms`);
});






test('live tool_start for call_mcp_tool renders badge and updates instream activity', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-mcp-test-1',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: { id: 'antigravity:local:sess-1', agent: 'antigravity', state: 1 }
  };

  handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    tool_name: 'call_mcp_tool',
    tool_input: { ServerName: 'ackbar', ToolName: 'get_current_task', Arguments: {} },
    timestamp: new Date().toISOString()
  });

  const groupCard = container.querySelector('.chat-tool-card.chat-tool-group');
  assert.ok(groupCard, 'Must render .chat-tool-group');
  const badgeEl = groupCard.querySelector('.chat-tool-call-badge');
  assert.ok(badgeEl);
  assert.equal(badgeEl.textContent, 'mcp/ackbar/get_current_task');

  const detailEl = groupCard.querySelector('.chat-tool-call-detail');
  assert.equal(detailEl, null, 'Must omit .chat-tool-call-detail when detail is empty');

  const titleEl = groupCard.querySelector('.tool-group-title');
  assert.ok(titleEl);
  assert.ok(titleEl.textContent.includes('mcp/ackbar/get_current_task'), 'Title must contain mcp tool name');

  const activityEl = container.querySelector('.chat-instream-activity');
  assert.ok(activityEl, 'Must render .chat-instream-activity');
  const activityText = activityEl.querySelector('.chat-activity-text');
  assert.ok(activityText);
  assert.equal(activityText.textContent, 'Calling MCP get_current_task (ackbar)...');
});

test('call_mcp_tool upgrades badge and attaches detail when tool_result supplies input', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-mcp-test-2',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: { id: 'antigravity:local:sess-2', agent: 'antigravity', state: 1 }
  };

  handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    tool_name: 'call_mcp_tool',
    tool_input: null,
    timestamp: new Date().toISOString()
  });

  const groupCard = container.querySelector('.chat-tool-card.chat-tool-group');
  assert.ok(groupCard);
  let badgeEl = groupCard.querySelector('.chat-tool-call-badge');
  assert.equal(badgeEl.textContent, 'call_mcp_tool');
  assert.equal(groupCard.querySelector('.chat-tool-call-detail'), null);

  handleChatStreamEvent(tabObj, {
    type: 'tool_result',
    tool_name: 'call_mcp_tool',
    tool_input: { ServerName: 'ackbar', ToolName: 'list_tasks', Arguments: { status: 'IN_PROGRESS' } },
    tool_output: 'ok',
    timestamp: new Date().toISOString()
  });

  badgeEl = groupCard.querySelector('.chat-tool-call-badge');
  assert.equal(badgeEl.textContent, 'mcp/ackbar/list_tasks');

  const detailEl = groupCard.querySelector('.chat-tool-call-detail');
  assert.ok(detailEl, 'Must attach .chat-tool-call-detail on upgrade');
  assert.ok(detailEl.textContent.includes('IN_PROGRESS'));
});

test('mcp__linear__list_issues with empty input suppresses detail and renders badge', () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-mcp-test-3',
    viewMode: 'chat',
    chatMessagesEl: container,
    session: { id: 'claude-code:local:sess-3', agent: 'claude-code', state: 1 }
  };

  handleChatStreamEvent(tabObj, {
    type: 'tool_start',
    tool_name: 'mcp__linear__list_issues',
    tool_input: {},
    timestamp: new Date().toISOString()
  });

  const groupCard = container.querySelector('.chat-tool-card.chat-tool-group');
  assert.ok(groupCard);
  const badgeEl = groupCard.querySelector('.chat-tool-call-badge');
  assert.ok(badgeEl);
  assert.equal(badgeEl.textContent, 'mcp/linear/list_issues');
  assert.equal(groupCard.querySelector('.chat-tool-call-detail'), null);
});

test('style.css resets white-space to normal on tool group content and items', async () => {
  const fs = await import('node:fs/promises');
  const cssPath = new URL('../style.css', import.meta.url);
  const css = await fs.readFile(cssPath, 'utf8');

  assert.match(css, /\.chat-tool-group-content\s*\{[^}]*white-space:\s*normal;/s);
  assert.match(css, /\.chat-tool-call-item\s*\{[^}]*white-space:\s*normal;/s);
});

test('tool_start followed by duplicate error and turn_complete collapses tool group, renders single error, and refreshes', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const fetchedUrls = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    fetchedUrls.push(String(url));
    if (String(url).includes('/queue')) {
      return { ok: true, json: async () => ({ queue: [] }) };
    }
    if (String(url).includes('/sessions')) {
      return { ok: true, json: async () => [] };
    }
    return { ok: true, json: async () => ({}) };
  };

  try {
    const tabObj = {
      id: 'tab-test-error-resilience',
      viewMode: 'chat',
      chatMessagesEl: container,
      session: { id: 'antigravity:local:sess-err-test', agent: 'antigravity', state: 0 },
      activeTurnBuffer: '',
      activeTurnTools: [],
      inFlightPrompt: 'test prompt',
      promptQueue: [{ id: 'q1', text: 'queued item' }]
    };

    handleChatStreamEvent(tabObj, {
      type: 'turn_start',
      turn_id: 'turn-err-test',
      text: 'test prompt'
    });

    handleChatStreamEvent(tabObj, {
      type: 'text_delta',
      turn_id: 'turn-err-test',
      text: 'Starting computation...'
    });

    handleChatStreamEvent(tabObj, {
      type: 'tool_start',
      turn_id: 'turn-err-test',
      tool_name: 'test_tool',
      tool_input: {}
    });

    const toolGroup = container.querySelector('.chat-tool-group');
    assert.ok(toolGroup, 'Tool group must be rendered on tool_start');

    handleChatStreamEvent(tabObj, {
      type: 'error',
      turn_id: 'turn-err-test',
      text: 'Connection reset by peer'
    });

    handleChatStreamEvent(tabObj, {
      type: 'error',
      turn_id: 'turn-err-test',
      text: 'Connection reset by peer'
    });

    handleChatStreamEvent(tabObj, {
      type: 'turn_complete',
      turn_id: 'turn-err-test',
      text: 'Completed with partial findings'
    });

    assert.equal(toolGroup.open, false, 'Tool group must be collapsed on error');
    assert.equal(toolGroup.classList.contains('open'), false, 'open class must be removed');
    const inProgressItems = toolGroup.querySelectorAll('.chat-tool-call-item.in-progress');
    assert.equal(inProgressItems.length, 0, 'No tool item should remain in-progress');

    const assistantMsgs = container.querySelectorAll('.chat-msg.assistant-msg');
    assert.equal(assistantMsgs.length, 1, 'Exactly one assistant bubble should exist');
    const errorBanners = container.querySelectorAll('.chat-turn-error');
    assert.equal(errorBanners.length, 1, 'Error banner must be deduplicated to exactly 1');
    assert.ok(errorBanners[0].textContent.includes('Connection reset by peer'));

    const bodyEl = assistantMsgs[0].querySelector('.chat-msg-body');
    assert.ok(bodyEl, 'Message body must exist');
    assert.ok(bodyEl.textContent.includes('Starting computation'), 'Streamed markdown text must remain rendered');
    assert.ok(bodyEl.querySelector('.chat-turn-error'), 'chat-turn-error banner must remain inside bodyEl');

    assert.equal(tabObj.inFlightPrompt, null, 'inFlightPrompt must be cleared');
    assert.equal(tabObj.isQueuePaused, true, 'Queue must be paused on error');
    assert.ok(fetchedUrls.some(u => u.includes('/sessions')), 'fetchSessions must be called');
    assert.ok(fetchedUrls.some(u => u.includes('/queue')), 'loadChatQueue must be called');
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('parseLineRange decodes file:// schemes, query params, line ranges, and percent-encoding', () => {
  const res1 = chat.parseLineRange('file:///Users/dev/Project/My%20Hero.png#L10');
  assert.equal(res1.baseFilePath, '/Users/dev/Project/My Hero.png');
  assert.equal(res1.startLine, '10');
  assert.equal(res1.vscodePath, '/Users/dev/Project/My Hero.png:10');

  const res2 = chat.parseLineRange('file://localhost/home/dev4u/image.avif?token=abc');
  assert.equal(res2.baseFilePath, '/home/dev4u/image.avif');

  const res3 = chat.parseLineRange('file:///C:/Projects/chart.png:42:5');
  assert.equal(res3.baseFilePath, 'C:/Projects/chart.png');
  assert.equal(res3.startLine, '42');
  assert.equal(res3.vscodePath, 'C:/Projects/chart.png:42:5');
});

test('isChatFilePath validates extensions, lengths, @ handles, spaces, schemes, basenames, and invalid chars', () => {
  assert.equal(chat.isChatFilePath('icon@2x.png'), true);
  assert.equal(chat.isChatFilePath('/Users/dev/@scope/img.png'), true);
  assert.equal(chat.isChatFilePath('image.avif'), true);
  assert.equal(chat.isChatFilePath('.eslintrc.json'), true);
  assert.equal(chat.isChatFilePath('~/My Image.png'), true);
  assert.equal(chat.isChatFilePath('./out/my chart.png'), true);

  // Long paths > 250 chars up to 1024
  const longPath = '/home/user/' + 'a/'.repeat(150) + 'test.png';
  assert.ok(longPath.length > 250 && longPath.length < 1024);
  assert.equal(chat.isChatFilePath(longPath), true);

  // Rejections
  assert.equal(chat.isChatFilePath('.png'), false);
  assert.equal(chat.isChatFilePath('.json'), false);
  assert.equal(chat.isChatFilePath('dir/.png'), false);
  assert.equal(chat.isChatFilePath('./.json'), false);
  assert.equal(chat.isChatFilePath('..png'), false);
  assert.equal(chat.isChatFilePath('foo<bar.png'), false);
  assert.equal(chat.isChatFilePath('foo>bar.png'), false);
  assert.equal(chat.isChatFilePath('*.png'), false);
  assert.equal(chat.isChatFilePath('foo?.png'), false);
  assert.equal(chat.isChatFilePath('"foo.png"'), false);
  assert.equal(chat.isChatFilePath('foo|bar.png'), false);
  assert.equal(chat.isChatFilePath('user@example.com'), false);
  assert.equal(chat.isChatFilePath('git@github.com:org/repo.git'), false);
  assert.equal(chat.isChatFilePath('http://example.com/test.png'), false);
  assert.equal(chat.isChatFilePath('https://example.com/test.png'), false);
  assert.equal(chat.isChatFilePath('mailto:user@domain.com'), false);
  assert.equal(chat.isChatFilePath('Just a regular sentence with text.'), false);
});

test('getChatFileContentUrl and openChatFileInApp pass cwd parameter without pre-resolving base path', async () => {
  const url = chat.getChatFileContentUrl('assets/hero.png', { id: 'sess-1', host: 'remote-1', cwd: '/var/repo' });
  assert.ok(url.includes('path=assets%2Fhero.png'));
  assert.ok(url.includes('cwd=%2Fvar%2Frepo'));
  assert.ok(url.includes('session_id=sess-1'));
  assert.ok(url.includes('host=remote-1'));

  let postedBody = null;
  const origFetch = globalThis.fetch;
  globalThis.fetch = async (endpoint, opts) => {
    if (endpoint === '/v1/files/open') {
      postedBody = JSON.parse(opts.body);
      return { ok: true, json: async () => ({ status: 'opened' }) };
    }
    return origFetch(endpoint, opts);
  };
  try {
    await chat.openChatFileInApp('assets/chart.png', { id: 'sess-1', host: 'devbox', cwd: '/home/repo' }, 'preview');
    assert.ok(postedBody);
    assert.equal(postedBody.path, 'assets/chart.png');
    assert.equal(postedBody.cwd, '/home/repo');
    assert.equal(postedBody.app, 'preview');

    postedBody = null;
    await chat.openChatFileInApp('docs/spec.md:12:4', { id: 'sess-1', host: 'devbox', cwd: '/home/repo' }, 'vscode');
    assert.ok(postedBody);
    assert.equal(postedBody.path, 'docs/spec.md:12:4');
    assert.equal(postedBody.cwd, '/home/repo');
    assert.equal(postedBody.app, 'vscode');
  } finally {
    globalThis.fetch = origFetch;
  }
});

test('linkifyChatFiles renders .chat-file-preview-card for image links', () => {
  const container = new MockElement('div');
  const p = new MockElement('p');
  const a = new MockElement('a');
  a.setAttribute('href', 'file:///workspace/assets/My%20Hero.png');
  a.textContent = 'hero.png';
  p.appendChild(a);
  container.appendChild(p);

  chat.linkifyChatFiles(container, { id: 'sess-test', cwd: '/workspace' });

  const pill = container.querySelector('.chat-file-pill');
  assert.ok(pill, 'Expected .chat-file-pill to be rendered');

  const previewCard = container.querySelector('.chat-file-preview-card');
  assert.ok(previewCard, 'Expected .chat-file-preview-card to be rendered next to pill');
});

test('linkifyChatFiles strips file://localhost/ cleanly on img elements', () => {
  const container = new MockElement('div');
  const p = new MockElement('p');
  const img = new MockElement('img');
  img.setAttribute('src', 'file://localhost/tmp/shot%201.png');
  img.setAttribute('alt', 'shot');
  p.appendChild(img);
  container.appendChild(p);

  chat.linkifyChatFiles(container, { id: 'sess-test', cwd: '/workspace' });

  const card = container.querySelector('.chat-file-preview-card');
  assert.ok(card, 'Expected .chat-file-preview-card for file://localhost img');
  assert.ok(card.innerHTML.includes('path=%2Ftmp%2Fshot%201.png'), `Unexpected preview HTML: ${card.innerHTML}`);
  assert.ok(!card.innerHTML.includes('localhost%2Ftmp'), `file://localhost prefix leaked into path: ${card.innerHTML}`);
});

test('/model interactive selector card switches model via PATCH and updates status pill', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');
  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const pillEl = document.createElement('span');
  const tabObj = {
    id: 'claude-code:local:interactive-model-1',
    session: {
      id: 'claude-code:local:interactive-model-1',
      agent: 'claude-code',
      model: '',
      resolved_model: 'claude-fable-5-1'
    },
    agentModels: [
      { id: 'claude-fable-5-1', label: 'Claude Fable 5.1' },
      { id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' }
    ],
    agentModelsAgent: 'claude-code',
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatPillModel: pillEl,
    ephemeralCards: []
  };

  let patchPayload = null;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    if (String(url).includes('/config') && opts.method === 'PATCH') {
      patchPayload = JSON.parse(opts.body);
      return {
        ok: true,
        json: async () => ({
          id: tabObj.session.id,
          agent: 'claude-code',
          model: patchPayload.model,
          resolved_model: patchPayload.model || 'claude-fable-5-1'
        })
      };
    }
    return { ok: true, json: async () => [] };
  };

  try {
    const handled = await interceptChatInput(tabObj, '/model');
    assert.equal(handled, true);
    const selectEl = container.querySelector('.chat-inline-model-select');
    assert.ok(selectEl, 'expected .chat-inline-model-select in .chat-config-notice');
    assert.ok(selectEl.children.some(o => o.value === 'claude-sonnet-4-6'));

    selectEl.value = 'claude-sonnet-4-6';
    selectEl.dispatchEvent({ type: 'change', target: selectEl });
    await new Promise(r => setTimeout(r, 15));

    assert.deepEqual(patchPayload, { model: 'claude-sonnet-4-6' });
    assert.equal(tabObj.session.model, 'claude-sonnet-4-6');
    assert.equal(pillEl.textContent, 'Claude Sonnet 4.6');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('/model interactive selector preserves empty Default selection when async fetchSessionAgentModels resolves', async () => {
  const { interceptChatInput } = await import('./chat-commands.js');
  const container = document.createElement('div');
  const inputEl = document.createElement('textarea');
  const pillEl = document.createElement('span');
  const tabObj = {
    id: 'claude-code:local:default-race-1',
    session: {
      id: 'claude-code:local:default-race-1',
      agent: 'claude-code',
      model: 'claude-sonnet-4-6',
      resolved_model: 'claude-sonnet-4-6'
    },
    lastDefaultModel: 'claude-fable-5-1',
    chatMessagesEl: container,
    chatInputEl: inputEl,
    chatPillModel: pillEl,
    ephemeralCards: []
  };

  let resolveModelsFetch;
  const modelsFetchPromise = new Promise(resolve => {
    resolveModelsFetch = resolve;
  });

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    const u = String(url);
    if (u.includes('suggestions?kind=models')) {
      return await modelsFetchPromise;
    }
    if (u.includes('/config') && opts.method === 'PATCH') {
      const payload = JSON.parse(opts.body);
      return {
        ok: true,
        json: async () => ({
          id: tabObj.session.id,
          agent: 'claude-code',
          model: payload.model,
          resolved_model: payload.model || 'claude-fable-5-1'
        })
      };
    }
    return { ok: true, json: async () => [] };
  };

  try {
    const handled = await interceptChatInput(tabObj, '/model');
    assert.equal(handled, true);

    const selectEl = container.querySelector('.chat-inline-model-select');
    assert.ok(selectEl);
    assert.equal(selectEl.value, 'claude-sonnet-4-6');

    selectEl.value = '';
    selectEl.dispatchEvent({ type: 'change', target: selectEl });
    await new Promise(r => setTimeout(r, 15));
    assert.equal(selectEl.value, '');

    resolveModelsFetch({
      ok: true,
      json: async () => [
        { id: 'claude-fable-5-1', label: 'Claude Fable 5.1' },
        { id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' }
      ]
    });
    await new Promise(r => setTimeout(r, 15));

    assert.equal(selectEl.value, '', 'selecting Default ("") must not revert to initial model when models fetch resolves');
    assert.equal(selectEl.children[0].value, '');
    assert.equal(selectEl.children[0].selected, true);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('/model <query> autocomplete fetches kind=models, prepends default, and selects via /model <id>', async () => {
  const inputEl = document.createElement('textarea');
  const menuEl = document.createElement('div');
  menuEl.style.display = 'none';
  const container = document.createElement('div');
  const pillEl = document.createElement('span');
  const tabObj = {
    id: 'claude-code:local:ac-model-1',
    session: {
      id: 'claude-code:local:ac-model-1',
      agent: 'claude-code',
      model: '',
      resolved_model: 'claude-fable-5-1'
    },
    chatInputEl: inputEl,
    chatAutocompleteMenu: menuEl,
    chatMessagesEl: container,
    chatPillModel: pillEl,
    ephemeralCards: []
  };

  chat.setupChatAutocomplete(tabObj);

  const fetchedUrls = [];
  let patchedModel = null;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    const u = String(url);
    fetchedUrls.push(u);
    if (u.includes('kind=models') && u.includes('q=son')) {
      return {
        ok: true,
        json: async () => [{ id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' }]
      };
    }
    if (u.includes('kind=models') && u.includes('q=def')) {
      return { ok: true, json: async () => [] };
    }
    if (u.includes('kind=models')) {
      return {
        ok: true,
        json: async () => [{ id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' }]
      };
    }
    if (u.includes('/config') && opts.method === 'PATCH') {
      patchedModel = JSON.parse(opts.body).model;
      return {
        ok: true,
        json: async () => ({
          id: tabObj.session.id,
          agent: 'claude-code',
          model: patchedModel,
          resolved_model: patchedModel
        })
      };
    }
    return { ok: true, json: async () => [] };
  };

  try {
    inputEl.value = '/model son';
    inputEl.selectionStart = 10;
    inputEl.dispatchEvent({ type: 'input' });
    await new Promise(r => setTimeout(r, 150));

    assert.ok(fetchedUrls.some(u => u.includes('kind=models&q=son')));
    assert.equal(menuEl.style.display, 'block');
    assert.equal(tabObj.autocompleteItems[0].id, 'claude-sonnet-4-6');

    chat.selectAutocompleteItem(
      tabObj,
      { name: 'model', trigger: '/model', execution_mode: 'slash_arg' },
      'commands',
      { matchStart: 0, matchEnd: inputEl.value.length }
    );
    assert.equal(inputEl.value, '/model ');
    await new Promise(r => setTimeout(r, 150));
    assert.ok(tabObj.autocompleteItems.some(m => m.id === 'default'));

    inputEl.value = '/model def';
    inputEl.selectionStart = 10;
    inputEl.dispatchEvent({ type: 'input' });
    await new Promise(r => setTimeout(r, 150));
    assert.equal(tabObj.autocompleteItems[0].id, 'default');

    chat.selectAutocompleteItem(
      tabObj,
      { id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' },
      'models',
      { matchStart: 0, matchEnd: inputEl.value.length }
    );
    await new Promise(r => setTimeout(r, 20));
    assert.equal(patchedModel, 'claude-sonnet-4-6');
    assert.equal(inputEl.value, '');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('fetchSessionAgentModels preserves focused .config-select-model element in-place', async () => {
  const popover = document.createElement('div');
  popover.style.display = 'flex';
  const pillEl = document.createElement('span');
  const tabObj = {
    id: 'claude-code:local:focus-preserve-1',
    session: {
      id: 'claude-code:local:focus-preserve-1',
      agent: 'claude-code',
      model: 'claude-sonnet-4-6',
      resolved_model: 'claude-sonnet-4-6'
    },
    agentModels: [{ id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' }],
    agentModelsAgent: 'claude-code',
    chatConfigPopover: popover,
    chatPillModel: pillEl
  };

  renderConfigPopoverContent(tabObj);
  const originalSelect = popover.querySelector('.config-select-model');
  assert.ok(originalSelect);
  originalSelect.value = 'claude-sonnet-4-6';

  tabObj.agentModelsAgent = '';
  const prevActive = globalThis.document.activeElement;
  globalThis.document.activeElement = originalSelect;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({
    ok: true,
    json: async () => [
      { id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' },
      { id: 'claude-opus-4-6', label: 'Claude Opus 4.6' }
    ]
  });

  try {
    await chat.fetchSessionAgentModels(tabObj);
    const afterSelect = popover.querySelector('.config-select-model');
    assert.equal(afterSelect, originalSelect, 'focused .config-select-model must not be destroyed and recreated');
    assert.equal(afterSelect.value, 'claude-sonnet-4-6');
    assert.ok(afterSelect.children.some(o => o.value === 'claude-opus-4-6'));
  } finally {
    globalThis.fetch = prevFetch;
    globalThis.document.activeElement = prevActive;
  }
});

async function withMockClipboard(fn) {
  const origNavDesc = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  let copiedText = '';
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: {
      clipboard: {
        writeText: async (txt) => { copiedText = txt; }
      }
    }
  });
  try {
    await fn(() => copiedText);
  } finally {
    if (origNavDesc) {
      Object.defineProperty(globalThis, 'navigator', origNavDesc);
    }
  }
}

test('headerless messages omit .chat-msg-header/.chat-msg-role, render bottom .chat-msg-actions with timestamp tooltip, and style.css uses flat assistant responses', async () => {
  const tsUser = '2026-11-19T10:15:00.000Z';
  const tsAsst = '2026-11-19T10:16:00.000Z';
  const tabObj = {
    id: 'tab-headerless-test',
    viewMode: 'chat',
    chatMessagesEl: new MockElement('div'),
    session: { id: 'claude-code:local:sess-headerless', agent: 'claude-code', state: 0 }
  };

  const userEl = createChatMessageElement(tabObj, {
    role: 'user',
    content: 'Inspect layout',
    timestamp: tsUser
  });
  assert.equal(userEl.querySelector('.chat-msg-header'), null);
  assert.equal(userEl.querySelector('.chat-msg-role'), null);
  const userActions = userEl.querySelector('.chat-msg-actions');
  assert.ok(userActions);
  assert.equal(userEl.lastElementChild, userActions);
  const userTime = userActions.querySelector('.chat-msg-time');
  assert.ok(userTime);
  assert.equal(userTime.getAttribute('title'), new Date(tsUser).toLocaleString());
  assert.ok(userActions.querySelector('.btn-copy-chat-msg'));

  const asstEl = createChatMessageElement(tabObj, {
    role: 'assistant',
    content: 'Flat response body',
    timestamp: tsAsst
  });
  assert.equal(asstEl.querySelector('.chat-msg-header'), null);
  assert.equal(asstEl.querySelector('.chat-msg-role'), null);
  const asstActions = asstEl.querySelector('.chat-msg-actions');
  assert.ok(asstActions);
  assert.equal(asstEl.lastElementChild, asstActions);
  const asstTime = asstActions.querySelector('.chat-msg-time');
  assert.ok(asstTime);
  assert.equal(asstTime.getAttribute('title'), new Date(tsAsst).toLocaleString());
  for (const cls of ['.btn-read-chat-msg', '.btn-stop-chat-msg', '.btn-replay-chat-msg', '.btn-full-read-chat-msg', '.btn-copy-chat-msg']) {
    assert.ok(asstActions.querySelector(cls), `expected ${cls} in assistant .chat-msg-actions`);
  }

  // Streaming in-flight assistant message also omits header and stamps dataset.timestamp + tooltip
  handleChatStreamEvent(tabObj, {
    type: 'text_delta',
    turn_id: 'turn-stream-headerless',
    text: 'Streaming text'
  });
  const streamEl = tabObj.chatMessagesEl.querySelector('.chat-msg.assistant-msg.in-flight');
  assert.ok(streamEl);
  assert.equal(streamEl.querySelector('.chat-msg-header'), null);
  assert.equal(streamEl.querySelector('.chat-msg-role'), null);
  assert.ok(streamEl.dataset.timestamp);
  const streamTime = streamEl.querySelector('.chat-msg-actions').querySelector('.chat-msg-time');
  assert.ok(streamTime && streamTime.getAttribute('title'));

  await withMockClipboard(async (getCopied) => {
    const copyBtn = asstActions.querySelector('.btn-copy-chat-msg');
    copyBtn.click();
    await new Promise(r => setTimeout(r, 10));
    assert.equal(getCopied(), 'Flat response body');
    assert.ok(copyBtn.classList.contains('copied'));
    assert.ok(asstActions.classList.contains('has-copied'));
  });

  // Prompt-dispatch error message also omits .chat-msg-header/.chat-msg-role
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: false, status: 500, json: async () => ({ error: 'boom' }) });
  try {
    const errTab = {
      id: 'tab-err-headerless',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      session: { id: 'claude-code:local:err-headerless', agent: 'claude-code', engine_type: 'tmux', state: 0 }
    };
    errTab.chatInputEl.value = 'trigger failure';
    await sendChatPrompt(errTab);
    const errAssistant = errTab.chatMessagesEl.querySelector('.chat-msg.assistant-msg');
    assert.ok(errAssistant);
    assert.equal(errAssistant.querySelector('.chat-msg-header'), null);
    assert.equal(errAssistant.querySelector('.chat-msg-role'), null);
    assert.ok(errAssistant.textContent.includes('boom'));
  } finally {
    globalThis.fetch = prevFetch;
  }

  // Verify style.css flat assistant, user bubble, centered column, and transcript hover rules
  const fs = await import('node:fs/promises');
  const css = await fs.readFile(new URL('../style.css', import.meta.url), 'utf8');
  assert.match(css, /\.chat-msg\.assistant-msg\s*\{[^}]*background:\s*transparent;[^}]*border:\s*none;[^}]*width:\s*100%;[^}]*max-width:\s*100%;/s);
  assert.match(css, /\.chat-msg\.user-msg\s*\{[^}]*max-width:\s*min\(80%,\s*40rem\);/s);
  assert.match(css, /\.chat-messages-container\s*\{[^}]*padding-inline:\s*max\(20px,\s*calc\(\(100%\s*-\s*var\(--chat-max-width\)\)\s*\/\s*2\)\);/s);
  assert.match(css, /\.chat-composer-container\s*\{[^}]*padding-inline:\s*max\(20px,\s*calc\(\(100%\s*-\s*var\(--chat-max-width\)\)\s*\/\s*2\)\);/s);
  assert.ok(css.includes('--chat-max-width: 54rem;'));
  assert.ok(css.includes('--chat-max-width: 46rem;'));
  assert.ok(css.includes('.transcript-msg:hover .btn-copy-chat-msg'));
  assert.ok(!css.includes('max-width: 850px'));
});

test('insertTextIntoPromptInput and replacePromptInputRange preserve native execCommand undo and provide deterministic fallback Cmd+Z / Cmd+Shift+Z', async () => {
  const { insertSnippetIntoComposer } = await import('./chat-command-cards.js');
  const { insertPathIntoPromptInput } = await import('./terminal.js');

  const prevExec = globalThis.document.execCommand;
  const prevActive = globalThis.document.activeElement;
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({}) });

  try {
    // 1. Native execCommand path: preserves native browser undo stack
    const nativeInput = new MockElement('textarea');
    nativeInput.value = 'hello ';
    nativeInput.selectionStart = 6;
    nativeInput.selectionEnd = 6;
    let focusCalled = 0;
    let selectionSet = null;
    nativeInput.focus = () => { focusCalled++; };
    nativeInput.setSelectionRange = (s, e) => {
      selectionSet = [s, e];
      nativeInput.selectionStart = s;
      nativeInput.selectionEnd = e;
    };
    let execArgs = null;
    globalThis.document.execCommand = (cmd, ui, val) => {
      execArgs = [cmd, ui, val];
      const before = nativeInput.value.slice(0, nativeInput.selectionStart);
      const after = nativeInput.value.slice(nativeInput.selectionEnd);
      nativeInput.value = before + val + after;
      return true;
    };

    chat.insertTextIntoPromptInput(nativeInput, 'world');
    assert.equal(focusCalled, 1);
    assert.deepEqual(selectionSet, [11, 11]);
    assert.deepEqual(execArgs, ['insertText', false, 'world']);
    assert.equal(nativeInput.value, 'hello world');
    assert.equal(nativeInput._ackbarNativeUndoActive, true);
    assert.equal(chat.handlePromptInputUndoKeydown(nativeInput, { metaKey: true, key: 'z' }), false);

    // 2. Fallback path when execCommand returns false: deterministic Cmd+Z / Cmd+Shift+Z
    globalThis.document.execCommand = () => false;
    const chatView = new MockElement('div');
    const tabObj = {
      id: 'tab-undo-fallback',
      viewMode: 'chat',
      session: { id: 'claude-code:local:undo-1', agent: 'claude-code', engine_type: 'tmux', state: 0 }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    const inputEl = tabObj.chatInputEl;
    inputEl.setSelectionRange = (s, e) => {
      inputEl.selectionStart = s;
      inputEl.selectionEnd = e;
    };

    // Paste text via insertTextIntoPromptInput -> falls back & enables Cmd+Z
    inputEl.value = 'prefix ';
    inputEl.selectionStart = 7;
    inputEl.selectionEnd = 7;
    chat.insertTextIntoPromptInput(inputEl, 'pasted');
    assert.equal(inputEl.value, 'prefix pasted');
    assert.equal(inputEl._ackbarNativeUndoActive, false);

    // Type additional character via keydown while fallback active
    let prevented = false;
    inputEl.dispatchEvent({ type: 'keydown', key: '!', preventDefault() { prevented = true; } });
    inputEl.value = 'prefix pasted!';
    inputEl.selectionStart = 14;
    inputEl.selectionEnd = 14;

    // Undo typing '!'
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', metaKey: true, preventDefault() { prevented = true; }, stopPropagation() {} });
    assert.equal(prevented, true);
    assert.equal(inputEl.value, 'prefix pasted');

    // Undo paste 'pasted'
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', metaKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, 'prefix ');

    // Redo paste 'pasted' via Cmd+Shift+Z and Ctrl+Y
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', metaKey: true, shiftKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, 'prefix pasted');
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', ctrlKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, 'prefix ');
    inputEl.dispatchEvent({ type: 'keydown', key: 'y', ctrlKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, 'prefix pasted');

    // Autocomplete /command & @file, bash snippet, and file path insertion are undoable
    inputEl.value = '/mod';
    chat.selectAutocompleteItem(tabObj, { name: 'model', trigger: '/model', execution_mode: 'slash_arg' }, 'commands', { matchStart: 0, matchEnd: 4 });
    assert.equal(inputEl.value, '/model ');
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', metaKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, '/mod');

    inputEl.value = '@';
    chat.selectAutocompleteItem(tabObj, { path: 'web/js/chat.js' }, 'files', { matchStart: 0, matchEnd: 1 });
    assert.equal(inputEl.value, '@web/js/chat.js ');
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', metaKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, '@');

    inputEl.value = '';
    insertSnippetIntoComposer(tabObj, '```sh\nls\n```');
    assert.ok(inputEl.value.includes('```sh\nls\n```'));
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', metaKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, '');

    globalThis.document.activeElement = inputEl;
    inputEl.selectionStart = 0;
    inputEl.selectionEnd = 0;
    insertPathIntoPromptInput(inputEl, 'docs/architecture.md');
    assert.equal(inputEl.value, '"docs/architecture.md" ');
    inputEl.dispatchEvent({ type: 'keydown', key: 'z', ctrlKey: true, preventDefault() {}, stopPropagation() {} });
    assert.equal(inputEl.value, '');

    // Sending prompt resets undo history
    inputEl.value = 'final prompt';
    await sendChatPrompt(tabObj);
    assert.equal(inputEl.value, '');
    assert.equal(inputEl._ackbarUndoStack.length, 0);
  } finally {
    globalThis.document.execCommand = prevExec;
    globalThis.document.activeElement = prevActive;
    globalThis.fetch = prevFetch;
  }
});

test('smart auto-scroll lock pauses streaming auto-scroll when scrolled up and reveals floating scroll-bottom button', async () => {
  const { showInStreamActivity } = await import('./chat-activity.js');

  const container = new MockElement('div');
  container.scrollHeight = 1000;
  container.clientHeight = 300;
  container.scrollTop = 650;
  assert.equal(chat.isChatNearBottom(container, 80), true);
  container.scrollTop = 500;
  assert.equal(chat.isChatNearBottom(container, 80), false);

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({}) });
  try {
    const chatView = new MockElement('div');
    const tabObj = {
      id: 'tab-scroll-lock',
      viewMode: 'chat',
      session: { id: 'claude-code:local:scroll-1', agent: 'claude-code', engine_type: 'tmux', state: 0 }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);

    const msgContainer = tabObj.chatMessagesEl;
    const scrollBtn = tabObj.chatScrollBottomBtn;
    assert.ok(scrollBtn, 'expected .btn-chat-scroll-bottom in composer container');
    assert.equal(scrollBtn.style.display, 'none');

    msgContainer.scrollHeight = 1200;
    msgContainer.clientHeight = 300;
    msgContainer.scrollTop = 900;

    // Streaming while at bottom keeps pinned
    handleChatStreamEvent(tabObj, { type: 'text_delta', turn_id: 'turn-s1', text: 'chunk 1' });
    assert.equal(msgContainer.scrollTop, 1200);
    assert.equal(tabObj._chatUserScrolledUp, false);
    assert.equal(scrollBtn.style.display, 'none');

    // Programmatic scroll flag suppresses false scroll-up detection
    tabObj._programmaticScroll = true;
    tabObj._programmaticScrollTarget = null;
    msgContainer.scrollTop = 200;
    msgContainer.dispatchEvent({ type: 'scroll' });
    assert.equal(tabObj._programmaticScroll, false);
    assert.equal(tabObj._chatUserScrolledUp, false);

    // User scrolls up manually -> pauses auto-scroll & shows button
    msgContainer.scrollTop = 200;
    msgContainer.dispatchEvent({ type: 'scroll' });
    assert.equal(tabObj._chatUserScrolledUp, true);
    assert.equal(scrollBtn.style.display, 'inline-flex');

    // Subsequent streaming, thinking, tool events, and activity updates must NOT snap scrollTop
    msgContainer.scrollHeight = 1600;
    handleChatStreamEvent(tabObj, { type: 'text_delta', turn_id: 'turn-s1', text: ' chunk 2' });
    handleChatStreamEvent(tabObj, { type: 'thought_delta', turn_id: 'turn-s1', thinking: 'hmm' });
    handleChatStreamEvent(tabObj, { type: 'tool_start', turn_id: 'turn-s1', tool_name: 'read_file', tool_input: { path: 'a.js' } });
    handleChatStreamEvent(tabObj, { type: 'tool_result', turn_id: 'turn-s1', tool_name: 'read_file', tool_output: 'ok' });
    showInStreamActivity(tabObj, { icon: '⚡', text: 'Working...' });
    assert.equal(msgContainer.scrollTop, 200);
    assert.equal(scrollBtn.style.display, 'inline-flex');

    // Clicking floating scroll-bottom button jumps to bottom and hides button
    scrollBtn.click();
    assert.equal(tabObj._chatUserScrolledUp, false);
    assert.equal(msgContainer.scrollTop, 1600);
    assert.equal(scrollBtn.style.display, 'none');

    // Initial transcript load resets _chatUserScrolledUp and scrolls to bottom
    if (tabObj._inFlightTranscriptPromise) {
      await tabObj._inFlightTranscriptPromise;
    }
    tabObj._lastTranscriptLoadAt = 0;
    msgContainer.children = [];
    tabObj._chatUserScrolledUp = true;
    msgContainer.scrollTop = 0;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/transcript')) {
        return {
          ok: true,
          headers: { get: () => 'application/json' },
          json: async () => ({ messages: [{ role: 'assistant', content: 'Loaded' }] })
        };
      }
      return { ok: true, json: async () => ({}) };
    };
    await loadChatTranscript(tabObj);
    assert.equal(tabObj._chatUserScrolledUp, false);
    assert.equal(scrollBtn.style.display, 'none');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('code blocks render .chat-code-header with language label (skipping mermaid) and renderMarkdown wraps tables in .markdown-table-wrap', async () => {
  const container = new MockElement('div');
  const preTs = new MockElement('pre');
  const codeTs = new MockElement('code');
  codeTs.className = 'language-typescript';
  codeTs.textContent = 'const x: number = 42;';
  preTs.appendChild(codeTs);
  container.appendChild(preTs);

  const prePlain = new MockElement('pre');
  const codePlain = new MockElement('code');
  codePlain.textContent = 'echo hi';
  prePlain.appendChild(codePlain);
  container.appendChild(prePlain);

  const preMermaid = new MockElement('pre');
  const codeMermaid = new MockElement('code');
  codeMermaid.className = 'language-mermaid';
  codeMermaid.textContent = 'flowchart TD\nA --> B';
  preMermaid.appendChild(codeMermaid);
  container.appendChild(preMermaid);

  const preUnclassedMermaid = new MockElement('pre');
  const codeUnclassedMermaid = new MockElement('code');
  codeUnclassedMermaid.textContent = 'flowchart LR\nX --> Y';
  preUnclassedMermaid.appendChild(codeUnclassedMermaid);
  container.appendChild(preUnclassedMermaid);

  chat.attachCodeBlockCopyButtons(container, { skipMermaid: true });

  assert.ok(preTs.classList.contains('has-code-header'));
  const tsHeader = preTs.firstElementChild;
  assert.ok(tsHeader && tsHeader.classList.contains('chat-code-header'));
  assert.equal(tsHeader.querySelector('.chat-code-lang').textContent, 'typescript');
  assert.ok(tsHeader.querySelector('.btn-copy-code'));

  assert.ok(prePlain.classList.contains('has-code-header'));
  assert.equal(prePlain.querySelector('.chat-code-lang').textContent, 'code');

  assert.equal(preMermaid.classList.contains('has-code-header'), false);
  assert.equal(preMermaid.querySelector('.chat-code-header'), null);
  assert.equal(preUnclassedMermaid.classList.contains('has-code-header'), false);

  await withMockClipboard(async (getCopied) => {
    tsHeader.querySelector('.btn-copy-code').click();
    await new Promise(r => setTimeout(r, 10));
    assert.equal(getCopied(), 'const x: number = 42;');
  });

  // Streaming text_delta synchronously adds .chat-code-header via flushActiveTurnStreamRender
  const origParse = globalThis.window.marked.parse;
  const streamContainer = new MockElement('div');
  const streamTab = {
    id: 'tab-stream-code-header',
    viewMode: 'chat',
    chatMessagesEl: streamContainer,
    session: { id: 'claude-code:local:stream-code', agent: 'claude-code', state: 0 }
  };
  const origRaf = globalThis.window.requestAnimationFrame;
  globalThis.window.requestAnimationFrame = null;
  globalThis.window.marked.parse = () => '<pre><code class="language-go">package main</code></pre>';
  try {
    handleChatStreamEvent(streamTab, {
      type: 'text_delta',
      turn_id: 'turn-code-stream',
      text: '```go\npackage main\n```'
    });
    const streamCodeHeader = streamContainer.querySelector('.chat-code-header');
    assert.ok(streamCodeHeader);
    assert.equal(streamCodeHeader.querySelector('.chat-code-lang').textContent, 'go');
  } finally {
    globalThis.window.requestAnimationFrame = origRaf;
    globalThis.window.marked.parse = origParse;
  }

  // renderMarkdown wraps <table> without double-wrapping
  globalThis.window.marked.parse = () => '<table><thead><tr><th>Col</th></tr></thead><tbody><tr><td>Val</td></tr></tbody></table>';
  try {
    const wrappedOnce = renderMarkdown('| Col |\n| --- |\n| Val |');
    assert.equal(wrappedOnce, '<div class="markdown-table-wrap"><table><thead><tr><th>Col</th></tr></thead><tbody><tr><td>Val</td></tr></tbody></table></div>');

    globalThis.window.marked.parse = () => '<div class="markdown-table-wrap"><table><tr><td>Already</td></tr></table></div>';
    const wrappedAlready = renderMarkdown('| Already |');
    assert.equal((wrappedAlready.match(/markdown-table-wrap/g) || []).length, 1);
  } finally {
    globalThis.window.marked.parse = origParse;
  }
});

test('two-row .chat-composer-box places textarea above .chat-composer-toolbar and excludes .chat-pill from click-to-focus', async () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({}) });
  try {
    const chatView = new MockElement('div');
    const tabObj = {
      id: 'tab-composer-layout',
      viewMode: 'chat',
      session: { id: 'claude-code:local:comp-1', agent: 'claude-code', engine_type: 'tmux', state: 0 }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);

    const composerBox = tabObj.chatComposerBox;
    assert.ok(composerBox);
    assert.equal(composerBox.children.length, 2);
    assert.ok(composerBox.children[0].classList.contains('chat-composer-textarea'));
    assert.ok(composerBox.children[1].classList.contains('chat-composer-toolbar'));

    const toolbar = composerBox.children[1];
    const left = toolbar.querySelector('.chat-composer-toolbar-left');
    const actions = toolbar.querySelector('.chat-composer-actions');
    assert.ok(left && left.querySelector('.btn-composer-attach') && left.querySelector('.chat-composer-bar'));
    assert.ok(actions && actions.querySelector('.btn-composer-send') && actions.querySelector('.btn-composer-schedule'));

    let focusCount = 0;
    tabObj.chatInputEl.focus = () => { focusCount++; };

    // Clicking a .chat-pill inside toolbar must NOT focus textarea
    const pillModel = tabObj.chatPillModel;
    for (const fn of (composerBox.listeners.get('click') || [])) {
      fn({ target: pillModel });
    }
    assert.equal(focusCount, 0);

    // Clicking empty space in composerBox focuses textarea
    for (const fn of (composerBox.listeners.get('click') || [])) {
      fn({ target: composerBox });
    }
    assert.equal(focusCount, 1);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('NDJSON reload while scrolled up guards transient scrollTop=0 events with _isRenderingTranscript and restores scrollTop via _programmaticScroll', async () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({}) });
  try {
    const chatView = new MockElement('div');
    const tabObj = {
      id: 'tab-ndjson-scroll-guard',
      viewMode: 'chat',
      session: { id: 'claude-code:local:ndjson-guard-1', agent: 'claude-code', engine_type: 'tmux', state: 0 }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    if (tabObj._inFlightTranscriptPromise) {
      await tabObj._inFlightTranscriptPromise;
    }
    tabObj._lastTranscriptLoadAt = 0;

    const msgContainer = tabObj.chatMessagesEl;
    const scrollBtn = tabObj.chatScrollBottomBtn;

    // Seed existing messages and scrolled-up state
    for (let i = 0; i < 6; i++) {
      const m = new MockElement('div');
      m.className = 'chat-msg assistant-msg';
      msgContainer.appendChild(m);
    }
    msgContainer.scrollHeight = 1400;
    msgContainer.clientHeight = 300;
    msgContainer.scrollTop = 250;
    msgContainer.dispatchEvent({ type: 'scroll' });
    assert.equal(tabObj._chatUserScrolledUp, true);
    assert.equal(scrollBtn.style.display, 'inline-flex');

    const total = 60;
    const expectedStart = total - chat.CHAT_PAGE_SIZE;
    const lines = [JSON.stringify({ type: 'meta', total })];
    for (let idx = total - 1; idx >= expectedStart; idx--) {
      lines.push(JSON.stringify({
        type: 'msg',
        index: idx,
        message: { role: idx % 2 === 0 ? 'user' : 'assistant', content: `Msg ${idx}`, timestamp: '2026-11-19T12:00:00Z' }
      }));
    }
    const encoder = new TextEncoder();
    const chunks = [
      encoder.encode(lines.slice(0, 8).join('\n') + '\n'),
      encoder.encode(lines.slice(8).join('\n') + '\n')
    ];

    let readCount = 0;
    let sawRenderingFlagMidStream = false;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/transcript')) {
        return {
          ok: true,
          headers: { get: () => 'application/x-ndjson' },
          body: {
            getReader() {
              return {
                async read() {
                  if (readCount === 1) {
                    // Simulate container.innerHTML = '' resetting scrollTop to 0 mid-stream
                    sawRenderingFlagMidStream = tabObj._isRenderingTranscript === true;
                    msgContainer.scrollTop = 0;
                    msgContainer.dispatchEvent({ type: 'scroll' });
                  }
                  if (readCount >= chunks.length) {
                    return { done: true, value: undefined };
                  }
                  const val = chunks[readCount++];
                  return { done: false, value: val };
                },
                cancel() {}
              };
            }
          }
        };
      }
      return { ok: true, json: async () => ({}) };
    };

    await loadChatTranscript(tabObj);

    assert.equal(sawRenderingFlagMidStream, true, 'expected _isRenderingTranscript to be true during NDJSON DOM render');
    assert.equal(tabObj._isRenderingTranscript, false, 'expected _isRenderingTranscript cleared in finally');
    assert.equal(tabObj.loadedTranscriptStartIndex, expectedStart, 'mid-stream scrollTop=0 must not trigger loadOlderTranscriptMessages');
    assert.equal(tabObj._chatUserScrolledUp, true, 'mid-stream scrollTop=0 must not reset _chatUserScrolledUp');
    assert.equal(msgContainer.scrollTop, 250, 'should restore prevScrollTop after render');
    assert.equal(tabObj._programmaticScroll, true);
    assert.equal(tabObj._programmaticScrollTarget, 250);
    assert.equal(scrollBtn.style.display, 'inline-flex');

    // Async restoration scroll event at scrollTop=250 is absorbed by _programmaticScroll
    msgContainer.dispatchEvent({ type: 'scroll' });
    assert.equal(tabObj._programmaticScroll, false);
    assert.equal(tabObj._chatUserScrolledUp, true);

    // _isRenderingTranscript is also cleared when response parsing throws
    tabObj._lastTranscriptLoadAt = 0;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/transcript')) {
        return {
          ok: true,
          headers: { get: () => 'application/json' },
          json: async () => { throw new Error('corrupt json'); }
        };
      }
      return { ok: true, json: async () => ({}) };
    };
    await loadChatTranscript(tabObj);
    assert.equal(tabObj._isRenderingTranscript, false);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('renderAuthCard respects _chatUserScrolledUp via scrollChatToBottom', () => {
  const container = new MockElement('div');
  container.scrollHeight = 1000;
  container.clientHeight = 300;
  container.scrollTop = 180;
  const scrollBtn = new MockElement('button');
  scrollBtn.style.display = 'inline-flex';

  const tabObj = {
    id: 'tab-auth-scroll',
    chatMessagesEl: container,
    chatScrollBottomBtn: scrollBtn,
    _chatUserScrolledUp: true,
    session: { id: 'claude-code:local:auth-scroll-1', agent: 'claude-code' }
  };

  renderAuthCard(tabObj, {
    auth_server: 'gslides',
    auth_target: 'plugin:gslides',
    question: 'Sign in to gslides?'
  });
  assert.equal(container.scrollTop, 180, 'renderAuthCard must not snap scrollTop when user scrolled up');
  assert.equal(scrollBtn.style.display, 'inline-flex');

  tabObj._chatUserScrolledUp = false;
  renderAuthCard(tabObj, {
    auth_server: 'gslides',
    auth_target: 'plugin:gslides',
    question: 'Sign in to gslides?'
  });
  assert.equal(container.scrollTop, 1000, 'renderAuthCard scrolls to bottom when not scrolled up');
  assert.equal(scrollBtn.style.display, 'none');
});

test('attachCodeBlockCopyButtons omits .has-code-header and .chat-code-header for <pre> without <code> child', async () => {
  const origMarked = globalThis.window.marked;
  globalThis.window.marked = null;
  let fallbackHtml = '';
  try {
    fallbackHtml = renderMarkdown('plain <fallback> output');
  } finally {
    globalThis.window.marked = origMarked;
  }
  assert.ok(fallbackHtml.startsWith('<pre>') && !fallbackHtml.includes('<code>'));

  const container = new MockElement('div');
  const rawPre = new MockElement('pre');
  rawPre.textContent = 'plain <fallback> output';
  container.appendChild(rawPre);

  chat.attachCodeBlockCopyButtons(container, { skipMermaid: true });

  assert.equal(rawPre.classList.contains('has-code-header'), false);
  assert.equal(rawPre.querySelector('.chat-code-header'), null);
  const copyBtn = rawPre.querySelector('.btn-copy-code');
  assert.ok(copyBtn, 'expected direct .btn-copy-code child on raw <pre>');
  assert.equal(copyBtn.parentNode, rawPre);

  await withMockClipboard(async (getCopied) => {
    copyBtn.click();
    await new Promise(r => setTimeout(r, 10));
    assert.equal(getCopied(), 'plain <fallback> output');
  });
});

test('renderInteractiveBlockCard locks radio options and ignores post-submit interactions after submitting answer', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-q-radio',
    chatMessagesEl: container,
    session: {
      id: 'claude-code:local:sess-q-radio',
      agent: 'claude-code',
      state: 2
    }
  };

  const respondCalls = [];
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    if (String(url).includes('/v1/sessions/respond')) {
      respondCalls.push(opts.body ? JSON.parse(opts.body) : {});
    }
    return { ok: true, status: 200, json: async () => ({ status: 'resumed' }) };
  };

  try {
    renderInteractiveBlockCard(tabObj, {
      kind: 'question',
      question: 'Choose deployment target',
      options: ['Staging', 'Production']
    });

    const card = container.querySelector('.chat-interactive-card');
    assert.ok(card, 'Must render question card');

    const radios = card.querySelectorAll('input[type="radio"]');
    assert.equal(radios.length, 3);
    const stagingRadio = radios.find(r => r.value === 'Staging');
    const prodRadio = radios.find(r => r.value === 'Production');
    const otherRadio = radios.find(r => r.value === '__other__');
    const otherInput = card.querySelector('.interactive-other-input');
    const otherBox = card.querySelector('.interactive-other-box');
    assert.equal(stagingRadio.checked, true);

    prodRadio.click();
    assert.equal(prodRadio.checked, true);
    assert.equal(stagingRadio.checked, false);

    const btnSubmit = card.querySelector('.btn-submit-question');
    btnSubmit.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(respondCalls.length, 1);
    assert.equal(respondCalls[0].action, 'answer');
    assert.equal(respondCalls[0].answer, 'Production');
    assert.ok(card.classList.contains('answered'));
    assert.equal(btnSubmit.disabled, true);
    assert.equal(prodRadio.checked, true);
    for (const r of radios) {
      assert.equal(r.disabled, true);
    }
    assert.equal(otherInput.disabled, true);
    assert.equal(otherInput.readOnly, true);

    // Post-submit click & synthetic change/submit attempts must be ignored
    otherRadio.click();
    assert.equal(otherRadio.checked, false);
    assert.equal(prodRadio.checked, true);
    assert.equal(otherBox.style.display, 'none');

    otherRadio.checked = true;
    otherRadio.dispatchEvent({ type: 'change', target: otherRadio });
    assert.equal(otherBox.style.display, 'none', 'Answered card must ignore change events');

    btnSubmit.dispatchEvent({ type: 'click', target: btnSubmit });
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(respondCalls.length, 1, 'Answered card must ignore repeat submit clicks');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('renderInteractiveBlockCard multi_select question with Other disables checkboxes and locks custom input on submit', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-q-multi',
    chatMessagesEl: container,
    session: {
      id: 'claude-code:local:sess-q-multi',
      agent: 'claude-code',
      state: 2
    }
  };

  const respondCalls = [];
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts = {}) => {
    if (String(url).includes('/v1/sessions/respond')) {
      respondCalls.push(opts.body ? JSON.parse(opts.body) : {});
    }
    return { ok: true, status: 200, json: async () => ({ status: 'resumed' }) };
  };

  try {
    renderInteractiveBlockCard(tabObj, {
      kind: 'question',
      questions: [{
        question: 'Select checks to run',
        options: ['Unit', 'Lint'],
        multi_select: true
      }]
    });

    const card = container.querySelector('.chat-interactive-card');
    const checkboxes = card.querySelectorAll('input[type="checkbox"]');
    assert.equal(checkboxes.length, 3);
    const unitCb = checkboxes.find(c => c.value === 'Unit');
    const otherCb = checkboxes.find(c => c.value === '__other__');
    const otherBox = card.querySelector('.interactive-other-box');
    const otherInput = card.querySelector('.interactive-other-input');

    unitCb.click();
    otherCb.click();
    assert.equal(otherBox.style.display, 'block');
    otherInput.value = 'Security scan';

    const btnSubmit = card.querySelector('.btn-submit-question');
    btnSubmit.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(respondCalls.length, 1);
    assert.equal(respondCalls[0].action, 'answer');
    assert.equal(respondCalls[0].answer, 'Unit, Security scan');
    assert.ok(card.classList.contains('answered'));
    for (const cb of checkboxes) {
      assert.equal(cb.disabled, true);
    }
    assert.equal(otherInput.disabled, true);
    assert.equal(otherInput.readOnly, true);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('renderInteractiveBlockCard scopes radio names per card instance and preserves answered cards', async () => {
  const container = new MockElement('div');
  container.className = 'chat-messages-container';

  const tabObj = {
    id: 'tab-q-multi-cards',
    chatMessagesEl: container,
    session: {
      id: 'claude-code:local:sess-q-seq',
      agent: 'claude-code',
      state: 2
    }
  };

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => ({ status: 'resumed' }) });

  try {
    renderInteractiveBlockCard(tabObj, {
      kind: 'question',
      question: 'First question',
      options: ['Alpha', 'Beta']
    });
    const firstCard = container.querySelector('.chat-interactive-card');
    const firstBeta = firstCard.querySelector('input[value="Beta"]');
    firstBeta.click();
    firstCard.querySelector('.btn-submit-question').click();
    await new Promise((r) => setTimeout(r, 10));
    assert.ok(firstCard.classList.contains('answered'));

    // Render an unanswered intermediate card, then replace it with a second question card
    renderInteractiveBlockCard(tabObj, {
      kind: 'question',
      question: 'Stale unanswered question',
      options: ['Skip']
    });
    renderInteractiveBlockCard(tabObj, {
      kind: 'question',
      question: 'Second question',
      options: ['Gamma', 'Delta']
    });

    const cards = container.querySelectorAll('.chat-interactive-card');
    assert.equal(cards.length, 2, 'Answered card must remain while unanswered card is replaced');
    const secondCard = cards[1];
    assert.equal(cards[0], firstCard);
    assert.equal(secondCard.classList.contains('answered'), false);

    const card1Radio = firstCard.querySelector('input[type="radio"]');
    const card2Radio = secondCard.querySelector('input[type="radio"]');
    assert.notEqual(card1Radio.name, card2Radio.name);

    const secondDelta = secondCard.querySelector('input[value="Delta"]');
    secondDelta.click();
    assert.equal(secondDelta.checked, true);
    assert.equal(firstBeta.checked, true, 'Interacting with second card must not uncheck first answered card radio');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('sendChatPrompt restores unsent text and attachments on fetch failure unless user typed new input', async () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => {
    throw new Error('network down');
  };

  try {
    // 1. Empty composer after failure restores text + ready attachments + draft
    const tab1 = {
      id: 'tab-restore-1',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      chatComposerAttachments: new MockElement('div'),
      chatSendBtn: new MockElement('button'),
      pendingAttachments: [
        { id: 'att-1', filename: 'notes.xml', size: 128, type: 'application/xml', status: 'ready', path: '/tmp/notes.xml' }
      ],
      session: { id: 'claude-code:local:restore-1', agent: 'claude-code', engine_type: 'headless', state: 0 }
    };
    tab1.chatInputEl.value = 'Inspect this XML';

    await sendChatPrompt(tab1);

    assert.equal(tab1.chatInputEl.value, 'Inspect this XML');
    assert.equal(tab1.pendingAttachments.length, 1);
    assert.equal(tab1.pendingAttachments[0].path, '/tmp/notes.xml');
    assert.equal(tab1._lastPromptDispatchedAt, 0);
    const restoredDraft = getChatDraft(tab1.id);
    assert.equal(restoredDraft?.text, 'Inspect this XML');
    assert.equal(restoredDraft?.attachments?.length, 1);

    // 2. Attachment-only prompt also restores attachments on failure
    const tab2 = {
      id: 'tab-restore-2',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      chatComposerAttachments: new MockElement('div'),
      pendingAttachments: [
        { id: 'att-2', filename: 'page.html', size: 64, type: 'text/html', status: 'ready', path: '/tmp/page.html' }
      ],
      session: { id: 'claude-code:local:restore-2', agent: 'claude-code', engine_type: 'headless', state: 0 }
    };
    tab2.chatInputEl.value = '';
    await sendChatPrompt(tab2);
    assert.equal(tab2.pendingAttachments.length, 1);
    assert.equal(tab2.pendingAttachments[0].path, '/tmp/page.html');

    // 3. Does not overwrite if user typed new text while fetch was in flight
    let rejectPending;
    globalThis.fetch = () => new Promise((_, reject) => {
      rejectPending = reject;
    });
    const tab3 = {
      id: 'tab-restore-3',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      chatComposerAttachments: new MockElement('div'),
      pendingAttachments: [
        { id: 'att-3', filename: 'old.json', size: 32, type: 'application/json', status: 'ready', path: '/tmp/old.json' }
      ],
      session: { id: 'claude-code:local:restore-3', agent: 'claude-code', engine_type: 'headless', state: 0 }
    };
    tab3.chatInputEl.value = 'First draft';
    const sendPromise = sendChatPrompt(tab3);
    tab3.chatInputEl.value = 'User started typing something else';
    rejectPending(new Error('timeout'));
    await sendPromise;

    assert.equal(tab3.chatInputEl.value, 'User started typing something else');
    assert.equal(tab3.pendingAttachments.length, 0);
  } finally {
    clearChatDraft('tab-restore-1');
    clearChatDraft('tab-restore-2');
    clearChatDraft('tab-restore-3');
    globalThis.fetch = prevFetch;
  }
});

test('sendChatPrompt ignores re-entrant calls while dispatchingPrompt is true', async () => {
  const prevFetch = globalThis.fetch;
  let fetchCount = 0;
  let resolveFetch;
  globalThis.fetch = () => {
    fetchCount++;
    return new Promise((resolve) => {
      resolveFetch = resolve;
    });
  };

  try {
    const tabObj = {
      id: 'tab-reentrant-1',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      chatSendBtn: new MockElement('button'),
      pendingAttachments: [],
      session: { id: 'claude-code:local:reentrant-1', agent: 'claude-code', engine_type: 'headless', state: 0 }
    };
    tabObj.chatInputEl.value = 'Send once';

    const firstCall = sendChatPrompt(tabObj);
    assert.equal(tabObj.dispatchingPrompt, true);

    tabObj.chatInputEl.value = 'Accidental double submit';
    await sendChatPrompt(tabObj);
    assert.equal(fetchCount, 1);

    resolveFetch({ ok: true, status: 200, json: async () => ({ status: 'running' }) });
    await firstCall;
    assert.equal(tabObj.dispatchingPrompt, false);
    assert.equal(fetchCount, 1);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('sendChatPrompt re-enables send button when dataset.mode is already send on fetch failure', async () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => {
    throw new Error('offline');
  };

  try {
    const sendBtn = new MockElement('button');
    sendBtn.dataset.mode = 'send';
    sendBtn.disabled = false;

    const tabObj = {
      id: 'tab-sendbtn-recover',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      chatSendBtn: sendBtn,
      pendingAttachments: [],
      session: { id: 'claude-code:local:sendbtn-recover', agent: 'claude-code', engine_type: 'headless', state: 0 }
    };
    tabObj.chatInputEl.value = 'Retry me';

    await sendChatPrompt(tabObj);

    assert.equal(sendBtn.dataset.mode, 'send');
    assert.equal(sendBtn.disabled, false);
  } finally {
    clearChatDraft('tab-sendbtn-recover');
    globalThis.fetch = prevFetch;
  }
});

test('sendChatPrompt does not re-enter working state if terminal SSE done/error cleared inFlightPrompt mid-fetch', async () => {
  const prevFetch = globalThis.fetch;
  let resolveFetch;
  globalThis.fetch = (url) => {
    const u = String(url || '');
    if (u.includes('/v1/sessions/prompt') && !u.includes('/queue')) {
      return new Promise((resolve) => {
        resolveFetch = resolve;
      });
    }
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ messages: [], items: [], paused: false }) });
  };

  try {
    const sendBtn = new MockElement('button');
    sendBtn.dataset.mode = 'send';
    const cancelBtn = new MockElement('button');
    cancelBtn.style.display = 'none';
    const tabObj = {
      id: 'tab-fast-done',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatInputEl: new MockElement('textarea'),
      chatSendBtn: sendBtn,
      chatCancelBtn: cancelBtn,
      chatStatusBadge: new MockElement('span'),
      pendingAttachments: [],
      session: { id: 'claude-code:local:fast-done', agent: 'claude-code', engine_type: 'headless', state: 0 }
    };
    tabObj.chatInputEl.value = 'Quick turn';

    const sendPromise = sendChatPrompt(tabObj);
    assert.ok(tabObj.inFlightPrompt);

    // Terminal SSE done arrives before POST /v1/sessions/prompt resolves
    handleChatStreamEvent(tabObj, { type: 'done', text: 'Done immediately' });
    assert.equal(tabObj.inFlightPrompt, null);
    assert.equal(tabObj.sending, false);

    resolveFetch({ ok: true, status: 200, json: async () => ({ status: 'running' }) });
    await sendPromise;

    assert.equal(tabObj.sending, false);
    assert.equal(tabObj._lastPromptDispatchedAt, 0);
    assert.equal(tabObj.inFlightPrompt, null);
    assert.equal(sendBtn.disabled, false);
    assert.equal(sendBtn.dataset.mode, 'send');
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('onSessionUpdated preserves optimistic prompt and sending state during 3s dispatch grace window', async () => {
  const prevFetch = globalThis.fetch;
  const fetchedUrls = [];
  globalThis.fetch = async (url) => {
    const u = String(url);
    fetchedUrls.push(u);
    if (u.includes('/v1/sessions/prompt')) {
      return { ok: true, status: 200, json: async () => ({ status: 'running' }) };
    }
    if (u.includes('/v1/sessions/transcript')) {
      return { ok: true, status: 200, json: async () => ({ messages: [] }) };
    }
    if (u.includes('/v1/sessions/prompt/queue')) {
      return { ok: true, status: 200, json: async () => ({ items: [], paused: false }) };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  const tabObj = {
    id: 'tab-grace-1',
    viewMode: 'chat',
    chatMessagesEl: new MockElement('div'),
    chatInputEl: new MockElement('textarea'),
    chatSendBtn: new MockElement('button'),
    chatCancelBtn: new MockElement('button'),
    chatStatusBadge: new MockElement('span'),
    pendingAttachments: [],
    session: { id: 'claude-code:local:grace-1', agent: 'claude-code', engine_type: 'headless', state: 3 }
  };
  state.openTabs.set(tabObj.id, tabObj);

  try {
    tabObj.chatInputEl.value = 'Run diagnostics';
    await sendChatPrompt(tabObj);

    assert.equal(tabObj.sending, true);
    assert.ok(tabObj.inFlightPrompt);
    assert.ok(tabObj._lastPromptDispatchedAt > 0);
    fetchedUrls.length = 0;

    // Premature idle poll arrives right after POST returns while daemon worker is still starting
    chat.onSessionUpdated({ id: tabObj.session.id, engine_type: 'headless', state: 3 });

    assert.equal(tabObj.sending, true, 'sending must stay true during 3s grace window');
    assert.ok(tabObj.inFlightPrompt, 'inFlightPrompt must not be wiped during 3s grace window');
    assert.equal(tabObj.chatMessagesEl.querySelectorAll('.chat-msg.user-msg').length, 1);
    assert.equal(fetchedUrls.some((u) => u.includes('/transcript')), false);

    // StateWorking clears the startup grace window; subsequent StateIdle reconciles normally
    chat.onSessionUpdated({ id: tabObj.session.id, engine_type: 'headless', state: 1 });
    assert.equal(tabObj._lastPromptDispatchedAt, 0);

    chat.onSessionUpdated({ id: tabObj.session.id, engine_type: 'headless', state: 3 });
    assert.equal(tabObj.sending, false);
    assert.equal(tabObj.inFlightPrompt, null);
    assert.equal(fetchedUrls.some((u) => u.includes('/transcript')), true);

    // Expired grace window (>3000ms) also reconciles when StateWorking never arrived
    fetchedUrls.length = 0;
    tabObj.chatInputEl.value = 'Second prompt';
    await sendChatPrompt(tabObj);
    tabObj._lastPromptDispatchedAt = Date.now() - 3500;
    chat.onSessionUpdated({ id: tabObj.session.id, engine_type: 'headless', state: 3 });
    assert.equal(tabObj.sending, false);
    assert.equal(fetchedUrls.some((u) => u.includes('/transcript')), true);
  } finally {
    disconnectChatStream(tabObj);
    state.openTabs.delete(tabObj.id);
    globalThis.fetch = prevFetch;
  }
});

test('extractPastedAttachmentFiles accepts xml/html/json/pdf and setupChatInterface includes .html,.htm,.xml accept', () => {
  const makeItem = (kind, type, name) => ({
    kind,
    type,
    getAsFile: () => ({ name, type })
  });

  const files = chat.extractPastedAttachmentFiles({
    items: [
      makeItem('file', 'application/xml', 'feed.xml'),
      makeItem('file', 'text/xml', 'schema.xml'),
      makeItem('file', 'text/html', 'report.html'),
      makeItem('file', 'application/json', 'data.json'),
      makeItem('file', 'application/pdf', 'spec.pdf'),
      makeItem('file', '', 'fallback.xml'),
      makeItem('file', '', 'fallback.html'),
      makeItem('file', 'application/octet-stream', 'octet.htm'),
      makeItem('file', '', 'malware.exe'),
      makeItem('file', 'application/x-sh', 'run.sh'),
      makeItem('file', '', 'xml'),
      makeItem('string', 'text/html', 'copied-rich-text.html')
    ]
  });

  assert.deepEqual(
    files.map((f) => f.name),
    ['feed.xml', 'schema.xml', 'report.html', 'data.json', 'spec.pdf', 'fallback.xml', 'fallback.html', 'octet.htm']
  );

  const chatView = new MockElement('div');
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => ({ messages: [], items: [] }) });
  try {
    const tabObj = {
      id: 'tab-accept-test',
      viewMode: 'chat',
      session: { id: 'claude-code:local:accept-1', agent: 'claude-code', engine_type: 'tmux', state: 0 }
    };
    chat.setupChatInterface(tabObj, chatView, tabObj.session);
    assert.ok(tabObj.chatFileInput);
    const acceptAttr = tabObj.chatFileInput.getAttribute('accept') || '';
    for (const ext of ['.html', '.htm', '.xml', '.json', '.pdf']) {
      assert.ok(acceptAttr.includes(ext), `expected chat-file-input accept to include ${ext}, got ${acceptAttr}`);
    }
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('blocked reload (JSON non-empty and NDJSON total=0) hydrates blocked state, renders card, and never enters working UI', async () => {
  const prevFetch = globalThis.fetch;
  const prevSessions = state.sessions;
  const blockedPayload = {
    kind: 'question',
    question: 'Pick database engine?',
    options: ['SQLite', 'Postgres'],
    questions: [{ question: 'Pick database engine?', header: 'DB', options: ['SQLite', 'Postgres'] }]
  };

  try {
    assert.equal(chat.isSessionBlocked({ state: 2 }), true);
    assert.equal(chat.isSessionBlocked({ state: 'blocked' }), true);
    assert.equal(chat.isSessionBlocked({ state: 1 }), false);

    // 1. JSON non-empty transcript with stale working session state=1
    const fleetEntry1 = { id: 'claude-code:local:blk-json', agent: 'claude-code', state: 1, blocked: null };
    state.sessions = [fleetEntry1];
    const container1 = new MockElement('div');
    const cancelBtn1 = new MockElement('button');
    const sendBtn1 = new MockElement('button');
    const statusBadge1 = new MockElement('span');
    const tab1 = {
      id: 'tab-blk-json',
      viewMode: 'chat',
      sending: true,
      chatMessagesEl: container1,
      chatCancelBtn: cancelBtn1,
      chatSendBtn: sendBtn1,
      chatStatusBadge: statusBadge1,
      chatInputEl: new MockElement('textarea'),
      session: { id: 'claude-code:local:blk-json', agent: 'claude-code', engine_type: 'headless', state: 1 }
    };

    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: { get: () => 'application/json' },
          json: async () => ({
            session_id: 'claude-code:local:blk-json',
            messages: [
              { role: 'user', content: 'Setup DB', turn_id: 'turn-blk-1', timestamp: '2026-12-04T12:00:00Z' },
              { role: 'assistant', content: 'Asking user.', tool_calls: ['AskUserQuestion: Pick database engine?'], turn_id: 'turn-blk-1', in_flight: false, timestamp: '2026-12-04T12:00:01Z' }
            ],
            in_flight_turn: { turn_id: 'turn-blk-1', last_seq: 4, active: false, blocked: blockedPayload }
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tab1);
    assert.equal(tab1.session.state, 2);
    assert.deepEqual(tab1.session.blocked, blockedPayload);
    assert.equal(fleetEntry1.state, 2);
    assert.deepEqual(fleetEntry1.blocked, blockedPayload);
    assert.equal(tab1.sending, false);
    assert.equal(tab1.activeTurnId, 'turn-blk-1');
    assert.equal(tab1.lastStreamSeq, 4);
    assert.equal(cancelBtn1.style.display, 'none');
    assert.ok(!statusBadge1.textContent.includes('Working'));
    assert.ok(container1.querySelector('.chat-interactive-card:not(.answered)'), 'Expected question card on non-empty JSON reload');

    // 2. NDJSON total=0 transcript with blocked in_flight_turn
    const fleetEntry2 = { id: 'claude-code:local:blk-empty', agent: 'claude-code', state: 1, blocked: null };
    state.sessions = [fleetEntry2];
    const container2 = new MockElement('div');
    const cancelBtn2 = new MockElement('button');
    const sendBtn2 = new MockElement('button');
    const statusBadge2 = new MockElement('span');
    const tab2 = {
      id: 'tab-blk-empty',
      viewMode: 'chat',
      sending: true,
      chatMessagesEl: container2,
      chatCancelBtn: cancelBtn2,
      chatSendBtn: sendBtn2,
      chatStatusBadge: statusBadge2,
      chatInputEl: new MockElement('textarea'),
      session: { id: 'claude-code:local:blk-empty', agent: 'claude-code', engine_type: 'headless', state: 1 }
    };

    const metaLine = JSON.stringify({
      type: 'meta',
      session_id: 'claude-code:local:blk-empty',
      total: 0,
      in_flight_turn: { turn_id: 'turn-blk-0', last_seq: 2, active: false, blocked: blockedPayload }
    }) + '\n';
    const encoder = new TextEncoder();
    const stream = new ReadableStream({
      start(ctrl) {
        ctrl.enqueue(encoder.encode(metaLine));
        ctrl.close();
      }
    });

    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson; charset=utf-8' }),
          body: stream
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tab2);
    assert.equal(tab2.session.state, 2);
    assert.equal(fleetEntry2.state, 2);
    assert.equal(tab2.sending, false);
    assert.equal(tab2.activeTurnId, 'turn-blk-0');
    assert.equal(tab2.lastStreamSeq, 2);
    assert.equal(cancelBtn2.style.display, 'none');
    assert.ok(container2.querySelector('.chat-interactive-card:not(.answered)'), 'Expected question card on total===0 NDJSON reload');

    // 3. setupChatInterface on blocked session never enters working UI
    const chatView3 = new MockElement('div');
    const tab3 = {
      id: 'tab-blk-setup',
      viewMode: 'chat',
      session: { id: 'claude-code:local:blk-setup', agent: 'claude-code', engine_type: 'headless', state: 2, blocked: blockedPayload }
    };
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: { get: () => 'application/json' },
          json: async () => ({
            session_id: 'claude-code:local:blk-setup',
            messages: [],
            in_flight_turn: { turn_id: 'turn-blk-3', last_seq: 1, active: false, blocked: blockedPayload }
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({ items: [], subagents: [], models: [] }) };
    };
    chat.setupChatInterface(tab3, chatView3, tab3.session);
    assert.equal(Boolean(tab3.sending), false);
    assert.equal(tab3.chatCancelBtn.style.display, 'none');
    await new Promise(r => setTimeout(r, 10));
    assert.equal(Boolean(tab3.sending), false);
    assert.ok(tab3.chatMessagesEl.querySelector('.chat-interactive-card:not(.answered)'), 'Expected card after setupChatInterface on blocked session');
  } finally {
    state.sessions = prevSessions;
    globalThis.fetch = prevFetch;
  }
});

test('handleChatStreamEvent finalizes active turn on interactive_block and clears card on control_resolved', () => {
  const prevSessions = state.sessions;
  const fleetEntry = { id: 'claude-code:local:stream-blk', agent: 'claude-code', state: 1, blocked: null };
  state.sessions = [fleetEntry];

  try {
    const container = new MockElement('div');
    const sendBtn = new MockElement('button');
    const cancelBtn = new MockElement('button');
    const statusBadge = new MockElement('span');
    const tabObj = {
      id: 'tab-stream-blk',
      viewMode: 'chat',
      sending: true,
      chatMessagesEl: container,
      chatInputEl: new MockElement('textarea'),
      chatSendBtn: sendBtn,
      chatCancelBtn: cancelBtn,
      chatStatusBadge: statusBadge,
      session: { id: 'claude-code:local:stream-blk', agent: 'claude-code', engine_type: 'headless', state: 1 }
    };

    handleChatStreamEvent(tabObj, { type: 'turn_start', turn_id: 'turn-s1', seq: 1, text: 'Help pick' });
    handleChatStreamEvent(tabObj, { type: 'text_delta', turn_id: 'turn-s1', seq: 2, text: 'Checking options' });
    handleChatStreamEvent(tabObj, {
      type: 'tool_start',
      turn_id: 'turn-s1',
      seq: 3,
      tool_name: 'AskUserQuestion',
      tool_input: { questions: [{ question: 'Pick one?' }] }
    });

    assert.ok(tabObj.activeTurnMsgEl, 'activeTurnMsgEl must exist before interactive_block');
    assert.ok(tabObj.activeTurnMsgEl.classList.contains('in-flight'));
    assert.ok(container.querySelector('.chat-streaming-cursor'));
    assert.ok(container.querySelector('.chat-tool-call-item.in-progress'));

    const blk = { kind: 'question', question: 'Pick one?', options: ['A', 'B'] };
    handleChatStreamEvent(tabObj, {
      type: 'interactive_block',
      turn_id: 'turn-s1',
      seq: 4,
      tool_name: 'AskUserQuestion',
      blocked: blk
    });

    assert.equal(tabObj.activeTurnMsgEl, null);
    assert.equal(tabObj.activeTurnBuffer, '');
    assert.equal(tabObj.activeTurnThinking, '');
    assert.deepEqual(tabObj.activeTurnTools, []);
    assert.equal(tabObj.inFlightPrompt, null);
    assert.equal(tabObj.sending, false);
    assert.equal(tabObj.session.state, 2);
    assert.equal(fleetEntry.state, 2);
    assert.deepEqual(fleetEntry.blocked, blk);
    assert.equal(cancelBtn.style.display, 'none');
    assert.equal(sendBtn.dataset.mode, 'send');
    assert.equal(container.querySelectorAll('.chat-msg.assistant-msg.in-flight').length, 0);
    assert.equal(container.querySelectorAll('.chat-streaming-cursor').length, 0);
    assert.equal(container.querySelectorAll('.chat-tool-call-item.in-progress').length, 0);
    assert.ok(container.querySelector('.chat-interactive-card:not(.answered)'));

    handleChatStreamEvent(tabObj, { type: 'control_resolved', turn_id: 'turn-s1', seq: 5 });

    assert.equal(container.querySelectorAll('.chat-interactive-card:not(.answered)').length, 0);
    assert.equal(tabObj.session.blocked, null);
    assert.equal(tabObj.session.state, 1);
    assert.equal(fleetEntry.blocked, null);
    assert.equal(fleetEntry.state, 1);
    assert.equal(tabObj.sending, true);
    assert.equal(cancelBtn.style.display, 'inline-flex');
    assert.ok(statusBadge.textContent.includes('Working'));
  } finally {
    state.sessions = prevSessions;
  }
});

test('loadChatTranscript advances activeTurnId and lastStreamSeq on newer blocked turn and card forwards request_id', async () => {
  const prevSessions = state.sessions;
  const prevFetch = globalThis.fetch;

  try {
    const reqBodies = [];
    const fleetEntry = { id: 'claude-code:local:req-blk', agent: 'claude-code', state: 1, blocked: null };
    state.sessions = [fleetEntry];

    const container = new MockElement('div');
    const tabObj = {
      id: 'tab-req-blk',
      viewMode: 'chat',
      sending: false,
      activeTurnId: 'turn-prev-finished',
      lastStreamSeq: 12,
      chatMessagesEl: container,
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: { id: 'claude-code:local:req-blk', agent: 'claude-code', engine_type: 'headless', state: 1 }
    };

    const blockedWithReq = {
      kind: 'question',
      request_id: 'req_ctrl_42',
      question: 'Pick region?',
      options: ['us-east', 'eu-west']
    };

    globalThis.fetch = async (url, init) => {
      const urlStr = String(url);
      if (urlStr.includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: { get: () => 'application/json' },
          json: async () => ({
            session_id: 'claude-code:local:req-blk',
            messages: [
              { role: 'user', content: 'Deploy', turn_id: 'turn-next-blk', timestamp: '2026-12-04T12:00:00Z' }
            ],
            in_flight_turn: { turn_id: 'turn-next-blk', last_seq: 4, active: false, blocked: blockedWithReq }
          })
        };
      }
      if (urlStr.includes('/v1/sessions/respond')) {
        reqBodies.push(JSON.parse(init.body));
        return { ok: true, status: 200, json: async () => ({ status: 'ok' }) };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tabObj);
    assert.equal(tabObj.activeTurnId, 'turn-next-blk');
    assert.equal(tabObj.lastStreamSeq, 4);

    const submitBtn = container.querySelector('.btn-submit-question');
    assert.ok(submitBtn, 'Expected interactive question card submit button');
    await submitBtn.dispatchEvent({ type: 'click', target: submitBtn });
    await new Promise(r => setTimeout(r, 10));

    assert.equal(reqBodies.length, 1);
    assert.equal(reqBodies[0].request_id, 'req_ctrl_42');
    assert.equal(reqBodies[0].action, 'answer');

    // Card without request_id omits request_id in payload
    const tabNoReq = {
      id: 'tab-no-req',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: { id: 'claude-code:local:no-req', agent: 'claude-code', engine_type: 'headless', state: 2 }
    };
    renderInteractiveBlockCard(tabNoReq, { kind: 'question', question: 'Confirm?', options: ['Yes', 'No'] });
    const btnNoReq = tabNoReq.chatMessagesEl.querySelector('.btn-submit-question');
    await btnNoReq.dispatchEvent({ type: 'click', target: btnNoReq });
    await new Promise(r => setTimeout(r, 10));

    assert.equal(reqBodies.length, 2);
    assert.equal(Object.prototype.hasOwnProperty.call(reqBodies[1], 'request_id'), false);

    // Explicit empty requestId ('') must NOT fall back to a newer tabObj.session.blocked.request_id, while omitted defaults (null) still do
    const tabMixed = {
      id: 'tab-mixed-req',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: {
        id: 'claude-code:local:mixed-req',
        agent: 'claude-code',
        engine_type: 'headless',
        state: 2,
        blocked: { kind: 'question', request_id: 'req_newer_99', question: 'New?', options: ['A'] }
      }
    };
    await chat.submitSessionResponse(tabMixed, 'answer', 'Old answer', '');
    assert.equal(reqBodies.length, 3);
    assert.equal(Object.prototype.hasOwnProperty.call(reqBodies[2], 'request_id'), false);

    tabMixed.session.blocked = { kind: 'question', request_id: 'req_newer_99', question: 'New?', options: ['A'] };
    await chat.submitSessionResponse(tabMixed, 'answer', 'Fallback answer');
    assert.equal(reqBodies.length, 4);
    assert.equal(reqBodies[3].request_id, 'req_newer_99');
  } finally {
    state.sessions = prevSessions;
    globalThis.fetch = prevFetch;
  }
});

test('renderInteractiveBlockCard renders Dismiss button and handles non-control and stdio_control dismiss responses without empty user bubble', async () => {
  const prevFetch = globalThis.fetch;
  const prevSessions = state.sessions;
  const reqBodies = [];
  let nextResp = { ok: true, status: 200, json: async () => ({ status: 'dismissed' }) };

  globalThis.fetch = async (url, opts = {}) => {
    if (String(url).includes('/v1/sessions/respond')) {
      reqBodies.push(JSON.parse(opts.body));
    }
    return nextResp;
  };

  try {
    // 1. Non-control headless BlockQuestion dismiss -> state = 3, sending = false, no user bubble
    const container1 = new MockElement('div');
    container1.className = 'chat-messages-container';
    const tab1 = {
      id: 'tab-q-dismiss-1',
      viewMode: 'chat',
      chatMessagesEl: container1,
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: {
        id: 'claude-code:local:sess-q-dismiss-1',
        agent: 'claude-code',
        state: 2,
        blocked: { kind: 'question', request_id: 'req_web_dismiss_1', question: 'Choose DB', options: ['SQLite', 'Postgres'] }
      }
    };
    state.sessions = [tab1.session];

    renderInteractiveBlockCard(tab1, tab1.session.blocked);
    const card1 = container1.querySelector('.chat-interactive-card');
    const btnSubmit1 = card1.querySelector('.btn-submit-question');
    const btnDismiss1 = card1.querySelector('.btn-dismiss-question');
    assert.ok(btnDismiss1, 'Question card must render .btn-dismiss-question');

    btnDismiss1.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(reqBodies.length, 1);
    assert.deepEqual(reqBodies[0], {
      id: 'claude-code:local:sess-q-dismiss-1',
      action: 'dismiss',
      answer: '',
      request_id: 'req_web_dismiss_1'
    });
    assert.ok(card1.classList.contains('answered'));
    assert.equal(btnSubmit1.disabled, true);
    assert.equal(btnDismiss1.disabled, true);
    for (const inp of card1.querySelectorAll('input[type="radio"], input[type="checkbox"]')) {
      assert.equal(inp.disabled, true);
    }
    const otherInput1 = card1.querySelector('.interactive-other-input');
    assert.equal(otherInput1.disabled, true);
    assert.equal(otherInput1.readOnly, true);
    assert.ok(card1.querySelector('.interactive-answered-badge').textContent.includes('Dismissed'));
    assert.equal(container1.querySelectorAll('.chat-msg.user-msg').length, 0, 'Dismiss must not append an empty user bubble');
    assert.equal(tab1.session.blocked, null);
    assert.equal(tab1.session.state, 3);
    assert.equal(tab1.sending, false);

    // Repeat click ignored after card answered
    btnDismiss1.dispatchEvent({ type: 'click', target: btnDismiss1 });
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(reqBodies.length, 1);

    // 2. stdio_control dismiss -> keeps sending = true and state = 1 until SSE completes
    nextResp = { ok: true, status: 200, json: async () => ({ status: 'ok', mode: 'stdio_control' }) };
    const container2 = new MockElement('div');
    container2.className = 'chat-messages-container';
    const tab2 = {
      id: 'tab-q-dismiss-2',
      viewMode: 'chat',
      chatMessagesEl: container2,
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: {
        id: 'claude-code:local:sess-q-dismiss-2',
        agent: 'claude-code',
        state: 2,
        blocked: {
          kind: 'question',
          request_id: 'req_web_dismiss_2',
          questions: [{ question: 'Pick checks', options: ['Lint'], multi_select: true }]
        }
      }
    };
    state.sessions = [tab2.session];

    renderInteractiveBlockCard(tab2, tab2.session.blocked);
    const card2 = container2.querySelector('.chat-interactive-card');
    card2.querySelector('.btn-dismiss-question').click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(reqBodies.length, 2);
    assert.equal(reqBodies[1].action, 'dismiss');
    assert.equal(reqBodies[1].answer, '');
    assert.equal(reqBodies[1].request_id, 'req_web_dismiss_2');
    assert.equal(container2.querySelectorAll('.chat-msg.user-msg').length, 0);
    assert.equal(tab2.session.blocked, null);
    assert.equal(tab2.session.state, 1);
    assert.equal(tab2.sending, true);

    // 3. Error response on dismiss (HTTP 409/500) preserves blocked state, does not mark answered, and re-enables buttons
    nextResp = { ok: false, status: 409, text: async () => 'stale request' };
    const container3 = new MockElement('div');
    container3.className = 'chat-messages-container';
    const origBlocked3 = { kind: 'question', request_id: 'req_web_dismiss_3', question: 'Keep going?', options: ['Yes'] };
    const tab3 = {
      id: 'tab-q-dismiss-3',
      viewMode: 'chat',
      chatMessagesEl: container3,
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      session: { id: 'claude-code:local:sess-q-dismiss-3', agent: 'claude-code', state: 2, blocked: origBlocked3 }
    };
    renderInteractiveBlockCard(tab3, origBlocked3);
    const card3 = container3.querySelector('.chat-interactive-card');
    const btnSubmit3 = card3.querySelector('.btn-submit-question');
    const btnDismiss3 = card3.querySelector('.btn-dismiss-question');
    btnDismiss3.click();
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(card3.classList.contains('answered'), false, 'Failed dismiss must not mark card answered');
    assert.equal(btnSubmit3.disabled, false, 'Failed dismiss must re-enable Submit button');
    assert.equal(btnDismiss3.disabled, false, 'Failed dismiss must re-enable Dismiss button');
    assert.equal(btnDismiss3.textContent, 'Dismiss', 'Failed dismiss must restore Dismiss label');
    assert.deepEqual(tab3.session.blocked, origBlocked3, 'Failed dismiss must keep session.blocked intact');
    assert.equal(tab3.session.state, 2);
    assert.equal(Boolean(tab3.sending), false);

    // 4. Faster SSE control_resolved + turn_complete arriving while stdio_control dismiss fetch is pending must NOT be overwritten
    let resolveDelayedFetch;
    globalThis.fetch = async (url, opts = {}) => {
      if (String(url).includes('/v1/sessions/respond')) {
        reqBodies.push(JSON.parse(opts.body));
        return new Promise((resolve) => {
          resolveDelayedFetch = resolve;
        });
      }
      return { ok: true, status: 200, json: async () => ({}) };
    };
    const container4 = new MockElement('div');
    container4.className = 'chat-messages-container';
    const tab4 = {
      id: 'tab-q-dismiss-4',
      viewMode: 'chat',
      chatMessagesEl: container4,
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: {
        id: 'claude-code:local:sess-q-dismiss-4',
        agent: 'claude-code',
        state: 2,
        blocked: { kind: 'question', request_id: 'req_web_dismiss_4', question: 'Confirm?', options: ['OK'] }
      }
    };
    state.sessions = [tab4.session];
    renderInteractiveBlockCard(tab4, tab4.session.blocked);
    const card4 = container4.querySelector('.chat-interactive-card');
    const btnDismiss4 = card4.querySelector('.btn-dismiss-question');
    btnDismiss4.click();
    assert.equal(btnDismiss4.disabled, true);
    assert.equal(btnDismiss4.textContent, 'Dismissing...');

    // Simulate faster SSE arriving before fetch resolves
    handleChatStreamEvent(tab4, { type: 'control_resolved', turn_id: 'turn-fast' });
    handleChatStreamEvent(tab4, { type: 'turn_complete', turn_id: 'turn-fast', text: 'Done.' });
    assert.equal(tab4.sending, false);
    assert.equal(tab4.session.state, 3);

    // Now resolve the delayed stdio_control dismiss fetch
    resolveDelayedFetch({ ok: true, status: 200, json: async () => ({ status: 'ok', mode: 'stdio_control' }) });
    await new Promise((r) => setTimeout(r, 10));

    assert.equal(tab4.sending, false, 'Delayed dismiss fetch resolution must NOT overwrite completed SSE turn back to sending=true');
    assert.equal(tab4.session.state, 3, 'Delayed dismiss fetch resolution must keep session state=3');

    // 5. turn_start arriving while dismiss fetch is in flight protects new turn from 200 dismissed or 409 error
    let resolveTurnRaceFetch;
    globalThis.fetch = async (url, opts = {}) => {
      reqBodies.push(JSON.parse(opts.body));
      return new Promise((resolve) => {
        resolveTurnRaceFetch = resolve;
      });
    };
    const tab5 = {
      id: 'tab-q-dismiss-5',
      viewMode: 'chat',
      chatMessagesEl: new MockElement('div'),
      chatCancelBtn: new MockElement('button'),
      chatSendBtn: new MockElement('button'),
      chatStatusBadge: new MockElement('span'),
      chatInputEl: new MockElement('textarea'),
      session: {
        id: 'claude-code:local:sess-q-dismiss-5',
        agent: 'claude-code',
        state: 2,
        blocked: { kind: 'question', request_id: 'req_web_dismiss_5', question: 'Confirm?', options: ['OK'] }
      }
    };
    state.sessions = [tab5.session];
    const dismissRacePromise = chat.submitSessionResponse(tab5, 'dismiss', '', 'req_web_dismiss_5');
    handleChatStreamEvent(tab5, { type: 'turn_start', turn_id: 'turn-queued', text: 'Next queued prompt' });
    assert.equal(tab5.sending, true);
    assert.equal(tab5.session.state, 1);

    resolveTurnRaceFetch({ ok: false, status: 409, text: async () => 'stale request' });
    const raceOk = await dismissRacePromise;
    assert.equal(raceOk, false);
    assert.equal(tab5.sending, true, '409 dismiss failure must NOT tear down a newer turn started via turn_start');
    assert.equal(tab5.session.state, 1);
  } finally {
    state.sessions = prevSessions;
    globalThis.fetch = prevFetch;
  }
});

test('image/video preview cards and file context menu wire into media lightbox', async () => {
  const { showChatFileContextMenu, hideChatFileContextMenu } = await import('./context-menu.js');
  const { getMediaLightboxState, closeMediaLightbox } = await import('./media-lightbox.js');

  const session = { id: 'sess-lb', cwd: '/workspace', host: 'local' };
  const imgCard = chat.createChatImagePreviewCard('/tmp/screen1.png', session, 'First screenshot');
  assert.equal(imgCard.dataset.lightboxMedia, 'true');
  assert.equal(imgCard.dataset.lightboxKind, 'image');
  assert.equal(imgCard.dataset.lightboxFilename, 'screen1.png');

  const vidCard = chat.createChatMediaPreviewCard('/tmp/verify.mp4', session, 'Run recording');
  assert.equal(vidCard.dataset.lightboxMedia, 'true');
  assert.equal(vidCard.dataset.lightboxKind, 'video');
  assert.ok(vidCard.innerHTML.includes('data-action="lightbox"'), 'Video card should render a Lightbox button');

  const audioCard = chat.createChatMediaPreviewCard('/tmp/clip.mp3', session);
  assert.equal(audioCard.dataset.lightboxMedia, undefined, 'Audio card should not be tagged for lightbox');

  const pill = new MockElement('span');
  pill.getBoundingClientRect = () => ({ left: 10, bottom: 20, top: 10, right: 100 });

  showChatFileContextMenu(pill, '/tmp/screen1.png', session, 10, 20);
  const menuEl = document.body.querySelector('#chatFileContextMenu');
  assert.ok(menuEl, 'Expected file context menu');
  assert.ok(menuEl.innerHTML.includes('data-action="lightbox"'), 'Image pill menu must include View in Lightbox');
  assert.ok(menuEl.innerHTML.includes('data-action="browser"'), 'Image pill menu must keep Open in Browser');

  showChatFileContextMenu(pill, '/tmp/verify.mp4', session, 10, 20);
  assert.ok(menuEl.innerHTML.includes('data-action="lightbox"'), 'Video pill menu must include View in Lightbox');
  assert.ok(menuEl.innerHTML.includes('data-action="browser"'), 'Video pill menu must keep Open in Browser');

  showChatFileContextMenu(pill, '/tmp/main.go', session, 10, 20);
  assert.ok(!menuEl.innerHTML.includes('data-action="lightbox"'), 'Non-media pill menu must not include View in Lightbox');
  assert.ok(menuEl.innerHTML.includes('data-action="browser"'), 'Non-media pill menu must keep Open in Browser');

  hideChatFileContextMenu();
  closeMediaLightbox();
  assert.equal(getMediaLightboxState().isOpen, false);
});

test('deduplicateTurnDomBubbles preserves pre- and post-question assistant bubbles separated by user/card', () => {
  const container = new MockElement('div');
  const user1 = new MockElement('div');
  user1.className = 'chat-msg user-msg';
  user1.dataset.turnId = 'turn-qa-1';

  const preAsst = new MockElement('div');
  preAsst.className = 'chat-msg assistant-msg';
  preAsst.dataset.turnId = 'turn-qa-1';
  preAsst.textContent = 'Before question';

  const answerUser = new MockElement('div');
  answerUser.className = 'chat-msg user-msg';
  answerUser.textContent = 'Postgres';

  const postAsst = new MockElement('div');
  postAsst.className = 'chat-msg assistant-msg';
  postAsst.dataset.turnId = 'turn-qa-1';
  postAsst.textContent = 'After question';

  const dupPostAsst = new MockElement('div');
  dupPostAsst.className = 'chat-msg assistant-msg';
  dupPostAsst.dataset.turnId = 'turn-qa-1';
  dupPostAsst.textContent = 'Duplicate after question';

  container.appendChild(user1);
  container.appendChild(preAsst);
  container.appendChild(answerUser);
  container.appendChild(postAsst);
  container.appendChild(dupPostAsst);

  chat.deduplicateTurnDomBubbles(container);

  const assistants = container.querySelectorAll('.chat-msg.assistant-msg');
  assert.equal(assistants.length, 2, 'must keep both pre- and post-question assistant segments and deduplicate within same segment');
  assert.equal(assistants[0], preAsst);
  assert.equal(assistants[1], postAsst);

  // Also verify separation by .chat-interactive-card
  const container2 = new MockElement('div');
  const pre2 = new MockElement('div');
  pre2.className = 'chat-msg assistant-msg';
  pre2.dataset.turnId = 'turn-qa-2';
  const card = new MockElement('div');
  card.className = 'chat-interactive-card';
  const post2 = new MockElement('div');
  post2.className = 'chat-msg assistant-msg in-flight';
  post2.dataset.turnId = 'turn-qa-2';
  container2.appendChild(pre2);
  container2.appendChild(card);
  container2.appendChild(post2);

  chat.deduplicateTurnDomBubbles(container2);
  assert.equal(container2.querySelectorAll('.chat-msg.assistant-msg').length, 2);
});

test('ensureActiveAssistantMessage hydrates activeTurnBuffer from dataset.rawContent and onSessionUpdated finalizes in-flight bubble on block', () => {
  const container = new MockElement('div');
  const tabObj = {
    id: 'tab-block-preserve',
    chatMessagesEl: container,
    activeTurnId: 'turn-blk-1',
    activeTurnBuffer: '',
    sending: true,
    session: { id: 'claude-code:local:blk-1', agent: 'claude-code', state: 1, engine_type: 'headless' }
  };

  // Re-attaching to an existing .in-flight node must hydrate activeTurnBuffer from rawContent
  const existingInFlight = new MockElement('div');
  existingInFlight.className = 'chat-msg assistant-msg in-flight';
  existingInFlight.dataset.turnId = 'turn-blk-1';
  existingInFlight.dataset.rawContent = 'Already streamed text';
  existingInFlight.innerHTML = '<div class="chat-msg-body">Already streamed text</div>';
  container.appendChild(existingInFlight);

  const attached = chat.ensureActiveAssistantMessage(tabObj);
  assert.equal(attached, existingInFlight);
  assert.equal(tabObj.activeTurnBuffer, 'Already streamed text');

  // Now simulate onSessionUpdated arriving with blocked state before interactive_block SSE
  const prevTabs = state.openTabs;
  state.openTabs = new Map([[tabObj.id, tabObj]]);
  try {
    chat.onSessionUpdated({
      id: 'claude-code:local:blk-1',
      agent: 'claude-code',
      state: 2,
      engine_type: 'headless',
      blocked: { kind: 'question', question: 'Which DB?', options: ['SQLite', 'Postgres'] }
    });
  } finally {
    state.openTabs = prevTabs;
  }

  assert.equal(existingInFlight.classList.contains('in-flight'), false, 'blocked update must finalize .in-flight bubble');
  assert.equal(existingInFlight.dataset.rawContent, 'Already streamed text');
  assert.equal(tabObj.activeTurnMsgEl, null);

  // Subsequent text_delta after answer must create a new bubble and preserve pre-question bubble
  handleChatStreamEvent(tabObj, {
    turn_id: 'turn-blk-1',
    seq: 10,
    type: 'text_delta',
    text: 'Post-answer text'
  });
  const assistants = container.querySelectorAll('.chat-msg.assistant-msg');
  assert.equal(assistants.length, 2);
  assert.equal(assistants[0].dataset.rawContent, 'Already streamed text');
  assert.equal(tabObj.activeTurnBuffer, 'Post-answer text');
});

test('applyInFlightTurnMeta does not advance lastStreamSeq ahead of open live SSE stream for same turn', () => {
  const container = new MockElement('div');
  const tabObj = {
    id: 'tab-seq-guard',
    chatMessagesEl: container,
    activeTurnId: 'turn-seq-1',
    lastStreamSeq: 5,
    activeTurnBuffer: 'Chunk 1',
    chatEventSource: { readyState: 1 },
    session: { id: 'claude-code:local:seq-1', agent: 'claude-code', state: 1, engine_type: 'headless' }
  };

  // Spool is ahead at seq 9 with text not yet in buffer: must NOT advance lastStreamSeq
  chat.applyInFlightTurnMeta(tabObj, {
    turn_id: 'turn-seq-1',
    last_seq: 9,
    active: true,
    assistant_text: 'Chunk 1 Chunk 2'
  });
  assert.equal(tabObj.lastStreamSeq, 5, 'must not advance lastStreamSeq when open SSE has not yet received spool text');

  // In-transit SSE event with seq 7 must still be accepted
  handleChatStreamEvent(tabObj, {
    turn_id: 'turn-seq-1',
    seq: 7,
    type: 'text_delta',
    text: ' Chunk 2'
  });
  assert.equal(tabObj.lastStreamSeq, 7);
  assert.equal(tabObj.activeTurnBuffer, 'Chunk 1 Chunk 2');

  // When SSE stream is closed (readyState === 2), applyInFlightTurnMeta advances lastStreamSeq normally
  tabObj.chatEventSource = { readyState: 2 };
  chat.applyInFlightTurnMeta(tabObj, {
    turn_id: 'turn-seq-1',
    last_seq: 12,
    active: true,
    assistant_text: 'Chunk 1 Chunk 2 Chunk 3'
  });
  assert.equal(tabObj.lastStreamSeq, 12);

  // Even when activeTurnBuffer already matches spool text, an open live SSE stream must not
  // advance lastStreamSeq so in-transit tool_start/thought_delta events are not dropped.
  tabObj.chatEventSource = { readyState: 1 };
  tabObj.lastStreamSeq = 12;
  tabObj.activeTurnBuffer = 'Chunk 1 Chunk 2 Chunk 3';
  chat.applyInFlightTurnMeta(tabObj, {
    turn_id: 'turn-seq-1',
    last_seq: 15,
    active: true,
    assistant_text: 'Chunk 1 Chunk 2 Chunk 3'
  });
  assert.equal(tabObj.lastStreamSeq, 12, 'must not advance lastStreamSeq on open SSE even when text matches');

  // When finalizeTranscriptLoad hydrates restoredInFlight from inFlightTurn, lastStreamSeq advances
  const restoreContainer = new MockElement('div');
  const restoredEl = new MockElement('div');
  restoredEl.className = 'chat-msg assistant-msg in-flight';
  restoredEl.dataset.turnId = 'turn-seq-1';
  restoredEl.dataset.rawContent = 'Chunk 1 Chunk 2 Chunk 3';
  restoredEl.innerHTML = '<div class="chat-msg-body">Chunk 1 Chunk 2 Chunk 3</div>';
  restoreContainer.appendChild(restoredEl);
  const restoreTab = {
    id: 'tab-seq-restore',
    chatMessagesEl: restoreContainer,
    activeTurnId: 'turn-seq-1',
    lastStreamSeq: 12,
    activeTurnMsgEl: null,
    activeTurnBuffer: 'Chunk 1',
    activeTurnThinking: 'Thought 1',
    chatEventSource: { readyState: 1 },
    session: { id: 'claude-code:local:seq-1', agent: 'claude-code', state: 1, engine_type: 'headless' }
  };
  chat.finalizeTranscriptLoad(
    restoreTab,
    restoreContainer,
    1,
    [],
    null,
    {
      turn_id: 'turn-seq-1',
      last_seq: 16,
      active: true,
      assistant_text: 'Chunk 1 Chunk 2 Chunk 3',
      thinking: 'Thought 1 Thought 2'
    },
    null,
    NaN,
    null,
    null,
    null,
    true,
    true,
    true,
    0,
    null,
    false
  );
  assert.equal(restoreTab.activeTurnBuffer, 'Chunk 1 Chunk 2 Chunk 3', 'lagging partial buffer must hydrate from longer inFlightTurn before advancing seq');
  assert.equal(restoreTab.activeTurnThinking, 'Thought 1 Thought 2', 'lagging partial thinking must hydrate from longer inFlightTurn before advancing seq');
  assert.equal(restoreTab.lastStreamSeq, 16, 'hydrating restoredInFlight must advance lastStreamSeq to inFlightTurn.last_seq');
});

test('handleChatStreamEvent hydrates activeTurnBuffer when re-attaching to matching .in-flight node, ignores mismatched turnId, and resetActiveTurnState clears .in-flight', () => {
  const container = new MockElement('div');
  const staleOtherTurn = new MockElement('div');
  staleOtherTurn.className = 'chat-msg assistant-msg in-flight';
  staleOtherTurn.dataset.turnId = 'turn-other-99';
  staleOtherTurn.dataset.rawContent = 'Other turn text';
  staleOtherTurn.innerHTML = '<div class="chat-msg-body">Other turn text</div>';
  container.appendChild(staleOtherTurn);

  // Mismatched turn_id must NOT attach to staleOtherTurn
  const mismatchTab = {
    id: 'tab-mismatch',
    chatMessagesEl: container,
    activeTurnId: 'turn-reattach-1',
    activeTurnMsgEl: null,
    activeTurnBuffer: '',
    lastStreamSeq: 0,
    session: { id: 'claude-code:local:reattach-1', agent: 'claude-code', state: 1, engine_type: 'headless' }
  };
  handleChatStreamEvent(mismatchTab, {
    turn_id: 'turn-reattach-1',
    seq: 1,
    type: 'text_delta',
    text: 'Fresh turn text'
  });
  assert.notEqual(mismatchTab.activeTurnMsgEl, staleOtherTurn, 'must not attach to .in-flight node with a different turnId');
  assert.equal(mismatchTab.activeTurnBuffer, 'Fresh turn text');

  // Turnless session-level event (e.g. status) must NOT re-attach stale turn-1 .in-flight node
  // when tabObj.activeTurnId already points to turn-2.
  const turnlessContainer = new MockElement('div');
  const staleTurn1 = new MockElement('div');
  staleTurn1.className = 'chat-msg assistant-msg in-flight';
  staleTurn1.dataset.turnId = 'turn-1';
  staleTurn1.dataset.rawContent = 'Turn 1 text';
  turnlessContainer.appendChild(staleTurn1);
  const turnlessTab = {
    id: 'tab-turnless-guard',
    chatMessagesEl: turnlessContainer,
    activeTurnId: 'turn-2',
    activeTurnMsgEl: null,
    activeTurnBuffer: '',
    session: { id: 'claude-code:local:turnless-1', agent: 'claude-code', state: 1, engine_type: 'headless' }
  };
  handleChatStreamEvent(turnlessTab, { type: 'status' });
  assert.equal(turnlessTab.activeTurnMsgEl, null, 'turnless SSE event must not attach to stale turn-1 .in-flight node');
  assert.equal(turnlessTab.activeTurnBuffer, '');

  // Matching turn_id re-attach preserves dataset.rawContent
  const container2 = new MockElement('div');
  const existingInFlight = new MockElement('div');
  existingInFlight.className = 'chat-msg assistant-msg in-flight';
  existingInFlight.dataset.turnId = 'turn-reattach-1';
  existingInFlight.dataset.rawContent = 'Part 1';
  existingInFlight.innerHTML = '<div class="chat-msg-body">Part 1<span class="chat-streaming-cursor"></span></div>';
  container2.appendChild(existingInFlight);

  const tabObj = {
    id: 'tab-reattach',
    chatMessagesEl: container2,
    activeTurnId: 'turn-reattach-1',
    activeTurnMsgEl: null,
    activeTurnBuffer: '',
    lastStreamSeq: 1,
    session: { id: 'claude-code:local:reattach-1', agent: 'claude-code', state: 1, engine_type: 'headless' }
  };

  handleChatStreamEvent(tabObj, {
    turn_id: 'turn-reattach-1',
    seq: 2,
    type: 'text_delta',
    text: ' Part 2'
  });

  assert.equal(tabObj.activeTurnMsgEl, existingInFlight);
  assert.equal(tabObj.activeTurnBuffer, 'Part 1 Part 2', 're-attaching in handleChatStreamEvent must preserve Part 1');

  chat.resetActiveTurnState(tabObj);
  assert.equal(existingInFlight.classList.contains('in-flight'), false, 'resetActiveTurnState must remove .in-flight class');
  assert.equal(existingInFlight.querySelector('.chat-streaming-cursor'), null);
});

function createMockSessionStorage() {
  const store = new Map();
  return {
    get length() {
      return store.size;
    },
    key(idx) {
      return Array.from(store.keys())[idx] ?? null;
    },
    getItem(k) {
      return store.has(k) ? store.get(k) : null;
    },
    setItem(k, v) {
      store.set(String(k), String(v));
    },
    removeItem(k) {
      store.delete(String(k));
    }
  };
}

test('transcript-cache manages memory LRU (20), sessionStorage LRU (12), 256KB limit, and throwing storage', () => {
  const prevStorage = globalThis.sessionStorage;
  const mockStorage = createMockSessionStorage();
  globalThis.sessionStorage = mockStorage;
  clearAllCachedTranscriptTails();

  try {
    // 1. Storage LRU caps at 12 entries and memory LRU caps at 20 entries
    for (let i = 0; i < 22; i++) {
      transcriptCache.setCachedTranscriptTail(`sess-${i}`, {
        total: 1,
        startIndex: 0,
        messages: [{ role: 'user', content: `hi ${i}` }],
        savedAt: 1000 + i
      });
    }
    const indexRaw = mockStorage.getItem(transcriptCache.STORAGE_INDEX_KEY);
    const index = JSON.parse(indexRaw);
    assert.equal(index.length, 12, 'sessionStorage LRU must retain at most 12 entries');
    assert.equal(index[0], 'sess-10');
    assert.equal(index[11], 'sess-21');
    assert.equal(mockStorage.getItem(transcriptCache.STORAGE_KEY_PREFIX + 'sess-0'), null);

    // sess-0 and sess-1 were evicted from memory (>20) and storage (>12); sess-20 is in memory
    assert.equal(transcriptCache.getCachedTranscriptTail('sess-0'), null);
    assert.equal(transcriptCache.getCachedTranscriptTail('sess-1'), null);
    assert.ok(transcriptCache.getCachedTranscriptTail('sess-20'));

    // 2. Oversized entry (>256 KB) skips sessionStorage persistence and removes stale stored entry
    transcriptCache.setCachedTranscriptTail('sess-big', {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'assistant', content: 'small' }]
    });
    assert.ok(mockStorage.getItem(transcriptCache.STORAGE_KEY_PREFIX + 'sess-big'));

    transcriptCache.setCachedTranscriptTail('sess-big', {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'assistant', content: 'X'.repeat(260 * 1024) }]
    });
    assert.equal(mockStorage.getItem(transcriptCache.STORAGE_KEY_PREFIX + 'sess-big'), null, 'oversized entry must not remain in sessionStorage');
    assert.ok(transcriptCache.getCachedTranscriptTail('sess-big'), 'oversized entry remains available in memory cache');

    // 3. Throwing sessionStorage never breaks cache calls
    globalThis.sessionStorage = {
      getItem() { throw new Error('SecurityError'); },
      setItem() { throw new Error('QuotaExceededError'); },
      removeItem() { throw new Error('SecurityError'); }
    };
    transcriptCache.setCachedTranscriptTail('sess-safe', {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'user', content: 'safe' }]
    });
    assert.equal(transcriptCache.getCachedTranscriptTail('sess-safe').messages[0].content, 'safe');
    clearCachedTranscriptTail('sess-safe');
    assert.equal(transcriptCache.getCachedTranscriptTail('sess-safe'), null);
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
  }
});

test('loadChatTranscript shows loading indicator before fetch and clears on render, empty, non-OK, and error', async () => {
  const prevFetch = globalThis.fetch;
  clearAllCachedTranscriptTails();

  try {
    // 1. Shows loading indicator on initial empty container and clears right before first batch renders
    const container1 = new MockElement('div');
    container1.className = 'chat-messages-container';
    const tab1 = {
      id: 'tab-loader-1',
      session: { id: 'claude-code:local:loader-1', agent: 'claude-code' },
      chatMessagesEl: container1,
      ephemeralCards: []
    };

    let releaseFetch1;
    const requestedUrls1 = [];
    globalThis.fetch = async (url) => {
      const u = String(url);
      requestedUrls1.push(u);
      if (!u.includes('/v1/sessions/transcript')) {
        return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
      }
      await new Promise((r) => { releaseFetch1 = r; });
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson' }),
        text: async () => [
          JSON.stringify({ type: 'meta', total: 2, window_start: 0, window_end: 2, has_more: false }),
          JSON.stringify({ type: 'msg', index: 1, message: { role: 'assistant', content: 'Loaded reply' } }),
          JSON.stringify({ type: 'msg', index: 0, message: { role: 'user', content: 'Loaded prompt' } })
        ].join('\n')
      };
    };

    const p1 = loadChatTranscript(tab1);
    assert.equal(container1.classList.contains('is-loading'), true, 'container must have is-loading while initial fetch is pending');
    const loaderEl = container1.querySelector('.chat-history-loading');
    assert.ok(loaderEl, 'must insert .chat-history-loading before fetch resolves');
    assert.ok(loaderEl.textContent.includes('Loading session history...'));

    releaseFetch1();
    await p1;

    assert.ok(
      requestedUrls1[0].includes('tail=25') && requestedUrls1[0].includes('include_subagents=false'),
      `expected tail and include_subagents=false in transcript URL, got ${requestedUrls1[0]}`
    );
    assert.ok(
      requestedUrls1.some((u) => u.includes('/v1/sessions/subagents')),
      'must decouple subagent fetch via /v1/sessions/subagents after rendering'
    );
    assert.equal(container1.classList.contains('is-loading'), false, 'is-loading must clear after render');
    assert.equal(container1.querySelector('.chat-history-loading'), null, 'loading indicator must be removed after render');
    assert.equal(container1.querySelectorAll('.chat-msg').length, 2);

    // 2. Non-initial load (container already has rendered content) does NOT show loading indicator
    let sawLoadingOnRefresh = false;
    globalThis.fetch = async () => {
      sawLoadingOnRefresh = container1.classList.contains('is-loading') || Boolean(container1.querySelector('.chat-history-loading'));
      return { ok: true, status: 200, json: async () => ({ messages: [{ role: 'user', content: 'Loaded prompt' }, { role: 'assistant', content: 'Loaded reply' }] }) };
    };
    await loadChatTranscript(tab1);
    assert.equal(sawLoadingOnRefresh, false, 'subsequent reload must not display loading spinner');

    // 3. total === 0 clears only loading state without wiping inFlightPrompt or interactive card
    const container2 = new MockElement('div');
    container2.className = 'chat-messages-container';
    const tab2 = {
      id: 'tab-loader-2',
      session: { id: 'claude-code:local:loader-2', agent: 'claude-code', state: 2, blocked: { type: 'question', request_id: 'q1', questions: [{ question: 'Proceed?', options: [{ label: 'Yes' }] }] } },
      chatMessagesEl: container2,
      ephemeralCards: []
    };
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ 'content-type': 'application/x-ndjson' }),
      text: async () => JSON.stringify({ type: 'meta', total: 0, window_start: 0, window_end: 0, has_more: false }) + '\n'
    });
    await loadChatTranscript(tab2);
    assert.equal(container2.classList.contains('is-loading'), false);
    assert.equal(container2.querySelector('.chat-history-loading'), null);
    assert.ok(container2.querySelector('.chat-interactive-card:not(.answered)'), 'interactive card must not be wiped on total === 0');

    // Also test inFlightPrompt added mid-fetch is preserved when total === 0
    const container3 = new MockElement('div');
    container3.className = 'chat-messages-container';
    const tab3 = {
      id: 'tab-loader-3',
      session: { id: 'claude-code:local:loader-3', agent: 'claude-code', state: 1 },
      chatMessagesEl: container3,
      ephemeralCards: []
    };
    let releaseEmpty;
    globalThis.fetch = async () => {
      await new Promise((r) => { releaseEmpty = r; });
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson' }),
        text: async () => JSON.stringify({ type: 'meta', total: 0 }) + '\n'
      };
    };
    const pEmpty = loadChatTranscript(tab3);
    assert.ok(container3.querySelector('.chat-history-loading'));
    const promptEl = new MockElement('div');
    promptEl.className = 'chat-msg user-msg';
    promptEl.dataset.inFlight = 'true';
    container3.appendChild(promptEl);
    tab3.inFlightPrompt = { text: 'Wait', el: promptEl, timestamp: Date.now() };
    releaseEmpty();
    await pEmpty;
    assert.equal(container3.querySelector('.chat-history-loading'), null);
    assert.equal(container3.classList.contains('is-loading'), false);
    assert.equal(promptEl.isConnected, true, 'inFlightPrompt bubble must survive total === 0 cleanup');

    // 4. Non-OK response, network error, and parse error never leave spinner stuck
    for (const mode of ['http500', 'networkErr', 'parseErr']) {
      const errContainer = new MockElement('div');
      errContainer.className = 'chat-messages-container';
      const errTab = {
        id: `tab-${mode}`,
        session: { id: `claude-code:local:${mode}`, agent: 'claude-code' },
        chatMessagesEl: errContainer,
        ephemeralCards: []
      };
      globalThis.fetch = async () => {
        if (mode === 'http500') return { ok: false, status: 500 };
        if (mode === 'networkErr') throw new Error('ECONNREFUSED');
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/json' }),
          json: async () => { throw new SyntaxError('Unexpected token'); }
        };
      };
      await loadChatTranscript(errTab);
      assert.equal(errContainer.classList.contains('is-loading'), false, `${mode} must clear is-loading`);
      assert.equal(errContainer.querySelector('.chat-history-loading'), null, `${mode} must clear .chat-history-loading`);
    }

    // 5. Superseded request finally block must NOT clear loading indicator when _transcriptReqId advanced
    const raceContainer = new MockElement('div');
    raceContainer.className = 'chat-messages-container';
    const raceTab = {
      id: 'tab-loader-race',
      session: { id: 'claude-code:local:loader-race', agent: 'claude-code' },
      chatMessagesEl: raceContainer,
      ephemeralCards: []
    };
    let releaseRace1;
    globalThis.fetch = async () => {
      await new Promise((r) => { releaseRace1 = r; });
      return { ok: false, status: 500 };
    };
    const pRace = loadChatTranscript(raceTab);
    assert.ok(raceContainer.querySelector('.chat-history-loading'));
    raceTab._transcriptReqId += 1;
    releaseRace1();
    await pRace;
    assert.ok(raceContainer.querySelector('.chat-history-loading'), 'stale request must not clear spinner owned by newer reqId');
    assert.equal(raceContainer.classList.contains('is-loading'), true);
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.fetch = prevFetch;
  }
});

test('SWR tail cache pre-renders immediately, reconciles with daemon fetch, respects user scroll-up, and invalidates on empty', async () => {
  const prevFetch = globalThis.fetch;
  const prevStorage = globalThis.sessionStorage;
  globalThis.sessionStorage = createMockSessionStorage();
  clearAllCachedTranscriptTails();

  try {
    const sid = 'claude-code:local:swr-sess-1';
    const tailMsgs = [];
    for (let i = 5; i < 30; i++) {
      tailMsgs.push({ role: i % 2 === 0 ? 'user' : 'assistant', content: `Msg ${i}` });
    }
    transcriptCache.setCachedTranscriptTail(sid, {
      total: 30,
      startIndex: 5,
      messages: tailMsgs,
      savedAt: Date.now()
    });

    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    container.scrollHeight = 1000;
    container.clientHeight = 300;
    const tabObj = {
      id: 'tab-swr-1',
      session: { id: sid, agent: 'claude-code' },
      chatMessagesEl: container,
      ephemeralCards: []
    };

    let releaseDaemon;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        await new Promise((r) => { releaseDaemon = r; });
        const lines = [JSON.stringify({ type: 'meta', total: 30, window_start: 5, window_end: 30, has_more: true })];
        for (let i = 29; i >= 5; i--) {
          lines.push(JSON.stringify({ type: 'msg', index: i, message: { role: i % 2 === 0 ? 'user' : 'assistant', content: `Msg ${i}` } }));
        }
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => lines.join('\n')
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    const loadPromise = loadChatTranscript(tabObj);

    // Immediately before daemon responds: SWR cache hit rendered 25 messages + banner without spinner
    assert.equal(container.querySelector('.chat-history-loading'), null, 'SWR cache hit must not show loading spinner');
    assert.equal(container.classList.contains('is-loading'), false);
    const initialDomMsgs = container.querySelectorAll('.chat-msg');
    assert.equal(initialDomMsgs.length, 25);
    assert.equal(tabObj.loadedTranscriptStartIndex, 5);
    assert.ok(container.querySelector('.chat-load-more-container').textContent.includes('5 remaining'));
    const firstMsgRef = initialDomMsgs[0];

    // Simulate user scrolling up before background daemon fetch finishes
    tabObj._chatUserScrolledUp = true;
    container.scrollTop = 180;

    releaseDaemon();
    await loadPromise;

    // DOM nodes must be reused cleanly and user's scrolled-up scrollTop must not be clobbered
    assert.equal(container.querySelectorAll('.chat-msg')[0], firstMsgRef, 'unchanged SWR DOM must be reused with zero flicker');
    assert.equal(tabObj._chatUserScrolledUp, true, 'background reconciliation must not force-scroll back to bottom after user scrolled up');
    assert.equal(container.scrollTop, 180);

    // Now test empty daemon response invalidates SWR cache and clears stale SWR DOM
    const container2 = new MockElement('div');
    container2.className = 'chat-messages-container';
    const tab2 = {
      id: 'tab-swr-2',
      session: { id: sid, agent: 'claude-code' },
      chatMessagesEl: container2,
      ephemeralCards: []
    };
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ 'content-type': 'application/x-ndjson' }),
      text: async () => JSON.stringify({ type: 'meta', total: 0, window_start: 0, window_end: 0, has_more: false }) + '\n'
    });
    await loadChatTranscript(tab2);
    assert.equal(container2.querySelectorAll('.chat-msg').length, 0, 'stale SWR messages must clear when daemon reports total === 0');
    assert.equal(container2.querySelector('.chat-load-more-container'), null);
    assert.equal(transcriptCache.getCachedTranscriptTail(sid), null, 'total === 0 must clear SWR cache entry');
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('loadOlderTranscriptMessages fetches server pages on demand, preserves history across refreshes, and recovers on error', async () => {
  const prevFetch = globalThis.fetch;
  clearAllCachedTranscriptTails();

  try {
    const sid = 'claude-code:local:paged-client-1';
    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    container.scrollHeight = 1000;
    container.clientHeight = 300;
    const tabObj = {
      id: 'tab-paged-1',
      session: { id: sid, agent: 'claude-code' },
      chatMessagesEl: container,
      ephemeralCards: []
    };

    const makeNDJSONPage = (total, start, end) => {
      const lines = [JSON.stringify({ type: 'meta', total, window_start: start, window_end: end, has_more: start > 0 })];
      for (let i = end - 1; i >= start; i--) {
        lines.push(JSON.stringify({
          type: 'msg',
          index: i,
          message: { role: i % 2 === 0 ? 'user' : 'assistant', content: `Paged ${i}` }
        }));
      }
      return lines.join('\n');
    };

    // 1. Initial load fetches tail=25 -> [35..59] of 60
    const seenUrls = [];
    globalThis.fetch = async (url) => {
      const u = String(url);
      seenUrls.push(u);
      if (u.includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSONPage(60, 35, 60)
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 35);
    assert.equal(container.querySelectorAll('.chat-msg').length, 25);
    assert.equal(tabObj.allTranscriptMessages[34], undefined, 'slots < 35 must remain sparse after tail-only load');

    // 2. Error on older-page fetch restores banner text and re-enables button
    globalThis.fetch = async () => ({ ok: false, status: 503 });
    await loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.isLoadingOlderTranscript, false);
    assert.equal(tabObj.loadedTranscriptStartIndex, 35);
    const btnAfterErr = container.querySelector('.btn-chat-load-more');
    assert.equal(btnAfterErr.disabled, false, 'button must re-enable after fetch error');
    assert.ok(btnAfterErr.textContent.includes('35 remaining'));

    // 3. Successful older-page fetch requests before=35&limit=25&include_subagents=false and prepends 10..34
    let releaseOlder;
    let olderReqUrl = '';
    globalThis.fetch = async (url) => {
      olderReqUrl = String(url);
      await new Promise((r) => { releaseOlder = r; });
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson' }),
        text: async () => makeNDJSONPage(60, 10, 35)
      };
    };

    container.scrollTop = 20;
    const olderPromise = loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.isLoadingOlderTranscript, true);
    const btnDuringLoad = container.querySelector('.btn-chat-load-more');
    assert.equal(btnDuringLoad.disabled, true);
    assert.ok(btnDuringLoad.textContent.includes('Loading older messages...'));

    // Simulate layout growth on prepend when DOM updates
    const origInsertBefore = container.insertBefore.bind(container);
    container.insertBefore = (node, ref) => {
      const res = origInsertBefore(node, ref);
      if (node && node.isFragment) {
        container.scrollHeight += 500;
      }
      return res;
    };

    releaseOlder();
    await olderPromise;

    assert.ok(olderReqUrl.includes('before=35') && olderReqUrl.includes('limit=25') && olderReqUrl.includes('include_subagents=false'), `unexpected older page URL: ${olderReqUrl}`);
    assert.equal(tabObj.isLoadingOlderTranscript, false);
    assert.equal(tabObj.loadedTranscriptStartIndex, 10);
    assert.equal(container.querySelectorAll('.chat-msg').length, 50);
    assert.equal(container.querySelectorAll('.chat-msg')[0].dataset.msgIndex, '10');
    assert.equal(container.scrollTop, 520, 'scrollTop must compensate by heightDelta (+500)');
    const btnAfterSuccess = container.querySelector('.btn-chat-load-more');
    assert.equal(btnAfterSuccess.disabled, false);
    assert.ok(btnAfterSuccess.textContent.includes('10 remaining'));

    // 4. Subsequent tail refresh with canReuseDom preserves paged-up older messages (10..34)
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSONPage(60, 35, 60)
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };
    await loadChatTranscript(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 10, 'DOM-reuse refresh must keep paged-up start index 10');
    assert.equal(tabObj.allTranscriptMessages[10].content, 'Paged 10', 'DOM-reuse refresh must preserve older messages < window_start');
    assert.equal(container.querySelectorAll('.chat-msg').length, 50);

    // 5. Tab switch while fetchOlderTranscriptPage is in flight ignores stale response
    let releaseStaleOlder;
    globalThis.fetch = async () => {
      await new Promise((r) => { releaseStaleOlder = r; });
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson' }),
        text: async () => makeNDJSONPage(60, 0, 10)
      };
    };
    const staleOlderPromise = loadOlderTranscriptMessages(tabObj);
    tabObj.session = { id: 'claude-code:local:other-sess', agent: 'claude-code' };
    releaseStaleOlder();
    await staleOlderPromise;
    assert.equal(tabObj.loadedTranscriptStartIndex, 10, 'stale older-page response after session switch must not update start index');
    assert.equal(container.querySelectorAll('.chat-msg').length, 50);
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.fetch = prevFetch;
  }
});

test('SWR cleanup preserves active turn nodes on total=0, clears swrPrerender on reuse, and evicts on 401/403/404/410', async () => {
  const prevFetch = globalThis.fetch;
  const prevStorage = globalThis.sessionStorage;
  globalThis.sessionStorage = createMockSessionStorage();
  clearAllCachedTranscriptTails();

  try {
    // 1. Reused DOM strips swrPrerender marker from SWR-hydrated messages
    const sidReuse = 'claude-code:local:swr-reuse-marker';
    transcriptCache.setCachedTranscriptTail(sidReuse, {
      total: 2,
      startIndex: 0,
      messages: [
        { role: 'user', content: 'Hello' },
        { role: 'assistant', content: 'Hi there' }
      ]
    });
    const cReuse = new MockElement('div');
    cReuse.className = 'chat-messages-container';
    const tReuse = { id: 'tab-swr-reuse', session: { id: sidReuse, agent: 'claude-code' }, chatMessagesEl: cReuse, ephemeralCards: [] };

    let releaseReuse;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        await new Promise((r) => { releaseReuse = r; });
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => [
            JSON.stringify({ type: 'meta', total: 2, window_start: 0, window_end: 2, has_more: false }),
            JSON.stringify({ type: 'msg', index: 1, message: { role: 'assistant', content: 'Hi there' } }),
            JSON.stringify({ type: 'msg', index: 0, message: { role: 'user', content: 'Hello' } })
          ].join('\n')
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };
    const pReuse = loadChatTranscript(tReuse);
    const swrNodesBefore = cReuse.querySelectorAll('.chat-msg');
    assert.equal(swrNodesBefore.length, 2);
    assert.equal(swrNodesBefore[0].dataset.swrPrerender, 'true');
    assert.equal(swrNodesBefore[1].dataset.swrPrerender, 'true');
    releaseReuse();
    await pReuse;
    for (const node of cReuse.querySelectorAll('.chat-msg')) {
      assert.equal(node.dataset.swrPrerender, undefined, 'reused DOM nodes must clear swrPrerender marker');
    }

    // 2. total === 0 removes SWR nodes + banner even when inFlightPrompt and .chat-instream-activity exist
    const sidZero = 'claude-code:local:swr-zero-live';
    transcriptCache.setCachedTranscriptTail(sidZero, {
      total: 30,
      startIndex: 28,
      messages: [
        { role: 'user', content: 'Stale prompt' },
        { role: 'assistant', content: 'Stale reply' }
      ]
    });
    const cZero = new MockElement('div');
    cZero.className = 'chat-messages-container';
    const tZero = { id: 'tab-swr-zero', session: { id: sidZero, agent: 'claude-code', state: 1 }, chatMessagesEl: cZero, ephemeralCards: [] };

    let releaseZero;
    globalThis.fetch = async () => {
      await new Promise((r) => { releaseZero = r; });
      return {
        ok: true,
        status: 200,
        headers: new Headers({ 'content-type': 'application/x-ndjson' }),
        text: async () => JSON.stringify({ type: 'meta', total: 0, window_start: 0, window_end: 0, has_more: false }) + '\n'
      };
    };
    const pZero = loadChatTranscript(tZero);
    assert.equal(cZero.querySelectorAll('.chat-msg').length, 2);
    assert.ok(cZero.querySelector('.chat-load-more-container'));

    const livePromptEl = new MockElement('div');
    livePromptEl.className = 'chat-msg user-msg';
    livePromptEl.dataset.inFlight = 'true';
    cZero.appendChild(livePromptEl);
    tZero.inFlightPrompt = { text: 'Fresh prompt', el: livePromptEl, timestamp: Date.now() };

    const activityEl = new MockElement('div');
    activityEl.className = 'chat-instream-activity';
    cZero.appendChild(activityEl);
    tZero.activeInStreamActivityEl = activityEl;

    releaseZero();
    await pZero;
    const remainingMsgs = cZero.querySelectorAll('.chat-msg');
    assert.equal(remainingMsgs.length, 1, 'stale SWR messages must be removed while keeping inFlightPrompt');
    assert.equal(remainingMsgs[0], livePromptEl);
    assert.equal(cZero.querySelector('.chat-load-more-container'), null);
    assert.equal(activityEl.isConnected, true, '.chat-instream-activity must survive SWR cleanup');
    assert.equal(transcriptCache.getCachedTranscriptTail(sidZero), null);

    // 3. 404/410 clears target session SWR cache and DOM without touching other sessions; 401/403 clears all caches and SWR DOM
    const otherSid = 'claude-code:local:swr-other-intact';
    transcriptCache.setCachedTranscriptTail(otherSid, {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'user', content: 'Keep me' }]
    });

    const sid404 = 'claude-code:local:swr-404';
    transcriptCache.setCachedTranscriptTail(sid404, {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'user', content: 'Deleted session' }]
    });
    const c404 = new MockElement('div');
    c404.className = 'chat-messages-container';
    const t404 = { id: 'tab-404', session: { id: sid404, agent: 'claude-code' }, chatMessagesEl: c404, ephemeralCards: [] };
    globalThis.fetch = async () => ({ ok: false, status: 404 });
    await loadChatTranscript(t404);
    assert.equal(c404.querySelectorAll('.chat-msg').length, 0, '404 must clear stale SWR DOM');
    assert.equal(transcriptCache.getCachedTranscriptTail(sid404), null, '404 must evict session cache');
    assert.ok(transcriptCache.getCachedTranscriptTail(otherSid), '404 must not evict unrelated session cache');

    const sid401 = 'claude-code:local:swr-401';
    transcriptCache.setCachedTranscriptTail(sid401, {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'user', content: 'Unauthorized session' }]
    });
    const c401 = new MockElement('div');
    c401.className = 'chat-messages-container';
    const t401 = { id: 'tab-401', session: { id: sid401, agent: 'claude-code' }, chatMessagesEl: c401, ephemeralCards: [] };
    globalThis.fetch = async () => ({ ok: false, status: 401 });
    await loadChatTranscript(t401);
    assert.equal(c401.querySelectorAll('.chat-msg').length, 0, '401 must clear stale SWR DOM');
    assert.equal(transcriptCache.getCachedTranscriptTail(sid401), null, '401 must evict target session cache');
    assert.equal(transcriptCache.getCachedTranscriptTail(otherSid), null, '401 must clear all cached transcript tails');
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('unverified SWR nodes surviving an initial 500/network failure are cleared on subsequent 404 or total=0 reload', async () => {
  const prevFetch = globalThis.fetch;
  const prevStorage = globalThis.sessionStorage;
  globalThis.sessionStorage = createMockSessionStorage();
  clearAllCachedTranscriptTails();

  try {
    // 1. Initial SWR pre-render + 500 error -> subsequent 404 clears all data-swr-prerender nodes and banner
    const sid500 = 'claude-code:local:swr-500-then-404';
    transcriptCache.setCachedTranscriptTail(sid500, {
      total: 30,
      startIndex: 28,
      messages: [
        { role: 'user', content: 'Cached prompt' },
        { role: 'assistant', content: 'Cached reply' }
      ]
    });
    const c500 = new MockElement('div');
    c500.className = 'chat-messages-container';
    const t500 = { id: 'tab-500-404', session: { id: sid500, agent: 'claude-code' }, chatMessagesEl: c500, ephemeralCards: [] };

    globalThis.fetch = async () => ({ ok: false, status: 500 });
    await loadChatTranscript(t500);
    assert.equal(c500.querySelectorAll('.chat-msg').length, 2, '500 must keep SWR DOM intact');
    assert.ok(c500.querySelector('.chat-load-more-container'));

    globalThis.fetch = async () => ({ ok: false, status: 404 });
    await loadChatTranscript(t500);
    assert.equal(c500.querySelectorAll('.chat-msg').length, 0, '404 after 500 must remove stale SWR nodes');
    assert.equal(c500.querySelector('.chat-load-more-container'), null, '404 after 500 must remove stale load-more banner');
    assert.deepEqual(t500.allTranscriptMessages, []);
    assert.equal(t500.loadedTranscriptStartIndex, 0);
    assert.equal(transcriptCache.getCachedTranscriptTail(sid500), null);

    // 2. Initial SWR pre-render + network error -> subsequent 200 total=0 removes stale SWR nodes while keeping inFlightPrompt
    const sidNet = 'claude-code:local:swr-net-then-zero';
    transcriptCache.setCachedTranscriptTail(sidNet, {
      total: 30,
      startIndex: 28,
      messages: [
        { role: 'user', content: 'Old cached prompt' },
        { role: 'assistant', content: 'Old cached reply' }
      ]
    });
    const cNet = new MockElement('div');
    cNet.className = 'chat-messages-container';
    const tNet = { id: 'tab-net-zero', session: { id: sidNet, agent: 'claude-code', state: 1 }, chatMessagesEl: cNet, ephemeralCards: [] };

    globalThis.fetch = async () => { throw new Error('network down'); };
    await loadChatTranscript(tNet);
    assert.equal(cNet.querySelectorAll('.chat-msg').length, 2, 'network error must keep SWR DOM intact');
    assert.ok(cNet.querySelector('.chat-load-more-container'));

    const livePrompt = new MockElement('div');
    livePrompt.className = 'chat-msg user-msg';
    livePrompt.dataset.inFlight = 'true';
    cNet.appendChild(livePrompt);
    tNet.inFlightPrompt = { text: 'New prompt', el: livePrompt, timestamp: Date.now() };

    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ 'content-type': 'application/x-ndjson' }),
      text: async () => JSON.stringify({ type: 'meta', total: 0, window_start: 0, window_end: 0, has_more: false }) + '\n'
    });
    await loadChatTranscript(tNet);
    const msgsLeft = cNet.querySelectorAll('.chat-msg');
    assert.equal(msgsLeft.length, 1, 'total=0 after network error must remove stale SWR nodes and keep inFlightPrompt');
    assert.equal(msgsLeft[0], livePrompt);
    assert.equal(cNet.querySelector('.chat-load-more-container'), null);
    assert.equal(transcriptCache.getCachedTranscriptTail(sidNet), null);
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('fetchOlderTranscriptPage requires window_start on NDJSON and protects isLoadingOlderTranscript across concurrent refreshes', async () => {
  const prevFetch = globalThis.fetch;
  clearAllCachedTranscriptTails();

  try {
    const sid = 'claude-code:local:older-guards-1';
    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    container.scrollHeight = 1000;
    container.clientHeight = 300;
    const tabObj = {
      id: 'tab-older-guards',
      session: { id: sid, agent: 'claude-code' },
      chatMessagesEl: container,
      ephemeralCards: []
    };

    const makeNDJSON = (total, start, end, includeWindow = true) => {
      const meta = { type: 'meta', total };
      if (includeWindow) {
        meta.window_start = start;
        meta.window_end = end;
        meta.has_more = start > 0;
      }
      const lines = [JSON.stringify(meta)];
      for (let i = end - 1; i >= start; i--) {
        lines.push(JSON.stringify({ type: 'msg', index: i, message: { role: i % 2 === 0 ? 'user' : 'assistant', content: `Msg ${i}` } }));
      }
      return lines.join('\n');
    };

    // Initial tail load [35..59]
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSON(60, 35, 60, true)
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };
    await loadChatTranscript(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 35);

    // 1. NDJSON missing window_start (un-upgraded daemon streaming full tail) aborts cleanly without overwriting slots < 35
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ 'content-type': 'application/x-ndjson' }),
      text: async () => makeNDJSON(60, 0, 60, false)
    });
    await loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 35, 'missing window_start must not alter start index');
    assert.equal(tabObj.allTranscriptMessages[0], undefined, 'missing window_start must not write older slots');
    assert.equal(container.querySelectorAll('.chat-msg').length, 25);
    assert.equal(tabObj.isLoadingOlderTranscript, false);
    assert.equal(container.querySelector('.btn-chat-load-more').disabled, false);

    // 2. Concurrent background loadChatTranscript (reusedDom) while fetchOlderTranscriptPage is pending preserves single-flight lock
    let releaseOlder1;
    let olderFetchCount = 0;
    globalThis.fetch = async (url) => {
      const u = String(url);
      if (u.includes('before=35')) {
        olderFetchCount++;
        await new Promise((r) => { releaseOlder1 = r; });
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSON(60, 10, 35, true)
        };
      }
      if (u.includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSON(60, 35, 60, true)
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    const pOlder1 = loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.isLoadingOlderTranscript, true);

    await loadChatTranscript(tabObj);
    assert.equal(tabObj.isLoadingOlderTranscript, true, 'background DOM-reuse refresh must not clear in-flight older page lock');

    // Duplicate click while first request is still pending must be ignored
    loadOlderTranscriptMessages(tabObj);
    assert.equal(olderFetchCount, 1);

    releaseOlder1();
    await pOlder1;
    assert.equal(tabObj.isLoadingOlderTranscript, false);
    assert.equal(tabObj.loadedTranscriptStartIndex, 10);
    assert.equal(container.querySelectorAll('.chat-msg').length, 50);

    // 3. Full DOM replacement invalidates older request #1 so its stale failure cannot clear newer request #2's lock
    let releaseStaleOlder1;
    let releaseFreshOlder2;
    globalThis.fetch = async (url) => {
      const u = String(url);
      if (u.includes('before=10')) {
        await new Promise((r) => { releaseStaleOlder1 = r; });
        return { ok: false, status: 500 };
      }
      if (u.includes('before=36')) {
        await new Promise((r) => { releaseFreshOlder2 = r; });
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSON(61, 11, 36, true)
        };
      }
      if (u.includes('/v1/sessions/transcript')) {
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => makeNDJSON(61, 36, 61, true)
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    const pStale1 = loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.isLoadingOlderTranscript, true);

    // Background transcript grows to 61 -> full DOM replacement clears old lock and advances token
    await loadChatTranscript(tabObj);
    assert.equal(tabObj.loadedTranscriptStartIndex, 36);
    assert.equal(tabObj.isLoadingOlderTranscript, false);

    // Start newer older-page request #2 (before=36)
    const pFresh2 = loadOlderTranscriptMessages(tabObj);
    assert.equal(tabObj.isLoadingOlderTranscript, true);

    // Stale older-page request #1 now settles with error -> must NOT clear request #2's lock
    releaseStaleOlder1();
    await pStale1;
    assert.equal(tabObj.isLoadingOlderTranscript, true, 'stale older-page finally must not clear newer olderReqId lock');
    assert.equal(container.querySelector('.btn-chat-load-more').disabled, true);

    releaseFreshOlder2();
    await pFresh2;
    assert.equal(tabObj.isLoadingOlderTranscript, false);
    assert.equal(tabObj.loadedTranscriptStartIndex, 11);
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.fetch = prevFetch;
  }
});

test('renderInteractiveBlockCard deduplicates question title and formats Markdown prompts', () => {
  const makeTab = (id) => ({
    id,
    chatMessagesEl: Object.assign(new MockElement('div'), { className: 'chat-messages-container' }),
    session: { id: `claude-code:local:${id}`, agent: 'claude-code', state: 2 }
  });

  // 1a. Single-question array where blocked.question mirrors questions[0].question
  const tabSingleArr = makeTab('tab-q-dedup-single-arr');
  renderInteractiveBlockCard(tabSingleArr, {
    kind: 'question',
    question: 'Which database engine should we use?',
    questions: [{
      header: 'Storage',
      question: 'Which database engine should we use?',
      options: ['SQLite', 'Postgres']
    }]
  });
  const card1a = tabSingleArr.chatMessagesEl.querySelector('.chat-interactive-card');
  assert.equal(card1a.querySelector('.interactive-card-badge').textContent, '❓ Question');
  assert.equal(card1a.querySelector('.interactive-card-title').textContent, 'Input Required');
  const prompts1a = card1a.querySelectorAll('.interactive-question-prompt');
  assert.equal(prompts1a.length, 1);
  assert.ok(prompts1a[0].textContent.includes('Which database engine should we use?'));
  assert.equal(card1a.querySelector('.interactive-card-title').textContent.includes('Which database engine'), false);

  // 1b. Legacy fallback where questions array is omitted and only blocked.question is set
  const tabSingleFallback = makeTab('tab-q-dedup-single-fallback');
  renderInteractiveBlockCard(tabSingleFallback, {
    kind: 'question',
    question: 'Deploy to staging now?',
    options: ['Yes', 'No']
  });
  const card1b = tabSingleFallback.chatMessagesEl.querySelector('.chat-interactive-card');
  assert.equal(card1b.querySelector('.interactive-card-badge').textContent, '❓ Question');
  assert.equal(card1b.querySelector('.interactive-card-title').textContent, 'Input Required');
  const prompts1b = card1b.querySelectorAll('.interactive-question-prompt');
  assert.equal(prompts1b.length, 1);
  assert.ok(prompts1b[0].textContent.includes('Deploy to staging now?'));

  // 2. Multi-question card where blocked.question matches questions[0].question
  const tabMultiMirror = makeTab('tab-q-dedup-multi-mirror');
  renderInteractiveBlockCard(tabMultiMirror, {
    kind: 'question',
    question: 'Pick a primary region?',
    questions: [
      { header: 'Region', question: 'Pick a primary region?', options: ['us-east', 'eu-west'] },
      { header: 'Retention', question: 'Log retention window?', options: ['7d', '30d'] }
    ]
  });
  const card2 = tabMultiMirror.chatMessagesEl.querySelector('.chat-interactive-card');
  assert.equal(card2.querySelector('.interactive-card-badge').textContent, '❓ Questions');
  assert.equal(card2.querySelector('.interactive-card-title').textContent, '2 Questions');
  const prompts2 = card2.querySelectorAll('.interactive-question-prompt');
  assert.equal(prompts2.length, 2);
  assert.ok(prompts2[0].textContent.includes('Pick a primary region?'));
  assert.ok(prompts2[1].textContent.includes('Log retention window?'));
  assert.equal(card2.querySelector('.interactive-card-title').textContent.includes('Pick a primary region'), false);

  // 3. Distinct blocked.question summary title preserved in .interactive-card-title
  const tabDistinctTitle = makeTab('tab-q-distinct-title');
  renderInteractiveBlockCard(tabDistinctTitle, {
    kind: 'question',
    question: 'Release Configuration',
    questions: [
      { question: 'Choose release channel', options: ['Canary', 'Stable'] },
      { question: 'Notify Slack channel?', options: ['Yes', 'No'] }
    ]
  });
  const card3 = tabDistinctTitle.chatMessagesEl.querySelector('.chat-interactive-card');
  assert.equal(card3.querySelector('.interactive-card-badge').textContent, '❓ Questions');
  assert.equal(card3.querySelector('.interactive-card-title').textContent, 'Release Configuration');
  assert.equal(card3.querySelectorAll('.interactive-question-prompt').length, 2);

  // 4. Multi-line / Markdown prompt renders via renderMarkdown and handles marked fallback safely
  const prevMarked = globalThis.window.marked;
  const origParse = prevMarked.parse;
  try {
    prevMarked.parse = (md) => {
      assert.ok(md.includes('**Target**'));
      assert.ok(md.includes('\n- `api`'));
      return '<p>Select <strong>Target</strong>:<br></p><ul><li><code>api</code></li><li><a href="https://example.com">docs</a></li></ul>';
    };
    const tabMd = makeTab('tab-q-markdown');
    renderInteractiveBlockCard(tabMd, {
      kind: 'question',
      question: 'Select **Target**:\n- `api`\n- [docs](https://example.com)',
      questions: [{
        question: 'Select **Target**:\n- `api`\n- [docs](https://example.com)',
        options: ['api', 'web']
      }]
    });
    const promptMd = tabMd.chatMessagesEl.querySelector('.interactive-question-prompt');
    assert.ok(promptMd.innerHTML.includes('<strong>Target</strong>'));
    assert.ok(promptMd.innerHTML.includes('<br>'));
    assert.ok(promptMd.innerHTML.includes('<ul><li><code>api</code></li>'));
    assert.ok(promptMd.innerHTML.includes('target="_blank"'));
    assert.equal(tabMd.chatMessagesEl.querySelector('.interactive-card-title').textContent, 'Input Required');

    // Fallback when window.marked is unavailable escapes HTML inside <pre>
    globalThis.window.marked = null;
    const tabNoMarked = makeTab('tab-q-no-marked');
    renderInteractiveBlockCard(tabNoMarked, {
      kind: 'question',
      question: 'Line 1\nLine 2 <script>alert(1)</script>',
      options: ['OK']
    });
    const promptNoMarked = tabNoMarked.chatMessagesEl.querySelector('.interactive-question-prompt');
    assert.equal(promptNoMarked.innerHTML, '<pre>Line 1\nLine 2 &lt;script&gt;alert(1)&lt;/script&gt;</pre>');
  } finally {
    prevMarked.parse = origParse;
    globalThis.window.marked = prevMarked;
  }
});

test('sanitizeRenderedMarkdownHtml and ensureExternalLinksTargetBlank strip mXSS/form tags, preserve disabled checkboxes only, and enforce external rel/target', () => {
  // 1. <noscript> mXSS and rawtext/template/form-control tags are stripped
  const mxssPayloads = [
    '<noscript><p title="</noscript><img src=x onerror=alert(1)>"></noscript>',
    '<template><script>alert(1)</script></template>',
    '<plaintext>raw<noembed>x</noembed><noframes>y</noframes><xmp>z</xmp>',
    '<textarea>x</textarea><select><option>a</option></select><button>Go</button><fieldset><optgroup label="g"></optgroup></fieldset>'
  ];
  for (const payload of mxssPayloads) {
    const clean = sanitizeRenderedMarkdownHtml(payload);
    for (const tag of ['<noscript', '<template', '<plaintext', '<noembed', '<noframes', '<xmp', '<textarea', '<select', '<option', '<button', '<fieldset', '<optgroup', '<script', 'onerror']) {
      assert.equal(clean.toLowerCase().includes(tag), false, `Must strip ${tag} from: ${clean}`);
    }
  }

  // 2. Active <input> controls are stripped; disabled GFM task-list checkbox strips name/value/id/class
  const activeInput = '<input type="checkbox" checked value="Hijack" name="q_0"><input type="text" value="spoof">';
  assert.equal(sanitizeRenderedMarkdownHtml(activeInput), '');

  const gfmTask = '<ul><li><input type="checkbox" disabled checked name="q_0" value="Hijack" id="bad" class="cb"> Task item</li></ul>';
  const cleanedTask = sanitizeRenderedMarkdownHtml(gfmTask);
  assert.ok(cleanedTask.includes('<input'), 'Disabled GFM task-list checkbox must be preserved');
  assert.ok(cleanedTask.includes('disabled'), 'Disabled attribute must remain');
  assert.equal(/\b(name|value|id|class)\s*=/.test(cleanedTask), false, `Must strip name/value/id/class from preserved checkbox: ${cleanedTask}`);

  // 2b. Adjacent and slash-delimited attributes never merge or leak name/value, and "disabled" inside title does not bypass stripping
  for (const compactCheckbox of [
    '<input type="checkbox" disabled name="q_0"value="Hijack">',
    '<input type="checkbox" disabled/name="q_0"/value="Hijack">'
  ]) {
    const cleanedCompact = sanitizeRenderedMarkdownHtml(compactCheckbox);
    assert.equal(cleanedCompact, '<input type="checkbox" disabled>');
  }
  assert.equal(sanitizeRenderedMarkdownHtml('<input type="checkbox" title="foo disabled">'), '');

  // 3. External links with unquoted rel/target/href get target="_blank" and rel="noopener noreferrer", while preserving quoted attribute text
  const unquotedRel = ensureExternalLinksTargetBlank('<a href="https://evil.example" rel=opener>link</a>');
  assert.ok(unquotedRel.includes('target="_blank"'), `Expected target="_blank", got: ${unquotedRel}`);
  assert.ok(unquotedRel.includes('rel="noopener noreferrer"'), `Expected rel="noopener noreferrer", got: ${unquotedRel}`);
  assert.equal(unquotedRel.includes('rel=opener'), false, `Must replace unquoted rel=opener: ${unquotedRel}`);

  const unquotedAll = ensureExternalLinksTargetBlank('<a href=https://evil.example target=_self rel=opener>link</a>');
  assert.ok(unquotedAll.includes('target="_blank"'));
  assert.ok(unquotedAll.includes('rel="noopener noreferrer"'));
  assert.equal(unquotedAll.includes('_self'), false);

  const slashDelimited = ensureExternalLinksTargetBlank('<a href="https://evil.example"/rel=opener/target=_self>link</a>');
  assert.ok(slashDelimited.includes('target="_blank"'));
  assert.ok(slashDelimited.includes('rel="noopener noreferrer"'));
  assert.equal(slashDelimited.includes('rel=opener'), false);
  assert.equal(slashDelimited.includes('_self'), false);

  const quotedTargetTitle = ensureExternalLinksTargetBlank('<a href="https://example.com" title="our target market" data-rel="keep rel">docs</a>');
  assert.ok(quotedTargetTitle.includes('title="our target market"'), `Must preserve title intact: ${quotedTargetTitle}`);
  assert.ok(quotedTargetTitle.includes('data-rel="keep rel"'), `Must preserve data-rel intact: ${quotedTargetTitle}`);
  assert.ok(quotedTargetTitle.includes('target="_blank"'));
  assert.ok(quotedTargetTitle.includes('rel="noopener noreferrer"'));

  // renderMarkdown skips regex ensureExternalLinksTargetBlank when DOM <template> sanitizer is available
  const prevMarked = globalThis.window.marked;
  const origParse = prevMarked.parse;
  const origCreateEl = globalThis.document.createElement;
  try {
    prevMarked.parse = () => '<a href="https://example.com" title="our target market">docs</a>';
    let domPassedRawHtml = '';
    globalThis.document.createElement = (tag) => {
      if (tag === 'template') {
        const fakeTpl = {
          _html: '',
          content: { querySelectorAll: () => [] },
          get innerHTML() { return this._html; },
          set innerHTML(v) { this._html = v; domPassedRawHtml = v; }
        };
        return fakeTpl;
      }
      return origCreateEl(tag);
    };
    const mdOut = renderMarkdown('[docs](https://example.com)');
    assert.equal(domPassedRawHtml, '<a href="https://example.com" title="our target market">docs</a>');
    assert.equal(mdOut, '<a href="https://example.com" title="our target market">docs</a>');
  } finally {
    prevMarked.parse = origParse;
    globalThis.document.createElement = origCreateEl;
  }

  // 4. DOM <template> branch strips noscript/form tags, strips active inputs, scrubs preserved disabled checkbox attrs, and enforces external <a> target/rel
  const origCreateElement = globalThis.document.createElement;
  try {
    let checkedDangerousSelector = '';
    const activeInputNode = { tagName: 'INPUT', removed: false, attributes: [{ name: 'type', value: 'checkbox' }], getAttribute: (n) => n === 'type' ? 'checkbox' : null, hasAttribute: () => false, remove() { this.removed = true; } };
    const disabledCheckboxNode = {
      tagName: 'INPUT',
      attributes: [
        { name: 'type', value: 'checkbox' },
        { name: 'disabled', value: '' },
        { name: 'name', value: 'q_0' },
        { name: 'value', value: 'Hijack' },
        { name: 'id', value: 'bad-id' },
        { name: 'class', value: 'bad-cls' }
      ],
      removedAttrs: [],
      getAttribute: (n) => n === 'type' ? 'checkbox' : (n === 'disabled' ? '' : null),
      hasAttribute: (n) => n === 'disabled',
      removeAttribute(n) { this.removedAttrs.push(n); },
      setAttribute() {},
      remove() { throw new Error('Disabled checkbox must not be removed'); }
    };
    const externalAnchorNode = {
      tagName: 'A',
      attributes: [{ name: 'href', value: 'https://evil.example' }, { name: 'rel', value: 'opener' }],
      setAttrs: {},
      getAttribute: (n) => n === 'href' ? 'https://evil.example' : null,
      hasAttribute: () => false,
      setAttribute(n, v) { this.setAttrs[n] = v; },
      removeAttribute() {}
    };
    const removedDangerous = [];

    globalThis.document.createElement = (tag) => {
      if (tag === 'template') {
        return {
          content: {
            querySelectorAll(sel) {
              if (sel.includes('script')) {
                checkedDangerousSelector = sel;
                return [
                  { tagName: 'NOSCRIPT', remove() { removedDangerous.push('noscript'); } },
                  { tagName: 'TEXTAREA', remove() { removedDangerous.push('textarea'); } }
                ];
              }
              return [activeInputNode, disabledCheckboxNode, externalAnchorNode];
            }
          },
          get innerHTML() { return '<p>dom-hardened</p>'; },
          set innerHTML(_) {}
        };
      }
      return origCreateElement(tag);
    };

    const domResult = sanitizeRenderedMarkdownHtml('<div>test</div>');
    assert.equal(domResult, '<p>dom-hardened</p>');
    for (const tag of ['noscript', 'template', 'plaintext', 'noembed', 'noframes', 'xmp', 'textarea', 'select', 'button', 'option', 'optgroup', 'fieldset']) {
      assert.ok(checkedDangerousSelector.includes(tag), `DOM dangerousTags selector must include ${tag}`);
    }
    assert.deepEqual(removedDangerous, ['noscript', 'textarea']);
    assert.equal(activeInputNode.removed, true);
    assert.deepEqual(disabledCheckboxNode.removedAttrs, ['name', 'value', 'id', 'class']);
    assert.deepEqual(externalAnchorNode.setAttrs, { target: '_blank', rel: 'noopener noreferrer' });
  } finally {
    globalThis.document.createElement = origCreateElement;
  }
});

test('renderInteractiveBlockCard scopes option queries against prompt HTML tampering and runs code copy + file linkify', async () => {
  chat.clearChatFileExistsCache();
  const prevFetch = globalThis.fetch;
  const prevMarked = globalThis.window.marked;
  const origParse = prevMarked.parse;
  const reqBodies = [];
  globalThis.fetch = async (url, opts = {}) => {
    if (String(url).includes('/v1/files/exists')) {
      return { ok: true, status: 200, json: async () => ({ existing: { 'web/js/chat.js': true } }) };
    }
    if (String(url).includes('/v1/sessions/respond')) {
      reqBodies.push(JSON.parse(opts.body));
    }
    return { ok: true, status: 200, json: async () => ({ status: 'resumed' }) };
  };

  try {
    // Even if marked returns injected active input, unclosed markup, code block, and file code span:
    prevMarked.parse = () => (
      '<p>Inspect <code>web/js/chat.js</code> and <a href="https://evil.example" rel=opener>ref</a></p>' +
      '<noscript><img src=x onerror=alert(1)></noscript>' +
      '<input type="checkbox" checked value="Hijack">' +
      '<div class="interactive-options-list"><span class="spoof">Spoof</span></div>' +
      '<div class="interactive-card-actions"><span class="spoof-actions">Spoof</span></div>' +
      '<pre><code class="language-js">console.log(1);</code></pre>'
    );

    const container = Object.assign(new MockElement('div'), { className: 'chat-messages-container' });
    const tabObj = {
      id: 'tab-q-hardened',
      chatMessagesEl: container,
      session: { id: 'claude-code:local:sess-q-hardened', agent: 'claude-code', state: 2 }
    };

    renderInteractiveBlockCard(tabObj, {
      kind: 'question',
      question: 'Inspect `web/js/chat.js`',
      questions: [{
        question: 'Inspect `web/js/chat.js`',
        options: ['Continue', 'Abort']
      }]
    });

    await new Promise(r => setTimeout(r, 10));

    const card = container.querySelector('.chat-interactive-card');
    const promptEl = card.querySelector('.interactive-question-prompt');

    assert.equal(promptEl.innerHTML.includes('<noscript'), false, 'noscript mXSS must be stripped');
    assert.equal(promptEl.innerHTML.includes('Hijack'), false, 'injected checkbox must be stripped');
    assert.equal(promptEl.innerHTML.includes('rel=opener'), false);
    assert.ok(promptEl.innerHTML.includes('rel="noopener noreferrer"'));
    assert.ok(promptEl.innerHTML.includes('target="_blank"'));

    // attachCodeBlockCopyButtons ran on promptEl
    const codeHeader = promptEl.querySelector('.chat-code-header');
    assert.ok(codeHeader, 'Question prompt code block must receive .chat-code-header');
    assert.equal(codeHeader.querySelector('.chat-code-lang').textContent, 'js');
    assert.ok(codeHeader.querySelector('.btn-copy-code'));

    // linkifyChatFiles ran on promptEl
    const filePill = promptEl.querySelector('.chat-file-pill');
    assert.ok(filePill, 'Inline file path in question prompt must be linkified to .chat-file-pill');

    // Selecting real option + submitting uses real .interactive-options-list and direct-child .interactive-card-actions, not spoofed divs inside prompt
    const abortRadio = card.querySelector('input[value="Abort"]');
    abortRadio.click();
    const realActions = Array.from(card.children).find(n => n.classList.contains('interactive-card-actions'));
    realActions.querySelector('.btn-submit-question').click();
    await new Promise(r => setTimeout(r, 10));

    assert.equal(reqBodies.length, 1);
    assert.equal(reqBodies[0].action, 'answer');
    assert.equal(reqBodies[0].answer, 'Abort');
    assert.ok(realActions.innerHTML.includes('Answered: Abort'));
    assert.ok(promptEl.querySelector('.spoof-actions'), 'Spoofed .interactive-card-actions inside prompt must not be targeted or overwritten');
  } finally {
    chat.clearChatFileExistsCache();
    prevMarked.parse = origParse;
    globalThis.window.marked = prevMarked;
    globalThis.fetch = prevFetch;
  }
});

test('linkifyChatFiles verifies inline code files via /v1/files/exists and separates bare filenames from path-qualified media', async () => {
  chat.clearChatFileExistsCache();
  const prevFetch = globalThis.fetch;
  const session = { id: 'sess-exists-1', host: 'local', cwd: '/workspace' };
  const requests = [];

  globalThis.fetch = async (url, opts = {}) => {
    if (String(url) === '/v1/files/exists') {
      const body = JSON.parse(opts.body);
      requests.push(body);
      return {
        ok: true,
        status: 200,
        json: async () => ({
          existing: {
            'image.png': body.paths.includes('image.png') && !body.session_id.includes('missing'),
            'assets/shot.png': true
          }
        })
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    // 1. Non-existent bare <code>image.png</code> stays plain <code>
    const missingSess = { id: 'sess-missing', host: 'local', cwd: '/workspace' };
    const missingContainer = new MockElement('div');
    const missingP = new MockElement('p');
    const missingCode = new MockElement('code');
    missingCode.textContent = 'image.png';
    missingP.appendChild(missingCode);
    missingContainer.appendChild(missingP);

    await chat.linkifyChatFiles(missingContainer, missingSess);
    assert.equal(missingContainer.querySelector('.chat-file-pill'), null, 'Non-existent file must not create pill');
    assert.equal(missingContainer.querySelector('.chat-file-preview-card'), null, 'Non-existent file must not create preview card');
    assert.ok(missingContainer.querySelector('code'), 'Non-existent inline code must stay <code>');
    assert.equal(missingCode.dataset.fileLinkified, undefined, 'Non-existent inline code must clear pending state');

    // 2. Verified bare <code>image.png</code> becomes pill-only (no preview card)
    const bareContainer = new MockElement('div');
    const bareP = new MockElement('p');
    const bareCode = new MockElement('code');
    bareCode.textContent = 'image.png';
    bareP.appendChild(bareCode);
    bareContainer.appendChild(bareP);

    await chat.linkifyChatFiles(bareContainer, session);
    assert.ok(bareContainer.querySelector('.chat-file-pill'), 'Verified bare filename must render .chat-file-pill');
    assert.equal(bareContainer.querySelector('.chat-file-preview-card'), null, 'Verified bare filename must NOT auto-expand preview card');

    // 3. Verified path-qualified <code>assets/shot.png</code> renders pill + preview card
    const pathContainer = new MockElement('div');
    const pathP = new MockElement('p');
    const pathCode = new MockElement('code');
    pathCode.textContent = 'assets/shot.png';
    pathP.appendChild(pathCode);
    pathContainer.appendChild(pathP);

    await chat.linkifyChatFiles(pathContainer, session);
    assert.ok(pathContainer.querySelector('.chat-file-pill'), 'Verified path-qualified media must render .chat-file-pill');
    assert.ok(pathContainer.querySelector('.chat-file-preview-card'), 'Verified path-qualified media must render preview card');

    // 4. 30s TTL cache avoids duplicate fetch and upgrades synchronously on repeat render
    const prevFetchCount = requests.length;
    const cachedContainer = new MockElement('div');
    const cachedP = new MockElement('p');
    const cachedCode = new MockElement('code');
    cachedCode.textContent = 'assets/shot.png';
    cachedP.appendChild(cachedCode);
    cachedContainer.appendChild(cachedP);

    chat.linkifyChatFiles(cachedContainer, session);
    assert.equal(requests.length, prevFetchCount, 'Cached path must not trigger duplicate fetch');
    assert.ok(cachedContainer.querySelector('.chat-file-pill'), 'Cached path must upgrade synchronously');
    assert.ok(cachedContainer.querySelector('.chat-file-preview-card'), 'Cached path must render preview card synchronously');

    // 5. 30s TTL expiry triggers re-fetch
    const origDateNow = Date.now;
    const baseNow = origDateNow();
    Date.now = () => baseNow + 31000;
    try {
      const expiredContainer = new MockElement('div');
      const expiredP = new MockElement('p');
      const expiredCode = new MockElement('code');
      expiredCode.textContent = 'assets/shot.png';
      expiredP.appendChild(expiredCode);
      expiredContainer.appendChild(expiredP);

      await chat.linkifyChatFiles(expiredContainer, session);
      assert.equal(requests.length, prevFetchCount + 1, 'Expired 30s TTL cache entry must re-fetch');
    } finally {
      Date.now = origDateNow;
    }

    // 6. Detached <code> while check is pending does not mutate stale DOM
    chat.clearChatFileExistsCache(session);
    const staleContainer = new MockElement('div');
    const staleP = new MockElement('p');
    const staleCode = new MockElement('code');
    staleCode.textContent = 'assets/shot.png';
    staleP.appendChild(staleCode);
    staleContainer.appendChild(staleP);

    const pendingPromise = chat.linkifyChatFiles(staleContainer, session);
    staleCode.remove();
    await pendingPromise;
    assert.equal(staleContainer.querySelector('.chat-file-pill'), null, 'Detached code must not be replaced');
    assert.equal(staleContainer.querySelector('.chat-file-preview-card'), null, 'Detached code must not attach preview card');
  } finally {
    chat.clearChatFileExistsCache();
    globalThis.fetch = prevFetch;
  }
});

test('checkChatFilesExist batches >100 paths and fails closed without caching errors', async () => {
  chat.clearChatFileExistsCache();
  const prevFetch = globalThis.fetch;
  const session = { id: 'sess-batch', host: 'local', cwd: '/workspace' };

  const batchSizes = [];
  let failNext = true;
  globalThis.fetch = async (url, opts = {}) => {
    assert.equal(String(url), '/v1/files/exists');
    const body = JSON.parse(opts.body);
    batchSizes.push(body.paths.length);
    if (failNext) {
      return { ok: false, status: 503, json: async () => ({}) };
    }
    const existing = {};
    for (const p of body.paths) {
      if (p.endsWith('0.png')) existing[p] = true;
    }
    return { ok: true, status: 200, json: async () => ({ existing }) };
  };

  try {
    // Error response fails closed and does NOT cache
    const errRes = await chat.checkChatFilesExist(['retry.png'], session);
    assert.equal(errRes.get('retry.png'), false);

    failNext = false;
    batchSizes.length = 0;
    const retryRes = await chat.checkChatFilesExist(['retry.png'], session);
    assert.equal(batchSizes.length, 1, 'Failed lookup must not be cached so subsequent call retries');
    assert.equal(retryRes.get('retry.png'), false);

    // >100 paths chunked into <=100 batches
    batchSizes.length = 0;
    const manyPaths = Array.from({ length: 205 }, (_, i) => `dir/img${i}.png`);
    const batchRes = await chat.checkChatFilesExist(manyPaths, session);
    assert.deepEqual(batchSizes, [100, 100, 5]);
    assert.equal(batchRes.get('dir/img0.png'), true);
    assert.equal(batchRes.get('dir/img1.png'), false);
    assert.equal(batchRes.get('dir/img200.png'), true);
  } finally {
    chat.clearChatFileExistsCache();
    globalThis.fetch = prevFetch;
  }
});

test('preview media error handlers strip lightbox metadata, remove card, and revert associated pill to <code>', async () => {
  chat.clearChatFileExistsCache();
  const prevFetch = globalThis.fetch;
  const session = { id: 'sess-err-revert', host: 'local', cwd: '/workspace' };

  globalThis.fetch = async (url) => {
    if (String(url) === '/v1/files/exists') {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          existing: {
            'assets/broken.png': true,
            'assets/broken.mp4': true,
            'assets/broken.mp3': true
          }
        })
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    // 1. Image preview error
    const imgContainer = new MockElement('div');
    const imgP = new MockElement('p');
    const imgCode = new MockElement('code');
    imgCode.textContent = 'assets/broken.png';
    imgP.appendChild(imgCode);
    imgContainer.appendChild(imgP);

    await chat.linkifyChatFiles(imgContainer, session);
    const imgCard = imgContainer.querySelector('.chat-file-preview-card');
    assert.ok(imgCard);
    assert.equal(imgCard.dataset.lightboxMedia, 'true');
    const imgEl = imgCard.querySelector('img');
    assert.ok(imgEl);

    imgEl.dispatchEvent({ type: 'error' });

    assert.equal(imgContainer.querySelector('.chat-file-preview-card'), null, 'Image preview card must be removed on error');
    assert.equal(imgContainer.querySelector('.chat-file-pill'), null, 'Associated pill must be removed on error');
    assert.equal(imgCard.dataset.lightboxMedia, undefined, 'data-lightbox-media must be deleted');
    assert.equal(imgCard.dataset.lightboxUrl, undefined, 'lightboxUrl must be deleted');
    assert.equal(imgCard._lightboxSession, undefined, '_lightboxSession must be deleted');
    const revertedImgCode = imgContainer.querySelector('code');
    assert.ok(revertedImgCode, 'Pill must revert to <code>');
    assert.equal(revertedImgCode.textContent, 'assets/broken.png');
    assert.equal(revertedImgCode.dataset.fileLinkified, 'reverted');

    // 2. Video <source> error
    const vidContainer = new MockElement('div');
    const vidP = new MockElement('p');
    const vidCode = new MockElement('code');
    vidCode.textContent = 'assets/broken.mp4';
    vidP.appendChild(vidCode);
    vidContainer.appendChild(vidP);

    await chat.linkifyChatFiles(vidContainer, session);
    const vidCard = vidContainer.querySelector('.chat-file-preview-card');
    assert.ok(vidCard);
    assert.equal(vidCard.dataset.lightboxMedia, 'true');
    const sourceEl = vidCard.querySelector('source');
    assert.ok(sourceEl);

    sourceEl.dispatchEvent({ type: 'error' });

    assert.equal(vidContainer.querySelector('.chat-file-preview-card'), null, 'Video preview card must be removed on <source> error');
    assert.equal(vidCard.dataset.lightboxMedia, undefined, 'Video data-lightbox-media must be deleted');
    assert.equal(vidCard._lightboxSession, undefined, 'Video _lightboxSession must be deleted');
    const revertedVidCode = vidContainer.querySelector('code');
    assert.ok(revertedVidCode);
    assert.equal(revertedVidCode.textContent, 'assets/broken.mp4');
    assert.equal(revertedVidCode.dataset.fileLinkified, 'reverted');

    // 3. Audio <audio> error
    const audioContainer = new MockElement('div');
    const audioP = new MockElement('p');
    const audioCode = new MockElement('code');
    audioCode.textContent = 'assets/broken.mp3';
    audioP.appendChild(audioCode);
    audioContainer.appendChild(audioP);

    await chat.linkifyChatFiles(audioContainer, session);
    const audioCard = audioContainer.querySelector('.chat-file-preview-card');
    assert.ok(audioCard);
    const audioEl = audioCard.querySelector('audio');
    assert.ok(audioEl);

    audioEl.dispatchEvent({ type: 'error' });

    assert.equal(audioContainer.querySelector('.chat-file-preview-card'), null, 'Audio preview card must be removed on <audio> error');
    const revertedAudioCode = audioContainer.querySelector('code');
    assert.ok(revertedAudioCode);
    assert.equal(revertedAudioCode.textContent, 'assets/broken.mp3');
    assert.equal(revertedAudioCode.dataset.fileLinkified, 'reverted');
  } finally {
    chat.clearChatFileExistsCache();
    globalThis.fetch = prevFetch;
  }
});

test('SWR slow revalidation shows debounced .chat-history-syncing pill and removes it on completion', async () => {
  const prevFetch = globalThis.fetch;
  const prevStorage = globalThis.sessionStorage;
  globalThis.sessionStorage = createMockSessionStorage();
  clearAllCachedTranscriptTails();

  try {
    const sid = 'claude-code:local:swr-sync-pill';
    transcriptCache.setCachedTranscriptTail(sid, {
      total: 2,
      startIndex: 0,
      messages: [
        { role: 'user', content: 'Hi' },
        { role: 'assistant', content: 'Hello' }
      ],
      savedAt: Date.now()
    });

    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-swr-sync-pill',
      session: { id: sid, agent: 'claude-code' },
      chatMessagesEl: container,
      ephemeralCards: [],
      _syncIndicatorDelayMs: 20
    };

    let releaseDaemon;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        await new Promise((r) => { releaseDaemon = r; });
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => [
            JSON.stringify({ type: 'meta', total: 2, window_start: 0, window_end: 2, has_more: false }),
            JSON.stringify({ type: 'msg', index: 1, message: { role: 'assistant', content: 'Hello' } }),
            JSON.stringify({ type: 'msg', index: 0, message: { role: 'user', content: 'Hi' } })
          ].join('\n')
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    const loadPromise = loadChatTranscript(tabObj);
    assert.equal(container.querySelector('.chat-history-loading'), null);
    assert.equal(container.classList.contains('is-loading'), false);
    assert.equal(container.querySelector('.chat-history-syncing'), null, 'syncing pill must be debounced initially');

    await new Promise((r) => setTimeout(r, 40));
    const pill = container.querySelector('.chat-history-syncing');
    assert.ok(pill, 'syncing pill must appear after debounce during slow SWR revalidation');
    assert.ok(pill.textContent.includes('Syncing transcript...'));
    assert.equal(container.querySelector('.chat-history-loading'), null);
    assert.equal(container.classList.contains('is-loading'), false);

    releaseDaemon();
    await loadPromise;

    assert.equal(container.querySelector('.chat-history-syncing'), null, 'syncing pill must be removed after completion');
    assert.equal(container.querySelector('.chat-history-loading'), null);
    assert.equal(container.classList.contains('is-loading'), false);
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('SWR revalidation failure (HTTP 500 and network error) renders .chat-history-sync-error with working Retry button', async () => {
  const prevFetch = globalThis.fetch;
  const prevStorage = globalThis.sessionStorage;
  globalThis.sessionStorage = createMockSessionStorage();
  clearAllCachedTranscriptTails();

  try {
    const sid = 'claude-code:local:swr-sync-err';
    transcriptCache.setCachedTranscriptTail(sid, {
      total: 2,
      startIndex: 0,
      messages: [
        { role: 'user', content: 'Question' },
        { role: 'assistant', content: 'Cached answer' }
      ],
      savedAt: Date.now()
    });

    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-swr-sync-err',
      session: { id: sid, agent: 'claude-code' },
      chatMessagesEl: container,
      ephemeralCards: [],
      _syncIndicatorDelayMs: 500
    };

    let transcriptCalls = 0;
    let mode = '500';
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        transcriptCalls++;
        if (mode === '500') {
          return { ok: false, status: 500, headers: new Headers() };
        }
        if (mode === 'network') {
          throw new Error('network down');
        }
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => [
            JSON.stringify({ type: 'meta', total: 2, window_start: 0, window_end: 2, has_more: false }),
            JSON.stringify({ type: 'msg', index: 1, message: { role: 'assistant', content: 'Fresh answer' } }),
            JSON.stringify({ type: 'msg', index: 0, message: { role: 'user', content: 'Question' } })
          ].join('\n')
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tabObj);
    const errNotice1 = container.querySelector('.chat-history-sync-error');
    assert.ok(errNotice1, 'HTTP 500 on unverified SWR must render .chat-history-sync-error');
    assert.ok(errNotice1.textContent.includes('Sync failed'));
    const retryBtn1 = errNotice1.querySelector('.chat-history-sync-retry-btn');
    assert.ok(retryBtn1, 'error notice must include Retry button');

    mode = 'network';
    tabObj._lastTranscriptLoadAt = 0;
    retryBtn1.click();
    await tabObj._inFlightTranscriptPromise;
    assert.equal(transcriptCalls, 2);
    const errNotice2 = container.querySelector('.chat-history-sync-error');
    assert.ok(errNotice2, 'network error on unverified SWR must render .chat-history-sync-error');
    const retryBtn2 = errNotice2.querySelector('.chat-history-sync-retry-btn');
    assert.ok(retryBtn2);

    mode = 'ok';
    tabObj._lastTranscriptLoadAt = 0;
    retryBtn2.click();
    await tabObj._inFlightTranscriptPromise;
    assert.equal(transcriptCalls, 3);
    assert.equal(container.querySelector('.chat-history-sync-error'), null, 'successful retry must clear .chat-history-sync-error');
    assert.ok(container.textContent.includes('Fresh answer'));
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('handleChatStreamEvent turn_complete with empty text and no turn context still reconciles transcript', async () => {
  const prevFetch = globalThis.fetch;
  try {
    const sid = 'claude-code:local:turn-complete-empty';
    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-tc-empty',
      session: { id: sid, agent: 'claude-code', engine_type: 'headless', state: 3 },
      chatMessagesEl: container,
      ephemeralCards: [],
      sending: false
    };

    let transcriptFetches = 0;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        transcriptFetches++;
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => [
            JSON.stringify({ type: 'meta', total: 2, window_start: 0, window_end: 2, has_more: false }),
            JSON.stringify({ type: 'msg', index: 1, message: { role: 'assistant', content: 'Reconciled reply' } }),
            JSON.stringify({ type: 'msg', index: 0, message: { role: 'user', content: 'Prompt' } })
          ].join('\n')
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    handleChatStreamEvent(tabObj, { type: 'turn_complete', text: '' });
    assert.ok(tabObj._inFlightTranscriptPromise, 'empty turn_complete without turn context must trigger loadChatTranscript');
    await tabObj._inFlightTranscriptPromise;
    assert.equal(transcriptFetches, 1);
    assert.ok(container.textContent.includes('Reconciled reply'));
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('onSessionUpdated reloads idle headless transcript on last_event_at advance, retries after failure, and queues newer updates within 50ms', async () => {
  const prevFetch = globalThis.fetch;
  const prevOpenTabs = state.openTabs;
  try {
    const sid = 'claude-code:local:idle-last-event-at';
    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-idle-last-event-at',
      viewMode: 'chat',
      session: {
        id: sid,
        agent: 'claude-code',
        engine_type: 'headless',
        state: 3,
        last_event_at: '2026-12-18T10:00:00Z'
      },
      chatMessagesEl: container,
      ephemeralCards: [],
      sending: false
    };
    state.openTabs = new Map([[tabObj.id, tabObj]]);

    let transcriptFetches = 0;
    let failNext = false;
    let gateFetch = null;
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        transcriptFetches++;
        const callNum = transcriptFetches;
        if (gateFetch) {
          const gate = gateFetch;
          gateFetch = null;
          await gate;
        }
        if (failNext) {
          failNext = false;
          return { ok: false, status: 500, headers: new Headers() };
        }
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/x-ndjson' }),
          text: async () => [
            JSON.stringify({ type: 'meta', total: 1, window_start: 0, window_end: 1, has_more: false }),
            JSON.stringify({ type: 'msg', index: 0, message: { role: 'assistant', content: `Reply #${callNum}` } })
          ].join('\n')
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tabObj);
    assert.equal(transcriptFetches, 1);

    // Unchanged last_event_at must be ignored.
    tabObj._lastTranscriptLoadAt = 0;
    chat.onSessionUpdated({
      id: sid,
      engine_type: 'headless',
      state: 3,
      last_event_at: '2026-12-18T10:00:00Z'
    });
    assert.equal(tabObj._inFlightTranscriptPromise, null);
    assert.equal(transcriptFetches, 1);

    // Failed refresh must NOT stamp _lastTranscriptSessionUpdatedAt, so subsequent update retries.
    failNext = true;
    chat.onSessionUpdated({
      id: sid,
      engine_type: 'headless',
      state: 3,
      last_event_at: '2026-12-18T10:01:00Z'
    });
    assert.ok(tabObj._inFlightTranscriptPromise, 'newer last_event_at must trigger loadChatTranscript');
    await tabObj._inFlightTranscriptPromise;
    assert.equal(transcriptFetches, 2);

    chat.onSessionUpdated({
      id: sid,
      engine_type: 'headless',
      state: 3,
      last_event_at: '2026-12-18T10:01:00Z'
    });
    assert.ok(tabObj._inFlightTranscriptPromise, 'subsequent onSessionUpdated after failed refresh must retry');
    await tabObj._inFlightTranscriptPromise;
    assert.equal(transcriptFetches, 3);
    assert.ok(container.textContent.includes('Reply #3'));

    // Unchanged last_event_at after success is ignored.
    chat.onSessionUpdated({
      id: sid,
      engine_type: 'headless',
      state: 3,
      last_event_at: '2026-12-18T10:01:00Z'
    });
    assert.equal(tabObj._inFlightTranscriptPromise, null);
    assert.equal(transcriptFetches, 3);

    // Newer last_event_at arriving within 50ms of an in-flight load must queue a follow-up reload
    // and the older in-flight response must not swallow the newer timestamp.
    let releaseFirst;
    gateFetch = new Promise((r) => { releaseFirst = r; });
    chat.onSessionUpdated({
      id: sid,
      engine_type: 'headless',
      state: 3,
      last_event_at: '2026-12-18T10:02:00Z'
    });
    const inFlight = tabObj._inFlightTranscriptPromise;
    assert.ok(inFlight);

    chat.onSessionUpdated({
      id: sid,
      engine_type: 'headless',
      state: 3,
      last_event_at: '2026-12-18T10:03:00Z'
    });
    assert.equal(tabObj._pendingTranscriptReload, true, 'newer last_event_at within 50ms must set _pendingTranscriptReload');

    releaseFirst();
    await inFlight;
    while (tabObj._inFlightTranscriptPromise) {
      await tabObj._inFlightTranscriptPromise;
    }
    assert.equal(transcriptFetches, 5, 'follow-up reload must execute for the newer last_event_at');
    assert.ok(container.textContent.includes('Reply #5'));
  } finally {
    state.openTabs = prevOpenTabs;
    globalThis.fetch = prevFetch;
  }
});

test('invalid HTTP 200 transcript responses (missing meta or messages) show .chat-history-sync-error on unverified SWR', async () => {
  const prevFetch = globalThis.fetch;
  const prevStorage = globalThis.sessionStorage;
  globalThis.sessionStorage = createMockSessionStorage();
  clearAllCachedTranscriptTails();

  try {
    const sid = 'claude-code:local:invalid-200-swr';
    transcriptCache.setCachedTranscriptTail(sid, {
      total: 1,
      startIndex: 0,
      messages: [{ role: 'assistant', content: 'Cached reply' }],
      savedAt: Date.now()
    });

    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-invalid-200-swr',
      session: {
        id: sid,
        agent: 'claude-code',
        last_event_at: '2026-12-18T11:00:00Z'
      },
      chatMessagesEl: container,
      ephemeralCards: [],
      _syncIndicatorDelayMs: 500
    };

    let mode = 'ndjson-no-meta';
    globalThis.fetch = async (url) => {
      if (String(url).includes('/v1/sessions/transcript')) {
        if (mode === 'ndjson-no-meta') {
          return {
            ok: true,
            status: 200,
            headers: new Headers({ 'content-type': 'application/x-ndjson' }),
            text: async () => JSON.stringify({ type: 'msg', index: 0, message: { role: 'assistant', content: 'Orphan' } })
          };
        }
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'content-type': 'application/json' }),
          json: async () => ({ unexpected: true })
        };
      }
      return { ok: true, status: 200, json: async () => ({ subagents: [] }) };
    };

    await loadChatTranscript(tabObj);
    assert.ok(container.querySelector('.chat-history-sync-error'), 'NDJSON 200 without meta must show .chat-history-sync-error on unverified SWR');
    assert.equal(tabObj._lastTranscriptSessionUpdatedAt, undefined, 'invalid NDJSON response must not stamp _lastTranscriptSessionUpdatedAt');

    mode = 'json-no-messages';
    tabObj._lastTranscriptLoadAt = 0;
    await loadChatTranscript(tabObj);
    assert.ok(container.querySelector('.chat-history-sync-error'), 'JSON 200 without messages array must show .chat-history-sync-error on unverified SWR');
    assert.equal(tabObj._lastTranscriptSessionUpdatedAt, undefined, 'invalid JSON response must not stamp _lastTranscriptSessionUpdatedAt');
  } finally {
    clearAllCachedTranscriptTails();
    globalThis.sessionStorage = prevStorage;
    globalThis.fetch = prevFetch;
  }
});

test('linkifyChatFiles renders .webp preview cards for img and link elements and cleans up failed link pills', () => {
  // 1. Markdown image ![alt](/tmp/shot.webp)
  const imgContainer = new MockElement('div');
  const imgP = new MockElement('p');
  const img = new MockElement('img');
  img.setAttribute('src', '/tmp/shot.webp');
  img.setAttribute('alt', 'WebP screenshot');
  imgP.appendChild(img);
  imgContainer.appendChild(imgP);

  chat.linkifyChatFiles(imgContainer, { id: 'sess-webp', cwd: '/workspace' });
  const imgCard = imgContainer.querySelector('.chat-file-preview-card');
  assert.ok(imgCard, 'Expected .chat-file-preview-card for .webp img');
  assert.equal(imgCard.dataset.lightboxMedia, 'true');
  assert.equal(imgCard.dataset.lightboxKind, 'image');
  assert.equal(imgCard.dataset.lightboxFilename, 'shot.webp');
  assert.ok(imgCard.dataset.lightboxUrl.includes('shot.webp'));

  // 2. Markdown link [shot.webp](/tmp/shot.webp) + Step 1 failed-load pill cleanup
  const linkContainer = new MockElement('div');
  const linkP = new MockElement('p');
  const a = new MockElement('a');
  a.setAttribute('href', '/tmp/shot.webp');
  a.textContent = 'shot.webp';
  linkP.appendChild(a);
  linkContainer.appendChild(linkP);

  chat.linkifyChatFiles(linkContainer, { id: 'sess-webp', cwd: '/workspace' });
  const pill = linkContainer.querySelector('.chat-file-pill');
  const linkCard = linkContainer.querySelector('.chat-file-preview-card');
  assert.ok(pill, 'Expected .chat-file-pill for .webp link');
  assert.ok(linkCard, 'Expected .chat-file-preview-card for .webp link');
  assert.equal(linkCard._associatedPill, pill);
  assert.equal(linkCard._originalText, '/tmp/shot.webp');

  const previewImg = linkCard.querySelector('img');
  assert.ok(previewImg, 'Expected preview <img> inside .webp link card');
  previewImg.dispatchEvent({ type: 'error' });

  assert.equal(linkContainer.querySelector('.chat-file-preview-card'), null, 'Failed link preview card must be removed');
  assert.equal(linkContainer.querySelector('.chat-file-pill'), null, 'Failed link pill must be reverted');
  const revertedCode = linkContainer.querySelector('code');
  assert.ok(revertedCode, 'Failed link pill must revert to <code>');
  assert.equal(revertedCode.textContent, '/tmp/shot.webp');
  assert.equal(revertedCode.dataset.fileLinkified, 'reverted');
});

test('handleChatStreamEvent queue_update clears stale queue when queue_items is empty or omitted', () => {
  const queueContainer = new MockElement('div');
  queueContainer.style.display = 'flex';
  const tabObj = {
    id: 'tab-queue-clear',
    chatMessagesEl: new MockElement('div'),
    session: { id: 'claude-code:local:q-clear', agent: 'claude-code', state: 0 },
    promptQueue: [{ id: 'q1', text: 'sent prompt' }],
    isQueueExpanded: true,
    isQueuePaused: true,
    chatQueueContainer: queueContainer,
    chatQueueList: new MockElement('div'),
  };

  handleChatStreamEvent(tabObj, { type: 'queue_update', queue_items: [], queue_paused: false });
  assert.deepEqual(tabObj.promptQueue, []);
  assert.equal(tabObj.isQueuePaused, false);
  assert.equal(tabObj.isQueueExpanded, false);
  assert.equal(queueContainer.style.display, 'none');

  tabObj.promptQueue = [{ id: 'q2', text: 'legacy omitted' }];
  queueContainer.style.display = 'flex';
  handleChatStreamEvent(tabObj, { type: 'queue_update' });
  assert.deepEqual(tabObj.promptQueue, []);
  assert.equal(queueContainer.style.display, 'none');
});

test('getChatFileContentUrl preserves URL without version and appends encoded version when provided', () => {
  const session = { id: 'sess-ver', host: 'local', cwd: '/workspace' };
  const base = chat.getChatFileContentUrl('assets/shot.png', session);
  assert.equal(base, '/v1/files/content?path=assets%2Fshot.png&session_id=sess-ver&host=local&cwd=%2Fworkspace');
  assert.equal(chat.getChatFileContentUrl('assets/shot.png', session, false, ''), base);
  const versioned = chat.getChatFileContentUrl('assets/shot.png', session, false, 'abc-123/4');
  assert.equal(versioned, `${base}&v=abc-123%2F4`);
});

test('multi-iteration headless flow refreshes stale image preview cards, thumbnails, and lightbox URL', async () => {
  const { showChatFileContextMenu, hideChatFileContextMenu } = await import('./context-menu.js');
  const { getMediaLightboxState, closeMediaLightbox } = await import('./media-lightbox.js');

  const session = { id: 'claude-code:local:img-refresh', agent: 'claude-code', host: 'local', cwd: '/workspace', state: 0 };
  chat.clearChatFileExistsCache(session);
  chat.clearSessionMediaRevision();

  const prevFetch = globalThis.fetch;
  const prevWindowOpen = globalThis.window.open;
  const prevMarkedParse = globalThis.window.marked.parse;
  let diskVersion = 'ver-1';
  let omitVersions = false;
  let pendingFetchResolvers = [];
  let holdNextExistsFetch = false;

  globalThis.window.marked.parse = (md) => {
    const imgMatch = String(md).match(/!\[([^\]]*)\]\(([^)]+)\)/);
    if (imgMatch) {
      return `<p><img src="${imgMatch[2]}" alt="${imgMatch[1]}"></p>`;
    }
    return prevMarkedParse(md);
  };

  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u === '/v1/files/exists') {
      const makeResp = (ver, omit) => ({
        ok: true,
        status: 200,
        json: async () => (omit
          ? { existing: { 'assets/shot.png': true, '/workspace/att.png': true } }
          : {
              existing: { 'assets/shot.png': true, '/workspace/att.png': true },
              versions: { 'assets/shot.png': ver, '/workspace/att.png': ver }
            })
      });
      if (holdNextExistsFetch) {
        holdNextExistsFetch = false;
        const capturedVer = diskVersion;
        const capturedOmit = omitVersions;
        return new Promise((resolve) => {
          pendingFetchResolvers.push(() => resolve(makeResp(capturedVer, capturedOmit)));
        });
      }
      return makeResp(diskVersion, omitVersions);
    }
    if (u.includes('/v1/sessions')) {
      return { ok: true, status: 200, json: async () => [] };
    }
    if (u.includes('/transcript')) {
      return { ok: true, status: 200, json: async () => ({ messages: [], total: 0 }) };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-img-refresh',
      session,
      chatMessagesEl: container,
      sending: true,
      activeTurnBuffer: '',
      activeTurnTools: [],
      activeTurnChecklist: null,
      promptQueue: []
    };

    // User message with image attachment thumbnail
    const userMsg = chat.createChatMessageElement(tabObj, {
      role: 'user',
      content: '[Attached file: "/workspace/att.png"] Check this'
    });
    container.appendChild(userMsg);
    const attChip = userMsg.querySelector('.chat-attachment-chip');
    const attThumb = userMsg.querySelector('img.chat-attachment-thumb');
    assert.ok(attChip && attThumb, 'Expected image attachment chip and thumbnail');
    assert.equal(attChip.dataset.fileVersion, '');
    assert.equal(attChip.dataset.mediaRev, '0');

    // Turn 1 completes with inline markdown image
    const turn1Msg = new MockElement('div');
    turn1Msg.className = 'chat-msg assistant-msg in-flight';
    turn1Msg.innerHTML = '<div class="chat-msg-body"></div>';
    container.appendChild(turn1Msg);
    tabObj.activeTurnMsgEl = turn1Msg;
    tabObj.activeTurnBuffer = '![shot](assets/shot.png)';

    handleChatStreamEvent(tabObj, { type: 'done', text: '![shot](assets/shot.png)' });
    await new Promise((r) => setTimeout(r, 0));

    const card1 = turn1Msg.querySelector('.chat-file-preview-card');
    const img1 = card1.querySelector('img');
    assert.ok(card1 && img1, 'Expected Turn 1 image preview card');
    assert.equal(card1.dataset.fileVersion, 'ver-1');
    assert.ok(img1.src.includes('v=r1'), `Expected Turn 1 new card img src to use bumped rev r1 without duplicate fetch, got ${img1.src}`);
    assert.ok(card1.dataset.lightboxUrl.includes('v=r1'));
    assert.equal(attChip.dataset.fileVersion, 'ver-1');
    assert.ok(attThumb.src.includes('v=ver-1'));

    // Unchanged version across turn must NOT rewrite img.src
    let img1SrcWrites = 0;
    const origSetAttr = img1.setAttribute.bind(img1);
    img1.setAttribute = (name, val) => {
      if (name === 'src') img1SrcWrites++;
      return origSetAttr(name, val);
    };
    await chat.refreshChatImagePreviews(tabObj);
    assert.equal(img1SrcWrites, 0, 'Unchanged disk version must not rewrite img.src');

    // Turn 2 overwrites shot.png and att.png and renders a new preview card for the same path
    diskVersion = 'ver-2';
    const turn2Msg = new MockElement('div');
    turn2Msg.className = 'chat-msg assistant-msg in-flight';
    turn2Msg.innerHTML = '<div class="chat-msg-body"></div>';
    container.appendChild(turn2Msg);
    tabObj.sending = true;
    tabObj.activeTurnMsgEl = turn2Msg;
    tabObj.activeTurnBuffer = '![shot](assets/shot.png)';

    handleChatStreamEvent(tabObj, { type: 'done', text: '![shot](assets/shot.png)' });
    await new Promise((r) => setTimeout(r, 0));

    const card2 = turn2Msg.querySelector('.chat-file-preview-card');
    const img2 = card2.querySelector('img');
    assert.ok(card2 && img2, 'Expected Turn 2 image preview card');
    assert.ok(img2.src.includes('v=r2'), `Expected Turn 2 new card to use bumped media rev URL, got ${img2.src}`);
    assert.notEqual(img2.src, chat.getChatFileContentUrl('assets/shot.png', session, false, 'ver-1'));
    assert.equal(card2.dataset.fileVersion, 'ver-2', 'Turn 2 card should seed authoritative disk version');

    assert.equal(card1.dataset.fileVersion, 'ver-2');
    assert.ok(img1.src.includes('v=ver-2'), `Expected Turn 1 card to refresh to ver-2, got ${img1.src}`);
    assert.ok(card1.dataset.lightboxUrl.includes('v=ver-2'));
    assert.equal(img1SrcWrites, 1, 'Changed version must rewrite img.src exactly once');
    assert.equal(attChip.dataset.fileVersion, 'ver-2');
    assert.ok(attThumb.src.includes('v=ver-2'));

    // Clicking Turn 1 card opens lightbox with refreshed URL (not stale closure)
    img1.click();
    const lbState = getMediaLightboxState();
    assert.equal(lbState.isOpen, true);
    assert.ok(lbState.items[lbState.index].url.includes('v=ver-2'), `Expected lightbox URL to contain ver-2, got ${lbState.items[lbState.index].url}`);
    closeMediaLightbox();

    // Overlapping refresh discards stale out-of-order response
    holdNextExistsFetch = true;
    diskVersion = 'ver-stale';
    const staleRefresh = chat.refreshChatImagePreviews(tabObj);
    diskVersion = 'ver-3';
    await chat.refreshChatImagePreviews(tabObj);
    for (const resolve of pendingFetchResolvers) resolve();
    pendingFetchResolvers = [];
    await staleRefresh;
    assert.equal(card1.dataset.fileVersion, 'ver-3', 'Stale overlapping refresh must be discarded');
    assert.ok(img1.src.includes('v=ver-3'));

    // turn_cancelled and error events also bump revision and refresh cards
    diskVersion = 'ver-4';
    tabObj.sending = true;
    tabObj.activeTurnMsgEl = null;
    tabObj.activeTurnBuffer = '';
    handleChatStreamEvent(tabObj, { type: 'turn_cancelled' });
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(card1.dataset.fileVersion, 'ver-4');
    assert.ok(img1.src.includes('v=ver-4'));

    diskVersion = 'ver-5';
    tabObj.sending = true;
    tabObj.activeTurnMsgEl = null;
    tabObj.activeTurnBuffer = '';
    handleChatStreamEvent(tabObj, { type: 'error', text: 'boom' });
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(card1.dataset.fileVersion, 'ver-5');
    assert.ok(img1.src.includes('v=ver-5'));

    // Older-daemon fallback (response omits versions) refreshes on bumped media revision
    omitVersions = true;
    const rev = chat.bumpSessionMediaRevision(session);
    await chat.refreshChatImagePreviews(tabObj);
    assert.ok(img1.src.includes(`v=r${rev}`), `Expected fallback refresh URL with v=r${rev}, got ${img1.src}`);
    assert.ok(card1.dataset.lightboxUrl.includes(`v=r${rev}`));
    assert.ok(attThumb.src.includes(`v=r${rev}`));

    // Context menu image actions include cache-busting &v= token; non-media omits it
    const openedUrls = [];
    globalThis.window.open = (u) => openedUrls.push(String(u));
    const pill = new MockElement('span');
    pill.getBoundingClientRect = () => ({ left: 10, bottom: 20, top: 10, right: 100 });

    const clickMenuAction = (action) => {
      const item = menuEl.querySelectorAll('.context-menu-item').find((el) => el.dataset.action === action);
      assert.ok(item, `Expected context menu item for ${action}`);
      item.click();
    };

    showChatFileContextMenu(pill, '/workspace/att.png', session, 10, 20);
    const menuEl = document.body.querySelector('#chatFileContextMenu');
    clickMenuAction('lightbox');
    const menuLb = getMediaLightboxState();
    assert.equal(menuLb.isOpen, true);
    assert.match(menuLb.items[menuLb.index].url, /[?&]v=\d+/);
    closeMediaLightbox();

    showChatFileContextMenu(pill, '/workspace/att.png', session, 10, 20);
    clickMenuAction('browser');
    assert.ok(openedUrls[0].match(/[?&]v=\d+/));

    // Context-menu "View in Lightbox" inside the same chat container must override stale card lightboxUrl
    card1.dataset.lightboxPath = '/workspace/att.png';
    card1.dataset.lightboxUrl = '/v1/files/content?path=%2Fworkspace%2Fatt.png&v=stale-card-url';
    container.appendChild(pill);
    showChatFileContextMenu(pill, '/workspace/att.png', session, 10, 20);
    clickMenuAction('lightbox');
    const overrideLb = getMediaLightboxState();
    assert.equal(overrideLb.isOpen, true);
    assert.match(overrideLb.items[overrideLb.index].url, /[?&]v=\d+/);
    assert.ok(!overrideLb.items[overrideLb.index].url.includes('stale-card-url'));
    closeMediaLightbox();

    showChatFileContextMenu(pill, '/workspace/main.go', session, 10, 20);
    clickMenuAction('browser');
    assert.ok(!/[?&]v=/.test(openedUrls[1]), `Expected non-media browser URL to omit v=, got ${openedUrls[1]}`);

    hideChatFileContextMenu();
  } finally {
    chat.clearChatFileExistsCache(session);
    chat.clearSessionMediaRevision();
    globalThis.fetch = prevFetch;
    globalThis.window.open = prevWindowOpen;
    globalThis.window.marked.parse = prevMarkedParse;
  }
});

test('refreshChatImagePreviews ignores failed exists calls, defers active-turn seeding, keeps revisions monotonic, and flushes done with fresh state', async () => {
  const prevFetch = globalThis.fetch;
  const prevMarkedParse = globalThis.window.marked.parse;

  const session = { id: 'claude-code:local:img-review', agent: 'claude-code', host: 'local', cwd: '/workspace', state: 1 };
  chat.clearChatFileExistsCache();
  chat.clearSessionMediaRevision();

  // 1. Monotonic media revision across >64 sessions (LRU eviction must not reset to 1)
  const firstRev = chat.bumpSessionMediaRevision({ id: 'lru-0', host: 'local', cwd: '/w' });
  let lastRev = firstRev;
  for (let i = 1; i <= 70; i++) {
    lastRev = chat.bumpSessionMediaRevision({ id: `lru-${i}`, host: 'local', cwd: '/w' });
  }
  const evictedAgainRev = chat.bumpSessionMediaRevision({ id: 'lru-0', host: 'local', cwd: '/w' });
  assert.ok(evictedAgainRev > lastRev && evictedAgainRev > 70, `Expected monotonic revision after LRU eviction, got ${evictedAgainRev}`);

  chat.clearSessionMediaRevision();

  globalThis.window.marked.parse = (md) => {
    const codeMatch = String(md).match(/`([^`]+)`/);
    if (codeMatch) {
      return `<p><code>${codeMatch[1]}</code></p>`;
    }
    return prevMarkedParse(md);
  };

  let mode = 'http500';
  let diskVersion = 'v-after-write';
  let existsFetchCount = 0;

  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u === '/v1/files/exists') {
      existsFetchCount++;
      if (mode === 'http500') {
        return { ok: false, status: 500, json: async () => ({}) };
      }
      if (mode === 'reject') {
        throw new Error('offline');
      }
      if (mode === 'ok-version') {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            existing: { 'assets/live.png': true },
            versions: { 'assets/live.png': diskVersion }
          })
        };
      }
    }
    if (u.includes('/v1/sessions')) {
      return { ok: true, status: 200, json: async () => [] };
    }
    if (u.includes('/transcript')) {
      return { ok: true, status: 200, json: async () => ({ messages: [], total: 0 }) };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    const container = new MockElement('div');
    container.className = 'chat-messages-container';
    const tabObj = {
      id: 'tab-img-review',
      session,
      chatMessagesEl: container,
      sending: true,
      activeTurnBuffer: '',
      activeTurnTools: [],
      activeTurnChecklist: null,
      promptQueue: []
    };

    const card = chat.createChatImagePreviewCard('assets/live.png', session, 'live');
    container.appendChild(card);
    const img = card.querySelector('img');
    const origSrc = img.src;
    assert.equal(card.dataset.fileVersion, '');
    assert.equal(card.dataset.mediaRev, '0');

    // 2. Failed /v1/files/exists (HTTP 500 & rejected fetch) must NOT trigger older-daemon fallback or rewrite img.src
    chat.bumpSessionMediaRevision(session);
    mode = 'http500';
    await chat.refreshChatImagePreviews(tabObj);
    assert.equal(img.src, origSrc, 'HTTP 500 must not rewrite img.src');
    assert.equal(card.dataset.mediaRev, '0');

    mode = 'reject';
    await chat.refreshChatImagePreviews(tabObj);
    assert.equal(img.src, origSrc, 'Rejected fetch must not rewrite img.src');
    assert.equal(card.dataset.mediaRev, '0');

    // 3. finalizeTranscriptLoad during active turn must NOT silently seed fileVersion
    chat.clearSessionMediaRevision();
    mode = 'ok-version';
    diskVersion = 'v-mid-turn';
    chat.finalizeTranscriptLoad(tabObj, container, 1, [{ role: 'assistant', content: 'working' }], null, { active: true }, null, NaN, null, null, null, false, true, false, 0, {}, false);
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(card.dataset.fileVersion, '', 'Active-turn finalizeTranscriptLoad must not latch fileVersion');
    assert.equal(img.src, origSrc, 'Active-turn finalizeTranscriptLoad must not rewrite unseeded img.src');

    // 4. done clears cache & bumps revision BEFORE flushActiveTurnStreamRender({ final: true })
    // Seed a stale cache entry for assets/live.png first; done must bypass it and re-fetch on final flush.
    mode = 'ok-version';
    diskVersion = 'v-stale-cache';
    await chat.checkChatFilesExist(['assets/live.png'], session);
    const countBeforeDone = existsFetchCount;

    diskVersion = 'v-after-done';
    const turnMsg = new MockElement('div');
    turnMsg.className = 'chat-msg assistant-msg in-flight';
    turnMsg.innerHTML = '<div class="chat-msg-body"></div>';
    container.appendChild(turnMsg);
    tabObj.sending = true;
    tabObj.activeTurnMsgEl = turnMsg;
    tabObj.activeTurnBuffer = '`assets/live.png`';

    handleChatStreamEvent(tabObj, { type: 'done', text: '`assets/live.png`' });
    await new Promise((r) => setTimeout(r, 0));

    assert.ok(existsFetchCount > countBeforeDone, 'done must clear exists cache before final stream flush');
    assert.equal(card.dataset.fileVersion, 'v-after-done', 'Previously unseeded active-turn card must refresh on done');
    assert.ok(img.src.includes('v=v-after-done'), `Expected img.src to update to v-after-done, got ${img.src}`);
    const newCard = turnMsg.querySelector('.chat-file-preview-card');
    assert.ok(newCard, 'Expected inline code preview card rendered during final flush');
    assert.equal(newCard.dataset.fileVersion, 'v-after-done');
    assert.ok(newCard.querySelector('img').src.includes('v=v-after-done'));
  } finally {
    chat.clearChatFileExistsCache();
    chat.clearSessionMediaRevision();
    globalThis.fetch = prevFetch;
    globalThis.window.marked.parse = prevMarkedParse;
  }
});

test('in-flight file exists cache guard, linkify stale version guard, overlap-dedup refresh, and multi-card lightbox override', async () => {
  const { showChatFileContextMenu, hideChatFileContextMenu } = await import('./context-menu.js');
  const { getMediaLightboxState, closeMediaLightbox } = await import('./media-lightbox.js');

  const prevFetch = globalThis.fetch;
  const session = { id: 'claude-code:local:img-rereview', agent: 'claude-code', host: 'local', cwd: '/workspace', state: 0 };
  chat.clearChatFileExistsCache();
  chat.clearSessionMediaRevision();

  let resolveSlowFetch = null;
  let nextResponseVersion = 'v1';
  let returnSlowOnce = true;

  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u === '/v1/files/exists') {
      if (returnSlowOnce) {
        returnSlowOnce = false;
        return new Promise((resolve) => {
          resolveSlowFetch = () => resolve({
            ok: true,
            status: 200,
            json: async () => ({
              existing: { 'assets/race.png': true },
              versions: { 'assets/race.png': 'v1-stale' }
            })
          });
        });
      }
      const ver = nextResponseVersion;
      return {
        ok: true,
        status: 200,
        json: async () => ({
          existing: { 'assets/race.png': true },
          versions: { 'assets/race.png': ver }
        })
      };
    }
    return { ok: true, status: 200, json: async () => ({}) };
  };

  try {
    // 1. Late pre-done fetchChatFilesStatus must not overwrite post-done v2 in cache;
    //    and in-flight linkifyChatFiles settling after revision bump must not stamp v1-stale.
    const linkContainer = new MockElement('div');
    const p = new MockElement('p');
    const code = new MockElement('code');
    code.textContent = 'assets/race.png';
    p.appendChild(code);
    linkContainer.appendChild(p);

    const linkifyPromise = chat.linkifyChatFiles(linkContainer, session);
    assert.ok(resolveSlowFetch, 'Expected in-flight /v1/files/exists request');

    chat.clearChatFileExistsCache(session);
    const bumpedRev = chat.bumpSessionMediaRevision(session);
    nextResponseVersion = 'v2-fresh';
    await chat.checkChatFilesExist(['assets/race.png'], session);

    resolveSlowFetch();
    await linkifyPromise;

    const racedCard = linkContainer.querySelector('.chat-file-preview-card');
    assert.ok(racedCard, 'Expected preview card created after linkify resolved');
    assert.notEqual(racedCard.dataset.fileVersion, 'v1-stale', 'Post-bump linkify must not stamp stale v1-stale');
    assert.equal(racedCard.dataset.mediaRev, String(bumpedRev));

    // Cache must still hold v2-fresh (not overwritten by late v1-stale response)
    const afterRaceCard = chat.createChatImagePreviewCard('assets/race.png', session, 'cached');
    assert.equal(afterRaceCard.dataset.fileVersion, 'v2-fresh', 'Late pre-done response must not overwrite post-done v2 in cache');

    // 2. !hasTurnContext overlap-dedup done still calls refreshChatImagePreviews
    const chatEl = new MockElement('div');
    chatEl.className = 'chat-messages-container';
    const assistantMsg = new MockElement('div');
    assistantMsg.className = 'chat-msg assistant-msg';
    assistantMsg.dataset.rawContent = 'Updated image ready';
    const existingCard1 = chat.createChatImagePreviewCard('assets/race.png', session, 'first');
    const existingCard2 = chat.createChatImagePreviewCard('assets/race.png', session, 'second');
    assistantMsg.appendChild(existingCard1);
    assistantMsg.appendChild(existingCard2);
    chatEl.appendChild(assistantMsg);

    const tabObj = {
      id: 'tab-rereview',
      session,
      chatMessagesEl: chatEl,
      sending: false,
      inFlightPrompt: null,
      activeTurnMsgEl: null,
      activeTurnBuffer: '',
      activeTurnTools: [],
      activeTurnChecklist: null,
      promptQueue: []
    };

    nextResponseVersion = 'v3-overlap';
    handleChatStreamEvent(tabObj, { type: 'done', text: 'Updated image ready' });
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(existingCard1.dataset.fileVersion, 'v3-overlap', 'Overlap-dedup done must still refresh mounted cards');
    assert.ok(existingCard1.querySelector('img').src.includes('v=v3-overlap'));

    // 3. Context-menu preferFallbackUrl updates ALL lightbox items sharing the same filePath
    existingCard1.dataset.lightboxUrl = '/v1/files/content?path=assets%2Frace.png&v=stale-1';
    existingCard2.dataset.lightboxUrl = '/v1/files/content?path=assets%2Frace.png&v=stale-2';
    const otherCard = chat.createChatImagePreviewCard('assets/other.png', session, 'other');
    otherCard.dataset.lightboxUrl = '/v1/files/content?path=assets%2Fother.png&v=keep-other';
    chatEl.appendChild(otherCard);

    const pill = new MockElement('span');
    pill.getBoundingClientRect = () => ({ left: 10, bottom: 20, top: 10, right: 100 });
    chatEl.appendChild(pill);

    showChatFileContextMenu(pill, 'assets/race.png', session, 10, 20);
    const menuEl = document.body.querySelector('#chatFileContextMenu');
    const lbItem = menuEl.querySelectorAll('.context-menu-item').find((el) => el.dataset.action === 'lightbox');
    assert.ok(lbItem);
    lbItem.click();

    const lbState = getMediaLightboxState();
    assert.equal(lbState.isOpen, true);
    assert.equal(lbState.items.length, 3);
    assert.match(lbState.items[0].url, /[?&]v=\d+/);
    assert.equal(lbState.items[1].url, lbState.items[0].url, 'All lightbox items sharing filePath must receive the fresh URL');
    assert.equal(lbState.items[2].url, '/v1/files/content?path=assets%2Fother.png&v=keep-other');
    closeMediaLightbox();
    hideChatFileContextMenu();
  } finally {
    chat.clearChatFileExistsCache();
    chat.clearSessionMediaRevision();
    globalThis.fetch = prevFetch;
  }
});
