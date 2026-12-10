import { fetchNotes, saveNote, deleteNote } from './api.js';
import { state } from './state.js';
import { getActiveWorkspace } from './workspaces.js';
import { showNoteContextMenu, hideNoteContextMenu } from './context-menu.js';
import {
  NOTE_COLORS,
  MAX_NOTE_TITLE_CHARS,
  MAX_NOTE_BODY_CHARS,
  MAX_NOTE_ITEMS,
  MAX_NOTE_ITEM_TEXT_CHARS,
  generateClientNoteId,
  filterAndSortNotes,
  splitChecklistItems,
  convertNoteKind,
  reorderChecklistItems,
  formatNoteRelativeTime
} from './notes-logic.js';

let allNotes = [];
let viewArchived = false;
let searchQuery = '';
let selectedProjectId = '';
let lastWorkspaceId = null;
let isLoading = false;
let isOffline = false;
let notesDirty = false;
let errorMessage = '';
let pendingRetryFn = null;

let captureKind = 'text';
let capturePinned = false;
let captureColor = '';
let captureDraftId = null;
let captureSaving = false;

let editingNote = null;
let modalShowCompleted = false;
let draggedItemIndex = null;

const toggleTimers = new Map();

function cancelPendingToggleSave(noteId) {
  const existing = toggleTimers.get(noteId);
  if (existing) {
    clearTimeout(existing);
    toggleTimers.delete(noteId);
  }
}

function el(id) {
  return document.getElementById(id);
}

function isNotesViewVisible() {
  const view = el('notesView');
  if (!view) return true;
  return view.style.display !== 'none';
}

function getActiveWorkspaceId() {
  return getActiveWorkspace(state)?.id || '';
}

function listProjectsForWorkspace(workspaceId) {
  const wsId = String(workspaceId || '').trim();
  if (!wsId || !Array.isArray(state.workspaces)) return [];
  const ws = state.workspaces.find(w => w && w.id === wsId);
  return Array.isArray(ws?.projects) ? ws.projects.filter(p => p && p.id) : [];
}

function resolveProjectName(projectId) {
  const id = String(projectId || '').trim();
  if (!id || !Array.isArray(state.workspaces)) return '';
  for (const ws of state.workspaces) {
    const projects = Array.isArray(ws?.projects) ? ws.projects : [];
    const match = projects.find(p => p && p.id === id);
    if (match) return match.name || match.id;
  }
  return '';
}

function populateProjectSelect(selectEl, workspaceId, currentProjectId, { emptyLabel = 'No project', disabled = false } = {}) {
  if (!selectEl) return '';
  const projects = listProjectsForWorkspace(workspaceId);
  selectEl.replaceChildren();
  if (projects.length === 0) {
    selectEl.style.display = 'none';
    selectEl.value = '';
    return '';
  }
  selectEl.style.display = '';
  selectEl.disabled = Boolean(disabled);
  const emptyOpt = document.createElement('option');
  emptyOpt.value = '';
  emptyOpt.textContent = emptyLabel;
  selectEl.appendChild(emptyOpt);

  projects.forEach((p) => {
    const opt = document.createElement('option');
    opt.value = p.id;
    opt.textContent = p.name || p.id;
    selectEl.appendChild(opt);
  });

  const cleanId = String(currentProjectId || '').trim();
  const matched = projects.some(p => p.id === cleanId) ? cleanId : '';
  selectEl.value = matched;
  return matched;
}

function setBannerState() {
  const errBanner = el('notesErrorBanner');
  const errText = el('notesErrorText');
  const offBanner = el('notesOfflineBanner');
  const view = el('notesView');

  if (errBanner && errText) {
    errText.textContent = errorMessage || '';
    errBanner.style.display = errorMessage ? 'flex' : 'none';
  }
  if (offBanner) {
    offBanner.style.display = isOffline ? 'flex' : 'none';
  }
  if (view) {
    view.classList.toggle('notes-offline', isOffline);
  }
}

function showError(msg, retryFn = null) {
  errorMessage = msg || 'Failed to sync note.';
  pendingRetryFn = retryFn;
  setBannerState();
  const modalErr = el('noteModalError');
  if (modalErr && el('noteEditModal')?.open) {
    modalErr.textContent = errorMessage;
    modalErr.style.display = 'flex';
  }
}

