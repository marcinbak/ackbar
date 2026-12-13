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
  applyTheme,
  CHAT_WIDTH_STORAGE_KEY,
  DEFAULT_CHAT_WIDTH_ID,
  CHAT_WIDTHS,
  resolveChatWidthId,
  getStoredChatWidthId,
  getActiveChatWidthId,
  applyChatWidth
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

test('CHAT_WIDTHS defines the 4 ordered presets with expected metadata', () => {
  assert.equal(CHAT_WIDTH_STORAGE_KEY, 'ackbar.web_chat_width');
  assert.equal(DEFAULT_CHAT_WIDTH_ID, 'narrow');
  assert.equal(Array.isArray(CHAT_WIDTHS), true);
  assert.deepEqual(CHAT_WIDTHS, [
    { id: 'narrow', label: 'Narrow', scale: '1×', description: 'Focused reading column' },
    { id: 'medium', label: 'Medium', scale: '1.5×', description: 'Balanced wider layout' },
    { id: 'wide', label: 'Wide', scale: '2×', description: 'Expansive multi-column view' },
    { id: 'fill', label: 'Fill', scale: '100%', description: 'Full viewport width' }
  ]);
});

test('resolveChatWidthId accepts valid widths and falls back to narrow for invalid or XSS strings', () => {
  for (const valid of ['narrow', 'medium', 'wide', 'fill']) {
    assert.equal(resolveChatWidthId(valid), valid);
  }

  for (const invalid of [
    '',
    ' ',
    'wide ',
    'WIDE',
    'unknown',
    null,
    undefined,
    123,
    {},
    'toString',
    '__proto__',
    'constructor',
    '<script>alert(1)</script>',
    'wide" onmouseover="alert(1)'
  ]) {
    assert.equal(resolveChatWidthId(invalid), DEFAULT_CHAT_WIDTH_ID);
  }
});

test('getStoredChatWidthId and getActiveChatWidthId handle missing, valid, invalid, and throwing inputs', () => {
  assert.equal(getStoredChatWidthId(null), DEFAULT_CHAT_WIDTH_ID);
  assert.equal(getStoredChatWidthId(createMockStorage()), DEFAULT_CHAT_WIDTH_ID);
  assert.equal(
    getStoredChatWidthId(createMockStorage({ [CHAT_WIDTH_STORAGE_KEY]: 'wide' })),
    'wide'
  );
  assert.equal(
    getStoredChatWidthId(createMockStorage({ [CHAT_WIDTH_STORAGE_KEY]: '<script>xss</script>' })),
    DEFAULT_CHAT_WIDTH_ID
  );
  assert.equal(
    getStoredChatWidthId({
      getItem() {
        throw new Error('SecurityError');
      }
    }),
    DEFAULT_CHAT_WIDTH_ID
  );

  assert.equal(getActiveChatWidthId(null), DEFAULT_CHAT_WIDTH_ID);
  assert.equal(getActiveChatWidthId(createMockDoc()), DEFAULT_CHAT_WIDTH_ID);
  const wideDoc = createMockDoc();
  wideDoc.documentElement.dataset.chatWidth = 'wide';
  assert.equal(getActiveChatWidthId(wideDoc), 'wide');
  const invalidDoc = createMockDoc();
  invalidDoc.documentElement.dataset.chatWidth = 'bogus';
  assert.equal(getActiveChatWidthId(invalidDoc), DEFAULT_CHAT_WIDTH_ID);
});

test('applyChatWidth updates dataset.chatWidth, respects persist option, and handles restricted storage', () => {
  const doc = createMockDoc();
  const storage = createMockStorage();

  const preview = applyChatWidth('medium', { persist: false, doc, storage });
  assert.equal(preview, 'medium');
  assert.equal(doc.documentElement.dataset.chatWidth, 'medium');
  assert.equal(storage.setCalls.length, 0);

  const persistedDefault = applyChatWidth('wide', { doc, storage });
  assert.equal(persistedDefault, 'wide');
  assert.equal(doc.documentElement.dataset.chatWidth, 'wide');
  assert.deepEqual(storage.setCalls, [[CHAT_WIDTH_STORAGE_KEY, 'wide']]);

  const fallback = applyChatWidth('<img src=x onerror=alert(1)>', { persist: true, doc, storage });
  assert.equal(fallback, 'narrow');
  assert.equal(doc.documentElement.dataset.chatWidth, 'narrow');
  assert.deepEqual(storage.setCalls, [
    [CHAT_WIDTH_STORAGE_KEY, 'wide'],
    [CHAT_WIDTH_STORAGE_KEY, 'narrow']
  ]);

  const throwingStorage = {
    setItem() {
      throw new Error('QuotaExceededError');
    }
  };
  assert.equal(
    applyChatWidth('fill', { persist: true, doc: null, storage: throwingStorage }),
    'fill'
  );
});

