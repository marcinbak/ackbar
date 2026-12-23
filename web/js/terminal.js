// xterm.js Terminal Tab & WebSocket PTY Connection
import { state, el, saveChatDraft } from './state.js';
import { getAuthToken } from './auth.js';
import {
  getSessionBaseUrl,
  escapeHtml,
  formatBytes,
  isLocalHost,
  getSelfHostName
} from './utils.js';
import { fetchSessions } from './api.js';
import { closeTab } from './tabs.js';
import { renderTree, updateTreeSessionUnread, scheduleRenderTree } from './tree.js';
import { replacePromptInputRange } from './chat.js';


function connectTerminalWebSocket(tab, tabId, term, fitAddon, session) {
  if (!term || !fitAddon || (session && session.engine_type === 'headless' && !session.tmux_name)) {
    return;
  }
  if (tab.pingTimer) {
    clearInterval(tab.pingTimer);
    tab.pingTimer = null;
  }
  if (tab.reconnectTimer) {
    clearTimeout(tab.reconnectTimer);
    tab.reconnectTimer = null;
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

  const hostParam = isLocalHost(session.host) ? getSelfHostName() : session.host;
  const wsBase = session.hostUrl ? session.hostUrl.replace(/^http/, 'ws').replace(/\/$/, '') : `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}`;
  let wsUrl = `${wsBase}/v1/sessions/pty?id=${encodeURIComponent(session.id)}&host=${encodeURIComponent(hostParam)}&cols=${term.cols}&rows=${term.rows}`;
  const token = getAuthToken();
  if (token) {
    wsUrl += `&token=${encodeURIComponent(token)}`;
  }

  try {
    const socket = new WebSocket(wsUrl);
    socket.binaryType = 'arraybuffer';
    tab.socket = socket;

    socket.onopen = () => {
      if (tab.reconnectTimer) {
        clearTimeout(tab.reconnectTimer);
        tab.reconnectTimer = null;
      }
      tab.reconnectAttempts = 0;
      fitAddon.fit();
      sendTerminalResize(socket, term.cols, term.rows);

      // Keepalive Ping from client every 15s to prevent NAT/proxy/sleep timeout
      tab.pingTimer = setInterval(() => {
        if (socket.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: 'ping' }));
        }
      }, 15000);
    };

    socket.onmessage = (event) => {
      const currentTabId = (tab && tab.id) || tabId;
      if (event.data instanceof ArrayBuffer) {
        const u8 = new Uint8Array(event.data);
        if (u8.length === 0) return;
        if (u8[0] === 123) {
          try {
            const text = new TextDecoder().decode(u8);
            if (text.startsWith('{"type":')) return;
          } catch (e) {}
        }
        const textPreview = new TextDecoder().decode(u8.slice(0, 100));
        if (textPreview.includes('[Session was deleted]')) {
          closeTab(currentTabId);
          return;
        }
        term.write(u8);
      } else if (typeof event.data === 'string') {
        if (!event.data || event.data.startsWith('{"type":')) return;
        if (event.data.includes('[Session was deleted]')) {
          closeTab(currentTabId);
          return;
        }
        term.write(event.data);
      } else {
        term.write(event.data);
      }
    };

    socket.onclose = () => {
      if (tab.pingTimer) {
        clearInterval(tab.pingTimer);
        tab.pingTimer = null;
      }

      const currentTabId = (tab && tab.id) || tabId;
      const currentSess = (tab && tab.session) || session;

      // If session was deleted from state, close tab immediately without reconnecting
      const sessMatch = state.sessions.find(s => s.id === currentTabId || (currentSess && s.id === currentSess.id));
      if (!sessMatch || sessMatch.deleted) {
        closeTab(currentTabId);
        return;
      }

      // Only auto-reconnect if tab is still open
      if (state.openTabs.has(currentTabId)) {
        if (document.visibilityState === 'visible') {
          if (!tab.reconnectAttempts || tab.reconnectAttempts === 0) {
            term.write('\r\n\x1b[90m[Connection interrupted — Reconnecting...]\x1b[0m\r\n');
          }
          tab.reconnectAttempts = (tab.reconnectAttempts || 0) + 1;
          const delay = Math.min(10000, 1000 * Math.min(tab.reconnectAttempts, 5));
          tab.reconnectTimer = setTimeout(() => {
            const latestTabId = (tab && tab.id) || currentTabId;
            const latestSess = (tab && tab.session) || currentSess;
            if (state.openTabs.has(latestTabId)) {
              connectTerminalWebSocket(tab, latestTabId, term, fitAddon, latestSess);
            }
          }, delay);
        } else {
          term.write('\r\n\x1b[90m[Session paused — Will resume when focused]\x1b[0m\r\n');
        }
      }
    };

    socket.onerror = (err) => {
      console.error(`[PTY] Tab ${tabId} socket error:`, err);
    };
  } catch (err) {
    console.error(`[PTY] Failed to create socket for ${tabId}:`, err);
  }
}

