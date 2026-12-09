import test from 'node:test';
import assert from 'node:assert/strict';
import {
  filterAndSortNotes,
  splitChecklistItems,
  convertNoteKind,
  reorderChecklistItems,
  generateClientNoteId
} from './notes-logic.js';

test('filterAndSortNotes orders pinned first then updated_at desc and filters by archive/query', () => {
  const sample = [
    { id: '1', title: 'Older', body: 'alpha', pinned: false, archived: false, updated_at: '2026-12-05T01:00:00Z' },
    { id: '2', title: 'Pinned', body: 'beta', pinned: true, archived: false, updated_at: '2026-12-05T00:30:00Z' },
    { id: '3', title: 'Newer', body: 'gamma', pinned: false, archived: false, updated_at: '2026-12-05T02:00:00Z' },
    { id: '4', title: 'Archived', body: 'alpha', pinned: false, archived: true, updated_at: '2026-12-05T03:00:00Z' },
    { id: '5', title: 'Checklist', kind: 'checklist', items: [{ id: 'i1', text: 'macmini tunnel', checked: false }], pinned: false, archived: false, updated_at: '2026-12-05T01:30:00Z' }
  ];

  const active = filterAndSortNotes(sample, { archived: false });
  assert.deepEqual(active.map(n => n.id), ['2', '3', '5', '1']);

  const archived = filterAndSortNotes(sample, { archived: true });
  assert.deepEqual(archived.map(n => n.id), ['4']);

  const matchedItem = filterAndSortNotes(sample, { archived: false, query: 'TUNNEL' });
  assert.deepEqual(matchedItem.map(n => n.id), ['5']);
});

test('splitChecklistItems separates open and completed items', () => {
  const { open, completed } = splitChecklistItems([
    { id: 'a', text: 'One', checked: false },
    { id: 'b', text: 'Two', checked: true },
    { id: 'c', text: 'Three', checked: false }
  ]);
  assert.deepEqual(open.map(i => i.id), ['a', 'c']);
  assert.deepEqual(completed.map(i => i.id), ['b']);
});

test('convertNoteKind converts text to checklist and back', () => {
  const textNote = { id: 'n1', title: 'T', kind: 'text', body: 'First\n\nSecond', items: [] };
  const asList = convertNoteKind(textNote, 'checklist');
  assert.equal(asList.kind, 'checklist');
  assert.equal(asList.items.length, 2);
  assert.equal(asList.items[0].text, 'First');
  assert.equal(asList.items[1].text, 'Second');

  const backToText = convertNoteKind(asList, 'text');
  assert.equal(backToText.kind, 'text');
  assert.equal(backToText.body, 'First\nSecond');
  assert.equal(backToText.items.length, 0);
});

test('reorderChecklistItems moves item and normalizes order', () => {
  const items = [
    { id: 'a', text: 'A', order: 0 },
    { id: 'b', text: 'B', order: 1 },
    { id: 'c', text: 'C', order: 2 }
  ];
  const moved = reorderChecklistItems(items, 2, 0);
  assert.deepEqual(moved.map(i => `${i.id}:${i.order}`), ['c:0', 'a:1', 'b:2']);
});

test('generateClientNoteId returns UUIDv4 format', () => {
  const id = generateClientNoteId();
  assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i);
});

test('filterAndSortNotes filters by workspaceId when provided', () => {
  const sample = [
    { id: '1', title: 'Personal note', workspace_id: 'ws_personal', pinned: false, archived: false, updated_at: '2026-12-05T01:00:00Z' },
    { id: '2', title: 'Work note', workspace_id: 'ws_work', pinned: true, archived: false, updated_at: '2026-12-05T02:00:00Z' },
    { id: '3', title: 'Unassigned note', workspace_id: '', pinned: false, archived: false, updated_at: '2026-12-05T03:00:00Z' },
    { id: '4', title: 'Archived work', workspace_id: 'ws_work', pinned: false, archived: true, updated_at: '2026-12-05T04:00:00Z' }
  ];

  const personal = filterAndSortNotes(sample, { archived: false, workspaceId: 'ws_personal' });
  assert.deepEqual(personal.map(n => n.id), ['1']);

  const work = filterAndSortNotes(sample, { archived: false, workspaceId: 'ws_work' });
  assert.deepEqual(work.map(n => n.id), ['2']);

  const workArchived = filterAndSortNotes(sample, { archived: true, workspaceId: 'ws_work' });
  assert.deepEqual(workArchived.map(n => n.id), ['4']);

  const allActive = filterAndSortNotes(sample, { archived: false, workspaceId: '' });
  assert.deepEqual(allActive.map(n => n.id), ['2', '3', '1']);
});

