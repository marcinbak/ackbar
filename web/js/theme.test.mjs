import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import vm from 'node:vm';
import {
  THEME_STORAGE_KEY,
  DEFAULT_THEME_ID,
  THEMES,
  resolveThemeId,
  getStoredThemeId,
  getActiveThemeId,
  applyTheme
} from './theme.js';

function createMockDoc(initialTheme = '') {
  const metaTag = {
    name: 'theme-color',
    content: '#121316',
    setAttribute(attr, val) {
      if (attr === 'content') this.content = val;
    }
  };
  const root = {
    dataset: initialTheme ? { theme: initialTheme } : {},
    style: {}
  };
  return {
    documentElement: root,
    metaTag,
    querySelector(selector) {
      return selector === 'meta[name="theme-color"]' ? metaTag : null;
    }
  };
}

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

test('THEMES defines the 3 ordered presets with expected metadata and swatches', () => {
  assert.equal(THEME_STORAGE_KEY, 'ackbar.web_theme');
  assert.equal(DEFAULT_THEME_ID, 'warm-dark');
  assert.equal(Array.isArray(THEMES), true);
  assert.deepEqual(
    THEMES.map(t => t.id),
    ['warm-dark', 'paper-light', 'high-contrast-dark']
  );

  assert.deepEqual(THEMES[0], {
    id: 'warm-dark',
    label: 'Warm Dark',
    subtitle: 'Soft charcoal · 15px readable sans',
    colorScheme: 'dark',
    metaThemeColor: '#17191e',
    swatches: { bg: '#17191e', surface: '#1f2229', text: '#d8dce3', accent: '#7dd3fc' }
  });

  assert.deepEqual(THEMES[1], {
    id: 'paper-light',
    label: 'Warm Light (Paper)',
    subtitle: 'Daylight paper · 15px readable sans',
    colorScheme: 'light',
    metaThemeColor: '#ece9e1',
    swatches: { bg: '#f6f4ef', surface: '#ffffff', text: '#242629', accent: '#0369a1' }
  });

  assert.deepEqual(THEMES[2], {
    id: 'high-contrast-dark',
    label: 'High-Contrast Dark',
    subtitle: 'Classic Ackbar · 13.5px compact',
    colorScheme: 'dark',
    metaThemeColor: '#121316',
    swatches: { bg: '#0e1015', surface: '#181c24', text: '#e2e8f0', accent: '#06b6d4' }
  });
});

test('resolveThemeId accepts valid presets and falls back to warm-dark for invalid or XSS strings', () => {
  assert.equal(resolveThemeId('warm-dark'), 'warm-dark');
  assert.equal(resolveThemeId('paper-light'), 'paper-light');
  assert.equal(resolveThemeId('high-contrast-dark'), 'high-contrast-dark');

  for (const invalid of [
    '',
    ' ',
    'warm-dark ',
    'unknown',
    null,
    undefined,
    123,
    {},
    'toString',
    '__proto__',
    'constructor',
    '<script>alert(1)</script>',
    'paper-light" onmouseover="alert(1)'
  ]) {
    assert.equal(resolveThemeId(invalid), DEFAULT_THEME_ID);
  }
});

test('getStoredThemeId handles missing, valid, invalid, and throwing storage', () => {
  assert.equal(getStoredThemeId(null), DEFAULT_THEME_ID);
  assert.equal(getStoredThemeId(createMockStorage()), DEFAULT_THEME_ID);
  assert.equal(
    getStoredThemeId(createMockStorage({ [THEME_STORAGE_KEY]: 'paper-light' })),
    'paper-light'
  );
  assert.equal(
    getStoredThemeId(createMockStorage({ [THEME_STORAGE_KEY]: 'high-contrast-dark' })),
    'high-contrast-dark'
  );
  assert.equal(
    getStoredThemeId(createMockStorage({ [THEME_STORAGE_KEY]: '<script>xss</script>' })),
    DEFAULT_THEME_ID
  );

  const throwingStorage = {
    getItem() {
      throw new Error('SecurityError');
    }
  };
  assert.equal(getStoredThemeId(throwingStorage), DEFAULT_THEME_ID);
});

test('getActiveThemeId resolves document root dataset theme safely', () => {
  assert.equal(getActiveThemeId(null), DEFAULT_THEME_ID);
  assert.equal(getActiveThemeId(createMockDoc()), DEFAULT_THEME_ID);
  assert.equal(getActiveThemeId(createMockDoc('paper-light')), 'paper-light');
  assert.equal(getActiveThemeId(createMockDoc('invalid-theme')), DEFAULT_THEME_ID);
});

