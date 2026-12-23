import test from 'node:test';
import assert from 'node:assert/strict';

class MockEl {
  constructor(tag = 'div') {
    this.tagName = String(tag).toUpperCase();
    this.id = '';
    this.className = '';
    this.style = {};
    this.dataset = {};
    this.attributes = new Map();
    this.children = [];
    this.parentNode = null;
    this.listeners = new Map();
    this._innerHTML = '';
    this._textContent = '';
  }

  get classList() {
    const self = this;
    return {
      contains(c) { return self.className.split(/\s+/).filter(Boolean).includes(c); },
      add(c) {
        const list = self.className.split(/\s+/).filter(Boolean);
        if (!list.includes(c)) { list.push(c); self.className = list.join(' '); }
      },
      remove(c) { self.className = self.className.split(/\s+/).filter(x => x && x !== c).join(' '); }
    };
  }

  get nextSibling() {
    if (!this.parentNode) return null;
    const idx = this.parentNode.children.indexOf(this);
    return idx >= 0 && idx + 1 < this.parentNode.children.length ? this.parentNode.children[idx + 1] : null;
  }

  get nextElementSibling() {
    return this.nextSibling;
  }

  get textContent() { return this._textContent; }
  set textContent(v) { this._textContent = String(v ?? ''); }

  get innerHTML() { return this._innerHTML; }
  set innerHTML(v) {
    this._innerHTML = String(v ?? '');
    this.children = [];
    // Parse simple <img src="..." alt="..."> tags for linkifyChatFiles verification
    const imgRegex = /<img\s+[^>]*src="([^"]+)"[^>]*>/gi;
    let m;
    while ((m = imgRegex.exec(this._innerHTML)) !== null) {
      const img = new MockEl('img');
      img.setAttribute('src', m[1]);
      const altMatch = m[0].match(/alt="([^"]*)"/i);
      if (altMatch) img.setAttribute('alt', altMatch[1]);
      this.appendChild(img);
    }
  }

  setAttribute(k, v) {
    this.attributes.set(k, String(v));
    if (k === 'id') this.id = String(v);
  }
  getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null; }

  appendChild(child) {
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  insertBefore(newNode, refNode) {
    newNode.parentNode = this;
    const idx = refNode ? this.children.indexOf(refNode) : -1;
    if (idx === -1) this.children.push(newNode);
    else this.children.splice(idx, 0, newNode);
    return newNode;
  }

  replaceChild(newNode, oldNode) {
    const idx = this.children.indexOf(oldNode);
    if (idx >= 0) {
      newNode.parentNode = this;
      oldNode.parentNode = null;
      this.children[idx] = newNode;
    }
    return oldNode;
  }

  replaceWith(newNode) {
    if (this.parentNode) this.parentNode.replaceChild(newNode, this);
  }

  closest() { return null; }

  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }

  matches(selector) {
    return selector.split(',').some(part => {
      const sel = part.trim();
      if (!sel) return false;
      if (sel.startsWith('#')) return this.id === sel.slice(1);
      if (sel.startsWith('.')) return this.classList.contains(sel.slice(1));
      return this.tagName === sel.toUpperCase();
    });
  }

  querySelectorAll(selector) {
    const out = [];
    const walk = (n) => {
      for (const c of n.children) {
        if (c.matches(selector)) out.push(c);
        walk(c);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null;
  }
}

const modalTitleEl = new MockEl('h3');
const modalBodyEl = new MockEl('div');
const modalFooterEl = new MockEl('div');
const modalOverlayEl = new MockEl('div');
const deliverableMdBodyEl = new MockEl('div');
deliverableMdBodyEl.id = 'mDeliverableMarkdownBody';
const closeBtnEl = new MockEl('button');
closeBtnEl.id = 'mBtnCloseDeliverableModal';

const elementsById = new Map([
  ['modalTitle', modalTitleEl],
  ['modalBody', modalBodyEl],
  ['modalFooter', modalFooterEl],
  ['modalOverlay', modalOverlayEl],
  ['mDeliverableMarkdownBody', deliverableMdBodyEl],
  ['mBtnCloseDeliverableModal', closeBtnEl]
]);

globalThis.window = globalThis;
globalThis.window.location = new URL('http://localhost:7777/');
globalThis.window.addEventListener = () => {};
globalThis.window.removeEventListener = () => {};
globalThis.window.marked = {
  parse: (md) => md.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, '<img src="$2" alt="$1" />')
};
globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.document = {
  body: new MockEl('body'),
  createElement: (tag) => new MockEl(tag),
  getElementById: (id) => elementsById.get(id) || null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: () => {}
};

const {
  getDeliverableCwd,
  isImageDeliverable,
  showDeliverableContentModal
} = await import('./tasks.js');

test('getDeliverableCwd extracts parent directory for POSIX, root, and Windows paths', () => {
  assert.equal(
    getDeliverableCwd('/Users/dev/repo/.worktrees/feat/docs/report.md'),
    '/Users/dev/repo/.worktrees/feat/docs'
  );
  assert.equal(getDeliverableCwd('/shot.webp'), '/');
  assert.equal(getDeliverableCwd('C:\\work\\shots\\ui.webp'), 'C:\\work\\shots');
  assert.equal(getDeliverableCwd('C:\\ui.webp'), 'C:\\');
  assert.equal(getDeliverableCwd('report.md'), '');
  assert.equal(getDeliverableCwd(''), '');
  assert.equal(getDeliverableCwd(null), '');
});

test('isImageDeliverable identifies local image deliverables and excludes URLs and non-images', () => {
  assert.equal(isImageDeliverable({ file_path: '/tmp/shot.webp', kind: 'artifact' }), true);
  assert.equal(isImageDeliverable({ file_path: '/tmp/shot.avif', kind: 'artifact' }), true);
  assert.equal(isImageDeliverable({ file_path: '/tmp/capture', kind: 'screenshot' }), true);
  assert.equal(isImageDeliverable({ file_path: '/tmp/shot.webp', url: 'https://example.com/shot.webp', kind: 'screenshot' }), false);
  assert.equal(isImageDeliverable({ file_path: '/tmp/spec.md', kind: 'plan' }), false);
  assert.equal(isImageDeliverable({ kind: 'screenshot' }), false);
});

test('showDeliverableContentModal derives worktree cwd from file_path and passes it to linkifyChatFiles', () => {
  deliverableMdBodyEl.innerHTML = '<img src="shots/after.webp" alt="After" />';

  showDeliverableContentModal({
    title: 'UI Verification',
    host: 'work-host',
    file_path: '/Users/dev/repo/.worktrees/fix-webp/docs/verify.md',
    content_md: '![After](shots/after.webp)'
  });

  const card = deliverableMdBodyEl.querySelector('.chat-file-preview-card');
  assert.ok(card, 'Expected relative WebP image inside deliverable modal to render preview card');
  assert.ok(
    card.dataset.lightboxUrl.includes('cwd=%2FUsers%2Fdev%2Frepo%2F.worktrees%2Ffix-webp%2Fdocs'),
    `Expected cwd query param in lightboxUrl, got: ${card.dataset.lightboxUrl}`
  );
  assert.ok(
    card.dataset.lightboxUrl.includes('host=work-host'),
    `Expected host query param in lightboxUrl, got: ${card.dataset.lightboxUrl}`
  );
  assert.ok(
    modalFooterEl.innerHTML.includes('cwd=%2FUsers%2Fdev%2Frepo%2F.worktrees%2Ffix-webp%2Fdocs'),
    `Expected cwd query param in external link button, got: ${modalFooterEl.innerHTML}`
  );
});
