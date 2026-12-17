// Tab Strip Lifecycle, Persistence & Multiplexing
import { state, el, saveChatDraft, migrateChatDraft } from './state.js';
import {
  escapeHtml,
  getStateEmoji,
  getAgentBadgeHtml,
  formatFullDateTime,
  formatRelativeTime,
  formatHostLabel,
  getSessionBaseUrl,
  getSelfHostName
} from './utils.js';
import {
  connectTerminalWebSocket,
  sendTerminalResize,
  reconnectTerminalTab,
  markSessionAsRead,
  showUploadToast,
  uploadAndAttachFile,
  createTerminalLinkHandler,
  extractPastedFiles
} from './terminal.js';
import {
  setupChatInterface,
  disconnectChatStream,
  connectChatStream,
  loadChatTranscript,
  hideInStreamActivity,
  resumeInStreamActivity,
  resetChatComposer,
  setChatSending,
  isSessionWorking,
  isSessionBlocked,
  onSessionUpdated
} from './chat.js';
import { openSessionDetailsTab, closeInspectorPane } from './details.js';
import { updateStatusbar, resetStatusbar } from './statusbar.js';
import { showTabContextMenu } from './context-menu.js';
import { fetchSessions } from './api.js';
import { toggleCommandPalette } from './palette.js';
import { renderTree, scheduleRenderTree, updateTreeActiveSelection } from './tree.js';
import {
  recordSessionVisit,
  migrateSessionHistoryId,
  runWithoutHistoryRecording
} from './session-history.js';


function isAuxiliaryInputFocused(chatInputEl) {
  const workspaceView = el.workspaceView || document.getElementById('workspaceView');
  if (workspaceView && workspaceView.style.display === 'none') return true;
  const workBoardView = el.workBoardView || document.getElementById('workBoardView');
  if (workBoardView && workBoardView.style.display === 'flex') return true;
  if (el.cmdPaletteOverlay && el.cmdPaletteOverlay.style.display === 'flex') return true;
  if (el.modalOverlay && el.modalOverlay.style.display === 'flex') return true;
  const modalNewSession = document.getElementById('modalNewSession');
  if (modalNewSession && modalNewSession.style.display === 'flex') return true;
  const handoverModal = el.handoverModalOverlay || document.getElementById('handoverModalOverlay');
  if (handoverModal && handoverModal.style.display === 'flex') return true;
  const agentSetupModal = document.getElementById('agentSetupModalOverlay');
  if (agentSetupModal && agentSetupModal.style.display === 'flex') return true;

  const active = document.activeElement;
  if (!active || active === document.body || active === document.documentElement || active === chatInputEl) {
    return false;
  }
  if (active.classList && active.classList.contains('xterm-helper-textarea')) {
    return false;
  }
  const tag = (active.tagName || '').toUpperCase();
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || active.isContentEditable) {
    return true;
  }
  return false;
}

function isHeadlessSession(session) {
  return Boolean(session && session.engine_type === 'headless' && !session.tmux_name);
}

function isHeadlessSupportedAgent(session) {
  if (!session || !session.agent) return true;
  return session.agent === 'claude-code' || session.agent === 'antigravity' || session.agent === 'grok';
}

// Helper: Safely decode base64 UTF-8 text (handles multi-byte unicode such as box drawings, emoji, diacritics)
function decodeBase64Utf8(b64) {
  if (!b64) return '';
  try {
    const cleanB64 = b64.trim();
    const binaryString = atob(cleanB64);
    const bytes = new Uint8Array(binaryString.length);
    for (let i = 0; i < binaryString.length; i++) {
      bytes[i] = binaryString.charCodeAt(i);
    }
    return new TextDecoder('utf-8').decode(bytes);
  } catch (e) {
    try {
      return atob(b64.trim());
    } catch (e2) {
      return '';
    }
  }
}

function clearTabTimerHandle(id, isRaf) {
  if (!id) return;
  if (isRaf && typeof window !== 'undefined' && typeof window.cancelAnimationFrame === 'function') {
    window.cancelAnimationFrame(id);
    return;
  }
  clearTimeout(id);
}

function teardownChatInTab(tab) {
  if (!tab) return;
  const sessionId = tab.id || (tab.session && tab.session.id);
  if (sessionId && (tab.chatInputEl || Array.isArray(tab.pendingAttachments))) {
    saveChatDraft(sessionId, tab.chatInputEl ? tab.chatInputEl.value : undefined, tab.pendingAttachments);
  }
  disconnectChatStream(tab);
  if (tab._chatAbortController && typeof tab._chatAbortController.abort === 'function') {
    try { tab._chatAbortController.abort(); } catch (_) {}
    tab._chatAbortController = null;
  }
  if (tab.scheduledQueueTimer) {
    clearInterval(tab.scheduledQueueTimer);
    tab.scheduledQueueTimer = null;
  }
  clearTabTimerHandle(tab._streamRenderRafId, true);
  tab._streamRenderRafId = null;
  clearTabTimerHandle(tab._streamRenderTimerId, false);
  tab._streamRenderTimerId = null;
  clearTabTimerHandle(tab._thoughtRenderRafId, true);
  tab._thoughtRenderRafId = null;
  clearTabTimerHandle(tab._thoughtRenderTimerId, false);
  tab._thoughtRenderTimerId = null;
  tab._pendingThinkingDelta = '';
  hideInStreamActivity(tab);
  if (tab.chatReconnectTimer) {
    clearTimeout(tab.chatReconnectTimer);
    tab.chatReconnectTimer = null;
  }
  if (tab.progressPanelResizeObserver) {
    try { tab.progressPanelResizeObserver.disconnect(); } catch (_) {}
    tab.progressPanelResizeObserver = null;
  }
  if (tab.chatViewEl && tab.chatViewEl.parentNode) {
    tab.chatViewEl.parentNode.removeChild(tab.chatViewEl);
  }
  tab.chatViewEl = null;
  tab.chatProgressPanelEl = null;
  tab.chatProgressToggleBtn = null;
  tab.chatProgressCloseBtn = null;
  tab.chatMessagesEl = null;
  tab.chatInputEl = null;
  tab.chatSendBtn = null;
  tab.chatCancelBtn = null;
  tab.chatStatusBadge = null;
  tab.chatEngineBadge = null;
}