test('applyTheme updates DOM attributes, colorScheme, meta theme-color, and persists only when requested', () => {
  const doc = createMockDoc();
  const storage = createMockStorage();

  const appliedPreview = applyTheme('paper-light', { persist: false, doc, storage });
  assert.equal(appliedPreview, 'paper-light');
  assert.equal(doc.documentElement.dataset.theme, 'paper-light');
  assert.equal(doc.documentElement.style.colorScheme, 'light');
  assert.equal(doc.metaTag.content, '#ece9e1');
  assert.equal(storage.setCalls.length, 0);

  const appliedFallback = applyTheme('<img src=x onerror=alert(1)>', { persist: true, doc, storage });
  assert.equal(appliedFallback, 'warm-dark');
  assert.equal(doc.documentElement.dataset.theme, 'warm-dark');
  assert.equal(doc.documentElement.style.colorScheme, 'dark');
  assert.equal(doc.metaTag.content, '#17191e');
  assert.deepEqual(storage.setCalls, [[THEME_STORAGE_KEY, 'warm-dark']]);

  const appliedClassic = applyTheme('high-contrast-dark', { persist: true, doc, storage });
  assert.equal(appliedClassic, 'high-contrast-dark');
  assert.equal(doc.documentElement.dataset.theme, 'high-contrast-dark');
  assert.equal(doc.documentElement.style.colorScheme, 'dark');
  assert.equal(doc.metaTag.content, '#121316');
  assert.deepEqual(storage.setCalls, [
    [THEME_STORAGE_KEY, 'warm-dark'],
    [THEME_STORAGE_KEY, 'high-contrast-dark']
  ]);
});

test('applyTheme is safe in non-DOM environments and when storage throws on write', () => {
  const throwingStorage = {
    setItem() {
      throw new Error('QuotaExceededError');
    }
  };
  assert.equal(
    applyTheme('paper-light', { persist: true, doc: null, storage: throwingStorage }),
    'paper-light'
  );
});

test('index.html inline head script applies stored theme before style.css loads', async () => {
  const html = await fs.readFile(new URL('../index.html', import.meta.url), 'utf8');
  const styleLinkIdx = html.indexOf('<link rel="stylesheet" href="/style.css">');
  const scriptMatch = html.match(/<head>[\s\S]*?<script>([\s\S]*?)<\/script>[\s\S]*?<link rel="stylesheet" href="\/style\.css">/);
  assert.ok(styleLinkIdx > 0, 'expected style.css link in index.html');
  assert.ok(scriptMatch, 'expected inline theme script in <head> before style.css');

  const doc = createMockDoc();
  const storage = createMockStorage({ [THEME_STORAGE_KEY]: 'paper-light' });
  vm.runInNewContext(scriptMatch[1], {
    document: doc,
    localStorage: storage
  });
  assert.equal(doc.documentElement.dataset.theme, 'paper-light');
  assert.equal(doc.documentElement.style.colorScheme, 'light');
  assert.equal(doc.metaTag.content, '#ece9e1');

  const xssDoc = createMockDoc();
  const xssStorage = createMockStorage({ [THEME_STORAGE_KEY]: '"><script>alert(1)</script>' });
  vm.runInNewContext(scriptMatch[1], {
    document: xssDoc,
    localStorage: xssStorage
  });
  assert.equal(xssDoc.documentElement.dataset.theme, 'warm-dark');
  assert.equal(xssDoc.documentElement.style.colorScheme, 'dark');
  assert.equal(xssDoc.metaTag.content, '#17191e');
});

