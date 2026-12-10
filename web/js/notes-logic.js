export const NOTE_COLORS = Object.freeze([
  '',
  'blue',
  'cyan',
  'green',
  'yellow',
  'orange',
  'red'
]);

export const MAX_NOTE_TITLE_CHARS = 200;
export const MAX_NOTE_BODY_CHARS = 20000;
export const MAX_NOTE_ITEMS = 200;
export const MAX_NOTE_ITEM_TEXT_CHARS = 500;

export function generateClientNoteId() {
  if (typeof globalThis.crypto?.randomUUID === 'function') {
    return globalThis.crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  if (typeof globalThis.crypto?.getRandomValues === 'function') {
    globalThis.crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < 16; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function filterAndSortNotes(notes, { archived = false, query = '', workspaceId = '', projectId = '' } = {}) {
  const list = Array.isArray(notes) ? notes : [];
  const q = String(query || '').trim().toLowerCase();
  const wsId = String(workspaceId || '').trim();
  const projId = String(projectId || '').trim();

  return list
    .filter(n => n && !n.deleted_at && Boolean(n.archived) === Boolean(archived))
    .filter(n => !wsId || (n.workspace_id || '') === wsId)
    .filter(n => !projId || (n.project_id || '') === projId)
    .filter(n => {
      if (!q) return true;
      if ((n.title || '').toLowerCase().includes(q)) return true;
      if ((n.body || '').toLowerCase().includes(q)) return true;
      if (Array.isArray(n.items) && n.items.some(i => (i?.text || '').toLowerCase().includes(q))) {
        return true;
      }
      return false;
    })
    .sort((a, b) => {
      const pinDiff = Number(Boolean(b.pinned)) - Number(Boolean(a.pinned));
      if (pinDiff !== 0) return pinDiff;
      const ta = Date.parse(a.updated_at || '') || 0;
      const tb = Date.parse(b.updated_at || '') || 0;
      return tb - ta;
    });
}

export function splitChecklistItems(items) {
  const list = Array.isArray(items) ? items : [];
  const open = [];
  const completed = [];
  for (const item of list) {
    if (!item) continue;
    if (item.checked) completed.push(item);
    else open.push(item);
  }
  return { open, completed };
}

export function convertNoteKind(note, targetKind) {
  const kind = targetKind === 'checklist' ? 'checklist' : 'text';
  if (!note || note.kind === kind) return note;

  if (kind === 'checklist') {
    const lines = String(note.body || '')
      .split(/\r?\n/)
      .map(s => s.trim())
      .filter(Boolean)
      .slice(0, MAX_NOTE_ITEMS);
    return {
      ...note,
      kind: 'checklist',
      body: '',
      items: lines.map((text, idx) => ({
        id: generateClientNoteId(),
        text: text.slice(0, MAX_NOTE_ITEM_TEXT_CHARS),
        checked: false,
        order: idx
      }))
    };
  }

  const body = (Array.isArray(note.items) ? note.items : [])
    .map(i => i?.text || '')
    .filter(Boolean)
    .join('\n')
    .slice(0, MAX_NOTE_BODY_CHARS);
  return {
    ...note,
    kind: 'text',
    body,
    items: []
  };
}

export function reorderChecklistItems(items, fromIndex, toIndex) {
  const list = Array.isArray(items) ? items.slice() : [];
  if (fromIndex < 0 || fromIndex >= list.length || toIndex < 0 || toIndex >= list.length || fromIndex === toIndex) {
    return list;
  }
  const [moved] = list.splice(fromIndex, 1);
  list.splice(toIndex, 0, moved);
  return list.map((item, idx) => ({ ...item, order: idx }));
}

export function formatNoteRelativeTime(isoString, nowMs = Date.now()) {
  const ts = Date.parse(isoString || '');
  if (!Number.isFinite(ts)) return '';
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000));
  if (diffSec < 45) return 'just now';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return `${diffDay}d ago`;
  return new Date(ts).toLocaleDateString();
}