function mountChatInTab(tab) {
  if (!tab || !tab.sessionContainer) return;
  if (tab.chatViewEl && tab.chatViewEl.isConnected) return;

  const chatViewEl = document.createElement('div');
  chatViewEl.className = 'session-chat-view';
  tab.sessionContainer.appendChild(chatViewEl);
  tab.chatViewEl = chatViewEl;
  tab.viewMode = 'chat';

  if (tab.containerEl) {
    tab.containerEl.classList.remove('view-mode-chat', 'view-mode-terminal', 'view-mode-split');
    tab.containerEl.classList.add('view-mode-chat');
  }

  setupChatInterface(tab, chatViewEl, tab.session);
}

function teardownTerminalInTab(tab) {
  if (!tab) return;
  if (tab.pingTimer) {
    clearInterval(tab.pingTimer);
    tab.pingTimer = null;
  }
  if (tab.reconnectTimer) {
    clearTimeout(tab.reconnectTimer);
    tab.reconnectTimer = null;
  }
  if (tab.resizeObserver) {
    try { tab.resizeObserver.disconnect(); } catch (e) {}
    tab.resizeObserver = null;
  }
  if (tab.socket) {
    try {
      tab.socket.onopen = null;
      tab.socket.onclose = null;
      tab.socket.onerror = null;
      tab.socket.onmessage = null;
      tab.socket.close();
    } catch (e) {}
    tab.socket = null;
  }
  if (tab.terminal) {
    try { tab.terminal.dispose(); } catch (e) {}
    tab.terminal = null;
  }
  tab.fitAddon = null;
  if (tab.termViewEl && tab.termViewEl.parentNode) {
    tab.termViewEl.parentNode.removeChild(tab.termViewEl);
  }
  tab.termViewEl = null;
}

function mountTerminalInTab(tab) {
  if (!tab || !tab.sessionContainer) return;
  if (tab.terminal && tab.termViewEl && tab.termViewEl.isConnected) return;

  const getActiveTabId = () => (tab.tabEl && tab.tabEl.dataset.tabId) || tab.id;
  const getCurrentTab = () => (state.openTabs ? state.openTabs.get(getActiveTabId()) : null) || tab;

  const termViewEl = document.createElement('div');
  termViewEl.className = 'session-term-view';
  tab.sessionContainer.appendChild(termViewEl);
  tab.termViewEl = termViewEl;
  tab.viewMode = 'terminal';

  if (tab.containerEl) {
    tab.containerEl.classList.remove('view-mode-chat', 'view-mode-terminal', 'view-mode-split');
    tab.containerEl.classList.add('view-mode-terminal');
  }

  // Drop Overlay for Drag-and-Drop file uploads (Images & PDFs)
  const dropOverlay = document.createElement('div');
  dropOverlay.className = 'terminal-drop-overlay';
  dropOverlay.innerHTML = `<div class="drop-badge">📎 Drop image or PDF to upload & attach</div>`;
  termViewEl.appendChild(dropOverlay);

  termViewEl.addEventListener('dragover', (e) => {
    e.preventDefault();
    if (e.dataTransfer && e.dataTransfer.types && Array.from(e.dataTransfer.types).includes('Files')) {
      dropOverlay.classList.add('active');
    }
  });

  termViewEl.addEventListener('dragleave', (e) => {
    if (!termViewEl.contains(e.relatedTarget)) {
      dropOverlay.classList.remove('active');
    }
  });

  termViewEl.addEventListener('drop', (e) => {
    e.preventDefault();
    dropOverlay.classList.remove('active');
    const currentTab = getCurrentTab();
    if (currentTab && e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      for (const file of e.dataTransfer.files) {
        uploadAndAttachFile(file, currentTab);
      }
    }
  });

  // Clipboard paste listener for supported attachment files
  termViewEl.addEventListener('paste', (e) => {
    if (!e.clipboardData) return;
    const currentTab = getCurrentTab();
    if (!currentTab) return;
    const files = extractPastedFiles(e.clipboardData);
    if (files.length === 0) return;

    e.preventDefault();
    e.stopPropagation();
    for (const file of files) {
      uploadAndAttachFile(file, currentTab);
    }
  });

  // Initialize xterm.js & FitAddon only for terminal mode
  const term = new Terminal({
    cursorBlink: true,
    cursorStyle: 'block',
    fontSize: 13,
    lineHeight: 1.2,
    fontFamily: 'ui-monospace, "SF Mono", Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace',
    theme: {
      background: '#090a0f',
      foreground: '#e2e8f0',
      cursor: '#3b82f6',
      selectionBackground: 'rgba(59, 130, 246, 0.3)'
    },
    allowTransparency: true,
    linkHandler: createTerminalLinkHandler(termViewEl)
  });

  const fitAddon = new FitAddon.FitAddon();
  term.loadAddon(fitAddon);
  if (window.WebLinksAddon) {
    term.loadAddon(new WebLinksAddon.WebLinksAddon());
  }

  term.open(termViewEl);
  tab.terminal = term;
  tab.fitAddon = fitAddon;

  // Register OSC 52 Clipboard handler (receives base64-encoded clipboard from remote tmux)
  if (term.parser && term.parser.registerOscHandler) {
    term.parser.registerOscHandler(52, (data) => {
      const firstSemi = data.indexOf(';');
      const b64 = firstSemi !== -1 ? data.slice(firstSemi + 1) : data;
      if (b64) {
        try {
          const decoded = decodeBase64Utf8(b64);
          if (decoded && navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(decoded).catch(() => {});
          }
        } catch (e) {}
      }
      return true;
    });
  }

  // Auto-copy highlighted text to clipboard immediately on mouse selection
  term.onSelectionChange(() => {
    if (term.hasSelection()) {
      const text = term.getSelection();
      if (text && text.length > 0 && navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).catch(() => {});
      }
    }
  });

  term.attachCustomKeyEventHandler((event) => {
    if ((event.metaKey || event.ctrlKey) && (event.key === 'r' || event.key === 'R')) {
      if (event.type === 'keydown') {
        window.location.reload();
      }
      return false;
    }
    if (event.key === 'F5') {
      if (event.type === 'keydown') {
        window.location.reload();
      }
      return false;
    }
    if ((event.metaKey || event.ctrlKey) && (event.key === 'w' || event.key === 'W')) {
      if (event.type === 'keydown') {
        closeTab(getActiveTabId());
      }
      return false;
    }
    if ((event.metaKey || event.ctrlKey) && (event.key === 'k' || event.key === 'K')) {
      if (event.type === 'keydown') {
        toggleCommandPalette();
      }
      return false;
    }
    if ((event.metaKey || event.ctrlKey) && (event.key === 'c' || event.key === 'C')) {
      if (term.hasSelection()) {
        const text = term.getSelection();
        if (text && navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).catch(() => {});
        }
        return false;
      }
    }
    if ((event.metaKey || event.ctrlKey) && event.key >= '1' && event.key <= '9') {
      if (event.type === 'keydown') {
        const tabIndex = parseInt(event.key, 10) - 1;
        const tabIds = Array.from(state.openTabs.keys());
        if (tabIds[tabIndex]) {
          activateTab(tabIds[tabIndex]);
        }
      }
      return false;
    }
    if (event.key === 'Tab' && event.shiftKey) {
      if (event.type === 'keydown') {
        event.preventDefault();
        event.stopPropagation();
        const currentTab = getCurrentTab();
        if (currentTab && currentTab.socket && currentTab.socket.readyState === WebSocket.OPEN) {
          currentTab.socket.send(new Uint8Array([0x1b, 0x5b, 0x5a]));
        }
      }
      return false;
    }
    return true;
  });

  let resizeTimeout = null;
  const resizeObserver = new ResizeObserver(() => {
    if (tab.containerEl && tab.containerEl.classList.contains('active')) {
      if (resizeTimeout) clearTimeout(resizeTimeout);
      resizeTimeout = setTimeout(() => {
        if (tab.fitAddon && tab.fitAddon.fit) {
          try {
            tab.fitAddon.fit();
            if (tab.terminal && tab.socket && tab.socket.readyState === WebSocket.OPEN) {
              sendTerminalResize(tab.socket, tab.terminal.cols, tab.terminal.rows);
            }
          } catch (e) {}
        }
      }, 15);
    }
  });
  if (tab.containerEl) resizeObserver.observe(tab.containerEl);
  resizeObserver.observe(termViewEl);
  tab.resizeObserver = resizeObserver;

  term.onData((data) => {
    const currentTab = getCurrentTab();
    if (currentTab && currentTab.socket && currentTab.socket.readyState === WebSocket.OPEN) {
      currentTab.socket.send(data);
      if (currentTab.session && (data.includes('\r') || data.includes('\n'))) {
        currentTab.session.last_event_at = new Date().toISOString();
        const targetInState = state.sessions.find(s => s.id === currentTab.session.id);
        if (targetInState) {
          targetInState.last_event_at = currentTab.session.last_event_at;
        }
        renderTree();
      }
    } else if (!currentTab || !currentTab.socket || currentTab.socket.readyState === WebSocket.CLOSED || currentTab.socket.readyState === WebSocket.CLOSING) {
      reconnectTerminalTab(getActiveTabId());
    }
  });

  term.onResize((size) => {
    const currentTab = getCurrentTab();
    if (currentTab && currentTab.socket) {
      sendTerminalResize(currentTab.socket, size.cols, size.rows);
    }
  });

  connectTerminalWebSocket(tab, getActiveTabId(), term, fitAddon, tab.session);
}

