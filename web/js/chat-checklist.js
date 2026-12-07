import { escapeHtml } from './utils.js';

const VALID_STATUSES = new Set(['pending', 'in_progress', 'done', 'skipped', 'failed']);

const STATUS_META = {
  done: { iconClass: 'todo-icon-completed', iconChar: '✓' },
  in_progress: { iconClass: 'todo-icon-inprogress', iconChar: '▶' },
  pending: { iconClass: 'todo-icon-pending', iconChar: '○' },
  skipped: { iconClass: 'todo-icon-skipped', iconChar: '–' },
  failed: { iconClass: 'todo-icon-failed', iconChar: '✕' }
};

function normalizeStatus(rawStatus) {
  const st = String(rawStatus || 'pending').toLowerCase().trim();
  if (VALID_STATUSES.has(st)) return st;
  if (st === 'completed') return 'done';
  if (st === 'inprogress' || st === 'running') return 'in_progress';
  if (st === 'cancelled' || st === 'canceled') return 'skipped';
  if (st === 'error') return 'failed';
  return 'pending';
}

export function normalizeChecklistItems(rawChecklist) {
  if (!Array.isArray(rawChecklist)) return [];
  const items = [];
  for (const raw of rawChecklist) {
    if (!raw || typeof raw !== 'object') continue;
    const title = String(raw.title || raw.content || raw.text || raw.name || '').trim();
    if (!title) continue;
    const activeForm = String(raw.active_form || raw.activeForm || '').trim();
    const id = (raw.id !== undefined && raw.id !== null) ? String(raw.id).trim() : '';
    items.push({
      id,
      title,
      activeForm,
      status: normalizeStatus(raw.status)
    });
  }
  return items;
}

const PROGRESS_COLLAPSED_STORAGE_KEY = 'ackbar.chat_progress_collapsed';

export function getStoredProgressCollapsed() {
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.getItem === 'function') {
      return localStorage.getItem(PROGRESS_COLLAPSED_STORAGE_KEY) === 'true';
    }
  } catch (_) {}
  return false;
}

function setStoredProgressCollapsed(collapsed) {
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.setItem === 'function') {
      localStorage.setItem(PROGRESS_COLLAPSED_STORAGE_KEY, collapsed ? 'true' : 'false');
    }
  } catch (_) {}
}

function renderChecklistItemsHtml(items) {
  return items.map((item) => {
    const meta = STATUS_META[item.status] || STATUS_META.pending;
    const label = (item.status === 'in_progress' && item.activeForm) ? item.activeForm : item.title;
    return `
      <div class="chat-todo-item ${item.status}">
        <span class="chat-todo-status-icon ${meta.iconClass}">${meta.iconChar}</span>
        <span class="chat-todo-text">${escapeHtml(label)}</span>
      </div>
    `;
  }).join('');
}

export function renderChecklistCard(checklist) {
  const items = normalizeChecklistItems(checklist);
  if (items.length === 0) return null;

  const doneCount = items.filter((it) => it.status === 'done').length;
  const pct = Math.round((doneCount / items.length) * 100);
  const card = document.createElement('div');
  card.className = 'chat-todo-card';
  card.dataset.checklistSig = JSON.stringify(items);

  card.innerHTML = `
    <div class="chat-todo-header">
      <span>📋</span>
      <span>Task Progress (${doneCount}/${items.length})</span>
      <span class="chat-todo-pct">${pct}%</span>
    </div>
    <div class="chat-todo-progress-track">
      <div class="chat-todo-progress-fill" style="width: ${pct}%"></div>
    </div>
    <div class="chat-todo-list">
      ${renderChecklistItemsHtml(items)}
    </div>
  `;
  return card;
}

export function upsertTurnChecklistCard(msgEl, checklist) {
  if (!msgEl) return null;
  const existing = msgEl.querySelector('.chat-todo-card');
  const card = renderChecklistCard(checklist);
  if (!card) {
    if (existing) existing.remove();
    return null;
  }
  if (existing) {
    existing.replaceWith(card);
    return card;
  }
  const slot = msgEl.querySelector('.chat-tools-slot') || msgEl.querySelector('.chat-tools');
  if (slot) {
    slot.appendChild(card);
    return card;
  }
  const bodyEl = msgEl.querySelector('.chat-msg-body');
  if (bodyEl) {
    msgEl.insertBefore(card, bodyEl);
  } else {
    msgEl.appendChild(card);
  }
  return card;
}

export function deriveSessionChecklist(messages, inFlightTurn) {
  let current = [];
  if (Array.isArray(messages)) {
    for (const msg of messages) {
      if (!msg || typeof msg !== 'object') continue;
      if (msg.checklist_cleared) {
        current = [];
        continue;
      }
      const normalized = normalizeChecklistItems(msg.checklist);
      if (normalized.length > 0) {
        current = normalized;
      }
    }
  }
  if (inFlightTurn && typeof inFlightTurn === 'object') {
    if (inFlightTurn.checklist_cleared) {
      current = [];
    } else {
      const normalized = normalizeChecklistItems(inFlightTurn.checklist);
      if (normalized.length > 0) {
        current = normalized;
      }
    }
  }
  return current;
}

export function isNarrowChatView(tabObj, knownWidth) {
  const w = typeof knownWidth === 'number' && knownWidth > 0
    ? knownWidth
    : (tabObj && tabObj.chatViewEl ? Number(tabObj.chatViewEl.clientWidth || 0) : 0);
  return w > 0 && w <= 820;
}