// Helper to show a floating upload toast notification
function showUploadToast(message, type = 'info', duration = 3000) {
  const toast = document.createElement('div');
  toast.className = `upload-toast ${type}`;
  let icon = '📎';
  if (type === 'success') icon = '✅';
  else if (type === 'error') icon = '⚠️';
  toast.innerHTML = `<span>${icon}</span><span>${escapeHtml(message)}</span>`;
  document.body.appendChild(toast);
  setTimeout(() => {
    toast.style.opacity = '0';
    toast.style.transform = 'translateY(12px)';
    setTimeout(() => toast.remove(), 200);
  }, duration);
  return toast;
}

// Insert quoted file path into prompt textarea at cursor position or append with clean spacing
function insertPathIntoPromptInput(inputEl, filePath) {
  if (!inputEl) return;
  const quotedPath = `"${filePath}" `;
  const val = inputEl.value || '';
  const start = inputEl.selectionStart;
  const end = inputEl.selectionEnd;

  if (typeof start === 'number' && typeof end === 'number' && document.activeElement === inputEl) {
    const before = val.substring(0, start);
    const spaceBefore = (before.length > 0 && !before.endsWith(' ') && !before.endsWith('\n')) ? ' ' : '';
    replacePromptInputRange(inputEl, start, end, spaceBefore + quotedPath);
  } else {
    const spaceBefore = (val.length > 0 && !val.endsWith(' ') && !val.endsWith('\n')) ? ' ' : '';
    replacePromptInputRange(inputEl, val.length, val.length, spaceBefore + quotedPath);
  }
}

const ALLOWED_UPLOAD_EXTENSIONS = new Set([
  'png', 'jpg', 'jpeg', 'webp', 'gif', 'avif', 'bmp', 'svg',
  'pdf', 'txt', 'md', 'log', 'html', 'htm',
  'json', 'yaml', 'yml', 'csv', 'xml'
]);

const ALLOWED_UPLOAD_MIMES = new Set([
  'application/pdf',
  'application/json',
  'application/xml',
  'application/yaml',
  'application/x-yaml',
  'text/xml',
  'text/html'
]);

const UNSUPPORTED_UPLOAD_HINT = 'allowed: images, PDF, TXT, MD, LOG, HTML, XML, JSON, YAML, CSV';

function getFileExtension(filename) {
  if (typeof filename !== 'string') return '';
  const base = filename.split(/[\\/]/).pop() || '';
  const dotIdx = base.lastIndexOf('.');
  if (dotIdx <= 0 || dotIdx === base.length - 1) return '';
  return base.slice(dotIdx + 1).toLowerCase();
}

function imageExtFromMime(mimeType) {
  const type = (typeof mimeType === 'string' ? mimeType : '').split(';')[0].trim().toLowerCase();
  switch (type) {
    case 'image/webp':
      return '.webp';
    case 'image/jpeg':
    case 'image/jpg':
      return '.jpg';
    case 'image/gif':
      return '.gif';
    case 'image/avif':
      return '.avif';
    case 'image/bmp':
    case 'image/x-ms-bmp':
      return '.bmp';
    case 'image/svg+xml':
      return '.svg';
    case 'image/heic':
      return '.heic';
    case 'image/heif':
      return '.heif';
    default:
      return '.png';
  }
}

function isAllowedUploadMime(mimeType) {
  const type = (typeof mimeType === 'string' ? mimeType : '').split(';')[0].trim().toLowerCase();
  if (!type) return false;
  return (
    type.startsWith('image/') ||
    type.startsWith('text/') ||
    type.includes('bmp') ||
    ALLOWED_UPLOAD_MIMES.has(type)
  );
}

function isAllowedUploadFile(filename, mimeType) {
  const ext = getFileExtension(filename);
  return isAllowedUploadMime(mimeType) || ALLOWED_UPLOAD_EXTENSIONS.has(ext);
}