function setTabViewMode(tabId, mode) {
  const tab = state.openTabs.get(tabId);
  if (!tab || !tab.containerEl) return;
  const targetMode = mode === 'terminal' ? 'terminal' : 'chat';

  if (targetMode === 'terminal' && isHeadlessSession(tab.session)) {
    handleTakeWheel(tabId);
    return;
  }
  if (targetMode === 'chat' && !isHeadlessSession(tab.session)) {
    handleSwitchHeadless(tabId);
    return;
  }

  tab.viewMode = targetMode;
  tab.containerEl.classList.remove('view-mode-chat', 'view-mode-terminal', 'view-mode-split');
  tab.containerEl.classList.add(`view-mode-${targetMode}`);

  updateViewModeButtons(targetMode);

  if (targetMode === 'terminal') {
    teardownChatInTab(tab);
    mountTerminalInTab(tab);
    if (!tab.socket || tab.socket.readyState !== WebSocket.OPEN) {
      connectTerminalWebSocket(tab, tabId, tab.terminal, tab.fitAddon, tab.session);
    }
    setTimeout(() => {
      if (tab.fitAddon && tab.fitAddon.fit) {
        try { tab.fitAddon.fit(); } catch (_) {}
      }
      if (tab.terminal) {
        tab.terminal.focus();
        if (tab.socket && tab.socket.readyState === WebSocket.OPEN) {
          sendTerminalResize(tab.socket, tab.terminal.cols, tab.terminal.rows);
        }
        tab.terminal.refresh(0, tab.terminal.rows - 1);
      }
    }, 50);
  } else if (targetMode === 'chat') {
    teardownTerminalInTab(tab);
    mountChatInTab(tab);
    if (tab.session && tab.session.engine_type === 'headless') {
      connectChatStream(tab);
    }
    if ((Date.now() - (tab._lastTranscriptLoadAt || 0)) > 200) {
      loadChatTranscript(tab);
    }
    if (tab.chatInputEl) {
      tab.chatInputEl.focus();
      setTimeout(() => {
        if (tab.viewMode === 'chat' && tab.chatInputEl && !isAuxiliaryInputFocused(tab.chatInputEl)) {
          tab.chatInputEl.focus();
        }
      }, 30);
    }
  }
}

function isHideTabsEnabled() {
  return Boolean(state.settings && state.settings.hide_session_tabs === 'true');
}

function applyTabStripVisibility() {
  const hide = isHideTabsEnabled();
  const wrapper = el.tabStripWrapper || document.getElementById('tabStripWrapper') || document.querySelector('.tab-strip-wrapper');
  if (wrapper) {
    wrapper.style.display = hide ? 'none' : '';
  }

  if (hide && state.openTabs.size > 1) {
    const tabIds = Array.from(state.openTabs.keys());
    const keepId = (state.activeTabId && state.openTabs.has(state.activeTabId))
      ? state.activeTabId
      : tabIds[tabIds.length - 1];
    if (keepId) {
      closeOtherTabs(keepId);
    }
  }

  const activeTab = state.activeTabId ? state.openTabs.get(state.activeTabId) : null;
  if (activeTab && activeTab.fitAddon && typeof activeTab.fitAddon.fit === 'function') {
    setTimeout(() => {
      try {
        activeTab.fitAddon.fit();
        if (activeTab.terminal && activeTab.socket && activeTab.socket.readyState === WebSocket.OPEN) {
          sendTerminalResize(activeTab.socket, activeTab.terminal.cols, activeTab.terminal.rows);
        }
      } catch (_) {}
    }, 20);
  }
}

function updateViewModeButtons(mode) {
  if (el.btnViewChat) el.btnViewChat.classList.toggle('active', mode === 'chat');
  if (el.btnViewTerminal) el.btnViewTerminal.classList.toggle('active', mode === 'terminal');
}