class MiniClassList {
  constructor(el) {
    this.el = el;
    this.set = new Set();
  }
  add(...classes) {
    for (const c of classes) if (c) this.set.add(c);
    this.el._className = Array.from(this.set).join(' ');
  }
  remove(...classes) {
    for (const c of classes) this.set.delete(c);
    this.el._className = Array.from(this.set).join(' ');
  }
  contains(c) {
    return this.set.has(c);
  }
  toggle(c, force) {
    if (force !== undefined) {
      if (force) this.add(c);
      else this.remove(c);
      return force;
    }
    if (this.contains(c)) {
      this.remove(c);
      return false;
    }
    this.add(c);
    return true;
  }
}

class MiniElement {
  constructor(tagName = 'div', id = '') {
    this.tagName = tagName.toUpperCase();
    this.id = id;
    this._className = '';
    this.classList = new MiniClassList(this);
    this.dataset = {};
    this.style = {};
    this.children = [];
    this.parentNode = null;
    this._innerHTML = '';
    this._textContent = '';
    this.listeners = new Map();
    this.offsetWidth = 0;
    this.offsetHeight = 0;
    this.open = false;
    this.value = '';
    this.disabled = false;
    this.tabIndex = -1;
    this.title = '';
    this.type = '';
    this.checked = false;
    this.attributes = new Map();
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
  get innerHTML() {
    return this._innerHTML;
  }
  set innerHTML(val) {
    this._innerHTML = val || '';
  }
  get textContent() {
    return this._textContent;
  }
  set textContent(val) {
    this._textContent = String(val ?? '');
  }
  setAttribute(k, v) {
    this.attributes.set(k, String(v));
  }
  getAttribute(k) {
    return this.attributes.get(k) ?? null;
  }
  appendChild(child) {
    if (!child) return child;
    if (child.parentNode && child.parentNode !== this) {
      child.parentNode.removeChild(child);
    }
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) {
      this.children.splice(idx, 1);
      child.parentNode = null;
    }
    return child;
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n) this.appendChild(n);
    }
  }
  replaceChildren(...nodes) {
    for (const c of this.children) c.parentNode = null;
    this.children = [];
    this.append(...nodes);
  }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }
  dispatchEvent(evt) {
    const type = evt?.type;
    if (!type) return;
    const list = this.listeners.get(type) || [];
    for (const fn of [...list]) {
      fn({
        target: this,
        currentTarget: this,
        preventDefault() {},
        stopPropagation() {},
        ...evt
      });
    }
  }
  async click() {
    const list = this.listeners.get('click') || [];
    for (const fn of [...list]) {
      await fn({
        target: this,
        currentTarget: this,
        preventDefault() {},
        stopPropagation() {}
      });
    }
  }
  querySelectorAll() {
    return [];
  }
  querySelector() {
    return null;
  }
  contains(node) {
    let cur = node;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  showModal() {
    this.open = true;
  }
  close() {
    this.open = false;
    this.dispatchEvent({ type: 'close' });
  }
}

const domIds = [
  'contextMenu',
  'groupContextMenu',
  'tabContextMenu',
  'noteContextMenu',
  'ncmItemDelete',
  'notesView',
  'notesErrorBanner',
  'notesErrorText',
  'notesOfflineBanner',
  'notesSkeletonGrid',
  'notesEmptyState',
  'notesGridContent',
  'notesPinnedSection',
  'notesOthersLabel',
  'notesPinnedGrid',
  'notesOthersGrid',
  'notesActiveCount',
  'notesArchivedCount',
  'notesEmptyTitle',
  'notesEmptyDesc',
  'notesEmptyActionBtn',
  'noteEditModal',
  'noteModalError',
  'noteModalTitle',
  'noteModalBody',
  'noteModalChecklist',
  'noteModalPinBtn',
  'noteModalKindBtn',
  'noteModalArchiveBtn',
  'noteModalWorkspace',
  'noteModalDeleteBtn'
];

const domById = new Map();
for (const id of domIds) {
  domById.set(id, new MiniElement(id === 'noteEditModal' ? 'dialog' : 'div', id));
}

