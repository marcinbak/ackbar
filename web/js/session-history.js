function collapseAdjacentDuplicates(list, cursorIdx) {
  const collapsed = [];
  let newCursor = -1;

  for (let i = 0; i < list.length; i++) {
    const entry = list[i];
    const last = collapsed[collapsed.length - 1];
    if (last && last.sessionId === entry.sessionId) {
      if (entry.entryId >= last.entryId && newCursor !== collapsed.length - 1) {
        collapsed[collapsed.length - 1] = entry;
      }
      if (i === cursorIdx) {
        newCursor = collapsed.length - 1;
      }
    } else {
      collapsed.push(entry);
      if (i === cursorIdx) {
        newCursor = collapsed.length - 1;
      }
    }
  }

  return { entries: collapsed, cursor: newCursor };
}

function generateNavToken() {
  return `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

export function createSessionHistory({
  maxEntries = 20,
  historyObj,
  windowObj,
  onNavigate,
} = {}) {
  const limit = Math.max(1, Number(maxEntries) || 20);
  let win = windowObj !== undefined ? windowObj : (typeof window !== 'undefined' ? window : null);
  let hist = historyObj !== undefined
    ? historyObj
    : (win?.history || (typeof history !== 'undefined' ? history : null));
  let navHandler = typeof onNavigate === 'function' ? onNavigate : null;

  let navToken = generateNavToken();
  let entries = [];
  let cursor = -1;
  let nextEntryId = 1;
  let lastBrowserEntryId = null;
  let maxBrowserEntryId = 0;
  let isNavigating = false;
  let suppressRecording = 0;
  let skipHops = 0;
  let listenerAttached = false;

  function stepAfterMissingEntry(incomingId, delta) {
    skipHops += 1;
    // Cap synthetic history hops so corrupted or mismatched browser stacks cannot loop infinitely.
    if (skipHops > limit + 5) {
      skipHops = 0;
      return;
    }
    if (entries.length === 0 || delta === 0) return;

    if (delta < 0) {
      if (incomingId < entries[0].entryId) {
        hist?.forward?.();
      } else {
        hist?.back?.();
      }
    } else {
      if (incomingId > entries[entries.length - 1].entryId) {
        hist?.back?.();
      } else {
        hist?.forward?.();
      }
    }
  }

  function handlePopState(event) {
    if (!event?.state?.ackbarNav || event.state.navToken !== navToken) return;

    const incomingId = event.state.entryId;
    if (typeof incomingId !== 'number' || !Number.isFinite(incomingId)) return;

    const prevId = lastBrowserEntryId;
    const delta = prevId === null ? 0 : (incomingId < prevId ? -1 : (incomingId > prevId ? 1 : 0));
    lastBrowserEntryId = incomingId;

    if (entries.length === 0) return;

    const idx = entries.findIndex(e => e.entryId === incomingId);
    if (idx === -1) {
      stepAfterMissingEntry(incomingId, delta);
      return;
    }

    cursor = idx;
    const targetEntry = entries[idx];
    let navResult = true;
    isNavigating = true;
    try {
      if (navHandler) {
        navResult = navHandler(targetEntry);
      }
    } finally {
      isNavigating = false;
    }

    if (navResult === false) {
      removeSession(targetEntry.sessionId, '');
      stepAfterMissingEntry(incomingId, delta);
      return;
    }

    skipHops = 0;
  }

  function record(session, workspaceId = '', { replace = false } = {}) {
    if (isNavigating || suppressRecording > 0 || !session?.id) return false;

    const hasForwardBrowserSlots = lastBrowserEntryId !== null && lastBrowserEntryId < maxBrowserEntryId;
    const current = cursor >= 0 ? entries[cursor] : null;
    if (current && current.sessionId === session.id) {
      if (current.entryId === lastBrowserEntryId) return false;
      if (cursor < entries.length - 1) {
        entries.splice(cursor + 1);
      }
      const entryId = nextEntryId++;
      entries[cursor] = {
        entryId,
        sessionId: session.id,
        nativeId: session.native_id || '',
        workspaceId: workspaceId || session.workspace_id || '',
      };
      const useReplace = !hasForwardBrowserSlots;
      lastBrowserEntryId = entryId;
      maxBrowserEntryId = useReplace ? Math.max(maxBrowserEntryId, entryId) : entryId;
      try {
        if (useReplace) {
          hist?.replaceState?.({ ackbarNav: true, navToken, entryId }, '');
        } else {
          hist?.pushState?.({ ackbarNav: true, navToken, entryId }, '');
        }
      } catch (_) {}
      return true;
    }

    if (cursor < entries.length - 1) {
      entries.splice(cursor + 1);
    }
    const useReplace = !hasForwardBrowserSlots && (entries.length === 0 || Boolean(replace));
    if (useReplace && entries.length > 0) {
      entries.pop();
    }

    const entryId = nextEntryId++;
    const entry = {
      entryId,
      sessionId: session.id,
      nativeId: session.native_id || '',
      workspaceId: workspaceId || session.workspace_id || '',
    };

    const tail = entries[entries.length - 1];
    if (tail && tail.sessionId === entry.sessionId) {
      entries[entries.length - 1] = entry;
    } else {
      entries.push(entry);
    }

    while (entries.length > limit) {
      entries.shift();
    }

    cursor = entries.length - 1;
    lastBrowserEntryId = entryId;
    maxBrowserEntryId = useReplace ? Math.max(maxBrowserEntryId, entryId) : entryId;

    try {
      if (useReplace) {
        hist?.replaceState?.({ ackbarNav: true, navToken, entryId }, '');
      } else {
        hist?.pushState?.({ ackbarNav: true, navToken, entryId }, '');
      }
    } catch (_) {}

    return true;
  }

  function removeSession(sessionId, nativeId = '') {
    if (entries.length === 0 || (!sessionId && !nativeId)) return;

    const kept = [];
    let targetIdx = -1;
    for (let i = 0; i < entries.length; i++) {
      const entry = entries[i];
      const matches = (sessionId && entry.sessionId === sessionId)
        || (nativeId && entry.nativeId === nativeId);
      if (!matches) {
        kept.push(entry);
        if (i <= cursor) {
          targetIdx = kept.length - 1;
        }
      }
    }

    if (kept.length === 0) {
      entries = [];
      cursor = -1;
      return;
    }

    const collapsed = collapseAdjacentDuplicates(kept, targetIdx);
    entries = collapsed.entries;
    cursor = collapsed.cursor;
  }

  function migrateSessionId(oldId, newId, workspaceId = '', nativeId = undefined) {
    if (!oldId || !newId || entries.length === 0) return;
    if (oldId === newId && !workspaceId && nativeId === undefined) return;

    for (let i = 0; i < entries.length; i++) {
      if (entries[i].sessionId === oldId) {
        entries[i].sessionId = newId;
        if (workspaceId) {
          entries[i].workspaceId = workspaceId;
        }
        if (nativeId !== undefined) {
          entries[i].nativeId = nativeId;
        }
      }
    }

    const collapsed = collapseAdjacentDuplicates(entries, cursor);
    entries = collapsed.entries;
    cursor = collapsed.cursor;
  }

  function runWithoutRecording(fn) {
    suppressRecording += 1;
    try {
      return fn();
    } finally {
      suppressRecording = Math.max(0, suppressRecording - 1);
    }
  }

  function destroy() {
    if (listenerAttached && win?.removeEventListener) {
      win.removeEventListener('popstate', handlePopState);
    }
    listenerAttached = false;
  }

  function init(overrides = {}) {
    destroy();
    if (overrides.windowObj !== undefined) {
      win = overrides.windowObj;
      if (overrides.historyObj === undefined) {
        hist = win?.history || hist;
      }
    }
    if (overrides.historyObj !== undefined) {
      hist = overrides.historyObj;
    }
    if (overrides.onNavigate !== undefined) {
      navHandler = typeof overrides.onNavigate === 'function' ? overrides.onNavigate : null;
    }
    if (win?.addEventListener) {
      win.addEventListener('popstate', handlePopState);
      listenerAttached = true;
    }
    return api;
  }

  function reset() {
    destroy();
    navToken = generateNavToken();
    entries = [];
    cursor = -1;
    nextEntryId = 1;
    lastBrowserEntryId = null;
    maxBrowserEntryId = 0;
    isNavigating = false;
    suppressRecording = 0;
    skipHops = 0;
  }

  function getState() {
    return {
      navToken,
      entries: entries.map(e => ({ ...e })),
      cursor,
      nextEntryId,
      lastBrowserEntryId,
      maxBrowserEntryId,
      isNavigating,
      suppressRecording,
      skipHops,
    };
  }

  const api = {
    init,
    destroy,
    reset,
    record,
    removeSession,
    migrateSessionId,
    runWithoutRecording,
    getState,
  };

  init();
  return api;
}

let singleton = null;

function ensureSingleton() {
  if (!singleton) {
    singleton = createSessionHistory();
  }
  return singleton;
}

export function initSessionHistory(options = {}) {
  if (singleton) {
    singleton.destroy();
  }
  singleton = createSessionHistory(options);
  return singleton;
}

export function recordSessionVisit(session, workspaceId = '', options = {}) {
  return ensureSingleton().record(session, workspaceId, options);
}

export function removeSessionFromHistory(sessionId, nativeId = '') {
  if (!singleton) return;
  singleton.removeSession(sessionId, nativeId);
}

export function migrateSessionHistoryId(oldId, newId, workspaceId = '', nativeId = undefined) {
  if (!singleton) return;
  singleton.migrateSessionId(oldId, newId, workspaceId, nativeId);
}

export function runWithoutHistoryRecording(fn) {
  return ensureSingleton().runWithoutRecording(fn);
}

export function resetSessionHistory() {
  if (singleton) {
    singleton.reset();
    singleton = null;
  }
}