// Handle "Take the Wheel in Terminal": stop headless mode and resume session in live tmux
async function handleTakeWheel(sessionId) {
  if (!sessionId) return;
  try {
    const sess = state.sessions.find(s => s.id === sessionId);
    const tab = state.openTabs.get(sessionId);
    const sessionObj = sess || (tab ? tab.session : null);
    const baseUrl = getSessionBaseUrl(sessionId, sessionObj);

    const res = await fetch(`${baseUrl}/v1/sessions/take-wheel`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: sessionId })
    });

    if (!res.ok) {
      let errMsg = '';
      try {
        const errData = await res.json();
        errMsg = errData.message || errData.error || '';
      } catch (_) {
        errMsg = await res.text().catch(() => '');
      }
      showUploadToast(`Take the wheel: ${errMsg || res.statusText}`, 'error', 4000);
      return;
    }

    const data = await res.json();
    const tmuxName = data.tmux_name;
    if (sess) {
      sess.engine_type = 'tmux';
      sess.tmux_name = tmuxName;
      sess.managed = true;
    }

    if (tab) {
      tab.session.engine_type = 'tmux';
      tab.session.tmux_name = tmuxName;
      tab.session.managed = true;

      teardownChatInTab(tab);
      mountTerminalInTab(tab);
      activateTab(sessionId);
    } else if (sess) {
      openSessionInTab(sess);
    }

    showUploadToast('Switched to interactive terminal (tmux)', 'success', 2500);
    await fetchSessions();
  } catch (err) {
    console.error('Failed to take wheel:', err);
    showUploadToast(`Error taking wheel: ${err.message}`, 'error', 4000);
  }
}

// Handle "Switch to Headless Mode": stop tmux process and switch session to turn-by-turn headless chat
async function handleSwitchHeadless(sessionId) {
  if (!sessionId) return;
  try {
    const sess = state.sessions.find(s => s.id === sessionId);
    const tab = state.openTabs.get(sessionId);
    const sessionObj = sess || (tab ? tab.session : null);
    if (!isHeadlessSupportedAgent(sessionObj)) {
      showUploadToast('Headless engine is currently supported for Claude Code and Antigravity', 'error', 4000);
      return;
    }
    const baseUrl = getSessionBaseUrl(sessionId, sessionObj);

    const res = await fetch(`${baseUrl}/v1/sessions/switch-headless`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: sessionId })
    });

    if (!res.ok) {
      let errMsg = '';
      try {
        const errData = await res.json();
        errMsg = errData.message || errData.error || '';
      } catch (_) {
        errMsg = await res.text().catch(() => '');
      }
      showUploadToast(`Switch to headless: ${errMsg || res.statusText}`, 'error', 4000);
      return;
    }

    if (sess) {
      sess.engine_type = 'headless';
      sess.tmux_name = '';
      sess.pid = 0;
      sess.state = 3;
      sess.managed = true;
    }

    if (tab) {
      tab.session.engine_type = 'headless';
      tab.session.tmux_name = '';
      tab.session.pid = 0;
      tab.session.state = 3;
      tab.session.managed = true;

      teardownTerminalInTab(tab);
      mountChatInTab(tab);
      activateTab(sessionId);
    } else if (sess) {
      openSessionInTab(sess);
    }

    showUploadToast('Switched to headless chat mode', 'success', 2500);
    await fetchSessions();
  } catch (err) {
    console.error('Failed to switch to headless mode:', err);
    showUploadToast(`Error switching to headless: ${err.message}`, 'error', 4000);
  }
}

// Helper: Check if two session objects represent the same underlying terminal session
function isSameUnderlyingSession(sessA, sessB) {
  if (!sessA || !sessB) return false;
  if (sessA.id && sessB.id && sessA.id === sessB.id) return true;
  if (sessA.old_id && (sessA.old_id === sessB.id || (sessB.old_id && sessA.old_id === sessB.old_id))) return true;
  if (sessB.old_id && sessB.old_id === sessA.id) return true;

  const hostA = sessA.host || 'local';
  const hostB = sessB.host || 'local';
  if (hostA === hostB) {
    if (sessA.tmux_name && sessB.tmux_name && sessA.tmux_name === sessB.tmux_name) {
      return true;
    }
    const agent = sessA.agent || sessB.agent;
    if (agent) {
      if (sessA.tmux_name && sessB.native_id && sessA.tmux_name === `ackbar-${agent}-${sessB.native_id}`) {
        return true;
      }
      if (sessB.tmux_name && sessA.native_id && sessB.tmux_name === `ackbar-${agent}-${sessA.native_id}`) {
        return true;
      }
    }
  }
  return false;
}

// Helper: Cleanly tear down a tab object's connections, observers, terminal, and DOM elements
function destroyTabResources(tab) {
  if (!tab) return;
  teardownChatInTab(tab);
  teardownTerminalInTab(tab);
  if (tab.tabEl && tab.tabEl.parentNode) {
    tab.tabEl.parentNode.removeChild(tab.tabEl);
  }
  if (tab.containerEl && tab.containerEl.parentNode) {
    tab.containerEl.parentNode.removeChild(tab.containerEl);
  }
}