function clearError() {
  errorMessage = '';
  pendingRetryFn = null;
  setBannerState();
  const modalErr = el('noteModalError');
  if (modalErr) {
    modalErr.textContent = '';
    modalErr.style.display = 'none';
  }
}

export function setNotesOffline(offline) {
  const next = Boolean(offline);
  if (isOffline === next) return;
  isOffline = next;
  setBannerState();
  if (!isOffline) {
    refreshNotes();
  }
}

export async function refreshNotes({ federated = false } = {}) {
  if (notesDirty && isNotesViewVisible()) {
    renderNotes();
  }
  const showSkeleton = allNotes.length === 0;
  let skeletonTimer = null;
  if (showSkeleton) {
    skeletonTimer = setTimeout(() => {
      isLoading = true;
      renderNotes();
    }, 150);
  }

  try {
    const notes = await fetchNotes({ includeArchived: true, federated });
    if (skeletonTimer) clearTimeout(skeletonTimer);
    isLoading = false;
    isOffline = false;
    allNotes = Array.isArray(notes) ? notes : [];
    clearError();
    renderNotes();
  } catch (err) {
    if (skeletonTimer) clearTimeout(skeletonTimer);
    isLoading = false;
    if (!navigator.onLine || /Failed to fetch|NetworkError/i.test(err?.message || '')) {
      isOffline = true;
      setBannerState();
    } else {
      showError(err?.message || 'Failed to load notes.', () => refreshNotes({ federated }));
    }
    renderNotes();
  }
}

function upsertLocalNote(saved) {
  const idx = allNotes.findIndex(n => n.id === saved.id);
  if (idx >= 0) allNotes[idx] = saved;
  else allNotes.unshift(saved);
}

async function deleteNoteById(id) {
  if (!id || isOffline) return;
  cancelPendingToggleSave(id);
  try {
    await deleteNote(id);
    allNotes = allNotes.filter(n => n.id !== id);
    if (editingNote && editingNote.id === id) {
      editingNote = null;
      el('noteEditModal')?.close();
    }
    clearError();
    renderNotes();
  } catch (err) {
    showError(err?.message || 'Failed to delete note.');
  }
}

function scheduleInlineToggleSave(note) {
  const existing = toggleTimers.get(note.id);
  if (existing) clearTimeout(existing);
  const timer = setTimeout(async () => {
    toggleTimers.delete(note.id);
    try {
      const saved = await saveNote(note);
      upsertLocalNote(saved);
      clearError();
      renderNotes();
    } catch (err) {
      showError(err?.message || 'Failed to update checklist item.', () => scheduleInlineToggleSave(note));
    }
  }, 200);
  toggleTimers.set(note.id, timer);
}

