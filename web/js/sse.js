// Server-Sent Events Multi-Host Subscriber
import { state } from './state.js';
import { getAuthToken } from './auth.js';
import {
  getSelfHostName,
  isLocalHost,
  sessionBelongsToHost
} from './utils.js';
import {
  fetchSessions,
  fetchHosts,
  fetchTreeNodes,
  fetchWorkspaces,
  deduplicateSessions,
  isRawSessionName,
  registerPendingSessionBoundaryCapture
} from './api.js';
import { renderTree, scheduleRenderTree } from './tree.js';
import { closeTab, updateOpenTabsState, checkAndReconnectActiveTabs, migrateTabId } from './tabs.js';
import { renderSubagentsBar, fetchRunningSubagents, loadChatTranscript, resetChatComposer, hideInStreamActivity, onSessionUpdated } from './chat.js';
import { getAppMode, refreshWorkBoard, syncWorkBoardToActiveWorkspace } from './tasks.js';
import { notifyWorkspaceSelectorRender } from './workspaces.js';
import { refreshNotes, renderNotes, setNotesOffline } from './notes.js';
import {
  mergeSessionUpdate,
  hasMeaningfulSessionChange,
  createSessionUpdateBatcher
} from './sse-batch.js';
import {
  removeSessionFromHistory,
  runWithoutHistoryRecording,
  recordSessionVisit
} from './session-history.js';

let workspacesRefreshTimer = null;
function triggerWorkspacesRefresh() {
  if (workspacesRefreshTimer) clearTimeout(workspacesRefreshTimer);
  workspacesRefreshTimer = setTimeout(async () => {
    await fetchWorkspaces();
    notifyWorkspaceSelectorRender();
    scheduleRenderTree();
    syncWorkBoardToActiveWorkspace();
    if (getAppMode() === 'notes') {
      renderNotes();
    }
  }, 200);
}

let notesRefreshTimer = null;
function triggerNotesRefresh() {
  if (getAppMode() !== 'notes') return;
  if (notesRefreshTimer) clearTimeout(notesRefreshTimer);
  notesRefreshTimer = setTimeout(() => {
    refreshNotes();
  }, 200);
}

let taskRefreshTimer = null;
function triggerTaskBoardRefresh() {
  if (getAppMode() !== 'workboard') return;
  if (taskRefreshTimer) clearTimeout(taskRefreshTimer);
  taskRefreshTimer = setTimeout(() => {
    refreshWorkBoard();
  }, 300);
}

const activeEventSources = new Map();

function applySessionUpdateBatch(batch) {
  const changedSessions = [];
  for (const updatedSess of batch) {
    const idx = state.sessions.findIndex(s => s.id === updatedSess.id);
    const existing = idx !== -1 ? state.sessions[idx] : null;
    const merged = mergeSessionUpdate(existing, updatedSess, isRawSessionName);
    if (existing && !hasMeaningfulSessionChange(existing, merged)) {
      continue;
    }
    if (idx !== -1) {
      state.sessions[idx] = merged;
    } else {
      state.sessions.push(merged);
    }
    changedSessions.push(updatedSess);
  }

  if (changedSessions.length === 0) return;

  state.sessions = deduplicateSessions(state.sessions);
  scheduleRenderTree(100);
  updateOpenTabsState();
  triggerTaskBoardRefresh();

  for (const sess of changedSessions) {
    if (window.AckbarChat && typeof window.AckbarChat.onSessionUpdated === 'function') {
      window.AckbarChat.onSessionUpdated(sess);
    } else {
      onSessionUpdated(sess);
    }
  }
}

const sessionUpdateBatcher = createSessionUpdateBatcher({
  onFlush: applySessionUpdateBatch
});

function clearPendingSessionUpdates() {
  sessionUpdateBatcher.clear();
}

function capturePendingSessionBoundary() {
  const boundarySeq = sessionUpdateBatcher.getSequence();
  return () => sessionUpdateBatcher.clearUpTo(boundarySeq);
}

registerPendingSessionBoundaryCapture(capturePendingSessionBoundary);