test('api.js fetchSettings/updateSettings and modals.js showSettingsModal preview, revert, and save theme', async () => {
  const storageMap = new Map();
  const mockStorage = {
    getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
    setItem: (k, v) => storageMap.set(k, String(v)),
    removeItem: (k) => storageMap.delete(k)
  };

  function makeNode(tag = 'div', id = '') {
    const classes = new Set();
    const attrs = new Map();
    const listeners = new Map();
    const node = {
      tagName: tag.toUpperCase(),
      id,
      value: '',
      checked: false,
      disabled: false,
      textContent: '',
      _innerHTML: '',
      style: {},
      dataset: {},
      classList: {
        add: (...cls) => cls.forEach(c => c && classes.add(c)),
        remove: (...cls) => cls.forEach(c => classes.delete(c)),
        toggle: (c, force) => {
          const on = force === undefined ? !classes.has(c) : Boolean(force);
          if (on) classes.add(c);
          else classes.delete(c);
          return on;
        },
        contains: (c) => classes.has(c)
      },
      setAttribute: (k, v) => {
        attrs.set(k, String(v));
        if (k === 'class') {
          classes.clear();
          String(v).split(/\s+/).filter(Boolean).forEach(c => classes.add(c));
        }
      },
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
      addEventListener: (type, fn) => {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchClick: async () => {
        for (const fn of listeners.get('click') || []) {
          await fn({ target: node, preventDefault() {}, stopPropagation() {} });
        }
      },
      querySelectorAll: () => [],
      querySelector: () => null
    };
    return node;
  }

  const staticIds = new Map([
    ['modalOverlay', makeNode('div', 'modalOverlay')],
    ['modalCard', makeNode('div', 'modalCard')],
    ['modalTitle', makeNode('h3', 'modalTitle')],
    ['modalBody', makeNode('div', 'modalBody')],
    ['modalFooter', makeNode('div', 'modalFooter')],
    ['modalCloseBtn', makeNode('button', 'modalCloseBtn')]
  ]);

  let dynamicIds = new Map();
  let presetCards = [];
  const metaTheme = {
    content: '#121316',
    setAttribute(attr, val) {
      if (attr === 'content') this.content = val;
    }
  };

  function indexModalHtml(html) {
    dynamicIds = new Map();
    presetCards = [];
    const cardRegex = /<button\b([^>]*class="[^"]*theme-preset-card[^"]*"[^>]*)>/g;
    let m;
    while ((m = cardRegex.exec(html)) !== null) {
      const attrsStr = m[1];
      const card = makeNode('button');
      const idAttr = attrsStr.match(/data-theme-id="([^"]*)"/);
      const pressedAttr = attrsStr.match(/aria-pressed="([^"]*)"/);
      const classAttr = attrsStr.match(/class="([^"]*)"/);
      if (classAttr) card.setAttribute('class', classAttr[1]);
      if (idAttr) card.setAttribute('data-theme-id', idAttr[1]);
      if (pressedAttr) card.setAttribute('aria-pressed', pressedAttr[1]);
      presetCards.push(card);
    }

    const elemRegex = /<(input|select|button)\b([^>]*\bid="([^"]+)"[^>]*)>/g;
    while ((m = elemRegex.exec(html)) !== null) {
      const tag = m[1];
      const attrsStr = m[2];
      const id = m[3];
      const elNode = makeNode(tag, id);
      const valMatch = attrsStr.match(/\bvalue="([^"]*)"/);
      if (valMatch) elNode.value = valMatch[1];
      if (/\bchecked\b/.test(attrsStr)) elNode.checked = true;
      dynamicIds.set(id, elNode);
    }
  }

  const modalBody = staticIds.get('modalBody');
  const modalFooter = staticIds.get('modalFooter');
  Object.defineProperty(modalBody, 'innerHTML', {
    get: () => modalBody._innerHTML,
    set: (val) => {
      modalBody._innerHTML = String(val || '');
      indexModalHtml(modalBody._innerHTML + modalFooter._innerHTML);
    }
  });
  Object.defineProperty(modalFooter, 'innerHTML', {
    get: () => modalFooter._innerHTML,
    set: (val) => {
      modalFooter._innerHTML = String(val || '');
      indexModalHtml(modalBody._innerHTML + modalFooter._innerHTML);
    }
  });

  const prevWindow = globalThis.window;
  const prevStorage = globalThis.localStorage;
  const prevDoc = globalThis.document;
  const prevFetch = globalThis.fetch;

  globalThis.window = globalThis;
  globalThis.window.location = new URL('http://localhost:7777/');
  globalThis.window.addEventListener = () => {};
  globalThis.window.removeEventListener = () => {};
  globalThis.localStorage = mockStorage;
  globalThis.document = {
    documentElement: { dataset: {}, style: {} },
    body: makeNode('body'),
    getElementById: (id) => staticIds.get(id) || dynamicIds.get(id) || null,
    querySelector: (sel) => (sel === 'meta[name="theme-color"]' ? metaTheme : null),
    querySelectorAll: (sel) => (sel === '#themePresetGrid .theme-preset-card' ? presetCards : []),
    addEventListener: () => {},
    createElement: (tag) => makeNode(tag)
  };

  try {
    const { state } = await import('./state.js');
    const { fetchSettings } = await import('./api.js');
    const { showSettingsModal, hideModal } = await import('./modals.js');

    let serverSettings = {
      host_name: 'local',
      auto_done_enabled: 'true',
      auto_done_hours: '24',
      auto_archive_enabled: 'true',
      auto_archive_days: '7',
      done_collapsed_by_default: 'true',
      later_collapsed_by_default: 'false',
      hide_session_tabs: 'false',
      web_theme: 'warm-dark'
    };

    const postedPayloads = [];
    globalThis.fetch = async (url, opts) => {
      const u = String(url);
      if (u === '/v1/settings' && (!opts || opts.method === 'GET')) {
        return { ok: true, json: async () => ({ ...serverSettings }) };
      }
      if (u === '/v1/settings' && opts?.method === 'POST') {
        const body = JSON.parse(opts.body);
        postedPayloads.push(body);
        serverSettings = { ...serverSettings, ...body };
        return { ok: true, json: async () => ({ ...serverSettings }) };
      }
      if (u === '/v1/accounts' || u.startsWith('/v1/sessions')) {
        return { ok: true, json: async () => [] };
      }
      return { ok: true, json: async () => ({}) };
    };

    // 1. fetchSettings applies and persists server web_theme
    await fetchSettings();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'warm-dark');
    assert.equal(mockStorage.getItem(THEME_STORAGE_KEY), 'warm-dark');

    // 2. Preview Paper Light then cancel -> reverts without persisting
    showSettingsModal();
    assert.equal(presetCards.length, 3);
    const paperCard = presetCards.find(c => c.getAttribute('data-theme-id') === 'paper-light');
    assert.ok(paperCard);
    await paperCard.dispatchClick();

    assert.equal(paperCard.classList.contains('active'), true);
    assert.equal(paperCard.getAttribute('aria-pressed'), 'true');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.style.colorScheme, 'light');
    assert.equal(mockStorage.getItem(THEME_STORAGE_KEY), 'warm-dark');

    const cancelBtn = dynamicIds.get('btnCancelSettings');
    assert.ok(cancelBtn);
    await cancelBtn.dispatchClick();
    assert.equal(staticIds.get('modalOverlay').style.display, 'none');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'warm-dark');
    assert.equal(globalThis.document.documentElement.style.colorScheme, 'dark');

    // 3. Preview High-Contrast Dark then hideModal() (Escape/backdrop/closeX path) -> reverts
    showSettingsModal();
    const hcCard = presetCards.find(c => c.getAttribute('data-theme-id') === 'high-contrast-dark');
    await hcCard.dispatchClick();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'high-contrast-dark');
    hideModal();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'warm-dark');

    // 4. Preview Paper Light then Save -> persists in POST payload & localStorage, stays active
    showSettingsModal();
    const paperCard2 = presetCards.find(c => c.getAttribute('data-theme-id') === 'paper-light');
    await paperCard2.dispatchClick();
    const saveBtn = dynamicIds.get('btnSaveSettings');
    assert.ok(saveBtn);
    await saveBtn.dispatchClick();

    assert.equal(postedPayloads.length, 1);
    assert.equal(postedPayloads[0].web_theme, 'paper-light');
    assert.equal(state.settings.web_theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(mockStorage.getItem(THEME_STORAGE_KEY), 'paper-light');

    // 5. fetchSettings failure falls back to stored theme from localStorage
    globalThis.fetch = async () => {
      throw new Error('offline');
    };
    await fetchSettings();
    assert.equal(state.settings.web_theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');

    // 6. When state.settings omits web_theme, showSettingsModal preserves active DOM theme on preview+cancel
    delete state.settings.web_theme;
    showSettingsModal();
    const activePaper = presetCards.find(c => c.getAttribute('data-theme-id') === 'paper-light');
    const previewHc = presetCards.find(c => c.getAttribute('data-theme-id') === 'high-contrast-dark');
    assert.equal(activePaper.classList.contains('active'), true);
    assert.equal(activePaper.getAttribute('aria-pressed'), 'true');
    await previewHc.dispatchClick();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'high-contrast-dark');
    const cancelBtn2 = dynamicIds.get('btnCancelSettings');
    await cancelBtn2.dispatchClick();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.style.colorScheme, 'light');
  } finally {
    globalThis.window = prevWindow;
    globalThis.localStorage = prevStorage;
    globalThis.document = prevDoc;
    globalThis.fetch = prevFetch;
  }
});