function createNoteCard(note) {
  const card = document.createElement('article');
  card.className = 'note-card';
  card.dataset.color = note.color || '';
  card.tabIndex = 0;
  card.setAttribute('role', 'button');
  card.setAttribute('aria-label', `Edit note ${note.title || 'Untitled'}`);

  const head = document.createElement('div');
  head.className = 'note-card-head';

  const titleEl = document.createElement('div');
  titleEl.className = 'note-card-title';
  titleEl.textContent = note.title || (note.kind === 'checklist' ? 'Checklist' : 'Untitled note');
  head.appendChild(titleEl);

  const pinBtn = document.createElement('button');
  pinBtn.type = 'button';
  pinBtn.className = 'note-icon-btn note-card-pin';
  pinBtn.textContent = note.pinned ? '📌' : '📍';
  pinBtn.setAttribute('aria-label', note.pinned ? 'Unpin note' : 'Pin note');
  pinBtn.title = note.pinned ? 'Unpin' : 'Pin';
  pinBtn.addEventListener('click', async (e) => {
    e.stopPropagation();
    if (isOffline) return;
    const updated = { ...note, pinned: !note.pinned };
    upsertLocalNote(updated);
    renderNotes();
    try {
      const saved = await saveNote(updated);
      upsertLocalNote(saved);
      clearError();
      renderNotes();
    } catch (err) {
      showError(err?.message || 'Failed to pin note.');
      await refreshNotes();
    }
  });
  head.appendChild(pinBtn);
  card.appendChild(head);

  if (note.kind === 'checklist') {
    const { open, completed } = splitChecklistItems(note.items);
    const ul = document.createElement('ul');
    ul.className = 'note-checklist';

    open.slice(0, 8).forEach((item) => {
      const li = document.createElement('li');
      li.className = 'note-check-item';
      const cb = document.createElement('input');
      cb.type = 'checkbox';
      cb.checked = false;
      cb.disabled = isOffline;
      cb.setAttribute('aria-label', item.text || 'Checklist item');
      cb.addEventListener('click', (e) => e.stopPropagation());
      cb.addEventListener('change', () => {
        const nextItems = (note.items || []).map(it => it.id === item.id ? { ...it, checked: true } : it);
        const updated = { ...note, items: nextItems, updated_at: new Date().toISOString() };
        upsertLocalNote(updated);
        renderNotes();
        scheduleInlineToggleSave(updated);
      });
      const textSpan = document.createElement('span');
      textSpan.textContent = item.text;
      li.append(cb, textSpan);
      ul.appendChild(li);
    });
    card.appendChild(ul);

    if (open.length > 8) {
      const more = document.createElement('div');
      more.className = 'note-completed-fold';
      more.textContent = `+${open.length - 8} more open items`;
      card.appendChild(more);
    }

    if (completed.length > 0) {
      const fold = document.createElement('div');
      fold.className = 'note-completed-fold';
      fold.textContent = `✓ ${completed.length} completed item${completed.length > 1 ? 's' : ''}`;
      card.appendChild(fold);
    }
  } else {
    const bodyEl = document.createElement('div');
    bodyEl.className = 'note-card-body';
    const raw = note.body || '';
    bodyEl.textContent = raw.length > 420 ? `${raw.slice(0, 420)}…` : raw;
    card.appendChild(bodyEl);
  }

  const foot = document.createElement('div');
  foot.className = 'note-card-foot';
  const ts = document.createElement('span');
  ts.textContent = formatNoteRelativeTime(note.updated_at);
  const badge = document.createElement('span');
  badge.textContent = note.kind === 'checklist' ? 'Checklist' : 'Text';
  const projectName = resolveProjectName(note.project_id);
  if (projectName) {
    const projBadge = document.createElement('span');
    projBadge.className = 'note-card-project';
    projBadge.textContent = projectName;
    projBadge.title = projectName;
    foot.append(ts, projBadge, badge);
  } else {
    foot.append(ts, badge);
  }
  card.appendChild(foot);

  card.addEventListener('click', () => openNoteModal(note));
  card.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    e.stopPropagation();
    showNoteContextMenu(e.clientX, e.clientY, note);
  });
  card.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      openNoteModal(note);
    }
  });
  return card;
}

