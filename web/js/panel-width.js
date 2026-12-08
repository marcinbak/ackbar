export const SIDEBAR_WIDTH_STORAGE_KEY = 'ackbar_sidebar_width';
export const SIDEBAR_MIN_WIDTH = 220;
export const SIDEBAR_MAX_WIDTH = 600;

export function clampSidebarWidth(width) {
  let num;
  if (typeof width === 'number') {
    num = width;
  } else if (typeof width === 'string') {
    if (width.trim() === '') return null;
    num = Number(width);
  } else {
    return null;
  }
  if (!Number.isFinite(num) || num <= 0) return null;
  return Math.round(Math.max(SIDEBAR_MIN_WIDTH, Math.min(SIDEBAR_MAX_WIDTH, num)));
}

export function loadStoredSidebarWidth(storage) {
  try {
    const store = storage === undefined ? globalThis.localStorage : storage;
    if (!store || typeof store.getItem !== 'function') return null;
    return clampSidebarWidth(store.getItem(SIDEBAR_WIDTH_STORAGE_KEY));
  } catch {
    return null;
  }
}

export function saveStoredSidebarWidth(width, storage) {
  const clamped = clampSidebarWidth(width);
  if (clamped === null) return null;
  try {
    const store = storage === undefined ? globalThis.localStorage : storage;
    if (store && typeof store.setItem === 'function') {
      store.setItem(SIDEBAR_WIDTH_STORAGE_KEY, String(clamped));
    }
  } catch {
    // Restricted storage contexts (private browsing / sandboxed frames) may throw on writes.
  }
  return clamped;
}

export function restoreSidebarWidth(panelEl, storage, rootEl) {
  const width = loadStoredSidebarWidth(storage);
  if (width === null) return null;
  if (panelEl && panelEl.style) {
    panelEl.style.width = `${width}px`;
  }
  const resolvedRoot = rootEl === undefined
    ? (typeof document !== 'undefined' ? document.documentElement : null)
    : rootEl;
  if (resolvedRoot && resolvedRoot.style && typeof resolvedRoot.style.setProperty === 'function') {
    resolvedRoot.style.setProperty('--sidebar-width', `${width}px`);
  }
  return width;
}
