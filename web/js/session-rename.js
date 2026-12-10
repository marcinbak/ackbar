import { state } from './state.js';
import { showModal, hideModal } from './modals.js';
import { escapeHtml, getSessionBaseUrl } from './utils.js';
import { renderTree } from './tree.js';
import { updateOpenTabsState } from './tabs.js';
import { fetchSessions } from './api.js';

function applySessionTitle(session, getSessions, name, customTitle) {
  session.name = name;
  session.custom_title = customTitle;
  const list = typeof getSessions === 'function' ? getSessions() : null;
  if (Array.isArray(list)) {
    for (const entry of list) {
      if (entry && entry !== session && entry.id === session.id) {
        entry.name = name;
        entry.custom_title = customTitle;
      }
    }
  }
}

export async function renameSession(session, newName, deps = {}) {
  const trimmed = typeof newName === 'string' ? newName.trim() : String(newName ?? '').trim();
  if (!trimmed) {
    return { ok: false, error: 'Session name cannot be empty.' };
  }
  if (!session || !session.id) {
    return { ok: false, error: 'Session not found.' };
  }

  const resolveBaseUrl = deps.getSessionBaseUrl || getSessionBaseUrl;
  const refreshTree = deps.renderTree || renderTree;
  // tabs.js exports updateOpenTabsState; honor deps.updateOpenTabBadges for callers/tests.
  const refreshTabs = deps.updateOpenTabBadges || deps.updateOpenTabsState || updateOpenTabsState;
  const reloadSessions = deps.fetchSessions || fetchSessions;
  const getSessions = deps.getSessions || (() => state.sessions);
  const fetchFn = deps.fetch || globalThis.fetch;

  const baseUrl = (typeof resolveBaseUrl === 'function' ? resolveBaseUrl(session.id, session) : '') || '';
  const prevName = session.name;
  const prevCustomTitle = session.custom_title;

  applySessionTitle(session, getSessions, trimmed, trimmed);
  if (typeof refreshTree === 'function') refreshTree();
  if (typeof refreshTabs === 'function') refreshTabs();

  const url = `${baseUrl}/v1/sessions/control?id=${encodeURIComponent(session.id)}&action=rename`;
  try {
    const res = await fetchFn(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: trimmed })
    });
    if (!res || !res.ok) {
      let errMsg = '';
      if (res && typeof res.text === 'function') {
        try {
          errMsg = (await res.text()).trim();
        } catch (_) {}
      }
      const statusLabel = res && res.status ? ` (HTTP ${res.status})` : '';
      throw new Error(errMsg || `Failed to rename session${statusLabel}`);
    }
    if (typeof reloadSessions === 'function') {
      try {
        await reloadSessions();
      } catch (_) {}
    }
    return { ok: true, name: trimmed };
  } catch (err) {
    applySessionTitle(session, getSessions, prevName, prevCustomTitle);
    if (typeof refreshTree === 'function') refreshTree();
    if (typeof refreshTabs === 'function') refreshTabs();
    return { ok: false, error: (err && err.message) ? err.message : 'Failed to rename session.' };
  }
}

export function showRenameSessionModal(session, deps = {}) {
  if (!session) return;

  const showModalFn = deps.showModal || showModal;
  const hideModalFn = deps.hideModal || hideModal;
  const escapeHtmlFn = deps.escapeHtml || escapeHtml;
  const doc = deps.document || globalThis.document;

  const currentName = (session.custom_title || session.name || '').trim();
  const bodyHtml = `<div class="form-group"><label for="mRenameSessionInput">Session Name</label><input type="text" id="mRenameSessionInput" value="${escapeHtmlFn(currentName)}" autocomplete="off" /><div id="mRenameSessionError" style="color: var(--accent-red); font-size: 12px; margin-top: 6px; display: none;"></div></div>`;
  const footerHtml = `<button class="btn btn-secondary" id="mBtnRenameCancel">Cancel</button><button class="btn btn-primary" id="mBtnRenameSubmit">Rename</button>`;

  let closed = false;
  showModalFn('✏️ Rename Session', bodyHtml, footerHtml, {
    onClose: () => {
      closed = true;
    }
  });

  const input = doc?.getElementById('mRenameSessionInput');
  const errorEl = doc?.getElementById('mRenameSessionError');
  const cancelBtn = doc?.getElementById('mBtnRenameCancel');
  const submitBtn = doc?.getElementById('mBtnRenameSubmit');

  if (input) {
    input.focus?.();
    input.select?.();
  }

  cancelBtn?.addEventListener('click', () => hideModalFn());

  let inFlight = false;
  const setError = (msg) => {
    if (!errorEl) return;
    errorEl.textContent = msg;
    errorEl.style.display = msg ? 'block' : 'none';
  };

  const handleSubmit = async () => {
    if (inFlight || closed) return;
    const trimmed = String(input?.value ?? '').trim();
    if (!trimmed) {
      setError('Session name cannot be empty.');
      input?.focus?.();
      return;
    }
    if (trimmed === currentName) {
      hideModalFn();
      return;
    }

    inFlight = true;
    setError('');
    if (submitBtn) {
      submitBtn.disabled = true;
      submitBtn.textContent = 'Renaming...';
    }

    const result = await renameSession(session, trimmed, deps);
    inFlight = false;
    if (closed) return;

    if (result.ok) {
      hideModalFn();
    } else {
      if (submitBtn) {
        submitBtn.disabled = false;
        submitBtn.textContent = 'Rename';
      }
      setError(result.error || 'Failed to rename session.');
      input?.focus?.();
    }
  };

  submitBtn?.addEventListener('click', handleSubmit);
  input?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      e.preventDefault?.();
      return handleSubmit();
    }
  });
}