function connectSSE() {
  const hostsToConnect = [
    { name: getSelfHostName(), url: '' },
    ...(state.hosts || []).filter(h => h.url && !isLocalHost(h.name))
  ];

  hostsToConnect.forEach((h) => {
    let sseUrl = h.url ? `${h.url.replace(/\/$/, '')}/v1/events` : '/v1/events';
    const token = getAuthToken();
    if (token) {
      sseUrl += (sseUrl.includes('?') ? '&' : '?') + `token=${encodeURIComponent(token)}`;
    }
    const existingSse = activeEventSources.get(h.name);
    if (existingSse && existingSse.readyState !== EventSource.CLOSED) return;
    if (existingSse) {
      try { existingSse.close(); } catch (e) {}
      activeEventSources.delete(h.name);
    }

    try {
      const sse = new EventSource(sseUrl);
      activeEventSources.set(h.name, sse);

      sse.onopen = () => {
        if (isLocalHost(h.name)) {
          setNotesOffline(false);
        }
      };

      sse.addEventListener('notes_changed', () => {
        triggerNotesRefresh();
      });

      sse.addEventListener('workspaces_updated', () => {
        triggerWorkspacesRefresh();
      });

      sse.onmessage = (event) => {
        try {
          const updatedSess = JSON.parse(event.data);
          if (!updatedSess || !updatedSess.id) return;
          if (!sessionBelongsToHost(updatedSess, h)) return;

          if (!isLocalHost(h.name)) {
            updatedSess.host = h.name;
            updatedSess.hostUrl = h.url || '';
          } else if (!updatedSess.host || updatedSess.host === 'local') {
            updatedSess.host = getSelfHostName();
          }

          if (updatedSess.old_id) {
            sessionUpdateBatcher.flush();
            const oldId = updatedSess.old_id;
            const newId = updatedSess.id;
            state.sessions = state.sessions.filter(s => s.id !== oldId && (!updatedSess.native_id || s.native_id !== updatedSess.native_id || s.id === newId));
            migrateTabId(oldId, newId, updatedSess);
          }

          if (updatedSess.deleted || updatedSess.activity === 'Deleted') {
            if (updatedSess.migrated_to) {
              return;
            }
            const targetId = updatedSess.id;
            const nativeId = updatedSess.native_id;
            sessionUpdateBatcher.deletePending(targetId);
            state.sessions = state.sessions.filter(s => s.id !== targetId && (!nativeId || s.native_id !== nativeId));
            removeSessionFromHistory(targetId, nativeId);
            runWithoutHistoryRecording(() => {
              closeTab(targetId);
              if (nativeId) closeTab(nativeId);
              closeTab(`details_${targetId}`);
              if (nativeId) closeTab(`details_${nativeId}`);
              for (const [tId, tabObj] of state.openTabs.entries()) {
                if (tabObj.session && (tabObj.session.id === targetId || (nativeId && tabObj.session.native_id === nativeId))) {
                  closeTab(tId);
                }
              }
            });
            const survivingTab = state.activeTabId ? state.openTabs.get(state.activeTabId) : null;
            if (survivingTab?.type === 'terminal' && survivingTab.session?.id) {
              recordSessionVisit(survivingTab.session, state.activeWorkspaceId);
            }
            scheduleRenderTree(100);
            return;
          }

          if (!sessionUpdateBatcher.hasPending(updatedSess.id)) {
            const existing = state.sessions.find(s => s.id === updatedSess.id);
            if (existing) {
              const merged = mergeSessionUpdate(existing, updatedSess, isRawSessionName);
              if (!hasMeaningfulSessionChange(existing, merged)) {
                return;
              }
            }
          }

          sessionUpdateBatcher.enqueue(updatedSess);
        } catch (e) {
          console.error(`[SSE ${h.name}] parse error:`, e);
        }
      };

      sse.onerror = () => {
        try { sse.close(); } catch (e) {}
        activeEventSources.delete(h.name);
        if (isLocalHost(h.name)) {
          setNotesOffline(true);
        }
      };
    } catch (e) {
      console.warn(`[SSE ${h.name}] failed to connect:`, e);
    }
  });
}

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible') {
    connectSSE();
  }
});
window.addEventListener('online', () => {
  connectSSE();
});

// Render Sidebar Tree Hierarchy with Recursive Group Nesting & Drag-and-Drop

export {
  activeEventSources,
  connectSSE,
  clearPendingSessionUpdates,
  capturePendingSessionBoundary
};
