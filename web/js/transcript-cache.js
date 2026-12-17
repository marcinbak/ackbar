const MAX_MEM_ENTRIES = 20;
const MAX_STORAGE_ENTRIES = 12;
const MAX_STORAGE_BYTES = 256 * 1024;
const MAX_TAIL_MESSAGES = 25;
const STORAGE_KEY_PREFIX = 'ackbar_transcript_tail_v1:';
const STORAGE_INDEX_KEY = 'ackbar_transcript_tail_index_v1';

const memCache = new Map();
const pendingIdleWrites = new Map();

function cancelPendingWrite(sessionId) {
  const cancel = pendingIdleWrites.get(sessionId);
  if (cancel) {
    pendingIdleWrites.delete(sessionId);
    cancel();
  }
}

function cancelAllPendingWrites() {
  for (const cancel of pendingIdleWrites.values()) {
    cancel();
  }
  pendingIdleWrites.clear();
}

function getSessionStorage() {
  try {
    if (typeof globalThis !== 'undefined' && globalThis.sessionStorage && typeof globalThis.sessionStorage.getItem === 'function') {
      return globalThis.sessionStorage;
    }
  } catch (_) {}
  return null;
}

function serializedByteLength(str) {
  if (typeof TextEncoder !== 'undefined') {
    return new TextEncoder().encode(str).length;
  }
  return str.length;
}

function setMemLRU(sessionId, entry) {
  memCache.delete(sessionId);
  memCache.set(sessionId, entry);
  while (memCache.size > MAX_MEM_ENTRIES) {
    const oldestKey = memCache.keys().next().value;
    if (oldestKey === undefined) break;
    memCache.delete(oldestKey);
  }
}

