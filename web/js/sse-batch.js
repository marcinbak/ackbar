const IGNORED_METADATA_KEYS = new Set(['metadata_updated_at', 'updated_at']);

function valuesEqual(a, b) {
  if (a === b) return true;
  if (a == null || b == null || typeof a !== 'object' || typeof b !== 'object') {
    return false;
  }
  return JSON.stringify(a) === JSON.stringify(b);
}

export function mergeSessionUpdate(existing, updatedSess, isRawNameFn = () => false) {
  const normalizedRunningSubagents = typeof updatedSess.running_subagents === 'number'
    ? updatedSess.running_subagents
    : 0;
  if (!existing) {
    return { ...updatedSess, running_subagents: normalizedRunningSubagents };
  }
  const mergedName = (!isRawNameFn(updatedSess.name) || isRawNameFn(existing.name))
    ? (updatedSess.name || existing.name)
    : existing.name;
  return {
    ...existing,
    ...updatedSess,
    name: mergedName,
    model: updatedSess.model || '',
    effort: updatedSess.effort || '',
    resolved_model: updatedSess.resolved_model || '',
    running_subagents: normalizedRunningSubagents
  };
}

export function hasMeaningfulSessionChange(existing, merged) {
  if (!existing) return true;
  const keys = new Set([...Object.keys(existing), ...Object.keys(merged)]);
  for (const key of keys) {
    if (IGNORED_METADATA_KEYS.has(key)) continue;
    if (!valuesEqual(existing[key], merged[key])) {
      return true;
    }
  }
  return false;
}

export function createSessionUpdateBatcher({ onFlush, scheduleFrame } = {}) {
  const pending = new Map();
  let scheduled = false;

  const schedule = typeof scheduleFrame === 'function'
    ? scheduleFrame
    : (cb) => (typeof requestAnimationFrame === 'function'
      ? requestAnimationFrame(cb)
      : setTimeout(cb, 16));

  function flush() {
    scheduled = false;
    if (pending.size === 0) return [];
    const batch = Array.from(pending.values());
    pending.clear();
    if (typeof onFlush === 'function') {
      onFlush(batch);
    }
    return batch;
  }

  function enqueue(updatedSess) {
    if (!updatedSess || !updatedSess.id) return;
    pending.set(updatedSess.id, updatedSess);
    if (!scheduled) {
      scheduled = true;
      schedule(() => flush());
    }
  }

  function deletePending(sessionId) {
    pending.delete(sessionId);
  }

  function hasPending(sessionId) {
    return pending.has(sessionId);
  }

  function size() {
    return pending.size;
  }

  return {
    enqueue,
    flush,
    deletePending,
    hasPending,
    size
  };
}