test('index.html inline head script applies stored theme before style.css loads', async () => {
  const html = await fs.readFile(new URL('../index.html', import.meta.url), 'utf8');
  const styleLinkIdx = html.indexOf('<link rel="stylesheet" href="/style.css">');
  const scriptMatch = html.match(/<head>[\s\S]*?<script>([\s\S]*?)<\/script>[\s\S]*?<link rel="stylesheet" href="\/style\.css">/);
  assert.ok(styleLinkIdx > 0, 'expected style.css link in index.html');
  assert.ok(scriptMatch, 'expected inline theme script in <head> before style.css');

  const doc = createMockDoc();
  const storage = createMockStorage({
    [THEME_STORAGE_KEY]: 'paper-light',
    [CHAT_WIDTH_STORAGE_KEY]: 'wide'
  });
  vm.runInNewContext(scriptMatch[1], {
    document: doc,
    localStorage: storage
  });
  assert.equal(doc.documentElement.dataset.theme, 'paper-light');
  assert.equal(doc.documentElement.dataset.chatWidth, 'wide');
  assert.equal(doc.documentElement.style.colorScheme, 'light');
  assert.equal(doc.metaTag.content, '#ece9e1');

  const xssDoc = createMockDoc();
  const xssStorage = createMockStorage({
    [THEME_STORAGE_KEY]: '"><script>alert(1)</script>',
    [CHAT_WIDTH_STORAGE_KEY]: '"><script>alert(1)</script>'
  });
  vm.runInNewContext(scriptMatch[1], {
    document: xssDoc,
    localStorage: xssStorage
  });
  assert.equal(xssDoc.documentElement.dataset.theme, 'warm-dark');
  assert.equal(xssDoc.documentElement.dataset.chatWidth, 'narrow');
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
      hidden: false,
      scrollTop: 0,
      focused: false,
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
      removeAttribute: (k) => {
        attrs.delete(k);
        if (k === 'class') classes.clear();
      },
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
      focus: () => {
        node.focused = true;
      },
      addEventListener: (type, fn) => {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchClick: async () => {
        for (const fn of listeners.get('click') || []) {
          await fn({ target: node, preventDefault() {}, stopPropagation() {} });
        }
      },
      dispatchKeydown: async (key) => {
        for (const fn of listeners.get('keydown') || []) {
          await fn({ key, target: node, preventDefault() {}, stopPropagation() {} });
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
  let widthCards = [];
  let settingsNavItems = [];
  let settingsPanels = [];
  let settingsContentNode = null;
  const metaTheme = {
    content: '#121316',
    setAttribute(attr, val) {
      if (attr === 'content') this.content = val;
    }
  };

  function applyAttrsFromStr(node, attrsStr) {
    const attrRegex = /([a-zA-Z0-9_-]+)(?:="([^"]*)")?/g;
    let am;
    while ((am = attrRegex.exec(attrsStr)) !== null) {
      const name = am[1];
      const val = am[2] !== undefined ? am[2] : '';
      if (name === 'checked') node.checked = true;
      else if (name === 'hidden') {
        node.hidden = true;
        node.setAttribute('hidden', '');
      } else if (name === 'value') node.value = val;
      else if (name === 'id') node.id = val;
      node.setAttribute(name, val);
    }
  }

  function indexModalHtml(html) {
    dynamicIds = new Map();
    presetCards = [];
    widthCards = [];
    settingsNavItems = [];
    settingsPanels = [];
    settingsContentNode = /class="[^"]*settings-content[^"]*"/.test(html) ? makeNode('div') : null;

    const btnRegex = /<button\b([^>]*)>/g;
    let m;
    while ((m = btnRegex.exec(html)) !== null) {
      const attrsStr = m[1];
      const btn = makeNode('button');
      applyAttrsFromStr(btn, attrsStr);
      if (btn.id) dynamicIds.set(btn.id, btn);
      if (btn.classList.contains('theme-preset-card')) presetCards.push(btn);
      if (btn.classList.contains('chat-width-card')) widthCards.push(btn);
      if (btn.classList.contains('settings-nav-item')) settingsNavItems.push(btn);
    }

    const panelRegex = /<div\b([^>]*class="[^"]*settings-panel[^"]*"[^>]*)>/g;
    while ((m = panelRegex.exec(html)) !== null) {
      const panel = makeNode('div');
      applyAttrsFromStr(panel, m[1]);
      if (panel.id) dynamicIds.set(panel.id, panel);
      settingsPanels.push(panel);
    }

    const elemRegex = /<(input|select)\b([^>]*\bid="([^"]+)"[^>]*)>/g;
    while ((m = elemRegex.exec(html)) !== null) {
      const tag = m[1];
      const attrsStr = m[2];
      const id = m[3];
      const elNode = makeNode(tag, id);
      applyAttrsFromStr(elNode, attrsStr);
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
    querySelector: (sel) => {
      if (sel === 'meta[name="theme-color"]') return metaTheme;
      if (sel === '.settings-content') return settingsContentNode;
      return null;
    },
    querySelectorAll: (sel) => {
      if (sel === '#themePresetGrid .theme-preset-card') return presetCards;
      if (sel === '#chatWidthGrid .chat-width-card') return widthCards;
      if (sel === '.settings-nav .settings-nav-item') return settingsNavItems;
      if (sel === '.settings-content .settings-panel') return settingsPanels;
      return [];
    },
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
      web_theme: 'warm-dark',
      web_chat_width: 'narrow'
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

    // 1. fetchSettings applies and persists server web_theme and web_chat_width
    await fetchSettings();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'warm-dark');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'narrow');
    assert.equal(mockStorage.getItem(THEME_STORAGE_KEY), 'warm-dark');
    assert.equal(mockStorage.getItem(CHAT_WIDTH_STORAGE_KEY), 'narrow');

    // 2. Categorized settings modal renders 6 categories, switches tabs, and previews theme + width without persisting on cancel
    showSettingsModal();
    assert.equal(staticIds.get('modalCard').classList.contains('modal-card-wide'), true);
    assert.deepEqual(
      settingsNavItems.map(n => n.getAttribute('data-settings-tab')),
      ['general', 'appearance', 'lifecycle', 'notifications', 'accounts', 'integrations']
    );
    assert.equal(settingsNavItems[0].getAttribute('aria-selected'), 'true');
    assert.equal(settingsPanels[0].hidden, false);
    assert.equal(settingsPanels[1].hidden, true);

    settingsContentNode.scrollTop = 140;
    await settingsNavItems[1].dispatchClick();
    assert.equal(settingsContentNode.scrollTop, 0);
    assert.equal(settingsNavItems[0].getAttribute('aria-selected'), 'false');
    assert.equal(settingsNavItems[1].getAttribute('aria-selected'), 'true');
    assert.equal(settingsPanels[0].hidden, true);
    assert.equal(settingsPanels[1].hidden, false);

    // Keyboard tab navigation (ArrowDown, ArrowUp, End, Home)
    await settingsNavItems[1].dispatchKeydown('ArrowDown');
    assert.equal(settingsNavItems[2].getAttribute('aria-selected'), 'true');
    assert.equal(settingsNavItems[2].focused, true);
    await settingsNavItems[2].dispatchKeydown('End');
    assert.equal(settingsNavItems[5].getAttribute('aria-selected'), 'true');
    await settingsNavItems[5].dispatchKeydown('Home');
    assert.equal(settingsNavItems[0].getAttribute('aria-selected'), 'true');
    await settingsNavItems[0].dispatchKeydown('ArrowRight');
    assert.equal(settingsNavItems[1].getAttribute('aria-selected'), 'true');

    assert.equal(presetCards.length, 3);
    assert.equal(widthCards.length, 4);
    const paperCard = presetCards.find(c => c.getAttribute('data-theme-id') === 'paper-light');
    const wideCard = widthCards.find(c => c.getAttribute('data-chat-width-id') === 'wide');
    assert.ok(paperCard);
    assert.ok(wideCard);
    await paperCard.dispatchClick();
    await wideCard.dispatchClick();

    assert.equal(paperCard.classList.contains('active'), true);
    assert.equal(paperCard.getAttribute('aria-pressed'), 'true');
    assert.equal(wideCard.classList.contains('active'), true);
    assert.equal(wideCard.getAttribute('aria-pressed'), 'true');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'wide');
    assert.equal(globalThis.document.documentElement.style.colorScheme, 'light');
    assert.equal(mockStorage.getItem(THEME_STORAGE_KEY), 'warm-dark');
    assert.equal(mockStorage.getItem(CHAT_WIDTH_STORAGE_KEY), 'narrow');

    const cancelBtn = dynamicIds.get('btnCancelSettings');
    assert.ok(cancelBtn);
    await cancelBtn.dispatchClick();
    assert.equal(staticIds.get('modalOverlay').style.display, 'none');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'warm-dark');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'narrow');
    assert.equal(globalThis.document.documentElement.style.colorScheme, 'dark');

    // 3. Preview High-Contrast Dark + Fill then hideModal() (Escape/backdrop/closeX path) -> reverts both
    showSettingsModal();
    const hcCard = presetCards.find(c => c.getAttribute('data-theme-id') === 'high-contrast-dark');
    const fillCard = widthCards.find(c => c.getAttribute('data-chat-width-id') === 'fill');
    await hcCard.dispatchClick();
    await fillCard.dispatchClick();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'high-contrast-dark');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'fill');
    hideModal();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'warm-dark');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'narrow');

    // 4. Preview Paper Light + Medium then Save -> persists in POST payload & localStorage, stays active
    showSettingsModal();
    const paperCard2 = presetCards.find(c => c.getAttribute('data-theme-id') === 'paper-light');
    const mediumCard = widthCards.find(c => c.getAttribute('data-chat-width-id') === 'medium');
    await paperCard2.dispatchClick();
    await mediumCard.dispatchClick();
    const saveBtn = dynamicIds.get('btnSaveSettings');
    assert.ok(saveBtn);
    await saveBtn.dispatchClick();

    assert.equal(postedPayloads.length, 1);
    assert.equal(postedPayloads[0].web_theme, 'paper-light');
    assert.equal(postedPayloads[0].web_chat_width, 'medium');
    assert.equal(state.settings.web_theme, 'paper-light');
    assert.equal(state.settings.web_chat_width, 'medium');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'medium');
    assert.equal(mockStorage.getItem(THEME_STORAGE_KEY), 'paper-light');
    assert.equal(mockStorage.getItem(CHAT_WIDTH_STORAGE_KEY), 'medium');

    // 5. fetchSettings failure falls back to stored theme & chat width from localStorage
    globalThis.fetch = async () => {
      throw new Error('offline');
    };
    await fetchSettings();
    assert.equal(state.settings.web_theme, 'paper-light');
    assert.equal(state.settings.web_chat_width, 'medium');
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'medium');

    // 6. When state.settings omits web_theme/web_chat_width, showSettingsModal preserves active DOM values on preview+cancel
    delete state.settings.web_theme;
    delete state.settings.web_chat_width;
    showSettingsModal();
    const activePaper = presetCards.find(c => c.getAttribute('data-theme-id') === 'paper-light');
    const previewHc = presetCards.find(c => c.getAttribute('data-theme-id') === 'high-contrast-dark');
    const activeMedium = widthCards.find(c => c.getAttribute('data-chat-width-id') === 'medium');
    const previewWide = widthCards.find(c => c.getAttribute('data-chat-width-id') === 'wide');
    assert.equal(activePaper.classList.contains('active'), true);
    assert.equal(activePaper.getAttribute('aria-pressed'), 'true');
    assert.equal(activeMedium.classList.contains('active'), true);
    assert.equal(activeMedium.getAttribute('aria-pressed'), 'true');
    await previewHc.dispatchClick();
    await previewWide.dispatchClick();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'high-contrast-dark');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'wide');
    const cancelBtn2 = dynamicIds.get('btnCancelSettings');
    await cancelBtn2.dispatchClick();
    assert.equal(globalThis.document.documentElement.dataset.theme, 'paper-light');
    assert.equal(globalThis.document.documentElement.dataset.chatWidth, 'medium');
    assert.equal(globalThis.document.documentElement.style.colorScheme, 'light');
  } finally {
    globalThis.window = prevWindow;
    globalThis.localStorage = prevStorage;
    globalThis.document = prevDoc;
    globalThis.fetch = prevFetch;
  }
});