function updateProgressToggleButton(toggleBtn, items, isOpen) {
  if (!toggleBtn) return;
  if (!items || items.length === 0) {
    toggleBtn.style.display = 'none';
    toggleBtn.classList.remove('active');
    toggleBtn.setAttribute?.('aria-expanded', 'false');
    return;
  }
  const doneCount = items.filter((it) => it.status === 'done').length;
  toggleBtn.style.display = 'inline-flex';
  toggleBtn.textContent = `📋 ${doneCount}/${items.length}`;
  if (isOpen) {
    toggleBtn.classList.add('active');
  } else {
    toggleBtn.classList.remove('active');
  }
  toggleBtn.setAttribute?.('aria-expanded', isOpen ? 'true' : 'false');
}

export function syncSessionProgressPanel(tabObj, checklist, knownWidth) {
  const items = normalizeChecklistItems(checklist);
  if (!tabObj) return items;

  tabObj.sessionChecklist = items;
  if (typeof tabObj.isProgressPanelCollapsed !== 'boolean') {
    tabObj.isProgressPanelCollapsed = getStoredProgressCollapsed();
  }

  const panelEl = tabObj.chatProgressPanelEl;
  const toggleBtn = tabObj.chatProgressToggleBtn;

  if (items.length === 0) {
    if (panelEl) {
      panelEl.style.display = 'none';
      panelEl.classList.remove('panel-force-open');
      if (panelEl.dataset.checklistSig) {
        panelEl.dataset.checklistSig = '';
        const countEl = panelEl.querySelector('.chat-progress-panel-count');
        if (countEl) countEl.textContent = '0/0';
        const pctEl = panelEl.querySelector('.chat-progress-panel-pct');
        if (pctEl) pctEl.textContent = '0%';
        const fillEl = panelEl.querySelector('.chat-progress-panel-fill');
        if (fillEl) fillEl.style.width = '0%';
        const listEl = panelEl.querySelector('.chat-progress-panel-list');
        if (listEl) listEl.innerHTML = '';
      }
    }
    updateProgressToggleButton(toggleBtn, items, false);
    return items;
  }

  const doneCount = items.filter((it) => it.status === 'done').length;
  const pct = Math.round((doneCount / items.length) * 100);
  const sig = JSON.stringify(items);

  if (panelEl) {
    if (panelEl.dataset.checklistSig !== sig) {
      panelEl.dataset.checklistSig = sig;
      const countEl = panelEl.querySelector('.chat-progress-panel-count');
      if (countEl) countEl.textContent = `${doneCount}/${items.length}`;
      const pctEl = panelEl.querySelector('.chat-progress-panel-pct');
      if (pctEl) pctEl.textContent = `${pct}%`;
      const fillEl = panelEl.querySelector('.chat-progress-panel-fill');
      if (fillEl) fillEl.style.width = `${pct}%`;
      const listEl = panelEl.querySelector('.chat-progress-panel-list');
      if (listEl) listEl.innerHTML = renderChecklistItemsHtml(items);
    }

    const isNarrow = isNarrowChatView(tabObj, knownWidth);
    let isForceOpen = panelEl.classList.contains('panel-force-open');
    if (!isNarrow && isForceOpen) {
      panelEl.classList.remove('panel-force-open');
      isForceOpen = false;
    }
    panelEl.style.display = (tabObj.isProgressPanelCollapsed && !isForceOpen) ? 'none' : 'flex';
    const isOpen = isNarrow ? isForceOpen : !tabObj.isProgressPanelCollapsed;
    updateProgressToggleButton(toggleBtn, items, isOpen);
  } else {
    updateProgressToggleButton(toggleBtn, items, !tabObj.isProgressPanelCollapsed);
  }

  return items;
}

export function toggleSessionProgressPanel(tabObj, forceOpen) {
  if (!tabObj) return false;
  const items = Array.isArray(tabObj.sessionChecklist) ? tabObj.sessionChecklist : [];
  const panelEl = tabObj.chatProgressPanelEl;
  const toggleBtn = tabObj.chatProgressToggleBtn;

  if (items.length === 0) {
    if (panelEl) {
      panelEl.style.display = 'none';
      panelEl.classList.remove('panel-force-open');
    }
    updateProgressToggleButton(toggleBtn, items, false);
    return false;
  }

  if (isNarrowChatView(tabObj)) {
    const currentlyOpen = Boolean(panelEl && panelEl.classList.contains('panel-force-open'));
    const nextOpen = typeof forceOpen === 'boolean' ? forceOpen : !currentlyOpen;
    if (panelEl) {
      if (nextOpen) {
        panelEl.classList.add('panel-force-open');
        panelEl.style.display = 'flex';
      } else {
        panelEl.classList.remove('panel-force-open');
        panelEl.style.display = tabObj.isProgressPanelCollapsed ? 'none' : 'flex';
      }
    }
    updateProgressToggleButton(toggleBtn, items, nextOpen);
    return nextOpen;
  }

  if (typeof tabObj.isProgressPanelCollapsed !== 'boolean') {
    tabObj.isProgressPanelCollapsed = getStoredProgressCollapsed();
  }
  const nextOpen = typeof forceOpen === 'boolean' ? forceOpen : tabObj.isProgressPanelCollapsed;
  tabObj.isProgressPanelCollapsed = !nextOpen;
  setStoredProgressCollapsed(tabObj.isProgressPanelCollapsed);
  if (panelEl) {
    panelEl.classList.remove('panel-force-open');
    panelEl.style.display = nextOpen ? 'flex' : 'none';
  }
  updateProgressToggleButton(toggleBtn, items, nextOpen);
  return nextOpen;
}