export function renderNotes() {
  if (!isNotesViewVisible()) {
    notesDirty = true;
    return;
  }
  notesDirty = false;

  const skeleton = el('notesSkeletonGrid');
  const emptyBox = el('notesEmptyState');
  const content = el('notesGridContent');
  const pinnedSec = el('notesPinnedSection');
  const othersLabel = el('notesOthersLabel');
  const pinnedGrid = el('notesPinnedGrid');
  const othersGrid = el('notesOthersGrid');

  if (!content) return;

  const activeWs = getActiveWorkspace(state);
  const activeWsId = activeWs?.id || '';
  if (lastWorkspaceId !== null && activeWsId !== lastWorkspaceId) {
    selectedProjectId = '';
  }
  lastWorkspaceId = activeWsId;

  selectedProjectId = populateProjectSelect(el('notesProjectFilter'), activeWsId, selectedProjectId, {
    emptyLabel: 'All projects'
  });

  const captureBox = el('notesCaptureBox');
  const captureProjSel = el('noteCaptureProject');
  const captureProjTarget = (
    captureBox
    && captureBox.classList.contains('expanded')
    && captureProjSel
    && captureProjSel.style.display !== 'none'
  )
    ? captureProjSel.value
    : selectedProjectId;
  populateProjectSelect(captureProjSel, activeWsId, captureProjTarget, {
    emptyLabel: 'No project',
    disabled: isOffline
  });

  const scopedNotes = allNotes.filter(
    n => n && !n.deleted_at
      && (!activeWsId || (n.workspace_id || '') === activeWsId)
      && (!selectedProjectId || (n.project_id || '') === selectedProjectId)
  );
  const activeCount = scopedNotes.filter(n => !n.archived).length;
  const archivedCount = scopedNotes.filter(n => n.archived).length;
  const activeCountEl = el('notesActiveCount');
  const archivedCountEl = el('notesArchivedCount');
  if (activeCountEl) activeCountEl.textContent = String(activeCount);
  if (archivedCountEl) archivedCountEl.textContent = String(archivedCount);

  if (skeleton) skeleton.style.display = isLoading ? 'grid' : 'none';
  if (isLoading) {
    if (emptyBox) emptyBox.style.display = 'none';
    content.style.display = 'none';
    return;
  }

  const visible = filterAndSortNotes(allNotes, {
    archived: viewArchived,
    query: searchQuery,
    workspaceId: activeWsId,
    projectId: selectedProjectId
  });

  if (visible.length === 0) {
    content.style.display = 'none';
    if (emptyBox) {
      emptyBox.style.display = 'block';
      const titleEl = el('notesEmptyTitle');
      const descEl = el('notesEmptyDesc');
      const actionBtn = el('notesEmptyActionBtn');
      if (searchQuery.trim()) {
        if (titleEl) titleEl.textContent = `No notes match "${searchQuery.trim()}"`;
        if (descEl) descEl.textContent = 'Try another keyword or clear your search filter.';
        if (actionBtn) actionBtn.textContent = 'Clear search';
      } else if (viewArchived) {
        if (titleEl) titleEl.textContent = 'No archived notes';
        if (descEl) descEl.textContent = 'Archived notes appear here when you move them out of Active.';
        if (actionBtn) actionBtn.textContent = 'Back to Active';
      } else {
        const wsSuffix = activeWs?.name ? ` in ${activeWs.name}` : '';
        if (titleEl) titleEl.textContent = 'No notes yet';
        if (descEl) descEl.textContent = `Capture a quick thought or checklist above${wsSuffix}. Notes sync automatically across Ackbar hosts.`;
        if (actionBtn) actionBtn.textContent = 'Take a note';
      }
    }
    return;
  }

  if (emptyBox) emptyBox.style.display = 'none';
  content.style.display = 'block';

  const pinned = visible.filter(n => n.pinned);
  const others = visible.filter(n => !n.pinned);

  if (pinnedGrid) pinnedGrid.replaceChildren(...pinned.map(createNoteCard));
  if (othersGrid) othersGrid.replaceChildren(...others.map(createNoteCard));
  if (pinnedSec) pinnedSec.style.display = pinned.length > 0 ? 'block' : 'none';
  if (othersLabel) othersLabel.style.display = (pinned.length > 0 && others.length > 0) ? 'block' : 'none';
}

function resetCaptureDraft() {
  captureKind = 'text';
  capturePinned = false;
  captureColor = '';
  captureDraftId = null;
  const box = el('notesCaptureBox');
  if (box) {
    box.classList.remove('expanded');
    box.dataset.color = '';
  }
  const titleEl = el('notesCaptureTitle');
  const bodyEl = el('notesCaptureBody');
  if (titleEl) titleEl.value = '';
  if (bodyEl) {
    bodyEl.value = '';
    bodyEl.placeholder = 'Take a note...';
  }
  el('notesCaptureToggleKind')?.setAttribute('aria-pressed', 'false');
  el('notesCaptureTogglePin')?.setAttribute('aria-pressed', 'false');
  document.querySelectorAll('#notesCaptureSwatches .note-swatch').forEach(s => {
    s.setAttribute('aria-pressed', String(s.dataset.color === ''));
  });
  populateProjectSelect(el('noteCaptureProject'), getActiveWorkspaceId(), selectedProjectId, {
    emptyLabel: 'No project',
    disabled: isOffline
  });
}