// Setup Session Tab (exclusively Chat for headless sessions, or xterm.js Terminal for tmux sessions)
function openSessionInTab(session, preferredViewMode = null) {
  if (!session) return;
  const tabId = session.id;

  if (!state.openTabs.has(tabId)) {
    for (const [existingId, existingTab] of state.openTabs.entries()) {
      if (existingTab && existingTab.type === 'terminal' && existingTab.session && isSameUnderlyingSession(session, existingTab.session)) {
        migrateTabId(existingId, tabId, session);
        break;
      }
    }
  }

  if (isHideTabsEnabled()) {
    for (const id of Array.from(state.openTabs.keys())) {
      if (id !== tabId) {
        closeTab(id, { skipActivate: true, skipPersist: true, skipRender: true });
      }
    }
  }

  if (state.openTabs.has(tabId)) {
    const existingTab = state.openTabs.get(tabId);
    if (existingTab && existingTab.type === 'terminal') {
      existingTab.session = session;
      const headlessNow = isHeadlessSession(session);
      if (headlessNow && existingTab.viewMode !== 'chat') {
        teardownTerminalInTab(existingTab);
        mountChatInTab(existingTab);
      } else if (!headlessNow && existingTab.viewMode !== 'terminal') {
        teardownChatInTab(existingTab);
        mountTerminalInTab(existingTab);
      } else if (!headlessNow && (!existingTab.socket || existingTab.socket.readyState === WebSocket.CLOSED || existingTab.socket.readyState === WebSocket.CLOSING)) {
        reconnectTerminalTab(tabId);
      }
      if (preferredViewMode === 'chat' || preferredViewMode === 'terminal') {
        setTabViewMode(tabId, preferredViewMode);
      }
      activateTab(tabId);
      markSessionAsRead(session);
      return;
    }
  }

  markSessionAsRead(session);

  session.managed = true;
  if (session.state === 4 || !session.state) {
    session.state = 3;
  }

  if (el.emptyState) el.emptyState.style.display = 'none';

  // 1. Create Tab DOM Element
  const tabEl = document.createElement('div');
  tabEl.className = 'terminal-tab';
  tabEl.dataset.tabId = tabId;

  const titleWrap = document.createElement('div');
  titleWrap.className = 'tab-title-wrap';

  const emojiSpan = document.createElement('span');
  emojiSpan.className = 'tab-emoji';
  emojiSpan.innerHTML = getStateEmoji(session);

  const unreadDot = document.createElement('span');
  unreadDot.className = 'tab-unread-dot unread-dot';
  unreadDot.style.display = (session.is_unread && state.activeTabId !== tabId) ? 'inline-block' : 'none';

  const titleSpan = document.createElement('span');
  titleSpan.className = 'tab-title';
  titleSpan.textContent = session.name || session.agent;
  titleSpan.title = session.name || session.agent;

  const timeFull = formatFullDateTime(session.last_event_at || session.started_at);
  const timeRel = formatRelativeTime(session.last_event_at || session.started_at);
  tabEl.title = `${session.name || session.agent}\nHost: @${formatHostLabel(session.host || 'local')}${timeRel ? `\nLast Active: ${timeRel} (${timeFull})` : ''}`;

  titleWrap.appendChild(emojiSpan);
  titleWrap.appendChild(unreadDot);
  titleWrap.appendChild(titleSpan);

  const closeBtn = document.createElement('button');
  closeBtn.className = 'tab-close-btn';
  closeBtn.textContent = '✕';
  closeBtn.title = 'Close Tab';
  closeBtn.addEventListener('click', (e) => {
    e.stopPropagation();
    closeTab(tabEl.dataset.tabId || tabId);
  });

  tabEl.appendChild(titleWrap);
  tabEl.appendChild(closeBtn);

  // Left click to activate tab
  tabEl.addEventListener('click', (e) => {
    if (e.button === 0) activateTab(tabEl.dataset.tabId || tabId);
  });

  // Middle mouse click to close tab
  tabEl.addEventListener('auxclick', (e) => {
    if (e.button === 1) {
      e.preventDefault();
      e.stopPropagation();
      closeTab(tabEl.dataset.tabId || tabId);
    }
  });

  // Right-click for Tab Context Menu
  tabEl.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    e.stopPropagation();
    showTabContextMenu(e.clientX, e.clientY, tabEl.dataset.tabId || tabId);
  });

  tabEl.addEventListener('mousedown', (e) => {
    if (e.button === 1) e.preventDefault();
  });

  if (el.tabStrip) el.tabStrip.appendChild(tabEl);

  const getActiveTabId = () => tabEl.dataset.tabId || tabId;
  let tabObj = null;
  const getCurrentTab = () => (state.openTabs ? state.openTabs.get(getActiveTabId()) : null) || tabObj;

  // 2. Create Container for either Headless Chat OR Tmux Terminal (never both simultaneously)
  const initialHeadless = isHeadlessSession(session);
  const initialViewMode = initialHeadless ? 'chat' : 'terminal';
  const containerEl = document.createElement('div');
  containerEl.className = `terminal-tab-view has-session-container view-mode-${initialViewMode}`;
  containerEl.id = `termView_${tabId.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
  containerEl.addEventListener('click', () => {
    const currentTab = getCurrentTab();
    if (currentTab && currentTab.viewMode === 'terminal' && (!currentTab.socket || currentTab.socket.readyState === WebSocket.CLOSED || currentTab.socket.readyState === WebSocket.CLOSING)) {
      reconnectTerminalTab(getActiveTabId());
    }
  });
  if (el.terminalViewport) el.terminalViewport.appendChild(containerEl);

  const sessionContainer = document.createElement('div');
  sessionContainer.className = 'session-view-container';
  containerEl.appendChild(sessionContainer);

  // Save in State
  tabObj = {
    id: tabId,
    type: 'terminal',
    session,
    terminal: null,
    fitAddon: null,
    socket: null,
    containerEl,
    sessionContainer,
    chatViewEl: null,
    termViewEl: null,
    viewMode: initialViewMode,
    tabEl,
    chatEventSource: null,
    chatMessagesEl: null,
    chatInputEl: null,
    chatSendBtn: null,
    chatCancelBtn: null,
    chatStatusBadge: null,
    chatEngineBadge: null,
    activeTurnBuffer: '',
    activeTurnMsgEl: null,
    promptQueue: [],
    isQueueExpanded: false,
    isQueuePaused: false,
    chatQueueContainer: null,
    chatQueueBar: null,
    chatQueueCountText: null,
    chatQueueChevron: null,
    chatQueueList: null,
    chatQueueClearBtn: null,
    chatQueueResumeBtn: null,
    pingTimer: null,
    reconnectTimer: null,
    resizeObserver: null,
    reconnectAttempts: 0
  };
  state.openTabs.set(tabId, tabObj);

  if (preferredViewMode === 'terminal' && initialHeadless) {
    handleTabOverflow();
    savePersistedTabs();
    handleTakeWheel(tabId);
    return;
  }
  if (preferredViewMode === 'chat' && !initialHeadless && isHeadlessSupportedAgent(session)) {
    handleTabOverflow();
    savePersistedTabs();
    handleSwitchHeadless(tabId);
    return;
  }

  if (initialHeadless) {
    mountChatInTab(tabObj);
  } else {
    mountTerminalInTab(tabObj);
  }

  activateTab(tabId);
  handleTabOverflow();
}

// Open Rich Session Details Tab (For Observed & Ended Sessions)

function activateTab(tabId) {
  if (state.activeTabId && state.activeTabId !== tabId) {
    const prevTab = state.openTabs.get(state.activeTabId);
    if (prevTab && prevTab.session && prevTab.session.is_unread) {
      markSessionAsRead(prevTab.session);
    }
  }
  state.activeTabId = tabId;

  state.openTabs.forEach((tab, id) => {
    const isActive = id === tabId;
    tab.tabEl.classList.toggle('active', isActive);
    tab.containerEl.classList.toggle('active', isActive);
    try {
      tab.containerEl.inert = !isActive;
      tab.containerEl.setAttribute('aria-hidden', isActive ? 'false' : 'true');
    } catch (_) {}

    if (isActive) {
      const unreadDot = tab.tabEl.querySelector('.tab-unread-dot');
      if (unreadDot) unreadDot.style.display = 'none';
      if (tab.session) {
        markSessionAsRead(tab.session);
        if (tab.session.node_path) {
          state.lastActiveGroup = tab.session.node_path;
        }
        const mode = tab.viewMode || (tab.session.engine_type === 'headless' ? 'chat' : 'terminal');
        updateViewModeButtons(mode);
      }
      if (tab.type === 'terminal') {
        if (tab.viewMode === 'chat' && tab.chatInputEl) {
          tab.chatInputEl.focus();
        } else if (tab.terminal && (!tab.socket || tab.socket.readyState === WebSocket.CLOSED || tab.socket.readyState === WebSocket.CLOSING)) {
          reconnectTerminalTab(tabId);
        }
      }
      setTimeout(() => {
        if (tab.fitAddon && tab.fitAddon.fit) tab.fitAddon.fit();
        if (tab.viewMode === 'chat' && tab.chatInputEl) {
          if (!isAuxiliaryInputFocused(tab.chatInputEl)) {
            tab.chatInputEl.focus();
          }
        } else if (tab.terminal && tab.viewMode !== 'chat') {
          tab.terminal.focus();
          sendTerminalResize(tab.socket, tab.terminal.cols, tab.terminal.rows);
        }
      }, 30);
      setTimeout(() => {
        if (tab.fitAddon && tab.fitAddon.fit) {
          try {
            tab.fitAddon.fit();
            if (tab.terminal && tab.viewMode !== 'chat') {
              sendTerminalResize(tab.socket, tab.terminal.cols, tab.terminal.rows);
            }
          } catch (e) {}
        }
      }, 120);
      updateStatusbar(tab.session);
      if (tab.session && tab.viewMode === 'chat') {
        const sessMatch = state.sessions.find(s => s.id === tab.session.id || (tab.session.native_id && s.native_id === tab.session.native_id));
        const currentSess = sessMatch || tab.session;
        const prevReqId = tab._transcriptReqId || 0;
        if (currentSess) {
          onSessionUpdated(currentSess);
        }
        if (!isSessionBlocked(currentSess)) {
          if (isSessionWorking(currentSess) || (tab.sending && !currentSess)) {
            setChatSending(tab, true);
          }
        }
        if (tab.activeInStreamActivityEl && tab.activeInStreamActivityEl.isConnected) {
          resumeInStreamActivity(tab);
        }
        if ((tab._transcriptReqId || 0) === prevReqId && (Date.now() - (tab._lastTranscriptLoadAt || 0)) > 200) {
          loadChatTranscript(tab);
        }
        if (currentSess && currentSess.engine_type === 'headless') {
          connectChatStream(tab);
        }
      }
    } else {
      disconnectChatStream(tab);
    }
  });

  savePersistedTabs();
  updateTreeActiveSelection(tabId);
  const currentTab = state.openTabs.get(tabId);
  if (currentTab?.type === 'terminal' && currentTab.session?.id) {
    recordSessionVisit(currentTab.session, state.activeWorkspaceId);
  }
}

// Close Tab
function closeTab(tabId, options = {}) {
  const { skipActivate = false, skipPersist = false, skipRender = false } = (typeof options === 'object' && options !== null) ? options : {};
  if (!tabId) return;
  if (tabId.startsWith('details_')) {
    const rawId = tabId.slice('details_'.length);
    if (state.inspectorState && state.inspectorState.sessionId === rawId) {
      closeInspectorPane();
    }
    return;
  }
  const tab = state.openTabs.get(tabId);
  if (tab) {
    destroyTabResources(tab);
    state.openTabs.delete(tabId);
  }

  // Always clean up any orphaned DOM tab/container elements matching tabId
  if (el.tabStrip) {
    const matchingTabs = el.tabStrip.querySelectorAll('.terminal-tab');
    matchingTabs.forEach(node => {
      if (node.dataset.tabId === tabId) {
        node.remove();
      }
    });
  }
  if (el.terminalViewport && !state.openTabs.has(tabId)) {
    const rawId = tabId.startsWith('details_') ? tabId.slice('details_'.length) : tabId;
    const sanitized = rawId.replace(/[^a-zA-Z0-9_-]/g, '_');
    const viewPrefix = tabId.startsWith('details_') ? 'detailsView_' : 'termView_';
    const orphanView = document.getElementById(`${viewPrefix}${sanitized}`);
    if (orphanView && orphanView.parentNode === el.terminalViewport) {
      orphanView.remove();
    }
  }

  if (!skipActivate && (state.activeTabId === tabId || (state.activeTabId && !state.openTabs.has(state.activeTabId)))) {
    const remainingTabIds = Array.from(state.openTabs.keys());
    if (remainingTabIds.length > 0) {
      activateTab(remainingTabIds[remainingTabIds.length - 1]);
    } else {
      state.activeTabId = null;
      if (el.emptyState) el.emptyState.style.display = 'flex';
      resetStatusbar();
    }
  }

  if (!skipPersist) {
    savePersistedTabs();
  }
  handleTabOverflow();
  if (!skipRender) {
    renderTree();
  }
}

// Migrate tab ID smoothly when a placeholder session adopts its real native conversation ID
function migrateTabId(oldId, newId, session) {
  if (!oldId || !newId || oldId === newId) return;
  migrateChatDraft(oldId, newId);
  migrateSessionHistoryId(oldId, newId, session?.workspace_id || '', session?.native_id ?? '');

  const tab = state.openTabs.get(oldId);
  if (tab) {
    const existingNewTab = state.openTabs.get(newId);
    if (existingNewTab && existingNewTab !== tab) {
      destroyTabResources(existingNewTab);
      state.openTabs.delete(newId);
    }

    state.openTabs.delete(oldId);
    tab.id = newId;
    tab.session = session;
    if (tab.tabEl) {
      tab.tabEl.dataset.tabId = newId;
      const titleSpan = tab.tabEl.querySelector('.tab-title');
      if (titleSpan) {
        titleSpan.textContent = session.name || session.agent;
        titleSpan.title = session.name || session.agent;
      }
    }
    if (tab.containerEl) {
      tab.containerEl.id = `termView_${newId.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
    }
    state.openTabs.set(newId, tab);

    if (state.activeTabId === oldId || state.activeTabId === newId) {
      state.activeTabId = newId;
      if (tab.tabEl) tab.tabEl.classList.add('active');
      if (tab.containerEl) tab.containerEl.classList.add('active');
    }
    if (tab.chatEventSource) {
      if (tab.chatStreamSessionId === oldId && tab.chatEventSource.readyState !== 2) {
        tab.chatStreamSessionId = newId;
      } else {
        connectChatStream(tab);
      }
    }
  }

  // Deduplicate any orphaned DOM tab elements for oldId / newId
  if (el.tabStrip) {
    const canonicalTab = state.openTabs.get(newId);
    el.tabStrip.querySelectorAll('.terminal-tab').forEach(node => {
      if (node.dataset.tabId === oldId || (node.dataset.tabId === newId && canonicalTab && node !== canonicalTab.tabEl)) {
        node.remove();
      }
    });
  }

  if (state.inspectorState && state.inspectorState.sessionId === oldId) {
    state.inspectorState.sessionId = newId;
    if (state.inspectorState.session) {
      Object.assign(state.inspectorState.session, session);
    }
    if (state.inspectorState.type === 'details') {
      openSessionDetailsTab(session);
    }
  }

  savePersistedTabs();
  renderTree();
}

