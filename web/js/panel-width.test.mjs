import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import vm from 'node:vm';
import {
  SIDEBAR_WIDTH_STORAGE_KEY,
  SIDEBAR_MIN_WIDTH,
  SIDEBAR_MAX_WIDTH,
  clampSidebarWidth,
  loadStoredSidebarWidth,
  saveStoredSidebarWidth,
  restoreSidebarWidth
} from './panel-width.js';

function createMockStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  const setCalls = [];
  return {
    setCalls,
    getItem(key) {
      return map.has(key) ? map.get(key) : null;
    },
    setItem(key, val) {
      setCalls.push([key, val]);
      map.set(key, String(val));
    }
  };
}

function createMockRoot() {
  const props = new Map();
  return {
    props,
    dataset: {},
    style: {
      setProperty(name, value) {
        props.set(name, value);
      }
    }
  };
}

test('clampSidebarWidth validates, rounds, and clamps within bounds', () => {
  assert.equal(SIDEBAR_WIDTH_STORAGE_KEY, 'ackbar_sidebar_width');
  assert.equal(SIDEBAR_MIN_WIDTH, 220);
  assert.equal(SIDEBAR_MAX_WIDTH, 600);

  assert.equal(clampSidebarWidth(320), 320);
  assert.equal(clampSidebarWidth('410'), 410);
  assert.equal(clampSidebarWidth(' 275.6 '), 276);
  assert.equal(clampSidebarWidth(349.4), 349);

  assert.equal(clampSidebarWidth(1), 220);
  assert.equal(clampSidebarWidth(150), 220);
  assert.equal(clampSidebarWidth('219'), 220);
  assert.equal(clampSidebarWidth(601), 600);
  assert.equal(clampSidebarWidth(1200), 600);
  assert.equal(clampSidebarWidth('999'), 600);

  for (const invalid of [null, undefined, '', '   ', 'abc', '300px', NaN, Infinity, -Infinity, 0, -10, '0', '-50', false, true, {}]) {
    assert.equal(clampSidebarWidth(invalid), null, `expected null for ${String(invalid)}`);
  }
});

test('loadStoredSidebarWidth and saveStoredSidebarWidth handle valid, corrupt, and throwing storage', () => {
  const storage = createMockStorage();
  assert.equal(loadStoredSidebarWidth(storage), null);

  assert.equal(saveStoredSidebarWidth(385.6, storage), 386);
  assert.deepEqual(storage.setCalls, [[SIDEBAR_WIDTH_STORAGE_KEY, '386']]);
  assert.equal(loadStoredSidebarWidth(storage), 386);

  assert.equal(saveStoredSidebarWidth(100, storage), 220);
  assert.equal(loadStoredSidebarWidth(storage), 220);

  assert.equal(saveStoredSidebarWidth(900, storage), 600);
  assert.equal(loadStoredSidebarWidth(storage), 600);

  assert.equal(saveStoredSidebarWidth('not-a-number', storage), null);
  assert.equal(saveStoredSidebarWidth(0, storage), null);
  assert.equal(loadStoredSidebarWidth(storage), 600);

  const corruptStorage = createMockStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: 'corrupt' });
  assert.equal(loadStoredSidebarWidth(corruptStorage), null);

  const throwingStorage = {
    getItem() {
      throw new Error('blocked');
    },
    setItem() {
      throw new Error('quota exceeded');
    }
  };
  assert.equal(loadStoredSidebarWidth(throwingStorage), null);
  assert.equal(saveStoredSidebarWidth(350, throwingStorage), 350);
  assert.equal(loadStoredSidebarWidth(null), null);
  assert.equal(saveStoredSidebarWidth(350, null), 350);
});

test('restoreSidebarWidth applies panel style and root CSS variable when stored width is valid', () => {
  const storage = createMockStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: '420' });
  const panelEl = { style: {} };
  const rootEl = createMockRoot();

  const restored = restoreSidebarWidth(panelEl, storage, rootEl);
  assert.equal(restored, 420);
  assert.equal(panelEl.style.width, '420px');
  assert.equal(rootEl.props.get('--sidebar-width'), '420px');

  const emptyStorage = createMockStorage();
  const untouchedPanel = { style: {} };
  const untouchedRoot = createMockRoot();
  assert.equal(restoreSidebarWidth(untouchedPanel, emptyStorage, untouchedRoot), null);
  assert.equal(untouchedPanel.style.width, undefined);
  assert.equal(untouchedRoot.props.has('--sidebar-width'), false);

  const corruptStorage = createMockStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: 'NaN' });
  assert.equal(restoreSidebarWidth(untouchedPanel, corruptStorage, untouchedRoot), null);
  assert.equal(untouchedPanel.style.width, undefined);
  assert.equal(untouchedRoot.props.has('--sidebar-width'), false);

  assert.equal(restoreSidebarWidth(null, storage, rootEl), 420);
  assert.equal(rootEl.props.get('--sidebar-width'), '420px');
});

test('index.html inline head script restores --sidebar-width before style.css loads', async () => {
  const html = await fs.readFile(new URL('../index.html', import.meta.url), 'utf8');
  const scriptMatch = html.match(/<head>[\s\S]*?<script>([\s\S]*?)<\/script>[\s\S]*?<link rel="stylesheet" href="\/style\.css">/);
  assert.ok(scriptMatch, 'expected inline head script before style.css');

  const root = createMockRoot();
  const metaTag = { content: '', setAttribute(attr, val) { if (attr === 'content') this.content = val; } };
  const doc = {
    documentElement: root,
    querySelector: (sel) => (sel === 'meta[name="theme-color"]' ? metaTag : null)
  };

  vm.runInNewContext(scriptMatch[1], {
    document: doc,
    localStorage: createMockStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: '444' })
  });
  assert.equal(root.props.get('--sidebar-width'), '444px');

  const clampedRoot = createMockRoot();
  vm.runInNewContext(scriptMatch[1], {
    document: { documentElement: clampedRoot, querySelector: () => null },
    localStorage: createMockStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: '999' })
  });
  assert.equal(clampedRoot.props.get('--sidebar-width'), '600px');

  const invalidRoot = createMockRoot();
  vm.runInNewContext(scriptMatch[1], {
    document: { documentElement: invalidRoot, querySelector: () => null },
    localStorage: createMockStorage({ [SIDEBAR_WIDTH_STORAGE_KEY]: 'bad' })
  });
  assert.equal(invalidRoot.props.has('--sidebar-width'), false);
});

test('panel-width helpers catch SecurityError when globalThis.localStorage getter throws', () => {
  const originalDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    get() {
      throw new Error('SecurityError');
    }
  });
  try {
    const panelEl = { style: {} };
    assert.equal(loadStoredSidebarWidth(), null);
    assert.equal(saveStoredSidebarWidth(350), 350);
    assert.equal(restoreSidebarWidth(panelEl), null);
    assert.equal(panelEl.style.width, undefined);
  } finally {
    if (originalDescriptor) {
      Object.defineProperty(globalThis, 'localStorage', originalDescriptor);
    } else {
      delete globalThis.localStorage;
    }
  }
});