async function submitCaptureNote() {
  if (captureSaving || isOffline) return;
  const title = (el('notesCaptureTitle')?.value || '').trim();
  const rawBody = el('notesCaptureBody')?.value || '';
  if (!title && !rawBody.trim()) {
    resetCaptureDraft();
    return;
  }

  if (!captureDraftId) {
    captureDraftId = generateClientNoteId();
  }

  const captureProjEl = el('noteCaptureProject');
  const captureProjectId = captureProjEl
    ? (captureProjEl.style.display !== 'none' ? (captureProjEl.value || '') : '')
    : selectedProjectId;

  const payload = {
    id: captureDraftId,
    title: title.slice(0, MAX_NOTE_TITLE_CHARS),
    kind: captureKind,
    color: captureColor,
    pinned: capturePinned,
    archived: false,
    workspace_id: getActiveWorkspaceId(),
    project_id: captureProjectId,
    body: captureKind === 'text' ? rawBody.slice(0, MAX_NOTE_BODY_CHARS) : '',
    items: captureKind === 'checklist'
      ? rawBody.split(/\r?\n/).map(s => s.trim()).filter(Boolean).slice(0, MAX_NOTE_ITEMS).map((text, idx) => ({
          id: generateClientNoteId(),
          text: text.slice(0, MAX_NOTE_ITEM_TEXT_CHARS),
          checked: false,
          order: idx
        }))
      : []
  };

  captureSaving = true;
  const saveBtn = el('notesCaptureSaveBtn');
  if (saveBtn) {
    saveBtn.disabled = true;
    saveBtn.textContent = 'Saving…';
  }

  try {
    const saved = await saveNote(payload);
    upsertLocalNote(saved);
    clearError();
    resetCaptureDraft();
    renderNotes();
  } catch (err) {
    showError(err?.message || 'Failed to save note. Your draft is preserved.', submitCaptureNote);
  } finally {
    captureSaving = false;
    if (saveBtn) {
      saveBtn.disabled = false;
      saveBtn.textContent = 'Save';
    }
  }
}

function renderModalChecklist() {
  const container = el('noteModalChecklist');
  if (!container || !editingNote) return;
  container.replaceChildren();

  const { open, completed } = splitChecklistItems(editingNote.items);

  open.forEach((item, openIdx) => {
    const row = document.createElement('div');
    row.className = 'note-modal-check-row';
    row.draggable = true;

    row.addEventListener('dragstart', () => { draggedItemIndex = openIdx; });
    row.addEventListener('dragover', (e) => { e.preventDefault(); });
    row.addEventListener('drop', (e) => {
      e.preventDefault();
      if (draggedItemIndex === null || draggedItemIndex === openIdx) return;
      const reorderedOpen = reorderChecklistItems(open, draggedItemIndex, openIdx);
      editingNote.items = [...reorderedOpen, ...completed].map((it, idx) => ({ ...it, order: idx }));
      draggedItemIndex = null;
      renderModalChecklist();
    });

    const handle = document.createElement('span');
    handle.className = 'note-drag-handle';
    handle.textContent = '⋮⋮';
    handle.title = 'Drag to reorder';

    const cb = document.createElement('input');
    cb.type = 'checkbox';
    cb.checked = false;
    cb.setAttribute('aria-label', item.text || 'Checklist item');
    cb.addEventListener('change', () => {
      item.checked = true;
      renderModalChecklist();
    });

    const inp = document.createElement('input');
    inp.type = 'text';
    inp.maxLength = MAX_NOTE_ITEM_TEXT_CHARS;
    inp.value = item.text;
    inp.placeholder = 'List item';
    inp.addEventListener('input', () => { item.text = inp.value; });

    const rm = document.createElement('button');
    rm.type = 'button';
    rm.className = 'note-icon-btn';
    rm.textContent = '✕';
    rm.setAttribute('aria-label', 'Remove item');
    rm.addEventListener('click', () => {
      editingNote.items = editingNote.items.filter(it => it.id !== item.id);
      renderModalChecklist();
    });

    row.append(handle, cb, inp, rm);
    container.appendChild(row);
  });

  const addBtn = document.createElement('button');
  addBtn.type = 'button';
  addBtn.className = 'btn btn-secondary btn-sm note-add-item-btn';
  addBtn.textContent = '+ Add item';
  addBtn.addEventListener('click', () => {
    editingNote.items = [
      ...(editingNote.items || []),
      { id: generateClientNoteId(), text: '', checked: false, order: (editingNote.items || []).length }
    ];
    renderModalChecklist();
    const inputs = container.querySelectorAll('input[type="text"]');
    if (inputs.length > 0) inputs[inputs.length - 1].focus();
  });
  container.appendChild(addBtn);

  if (completed.length > 0) {
    const foldToggle = document.createElement('button');
    foldToggle.type = 'button';
    foldToggle.className = 'note-completed-toggle';
    foldToggle.textContent = `${modalShowCompleted ? '▾' : '▸'} Completed (${completed.length})`;
    foldToggle.addEventListener('click', () => {
      modalShowCompleted = !modalShowCompleted;
      renderModalChecklist();
    });
    container.appendChild(foldToggle);

    if (modalShowCompleted) {
      completed.forEach((item) => {
        const row = document.createElement('div');
        row.className = 'note-modal-check-row done';
        const cb = document.createElement('input');
        cb.type = 'checkbox';
        cb.checked = true;
        cb.setAttribute('aria-label', item.text || 'Completed item');
        cb.addEventListener('change', () => {
          item.checked = false;
          renderModalChecklist();
        });
        const inp = document.createElement('input');
        inp.type = 'text';
        inp.maxLength = MAX_NOTE_ITEM_TEXT_CHARS;
        inp.value = item.text;
        inp.addEventListener('input', () => { item.text = inp.value; });
        const rm = document.createElement('button');
        rm.type = 'button';
        rm.className = 'note-icon-btn';
        rm.textContent = '✕';
        rm.setAttribute('aria-label', 'Remove item');
        rm.addEventListener('click', () => {
          editingNote.items = editingNote.items.filter(it => it.id !== item.id);
          renderModalChecklist();
        });
        row.append(cb, inp, rm);
        container.appendChild(row);
      });
    }
  }
}