// Close All Other Tabs Except KeepTabId
function closeOtherTabs(keepTabId) {
  const tabIds = Array.from(state.openTabs.keys());
  tabIds.forEach(id => {
    if (id !== keepTabId) {
      closeTab(id);
    }
  });
  if (state.openTabs.has(keepTabId)) {
    activateTab(keepTabId);
  }
}

// Close All Tabs to the Right of TargetTabId
function closeTabsToTheRight(targetTabId) {
  const tabIds = Array.from(state.openTabs.keys());
  const idx = tabIds.indexOf(targetTabId);
  if (idx !== -1) {
    for (let i = idx + 1; i < tabIds.length; i++) {
      closeTab(tabIds[i]);
    }
  }
}

// Close All Open Tabs
function closeAllTabs() {
  const tabIds = Array.from(state.openTabs.keys());
  tabIds.forEach(id => closeTab(id));
}

// Auto-reconnect active tabs on Window Focus, Visibility Change, and Network Online
function checkAndReconnectActiveTabs() {
  state.openTabs.forEach((tab, tabId) => {
    if (tab.type === 'terminal') {
      if (tab.viewMode === 'chat') {
        const sessMatch = state.sessions.find(s => s.id === (tab.session && tab.session.id) || (tab.session && tab.session.native_id && s.native_id === tab.session.native_id));
        const currentSess = sessMatch || tab.session;
        if (currentSess) {
          onSessionUpdated(currentSess);
        }
        if (state.activeTabId === tabId) {
          if (currentSess && currentSess.engine_type === 'headless') {
            connectChatStream(tab);
          }
          if (tab.chatInputEl && !isAuxiliaryInputFocused(tab.chatInputEl)) {
            if (document.activeElement !== tab.chatInputEl) {
              tab.chatInputEl.focus();
            } else {
              // Re-assert native Cocoa responder focus after macOS dictation overlays (e.g. Wispr Flow) close
              try {
                const start = tab.chatInputEl.selectionStart;
                const end = tab.chatInputEl.selectionEnd;
                tab.chatInputEl.focus({ preventScroll: true });
                if (typeof start === 'number' && typeof end === 'number') {
                  tab.chatInputEl.setSelectionRange(start, end);
                }
              } catch (_) {}
            }
          }
        }
      } else if (tab.terminal && (!tab.socket || tab.socket.readyState === WebSocket.CLOSED || tab.socket.readyState === WebSocket.CLOSING)) {
        reconnectTerminalTab(tabId);
      }
    }
  });
}