if (!globalThis.window) globalThis.window = globalThis;
globalThis.window.innerWidth = 1000;
globalThis.window.innerHeight = 800;
globalThis.window.location = new URL('http://localhost:7777/');
globalThis.window.addEventListener = globalThis.window.addEventListener || (() => {});
globalThis.window.removeEventListener = globalThis.window.removeEventListener || (() => {});
globalThis.window.requestAnimationFrame = globalThis.window.requestAnimationFrame || ((fn) => setTimeout(fn, 0));
globalThis.window.cancelAnimationFrame = globalThis.window.cancelAnimationFrame || ((id) => clearTimeout(id));
globalThis.window.open = globalThis.window.open || (() => null);

globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
if (!globalThis.navigator) {
  globalThis.navigator = { onLine: true };
}

const bodyEl = new MiniElement('body');
globalThis.document = {
  body: bodyEl,
  createElement: (tag) => new MiniElement(tag),
  getElementById: (id) => domById.get(id) || null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: () => {},
  removeEventListener: () => {}
};

const { state, el } = await import('./state.js');
const {
  showContextMenu,
  showGroupContextMenu,
  showTabContextMenu,
  showChatFileContextMenu,
  showNoteContextMenu,
  hideNoteContextMenu
} = await import('./context-menu.js');
const { initNotes, refreshNotes, setNotesOffline } = await import('./notes.js');

initNotes();

test('showNoteContextMenu clamps to viewport, manages state, and hides other menus', () => {
  const menu = el.noteContextMenu;
  menu.offsetWidth = 180;
  menu.offsetHeight = 48;
  window.innerWidth = 800;
  window.innerHeight = 600;

  el.contextMenu.style.display = 'block';
  el.groupContextMenu.style.display = 'block';
  el.tabContextMenu.style.display = 'block';
  state.contextMenuSession = { id: 's1' };
  state.contextMenuGroupPath = 'g1';
  state.contextMenuTabId = 't1';

  const pill = new MiniElement('span');
  pill.getBoundingClientRect = () => ({ left: 10, bottom: 20, top: 10, right: 100 });
  showChatFileContextMenu(pill, '/tmp/test.txt', { id: 's1', host: 'local' }, 50, 50);
  const fileMenu = bodyEl.children.find(c => c.id === 'chatFileContextMenu');
  assert.equal(fileMenu.style.display, 'block');

  const note = { id: 'note-1', title: 'Test Note' };
  showNoteContextMenu(790, 590, note);

  assert.equal(state.contextMenuNote, note);
  assert.equal(menu.style.display, 'block');
  assert.equal(menu.style.visibility, 'visible');
  assert.equal(menu.style.left, `${800 - 180 - 10}px`);
  assert.equal(menu.style.top, `${600 - 48 - 10}px`);
  assert.equal(el.contextMenu.style.display, 'none');
  assert.equal(el.groupContextMenu.style.display, 'none');
  assert.equal(el.tabContextMenu.style.display, 'none');
  assert.equal(fileMenu.style.display, 'none');
  assert.equal(state.contextMenuSession, null);
  assert.equal(state.contextMenuGroupPath, null);
  assert.equal(state.contextMenuTabId, null);

  // Clamps coordinates below minimum 10
  showNoteContextMenu(-20, 3, note);
  assert.equal(menu.style.left, '10px');
  assert.equal(menu.style.top, '10px');

  // Clamps to min 10 even on tiny viewports
  window.innerWidth = 100;
  window.innerHeight = 40;
  showNoteContextMenu(90, 35, note);
  assert.equal(menu.style.left, '10px');
  assert.equal(menu.style.top, '10px');
  window.innerWidth = 1000;
  window.innerHeight = 800;

  hideNoteContextMenu();
  assert.equal(menu.style.display, 'none');
  assert.equal(state.contextMenuNote, null);
});

test('other context menus hide noteContextMenu when opened', () => {
  const note = { id: 'note-2', title: 'Mutual Hide' };
  const menu = el.noteContextMenu;

  showNoteContextMenu(40, 40, note);
  assert.equal(menu.style.display, 'block');
  assert.equal(state.contextMenuNote, note);

  showContextMenu(100, 100, { id: 's1', archived: false });
  assert.equal(menu.style.display, 'none');
  assert.equal(state.contextMenuNote, null);

  showNoteContextMenu(40, 40, note);
  showGroupContextMenu(100, 100, 'proj/sub');
  assert.equal(menu.style.display, 'none');
  assert.equal(state.contextMenuNote, null);

  showNoteContextMenu(40, 40, note);
  showTabContextMenu(100, 100, 'tab-1');
  assert.equal(menu.style.display, 'none');
  assert.equal(state.contextMenuNote, null);

  showNoteContextMenu(40, 40, note);
  const pill = new MiniElement('span');
  pill.getBoundingClientRect = () => ({ left: 10, bottom: 20, top: 10, right: 100 });
  showChatFileContextMenu(pill, '/tmp/file.md', { id: 's1', host: 'local' }, 20, 20);
  assert.equal(menu.style.display, 'none');
  assert.equal(state.contextMenuNote, null);
});