function syncModalUI() {
  const modal = el('noteEditModal');
  if (!modal || !editingNote) return;
  modal.dataset.color = editingNote.color || '';
  const titleEl = el('noteModalTitle');
  const bodyEl = el('noteModalBody');
  const checkEl = el('noteModalChecklist');
  if (titleEl) titleEl.value = editingNote.title || '';
  if (bodyEl) {
    bodyEl.value = editingNote.body || '';
    bodyEl.style.display = editingNote.kind === 'text' ? 'block' : 'none';
  }
  if (checkEl) {
    checkEl.style.display = editingNote.kind === 'checklist' ? 'flex' : 'none';
    if (editingNote.kind === 'checklist') renderModalChecklist();
  }
  el('noteModalPinBtn')?.setAttribute('aria-pressed', String(Boolean(editingNote.pinned)));
  el('noteModalKindBtn')?.setAttribute('aria-pressed', String(editingNote.kind === 'checklist'));
  const archBtn = el('noteModalArchiveBtn');
  if (archBtn) archBtn.textContent = editingNote.archived ? 'Unarchive' : 'Archive';
  document.querySelectorAll('#noteModalSwatches .note-swatch').forEach(s => {
    s.setAttribute('aria-pressed', String(s.dataset.color === (editingNote.color || '')));
  });
  const wsSelect = el('noteModalWorkspace');
  if (wsSelect) {
    const workspaces = Array.isArray(state.workspaces) ? state.workspaces : [];
    wsSelect.replaceChildren();
    if (workspaces.length === 0) {
      wsSelect.style.display = 'none';
    } else {
      wsSelect.style.display = '';
      wsSelect.disabled = isOffline;
      const currentWsId = editingNote.workspace_id || '';
      const hasCurrent = workspaces.some(ws => ws && ws.id === currentWsId);
      if (!hasCurrent) {
        const placeholder = document.createElement('option');
        placeholder.value = currentWsId;
        placeholder.textContent = currentWsId ? 'Unknown workspace' : 'Unassigned';
        wsSelect.appendChild(placeholder);
      }
      workspaces.forEach((ws) => {
        if (!ws || !ws.id) return;
        const opt = document.createElement('option');
        opt.value = ws.id;
        opt.textContent = ws.name || ws.id;
        wsSelect.appendChild(opt);
      });
      wsSelect.value = currentWsId;
    }
  }
  syncModalProjectSelect();
}

function syncModalProjectSelect() {
  const projSelect = el('noteModalProject');
  if (!projSelect || !editingNote) return;
  populateProjectSelect(projSelect, editingNote.workspace_id || '', editingNote.project_id || '', {
    emptyLabel: 'No project',
    disabled: isOffline
  });
}

function openNoteModal(note) {
  const modal = el('noteEditModal');
  if (!modal) return;
  cancelPendingToggleSave(note.id);
  clearError();
  editingNote = {
    ...note,
    items: Array.isArray(note.items) ? note.items.map(i => ({ ...i })) : []
  };
  modalShowCompleted = false;
  syncModalUI();
  if (typeof modal.showModal === 'function') modal.showModal();
}