window.addEventListener('focus', checkAndReconnectActiveTabs);
document.addEventListener('visibilitychange', async () => {
  if (document.visibilityState === 'visible') {
    await fetchSessions();
    checkAndReconnectActiveTabs();
  }
});
window.addEventListener('online', async () => {
  await fetchSessions();
  checkAndReconnectActiveTabs();
});

// Persist Open Tabs to localStorage
function savePersistedTabs() {
  try {
    const list = [];
    state.openTabs.forEach((tab, tabId) => {
      if (tab.type === 'terminal') {
        list.push({
          tabId,
          type: 'terminal',
          sessionId: tab.session ? tab.session.id : null,
          host: tab.session ? (tab.session.host || getSelfHostName()) : getSelfHostName()
        });
      }
    });
    localStorage.setItem('ackbar_persisted_tabs', JSON.stringify(list));
    if (state.activeTabId) {
      localStorage.setItem('ackbar_active_tab_id', state.activeTabId);
    }
  } catch (e) {}
}

// Restore Open Tabs from localStorage on Load / Refresh
function restorePersistedTabs() {
  try {
    applyTabStripVisibility();
    const savedStr = localStorage.getItem('ackbar_persisted_tabs');
    if (!savedStr) return;
    const list = JSON.parse(savedStr);
    if (!Array.isArray(list) || list.length === 0) return;

    const activeId = localStorage.getItem('ackbar_active_tab_id');

    runWithoutHistoryRecording(() => {
      if (isHideTabsEnabled()) {
        const resolvedItems = [];
        list.forEach(item => {
          if (item && item.sessionId && (!item.type || item.type === 'terminal')) {
            const sess = state.sessions.find(s => s.id === item.sessionId || s.old_id === item.sessionId);
            if (sess) {
              resolvedItems.push({ item, sess, resolvedTabId: sess.id });
            }
          }
        });
        if (resolvedItems.length === 0) return;

        let chosen = null;
        if (activeId) {
          chosen = resolvedItems.find(entry =>
            entry.item.tabId === activeId ||
            entry.resolvedTabId === activeId ||
            entry.sess.id === activeId ||
            entry.sess.old_id === activeId
          );
        }
        if (!chosen) {
          chosen = resolvedItems[resolvedItems.length - 1];
        }
        if (chosen) {
          openSessionInTab(chosen.sess);
        }
        return;
      }

      const seenTabKeys = new Set();
      const seenTmuxKeys = new Set();

      list.forEach(item => {
        if (item && item.sessionId && (!item.type || item.type === 'terminal')) {
          const sess = state.sessions.find(s => s.id === item.sessionId || s.old_id === item.sessionId);
          if (sess) {
            const tabKey = `terminal:${sess.id}`;
            if (seenTabKeys.has(tabKey)) return;
            seenTabKeys.add(tabKey);

            if (sess.tmux_name) {
              const tmuxKey = `${sess.host || 'local'}:${sess.tmux_name}`;
              if (seenTmuxKeys.has(tmuxKey)) return;
              seenTmuxKeys.add(tmuxKey);
            }
            openSessionInTab(sess);
          }
        }
      });

      if (activeId) {
        if (state.openTabs.has(activeId)) {
          activateTab(activeId);
        } else {
          const migratedSess = state.sessions.find(s => s.old_id === activeId);
          if (migratedSess && state.openTabs.has(migratedSess.id)) {
            activateTab(migratedSess.id);
          }
        }
      }
    });

    const activeTab = state.activeTabId ? state.openTabs.get(state.activeTabId) : null;
    if (activeTab?.type === 'terminal' && activeTab.session?.id) {
      recordSessionVisit(activeTab.session, state.activeWorkspaceId, { replace: true });
    }
  } catch (e) {}
}

