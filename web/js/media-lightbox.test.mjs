import test from 'node:test';
import assert from 'node:assert/strict';

class FakeElement {
  constructor(tagName) {
    this.tagName = String(tagName || 'div').toUpperCase();
    this.children = [];
    this.parentNode = null;
    this.attributes = new Map();
    this.dataset = new Proxy({}, {
      set: (target, prop, value) => {
        target[prop] = String(value);
        const attrName = 'data-' + String(prop).replace(/[A-Z]/g, (m) => '-' + m.toLowerCase());
        this.attributes.set(attrName, String(value));
        return true;
      },
      get: (target, prop) => target[prop]
    });
    this.style = {};
    this.listeners = new Map();
    this.className = '';
    this.id = '';
    this.title = '';
    this.src = '';
    this.alt = '';
    this.type = '';
    this.disabled = false;
    this._textContent = '';
    this._innerHTML = '';
    this.paused = false;
  }

  get classList() {
    const self = this;
    return {
      contains(cls) {
        return self.className.split(/\s+/).filter(Boolean).includes(cls);
      },
      add(cls) {
        const list = self.className.split(/\s+/).filter(Boolean);
        if (!list.includes(cls)) {
          list.push(cls);
          self.className = list.join(' ');
        }
      },
      remove(cls) {
        self.className = self.className.split(/\s+/).filter((c) => c && c !== cls).join(' ');
      }
    };
  }

  get textContent() {
    return this._textContent;
  }

  set textContent(val) {
    this._textContent = String(val ?? '');
  }

  get innerHTML() {
    return this._innerHTML;
  }

  set innerHTML(val) {
    this._innerHTML = String(val ?? '');
    this.children = [];
    if (this._innerHTML.includes('media-lightbox-topbar')) {
      this._buildLightboxSkeleton();
    }
  }

  _buildLightboxSkeleton() {
    const make = (tag, cls, attrs = {}) => {
      const el = new FakeElement(tag);
      el.className = cls;
      for (const [k, v] of Object.entries(attrs)) {
        el.setAttribute(k, v);
      }
      return el;
    };
    const topbar = make('div', 'media-lightbox-topbar');
    const meta = make('div', 'media-lightbox-meta');
    meta.appendChild(make('span', 'media-lightbox-kind-icon', { 'data-role': 'kind-icon' }));
    meta.appendChild(make('span', 'media-lightbox-filename', { 'data-role': 'filename' }));
    meta.appendChild(make('span', 'media-lightbox-counter', { 'data-role': 'counter' }));
    const actions = make('div', 'media-lightbox-actions');
    actions.appendChild(make('button', 'media-lightbox-action-btn', { 'data-action': 'browser' }));
    actions.appendChild(make('button', 'media-lightbox-action-btn', { 'data-action': 'app' }));
    actions.appendChild(make('button', 'media-lightbox-close-btn', { 'data-action': 'close' }));
    topbar.appendChild(meta);
    topbar.appendChild(actions);

    const stage = make('div', 'media-lightbox-stage', { 'data-role': 'stage' });
    stage.appendChild(make('button', 'media-lightbox-nav media-lightbox-prev', { 'data-action': 'prev' }));
    stage.appendChild(make('div', 'media-lightbox-viewport', { 'data-role': 'viewport' }));
    stage.appendChild(make('button', 'media-lightbox-nav media-lightbox-next', { 'data-action': 'next' }));

    const caption = make('div', 'media-lightbox-caption', { 'data-role': 'caption' });
    const strip = make('div', 'media-lightbox-strip', { 'data-role': 'strip' });

    this.appendChild(topbar);
    this.appendChild(stage);
    this.appendChild(caption);
    this.appendChild(strip);
  }

  setAttribute(name, value) {
    this.attributes.set(name, String(value));
    if (name.startsWith('data-')) {
      const camel = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
      this.dataset[camel] = String(value);
    }
  }

