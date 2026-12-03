export const THEME_STORAGE_KEY = 'ackbar.web_theme';
export const DEFAULT_THEME_ID = 'warm-dark';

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

const THEME_BY_ID = new Map(THEMES.map(theme => [theme.id, theme]));

export function resolveThemeId(id) {
  return typeof id === 'string' && THEME_BY_ID.has(id) ? id : DEFAULT_THEME_ID;
}

export function getStoredThemeId(storage) {
  try {
    const store = storage === undefined ? globalThis.localStorage : storage;
    if (!store || typeof store.getItem !== 'function') {
      return DEFAULT_THEME_ID;
    }
    return resolveThemeId(store.getItem(THEME_STORAGE_KEY));
  } catch {
    return DEFAULT_THEME_ID;
  }
}

export function getActiveThemeId(doc) {
  const targetDoc = doc === undefined ? globalThis.document : doc;
  const rawTheme = targetDoc?.documentElement?.dataset?.theme ??
    (typeof targetDoc?.documentElement?.getAttribute === 'function'
      ? targetDoc.documentElement.getAttribute('data-theme')
      : undefined);
  return resolveThemeId(rawTheme);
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
    try {
      const store = 'storage' in opts ? opts.storage : globalThis.localStorage;
      if (store && typeof store.setItem === 'function') {
        store.setItem(THEME_STORAGE_KEY, themeId);
      }
    } catch {
      // Restricted contexts (private browsing / sandboxed frames) may throw on localStorage writes.
    }
  }

  return themeId;
}