// Update Tab States (Emojis & Titles) when Session Events arrive
function updateOpenTabsState() {
  // First reconcile any open tabs whose underlying session ID migrated
  const pendingMigrations = [];
  state.openTabs.forEach((tab, id) => {
    if (tab && tab.type === 'terminal' && tab.session) {
      const exactMatch = state.sessions.find(s => s.id === id);
      if (!exactMatch) {
        const migratedSess = state.sessions.find(s => isSameUnderlyingSession(s, tab.session));
        if (migratedSess && migratedSess.id !== id) {
          pendingMigrations.push({ oldId: id, newId: migratedSess.id, sess: migratedSess });
        }
      }
    }
  });
  pendingMigrations.forEach(({ oldId, newId, sess }) => {
    migrateTabId(oldId, newId, sess);
  });

  // Remove any orphaned DOM tab nodes in #tabStrip that are no longer canonical in state.openTabs
  if (el.tabStrip) {
    el.tabStrip.querySelectorAll('.terminal-tab').forEach(node => {
      const tId = node.dataset.tabId;
      const canonical = tId ? state.openTabs.get(tId) : null;
      if (!canonical || canonical.tabEl !== node) {
        node.remove();
      }
    });
  }

  state.openTabs.forEach((tab, id) => {
    const updatedSess = state.sessions.find(s => s.id === id || `details_${s.id}` === id);
    if (updatedSess) {
      tab.session = updatedSess;
      if (tab.type === 'terminal') {
        const nowHeadless = isHeadlessSession(updatedSess);
        if (nowHeadless && tab.viewMode !== 'chat') {
          teardownTerminalInTab(tab);
          mountChatInTab(tab);
        } else if (!nowHeadless && tab.viewMode !== 'terminal') {
          teardownChatInTab(tab);
          mountTerminalInTab(tab);
        }
      }
      const emojiEl = tab.tabEl.querySelector('.tab-emoji');
      const titleEl = tab.tabEl.querySelector('.tab-title');
      let unreadDot = tab.tabEl.querySelector('.tab-unread-dot');
      if (!unreadDot) {
        unreadDot = document.createElement('span');
        unreadDot.className = 'tab-unread-dot unread-dot';
        const titleWrap = tab.tabEl.querySelector('.tab-title-wrap');
        if (titleWrap && titleEl) {
          titleWrap.insertBefore(unreadDot, titleEl);
        }
      }
      if (unreadDot) {
        unreadDot.style.display = (updatedSess.is_unread && state.activeTabId !== id) ? 'inline-block' : 'none';
      }
      if (emojiEl && tab.type === 'terminal') emojiEl.innerHTML = getStateEmoji(updatedSess);
      if (titleEl && tab.type !== 'doc') titleEl.textContent = updatedSess.name || updatedSess.agent;

      const timeFull = formatFullDateTime(updatedSess.last_event_at || updatedSess.started_at);
      const timeRel = formatRelativeTime(updatedSess.last_event_at || updatedSess.started_at);
      tab.tabEl.title = `${updatedSess.name || updatedSess.agent}\nHost: @${formatHostLabel(updatedSess.host || 'local')}${timeRel ? `\nLast Active: ${timeRel} (${timeFull})` : ''}`;

      if (state.activeTabId === id) {
        updateStatusbar(updatedSess);
      }
    }
  });
}

// Handle Tab Overflow Dropdown on Window Resize
function handleTabOverflow() {
  if (!el.tabStrip || !el.tabOverflowDropdown) return;

  const availableWidth = el.tabStrip.clientWidth;
  const scrollWidth = el.tabStrip.scrollWidth;

  if (scrollWidth > availableWidth + 5 && state.openTabs.size > 2) {
    el.tabOverflowDropdown.style.display = 'block';
    const hiddenCount = Math.max(1, Math.floor((scrollWidth - availableWidth) / 140));
    if (el.tabOverflowCount) el.tabOverflowCount.textContent = `▾ ${hiddenCount} tabs`;
    renderOverflowMenu();
  } else {
    el.tabOverflowDropdown.style.display = 'none';
    if (el.overflowMenuContent) el.overflowMenuContent.classList.remove('show');
  }
}

function renderOverflowMenu() {
  if (!el.overflowMenuContent) return;
  el.overflowMenuContent.innerHTML = '';

  state.openTabs.forEach((tab, tabId) => {
    const item = document.createElement('div');
    item.className = 'overflow-item';
    const icon = tab.type === 'doc' ? '📄' : (tab.type === 'details' ? 'ℹ' : getStateEmoji(tab.session));
    item.innerHTML = `<span>${icon} ${escapeHtml(tab.session.name || tab.session.agent)}</span>`;
    item.addEventListener('click', (e) => {
      if (e.button === 0) {
        activateTab(tabId);
        if (el.overflowMenuContent) el.overflowMenuContent.classList.remove('show');
      }
    });
    item.addEventListener('auxclick', (e) => {
      if (e.button === 1) {
        e.preventDefault();
        e.stopPropagation();
        closeTab(tabId);
      }
    });
    el.overflowMenuContent.appendChild(item);
  });
}

// Right-Click Session Context Menu

export {
  isAuxiliaryInputFocused,
  isHeadlessSession,
  isHeadlessSupportedAgent,
  teardownChatInTab,
  mountChatInTab,
  teardownTerminalInTab,
  mountTerminalInTab,
  isHideTabsEnabled,
  applyTabStripVisibility,
  setTabViewMode,
  updateViewModeButtons,
  handleTakeWheel,
  handleSwitchHeadless,
  openSessionInTab,
  activateTab,
  closeTab,
  closeOtherTabs,
  closeTabsToTheRight,
  closeAllTabs,
  checkAndReconnectActiveTabs,
  savePersistedTabs,
  restorePersistedTabs,
  updateOpenTabsState,
  handleTabOverflow,
  renderOverflowMenu,
  migrateTabId
};