  getAttribute(name) {
    return this.attributes.has(name) ? this.attributes.get(name) : null;
  }

  appendChild(child) {
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  contains(target) {
    let cur = target;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }

  dispatchEvent(evt) {
    const fns = this.listeners.get(evt.type) || [];
    for (const fn of fns) fn(evt);
  }

  pause() {
    this.paused = true;
  }

  matches(selector) {
    return selector.split(',').some((part) => this._matchesSingle(part.trim()));
  }

  _matchesSingle(sel) {
    if (!sel) return false;
    const attrMatch = sel.match(/^([a-z0-9]*)?\[([^=\]]+)(?:="([^"]*)")?\]$/i);
    if (attrMatch) {
      const [, tag, attr, val] = attrMatch;
      if (tag && this.tagName !== tag.toUpperCase()) return false;
      if (!this.attributes.has(attr)) return false;
      return val === undefined ? true : this.attributes.get(attr) === val;
    }
    if (sel.startsWith('#')) {
      return this.id === sel.slice(1);
    }
    if (sel.startsWith('.')) {
      const classes = sel.split('.').filter(Boolean);
      return classes.every((c) => this.classList.contains(c));
    }
    return this.tagName === sel.toUpperCase();
  }

  closest(selector) {
    let cur = this;
    while (cur) {
      if (cur.matches(selector)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }

  querySelectorAll(selector) {
    const out = [];
    const walk = (node) => {
      for (const child of node.children) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null;
  }
}

function setupMockDom() {
  const body = new FakeElement('body');
  const docListeners = new Map();
  const openedUrls = [];

  globalThis.document = {
    body,
    createElement: (tag) => new FakeElement(tag),
    getElementById: (id) => {
      const walk = (node) => {
        if (node.id === id) return node;
        for (const c of node.children) {
          const found = walk(c);
          if (found) return found;
        }
        return null;
      };
      return walk(body);
    },
    addEventListener: (type, fn) => {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener: (type, fn) => {
      const arr = docListeners.get(type) || [];
      docListeners.set(type, arr.filter((f) => f !== fn));
    },
    dispatchKeydown: (key) => {
      const fns = (docListeners.get('keydown') || []).slice();
      const evt = { key, preventDefault() {}, stopPropagation() {} };
      for (const fn of fns) fn(evt);
    }
  };

  globalThis.window = {
    open: (url, target, features) => {
      openedUrls.push({ url, target, features });
      return null;
    }
  };

  return { body, docListeners, openedUrls };
}

function makeMediaCard({ kind, url, filePath, filename, caption = '', mimeType = '', session = null }) {
  const card = new FakeElement('div');
  card.className = 'chat-file-preview-card';
  card.dataset.lightboxMedia = 'true';
  card.dataset.lightboxKind = kind;
  card.dataset.lightboxUrl = url;
  card.dataset.lightboxPath = filePath;
  card.dataset.lightboxFilename = filename;
  card.dataset.lightboxCaption = caption;
  if (mimeType) card.dataset.lightboxMime = mimeType;
  card._lightboxSession = session;
  return card;
}

const {
  isSafeMediaUrl,
  collectMediaItemsFromScope,
  openMediaLightbox,
  openMediaLightboxFromElement,
  navigateMediaLightbox,
  closeMediaLightbox,
  getMediaLightboxState
} = await import('./media-lightbox.js');

test('isSafeMediaUrl allows relative API paths and http(s) URLs and rejects unsafe schemes', () => {
  assert.equal(isSafeMediaUrl('/v1/files/content?path=%2Ftmp%2Fa.png'), true);
  assert.equal(isSafeMediaUrl('https://example.com/shot.png'), true);
  assert.equal(isSafeMediaUrl('http://localhost:7777/v1/files/content?path=a.mp4'), true);
  assert.equal(isSafeMediaUrl('javascript:alert(1)'), false);
  assert.equal(isSafeMediaUrl('data:image/png;base64,abc'), false);
  assert.equal(isSafeMediaUrl('//evil.example/a.png'), false);
  assert.equal(isSafeMediaUrl(''), false);
});

test('collectMediaItemsFromScope gathers all images and videos across messages in a session', () => {
  const container = new FakeElement('div');
  container.className = 'chat-messages-container';

  const msg1 = new FakeElement('div');
  const card1 = makeMediaCard({
    kind: 'image',
    url: '/v1/files/content?path=%2Ftmp%2F1.png',
    filePath: '/tmp/1.png',
    filename: '1.png'
  });
  msg1.appendChild(card1);

  const msg2 = new FakeElement('div');
  const card2 = makeMediaCard({
    kind: 'video',
    url: '/v1/files/content?path=%2Ftmp%2Fdemo.mp4',
    filePath: '/tmp/demo.mp4',
    filename: 'demo.mp4',
    mimeType: 'video/mp4'
  });
  const card3 = makeMediaCard({
    kind: 'image',
    url: '/v1/files/content?path=%2Ftmp%2F2.png',
    filePath: '/tmp/2.png',
    filename: '2.png'
  });
  msg2.appendChild(card2);
  msg2.appendChild(card3);

  container.appendChild(msg1);
  container.appendChild(msg2);

  const res = collectMediaItemsFromScope(card2);
  assert.equal(res.items.length, 3);
  assert.equal(res.startIndex, 1);
  assert.deepEqual(res.items.map((i) => i.filename), ['1.png', 'demo.mp4', '2.png']);
  assert.deepEqual(res.items.map((i) => i.kind), ['image', 'video', 'image']);

  // File pill matching an existing card jumps to its index instead of duplicating
  const pill = new FakeElement('span');
  msg1.appendChild(pill);
  const pillRes = collectMediaItemsFromScope(pill, {
    kind: 'image',
    url: '/v1/files/content?path=%2Ftmp%2F2.png',
    filePath: '/tmp/2.png',
    filename: '2.png'
  });
  assert.equal(pillRes.items.length, 3);
  assert.equal(pillRes.startIndex, 2);

  // Unrendered attachment pill appends alongside session media
  const extraRes = collectMediaItemsFromScope(pill, {
    kind: 'image',
    url: '/v1/files/content?path=%2Ftmp%2Fextra.png',
    filePath: '/tmp/extra.png',
    filename: 'extra.png'
  });
  assert.equal(extraRes.items.length, 4);
  assert.equal(extraRes.startIndex, 3);
});

test('media lightbox navigates across images and videos, supports keyboard controls, and triggers external actions', () => {
  const { body, docListeners, openedUrls } = setupMockDom();
  const appCalls = [];
  const session = { id: 'sess-1', host: 'local' };

  const container = new FakeElement('div');
  container.className = 'chat-messages-container';
  const card1 = makeMediaCard({
    kind: 'image',
    url: '/v1/files/content?path=%2Ftmp%2Fshot1.png',
    filePath: '/tmp/shot1.png',
    filename: 'shot1.png',
    caption: 'Login screen',
    session
  });
  const card2 = makeMediaCard({
    kind: 'video',
    url: '/v1/files/content?path=%2Ftmp%2Frun.mp4',
    filePath: '/tmp/run.mp4',
    filename: 'run.mp4',
    mimeType: 'video/mp4',
    session
  });
  container.appendChild(card1);
  container.appendChild(card2);

  const opened = openMediaLightboxFromElement(card1, null, (path, sess, app) => {
    appCalls.push({ path, sess, app });
  });
  assert.equal(opened, true);

  const overlay = document.getElementById('mediaLightboxOverlay');
  assert.ok(overlay);
  assert.equal(overlay.style.display, 'flex');
  assert.equal(getMediaLightboxState().index, 0);
  assert.equal(overlay.querySelector('[data-role="counter"]').textContent, '1 / 2');
  assert.equal(overlay.querySelector('[data-role="filename"]').textContent, 'shot1.png');
  assert.equal(overlay.querySelector('[data-role="caption"]').textContent, 'Login screen');
  assert.equal(overlay.querySelector('button[data-action="prev"]').disabled, true);
  assert.equal(overlay.querySelector('button[data-action="next"]').disabled, false);
  assert.ok(overlay.querySelector('img'));

  // Open in Browser & Open in Preview for image
  overlay.dispatchEvent({
    type: 'click',
    target: overlay.querySelector('button[data-action="browser"]'),
    stopPropagation() {}
  });
  assert.equal(openedUrls.length, 1);
  assert.equal(openedUrls[0].url, '/v1/files/content?path=%2Ftmp%2Fshot1.png');
  assert.equal(openedUrls[0].features, 'noopener,noreferrer');

  overlay.dispatchEvent({
    type: 'click',
    target: overlay.querySelector('button[data-action="app"]'),
    stopPropagation() {}
  });
  assert.deepEqual(appCalls[0], { path: '/tmp/shot1.png', sess: session, app: 'preview' });

  // ArrowRight navigates to video
  document.dispatchKeydown('ArrowRight');
  assert.equal(getMediaLightboxState().index, 1);
  assert.equal(overlay.querySelector('[data-role="counter"]').textContent, '2 / 2');
  assert.equal(overlay.querySelector('button[data-action="next"]').disabled, true);
  assert.equal(overlay.querySelector('button[data-action="app"]').textContent, 'Open in App');
  const videoEl = overlay.querySelector('video');
  assert.ok(videoEl, 'Expected video element when navigating to video item');

  // Open in App for video uses 'default'
  overlay.dispatchEvent({
    type: 'click',
    target: overlay.querySelector('button[data-action="app"]'),
    stopPropagation() {}
  });
  assert.deepEqual(appCalls[1], { path: '/tmp/run.mp4', sess: session, app: 'default' });

  // Escape closes lightbox, pauses video, and cleans up keydown listener
  document.dispatchKeydown('Escape');
  assert.equal(videoEl.paused, true);
  assert.equal(getMediaLightboxState().isOpen, false);
  assert.equal((docListeners.get('keydown') || []).length, 0);
  assert.ok(body.contains(overlay));
});

test('collectMediaItemsFromScope matches doc viewer, transcript viewer, and deliverable modal scopes', () => {
  const scopeConfigs = [
    { name: '.doc-viewer-container', setup: (el) => { el.className = 'doc-viewer-container'; } },
    { name: '.transcript-viewer-container', setup: (el) => { el.className = 'transcript-viewer-container'; } },
    { name: '#mDeliverableMarkdownBody', setup: (el) => { el.id = 'mDeliverableMarkdownBody'; el.className = 'markdown-body'; } }
  ];

  for (const cfg of scopeConfigs) {
    const scopeEl = new FakeElement('div');
    cfg.setup(scopeEl);

    const card1 = makeMediaCard({
      kind: 'image',
      url: '/v1/files/content?path=%2Ftmp%2Fa.webp',
      filePath: '/tmp/a.webp',
      filename: 'a.webp'
    });
    const card2 = makeMediaCard({
      kind: 'image',
      url: '/v1/files/content?path=%2Ftmp%2Fb.webp',
      filePath: '/tmp/b.webp',
      filename: 'b.webp'
    });
    scopeEl.appendChild(card1);
    scopeEl.appendChild(card2);

    const res = collectMediaItemsFromScope(card2);
    assert.equal(res.items.length, 2, `Expected 2 items inside ${cfg.name}`);
    assert.equal(res.startIndex, 1, `Expected startIndex 1 inside ${cfg.name}`);
    assert.deepEqual(res.items.map((i) => i.filename), ['a.webp', 'b.webp']);
  }
});