function extractPastedFiles(clipboardData) {
  if (!clipboardData || !clipboardData.items) return [];
  const files = [];
  for (const item of clipboardData.items) {
    if (!item || item.kind !== 'file') continue;
    const itemType = (item.type || '').toLowerCase();
    if (isAllowedUploadMime(itemType)) {
      const file = item.getAsFile();
      if (file) files.push(file);
    } else if (!itemType || itemType === 'application/octet-stream') {
      const file = item.getAsFile();
      if (file && isAllowedUploadFile(file.name, file.type || itemType)) {
        files.push(file);
      }
    }
  }
  return files;
}

function getAttachmentIcon(filename, type) {
  const ext = getFileExtension(filename);
  if ((type && type.startsWith('image/')) || ['png', 'jpg', 'jpeg', 'webp', 'gif', 'avif', 'bmp', 'svg'].includes(ext)) {
    return '🖼️';
  }
  if (ext === 'pdf') return '📑';
  if (['json', 'yaml', 'yml', 'csv', 'xml'].includes(ext)) return '📊';
  if (['html', 'htm'].includes(ext)) return '🌐';
  if (['txt', 'log'].includes(ext)) return '📝';
  if (ext === 'md') return '📋';
  return '📄';
}

function removePendingAttachment(tabObj, id) {
  if (!tabObj || !tabObj.pendingAttachments) return;
  const idx = tabObj.pendingAttachments.findIndex(a => a.id === id);
  if (idx !== -1) {
    const att = tabObj.pendingAttachments[idx];
    if (att.previewUrl && typeof URL !== 'undefined' && URL.revokeObjectURL) {
      try { URL.revokeObjectURL(att.previewUrl); } catch (_) {}
    }
    tabObj.pendingAttachments.splice(idx, 1);
    renderPendingAttachments(tabObj);
  }
}

function renderPendingAttachments(tabObj) {
  if (!tabObj || !tabObj.chatComposerAttachments) return;
  const items = tabObj.pendingAttachments || [];
  saveChatDraft(tabObj.id || (tabObj.session && tabObj.session.id), tabObj.chatInputEl ? tabObj.chatInputEl.value : undefined, items);

  if (items.length === 0) {
    tabObj.chatComposerAttachments.style.display = 'none';
    tabObj.chatComposerAttachments.innerHTML = '';
    return;
  }

  tabObj.chatComposerAttachments.style.display = 'flex';
  tabObj.chatComposerAttachments.innerHTML = '';

  items.forEach(att => {
    const chip = document.createElement('div');
    chip.className = `chat-attachment-chip ${att.status}`;
    chip.dataset.id = att.id;

    let thumbHtml = '';
    if (att.previewUrl) {
      thumbHtml = `<img class="chat-attachment-thumb" src="${att.previewUrl}" alt="${escapeHtml(att.filename)}" />`;
    } else {
      thumbHtml = `<span class="chat-attachment-icon">${getAttachmentIcon(att.filename, att.type)}</span>`;
    }

    let statusHtml = '';
    if (att.status === 'uploading') {
      statusHtml = `<span class="chat-attachment-spinner" title="Uploading...">⏳</span>`;
    } else if (att.status === 'error') {
      statusHtml = `<span class="chat-attachment-error-badge" title="${escapeHtml(att.error || 'Upload failed')}">⚠️</span>`;
    }

    chip.innerHTML = `
      ${thumbHtml}
      <div class="chat-attachment-info">
        <span class="chat-attachment-name" title="${escapeHtml(att.filename)}">${escapeHtml(att.filename)}</span>
        <span class="chat-attachment-size">${formatBytes(att.size)}</span>
      </div>
      ${statusHtml}
      <button class="chat-attachment-remove" type="button" title="Remove attachment" aria-label="Remove">&times;</button>
    `;

    const removeBtn = chip.querySelector('.chat-attachment-remove');
    if (removeBtn) {
      removeBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        removePendingAttachment(tabObj, att.id);
      });
    }

    tabObj.chatComposerAttachments.appendChild(chip);
  });
}