function readStorageIndex(storage) {
  try {
    const raw = storage.getItem(STORAGE_INDEX_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((id) => typeof id === 'string' && id.length > 0);
  } catch (_) {
    return [];
  }
}

function writeStorageIndex(storage, ids) {
  try {
    if (ids.length === 0) {
      if (typeof storage.removeItem === 'function') {
        storage.removeItem(STORAGE_INDEX_KEY);
      }
      return;
    }
    storage.setItem(STORAGE_INDEX_KEY, JSON.stringify(ids));
  } catch (_) {}
}

function removeFromStorage(storage, sessionId) {
  try {
    if (typeof storage.removeItem === 'function') {
      storage.removeItem(STORAGE_KEY_PREFIX + sessionId);
    }
    const next = readStorageIndex(storage).filter((id) => id !== sessionId);
    writeStorageIndex(storage, next);
  } catch (_) {}
}

function cloneEntry(entry) {
  return {
    total: entry.total,
    startIndex: entry.startIndex,
    messages: entry.messages.map((m) => (m && typeof m === 'object' ? { ...m } : m)),
    savedAt: entry.savedAt
  };
}

function normalizeEntry(entry) {
  if (!entry || typeof entry !== 'object' || !Array.isArray(entry.messages)) {
    return null;
  }
  let messages = entry.messages.filter(Boolean);
  let startIndex = typeof entry.startIndex === 'number' && entry.startIndex >= 0 ? entry.startIndex : 0;
  if (messages.length > MAX_TAIL_MESSAGES) {
    const drop = messages.length - MAX_TAIL_MESSAGES;
    messages = messages.slice(drop);
    startIndex += drop;
  }
  const total = typeof entry.total === 'number' && entry.total >= startIndex + messages.length
    ? entry.total
    : startIndex + messages.length;
  const savedAt = typeof entry.savedAt === 'number' ? entry.savedAt : Date.now();
  return {
    total,
    startIndex,
    messages: messages.map((m) => (m && typeof m === 'object' ? { ...m } : m)),
    savedAt
  };
}

function getCachedTranscriptTail(sessionId) {
  if (!sessionId || typeof sessionId !== 'string') return null;

  if (memCache.has(sessionId)) {
    const cached = memCache.get(sessionId);
    setMemLRU(sessionId, cached);
    return cloneEntry(cached);
  }

  const storage = getSessionStorage();
  if (!storage) return null;

  try {
    const raw = storage.getItem(STORAGE_KEY_PREFIX + sessionId);
    if (!raw) return null;
    const parsed = normalizeEntry(JSON.parse(raw));
    if (!parsed) {
      removeFromStorage(storage, sessionId);
      return null;
    }
    setMemLRU(sessionId, parsed);
    const index = readStorageIndex(storage).filter((id) => id !== sessionId);
    index.push(sessionId);
    writeStorageIndex(storage, index);
    return cloneEntry(parsed);
  } catch (_) {
    return null;
  }
}

function setCachedTranscriptTail(sessionId, entry) {
  if (!sessionId || typeof sessionId !== 'string') return;
  cancelPendingWrite(sessionId);
  const normalized = normalizeEntry(entry);
  if (!normalized) return;

  setMemLRU(sessionId, normalized);

  const storage = getSessionStorage();
  if (!storage) return;

  try {
    const serialized = JSON.stringify(normalized);
    if (serialized.length > MAX_STORAGE_BYTES || serializedByteLength(serialized) > MAX_STORAGE_BYTES) {
      removeFromStorage(storage, sessionId);
      return;
    }

    const index = readStorageIndex(storage).filter((id) => id !== sessionId);
    index.push(sessionId);
    while (index.length > MAX_STORAGE_ENTRIES) {
      const oldest = index.shift();
      if (oldest && typeof storage.removeItem === 'function') {
        storage.removeItem(STORAGE_KEY_PREFIX + oldest);
      }
    }

    storage.setItem(STORAGE_KEY_PREFIX + sessionId, serialized);
    writeStorageIndex(storage, index);
  } catch (_) {}
}

function scheduleCachedTranscriptTail(sessionId, entry) {
  if (!sessionId || typeof sessionId !== 'string') return;
  cancelPendingWrite(sessionId);
  const runWrite = () => {
    pendingIdleWrites.delete(sessionId);
    setCachedTranscriptTail(sessionId, entry);
  };
  const ric = typeof globalThis !== 'undefined' && typeof globalThis.requestIdleCallback === 'function'
    ? globalThis.requestIdleCallback
    : null;
  const cic = typeof globalThis !== 'undefined' && typeof globalThis.cancelIdleCallback === 'function'
    ? globalThis.cancelIdleCallback
    : null;
  if (ric) {
    const id = ric(runWrite);
    pendingIdleWrites.set(sessionId, () => {
      if (cic) cic(id);
    });
  } else {
    const id = setTimeout(runWrite, 0);
    pendingIdleWrites.set(sessionId, () => clearTimeout(id));
  }
}

function clearCachedTranscriptTail(sessionId) {
  if (!sessionId || typeof sessionId !== 'string') return;
  cancelPendingWrite(sessionId);
  memCache.delete(sessionId);

  const storage = getSessionStorage();
  if (!storage) return;
  removeFromStorage(storage, sessionId);
}

function clearAllCachedTranscriptTails() {
  cancelAllPendingWrites();
  memCache.clear();

  const storage = getSessionStorage();
  if (!storage) return;

  try {
    const index = readStorageIndex(storage);
    for (const id of index) {
      if (typeof storage.removeItem === 'function') {
        storage.removeItem(STORAGE_KEY_PREFIX + id);
      }
    }
    if (typeof storage.length === 'number' && typeof storage.key === 'function' && typeof storage.removeItem === 'function') {
      const toRemove = [];
      for (let i = 0; i < storage.length; i++) {
        const k = storage.key(i);
        if (typeof k === 'string' && k.startsWith(STORAGE_KEY_PREFIX)) {
          toRemove.push(k);
        }
      }
      for (const k of toRemove) {
        storage.removeItem(k);
      }
    }
    if (typeof storage.removeItem === 'function') {
      storage.removeItem(STORAGE_INDEX_KEY);
    }
  } catch (_) {}
}

export {
  MAX_MEM_ENTRIES,
  MAX_STORAGE_ENTRIES,
  MAX_STORAGE_BYTES,
  STORAGE_KEY_PREFIX,
  STORAGE_INDEX_KEY,
  getCachedTranscriptTail,
  setCachedTranscriptTail,
  scheduleCachedTranscriptTail,
  clearCachedTranscriptTail,
  clearAllCachedTranscriptTails
};
