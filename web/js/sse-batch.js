const IGNORED_METADATA_KEYS = new Set(['metadata_updated_at', 'updated_at']);

// Go agent.Session marks optional/boolean fields omitempty, so omitted keys represent zero values on clear.
const SESSION_ZERO_DEFAULTS = {
  host: '',
  hostUrl: '',
  name: '',
  blocked: null,
  extra_dirs: null,
  is_unread: false,
  is_done: false,
  is_later: false,
  is_supervisor: false,
  archived: false,
  yolo_mode: false,
  deleted: false,
  host_offline: false,
  context_pct: 0,
  running_subagents: 0,
  activity: '',
  node_path: '',
  workspace_id: '',
  project_id: '',
  subproject_id: '',
  entrypoint: '',
  kind: '',
  version: '',
  git_branch: '',
  custom_title: '',
  ai_title: '',
  ai_description: '',
  first_prompt: '',
  last_prompt: '',
  current_task_id: '',
  account_id: '',
  engine_type: '',
  model: '',
  resolved_model: '',
  effort: '',
  resolved_effort: '',
  permission_mode: '',
  old_id: '',
  migrated_to: ''
};

function valuesEqual(a, b) {
  if (a === b) return true;
  if (a == null || b == null || typeof a !== 'object' || typeof b !== 'object') {
    return false;
  }
  return JSON.stringify(a) === JSON.stringify(b);
}

function normalizeComparableValue(key, value) {
  if (value === undefined || value === null) {
    return Object.prototype.hasOwnProperty.call(SESSION_ZERO_DEFAULTS, key)
      ? SESSION_ZERO_DEFAULTS[key]
      : null;
  }
  return value;
}

export function mergeSessionUpdate(existing, updatedSess, isRawNameFn = () => false) {
  const normalizedRunningSubagents = typeof updatedSess.running_subagents === 'number'
    ? updatedSess.running_subagents
    : 0;
  if (!existing) {
    return {
      ...SESSION_ZERO_DEFAULTS,
      ...updatedSess,
      running_subagents: normalizedRunningSubagents
    };
  }
  const mergedName = (!isRawNameFn(updatedSess.name) || isRawNameFn(existing.name))
    ? (updatedSess.name || existing.name || '')
    : (existing.name || '');
  return {
    ...existing,
    ...SESSION_ZERO_DEFAULTS,
    ...updatedSess,
    host: updatedSess.host || existing.host || '',
    hostUrl: updatedSess.hostUrl !== undefined ? updatedSess.hostUrl : (existing.hostUrl || ''),
    name: mergedName,
    running_subagents: normalizedRunningSubagents
  };
}

export function hasMeaningfulSessionChange(existing, merged) {
  if (!existing) return true;
  const keys = new Set([...Object.keys(existing), ...Object.keys(merged)]);
  for (const key of keys) {
    if (IGNORED_METADATA_KEYS.has(key)) continue;
    const prevVal = normalizeComparableValue(key, existing[key]);
    const nextVal = normalizeComparableValue(key, merged[key]);
    if (!valuesEqual(prevVal, nextVal)) {
      return true;
    }
  }
  return false;
}

export function createSessionUpdateBatcher({ onFlush, scheduleFrame } = {}) {
  const pending = new Map();
  let scheduled = false;
  let seq = 0;

  const schedule = typeof scheduleFrame === 'function'
    ? scheduleFrame
    : (cb) => {
        const isHidden = typeof document !== 'undefined' && Boolean(document.hidden);
        if (!isHidden && typeof requestAnimationFrame === 'function') {
          return requestAnimationFrame(cb);
        }
        return setTimeout(cb, 16);
      };

  function flush() {
    scheduled = false;
    if (pending.size === 0) return [];
    const batch = Array.from(pending.values(), (entry) => entry.sess);
    pending.clear();
    if (typeof onFlush === 'function') {
      onFlush(batch);
    }
    return batch;
  }

  function enqueue(updatedSess) {
    if (!updatedSess || !updatedSess.id) return;
    pending.set(updatedSess.id, { sess: updatedSess, seq: ++seq });
    if (!scheduled) {
      scheduled = true;
      schedule(() => flush());
    }
  }

  function deletePending(sessionId) {
    pending.delete(sessionId);
  }

  function getSequence() {
    return seq;
  }

  function clearUpTo(maxSeq) {
    for (const [id, entry] of pending.entries()) {
      if (entry.seq <= maxSeq) {
        pending.delete(id);
      }
    }
  }

  function clear() {
    pending.clear();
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
    getSequence,
    clearUpTo,
    clear,
    hasPending,
    size
  };
}