async function addPendingAttachment(tabObj, file) {
  if (!file || !tabObj) return;

  tabObj.pendingAttachments = tabObj.pendingAttachments || [];

  const filename = file.name || (file.type && file.type.startsWith('image/') ? `pasted_image${imageExtFromMime(file.type)}` : 'attachment');
  const ext = getFileExtension(filename);
  const type = (file.type || '').toLowerCase();

  if (!isAllowedUploadFile(filename, type)) {
    showUploadToast(`Unsupported file type: ${filename} (${UNSUPPORTED_UPLOAD_HINT})`, 'error', 4000);
    return;
  }

  const attId = 'att_' + Date.now() + '_' + Math.random().toString(36).substring(2, 8);
  const isImg = type.startsWith('image/') || ['png', 'jpg', 'jpeg', 'webp', 'gif', 'avif', 'bmp', 'svg'].includes(ext);
  let previewUrl = null;
  if (isImg && typeof URL !== 'undefined' && URL.createObjectURL) {
    try {
      previewUrl = URL.createObjectURL(file);
    } catch (_) {}
  }

  const item = {
    id: attId,
    file,
    filename,
    size: file.size,
    type: file.type,
    isImage: isImg,
    previewUrl,
    status: 'uploading',
    path: null,
    error: null
  };

  tabObj.pendingAttachments.push(item);
  renderPendingAttachments(tabObj);

  const formData = new FormData();
  formData.append('file', file, filename);

  const hostParam = (tabObj.session && tabObj.session.host) ? tabObj.session.host : getSelfHostName();
  const baseUrl = getSessionBaseUrl(tabObj.session && tabObj.session.id, tabObj.session);
  const uploadUrl = `${baseUrl}/v1/uploads?host=${encodeURIComponent(hostParam)}&session_id=${encodeURIComponent((tabObj.session && tabObj.session.id) || '')}`;

  const headers = {};
  const token = getAuthToken();
  if (token) {
    headers['X-Ackbar-Token'] = token;
    headers['Authorization'] = `Bearer ${token}`;
  }

  try {
    const res = await fetch(uploadUrl, {
      method: 'POST',
      headers,
      body: formData
    });

    if (!res.ok) {
      const errText = await res.text();
      throw new Error(errText || `Upload failed (HTTP ${res.status})`);
    }

    const data = await res.json();
    if (data.status === 'ok' && data.path) {
      item.status = 'ready';
      item.path = data.path;
      if (data.filename) item.filename = data.filename;
      renderPendingAttachments(tabObj);
    } else {
      throw new Error('Upload succeeded but no destination path returned');
    }
  } catch (err) {
    console.error('Failed to upload attachment:', err);
    item.status = 'error';
    item.error = err.message || 'Upload error';
    showUploadToast(`Upload failed: ${err.message}`, 'error', 4000);
    renderPendingAttachments(tabObj);
  }
}

// Upload file (Image, PDF, Document, or Text) to daemon and inject path into prompt input or active terminal
async function uploadAndAttachFile(file, tabObj, target = 'auto') {
  if (!file || !tabObj) return;

  const isChat = target === 'chat' || (target === 'auto' && tabObj.viewMode === 'chat') || (tabObj.chatInputEl && (!tabObj.socket || tabObj.socket.readyState !== WebSocket.OPEN));
  if (isChat && tabObj.chatComposerAttachments) {
    return addPendingAttachment(tabObj, file);
  }

  const filename = file.name || (file.type && file.type.startsWith('image/') ? `clipboard_image${imageExtFromMime(file.type)}` : 'attachment');
  const type = (file.type || '').toLowerCase();

  if (!isAllowedUploadFile(filename, type)) {
    showUploadToast(`Unsupported file type: ${filename} (${UNSUPPORTED_UPLOAD_HINT})`, 'error', 4000);
    return;
  }

  showUploadToast(`Uploading ${filename}...`, 'info', 2000);

  const formData = new FormData();
  formData.append('file', file, filename);

  const hostParam = (tabObj.session && tabObj.session.host) ? tabObj.session.host : getSelfHostName();
  const baseUrl = getSessionBaseUrl(tabObj.session && tabObj.session.id, tabObj.session);
  const uploadUrl = `${baseUrl}/v1/uploads?host=${encodeURIComponent(hostParam)}&session_id=${encodeURIComponent((tabObj.session && tabObj.session.id) || '')}`;

  const headers = {};
  const token = getAuthToken();
  if (token) {
    headers['X-Ackbar-Token'] = token;
    headers['Authorization'] = `Bearer ${token}`;
  }

  try {
    const res = await fetch(uploadUrl, {
      method: 'POST',
      headers,
      body: formData
    });

    if (!res.ok) {
      const errText = await res.text();
      showUploadToast(`Upload failed: ${errText || res.statusText}`, 'error', 4000);
      return;
    }

    const data = await res.json();
    if (data.status === 'ok' && data.path) {
      showUploadToast(`Attached: ${data.filename || filename}`, 'success', 3000);

      if (tabObj.socket && tabObj.socket.readyState === WebSocket.OPEN) {
        const quotedPath = `"${data.path}" `;
        tabObj.socket.send(quotedPath);
      } else if (tabObj.chatInputEl) {
        insertPathIntoPromptInput(tabObj.chatInputEl, data.path);
      }
    }
  } catch (err) {
    showUploadToast(`Upload error: ${err.message}`, 'error', 4000);
  }
}

