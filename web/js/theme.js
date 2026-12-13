export const THEME_STORAGE_KEY = 'ackbar.web_theme';
export const DEFAULT_THEME_ID = 'warm-dark';
export const CHAT_WIDTH_STORAGE_KEY = 'ackbar.web_chat_width';
export const DEFAULT_CHAT_WIDTH_ID = 'narrow';

export const THEMES = Object.freeze([
  Object.freeze({
    id: 'warm-dark',
    label: 'Warm Dark',
    subtitle: 'Soft charcoal · 15px readable sans',
    colorScheme: 'dark',
    metaThemeColor: '#17191e',
    swatches: Object.freeze({
      bg: '#17191e',
      surface: '#1f2229',
      text: '#d8dce3',
      accent: '#7dd3fc'
    })
  }),
  Object.freeze({
    id: 'paper-light',
    label: 'Warm Light (Paper)',
    subtitle: 'Daylight paper · 15px readable sans',
    colorScheme: 'light',
    metaThemeColor: '#ece9e1',
    swatches: Object.freeze({
      bg: '#f6f4ef',
      surface: '#ffffff',
      text: '#242629',
      accent: '#0369a1'
    })
  }),
  Object.freeze({
    id: 'high-contrast-dark',
    label: 'High-Contrast Dark',
    subtitle: 'Classic Ackbar · 13.5px compact',
    colorScheme: 'dark',
    metaThemeColor: '#121316',
    swatches: Object.freeze({
      bg: '#0e1015',
      surface: '#181c24',
      text: '#e2e8f0',
      accent: '#06b6d4'
    })
  })
]);

export const CHAT_WIDTHS = Object.freeze([
  Object.freeze({ id: 'narrow', label: 'Narrow', scale: '1×', description: 'Focused reading column' }),
  Object.freeze({ id: 'medium', label: 'Medium', scale: '1.5×', description: 'Balanced wider layout' }),
  Object.freeze({ id: 'wide', label: 'Wide', scale: '2×', description: 'Expansive multi-column view' }),
  Object.freeze({ id: 'fill', label: 'Fill', scale: '100%', description: 'Full viewport width' })
]);

const THEME_BY_ID = new Map(THEMES.map(theme => [theme.id, theme]));
const CHAT_WIDTH_BY_ID = new Map(CHAT_WIDTHS.map(width => [width.id, width]));

function readStoredId(storage, key, resolveFn) {
  try {
    const store = storage === undefined ? globalThis.localStorage : storage;
    if (!store || typeof store.getItem !== 'function') {
      return resolveFn();
    }
    return resolveFn(store.getItem(key));
  } catch {
    return resolveFn();
  }
}

function writeStoredId(opts, key, value) {
  try {
    const store = 'storage' in opts ? opts.storage : globalThis.localStorage;
    if (store && typeof store.setItem === 'function') {
      store.setItem(key, value);
    }
  } catch {
    // Restricted contexts (private browsing / sandboxed frames) may throw on localStorage writes.
  }
}

function readActiveRootAttr(doc, datasetProp, attrName, resolveFn) {
  const targetDoc = doc === undefined ? globalThis.document : doc;
  const raw = targetDoc?.documentElement?.dataset?.[datasetProp] ??
    (typeof targetDoc?.documentElement?.getAttribute === 'function'
      ? targetDoc.documentElement.getAttribute(attrName)
      : undefined);
  return resolveFn(raw);
}

export function resolveThemeId(id) {
  return typeof id === 'string' && THEME_BY_ID.has(id) ? id : DEFAULT_THEME_ID;
}

export function getStoredThemeId(storage) {
  return readStoredId(storage, THEME_STORAGE_KEY, resolveThemeId);
}

export function getActiveThemeId(doc) {
  return readActiveRootAttr(doc, 'theme', 'data-theme', resolveThemeId);
}

export function resolveChatWidthId(id) {
  return typeof id === 'string' && CHAT_WIDTH_BY_ID.has(id) ? id : DEFAULT_CHAT_WIDTH_ID;
}

export function getStoredChatWidthId(storage) {
  return readStoredId(storage, CHAT_WIDTH_STORAGE_KEY, resolveChatWidthId);
}

export function getActiveChatWidthId(doc) {
  return readActiveRootAttr(doc, 'chatWidth', 'data-chat-width', resolveChatWidthId);
}

export function applyTheme(id, options = {}) {
  const opts = options && typeof options === 'object' ? options : {};
  const persist = Boolean(opts.persist);
  const themeId = resolveThemeId(id);
  const preset = THEME_BY_ID.get(themeId);

  const doc = 'doc' in opts ? opts.doc : globalThis.document;
  const root = doc?.documentElement;
  if (root) {
    if (root.dataset) {
      root.dataset.theme = themeId;
    } else if (typeof root.setAttribute === 'function') {
      root.setAttribute('data-theme', themeId);
    }
    if (root.style) {
      root.style.colorScheme = themeId === 'paper-light' ? 'light' : 'dark';
    }
  }

  if (doc && typeof doc.querySelector === 'function') {
    const metaTheme = doc.querySelector('meta[name="theme-color"]');
    if (metaTheme) {
      if (typeof metaTheme.setAttribute === 'function') {
        metaTheme.setAttribute('content', preset.metaThemeColor);
      }
      if (metaTheme.content !== preset.metaThemeColor) {
        metaTheme.content = preset.metaThemeColor;
      }
    }
  }

  if (persist) {
    writeStoredId(opts, THEME_STORAGE_KEY, themeId);
  }

  return themeId;
}

export function applyChatWidth(id, options = {}) {
  const opts = options && typeof options === 'object' ? options : {};
  const persist = opts.persist === undefined ? true : Boolean(opts.persist);
  const widthId = resolveChatWidthId(id);

  const doc = 'doc' in opts ? opts.doc : globalThis.document;
  const root = doc?.documentElement;
  if (root) {
    if (root.dataset) {
      root.dataset.chatWidth = widthId;
    } else if (typeof root.setAttribute === 'function') {
      root.setAttribute('data-chat-width', widthId);
    }
  }

  if (persist) {
    writeStoredId(opts, CHAT_WIDTH_STORAGE_KEY, widthId);
  }

  return widthId;
}