async function saveAndCloseModal() {
  const modal = el('noteEditModal');
  if (!editingNote || isOffline) {
    modal?.close();
    return;
  }
  cancelPendingToggleSave(editingNote.id);
  editingNote.title = (el('noteModalTitle')?.value || '').trim().slice(0, MAX_NOTE_TITLE_CHARS);
  if (editingNote.kind === 'text') {
    editingNote.body = (el('noteModalBody')?.value || '').slice(0, MAX_NOTE_BODY_CHARS);
  } else {
    editingNote.items = (editingNote.items || [])
      .filter(i => (i.text || '').trim() !== '')
      .map((i, idx) => ({ ...i, text: i.text.trim().slice(0, MAX_NOTE_ITEM_TEXT_CHARS), order: idx }));
  }

  const wsSelect = el('noteModalWorkspace');
  if (wsSelect && wsSelect.style.display !== 'none') {
    editingNote.workspace_id = wsSelect.value || '';
  }
  const projSelect = el('noteModalProject');
  if (projSelect && projSelect.style.display !== 'none') {
    editingNote.project_id = projSelect.value || '';
  } else if (
    (Array.isArray(state.workspaces) ? state.workspaces : []).some(w => w && w.id === editingNote.workspace_id)
    && !listProjectsForWorkspace(editingNote.workspace_id).some(p => p.id === editingNote.project_id)
  ) {
    editingNote.project_id = '';
  }

  const doneBtn = el('noteModalDoneBtn');
  if (doneBtn) {
    doneBtn.disabled = true;
    doneBtn.textContent = 'Saving…';
  }
  try {
    const saved = await saveNote(editingNote);
    upsertLocalNote(saved);
    clearError();
    editingNote = null;
    modal?.close();
    renderNotes();
  } catch (err) {
    showError(err?.message || 'Failed to save note changes.', saveAndCloseModal);
  } finally {
    if (doneBtn) {
      doneBtn.disabled = false;
      doneBtn.textContent = 'Done';
    }
  }
}

function populateSwatches(containerId, onSelect) {
  const wrap = el(containerId);
  if (!wrap) return;
  wrap.replaceChildren();
  NOTE_COLORS.forEach((c) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'note-swatch';
    btn.dataset.color = c;
    btn.setAttribute('aria-label', c ? `${c} tint` : 'Default color');
    btn.setAttribute('aria-pressed', String(c === ''));
    btn.addEventListener('click', () => onSelect(c, btn));
    wrap.appendChild(btn);
  });
}