// Reconnect Terminal Tab Socket
function reconnectTerminalTab(tabId) {
  const tab = state.openTabs.get(tabId);
  if (!tab || tab.type !== 'terminal' || !tab.terminal || !tab.fitAddon) return;
  if (tab.session && tab.session.engine_type === 'headless' && !tab.session.tmux_name) return;
  connectTerminalWebSocket(tab, tabId, tab.terminal, tab.fitAddon, tab.session);
}

// Mark session state as read
async function markSessionAsRead(session) {
  if (!session || !session.is_unread) return;
  session.is_unread = false;
  const targetInState = (state.sessions || []).find(s => s.id === session.id);
  if (targetInState) targetInState.is_unread = false;
  updateTreeSessionUnread(session.id, false);

  try {
    const hostRec = (state.hosts || []).find(h => h.name === session.host);
    const baseUrl = hostRec && hostRec.url && !isLocalHost(session.host) ? hostRec.url.replace(/\/$/, '') : '';
    fetch(`${baseUrl}/v1/sessions/control?id=${encodeURIComponent(session.id)}&action=read`, { method: 'POST' }).catch((e) => {
      console.warn('Failed to mark session as read on daemon:', e);
    });
  } catch (e) {
    console.warn('Failed to mark session as read on daemon:', e);
  }
}

// ==========================================================================
// Dual-Engine Chat Interface & View Mode Handlers
// ==========================================================================

// Set View Mode for a session tab ('chat' | 'terminal')

// Send a PTY resize to the daemon, skipping it when this socket already sent
// the same size. Tab activation, socket open and fits fire several of these in
// a row; each redundant one used to SIGWINCH the agent (Antigravity reprints
// its whole transcript on every SIGWINCH). The last-sent size lives on the
// socket object, so a reconnect (new socket) always re-sends.
function sendTerminalResize(socket, cols, rows) {
  if (!socket || socket.readyState !== WebSocket.OPEN || cols < 10 || rows < 4) return;
  const last = socket.ackbarLastResize;
  if (last && last.cols === cols && last.rows === rows) return;
  socket.send(JSON.stringify({ type: 'resize', cols, rows }));
  socket.ackbarLastResize = { cols, rows };
}

function parseSafeHttpUrl(text) {
  if (typeof text !== 'string' || !text) return null;
  try {
    const url = new URL(text);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') {
      return null;
    }
    return url;
  } catch (_) {
    return null;
  }
}

function createTerminalLinkHandler(termViewEl) {
  return {
    activate(_event, text) {
      const url = parseSafeHttpUrl(text);
      if (!url) return;
      if (typeof window !== 'undefined' && typeof window.open === 'function') {
        const win = window.open(url.href, '_blank', 'noopener,noreferrer');
        if (win) {
          try {
            win.opener = null;
          } catch (_) {}
        }
      }
    },
    hover(_event, text) {
      if (!termViewEl) return;
      const url = parseSafeHttpUrl(text);
      termViewEl.title = url ? url.href : '';
    },
    leave() {
      if (!termViewEl) return;
      termViewEl.title = '';
    }
  };
}

// Activate Tab

export {
  getFileExtension,
  imageExtFromMime,
  isAllowedUploadMime,
  isAllowedUploadFile,
  extractPastedFiles,
  connectTerminalWebSocket,
  showUploadToast,
  insertPathIntoPromptInput,
  getAttachmentIcon,
  removePendingAttachment,
  renderPendingAttachments,
  addPendingAttachment,
  uploadAndAttachFile,
  reconnectTerminalTab,
  markSessionAsRead,
  sendTerminalResize,
  parseSafeHttpUrl,
  createTerminalLinkHandler
};