test('note card right-click deletes note, guards offline, and closes open modal for deleted note', async () => {
  const prevFetch = globalThis.fetch;
  const fetchCalls = [];
  let notesFixture = [
    { id: 'n-del-1', title: 'Delete Me', body: 'first', kind: 'text', pinned: false, archived: false, updated_at: '2026-12-09T01:00:00Z' },
    { id: 'n-keep-2', title: 'Keep Me', body: 'second', kind: 'text', pinned: false, archived: false, updated_at: '2026-12-09T02:00:00Z' }
  ];

  globalThis.fetch = async (url, opts = {}) => {
    fetchCalls.push({ url, method: opts.method || 'GET' });
    if ((opts.method || 'GET') === 'DELETE') {
      const id = decodeURIComponent(String(url).split('id=')[1] || '');
      notesFixture = notesFixture.filter(n => n.id !== id);
      return { ok: true, json: async () => ({ deleted: id }) };
    }
    return { ok: true, json: async () => notesFixture };
  };

  try {
    setNotesOffline(false);
    await refreshNotes();

    const othersGrid = domById.get('notesOthersGrid');
    assert.equal(othersGrid.children.length, 2);

    // Open modal for n-del-1 first, then delete via context menu
    const card1 = othersGrid.children.find(c => c.getAttribute('aria-label') === 'Edit note Delete Me');
    assert.ok(card1);
    await card1.click();
    const modal = domById.get('noteEditModal');
    assert.equal(modal.open, true);

    let prevented = false;
    let stopped = false;
    card1.dispatchEvent({
      type: 'contextmenu',
      clientX: 120,
      clientY: 140,
      preventDefault() { prevented = true; },
      stopPropagation() { stopped = true; }
    });
    assert.equal(prevented, true);
    assert.equal(stopped, true);
    assert.equal(el.noteContextMenu.style.display, 'block');
    assert.equal(state.contextMenuNote.id, 'n-del-1');

    // Offline guard prevents DELETE call
    setNotesOffline(true);
    await domById.get('ncmItemDelete').click();
    assert.equal(el.noteContextMenu.style.display, 'none');
    assert.equal(fetchCalls.some(c => c.method === 'DELETE'), false);
    assert.equal(othersGrid.children.length, 2);
    assert.equal(modal.open, true);

    // Back online: delete succeeds and closes modal for deleted note
    setNotesOffline(false);
    await refreshNotes();
    const freshCard1 = othersGrid.children.find(c => c.getAttribute('aria-label') === 'Edit note Delete Me');
    freshCard1.dispatchEvent({
      type: 'contextmenu',
      clientX: 150,
      clientY: 160,
      preventDefault() {},
      stopPropagation() {}
    });
    await domById.get('ncmItemDelete').click();

    assert.equal(el.noteContextMenu.style.display, 'none');
    assert.equal(state.contextMenuNote, null);
    assert.equal(fetchCalls.some(c => c.method === 'DELETE' && c.url === '/v1/notes?id=n-del-1'), true);
    assert.equal(modal.open, false);
    assert.equal(othersGrid.children.length, 1);
    assert.equal(othersGrid.children[0].getAttribute('aria-label'), 'Edit note Keep Me');

    // Delete failure surfaces error banner and keeps note
    globalThis.fetch = async (url, opts = {}) => {
      if ((opts.method || 'GET') === 'DELETE') {
        return { ok: false, status: 500, text: async () => 'server exploded' };
      }
      return { ok: true, json: async () => notesFixture };
    };
    const keepCard = othersGrid.children[0];
    keepCard.dispatchEvent({
      type: 'contextmenu',
      clientX: 60,
      clientY: 70,
      preventDefault() {},
      stopPropagation() {}
    });
    await domById.get('ncmItemDelete').click();
    assert.equal(domById.get('notesErrorText').textContent, 'server exploded');
    assert.equal(othersGrid.children.length, 1);
  } finally {
    setNotesOffline(false);
    globalThis.fetch = prevFetch;
  }
});