export function initNotes() {
  populateSwatches('notesCaptureSwatches', (c, btn) => {
    captureColor = c;
    const box = el('notesCaptureBox');
    if (box) box.dataset.color = c;
    document.querySelectorAll('#notesCaptureSwatches .note-swatch').forEach(s => {
      s.setAttribute('aria-pressed', String(s === btn));
    });
  });

  populateSwatches('noteModalSwatches', (c, btn) => {
    if (!editingNote) return;
    editingNote.color = c;
    const modal = el('noteEditModal');
    if (modal) modal.dataset.color = c;
    document.querySelectorAll('#noteModalSwatches .note-swatch').forEach(s => {
      s.setAttribute('aria-pressed', String(s === btn));
    });
  });

  el('notesCaptureExpandBtn')?.addEventListener('click', () => {
    if (!captureDraftId) {
      populateProjectSelect(el('noteCaptureProject'), getActiveWorkspaceId(), selectedProjectId, {
        emptyLabel: 'No project',
        disabled: isOffline
      });
    }
    el('notesCaptureBox')?.classList.add('expanded');
    el('notesCaptureTitle')?.focus();
  });

  el('notesCaptureNewListBtn')?.addEventListener('click', () => {
    captureKind = 'checklist';
    if (!captureDraftId) {
      populateProjectSelect(el('noteCaptureProject'), getActiveWorkspaceId(), selectedProjectId, {
        emptyLabel: 'No project',
        disabled: isOffline
      });
    }
    el('notesCaptureBox')?.classList.add('expanded');
    el('notesCaptureToggleKind')?.setAttribute('aria-pressed', 'true');
    const bodyEl = el('notesCaptureBody');
    if (bodyEl) {
      bodyEl.placeholder = 'Enter one checklist item per line...';
      bodyEl.focus();
    }
  });

  el('notesCaptureToggleKind')?.addEventListener('click', (e) => {
    captureKind = captureKind === 'text' ? 'checklist' : 'text';
    e.currentTarget.setAttribute('aria-pressed', String(captureKind === 'checklist'));
    const bodyEl = el('notesCaptureBody');
    if (bodyEl) {
      bodyEl.placeholder = captureKind === 'checklist'
        ? 'Enter one checklist item per line...'
        : 'Take a note...';
    }
  });

  el('notesCaptureTogglePin')?.addEventListener('click', (e) => {
    capturePinned = !capturePinned;
    e.currentTarget.setAttribute('aria-pressed', String(capturePinned));
  });

  el('notesCaptureCancelBtn')?.addEventListener('click', () => resetCaptureDraft());
  el('notesCaptureSaveBtn')?.addEventListener('click', () => submitCaptureNote());

  document.addEventListener('click', (e) => {
    const box = el('notesCaptureBox');
    if (!box || !box.classList.contains('expanded')) return;
    if (!box.contains(e.target)) {
      submitCaptureNote();
    }
  });

  const searchInput = el('notesSearchInput');
  const searchClear = el('notesSearchClear');
  searchInput?.addEventListener('input', () => {
    searchQuery = searchInput.value;
    if (searchClear) searchClear.style.display = searchQuery ? 'grid' : 'none';
    renderNotes();
  });
  searchClear?.addEventListener('click', () => {
    if (searchInput) searchInput.value = '';
    searchQuery = '';
    searchClear.style.display = 'none';
    renderNotes();
  });

  el('notesFilterActive')?.addEventListener('click', () => {
    viewArchived = false;
    el('notesFilterActive')?.setAttribute('aria-pressed', 'true');
    el('notesFilterArchived')?.setAttribute('aria-pressed', 'false');
    renderNotes();
  });
  el('notesFilterArchived')?.addEventListener('click', () => {
    viewArchived = true;
    el('notesFilterActive')?.setAttribute('aria-pressed', 'false');
    el('notesFilterArchived')?.setAttribute('aria-pressed', 'true');
    renderNotes();
  });

  el('notesEmptyActionBtn')?.addEventListener('click', () => {
    if (searchQuery.trim()) {
      if (searchInput) searchInput.value = '';
      searchQuery = '';
      if (searchClear) searchClear.style.display = 'none';
      renderNotes();
      return;
    }
    if (viewArchived) {
      el('notesFilterActive')?.click();
      return;
    }
    el('notesCaptureExpandBtn')?.click();
  });

  el('notesRetryErrorBtn')?.addEventListener('click', () => {
    const fn = pendingRetryFn;
    clearError();
    if (typeof fn === 'function') fn();
    else refreshNotes();
  });
  el('notesRetryOfflineBtn')?.addEventListener('click', () => refreshNotes());

  el('notesProjectFilter')?.addEventListener('change', (e) => {
    selectedProjectId = e.target.value || '';
    renderNotes();
  });

  el('noteEditModal')?.addEventListener('close', () => {
    editingNote = null;
    draggedItemIndex = null;
    clearError();
  });

  el('noteModalWorkspace')?.addEventListener('change', (e) => {
    if (!editingNote) return;
    editingNote.workspace_id = e.target.value || '';
    editingNote.project_id = '';
    syncModalProjectSelect();
  });

  el('noteModalProject')?.addEventListener('change', (e) => {
    if (!editingNote) return;
    editingNote.project_id = e.target.value || '';
  });

  el('noteModalDoneBtn')?.addEventListener('click', () => saveAndCloseModal());
  el('noteModalPinBtn')?.addEventListener('click', () => {
    if (!editingNote) return;
    editingNote.pinned = !editingNote.pinned;
    syncModalUI();
  });
  el('noteModalKindBtn')?.addEventListener('click', () => {
    if (!editingNote) return;
    if (editingNote.kind === 'text') {
      editingNote.body = el('noteModalBody')?.value || '';
    }
    editingNote = convertNoteKind(editingNote, editingNote.kind === 'text' ? 'checklist' : 'text');
    syncModalUI();
  });
  el('noteModalArchiveBtn')?.addEventListener('click', async () => {
    if (!editingNote) return;
    editingNote.archived = !editingNote.archived;
    await saveAndCloseModal();
  });
  el('noteModalDeleteBtn')?.addEventListener('click', async () => {
    await deleteNoteById(editingNote?.id);
  });
  el('ncmItemDelete')?.addEventListener('click', async (e) => {
    e.stopPropagation();
    const note = state.contextMenuNote;
    hideNoteContextMenu();
    await deleteNoteById(note?.id);
  });
}
