// Interactive Chat Interface & Streaming Transcript
import { state, el, getChatDraft, saveChatDraft, clearChatDraft } from './state.js';
import { getAuthToken } from './auth.js';
import {
  escapeHtml,
  renderMarkdown,
  hasMarkdownSyntax,
  formatRelativeTime,
  formatBytes,
  getSessionBaseUrl,
  openInVSCode,
  formatAgentChatName
} from './utils.js';
import { openSessionDetailsTab, openDocViewerTab, openTranscriptViewerTab } from './details.js';
import { openHandoverModal } from './modals.js';
import {
  getOrCreateFileContextMenu,
  hideChatFileContextMenu,
  showChatFileContextMenu,
  activeFileMenuPill,
  fileContextMenuEl
} from './context-menu.js';
import { handleTakeWheel, isAuxiliaryInputFocused, openSessionInTab } from './tabs.js';
import {
  addPendingAttachment,
  renderPendingAttachments,
  showUploadToast,
  extractPastedFiles,
  getAttachmentIcon
} from './terminal.js';
import { fetchSessions } from './api.js';
import { renderMermaidDiagrams, isMermaidSource } from './mermaid.js';
import { openMediaLightboxFromElement } from './media-lightbox.js';
import { renderAuthCard, mountMCPStatus } from './chat-auth.js';
import { interceptChatInput, updateShellModeHint } from './chat-commands.js';
import {
  formatToolActivity,
  resolveToolDisplay,
  showInStreamActivity as showActivityIndicator,
  pauseInStreamActivity,
  resumeInStreamActivity,
  hideInStreamActivity as hideActivityIndicator,
  deduplicateInStreamActivities,
  resolveFallbackActivityStartTime
} from './chat-activity.js';
import {
  normalizeChecklistItems,
  renderChecklistCard,
  upsertTurnChecklistCard,
  deriveSessionChecklist,
  syncSessionProgressPanel,
  toggleSessionProgressPanel,
  getStoredProgressCollapsed,
  isNarrowChatView
} from './chat-checklist.js';
import {
  getCachedTranscriptTail,
  setCachedTranscriptTail,
  scheduleCachedTranscriptTail,
  clearCachedTranscriptTail,
  clearAllCachedTranscriptTails
} from './transcript-cache.js';


function extractPastedAttachmentFiles(clipboardData) {
  return extractPastedFiles(clipboardData);
}

const MAX_PROMPT_UNDO_HISTORY = 100;

const SEND_BUTTON_ICON_SVG = `
  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round">
    <line x1="12" y1="19" x2="12" y2="5"></line>
    <polyline points="5 12 12 5 19 12"></polyline>
  </svg>
`;

function getInputSelectionRange(inputEl) {
  const value = inputEl.value || '';
  const start = typeof inputEl.selectionStart === 'number'
    ? Math.max(0, Math.min(value.length, inputEl.selectionStart))
    : value.length;
  const end = typeof inputEl.selectionEnd === 'number'
    ? Math.max(start, Math.min(value.length, inputEl.selectionEnd))
    : start;
  return { value, selectionStart: start, selectionEnd: end };
}

function pushPromptUndoSnapshot(inputEl, snapshot) {
  if (!inputEl) return;
  if (!Array.isArray(inputEl._ackbarUndoStack)) {
    inputEl._ackbarUndoStack = [];
  }
  const snap = snapshot || getInputSelectionRange(inputEl);
  const prev = inputEl._ackbarUndoStack[inputEl._ackbarUndoStack.length - 1];
  if (prev && prev.value === snap.value && prev.selectionStart === snap.selectionStart && prev.selectionEnd === snap.selectionEnd) {
    return;
  }
  inputEl._ackbarUndoStack.push(snap);
  if (inputEl._ackbarUndoStack.length > MAX_PROMPT_UNDO_HISTORY) {
    inputEl._ackbarUndoStack.shift();
  }
  inputEl._ackbarRedoStack = [];
}

function resetPromptInputUndoHistory(inputEl) {
  if (!inputEl) return;
  inputEl._ackbarUndoStack = [];
  inputEl._ackbarRedoStack = [];
  inputEl._ackbarNativeUndoActive = undefined;
}

function setPromptInputSelection(inputEl, start, end) {
  if (typeof inputEl.setSelectionRange === 'function') {
  try { inputEl.setSelectionRange(start, end); } catch (_) {}
  } else {
    inputEl.selectionStart = start;
    inputEl.selectionEnd = end;
  }
}

function resizePromptInput(inputEl) {
  if (!inputEl || !inputEl.style) return;
  inputEl.style.height = 'auto';
  inputEl.style.height = Math.min(inputEl.scrollHeight || 0, 180) + 'px';
}

function dispatchPromptInputEvent(inputEl) {
  if (!inputEl || typeof inputEl.dispatchEvent !== 'function') return;
  const evt = typeof Event === 'function' ? new Event('input', { bubbles: true }) : { type: 'input' };
  inputEl.dispatchEvent(evt);
}

function applyPromptSnapshot(inputEl, snap) {
  if (!inputEl || !snap) return;
  inputEl.value = snap.value || '';
  const start = typeof snap.selectionStart === 'number' ? snap.selectionStart : inputEl.value.length;
  const end = typeof snap.selectionEnd === 'number' ? snap.selectionEnd : start;
  setPromptInputSelection(inputEl, start, end);
  resizePromptInput(inputEl);
  dispatchPromptInputEvent(inputEl);
}

function replacePromptInputRange(inputEl, start, end, text) {
  if (!inputEl) return false;
  const beforeValue = inputEl.value || '';
  const safeStart = Math.max(0, Math.min(beforeValue.length, typeof start === 'number' ? start : beforeValue.length));
  const safeEnd = Math.max(safeStart, Math.min(beforeValue.length, typeof end === 'number' ? end : safeStart));
  const insertStr = (typeof text === 'string' ? text : '').replace(/\r\n?/g, '\n');
  if (safeStart === safeEnd && insertStr === '') return false;

  const expectedValue = beforeValue.slice(0, safeStart) + insertStr + beforeValue.slice(safeEnd);
  const caretPos = safeStart + insertStr.length;

  pushPromptUndoSnapshot(inputEl, {
    value: beforeValue,
    selectionStart: safeStart,
    selectionEnd: safeEnd
  });

  if (typeof inputEl.focus === 'function') {
    inputEl.focus();
  }
  setPromptInputSelection(inputEl, safeStart, safeEnd);

  let execInputFired = false;
  const onExecInput = () => { execInputFired = true; };
  if (typeof inputEl.addEventListener === 'function') {
    inputEl.addEventListener('input', onExecInput);
  }
  let nativeInserted = false;
  try {
    if (typeof document !== 'undefined' && typeof document.execCommand === 'function') {
      const inserted = document.execCommand('insertText', false, insertStr);
      nativeInserted = Boolean(inserted && inputEl.value === expectedValue);
    }
  } catch (_) {
    nativeInserted = false;
  } finally {
    if (typeof inputEl.removeEventListener === 'function') {
      inputEl.removeEventListener('input', onExecInput);
    }
  }

  if (nativeInserted) {
    // Keep native browser Cmd+Z active unless an earlier edit already forced fallback mode.
    inputEl._ackbarNativeUndoActive = inputEl._ackbarNativeUndoActive !== false;
    setPromptInputSelection(inputEl, caretPos, caretPos);
    resizePromptInput(inputEl);
    if (!execInputFired) {
      dispatchPromptInputEvent(inputEl);
    }
    return true;
  }

  inputEl._ackbarNativeUndoActive = false;
  inputEl.value = expectedValue;
  setPromptInputSelection(inputEl, caretPos, caretPos);
  resizePromptInput(inputEl);
  dispatchPromptInputEvent(inputEl);
  return true;
}

function handlePromptInputUndoKeydown(inputEl, e) {
  if (!inputEl || !e) return false;
  if (inputEl._ackbarNativeUndoActive !== false) return false;
  if (!(e.metaKey || e.ctrlKey) || e.altKey) return false;

  const key = (e.key || '').toLowerCase();
  const isUndo = key === 'z' && !e.shiftKey;
  const isRedo = (key === 'z' && e.shiftKey) || (key === 'y' && !e.shiftKey && e.ctrlKey && !e.metaKey);
  if (!isUndo && !isRedo) return false;

  if (isUndo) {
    const undoStack = inputEl._ackbarUndoStack;
    if (!Array.isArray(undoStack) || undoStack.length === 0) return false;
    const target = undoStack.pop();
    if (!Array.isArray(inputEl._ackbarRedoStack)) {
      inputEl._ackbarRedoStack = [];
    }
    inputEl._ackbarRedoStack.push(getInputSelectionRange(inputEl));
    applyPromptSnapshot(inputEl, target);
    if (typeof e.preventDefault === 'function') e.preventDefault();
    if (typeof e.stopPropagation === 'function') e.stopPropagation();
    return true;
  }

  const redoStack = inputEl._ackbarRedoStack;
  if (!Array.isArray(redoStack) || redoStack.length === 0) return false;
  const target = redoStack.pop();
  if (!Array.isArray(inputEl._ackbarUndoStack)) {
    inputEl._ackbarUndoStack = [];
  }
  inputEl._ackbarUndoStack.push(getInputSelectionRange(inputEl));
  applyPromptSnapshot(inputEl, target);
  if (typeof e.preventDefault === 'function') e.preventDefault();
  if (typeof e.stopPropagation === 'function') e.stopPropagation();
  return true;
}

function insertTextIntoPromptInput(inputEl, text) {
  if (!inputEl || !text) return;
  const value = inputEl.value || '';
  const start = typeof inputEl.selectionStart === 'number' ? inputEl.selectionStart : value.length;
  const end = typeof inputEl.selectionEnd === 'number' ? inputEl.selectionEnd : value.length;
  replacePromptInputRange(inputEl, start, end, text);
}

// --- Phase 4: Voice Companion & 2-Tier Lazy Speech Pipeline ---

let activeSpeech = null; // { tabObj, msgEl, utterance }
let activeRecognition = null;

function isChatAutoReadEnabled() {
  if (typeof localStorage === 'undefined') return false;
  return localStorage.getItem('ackbar_voice_auto_read') === 'true';
}

function isSimpleSpeechCandidate(md) {
  if (!md || typeof md !== 'string') return true;
  // 1. Strip fenced code blocks
  const withoutCode = md.replace(/```[\s\S]*?```/g, ' ').trim();
  if (!withoutCode) return true;

  // 2. Count words
  const words = withoutCode.split(/\s+/).filter(Boolean);
  if (words.length >= 120) {
    return false;
  }

  // 3. Count table rows (lines containing | that are not separator lines)
  const lines = withoutCode.split('\n');
  let tableRows = 0;
  for (const line of lines) {
    const trimmed = line.trim();
    if (trimmed.startsWith('|') && trimmed.endsWith('|')) {
      if (/^\|[-:\s|]+\|$/.test(trimmed)) {
        continue;
      }
      tableRows++;
    }
  }
  if (tableRows > 3) {
    return false;
  }

  // 4. Count markdown ## / ### section headings
  let headings = 0;
  for (const line of lines) {
    if (/^#{2,3}\s+/.test(line.trim())) {
      headings++;
    }
  }
  if (headings >= 3) {
    return false;
  }

  return true;
}

function sanitizeMarkdownForSpeech(md) {
  if (!md || typeof md !== 'string') return '';
  let text = md;

  // 1. Strip fenced code blocks & diffs
  text = text.replace(/```[\s\S]*?```/g, ' ');

  // 2. Strip Mermaid blocks and ASCII box-drawing diagrams
  const lines = text.split('\n');
  const filteredLines = [];
  const boxCharsRegex = /[┌┐└┘─│├┤┬┴┼═║╔╗╚╝╠╣╦╩╬]/;

  let inTable = false;
  let tableHeaderCols = [];

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const trimmed = line.trim();

    // Skip ASCII box drawing diagrams
    if (boxCharsRegex.test(trimmed)) {
      continue;
    }

    // Small table conversion (<= 3 data rows)
    if (trimmed.startsWith('|') && trimmed.endsWith('|')) {
      if (/^\|[-:\s|]+\|$/.test(trimmed)) {
        continue;
      }
      const cells = trimmed.split('|').slice(1, -1).map(c => c.trim());
      if (!inTable) {
        inTable = true;
        tableHeaderCols = cells;
      } else {
        const rowSentences = [];
        for (let c = 0; c < cells.length; c++) {
          const colName = tableHeaderCols[c] || `Column ${c + 1}`;
          const val = cells[c];
          if (val) {
            rowSentences.push(`${colName}: ${val}`);
          }
        }
        if (rowSentences.length > 0) {
          filteredLines.push(rowSentences.join(', ') + '.');
        }
      }
      continue;
    } else {
      inTable = false;
    }

    filteredLines.push(line);
  }
  text = filteredLines.join('\n');

  // 3. Shorten Markdown links with file:// or file paths to their basename
  text = text.replace(/\[([^\]]+)\]\((?:file:\/\/)?([^)]+)\)/g, (match, label, urlPath) => {
    if (urlPath.includes('/') || urlPath.startsWith('file:')) {
      const cleanPath = urlPath.replace(/^file:\/\//, '').split('#')[0].split('?')[0];
      const base = cleanPath.split('/').filter(Boolean).pop();
      if (base) {
        return base;
      }
    }
    return label;
  });

  // Shorten raw absolute file paths
  text = text.replace(/(?:^|\s)(?:\/[a-zA-Z0-9_\.\-]+)+\/([a-zA-Z0-9_\.\-]+(?:\.[a-zA-Z0-9]+)?)/g, ' $1');

  // 4. Strip or shorten UUIDs and 40-char Git SHA hashes
  text = text.replace(/\b[0-9a-f]{40}\b/gi, 'commit');
  text = text.replace(/\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/gi, '');

  // 5. Strip residual Markdown formatting
  text = text.replace(/>\s*\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]/gi, '');
  text = text.replace(/^\s*>\s?/gm, '');
  text = text.replace(/^\s*#{1,6}\s+/gm, '');
  text = text.replace(/[*_~]{1,3}([^*_~]+)[*_~]{1,3}/g, '$1');
  text = text.replace(/`([^`]+)`/g, '$1');
  text = text.replace(/^\s*[-*+]\s+/gm, '');
  text = text.replace(/^\s*\d+[\.\)]\s+/gm, '');
  text = text.replace(/<[^>]+>/g, ' ');

  // 6. Normalize whitespace
  text = text.replace(/\r\n/g, '\n');
  text = text.replace(/\n+/g, ' ');
  text = text.replace(/\s+/g, ' ').trim();

  return text;
}

// Resolve the currently connected DOM element for an assistant message bubble
function resolveLiveMessageEl(tabObj, msgEl, msgIdx) {
  if (msgEl && msgEl.isConnected) return msgEl;
  if (!tabObj || !tabObj.chatMessagesEl) return msgEl;
  const targetIdx = typeof msgIdx === 'number' && !isNaN(msgIdx) ? msgIdx : (msgEl && msgEl.dataset && msgEl.dataset.msgIndex ? parseInt(msgEl.dataset.msgIndex, 10) : NaN);
  if (!isNaN(targetIdx)) {
    const liveEl = tabObj.chatMessagesEl.querySelector(`.chat-msg.assistant-msg[data-msg-index="${targetIdx}"]`);
    if (liveEl) return liveEl;
  }
  const assistantMsgs = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg');
  if (assistantMsgs.length > 0) {
    return assistantMsgs[assistantMsgs.length - 1];
  }
  return msgEl;
}

function stopActiveSpeech() {
  if (typeof window !== 'undefined' && window.speechSynthesis) {
  try {
      window.speechSynthesis.cancel();
    } catch (_) {}
  }
  if (activeSpeech) {
    const liveEl = resolveLiveMessageEl(activeSpeech.tabObj, activeSpeech.msgEl, activeSpeech.msgIdx);
    if (liveEl) {
      liveEl.classList.remove('speaking');
      const stopBtn = liveEl.querySelector('.btn-stop-chat-msg');
      const readBtn = liveEl.querySelector('.btn-read-chat-msg');
      const replayBtn = liveEl.querySelector('.btn-replay-chat-msg');
      if (stopBtn) stopBtn.style.display = 'none';
      if (readBtn) readBtn.style.display = 'inline-flex';
      if (replayBtn) replayBtn.style.display = 'inline-flex';
    }
    activeSpeech = null;
  }
}

function speakText(text, msgEl, tabObj, onComplete) {
  stopActiveSpeech();
  if (!text || typeof window === 'undefined' || !window.speechSynthesis) {
    if (typeof onComplete === 'function') onComplete();
    return;
  }

  const msgIdx = msgEl && msgEl.dataset && msgEl.dataset.msgIndex ? parseInt(msgEl.dataset.msgIndex, 10) : NaN;
  const liveEl = resolveLiveMessageEl(tabObj, msgEl, msgIdx);

  const utterance = new SpeechSynthesisUtterance(text);
  utterance.rate = 1.05;
  utterance.pitch = 1.0;

  activeSpeech = { tabObj, msgEl: liveEl, msgIdx, utterance };

  if (liveEl) {
    liveEl.classList.add('speaking');
    const readBtn = liveEl.querySelector('.btn-read-chat-msg');
    const stopBtn = liveEl.querySelector('.btn-stop-chat-msg');
    if (readBtn) readBtn.style.display = 'none';
    if (stopBtn) stopBtn.style.display = 'inline-flex';
  }

  utterance.onend = () => {
    const currentLiveEl = resolveLiveMessageEl(tabObj, liveEl, msgIdx);
    if (currentLiveEl) {
      currentLiveEl.classList.remove('speaking');
      const readBtn = currentLiveEl.querySelector('.btn-read-chat-msg');
      const stopBtn = currentLiveEl.querySelector('.btn-stop-chat-msg');
      const replayBtn = currentLiveEl.querySelector('.btn-replay-chat-msg');
      if (stopBtn) stopBtn.style.display = 'none';
      if (readBtn) readBtn.style.display = 'inline-flex';
      if (replayBtn) replayBtn.style.display = 'inline-flex';
    }
    activeSpeech = null;
    if (typeof onComplete === 'function') onComplete();
  };

  utterance.onerror = () => {
    const currentLiveEl = resolveLiveMessageEl(tabObj, liveEl, msgIdx);
    if (currentLiveEl) {
      currentLiveEl.classList.remove('speaking');
      const readBtn = currentLiveEl.querySelector('.btn-read-chat-msg');
      const stopBtn = currentLiveEl.querySelector('.btn-stop-chat-msg');
      const replayBtn = currentLiveEl.querySelector('.btn-replay-chat-msg');
      if (stopBtn) stopBtn.style.display = 'none';
      if (readBtn) readBtn.style.display = 'inline-flex';
      if (replayBtn) replayBtn.style.display = 'inline-flex';
    }
    activeSpeech = null;
  };

  try {
    window.speechSynthesis.speak(utterance);
  } catch (e) {
    console.warn('Speech synthesis failed:', e);
  }
}

async function handleReadChatMessage(tabObj, msgEl, forceFull = false) {
  if (!tabObj || !msgEl) return;
  const msgIdx = msgEl.dataset && msgEl.dataset.msgIndex ? parseInt(msgEl.dataset.msgIndex, 10) : 0;
  let liveEl = resolveLiveMessageEl(tabObj, msgEl, msgIdx);
  const rawContent = (liveEl && liveEl.dataset.rawContent) || msgEl.dataset.rawContent || '';
  if (!rawContent) return;

  tabObj.speechCache = tabObj.speechCache || new Map();
  tabObj.lastSpokenMsgEl = liveEl;

  if (forceFull) {
    const sanitized = sanitizeMarkdownForSpeech(rawContent);
    speakText(sanitized, liveEl, tabObj);
    return;
  }

  // 1. Check client cache
  if (tabObj.speechCache.has(msgIdx)) {
    const cached = tabObj.speechCache.get(msgIdx);
    if (cached.suggested_chips && cached.suggested_chips.length > 0) {
      renderSuggestedChips(tabObj, cached.suggested_chips);
    }
    if (cached.tier === 'structural' || cached.tier === 'haiku' || cached.tier === 'llm' || cached.tier === 'api') {
      const fullBtn = liveEl.querySelector('.btn-full-read-chat-msg');
      if (fullBtn) fullBtn.style.display = 'inline-flex';
    }
    speakText(cached.spoken_text, liveEl, tabObj);
    return;
  }

  // 2. Check if simple prose (< 120 words, <= 3 table rows, < 3 headings) -> Tier 1
  if (isSimpleSpeechCandidate(rawContent)) {
    const sanitized = sanitizeMarkdownForSpeech(rawContent);
    tabObj.speechCache.set(msgIdx, {
      spoken_text: sanitized,
      suggested_chips: [],
      tier: 'simple'
    });
    speakText(sanitized, liveEl, tabObj);
    return;
  }

  // 3. Tier 2: Call daemon POST /v1/sessions/summarize-speech
  const sessionId = tabObj.session ? tabObj.session.id : '';
  const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);

  const readBtn = liveEl.querySelector('.btn-read-chat-msg');
  const origReadHtml = readBtn ? readBtn.innerHTML : '';
  if (readBtn) readBtn.textContent = '⏳ ...';

  try {
    const res = await fetch(`${baseUrl}/v1/sessions/summarize-speech`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        ...(getAuthToken() ? { 'Authorization': `Bearer ${getAuthToken()}` } : {})
      },
      body: JSON.stringify({
        session_id: sessionId,
        message_index: msgIdx,
        content: rawContent
      })
    });

    liveEl = resolveLiveMessageEl(tabObj, liveEl, msgIdx);
    const liveReadBtn = liveEl ? liveEl.querySelector('.btn-read-chat-msg') : readBtn;
    if (liveReadBtn && origReadHtml) liveReadBtn.innerHTML = origReadHtml;

    if (res.ok) {
      const summary = await res.json();
      tabObj.speechCache.set(msgIdx, summary);

      if (summary.suggested_chips && summary.suggested_chips.length > 0) {
        renderSuggestedChips(tabObj, summary.suggested_chips);
      }

      if (liveEl) {
        const fullBtn = liveEl.querySelector('.btn-full-read-chat-msg');
        if (fullBtn) fullBtn.style.display = 'inline-flex';
      }

      speakText(summary.spoken_text, liveEl, tabObj);
      return;
    }
  } catch (err) {
    console.warn('Speech summarizer request failed, falling back to local sanitizer:', err);
  }

  liveEl = resolveLiveMessageEl(tabObj, liveEl, msgIdx);
  const liveReadBtn = liveEl ? liveEl.querySelector('.btn-read-chat-msg') : readBtn;
  if (liveReadBtn && origReadHtml) liveReadBtn.innerHTML = origReadHtml;
  const fallbackSanitized = sanitizeMarkdownForSpeech(rawContent);
  speakText(fallbackSanitized, liveEl, tabObj);
}

function handleReplayChatMessage(tabObj, msgEl) {
  if (!tabObj || !msgEl) return;
  const msgIdx = parseInt(msgEl.dataset.msgIndex, 10) || 0;
  const liveEl = resolveLiveMessageEl(tabObj, msgEl, msgIdx);
  tabObj.speechCache = tabObj.speechCache || new Map();

  if (tabObj.speechCache.has(msgIdx)) {
    const cached = tabObj.speechCache.get(msgIdx);
    speakText(cached.spoken_text, liveEl, tabObj);
  } else {
    handleReadChatMessage(tabObj, liveEl, false);
  }
}

function renderSuggestedChips(tabObj, chips) {
  if (!tabObj || !tabObj.chatViewEl) return;
  const container = tabObj.chatViewEl.querySelector('.chat-suggested-chips');
  if (!container) return;

  if (!chips || !Array.isArray(chips) || chips.length === 0) {
    container.style.display = 'none';
    container.innerHTML = '';
    return;
  }

  container.innerHTML = '';
  container.style.display = 'flex';

  for (const chip of chips) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'chat-suggested-chip';
    btn.textContent = chip;

    btn.addEventListener('click', (e) => {
      e.preventDefault();
      let promptText = chip;
      const isAutoReadOn = isChatAutoReadEnabled();

      if (chip === 'Hear Open Question') {
        promptText = 'What is the open question and what are the trade-offs?';
        if (isAutoReadOn) {
          promptText += ' [Reply concisely in 2–3 spoken sentences]';
        }
      } else if (chip.startsWith('Hear ')) {
        const topic = chip.substring(5).trim();
        promptText = `Tell me about ${topic}`;
        if (isAutoReadOn) {
          promptText += ' [Reply concisely in 2–3 spoken sentences]';
        }
      } else if (chip === 'Approve Plan') {
        promptText = 'Plan looks good, please proceed with implementation.';
      } else if (isAutoReadOn && !chip.includes('[Reply concisely')) {
        promptText += ' [Reply concisely in 2–3 spoken sentences]';
      }

      if (tabObj.chatInputEl) {
        tabObj.chatInputEl.value = promptText;
        tabObj.chatInputEl.dispatchEvent(new Event('input', { bubbles: true }));
        sendChatPrompt(tabObj);
      }
      container.style.display = 'none';
      container.innerHTML = '';
    });

    container.appendChild(btn);
  }
}

function toggleVoiceMic(tabObj) {
  stopActiveSpeech();
  if (!tabObj || !tabObj.chatViewEl) return;
  const micBtn = tabObj.chatViewEl.querySelector('.btn-chat-mic');

  if (activeRecognition) {
  try {
      activeRecognition.stop();
    } catch (_) {}
    activeRecognition = null;
    if (micBtn) {
      micBtn.classList.remove('listening');
      micBtn.textContent = '🎤 Mic: OFF';
    }
    return;
  }

  const SpeechRecognition = typeof window !== 'undefined' &&
    (window.SpeechRecognition || window.webkitSpeechRecognition);

  if (!SpeechRecognition) {
    alert('Speech recognition is not supported in this browser. Please use Chrome, Edge, or Safari.');
    return;
  }

  const recognition = new SpeechRecognition();
  recognition.lang = 'en-US';
  recognition.interimResults = false;
  recognition.maxAlternatives = 1;

  recognition.onstart = () => {
    activeRecognition = recognition;
    if (micBtn) {
      micBtn.classList.add('listening');
      micBtn.textContent = '🎤 Listening...';
    }
  };

  recognition.onresult = (event) => {
    if (!event.results || event.results.length === 0) return;
    const spoken = event.results[0][0].transcript.trim();
    if (!spoken) return;

    const lower = spoken.toLowerCase().replace(/[.,!?;:]+$/, '').trim();
    if (lower === 'repeat that' || lower === 'read that again' || lower === 'repeat' || lower === 'replay') {
      if (tabObj.lastSpokenMsgEl) {
        handleReplayChatMessage(tabObj, tabObj.lastSpokenMsgEl);
      } else {
        const assistantMsgs = tabObj.chatMessagesEl ? tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg') : [];
        if (assistantMsgs.length > 0) {
          handleReadChatMessage(tabObj, assistantMsgs[assistantMsgs.length - 1], false);
        }
      }
      return;
    }

    let finalPrompt = spoken;
    if (isChatAutoReadEnabled() && !finalPrompt.includes('[Reply concisely')) {
      finalPrompt += ' [Reply concisely in 2–3 spoken sentences]';
    }

    if (tabObj.chatInputEl) {
      tabObj.chatInputEl.value = finalPrompt;
      tabObj.chatInputEl.dispatchEvent(new Event('input', { bubbles: true }));
      sendChatPrompt(tabObj);
    }
  };

  recognition.onerror = (event) => {
    console.warn('Speech recognition error:', event.error);
    if (micBtn) {
      micBtn.classList.remove('listening');
      micBtn.textContent = '🎤 Mic: OFF';
    }
    activeRecognition = null;
  };

  recognition.onend = () => {
    if (micBtn) {
      micBtn.classList.remove('listening');
      micBtn.textContent = '🎤 Mic: OFF';
    }
    activeRecognition = null;
  };

  try {
    recognition.start();
  } catch (err) {
    console.warn('Failed to start speech recognition:', err);
    if (micBtn) {
      micBtn.classList.remove('listening');
      micBtn.textContent = '🎤 Mic: OFF';
    }
    activeRecognition = null;
  }
}

// --- Antigravity Native Live Voice Bridge (JETSKI-AUDIO/1 over WebSocket) ---

let activeLiveVoiceBridge = null;

function downsampleTo16kInt16(float32Samples, inputSampleRate) {
  const targetRate = 16000;
  if (!inputSampleRate || inputSampleRate === targetRate) {
    const out = new Int16Array(float32Samples.length);
    for (let i = 0; i < float32Samples.length; i++) {
      const s = Math.max(-1, Math.min(1, float32Samples[i]));
      out[i] = s < 0 ? s * 0x8000 : s * 0x7FFF;
    }
    return out;
  }
  const ratio = inputSampleRate / targetRate;
  const newLength = Math.round(float32Samples.length / ratio);
  const out = new Int16Array(newLength);
  let offsetResult = 0;
  let offsetBuffer = 0;
  while (offsetResult < out.length) {
    const nextOffsetBuffer = Math.round((offsetResult + 1) * ratio);
    let accum = 0;
    let count = 0;
    for (let i = offsetBuffer; i < nextOffsetBuffer && i < float32Samples.length; i++) {
      accum += float32Samples[i];
      count++;
    }
    const avg = count > 0 ? accum / count : 0;
    const s = Math.max(-1, Math.min(1, avg));
    out[offsetResult] = s < 0 ? s * 0x8000 : s * 0x7FFF;
    offsetResult++;
    offsetBuffer = nextOffsetBuffer;
  }
  return out;
}

function updateLiveVoiceBtnUI(tabObj, stateLabel, isActive) {
  if (!tabObj || !tabObj.chatLiveVoiceBtn) return;
  const btn = tabObj.chatLiveVoiceBtn;
  btn.textContent = stateLabel || (isActive ? '🎙️ Live Voice: ON' : '🎙️ Live Voice: OFF');
  btn.classList.toggle('active', Boolean(isActive));
  btn.classList.toggle('listening', Boolean(isActive));
}

export function stopAntigravityLiveVoice(sendStopCmd = true) {
  if (!activeLiveVoiceBridge) return;
  const bridge = activeLiveVoiceBridge;
  activeLiveVoiceBridge = null;

  if (sendStopCmd && bridge.ws && bridge.ws.readyState === WebSocket.OPEN && bridge.sessionId) {
  try {
      bridge.ws.send(JSON.stringify({
        type: 'stop_voice',
        session_id: bridge.sessionId
      }));
    } catch (_) {}
  }

  if (bridge.processor) {
  try { bridge.processor.disconnect(); } catch (_) {}
  }
  if (bridge.micSource) {
  try { bridge.micSource.disconnect(); } catch (_) {}
  }
  if (bridge.mediaStream) {
  try {
      bridge.mediaStream.getTracks().forEach(t => t.stop());
    } catch (_) {}
  }
  if (bridge.scheduledSources) {
    for (const src of bridge.scheduledSources) {
  try { src.stop(); } catch (_) {}
    }
    bridge.scheduledSources = [];
  }
  if (bridge.audioCtx) {
  try { bridge.audioCtx.close(); } catch (_) {}
  }
  if (bridge.ws) {
  try { bridge.ws.close(); } catch (_) {}
  }
  if (bridge.tabObj) {
    updateLiveVoiceBtnUI(bridge.tabObj, '🎙️ Live Voice: OFF', false);
  }
}

export async function toggleAntigravityLiveVoice(tabObj, initialAction = 'start_live') {
  stopActiveSpeech();
  if (!tabObj || !tabObj.session) return;

  if (activeLiveVoiceBridge) {
    stopAntigravityLiveVoice(true);
    return;
  }

  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    showUploadToast('Microphone access requires HTTPS or localhost in this browser.', 'error', 4000);
    return;
  }

  // If the Antigravity session is currently headless, switch it to interactive tmux first so `/voice live` can run
  if (tabObj.session.engine_type !== 'tmux') {
    updateLiveVoiceBtnUI(tabObj, '🎙️ Starting tmux...', true);
    await handleTakeWheel(tabObj.session.id);
  }

  let mediaStream;
  try {
    mediaStream = await navigator.mediaDevices.getUserMedia({
      audio: {
        channelCount: 1,
        sampleRate: 16000,
        echoCancellation: true,
        noiseSuppression: true,
        autoGainControl: true
      }
    });
  } catch (err) {
    console.warn('Failed to acquire microphone for Antigravity Live Voice:', err);
    showUploadToast('Microphone permission denied.', 'error', 3500);
    updateLiveVoiceBtnUI(tabObj, '🎙️ Live Voice: OFF', false);
    return;
  }

  const AudioCtx = window.AudioContext || window.webkitAudioContext;
  const audioCtx = new AudioCtx();
  const sessionId = tabObj.session.id;
  const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);
  const wsProto = baseUrl.startsWith('https:') ? 'wss:' : 'ws:';
  const hostPart = baseUrl.replace(/^https?:\/\//, '') || window.location.host;
  const token = getAuthToken();
  const tokenParam = token ? `&token=${encodeURIComponent(token)}` : '';
  const wsUrl = `${wsProto}//${hostPart}/v1/sessions/voice-bridge?session_id=${encodeURIComponent(sessionId)}${tokenParam}`;

  const ws = new WebSocket(wsUrl);
  ws.binaryType = 'arraybuffer';

  const bridgeState = {
    tabObj,
    sessionId,
    ws,
    mediaStream,
    audioCtx,
    micSource: null,
    processor: null,
    speakerSampleRate: 24000,
    nextPlayTime: 0,
    scheduledSources: []
  };
  activeLiveVoiceBridge = bridgeState;
  updateLiveVoiceBtnUI(tabObj, '🎙️ Connecting...', true);

  const flushSpeakerQueue = () => {
    for (const src of bridgeState.scheduledSources) {
  try { src.stop(); } catch (_) {}
    }
    bridgeState.scheduledSources = [];
    bridgeState.nextPlayTime = audioCtx.currentTime;
  };

  const playSpeakerPCM = (arrayBuffer) => {
    if (!arrayBuffer || arrayBuffer.byteLength < 2) return;
    const int16 = new Int16Array(arrayBuffer);
    const float32 = new Float32Array(int16.length);
    for (let i = 0; i < int16.length; i++) {
      float32[i] = int16[i] / 32768.0;
    }
    const sampleRate = bridgeState.speakerSampleRate || 24000;
    const audioBuffer = audioCtx.createBuffer(1, float32.length, sampleRate);
    audioBuffer.getChannelData(0).set(float32);

    const source = audioCtx.createBufferSource();
    source.buffer = audioBuffer;
    source.connect(audioCtx.destination);

    const now = audioCtx.currentTime;
    const startTime = Math.max(now + 0.012, bridgeState.nextPlayTime);
    bridgeState.nextPlayTime = startTime + audioBuffer.duration;
    bridgeState.scheduledSources.push(source);

    source.onended = () => {
      const idx = bridgeState.scheduledSources.indexOf(source);
      if (idx !== -1) bridgeState.scheduledSources.splice(idx, 1);
    };
    source.start(startTime);
  };

  ws.onopen = () => {
    if (activeLiveVoiceBridge !== bridgeState) return;
    updateLiveVoiceBtnUI(tabObj, '🎙️ Live Voice: ON', true);

    // Wire microphone capture -> 16kHz S16_LE PCM -> binary WebSocket frames
    const micSource = audioCtx.createMediaStreamSource(mediaStream);
    const processor = audioCtx.createScriptProcessor(2048, 1, 1);
    bridgeState.micSource = micSource;
    bridgeState.processor = processor;

    processor.onaudioprocess = (e) => {
      if (activeLiveVoiceBridge !== bridgeState || ws.readyState !== WebSocket.OPEN) return;
      const inputData = e.inputBuffer.getChannelData(0);
      const pcm16 = downsampleTo16kInt16(inputData, audioCtx.sampleRate);
      ws.send(pcm16.buffer);
    };

    micSource.connect(processor);
    processor.connect(audioCtx.destination);

    // Trigger `/voice live` or `/voice dictate` in Antigravity tmux pane
    if (initialAction) {
      ws.send(JSON.stringify({
        type: initialAction,
        session_id: sessionId
      }));
    }
  };

  ws.onmessage = (event) => {
    if (activeLiveVoiceBridge !== bridgeState) return;
    if (event.data instanceof ArrayBuffer) {
      playSpeakerPCM(event.data);
      return;
    }
    if (typeof event.data === 'string') {
  try {
        const msg = JSON.parse(event.data);
        if (msg.type === 'clear') {
          flushSpeakerQueue();
        } else if (msg.type === 'status') {
          if (typeof msg.sample_rate === 'number' && msg.sample_rate > 0) {
            bridgeState.speakerSampleRate = msg.sample_rate;
          }
          if (msg.playing) {
            updateLiveVoiceBtnUI(tabObj, '🔊 Gemini Speaking...', true);
          } else if (msg.recording) {
            updateLiveVoiceBtnUI(tabObj, '🎙️ Live Listening...', true);
          } else {
            updateLiveVoiceBtnUI(tabObj, '🎙️ Live Voice: ON', true);
          }
        } else if (msg.type === 'error' && msg.error) {
          showUploadToast(msg.error, 'error', 4000);
        }
      } catch (_) {}
    }
  };

  ws.onerror = () => {
    if (activeLiveVoiceBridge === bridgeState) {
      stopAntigravityLiveVoice(false);
    }
  };

  ws.onclose = () => {
    if (activeLiveVoiceBridge === bridgeState) {
      stopAntigravityLiveVoice(false);
    }
  };
}

if (typeof window !== 'undefined') {
  window.sanitizeMarkdownForSpeech = sanitizeMarkdownForSpeech;
  window.isSimpleSpeechCandidate = isSimpleSpeechCandidate;
  window.stopActiveSpeech = stopActiveSpeech;
  window.speakText = speakText;
  window.handleReadChatMessage = handleReadChatMessage;
  window.toggleVoiceMic = toggleVoiceMic;
  window.toggleAntigravityLiveVoice = toggleAntigravityLiveVoice;
  window.stopAntigravityLiveVoice = stopAntigravityLiveVoice;
  window.renderSuggestedChips = renderSuggestedChips;
}

// --- Headless UX Controls: Pills, Config Popover, Autocomplete & Interactive Cards ---

const ANTIGRAVITY_DEFAULT_MODELS = [
  { id: 'gemini-4-carbon-high', label: 'Gemini 4 Carbon (High)' },
  { id: 'gemini-4-carbon-medium', label: 'Gemini 4 Carbon (Medium)' },
  { id: 'gemini-4-carbon-low', label: 'Gemini 4 Carbon (Low)' },
  { id: 'gemini-4-hydrogen-xhigh', label: 'Gemini 4 Hydrogen (XHigh)' },
  { id: 'gemini-4-hydrogen-high', label: 'Gemini 4 Hydrogen (High)' },
  { id: 'gemini-4-hydrogen-medium', label: 'Gemini 4 Hydrogen (Medium)' },
  { id: 'gemini-4-hydrogen-low', label: 'Gemini 4 Hydrogen (Low)' },
  { id: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)' },
  { id: 'gemini-pro-orchestrator-argon', label: 'Orchestrator (Argon)' },
  { id: 'gemini-4-argon-high', label: 'Gemini 4 Argon (High)' },
  { id: 'gemini-4-argon-medium', label: 'Gemini 4 Argon (Medium)' },
  { id: 'gemini-4-argon-low', label: 'Gemini 4 Argon (Low)' },
  { id: 'gemini-3.8-flash-high', label: 'Gemini 3.8 Flash (High)' },
  { id: 'gemini-3.8-flash-medium', label: 'Gemini 3.8 Flash (Medium)' },
  { id: 'gemini-3.8-flash-low', label: 'Gemini 3.8 Flash (Low)' },
  { id: 'claude-opus-5-5-high', label: 'Claude Opus 5.5 (High)' },
  { id: 'claude-opus-5-5-medium', label: 'Claude Opus 5.5 (Medium)' },
  { id: 'claude-opus-5-5-low', label: 'Claude Opus 5.5 (Low)' },
  { id: 'claude-sonnet-5-5-high', label: 'Claude Sonnet 5.5 (High)' },
  { id: 'claude-sonnet-5-5-medium', label: 'Claude Sonnet 5.5 (Medium)' },
  { id: 'claude-sonnet-5-5-low', label: 'Claude Sonnet 5.5 (Low)' },
  { id: 'gpt-oss-120b-medium', label: 'GPT-OSS 120B (Medium)' }
];

const CLAUDE_DEFAULT_MODELS = [
  { id: 'claude-fable-5-2', label: 'Claude Fable 5.2' },
  { id: 'claude-fable-5-1', label: 'Claude Fable 5.1' },
  { id: 'claude-opus-5-5', label: 'Claude Opus 5.5' },
  { id: 'claude-sonnet-5-5', label: 'Claude Sonnet 5.5' },
  { id: 'claude-haiku-5-5', label: 'Claude Haiku 5.5' },
  { id: 'claude-opus-4-6', label: 'Claude Opus 4.6' },
  { id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6' },
  { id: 'claude-haiku-4-5', label: 'Claude Haiku 4.5' },
  { id: 'claude-3-7-sonnet-20250219', label: 'Claude 3.7 Sonnet' },
  { id: 'claude-3-5-sonnet-20241022', label: 'Claude 3.5 Sonnet' }
];

const GROK_DEFAULT_MODELS = [
  { id: 'grok-4.7', label: 'Grok 4.7' },
  { id: 'grok-4.6', label: 'Grok 4.6' },
  { id: 'grok-build', label: 'Grok Build' }
];

function getAgentModelOptions(agent, dynamicModels) {
  if (Array.isArray(dynamicModels) && dynamicModels.length > 0) {
    return dynamicModels;
  }
  const ag = (agent || '').toLowerCase();
  if (ag === 'antigravity') return ANTIGRAVITY_DEFAULT_MODELS;
  if (ag === 'grok') return GROK_DEFAULT_MODELS;
  return CLAUDE_DEFAULT_MODELS;
}

function formatModelLabel(model, agent, dynamicModels) {
  if (!model) {
    return 'Default Model';
  }

  const rawClean = String(model).trim();
  const clean = rawClean.includes('[') ? rawClean.split('[')[0].trim() : rawClean;
  const lower = clean.toLowerCase();

  if (lower === 'opus') return 'Claude Opus';
  if (lower === 'sonnet') return 'Claude Sonnet';
  if (lower === 'haiku') return 'Claude Haiku';
  if (lower === 'opusplan') return 'Claude Opus (Plan)';

  const options = getAgentModelOptions(agent, dynamicModels);
  const allDefaults = [...ANTIGRAVITY_DEFAULT_MODELS, ...CLAUDE_DEFAULT_MODELS, ...GROK_DEFAULT_MODELS];

  // Pass 1: exact match on id or label
  const exactMatch = options.find(m => m && (m.id === clean || (m.label && m.label.toLowerCase() === lower)))
    || allDefaults.find(m => m && (m.id === clean || (m.label && m.label.toLowerCase() === lower)));
  if (exactMatch && exactMatch.label) {
    return exactMatch.label;
  }

  const claudeMatch = clean.match(/^claude-(fable|opus|sonnet|haiku)-(\d{1,2})(?:-(\d{1,2}))?(?:-(high|medium|low|xhigh|max))?$/i);
  if (claudeMatch) {
    const fam = claudeMatch[1].toLowerCase();
    const family = fam[0].toUpperCase() + fam.slice(1);
    const version = claudeMatch[3] ? `${claudeMatch[2]}.${claudeMatch[3]}` : claudeMatch[2];
    const effortRaw = claudeMatch[4] ? claudeMatch[4].toLowerCase() : '';
    const effort = effortRaw
      ? ` (${effortRaw === 'xhigh' ? 'XHigh' : effortRaw[0].toUpperCase() + effortRaw.slice(1)})`
      : '';
    return `Claude ${family} ${version}${effort}`;
  }

  // Pass 2: substring match picking longest matching m.id
  const matchingCandidates = [...options, ...allDefaults]
    .filter(m => m && m.id && clean.includes(m.id))
    .sort((a, b) => (b.id ? b.id.length : 0) - (a.id ? a.id.length : 0));
  if (matchingCandidates.length > 0 && matchingCandidates[0].label) {
    return matchingCandidates[0].label;
  }

  if (clean.includes('gemini-pro-orchestrator-argon')) return 'Orchestrator (Argon)';
  if (clean.includes('gemini-pro-orchestrator')) return 'Orchestrator (Carbon)';
  if (clean.includes('gemini-4-carbon')) {
    if (clean.includes('-high')) return 'Gemini 4 Carbon (High)';
    if (clean.includes('-low')) return 'Gemini 4 Carbon (Low)';
    return 'Gemini 4 Carbon (Medium)';
  }
  if (clean.includes('gemini-4-hydrogen')) {
    if (clean.includes('-xhigh')) return 'Gemini 4 Hydrogen (XHigh)';
    if (clean.includes('-high')) return 'Gemini 4 Hydrogen (High)';
    if (clean.includes('-low')) return 'Gemini 4 Hydrogen (Low)';
    return 'Gemini 4 Hydrogen (Medium)';
  }
  if (clean.includes('gemini-4-argon')) {
    if (clean.includes('-high')) return 'Gemini 4 Argon (High)';
    if (clean.includes('-low')) return 'Gemini 4 Argon (Low)';
    return 'Gemini 4 Argon (Medium)';
  }

  if (clean.includes('claude-fable-5-1') || clean === 'claude-fable-5-1') return 'Claude Fable 5.1';
  if (clean.includes('claude-opus-5-5') || clean === 'claude-opus-5-5') return 'Claude Opus 5.5';
  if (clean.includes('claude-sonnet-5-5') || clean === 'claude-sonnet-5-5') return 'Claude Sonnet 5.5';
  if (clean.includes('claude-opus-4-6') || clean === 'claude-opus-4-6') return 'Claude Opus 4.6';
  if (clean.includes('claude-sonnet-4-6') || clean === 'claude-sonnet-4-6') return 'Claude Sonnet 4.6';
  if (clean.includes('claude-haiku-4-5') || clean === 'claude-haiku-4-5') return 'Claude Haiku 4.5';
  if (clean.includes('claude-3-7-sonnet')) return 'Claude 3.7 Sonnet';
  if (clean.includes('claude-3-5-sonnet')) return 'Claude 3.5 Sonnet';
  if (clean.includes('claude-3-5-haiku')) return 'Claude 3.5 Haiku';
  if (clean.includes('claude-3-opus')) return 'Claude 3 Opus';
  if (clean.includes('gemini-3.8-flash')) return 'Gemini 3.8 Flash';
  if (clean.includes('gemini-2.5-pro')) return 'Gemini 2.5 Pro';
  if (clean.includes('gemini-2.5-flash')) return 'Gemini 2.5 Flash';

  return clean;
}

async function fetchSessionAgentModels(tabObj) {
  if (!tabObj || !tabObj.session) return;
  const agent = tabObj.session.agent || '';
  if (tabObj.agentModels && tabObj.agentModelsAgent === agent) {
    return;
  }
  if (tabObj._fetchingAgentModels) return;
  tabObj._fetchingAgentModels = true;

  try {
    const sessionId = tabObj.session.id;
    const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);
    const res = await fetch(`${baseUrl}/v1/sessions/${encodeURIComponent(sessionId)}/suggestions?kind=models`);
    if (res.ok) {
      const data = await res.json();
      if (Array.isArray(data) && data.length > 0) {
        const prevOptions = getAgentModelOptions(agent, tabObj.agentModels);
        const optionsChanged = prevOptions.length !== data.length ||
          data.some((m, idx) => !prevOptions[idx] || prevOptions[idx].id !== m.id || prevOptions[idx].label !== m.label);

        tabObj.agentModels = data;
        tabObj.agentModelsAgent = agent;
        updateStatusPills(tabObj);
        if (optionsChanged && tabObj.chatConfigPopover && tabObj.chatConfigPopover.style.display !== 'none') {
          const selModel = tabObj.chatConfigPopover.querySelector('.config-select-model');
          const selEffort = tabObj.chatConfigPopover.querySelector('.config-select-effort');
          const activeEl = typeof document !== 'undefined' ? document.activeElement : null;
          const isSelectFocused = activeEl && ((selModel && activeEl === selModel) || (selEffort && activeEl === selEffort));
          if (isSelectFocused && selModel) {
            const curVal = selModel.value;
            const sess = tabObj.session;
            const defaultId = !curVal ? (sess.resolved_model || '') : (tabObj.lastDefaultModel || '');
            const defaultOptionLabel = defaultId
              ? `Default (${formatModelLabel(defaultId, sess.agent, tabObj.agentModels)})`
              : 'Default (Agent Default)';
            selModel.innerHTML = '';
            const addOpt = (val, label, isSel) => {
              const opt = document.createElement('option');
              opt.value = val;
              opt.textContent = label;
              opt.selected = Boolean(isSel);
              selModel.appendChild(opt);
            };
            addOpt('', defaultOptionLabel, !curVal);
            if (curVal && !data.some(m => m && m.id === curVal)) {
              addOpt(curVal, formatModelLabel(curVal, sess.agent, tabObj.agentModels), true);
            }
            for (const m of data) {
              if (m && m.id) addOpt(m.id, m.label || m.id, m.id === curVal);
            }
            selModel.value = curVal;
          } else {
            renderConfigPopoverContent(tabObj);
          }
        }
      }
    }
  } catch (err) {
    console.warn('Failed to fetch session models:', err);
  } finally {
    tabObj._fetchingAgentModels = false;
  }
}

function formatEffortLabel(effort) {
  const clean = String(effort || '').trim().toLowerCase();
  if (!clean || clean === 'default') return 'Default';
  if (clean === 'xhigh') return 'X-High';
  return clean.charAt(0).toUpperCase() + clean.slice(1);
}

function updateStatusPills(tabObj) {
  if (!tabObj || !tabObj.session) return;
  const session = tabObj.session;
  const isAntigravity = (session.agent || '').toLowerCase() === 'antigravity';

  if (!session.model && session.resolved_model) {
    tabObj.lastDefaultModel = session.resolved_model;
  }
  if (!session.effort && session.resolved_effort) {
    tabObj.lastDefaultEffort = session.resolved_effort;
  }

  if (tabObj.chatPillModel) {
    tabObj.chatPillModel.textContent = formatModelLabel(session.model || session.resolved_model, session.agent, tabObj.agentModels);
  }

  if (tabObj.chatPillEffort) {
    tabObj.chatPillEffort.style.display = isAntigravity ? 'none' : '';
    if (!isAntigravity) {
      const effort = session.effort || session.resolved_effort || '';
      tabObj.chatPillEffort.textContent = `Effort: ${formatEffortLabel(effort)}`;
    }
  }

  if (tabObj.chatPillMode) {
    const isPlan = session.permission_mode === 'plan';
    if (isPlan) {
      tabObj.chatPillMode.className = 'chat-pill chat-pill-mode pill-plan-mode';
      tabObj.chatPillMode.textContent = '📝 Plan Mode';
      tabObj.chatPillMode.title = 'Plan Mode is ACTIVE (read-only planning). Click to switch to Auto Execution.';
    } else {
      tabObj.chatPillMode.className = 'chat-pill chat-pill-mode pill-auto-mode';
      tabObj.chatPillMode.textContent = '⚡ Auto Mode';
      tabObj.chatPillMode.title = 'Auto Mode is ACTIVE (actions execute automatically). Click to switch to Plan Mode.';
    }
  }

  if (tabObj.chatPillUsageText && tabObj.chatPillUsageDot) {
    const totalTokens = (typeof session.total_tokens === 'number' && session.total_tokens > 0)
      ? session.total_tokens
      : (typeof session.context_tokens === 'number' ? session.context_tokens : 0);
    const defaultMaxTokens = isAntigravity ? 1000000 : 200000;
    const maxTokens = (typeof session.max_context_tokens === 'number' && session.max_context_tokens > 0)
      ? session.max_context_tokens
      : defaultMaxTokens;

    let pct = 0;
    if (typeof session.context_pct === 'number' && session.context_pct > 0) {
      pct = Math.min(100, Math.round(session.context_pct));
    } else if (totalTokens > 0) {
      pct = Math.min(100, Math.round((totalTokens / maxTokens) * 100));
    }
    tabObj.chatPillUsageText.textContent = `${pct}% Context`;
    tabObj.chatPillUsageDot.className = 'chat-pill-dot' + (pct > 80 ? ' dot-usage-high' : (pct > 50 ? ' dot-usage-med' : ''));
  }
}

function toggleChatConfigPopover(tabObj) {
  if (!tabObj || !tabObj.chatConfigPopover) return;
  const popover = tabObj.chatConfigPopover;
  if (popover.style.display !== 'none') {
    tabObj.configSubmenuView = null;
    popover.style.display = 'none';
  } else {
    tabObj.configSubmenuView = null;
    fetchSessionAgentModels(tabObj);
    renderConfigPopoverContent(tabObj);
    popover.style.display = 'flex';
  }
}

function renderConfigPopoverContent(tabObj) {
  if (!tabObj || !tabObj.chatConfigPopover || !tabObj.session) return;
  const popover = tabObj.chatConfigPopover;
  const sess = tabObj.session;
  const model = sess.model || '';
  const effort = sess.effort || '';
  const isPlan = sess.permission_mode === 'plan';
  const isAntigravity = (sess.agent || '').toLowerCase() === 'antigravity';

  if (!tabObj.agentModels || tabObj.agentModelsAgent !== (sess.agent || '')) {
    fetchSessionAgentModels(tabObj);
  }

  const defaultMaxTokens = isAntigravity ? 1000000 : 200000;
  const totalTokens = (typeof sess.total_tokens === 'number' && sess.total_tokens > 0)
    ? sess.total_tokens
    : (typeof sess.context_tokens === 'number' ? sess.context_tokens : 0);
  const maxTokens = (typeof sess.max_context_tokens === 'number' && sess.max_context_tokens > 0)
    ? sess.max_context_tokens
    : defaultMaxTokens;
  let pct = 0;
  if (typeof sess.context_pct === 'number' && sess.context_pct > 0) {
    pct = Math.min(100, Math.round(sess.context_pct));
  } else if (totalTokens > 0) {
    pct = Math.min(100, Math.round((totalTokens / maxTokens) * 100));
  }
  const inputTokens = sess.input_tokens || 0;
  const outputTokens = sess.output_tokens || 0;

  const modelOptions = getAgentModelOptions(sess.agent, tabObj.agentModels);
  const isModelInOptions = modelOptions.some(m => m.id === model);
  let customOptionHtml = '';
  if (model && !isModelInOptions) {
    customOptionHtml = `<option value="${escapeHtml(model)}" selected>${escapeHtml(formatModelLabel(model, sess.agent, tabObj.agentModels))}</option>`;
  }
  const modelOptionsHtml = modelOptions.map(m => {
    const selected = (m.id === model) ? 'selected' : '';
    return `<option value="${escapeHtml(m.id)}" ${selected}>${escapeHtml(m.label)}</option>`;
  }).join('\n');

  const defaultEffort = !effort ? (sess.resolved_effort || '') : (tabObj.lastDefaultEffort || '');
  const defaultEffortLabel = defaultEffort
    ? `Default (${formatEffortLabel(defaultEffort)})`
    : 'Default';

  const effortRowHtml = !isAntigravity ? `
    <div class="config-row">
      <label class="config-label">Reasoning Effort</label>
      <select class="config-select config-select-effort">
        <option value="" ${!effort ? 'selected' : ''}>${escapeHtml(defaultEffortLabel)}</option>
        <option value="none" ${effort === 'none' ? 'selected' : ''}>None</option>
        <option value="minimal" ${effort === 'minimal' ? 'selected' : ''}>Minimal</option>
        <option value="low" ${effort === 'low' ? 'selected' : ''}>Low</option>
        <option value="medium" ${effort === 'medium' ? 'selected' : ''}>Medium</option>
        <option value="high" ${effort === 'high' ? 'selected' : ''}>High</option>
        <option value="xhigh" ${effort === 'xhigh' ? 'selected' : ''}>X-High</option>
        <option value="max" ${effort === 'max' ? 'selected' : ''}>Max</option>
      </select>
    </div>
  ` : '';

  const defaultId = !model ? (sess.resolved_model || '') : (tabObj.lastDefaultModel || '');
  const defaultOptionLabel = defaultId
    ? `Default (${formatModelLabel(defaultId, sess.agent, tabObj.agentModels)})`
    : 'Default (Agent Default)';

  popover.innerHTML = `
    <div class="config-popover-header">
      <div class="config-popover-title">
        <span>⚙️</span>
        <span>Session Configuration</span>
      </div>
      <button type="button" class="btn-close-popover" title="Close">✕</button>
    </div>
    <div class="config-main-view">
      <div class="config-row">
        <label class="config-label">Model</label>
        <select class="config-select config-select-model">
          <option value="" ${!model ? 'selected' : ''}>${escapeHtml(defaultOptionLabel)}</option>
          ${customOptionHtml}
          ${modelOptionsHtml}
        </select>
      </div>
      ${effortRowHtml}
      <div class="config-row">
        <label class="config-label">Execution Mode</label>
        <div class="config-toggle-group">
          <button type="button" class="config-toggle-btn config-btn-auto ${!isPlan ? 'active' : ''}">⚡ Auto Execution</button>
          <button type="button" class="config-toggle-btn config-btn-plan ${isPlan ? 'active' : ''}">📝 Plan Mode</button>
        </div>
      </div>
      <div class="config-row">
        <label class="config-label">Context Usage</label>
        <div class="config-usage-card">
          <div style="display: flex; justify-content: space-between; font-weight: 500;">
            <span>Context Window</span>
            <span class="config-usage-pct">${pct}%</span>
          </div>
          <div class="config-usage-bar">
            <div class="config-usage-fill" style="width: ${pct}%;"></div>
          </div>
          <div class="config-meta-details">
            <span>Input Tokens: ${inputTokens.toLocaleString()}</span>
            <span>Output Tokens: ${outputTokens.toLocaleString()}</span>
            <span>Estimated Context: ${totalTokens.toLocaleString()} / ${maxTokens.toLocaleString()}</span>
          </div>
        </div>
      </div>
      <div class="config-mcp-status-section"></div>
    </div>
    <div class="config-mcp-submenu-view" style="display: none;"></div>
  `;

  const btnClose = popover.querySelector('.btn-close-popover');
  if (btnClose) {
    btnClose.addEventListener('click', () => {
      tabObj.configSubmenuView = null;
      popover.style.display = 'none';
    });
  }

  const selModel = popover.querySelector('.config-select-model');
  if (selModel) {
    selModel.addEventListener('change', () => {
      updateSessionConfig(tabObj, { model: selModel.value });
    });
  }

  const selEffort = popover.querySelector('.config-select-effort');
  if (selEffort) {
    selEffort.addEventListener('change', () => {
      updateSessionConfig(tabObj, { effort: selEffort.value });
    });
  }

  const btnAuto = popover.querySelector('.config-btn-auto');
  if (btnAuto) {
    btnAuto.addEventListener('click', () => {
      updateSessionConfig(tabObj, { permission_mode: 'bypassPermissions' });
    });
  }

  const btnPlan = popover.querySelector('.config-btn-plan');
  if (btnPlan) {
    btnPlan.addEventListener('click', () => {
      updateSessionConfig(tabObj, { permission_mode: 'plan' });
    });
  }

  const mcpSection = popover.querySelector('.config-mcp-status-section');
  if (mcpSection && sess.id) {
    mountMCPStatus(mcpSection, sess.id, tabObj, { submenu: true });
  }
}

function getTabChatAbortSignal(tabObj) {
  if (!tabObj) return undefined;
  if (!tabObj._chatAbortController && typeof AbortController !== 'undefined') {
    tabObj._chatAbortController = new AbortController();
  }
  return tabObj._chatAbortController ? tabObj._chatAbortController.signal : undefined;
}

function setupChatConfigPopover(tabObj) {
  const signal = getTabChatAbortSignal(tabObj);
  document.addEventListener('click', (e) => {
    if (!tabObj || !tabObj.chatConfigPopover) return;
    if (tabObj.chatConfigPopover.style.display === 'none') return;
    if (tabObj.chatConfigPopover.contains(e.target)) return;
    if (tabObj.chatComposerBar && tabObj.chatComposerBar.contains(e.target)) return;
    tabObj.configSubmenuView = null;
    tabObj.chatConfigPopover.style.display = 'none';
  }, signal ? { signal } : undefined);
}

function setupChatSchedulePopover(tabObj) {
  const signal = getTabChatAbortSignal(tabObj);
  document.addEventListener('click', (e) => {
    if (!tabObj || !tabObj.chatSchedulePopover) return;
    if (tabObj.chatSchedulePopover.style.display === 'none') return;
    if (tabObj.chatSchedulePopover.contains(e.target)) return;
    if (tabObj.chatScheduleBtn && tabObj.chatScheduleBtn.contains(e.target)) return;
    tabObj.chatSchedulePopover.style.display = 'none';
  }, signal ? { signal } : undefined);
}

function toggleSchedulePopover(tabObj) {
  if (!tabObj || !tabObj.chatSchedulePopover) return;
  const popover = tabObj.chatSchedulePopover;
  if (popover.style.display !== 'none') {
    popover.style.display = 'none';
    return;
  }

  popover.innerHTML = '';
  const title = document.createElement('div');
  title.className = 'schedule-popover-title';
  title.textContent = '⏱️ Schedule Prompt';
  popover.appendChild(title);

  const blocked = tabObj.session && tabObj.session.blocked;
  const isRateLimit = blocked && blocked.kind === 'rate_limit';
  const resetAt = isRateLimit && blocked.reset_at ? new Date(blocked.reset_at) : null;
  const resetStr = resetAt && !isNaN(resetAt.getTime()) ? resetAt.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '';

  const options = [];
  if (resetStr) {
    options.push({
      label: `⚡ At limit reset (${resetStr})`,
      deliverAt: resetAt.toISOString(),
      className: 'rate-limit-reset'
    });
  }
  options.push(
    { label: '⏱️ In 15 minutes', delaySeconds: 900 },
    { label: '⏱️ In 30 minutes', delaySeconds: 1800 },
    { label: '⏱️ In 1 hour', delaySeconds: 3600 },
    { label: '⏱️ In 2 hours', delaySeconds: 7200 },
    { label: '⏱️ Custom delay (minutes)...', custom: true }
  );

  options.forEach(opt => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = `schedule-popover-item ${opt.className || ''}`.trim();
    btn.textContent = opt.label;
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      popover.style.display = 'none';

      let promptVal = (tabObj.chatInputEl && tabObj.chatInputEl.value ? tabObj.chatInputEl.value.trim() : '');
      if (!promptVal) {
        promptVal = 'Continue';
      }

      const clearComposer = () => {
        if (tabObj.chatInputEl) {
          tabObj.chatInputEl.value = '';
          resetPromptInputUndoHistory(tabObj.chatInputEl);
          tabObj.chatInputEl.style.height = 'auto';
        }
        if (tabObj.session && tabObj.session.id) {
          clearChatDraft(tabObj.session.id);
        }
      };

      if (opt.custom) {
        const input = typeof window !== 'undefined' && typeof window.prompt === 'function' ? window.prompt('Enter delay in minutes:', '45') : null;
        if (!input) return;
        const mins = parseInt(input.trim(), 10);
        if (isNaN(mins) || mins <= 0) return;
        clearComposer();
        sendChatPrompt(tabObj, promptVal, { delay_seconds: mins * 60 });
        return;
      }

      clearComposer();
      if (opt.deliverAt) {
        sendChatPrompt(tabObj, promptVal, { deliver_at: opt.deliverAt });
      } else if (opt.delaySeconds) {
        sendChatPrompt(tabObj, promptVal, { delay_seconds: opt.delaySeconds });
      }
    });
    popover.appendChild(btn);
  });

  popover.style.display = 'flex';
}

function togglePlanMode(tabObj) {
  if (!tabObj || !tabObj.session) return;
  const current = tabObj.session.permission_mode || 'bypassPermissions';
  const next = current === 'plan' ? 'bypassPermissions' : 'plan';
  updateSessionConfig(tabObj, { permission_mode: next });
}

async function updateSessionConfig(tabObj, configUpdate) {
  if (!tabObj || !tabObj.session) return;
  const sessionId = tabObj.session.id;
  const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);

  tabObj.session = { ...tabObj.session, ...configUpdate };
  updateStatusPills(tabObj);
  renderConfigPopoverContent(tabObj);

  try {
    const res = await fetch(`${baseUrl}/v1/sessions/${encodeURIComponent(sessionId)}/config`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(configUpdate)
    });
    if (!res.ok) {
      console.error('Failed to update session config:', await res.text());
    } else {
      const data = await res.json();
      const s = data && data.session ? data.session : data;
      if (s && s.id) {
        tabObj.session = {
          ...tabObj.session,
          ...s,
          model: s.model || '',
          effort: s.effort || '',
          resolved_model: s.resolved_model || '',
          resolved_effort: s.resolved_effort || ''
        };
        updateStatusPills(tabObj);
        renderConfigPopoverContent(tabObj);
      }
    }
  } catch (err) {
    console.error('Error updating session config:', err);
  }
}

function setupChatAutocomplete(tabObj) {
  if (!tabObj || !tabObj.chatInputEl || !tabObj.chatAutocompleteMenu) return;
  const inputEl = tabObj.chatInputEl;
  const menuEl = tabObj.chatAutocompleteMenu;

  let debounceTimer = null;
  let activeKind = '';
  let activeMatch = null;

  tabObj.autocompleteItems = [];
  tabObj.autocompleteSelectedIndex = 0;

  function closeMenu() {
    menuEl.style.display = 'none';
    menuEl.innerHTML = '';
    tabObj.autocompleteItems = [];
    activeMatch = null;
  }

  function highlightActive() {
    const items = menuEl.querySelectorAll('.chat-autocomplete-item');
    items.forEach((item, idx) => {
      if (idx === tabObj.autocompleteSelectedIndex) {
        item.classList.add('active');
        item.scrollIntoView({ block: 'nearest' });
      } else {
        item.classList.remove('active');
      }
    });
  }

  inputEl.addEventListener('input', () => {
    if (debounceTimer) clearTimeout(debounceTimer);
    const text = inputEl.value || '';
    const pos = inputEl.selectionStart;
    const beforeCaret = text.slice(0, pos);

    let match = null;
    let kind = '';
    let triggerWord = '';
    let query = '';
    let matchStart = 0;

    const modelArgMatch = beforeCaret.match(/^\s*\/model\s+([^\r\n]*)$/i);
    const cmdMatch = beforeCaret.match(/^\s*(\/[^\s]*)$/);
    const fileMatch = beforeCaret.match(/(?:^|\s)(@[^\s@]*)$/);

    if (modelArgMatch) {
      match = modelArgMatch;
      triggerWord = beforeCaret;
      kind = 'models';
      query = (modelArgMatch[1] || '').trim();
      matchStart = 0;
    } else if (cmdMatch) {
      match = cmdMatch;
      triggerWord = cmdMatch[1];
      kind = 'commands';
      query = triggerWord.slice(1);
      matchStart = pos - triggerWord.length;
    } else if (fileMatch) {
      match = fileMatch;
      triggerWord = fileMatch[1];
      kind = 'files';
      query = triggerWord.slice(1);
      matchStart = pos - triggerWord.length;
    } else {
      closeMenu();
      return;
    }

    activeKind = kind;
    activeMatch = { matchStart, matchEnd: pos, triggerWord };

    debounceTimer = setTimeout(async () => {
      if (!tabObj.session) return;
      const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
        const res = await fetch(`${baseUrl}/v1/sessions/${encodeURIComponent(tabObj.session.id)}/suggestions?kind=${encodeURIComponent(kind)}&q=${encodeURIComponent(query)}`);
        if (!res.ok) {
          closeMenu();
          return;
        }
        let items = await res.json();
        if (!Array.isArray(items)) items = [];
        if (kind === 'models') {
          const qLower = query.toLowerCase();
          const hasDefault = items.some(m => m && m.id === 'default');
          if (!hasDefault && ('default'.includes(qLower) || 'default model'.includes(qLower))) {
            items = [{ id: 'default', label: 'Default Model' }, ...items];
          }
        }
        if (items.length === 0) {
          closeMenu();
          return;
        }

        tabObj.autocompleteItems = items;
        tabObj.autocompleteSelectedIndex = 0;
        menuEl.innerHTML = '';

        items.forEach((item, idx) => {
          const itemEl = document.createElement('div');
          itemEl.className = 'chat-autocomplete-item' + (idx === 0 ? ' active' : '');
          if (kind === 'commands') {
            itemEl.innerHTML = `
              <div class="autocomplete-item-left">
                <span class="autocomplete-icon">⚡</span>
                <span class="autocomplete-name">${escapeHtml(item.trigger || ('/' + item.name))}</span>
                <span class="autocomplete-desc">${escapeHtml(item.description || '')}</span>
              </div>
              <span class="autocomplete-category">${escapeHtml(item.category || '')}</span>
            `;
          } else if (kind === 'models') {
            itemEl.innerHTML = `
              <div class="autocomplete-item-left">
                <span class="autocomplete-icon">🤖</span>
                <span class="autocomplete-name">${escapeHtml(item.label || item.id)}</span>
                <span class="autocomplete-desc">${escapeHtml(item.id)}</span>
              </div>
            `;
          } else {
            itemEl.innerHTML = `
              <div class="autocomplete-item-left">
                <span class="autocomplete-icon">📄</span>
                <span class="autocomplete-name">${escapeHtml(item.name)}</span>
                <span class="autocomplete-desc">${escapeHtml(item.path)}</span>
              </div>
            `;
          }

          itemEl.addEventListener('mousedown', (e) => {
            e.preventDefault();
            selectAutocompleteItem(tabObj, item, kind, activeMatch);
          });

          menuEl.appendChild(itemEl);
        });

        menuEl.style.display = 'block';
      } catch (err) {
        console.warn('Failed to fetch suggestions:', err);
        closeMenu();
      }
    }, 100);
  });

  inputEl.addEventListener('keydown', (e) => {
    if (menuEl.style.display === 'none' || tabObj.autocompleteItems.length === 0) return;

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      tabObj.autocompleteSelectedIndex = (tabObj.autocompleteSelectedIndex + 1) % tabObj.autocompleteItems.length;
      highlightActive();
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      tabObj.autocompleteSelectedIndex = (tabObj.autocompleteSelectedIndex - 1 + tabObj.autocompleteItems.length) % tabObj.autocompleteItems.length;
      highlightActive();
    } else if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault();
      e.stopPropagation();
      const selected = tabObj.autocompleteItems[tabObj.autocompleteSelectedIndex];
      if (selected) {
        selectAutocompleteItem(tabObj, selected, activeKind, activeMatch);
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      closeMenu();
    }
  });

  const signal = getTabChatAbortSignal(tabObj);
  document.addEventListener('click', (e) => {
    if (menuEl.style.display !== 'none' && !menuEl.contains(e.target) && e.target !== inputEl) {
      closeMenu();
    }
  }, signal ? { signal } : undefined);
}

function selectAutocompleteItem(tabObj, item, kind, match) {
  if (!tabObj || !tabObj.chatInputEl || !item) return;
  const inputEl = tabObj.chatInputEl;
  const menuEl = tabObj.chatAutocompleteMenu;
  if (menuEl) menuEl.style.display = 'none';

  const fullText = inputEl.value || '';
  let start = 0;
  let end = fullText.length;
  if (match) {
    start = match.matchStart;
    end = match.matchEnd;
  }

  if (kind === 'commands') {
    if (item.execution_mode === 'client_action') {
      replacePromptInputRange(inputEl, start, end, '');
      executeClientAction(tabObj, item.name);
      return;
    }
    const insertText = (item.trigger || ('/' + item.name)) + ' ';
    replacePromptInputRange(inputEl, start, end, insertText);
  } else if (kind === 'models') {
    inputEl.value = '';
    resetPromptInputUndoHistory(inputEl);
    clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    inputEl.style.height = 'auto';
    tabObj.autocompleteItems = [];
    interceptChatInput(tabObj, `/model ${item.id}`);
  } else if (kind === 'files') {
    const insertText = '@' + item.path + ' ';
    replacePromptInputRange(inputEl, start, end, insertText);
  }
}

function executeClientAction(tabObj, actionName) {
  if (!tabObj) return;
  switch (actionName) {
    case 'config':
      toggleChatConfigPopover(tabObj);
      break;
    case 'plan':
      togglePlanMode(tabObj);
      break;
    case 'clear':
      interceptChatInput(tabObj, '/clear');
      break;
    case 'restart':
      interceptChatInput(tabObj, '/restart');
      break;
    case 'terminal':
      if (tabObj.session) {
        handleTakeWheel(tabObj.session.id);
      }
      break;
    case 'handover':
      if (tabObj.session) {
        openHandoverModal(tabObj.session);
      }
      break;
    case 'compact':
      interceptChatInput(tabObj, '/compact');
      break;
    case 'voice_live':
      toggleAntigravityLiveVoice(tabObj, 'start_live');
      break;
    case 'voice_dictate':
      toggleAntigravityLiveVoice(tabObj, 'start_dictate');
      break;
    case 'voice_stop':
      stopAntigravityLiveVoice(true);
      break;
    default:
      interceptChatInput(tabObj, '/' + actionName.replace(/_/g, '-'));
      break;
  }
}

let interactiveCardSeq = 0;

function renderInteractiveBlockCard(tabObj, blocked, toolName) {
  if (!tabObj || !tabObj.chatMessagesEl || !blocked) return;
  const requestId = blocked && blocked.request_id ? blocked.request_id : '';

  const existing = tabObj.chatMessagesEl.querySelector('.chat-interactive-card:not(.answered)');
  if (existing) {
    existing.remove();
  }

  if (blocked.kind === 'auth') {
    renderAuthCard(tabObj, blocked, toolName);
    return;
  }

  const isRateLimit = blocked.kind === 'rate_limit';
  if (isRateLimit) {
    const resetTime = blocked.reset_at ? new Date(blocked.reset_at) : null;
    const resetStr = resetTime && !isNaN(resetTime.getTime()) ? resetTime.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '';
    const card = document.createElement('div');
    card.className = 'chat-interactive-card card-rate-limit';
    card.innerHTML = `
      <div class="interactive-card-header">
        <span class="interactive-card-badge">⏳ Rate Limit Reached</span>
        <span class="interactive-card-title">${escapeHtml(blocked.reason || 'Agent reached provider rate limit')}</span>
      </div>
      <div class="interactive-card-body">
        <p class="rate-limit-desc">Execution is paused. Ackbar can automatically resume your conversation once the quota bucket resets.</p>
      </div>
      <div class="interactive-card-actions">
        ${resetStr ? `<button type="button" class="btn btn-primary btn-sm btn-rate-limit-resume-reset">⏱️ Auto-Resume at ${escapeHtml(resetStr)}</button>` : ''}
        <button type="button" class="btn btn-secondary btn-sm btn-rate-limit-resume-1h">⏱️ Resume in 1h</button>
      </div>
    `;

    const btnReset = card.querySelector('.btn-rate-limit-resume-reset');
    const btn1h = card.querySelector('.btn-rate-limit-resume-1h');

    if (btnReset) {
      btnReset.addEventListener('click', async () => {
        btnReset.disabled = true;
        if (btn1h) btn1h.disabled = true;
        card.classList.add('answered');
        card.querySelector('.interactive-card-actions').innerHTML = `<span class="interactive-answered-badge">⏳ Auto-Resume Scheduled for ${escapeHtml(resetStr)}</span>`;
        await submitSessionResponse(tabObj, 'resume', `Resume at ${resetStr}`, requestId);
      });
    }

    if (btn1h) {
      btn1h.addEventListener('click', async () => {
        btn1h.disabled = true;
        if (btnReset) btnReset.disabled = true;
        card.classList.add('answered');
        card.querySelector('.interactive-card-actions').innerHTML = `<span class="interactive-answered-badge">⏳ Auto-Resume Scheduled in 1h</span>`;
        await submitSessionResponse(tabObj, 'resume', 'Resume in 1h', requestId);
      });
    }

    tabObj.chatMessagesEl.appendChild(card);
    scrollChatToBottom(tabObj);
    return;
  }

  const isApproval = blocked.kind === 'approval' ||
    toolName === 'ExitPlanMode' ||
    (Array.isArray(blocked.options) && blocked.options.includes('Approve Plan'));

  const card = document.createElement('div');
  card.className = 'chat-interactive-card' + (isApproval ? ' card-approval' : '');

  if (isApproval) {
    const planText = blocked.reason || '';
    card.innerHTML = `
      <div class="interactive-card-header">
        <span class="interactive-card-badge">📋 Plan Approval</span>
        <span class="interactive-card-title">${escapeHtml(blocked.question || 'Approve Implementation Plan?')}</span>
      </div>
      ${planText ? `<div class="interactive-card-plan">${renderMarkdown(planText)}</div>` : ''}
      <div class="interactive-card-actions">
        <button type="button" class="btn btn-primary btn-sm btn-approve-plan">✓ Approve & Execute</button>
        <button type="button" class="btn btn-secondary btn-sm btn-reject-plan">Request Changes</button>
      </div>
      <div class="interactive-card-feedback" style="display: none;">
        <textarea class="interactive-feedback-input" rows="2" placeholder="Describe the changes you want to the plan..."></textarea>
        <div class="interactive-feedback-actions">
          <button type="button" class="btn btn-primary btn-sm btn-submit-feedback">Send Feedback</button>
          <button type="button" class="btn btn-secondary btn-sm btn-cancel-feedback">Cancel</button>
        </div>
      </div>
    `;

    attachCodeBlockCopyButtons(card);

    const btnApprove = card.querySelector('.btn-approve-plan');
    const btnReject = card.querySelector('.btn-reject-plan');
    const feedbackBox = card.querySelector('.interactive-card-feedback');
    const feedbackInput = card.querySelector('.interactive-feedback-input');
    const btnSubmitFeedback = card.querySelector('.btn-submit-feedback');
    const btnCancelFeedback = card.querySelector('.btn-cancel-feedback');

    btnApprove.addEventListener('click', async () => {
      btnApprove.disabled = true;
      btnReject.disabled = true;
      card.classList.add('answered');
      card.querySelector('.interactive-card-actions').innerHTML = `<span class="interactive-answered-badge">✓ Approved Plan • Executing...</span>`;
      feedbackBox.style.display = 'none';
      await submitSessionResponse(tabObj, 'approve', 'Approve Plan', requestId);
    });

    btnReject.addEventListener('click', () => {
      feedbackBox.style.display = 'flex';
      feedbackInput.focus();
    });

    btnCancelFeedback.addEventListener('click', () => {
      feedbackBox.style.display = 'none';
    });

    btnSubmitFeedback.addEventListener('click', async () => {
      const feedback = feedbackInput.value.trim();
      if (!feedback) {
        feedbackInput.focus();
        return;
      }
      btnSubmitFeedback.disabled = true;
      btnApprove.disabled = true;
      btnReject.disabled = true;
      card.classList.add('answered');
      card.querySelector('.interactive-card-actions').innerHTML = `<span class="interactive-answered-badge">Requested Changes: ${escapeHtml(feedback)}</span>`;
      feedbackBox.style.display = 'none';
      await submitSessionResponse(tabObj, 'reject', feedback, requestId);
    });
  } else {
    const cardUid = ++interactiveCardSeq;
    const questions = (Array.isArray(blocked.questions) && blocked.questions.length > 0)
      ? blocked.questions
      : [{
          question: blocked.question || 'Please provide input:',
          options: blocked.options || [],
          multi_select: false
        }];
    const rawHeader = (blocked.question || '').trim();
    const firstQ = (questions[0]?.question || '').trim();
    const cardBadge = questions.length > 1 ? '❓ Questions' : '❓ Question';
    const cardTitle = (rawHeader && rawHeader !== firstQ)
      ? rawHeader
      : (questions.length > 1 ? `${questions.length} Questions` : 'Input Required');

    let questionsHtml = '';
    questions.forEach((q, qIdx) => {
      const inputType = q.multi_select ? 'checkbox' : 'radio';
      const opts = Array.isArray(q.options) ? q.options : [];
      const fieldName = `q_${cardUid}_${qIdx}`;
      questionsHtml += `
        <div class="interactive-question-group" data-q-idx="${qIdx}">
          ${q.header ? `<div class="interactive-question-header">${escapeHtml(q.header)}</div>` : ''}
          <div class="interactive-question-prompt">${renderMarkdown(q.question || '')}</div>
          <div class="interactive-options-list">
            ${opts.map((opt, oIdx) => `
              <label class="interactive-option-label">
                <input type="${inputType}" name="${fieldName}" value="${escapeHtml(opt)}" ${oIdx === 0 && !q.multi_select ? 'checked' : ''} />
                <span>${escapeHtml(opt)}</span>
              </label>
            `).join('')}
            <label class="interactive-option-label">
              <input type="${inputType}" name="${fieldName}" value="__other__" />
              <span>Other</span>
            </label>
            <div class="interactive-other-box" style="display: none;">
              <input type="text" class="interactive-other-input" placeholder="Type custom answer..." />
            </div>
          </div>
        </div>
      `;
    });

    card.innerHTML = `
      <div class="interactive-card-header">
        <span class="interactive-card-badge">${cardBadge}</span>
        <span class="interactive-card-title">${escapeHtml(cardTitle)}</span>
      </div>
      <div class="interactive-card-body">
        ${questionsHtml}
      </div>
      <div class="interactive-card-actions">
        <button type="button" class="btn btn-primary btn-sm btn-submit-question">Submit Answer</button>
        <button type="button" class="btn btn-secondary btn-sm btn-dismiss-question">Dismiss</button>
      </div>
    `;

    card.querySelectorAll('.interactive-question-prompt').forEach(promptEl => {
      attachCodeBlockCopyButtons(promptEl);
      linkifyChatFiles(promptEl, tabObj.session);
    });

    const cardBody = Array.from(card.children || [])
      .find(n => n.classList?.contains('interactive-card-body'))
      || card.querySelector('.interactive-card-body');
    const getQuestionGroups = () => Array.from(cardBody?.children || [])
      .filter(node => node.classList?.contains('interactive-question-group'));
    const getOptionsList = (group) => Array.from(group.children || [])
      .find(node => node.classList?.contains('interactive-options-list'))
      || group.querySelector('.interactive-options-list');

    getQuestionGroups().forEach(group => {
      const optionsList = getOptionsList(group);
      if (!optionsList) return;
      const otherRadio = optionsList.querySelector('input[value="__other__"]');
      const otherBox = optionsList.querySelector('.interactive-other-box');
      const otherInput = optionsList.querySelector('.interactive-other-input');
      const allInputs = optionsList.querySelectorAll('input[type="radio"], input[type="checkbox"]');

      allInputs.forEach(inp => {
        inp.addEventListener('change', () => {
          if (card.classList.contains('answered')) return;
          if (otherRadio && otherRadio.checked) {
            if (otherBox) otherBox.style.display = 'block';
            if (otherInput) otherInput.focus();
          } else {
            if (otherBox) otherBox.style.display = 'none';
          }
        });
      });
    });

    const cardActions = Array.from(card.children || [])
      .find(n => n.classList?.contains('interactive-card-actions'))
      || card.querySelector('.interactive-card-actions');
    const btnSubmit = cardActions.querySelector('.btn-submit-question');
    const btnDismiss = cardActions.querySelector('.btn-dismiss-question');
    const lockQuestionCard = (badgeHtml) => {
      btnSubmit.disabled = true;
      btnDismiss.disabled = true;
      card.classList.add('answered');
      getQuestionGroups().forEach(group => {
        const optionsList = getOptionsList(group);
        if (!optionsList) return;
        optionsList.querySelectorAll('input[type="radio"], input[type="checkbox"], .interactive-other-input').forEach(inp => {
          inp.disabled = true;
          if (inp.classList.contains('interactive-other-input')) {
            inp.readOnly = true;
          }
        });
      });
      cardActions.innerHTML = badgeHtml;
    };

    btnSubmit.addEventListener('click', async () => {
      if (card.classList.contains('answered')) return;
      const answers = [];
      getQuestionGroups().forEach(group => {
        const optionsList = getOptionsList(group);
        if (!optionsList) return;
        const checked = optionsList.querySelectorAll('input[type="radio"]:checked, input[type="checkbox"]:checked');
        const vals = [];
        checked.forEach(c => {
          if (c.value === '__other__') {
            const otherInput = optionsList.querySelector('.interactive-other-input');
            const txt = otherInput ? otherInput.value.trim() : '';
            if (txt) vals.push(txt);
          } else {
            vals.push(c.value);
          }
        });
        if (vals.length > 0) {
          answers.push(vals.join(', '));
        }
      });

      const finalAnswer = answers.join('; ');
      if (!finalAnswer) return;

      lockQuestionCard(`<span class="interactive-answered-badge">✓ Answered: ${escapeHtml(finalAnswer)}</span>`);
      await submitSessionResponse(tabObj, 'answer', finalAnswer, requestId);
    });

    btnDismiss.addEventListener('click', async () => {
      if (card.classList.contains('answered') || btnDismiss.disabled) return;
      btnSubmit.disabled = true;
      btnDismiss.disabled = true;
      btnDismiss.textContent = 'Dismissing...';
      const ok = await submitSessionResponse(tabObj, 'dismiss', '', requestId);
      if (ok) {
        lockQuestionCard('<span class="interactive-answered-badge">✕ Dismissed</span>');
      } else if (!card.classList.contains('answered')) {
        btnSubmit.disabled = false;
        btnDismiss.disabled = false;
        btnDismiss.textContent = 'Dismiss';
      }
    });
  }

  tabObj.chatMessagesEl.appendChild(card);
  scrollChatToBottom(tabObj);
}

async function submitSessionResponse(tabObj, action, value, requestId = null) {
  if (!tabObj || !tabObj.session) return false;
  const sessionId = tabObj.session.id;
  const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);
  const effectiveRequestId = requestId !== null
    ? requestId
    : ((tabObj.session.blocked && tabObj.session.blocked.request_id) || '');
  const isDismiss = action === 'dismiss';
  const seqBefore = tabObj._chatStateSeq || 0;

  if (!isDismiss) {
    tabObj.session.blocked = null;
    tabObj.session.state = 1;
    if (value) {
      appendChatMessage(tabObj, {
        role: 'user',
        content: value,
        rawPrompt: value,
        timestamp: new Date().toISOString()
      });
    }
    setChatSending(tabObj, true);
  }

  try {
    const res = await fetch(`${baseUrl}/v1/sessions/respond`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        id: sessionId,
        action: action,
        answer: value,
        ...(effectiveRequestId ? { request_id: effectiveRequestId } : {})
      })
    });
    if (!res.ok) {
      const errText = typeof res.text === 'function' ? await res.text().catch(() => '') : '';
      console.error('Failed to submit response:', errText);
      if (!isDismiss) {
        setChatSending(tabObj, false);
      }
      return false;
    }
    if (isDismiss) {
      const data = typeof res.json === 'function' ? await res.json().catch(() => null) : null;
      if ((tabObj._chatStateSeq || 0) === seqBefore) {
        tabObj.session.blocked = null;
        if (data && data.status === 'dismissed') {
          tabObj.session.state = 3;
          if (Array.isArray(state.sessions)) {
            const match = state.sessions.find(s => s.id === sessionId || (tabObj.session.native_id && s.native_id === tabObj.session.native_id));
            if (match) match.state = 3;
          }
          setChatSending(tabObj, false);
        } else {
          setChatSending(tabObj, true);
        }
      }
    }
    return true;
  } catch (err) {
    console.error('Error submitting response to daemon:', err);
    if (!isDismiss) {
      setChatSending(tabObj, false);
    }
    return false;
  }
}


function isChatNearBottom(container, threshold = 80) {
  if (!container) return true;
  const distance = (container.scrollHeight || 0) - (container.scrollTop || 0) - (container.clientHeight || 0);
  return distance <= threshold;
}

function updateChatScrollBottomButton(tabObj) {
  if (!tabObj || !tabObj.chatScrollBottomBtn) return;
  tabObj.chatScrollBottomBtn.style.display = tabObj._chatUserScrolledUp ? 'inline-flex' : 'none';
}

function setProgrammaticScrollTop(tabObj, targetTop) {
  const container = tabObj && tabObj.chatMessagesEl;
  if (!container) return;
  const prevTop = container.scrollTop;
  tabObj._programmaticScroll = true;
  container.scrollTop = targetTop;
  if (container.scrollTop === prevTop) {
    tabObj._programmaticScroll = false;
    tabObj._programmaticScrollTarget = null;
  } else {
    tabObj._programmaticScrollTarget = container.scrollTop;
  }
  updateChatScrollBottomButton(tabObj);
}

function scrollChatToBottom(tabObj, options = {}) {
  if (!tabObj || !tabObj.chatMessagesEl) return false;
  const force = Boolean(options && options.force);
  if (force) {
    tabObj._chatUserScrolledUp = false;
  }
  if (tabObj._chatUserScrolledUp) {
    updateChatScrollBottomButton(tabObj);
    return false;
  }
  setProgrammaticScrollTop(tabObj, tabObj.chatMessagesEl.scrollHeight);
  return true;
}

function setupChatInterface(tabObj, chatViewEl, session) {
  if (tabObj._chatAbortController && typeof tabObj._chatAbortController.abort === 'function') {
    try { tabObj._chatAbortController.abort(); } catch (_) {}
  }
  tabObj._chatAbortController = typeof AbortController !== 'undefined' ? new AbortController() : null;
  const isTmux = session.engine_type === 'tmux';

  chatViewEl.innerHTML = `
    <div class="chat-header-bar">
      <div class="chat-header-left">
        <span class="chat-header-title">${escapeHtml(session.name || session.agent)}</span>
        <span class="chat-engine-badge ${isTmux ? 'badge-tmux' : ''}">
          ${isTmux ? '🖥️ tmux' : '💬 headless'}
        </span>
        <span class="chat-status-badge" style="font-size: 11px; color: var(--text-dim);">🟢 Ready</span>
      </div>
      <div class="chat-header-right">
        <button type="button" class="btn btn-secondary btn-sm btn-chat-progress-toggle" style="display: none;" title="Toggle Task Progress panel" aria-expanded="false">📋 0/0</button>
        ${(session.agent || '').toLowerCase() === 'antigravity' ? `<button class="btn btn-secondary btn-sm btn-chat-live-voice" title="Start two-way Antigravity Gemini Live Voice call (/voice live)">🎙️ Live Voice: OFF</button>` : ''}
        <button class="btn btn-secondary btn-sm btn-chat-autoread" title="Toggle automatic speech playback on completion">🔊 Auto-Read: OFF</button>
        <button class="btn btn-secondary btn-sm btn-chat-mic" title="Toggle voice microphone input">🎤 Mic: OFF</button>
      </div>
    </div>
    <div class="chat-body-row">
      <div class="chat-main-column">
        <div class="chat-messages-container"></div>
        <div class="chat-composer-container">
      <button type="button" class="btn-chat-scroll-bottom" style="display: none;" title="Scroll to latest message" aria-label="Scroll to latest message">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <line x1="12" y1="5" x2="12" y2="19"></line>
          <polyline points="19 12 12 19 5 12"></polyline>
        </svg>
      </button>
      <div class="chat-queue-container" style="display: none;">
        <div class="chat-queue-bar">
          <div class="chat-queue-summary">
            <span class="chat-queue-icon">⏳</span>
            <span class="chat-queue-count-text">0 messages queued up</span>
            <span class="chat-queue-chevron">▾</span>
          </div>
          <div class="chat-queue-actions">
            <button class="btn-chat-queue-resume" style="display: none;" type="button" title="Resume queue execution">▶ Resume</button>
            <button class="btn-chat-queue-clear" type="button" title="Clear all queued messages">Clear all</button>
          </div>
        </div>
        <div class="chat-queue-list" style="display: none;"></div>
      </div>
      <div class="chat-subagents-container" style="display: none;">
        <div class="chat-subagents-bar">
          <div class="chat-subagents-summary">
            <span class="chat-subagents-pulse"></span>
            <span class="chat-subagents-icon">⚡</span>
            <span class="chat-subagents-count-text">0 subagents running...</span>
            <span class="chat-subagents-chevron">▾</span>
          </div>
        </div>
        <div class="chat-subagents-list" style="display: none;"></div>
      </div>
      <div class="chat-suggested-chips" style="display: none;"></div>
      <div class="chat-composer-attachments" style="display: none;"></div>
      <div class="chat-autocomplete-menu" style="display: none;"></div>
      <div class="chat-config-popover" style="display: none;"></div>
      <div class="chat-schedule-popover" style="display: none;"></div>
      <div class="chat-composer-box">
        <textarea class="chat-composer-textarea" rows="1" placeholder="Ask ${escapeHtml(formatAgentChatName(session.agent))} anything... (Enter to send, Shift+Enter for newline)"></textarea>
        <div class="chat-composer-toolbar">
          <div class="chat-composer-toolbar-left">
            <button class="btn-composer-attach" type="button" title="Attach file or image">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"></path>
              </svg>
            </button>
            <input type="file" class="chat-file-input" multiple style="display: none;" accept="image/*,.pdf,.txt,.md,.log,.html,.htm,.xml,.json,.yaml,.yml,.csv" />
            <div class="chat-composer-bar">
              <div class="chat-composer-pills-left">
                <span class="chat-pill chat-pill-model" title="Change Model">Default Model</span>
                <span class="chat-pill chat-pill-effort" title="Reasoning Effort">Effort: Default</span>
                <span class="chat-pill chat-pill-mode pill-auto-mode" title="Click to toggle Auto / Plan Mode">⚡ Auto Mode</span>
              </div>
              <div class="chat-composer-pills-right">
                <span class="chat-pill chat-pill-usage" title="Context Usage">
                  <span class="chat-pill-dot"></span>
                  <span class="chat-pill-usage-text">0% Context</span>
                </span>
                <button type="button" class="chat-pill chat-pill-config" title="Session Configuration">⚙️ /config</button>
              </div>
            </div>
          </div>
          <div class="chat-composer-actions">
            <button class="btn-composer-cancel" style="display: none;" title="Cancel turn (SIGINT)">🛑 Stop</button>
            <button class="btn-composer-schedule" type="button" title="Schedule delayed prompt">⏱️</button>
            <button class="btn-composer-send" type="button" title="Send Prompt (Enter)" aria-label="Send Prompt">${SEND_BUTTON_ICON_SVG}</button>
          </div>
        </div>
      </div>
      <div class="chat-composer-hints">
        <span>💡 Flat-rate OAuth active • Headless streaming • Press Shift+Enter for new line</span>
        <span class="chat-status-hint"></span>
      </div>
        </div>
      </div>
      <aside class="chat-progress-panel" style="display: none;" aria-label="Task Progress">
        <div class="chat-progress-panel-header">
          <div class="chat-progress-panel-title-wrap">
            <span>📋</span>
            <span class="chat-progress-panel-title">Task Progress</span>
            <span class="chat-progress-panel-count">0/0</span>
          </div>
          <div class="chat-progress-panel-header-actions">
            <span class="chat-progress-panel-pct">0%</span>
            <button type="button" class="btn-chat-progress-close" title="Close Task Progress panel" aria-label="Close Task Progress panel">×</button>
          </div>
        </div>
        <div class="chat-progress-panel-track">
          <div class="chat-progress-panel-fill" style="width: 0%"></div>
        </div>
        <div class="chat-progress-panel-list"></div>
      </aside>
    </div>
  `;

  tabObj.promptQueue = tabObj.promptQueue || [];
  tabObj.isQueueExpanded = false;
  tabObj.isQueuePaused = false;
  tabObj.pendingAttachments = [];
  tabObj.runningSubagents = [];
  tabObj.isSubagentsExpanded = false;
  tabObj.chatViewEl = chatViewEl;
  tabObj.isProgressPanelCollapsed = getStoredProgressCollapsed();
  tabObj.sessionChecklist = [];

  tabObj.chatMessagesEl = chatViewEl.querySelector('.chat-messages-container');
  tabObj.chatScrollBottomBtn = chatViewEl.querySelector('.btn-chat-scroll-bottom');
  tabObj.chatSubagentsContainer = chatViewEl.querySelector('.chat-subagents-container');
  tabObj.chatSubagentsBar = chatViewEl.querySelector('.chat-subagents-bar');
  tabObj.chatSubagentsCountText = chatViewEl.querySelector('.chat-subagents-count-text');
  tabObj.chatSubagentsChevron = chatViewEl.querySelector('.chat-subagents-chevron');
  tabObj.chatSubagentsList = chatViewEl.querySelector('.chat-subagents-list');
  tabObj.chatComposerAttachments = chatViewEl.querySelector('.chat-composer-attachments');
  tabObj.chatComposerBar = chatViewEl.querySelector('.chat-composer-bar');
  tabObj.chatPillModel = chatViewEl.querySelector('.chat-pill-model');
  tabObj.chatPillEffort = chatViewEl.querySelector('.chat-pill-effort');
  tabObj.chatPillMode = chatViewEl.querySelector('.chat-pill-mode');
  tabObj.chatPillUsage = chatViewEl.querySelector('.chat-pill-usage');
  tabObj.chatPillUsageText = chatViewEl.querySelector('.chat-pill-usage-text');
  tabObj.chatPillUsageDot = chatViewEl.querySelector('.chat-pill-dot');
  tabObj.chatPillConfig = chatViewEl.querySelector('.chat-pill-config');
  tabObj.chatAutocompleteMenu = chatViewEl.querySelector('.chat-autocomplete-menu');
  tabObj.chatConfigPopover = chatViewEl.querySelector('.chat-config-popover');
  tabObj.chatSchedulePopover = chatViewEl.querySelector('.chat-schedule-popover');
  tabObj.chatComposerBox = chatViewEl.querySelector('.chat-composer-box');
  tabObj.chatAttachBtn = chatViewEl.querySelector('.btn-composer-attach');
  tabObj.chatFileInput = chatViewEl.querySelector('.chat-file-input');
  tabObj.chatInputEl = chatViewEl.querySelector('.chat-composer-textarea');
  tabObj.chatSendBtn = chatViewEl.querySelector('.btn-composer-send');
  tabObj.chatScheduleBtn = chatViewEl.querySelector('.btn-composer-schedule');
  tabObj.chatCancelBtn = chatViewEl.querySelector('.btn-composer-cancel');
  tabObj.chatStatusBadge = chatViewEl.querySelector('.chat-status-badge');
  tabObj.chatEngineBadge = chatViewEl.querySelector('.chat-engine-badge');
  tabObj.chatAutoReadBtn = chatViewEl.querySelector('.btn-chat-autoread');
  tabObj.chatMicBtn = chatViewEl.querySelector('.btn-chat-mic');
  tabObj.chatLiveVoiceBtn = chatViewEl.querySelector('.btn-chat-live-voice');
  tabObj.chatProgressPanelEl = chatViewEl.querySelector('.chat-progress-panel');
  tabObj.chatProgressToggleBtn = chatViewEl.querySelector('.btn-chat-progress-toggle');
  tabObj.chatProgressCloseBtn = chatViewEl.querySelector('.btn-chat-progress-close');
  tabObj.chatSuggestedChipsEl = chatViewEl.querySelector('.chat-suggested-chips');

  if (tabObj.chatProgressToggleBtn) {
    tabObj.chatProgressToggleBtn.addEventListener('click', (e) => {
      e.preventDefault();
      toggleSessionProgressPanel(tabObj);
    });
  }
  if (tabObj.chatProgressCloseBtn) {
    tabObj.chatProgressCloseBtn.addEventListener('click', (e) => {
      e.preventDefault();
      toggleSessionProgressPanel(tabObj, false);
    });
  }
  if (tabObj.progressPanelResizeObserver) {
  try { tabObj.progressPanelResizeObserver.disconnect(); } catch (_) {}
    tabObj.progressPanelResizeObserver = null;
  }
  if (typeof ResizeObserver !== 'undefined') {
    let prevIsNarrow = isNarrowChatView(tabObj);
    const resizeObserver = new ResizeObserver((entries) => {
      const hasEntryWidth = Boolean(entries && entries[0] && entries[0].contentRect && typeof entries[0].contentRect.width === 'number');
      const width = hasEntryWidth ? entries[0].contentRect.width : Number(chatViewEl.clientWidth || 0);
      if (width <= 0) return;
      const nextIsNarrow = width <= 820;
      if (nextIsNarrow !== prevIsNarrow) {
        prevIsNarrow = nextIsNarrow;
        syncSessionProgressPanel(tabObj, tabObj.sessionChecklist, width);
      }
    });
    resizeObserver.observe(chatViewEl);
    tabObj.progressPanelResizeObserver = resizeObserver;
  }

  if (tabObj.chatLiveVoiceBtn) {
    tabObj.chatLiveVoiceBtn.addEventListener('click', (e) => {
      e.preventDefault();
      toggleAntigravityLiveVoice(tabObj, 'start_live');
    });
  }

  const autoReadStored = isChatAutoReadEnabled();
  if (tabObj.chatAutoReadBtn) {
    if (autoReadStored) {
      tabObj.chatAutoReadBtn.textContent = '🔊 Auto-Read: ON';
      tabObj.chatAutoReadBtn.classList.add('active');
    } else {
      tabObj.chatAutoReadBtn.textContent = '🔊 Auto-Read: OFF';
      tabObj.chatAutoReadBtn.classList.remove('active');
    }

    tabObj.chatAutoReadBtn.addEventListener('click', (e) => {
      e.preventDefault();
      const current = isChatAutoReadEnabled();
      const next = !current;
      if (typeof localStorage !== 'undefined') {
        localStorage.setItem('ackbar_voice_auto_read', next ? 'true' : 'false');
      }
      if (next) {
        tabObj.chatAutoReadBtn.textContent = '🔊 Auto-Read: ON';
        tabObj.chatAutoReadBtn.classList.add('active');
      } else {
        tabObj.chatAutoReadBtn.textContent = '🔊 Auto-Read: OFF';
        tabObj.chatAutoReadBtn.classList.remove('active');
        stopActiveSpeech();
      }
    });
  }

  if (tabObj.chatMicBtn) {
    tabObj.chatMicBtn.addEventListener('click', (e) => {
      e.preventDefault();
      toggleVoiceMic(tabObj);
    });
  }

  if (tabObj.chatSubagentsBar) {
    tabObj.chatSubagentsBar.addEventListener('click', () => {
      tabObj.isSubagentsExpanded = !tabObj.isSubagentsExpanded;
      renderSubagentsBar(tabObj);
    });
  }

  if (tabObj.chatAttachBtn && tabObj.chatFileInput) {
    tabObj.chatAttachBtn.addEventListener('click', (e) => {
      e.preventDefault();
      tabObj.chatFileInput.click();
    });

    tabObj.chatFileInput.addEventListener('change', async () => {
      const files = Array.from(tabObj.chatFileInput.files || []);
      tabObj.chatFileInput.value = '';
      for (const file of files) {
        await addPendingAttachment(tabObj, file);
      }
    });
  }

  // Drop Overlay for Drag-and-Drop file uploads (Images, PDFs, Documents, Text)
  const chatDropOverlay = document.createElement('div');
  chatDropOverlay.className = 'chat-drop-overlay';
  chatDropOverlay.innerHTML = `<div class="drop-badge">📎 Drop file to attach to prompt</div>`;
  chatViewEl.appendChild(chatDropOverlay);

  let chatDragCounter = 0;
  chatViewEl.addEventListener('dragenter', (e) => {
    if (e.dataTransfer && e.dataTransfer.types && Array.from(e.dataTransfer.types).includes('Files')) {
      e.preventDefault();
      chatDragCounter++;
      chatDropOverlay.classList.add('active');
      if (tabObj.chatComposerBox) tabObj.chatComposerBox.classList.add('drag-over');
    }
  });

  chatViewEl.addEventListener('dragover', (e) => {
    e.preventDefault();
    if (e.dataTransfer && e.dataTransfer.types && Array.from(e.dataTransfer.types).includes('Files')) {
      e.dataTransfer.dropEffect = 'copy';
      chatDropOverlay.classList.add('active');
      if (tabObj.chatComposerBox) tabObj.chatComposerBox.classList.add('drag-over');
    }
  });

  chatViewEl.addEventListener('dragleave', (e) => {
    chatDragCounter--;
    if (chatDragCounter <= 0 || !chatViewEl.contains(e.relatedTarget)) {
      chatDragCounter = 0;
      chatDropOverlay.classList.remove('active');
      if (tabObj.chatComposerBox) tabObj.chatComposerBox.classList.remove('drag-over');
    }
  });

  chatViewEl.addEventListener('drop', async (e) => {
    e.preventDefault();
    e.stopPropagation();
    chatDragCounter = 0;
    chatDropOverlay.classList.remove('active');
    if (tabObj.chatComposerBox) tabObj.chatComposerBox.classList.remove('drag-over');
    if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      for (const file of e.dataTransfer.files) {
        await addPendingAttachment(tabObj, file);
      }
    }
  });

  chatDropOverlay.addEventListener('dragover', (e) => {
    e.preventDefault();
    if (e.dataTransfer && e.dataTransfer.types && Array.from(e.dataTransfer.types).includes('Files')) {
      e.dataTransfer.dropEffect = 'copy';
    }
  });

  chatDropOverlay.addEventListener('drop', async (e) => {
    e.preventDefault();
    e.stopPropagation();
    chatDragCounter = 0;
    chatDropOverlay.classList.remove('active');
    if (tabObj.chatComposerBox) tabObj.chatComposerBox.classList.remove('drag-over');
    if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      for (const file of e.dataTransfer.files) {
        await addPendingAttachment(tabObj, file);
      }
    }
  });

  tabObj.chatQueueContainer = chatViewEl.querySelector('.chat-queue-container');
  tabObj.chatQueueBar = chatViewEl.querySelector('.chat-queue-bar');
  tabObj.chatQueueCountText = chatViewEl.querySelector('.chat-queue-count-text');
  tabObj.chatQueueChevron = chatViewEl.querySelector('.chat-queue-chevron');
  tabObj.chatQueueList = chatViewEl.querySelector('.chat-queue-list');
  tabObj.chatQueueClearBtn = chatViewEl.querySelector('.btn-chat-queue-clear');
  tabObj.chatQueueResumeBtn = chatViewEl.querySelector('.btn-chat-queue-resume');

  const queueSummary = chatViewEl.querySelector('.chat-queue-summary');
  if (queueSummary) {
    queueSummary.addEventListener('click', () => {
      tabObj.isQueueExpanded = !tabObj.isQueueExpanded;
      renderChatQueue(tabObj);
    });
  }

  if (tabObj.chatQueueClearBtn) {
    tabObj.chatQueueClearBtn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
        await fetch(`${baseUrl}/v1/sessions/prompt/queue?session_id=${encodeURIComponent(tabObj.session.id)}`, {
          method: 'DELETE'
        });
      } catch (err) {
        console.error('Failed to clear queue on daemon:', err);
      }
      tabObj.promptQueue = [];
      tabObj.isQueuePaused = false;
      renderChatQueue(tabObj);
    });
  }

  if (tabObj.chatQueueResumeBtn) {
    tabObj.chatQueueResumeBtn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
        await fetch(`${baseUrl}/v1/sessions/prompt/queue/resume?session_id=${encodeURIComponent(tabObj.session.id)}`, {
          method: 'POST'
        });
      } catch (err) {
        console.error('Failed to resume queue on daemon:', err);
      }
      tabObj.isQueuePaused = false;
      renderChatQueue(tabObj);
    });
  }

  if (tabObj.chatCancelBtn) {
    tabObj.chatCancelBtn.addEventListener('click', () => cancelChatTurn(tabObj));
  }

  if (tabObj.chatSendBtn) {
    tabObj.chatSendBtn.addEventListener('click', () => sendChatPrompt(tabObj));
  }

  if (tabObj.chatScheduleBtn) {
    tabObj.chatScheduleBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      toggleSchedulePopover(tabObj);
    });
  }
  setupChatSchedulePopover(tabObj);

  if (tabObj.chatInputEl) {
    tabObj.chatInputEl.addEventListener('dragover', (e) => {
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
    });

    tabObj.chatInputEl.addEventListener('drop', async (e) => {
      e.preventDefault();
      e.stopPropagation();
      chatDragCounter = 0;
      chatDropOverlay.classList.remove('active');
      if (tabObj.chatComposerBox) tabObj.chatComposerBox.classList.remove('drag-over');
      if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length > 0) {
        for (const file of e.dataTransfer.files) {
          await addPendingAttachment(tabObj, file);
        }
      }
    });

    tabObj.chatInputEl.addEventListener('paste', async (e) => {
      if (e._ackbarPasteHandled) return;
      if (!e.clipboardData) return;
      const files = extractPastedAttachmentFiles(e.clipboardData);
      if (files.length > 0) {
        e._ackbarPasteHandled = true;
        tabObj._lastPasteHandledAt = Date.now();
        e.preventDefault();
        e.stopPropagation();
        for (const file of files) {
          await addPendingAttachment(tabObj, file);
        }
        return;
      }
      const pastedText = e.clipboardData.getData('text/plain');
      if (pastedText) {
        e._ackbarPasteHandled = true;
        tabObj._lastPasteHandledAt = Date.now();
        e.preventDefault();
        e.stopPropagation();
        insertTextIntoPromptInput(tabObj.chatInputEl, pastedText);
      }
    });

    tabObj.chatInputEl.addEventListener('beforeinput', (e) => {
      if (tabObj.chatInputEl._ackbarNativeUndoActive === false) {
        if (!e || !e.inputType || !e.inputType.startsWith('history')) {
          pushPromptUndoSnapshot(tabObj.chatInputEl);
        }
      }
    });

    tabObj.chatInputEl.addEventListener('input', () => {
      tabObj._lastInputAt = Date.now();
      resizePromptInput(tabObj.chatInputEl);
      saveChatDraft(tabObj.id || (tabObj.session && tabObj.session.id), tabObj.chatInputEl.value, tabObj.pendingAttachments);
      updateShellModeHint(tabObj);
    });

    tabObj.chatInputEl.addEventListener('keydown', (e) => {
      if (handlePromptInputUndoKeydown(tabObj.chatInputEl, e)) {
        return;
      }
      if (tabObj.chatInputEl._ackbarNativeUndoActive === false && !e.metaKey && !e.ctrlKey && !e.altKey) {
        const k = e.key || '';
        if (k.length === 1 || k === 'Backspace' || k === 'Delete' || (k === 'Enter' && e.shiftKey)) {
          pushPromptUndoSnapshot(tabObj.chatInputEl);
        }
      }
      if (e.key === 'Enter' && !e.shiftKey) {
        if (tabObj.chatAutocompleteMenu && tabObj.chatAutocompleteMenu.style.display !== 'none' && tabObj.autocompleteItems && tabObj.autocompleteItems.length > 0) {
          return;
        }
        e.preventDefault();
        sendChatPrompt(tabObj);
      }
    });
  }

  if (tabObj.chatComposerBox) {
    tabObj.chatComposerBox.addEventListener('click', (e) => {
      if (e.target && e.target.closest && e.target.closest('button, input, a, .chat-pill')) return;
      if (tabObj.chatInputEl) {
        tabObj.chatInputEl.focus();
      }
    });
  }

  chatViewEl.addEventListener('click', (e) => {
    if (tabObj.viewMode !== 'chat' || !tabObj.chatInputEl) return;
    if (e.target && e.target.closest && e.target.closest('button, input, textarea, select, a, summary, details, .chat-pill, .chat-file-pill, .chat-context-menu')) {
      return;
    }
    const sel = window.getSelection ? window.getSelection() : null;
    if (sel && !sel.isCollapsed) return;
    tabObj.chatInputEl.focus();
  });

  if (tabObj.chatScrollBottomBtn) {
    tabObj.chatScrollBottomBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      scrollChatToBottom(tabObj, { force: true });
    });
  }

  // Auto-load older messages when user scrolls near top of chat
  if (tabObj.chatMessagesEl) {
    tabObj._chatUserScrolledUp = false;
    tabObj._programmaticScroll = false;
    tabObj._programmaticScrollTarget = null;
    tabObj._isRenderingTranscript = false;
    tabObj.chatMessagesEl.addEventListener('scroll', () => {
      if (tabObj._isRenderingTranscript) return;
      if (tabObj._programmaticScroll) {
        tabObj._programmaticScroll = false;
        const target = tabObj._programmaticScrollTarget;
        tabObj._programmaticScrollTarget = null;
        if (typeof target !== 'number' || Math.abs(tabObj.chatMessagesEl.scrollTop - target) <= 2) {
          return;
        }
      } else {
        tabObj._programmaticScrollTarget = null;
      }
      tabObj._chatUserScrolledUp = !isChatNearBottom(tabObj.chatMessagesEl, 80);
      updateChatScrollBottomButton(tabObj);
      if (tabObj.chatMessagesEl.scrollTop < 60) {
        loadOlderTranscriptMessages(tabObj);
      }
    }, { passive: true });
  }

  if (tabObj.chatPillModel) tabObj.chatPillModel.addEventListener('click', () => toggleChatConfigPopover(tabObj));
  if (tabObj.chatPillEffort) tabObj.chatPillEffort.addEventListener('click', () => toggleChatConfigPopover(tabObj));
  if (tabObj.chatPillUsage) tabObj.chatPillUsage.addEventListener('click', () => toggleChatConfigPopover(tabObj));
  if (tabObj.chatPillConfig) tabObj.chatPillConfig.addEventListener('click', () => toggleChatConfigPopover(tabObj));
  if (tabObj.chatPillMode) tabObj.chatPillMode.addEventListener('click', () => togglePlanMode(tabObj));

  setupChatAutocomplete(tabObj);
  setupChatConfigPopover(tabObj);
  updateStatusPills(tabObj);

  const draftId = tabObj.id || (session && session.id);
  const draft = getChatDraft(draftId);
  if (draft) {
    if (draft.text && tabObj.chatInputEl) {
      tabObj.chatInputEl.value = draft.text;
      tabObj.chatInputEl.style.height = 'auto';
      tabObj.chatInputEl.style.height = Math.min(tabObj.chatInputEl.scrollHeight, 180) + 'px';
    }
    if (Array.isArray(draft.attachments) && draft.attachments.length > 0) {
      tabObj.pendingAttachments = [...draft.attachments];
      renderPendingAttachments(tabObj);
    }
  }

  loadChatTranscript(tabObj);
  loadChatQueue(tabObj);
  if (tabObj.session && isSessionWorking(tabObj.session) && !isSessionBlocked(tabObj.session)) {
    setChatSending(tabObj, true);
  }
  if (tabObj.session && tabObj.session.engine_type === 'headless') {
    fetchSessionAgentModels(tabObj);
  }
  if (tabObj.session && tabObj.session.engine_type === 'headless' && tabObj.viewMode === 'chat') {
    connectChatStream(tabObj);
  }
}

// Load prompt queue from daemon
async function loadChatQueue(tabObj) {
  if (!tabObj || !tabObj.session) return;
  const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
    const res = await fetch(`${baseUrl}/v1/sessions/prompt/queue?session_id=${encodeURIComponent(tabObj.session.id)}`);
    if (res.ok) {
      const data = await res.json();
      if (Array.isArray(data.items)) {
        tabObj.promptQueue = data.items;
      }
      tabObj.isQueuePaused = !!data.paused;
      renderChatQueue(tabObj);
    }
  } catch (e) {
    console.warn('Failed to load prompt queue from daemon:', e);
  }
}

const CHAT_PAGE_SIZE = 25;

// Render or update load more banner at top of chat container

function renderLoadMoreBanner(tabObj) {
  if (!tabObj || !tabObj.chatMessagesEl) return;
  const container = tabObj.chatMessagesEl;
  let banner = container.querySelector('.chat-load-more-container');
  const remaining = tabObj.loadedTranscriptStartIndex || 0;

  if (remaining <= 0) {
    if (banner) banner.remove();
    return;
  }

  if (!banner) {
    banner = document.createElement('div');
    banner.className = 'chat-load-more-container';
    banner.innerHTML = `
      <button type="button" class="btn-chat-load-more">
        <span class="load-more-icon">↑</span>
        <span class="load-more-text">Load older messages (${remaining} remaining)</span>
      </button>
    `;
    const btn = banner.querySelector('.btn-chat-load-more');
    if (btn) {
      btn.disabled = Boolean(tabObj.isLoadingOlderTranscript);
      if (tabObj.isLoadingOlderTranscript) {
        const textEl = btn.querySelector('.load-more-text');
        if (textEl) textEl.textContent = 'Loading older messages...';
      }
      btn.addEventListener('click', (e) => {
        e.preventDefault();
        loadOlderTranscriptMessages(tabObj);
      });
    }
    container.insertBefore(banner, container.firstChild);
  } else {
    const btn = banner.querySelector('.btn-chat-load-more');
    if (btn) {
      btn.disabled = Boolean(tabObj.isLoadingOlderTranscript);
    }
    const textEl = banner.querySelector('.load-more-text');
    if (textEl) {
      textEl.textContent = tabObj.isLoadingOlderTranscript
        ? 'Loading older messages...'
        : `Load older messages (${remaining} remaining)`;
    }
  }
}

async function fetchOlderTranscriptPage(tabObj, beforeIdx, limit = CHAT_PAGE_SIZE) {
  if (!tabObj || !tabObj.chatMessagesEl || !tabObj.session) return;
  if (typeof beforeIdx !== 'number' || beforeIdx <= 0) return;

  const sessionId = tabObj.session.id;
  const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);
  const container = tabObj.chatMessagesEl;

  const olderReqId = (tabObj._olderTranscriptReqId || 0) + 1;
  tabObj._olderTranscriptReqId = olderReqId;
  tabObj.isLoadingOlderTranscript = true;
  const isCurrentOlderReq = () => (
    tabObj._olderTranscriptReqId === olderReqId &&
    tabObj.session &&
    tabObj.session.id === sessionId &&
    tabObj.chatMessagesEl === container &&
    tabObj.loadedTranscriptStartIndex === beforeIdx
  );

  const btn = typeof container.querySelector === 'function' ? container.querySelector('.btn-chat-load-more') : null;
  if (btn) {
    btn.disabled = true;
    const textEl = typeof btn.querySelector === 'function' ? btn.querySelector('.load-more-text') : null;
    if (textEl) {
      textEl.textContent = 'Loading older messages...';
    }
  }

  let bannerSynced = false;
  try {
    const res = await fetch(`${baseUrl}/v1/sessions/transcript?id=${encodeURIComponent(sessionId)}&format=ndjson&before=${beforeIdx}&limit=${limit}&include_subagents=false`);
    if (!res.ok) return;
    if (!isCurrentOlderReq() || !Array.isArray(tabObj.allTranscriptMessages)) return;

    const contentType = (res.headers && typeof res.headers.get === 'function')
      ? (res.headers.get('content-type') || '')
      : '';
    const isNDJSON = contentType.includes('application/x-ndjson') || contentType.includes('ndjson');

    const fetchedByIndex = new Map();
    let metaWindowStart = null;
    let metaTotal = null;
    let parsedAsNDJSON = false;

    const handleParsedLine = (line) => {
      if (!line) return;
      let item;
      try {
        item = JSON.parse(line);
      } catch (_) {
        return;
      }
      if (!item) return;
      if (item.type === 'meta') {
        if (typeof item.window_start === 'number') metaWindowStart = item.window_start;
        if (typeof item.total === 'number') metaTotal = item.total;
      } else if (item.type === 'msg' && typeof item.index === 'number' && item.message) {
        fetchedByIndex.set(item.index, { ...item.message, index: item.index });
      }
    };

    if (isNDJSON && res.body && typeof res.body.getReader === 'function') {
      parsedAsNDJSON = true;
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = '';
      while (true) {
        const { done, value } = await reader.read();
        if (!isCurrentOlderReq()) {
          try { reader.cancel(); } catch (_) {}
          return;
        }
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const lines = buffer.split('\n');
        buffer = lines.pop();
        for (const line of lines) {
          handleParsedLine(line.trim());
        }
      }
      buffer += decoder.decode();
      if (buffer.trim()) {
        handleParsedLine(buffer.trim());
      }
    } else if (isNDJSON && typeof res.text === 'function') {
      parsedAsNDJSON = true;
      const text = await res.text();
      if (!isCurrentOlderReq()) return;
      for (const line of text.split('\n')) {
        handleParsedLine(line.trim());
      }
    } else if (typeof res.json === 'function') {
      const data = await res.json();
      if (!isCurrentOlderReq()) return;
      if (data && Array.isArray(data.messages)) {
        const coalesced = coalesceTranscriptMessages(data.messages);
        if (typeof data.window_start === 'number') {
          metaWindowStart = data.window_start;
          for (let i = 0; i < coalesced.length; i++) {
            const idx = data.window_start + i;
            if (idx >= 0 && idx < beforeIdx) {
              fetchedByIndex.set(idx, { ...coalesced[i], index: idx });
            }
          }
        } else if (coalesced.length >= beforeIdx) {
          metaWindowStart = Math.max(0, beforeIdx - limit);
          for (let i = metaWindowStart; i < beforeIdx; i++) {
            fetchedByIndex.set(i, { ...coalesced[i], index: i });
          }
        } else {
          const baseIdx = Math.max(0, beforeIdx - coalesced.length);
          metaWindowStart = baseIdx;
          for (let i = 0; i < coalesced.length; i++) {
            const idx = baseIdx + i;
            if (idx >= 0 && idx < beforeIdx) {
              fetchedByIndex.set(idx, { ...coalesced[i], index: idx });
            }
          }
        }
      }
    }

    if (!isCurrentOlderReq()) {
      return;
    }

    // Require window_start on NDJSON responses so un-upgraded daemons streaming full tail never overwrite older slots.
    if (parsedAsNDJSON && typeof metaWindowStart !== 'number') {
      return;
    }

    const windowFloor = typeof metaWindowStart === 'number' && metaWindowStart >= 0 ? metaWindowStart : 0;
    let minIdx = beforeIdx;
    for (const [idx, msg] of fetchedByIndex.entries()) {
      if (idx >= windowFloor && idx < beforeIdx) {
        if (idx >= tabObj.allTranscriptMessages.length) {
          tabObj.allTranscriptMessages.length = Math.max(metaTotal || 0, idx + 1);
        }
        tabObj.allTranscriptMessages[idx] = msg;
        if (idx < minIdx) minIdx = idx;
      }
    }

    let actualStart = beforeIdx;
    if (typeof metaWindowStart === 'number' && metaWindowStart >= 0) {
      actualStart = Math.min(beforeIdx, metaWindowStart);
    } else if (fetchedByIndex.size > 0) {
      actualStart = minIdx;
    }

    if (actualStart < beforeIdx) {
      const prevRendering = tabObj._isRenderingTranscript;
      tabObj._isRenderingTranscript = true;
      try {
        const prevScrollHeight = container.scrollHeight;
        const prevScrollTop = container.scrollTop;
        const bannerEl = container.querySelector('.chat-load-more-container');
        const insertReference = bannerEl ? (bannerEl.nextSibling || bannerEl.nextElementSibling) : (container.firstChild || container.firstElementChild);

        const fragment = document.createDocumentFragment();
        for (let idx = actualStart; idx < beforeIdx; idx++) {
          const msg = tabObj.allTranscriptMessages[idx];
          if (msg) {
            const msgEl = createChatMessageElement(tabObj, msg);
            if (msgEl) fragment.appendChild(msgEl);
          }
        }
        if (insertReference) {
          container.insertBefore(fragment, insertReference);
        } else {
          container.appendChild(fragment);
        }

        tabObj.loadedTranscriptStartIndex = actualStart;
        tabObj.isLoadingOlderTranscript = false;
        renderLoadMoreBanner(tabObj);
        bannerSynced = true;
        const heightDelta = container.scrollHeight - prevScrollHeight;
        setProgrammaticScrollTop(tabObj, prevScrollTop + heightDelta);
      } finally {
        tabObj._isRenderingTranscript = prevRendering;
      }
    }
  } catch (e) {
    console.warn('Failed to fetch older transcript page:', e);
  } finally {
    if (tabObj._olderTranscriptReqId === olderReqId) {
      tabObj.isLoadingOlderTranscript = false;
      if (!bannerSynced && tabObj.session && tabObj.session.id === sessionId && tabObj.chatMessagesEl === container) {
        renderLoadMoreBanner(tabObj);
      }
    }
  }
}

// Load older messages chunk from in-memory transcript cache or daemon page and prepend upward
function loadOlderTranscriptMessages(tabObj) {
  if (!tabObj || !tabObj.chatMessagesEl) return;
  if (!tabObj.allTranscriptMessages || tabObj.loadedTranscriptStartIndex <= 0) return;
  if (tabObj.isLoadingOlderTranscript) return;

  const beforeIdx = tabObj.loadedTranscriptStartIndex;
  const nextStartIndex = Math.max(0, beforeIdx - CHAT_PAGE_SIZE);

  let allPopulated = true;
  for (let i = nextStartIndex; i < beforeIdx; i++) {
    if (!tabObj.allTranscriptMessages[i]) {
      allPopulated = false;
      break;
    }
  }

  if (!allPopulated) {
    return fetchOlderTranscriptPage(tabObj, beforeIdx, CHAT_PAGE_SIZE);
  }

  tabObj.isLoadingOlderTranscript = true;

  const container = tabObj.chatMessagesEl;
  const prevScrollHeight = container.scrollHeight;
  const prevScrollTop = container.scrollTop;

  const olderBatch = tabObj.allTranscriptMessages.slice(nextStartIndex, beforeIdx);
  tabObj.loadedTranscriptStartIndex = nextStartIndex;

  const bannerEl = container.querySelector('.chat-load-more-container');
  const insertReference = bannerEl ? (bannerEl.nextSibling || bannerEl.nextElementSibling) : (container.firstChild || container.firstElementChild);

  const fragment = document.createDocumentFragment();
  for (const msg of olderBatch) {
    const msgEl = createChatMessageElement(tabObj, msg);
    if (msgEl) {
      fragment.appendChild(msgEl);
    }
  }

  if (insertReference) {
    container.insertBefore(fragment, insertReference);
  } else {
    container.appendChild(fragment);
  }

  tabObj.isLoadingOlderTranscript = false;
  renderLoadMoreBanner(tabObj);

  // Compensate scroll position so visual content remains locked in place without jumping
  const heightDelta = container.scrollHeight - prevScrollHeight;
  setProgrammaticScrollTop(tabObj, prevScrollTop + heightDelta);
}

function normalizePromptText(text) {
  return (text || '').replace(/\r\n/g, '\n').trim();
}

function normalizeComparisonText(text) {
  if (!text || typeof text !== 'string') return '';
  return text
    .replace(/!\[Attachment\]\([^)]+\)/g, '')
    .replace(/\[Attached file:\s*"[^"]+"\](?:\s*Please inspect the attached file\.)?/g, '')
    .replace(/\s+/g, ' ')
    .trim();
}

function promptsMatchForTurn(a, b) {
  const normA = normalizeComparisonText(a);
  const normB = normalizeComparisonText(b);
  if (!normA || !normB) return false;
  if (normA === normB) return true;
  const shorter = normA.length <= normB.length ? normA : normB;
  const longer = normA.length <= normB.length ? normB : normA;
  return longer.startsWith(shorter) && (shorter.startsWith('/') || shorter.length >= 64);
}

function assistantTextsOverlap(a, b) {
  const normA = normalizeComparisonText(a);
  const normB = normalizeComparisonText(b);
  if (!normA || !normB) return false;
  return normA === normB || normA.includes(normB) || normB.includes(normA);
}

// Directional check: true only when disk transcript covers the streamed turn
// (prevents a short pre-flush disk prefix from overwriting final text/images).
function diskCoversStreamedAssistantText(diskText, streamedText) {
  const normStreamed = normalizeComparisonText(streamedText);
  if (!normStreamed) return true;
  const normDisk = normalizeComparisonText(diskText);
  if (!normDisk) return false;
  if (normDisk === normStreamed || normDisk.includes(normStreamed)) return true;
  if (normDisk.length >= Math.floor(normStreamed.length * 0.92)) {
    const tailLen = Math.min(40, normStreamed.length);
    const tail = normStreamed.slice(-tailLen);
    if (tail && normDisk.includes(tail)) return true;
  }
  return false;
}

function domMessageMatchesTranscript(el, msg) {
  if (!el || !msg) return false;
  if (msg.role === 'user') {
    if (!el.classList.contains('user-msg')) return false;
    if (el.dataset.turnId && msg.turn_id && el.dataset.turnId === msg.turn_id) {
      return true;
    }
    const domText = normalizeComparisonText(
      el.dataset.rawPrompt ||
      (el.querySelector('.chat-msg-body') && el.querySelector('.chat-msg-body').textContent) ||
      ''
    );
    const msgText = normalizeComparisonText(msg.content || msg.rawPrompt || '');
    return Boolean(domText && msgText && (domText === msgText || domText.startsWith(msgText) || msgText.startsWith(domText)));
  }
  if (msg.role === 'assistant') {
    if (!el.classList.contains('assistant-msg')) return false;
    if (Boolean(msg.in_flight) !== el.classList.contains('in-flight')) return false;
    const domText = normalizeComparisonText(
      el.dataset.rawContent ||
      (el.querySelector('.chat-msg-body') && el.querySelector('.chat-msg-body').textContent) ||
      ''
    );
    const msgText = normalizeComparisonText(msg.content || '');
    if (domText !== msgText) return false;
    const hasMsgAttachment = /!\[Attachment\]\([^)]+\)/.test(msg.content || '');
    const hasDomAttachment = /!\[Attachment\]\([^)]+\)/.test(el.dataset.rawContent || '');
    if (hasMsgAttachment !== hasDomAttachment) return false;
    const msgToolCount = Array.isArray(msg.tool_calls) ? msg.tool_calls.length : 0;
    const domToolCount = el.querySelectorAll('.chat-tool-call-item').length;
    if (msgToolCount !== domToolCount) return false;
    const msgChecklist = normalizeChecklistItems(msg.checklist);
    const domCard = el.querySelector('.chat-todo-card');
    const domSig = domCard ? (domCard.dataset.checklistSig || '') : '';
    const msgSig = msgChecklist.length > 0 ? JSON.stringify(msgChecklist) : '';
    if (domSig !== msgSig) return false;
    return true;
  }
  return el.classList.contains('system-msg');
}

// Coalesce consecutive assistant transcript messages into single turns and deduplicate consecutive identical user turns
function coalesceTranscriptMessages(messages) {
  if (!Array.isArray(messages)) return [];
  const coalesced = [];
  for (const msg of messages) {
    const last = coalesced[coalesced.length - 1];
    if (last && last.role === 'assistant' && msg.role === 'assistant') {
      if (msg.content) {
        if (last.content) {
          const lastComp = normalizeComparisonText(last.content);
          const msgComp = normalizeComparisonText(msg.content);
          if (msgComp && !lastComp.includes(msgComp)) {
            if (lastComp && msgComp.includes(lastComp)) {
              last.content = msg.content;
            } else {
              last.content += '\n\n' + msg.content;
            }
          }
        } else {
          last.content = msg.content;
        }
      }
      if (msg.thinking && !last.thinking) {
        last.thinking = msg.thinking;
      }
      if (Array.isArray(msg.tool_calls) && msg.tool_calls.length > 0) {
        last.tool_calls = (last.tool_calls || []).concat(msg.tool_calls);
      }
      if (msg.checklist_cleared) {
        last.checklist = [];
        last.checklist_cleared = true;
      } else if (Array.isArray(msg.checklist) && msg.checklist.length > 0) {
        last.checklist = msg.checklist.map(item => ({ ...item }));
        last.checklist_cleared = false;
      }
      if (msg.timestamp) {
        last.timestamp = msg.timestamp;
      }
      if (msg.turn_id && !last.turn_id) {
        last.turn_id = msg.turn_id;
      }
      if (msg.in_flight) {
        last.in_flight = true;
      }
    } else if (last && last.role === 'user' && msg.role === 'user') {
      const sameTurnId = Boolean(last.turn_id && msg.turn_id && last.turn_id === msg.turn_id);
      const lastText = normalizeComparisonText(last.content || last.rawPrompt || '');
      const currText = normalizeComparisonText(msg.content || msg.rawPrompt || '');
      if (sameTurnId || (lastText && currText && lastText === currText)) {
        if (Array.isArray(msg.attachments) && msg.attachments.length > 0) {
          last.attachments = [...(last.attachments || []), ...msg.attachments];
        }
        if (msg.turn_id && !last.turn_id) {
          last.turn_id = msg.turn_id;
        }
        if (msg.in_flight) {
          last.in_flight = true;
        }
        continue;
      }
      coalesced.push({
        ...msg,
        tool_calls: Array.isArray(msg.tool_calls) ? [...msg.tool_calls] : [],
        ...(Array.isArray(msg.checklist) ? { checklist: msg.checklist.map(item => ({ ...item })) } : {}),
        ...(msg.checklist_cleared ? { checklist_cleared: true } : {})
      });
    } else {
      coalesced.push({
        ...msg,
        tool_calls: Array.isArray(msg.tool_calls) ? [...msg.tool_calls] : [],
        ...(Array.isArray(msg.checklist) ? { checklist: msg.checklist.map(item => ({ ...item })) } : {}),
        ...(msg.checklist_cleared ? { checklist_cleared: true } : {})
      });
    }
  }
  coalesced.forEach((m, idx) => {
    m.index = idx;
  });
  return coalesced;
}

function hasInterveningTurnBoundary(prev, el) {
  let cur = prev ? prev.nextElementSibling : null;
  while (cur && cur !== el) {
    if (
      cur.classList &&
      (cur.classList.contains('user-msg') || cur.classList.contains('chat-interactive-card'))
    ) {
      return true;
    }
    cur = cur.nextElementSibling;
  }
  return false;
}

function deduplicateTurnDomBubbles(container) {
  if (!container) return;
  for (const selector of ['.chat-msg.user-msg', '.chat-msg.assistant-msg']) {
    const seen = new Map();
    const els = container.querySelectorAll(selector);
    for (const el of els) {
      const turnId = el.dataset && el.dataset.turnId;
      if (!turnId) continue;
      const prev = seen.get(turnId);
      if (!prev) {
        seen.set(turnId, el);
        continue;
      }
      // Mid-turn Q&A splits a single turn into distinct pre/post assistant segments
      // separated by a user answer bubble or interactive card; keep both segments.
      if (selector.includes('assistant-msg') && hasInterveningTurnBoundary(prev, el)) {
        seen.set(turnId, el);
        continue;
      }
      if (selector.includes('assistant-msg') && el.classList.contains('in-flight') && !prev.classList.contains('in-flight')) {
        prev.remove();
        seen.set(turnId, el);
      } else if (selector.includes('user-msg') && el.querySelector('.chat-msg-attachments') && !prev.querySelector('.chat-msg-attachments')) {
        prev.remove();
        seen.set(turnId, el);
      } else {
        el.remove();
      }
    }
  }
}

function isPromptInTranscriptTail(coalesced, promptNorm, promptTimestamp, tabObj) {
  if (!Array.isArray(coalesced) || coalesced.length === 0 || !promptNorm) {
    return false;
  }

  const targetTurnId = tabObj && tabObj.inFlightPrompt && tabObj.inFlightPrompt.turnId;
  if (targetTurnId) {
    for (let i = coalesced.length - 1; i >= 0; i--) {
      if (coalesced[i] && coalesced[i].role === 'user' && coalesced[i].turn_id === targetTurnId) {
        return true;
      }
    }
  }

  let userIdx = -1;
  for (let i = coalesced.length - 1; i >= 0; i--) {
    if (coalesced[i] && coalesced[i].role === 'user') {
      userIdx = i;
      break;
    }
  }
  if (userIdx < 0) return false;

  const userMsg = coalesced[userIdx];
  if (!promptsMatchForTurn(userMsg.content || userMsg.rawPrompt || '', promptNorm)) {
    return false;
  }

  if (userIdx === coalesced.length - 1) {
    return true;
  }

  const parseTime = (ts) => {
    if (!ts) return NaN;
    const t = (typeof ts === 'number') ? ts : new Date(ts).getTime();
    return isNaN(t) ? NaN : t;
  };
  const last = coalesced[coalesced.length - 1];
  const lastTime = parseTime(last && last.timestamp);
  const userTime = parseTime(userMsg.timestamp);
  const msgTime = (!isNaN(lastTime) && !isNaN(userTime))
    ? Math.max(lastTime, userTime)
    : (!isNaN(lastTime) ? lastTime : userTime);

  if (promptTimestamp && !isNaN(msgTime)) {
    return msgTime >= (promptTimestamp - 5000);
  }
  if (tabObj) {
    return !tabObj.sending && !isSessionWorking(tabObj.session);
  }
  return true;
}

const CHAT_SYNC_INDICATOR_DELAY_MS = 250;

function parseSessionUpdatedAtMs(value) {
  if (typeof value === 'number') {
    return Number.isFinite(value) ? value : 0;
  }
  if (typeof value === 'string' && value.trim()) {
    const parsed = Date.parse(value);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  return 0;
}

function getSessionProgressMs(sess) {
  if (!sess) return 0;
  return Math.max(
    parseSessionUpdatedAtMs(sess.last_event_at),
    parseSessionUpdatedAtMs(sess.updated_at)
  );
}

function hasRenderedTranscriptContent(container) {
  if (!container) return false;
  if (typeof container.querySelector === 'function') {
    if (container.querySelector('.chat-msg, .chat-interactive-card, .chat-instream-activity, .chat-in-stream-activity')) {
      return true;
    }
  }
  if (container.children && container.children.length > 0) {
    for (const child of container.children) {
      if (
        !child ||
        !child.classList ||
        (!child.classList.contains('chat-history-loading') &&
          !child.classList.contains('chat-history-syncing') &&
          !child.classList.contains('chat-history-sync-error'))
      ) {
        return true;
      }
    }
  }
  return false;
}

function showTranscriptLoadingState(container) {
  if (!container) return;
  if (container.classList && typeof container.classList.add === 'function') {
    container.classList.add('is-loading');
  }
  const existing = typeof container.querySelector === 'function'
    ? container.querySelector('.chat-history-loading')
    : null;
  if (existing) return;
  if (typeof document === 'undefined' || typeof document.createElement !== 'function') return;
  const loader = document.createElement('div');
  loader.className = 'chat-history-loading';
  if (typeof loader.setAttribute === 'function') {
    loader.setAttribute('role', 'status');
    loader.setAttribute('aria-live', 'polite');
  }
  loader.innerHTML = '<span class="chat-history-loading-spinner" aria-hidden="true"></span><span class="chat-history-loading-label">Loading session history...</span>';
  container.appendChild(loader);
}

function clearTranscriptLoadingState(container) {
  if (!container) return;
  if (container.classList && typeof container.classList.remove === 'function') {
    container.classList.remove('is-loading');
  }
  if (typeof container.querySelectorAll === 'function') {
    const loaders = container.querySelectorAll('.chat-history-loading');
    for (const loader of loaders) {
      if (loader && typeof loader.remove === 'function') {
        loader.remove();
      } else if (loader && typeof container.removeChild === 'function') {
        container.removeChild(loader);
      }
    }
  } else if (Array.isArray(container.children)) {
    for (let i = container.children.length - 1; i >= 0; i--) {
      const child = container.children[i];
      if (child && child.classList && child.classList.contains('chat-history-loading')) {
        if (typeof child.remove === 'function') child.remove();
        else if (typeof container.removeChild === 'function') container.removeChild(child);
      }
    }
  }
}

function showTranscriptSyncingState(container) {
  if (!container) return;
  const existing = typeof container.querySelector === 'function'
    ? container.querySelector('.chat-history-syncing')
    : null;
  if (existing) return;
  if (typeof document === 'undefined' || typeof document.createElement !== 'function') return;
  const pill = document.createElement('div');
  pill.className = 'chat-history-syncing';
  if (typeof pill.setAttribute === 'function') {
    pill.setAttribute('role', 'status');
    pill.setAttribute('aria-live', 'polite');
  }
  pill.innerHTML = '<span class="chat-history-syncing-spinner" aria-hidden="true"></span><span class="chat-history-syncing-label">Syncing transcript...</span>';
  container.appendChild(pill);
}

function clearTranscriptSyncingState(container) {
  if (!container) return;
  if (typeof container.querySelectorAll === 'function') {
    const pills = container.querySelectorAll('.chat-history-syncing');
    for (const pill of pills) {
      if (pill && typeof pill.remove === 'function') {
        pill.remove();
      } else if (pill && typeof container.removeChild === 'function') {
        container.removeChild(pill);
      }
    }
  } else if (Array.isArray(container.children)) {
    for (let i = container.children.length - 1; i >= 0; i--) {
      const child = container.children[i];
      if (child && child.classList && child.classList.contains('chat-history-syncing')) {
        if (typeof child.remove === 'function') child.remove();
        else if (typeof container.removeChild === 'function') container.removeChild(child);
      }
    }
  }
}

function clearTranscriptSyncError(container) {
  if (!container) return;
  if (typeof container.querySelectorAll === 'function') {
    const errs = container.querySelectorAll('.chat-history-sync-error');
    for (const err of errs) {
      if (err && typeof err.remove === 'function') {
        err.remove();
      } else if (err && typeof container.removeChild === 'function') {
        container.removeChild(err);
      }
    }
  } else if (Array.isArray(container.children)) {
    for (let i = container.children.length - 1; i >= 0; i--) {
      const child = container.children[i];
      if (child && child.classList && child.classList.contains('chat-history-sync-error')) {
        if (typeof child.remove === 'function') child.remove();
        else if (typeof container.removeChild === 'function') container.removeChild(child);
      }
    }
  }
}

function showTranscriptSyncError(tabObj, container) {
  if (!container) return;
  clearTranscriptSyncingState(container);
  clearTranscriptSyncError(container);
  if (typeof document === 'undefined' || typeof document.createElement !== 'function') return;
  const notice = document.createElement('div');
  notice.className = 'chat-history-sync-error';
  if (typeof notice.setAttribute === 'function') {
    notice.setAttribute('role', 'alert');
  }
  const label = document.createElement('span');
  label.className = 'chat-history-sync-error-label';
  label.textContent = 'Sync failed';
  const retryBtn = document.createElement('button');
  retryBtn.type = 'button';
  retryBtn.className = 'chat-history-sync-retry-btn';
  retryBtn.textContent = 'Retry';
  if (typeof retryBtn.addEventListener === 'function') {
    retryBtn.addEventListener('click', () => {
      loadChatTranscript(tabObj);
    });
  }
  notice.appendChild(label);
  notice.appendChild(retryBtn);
  container.appendChild(notice);
}

function hasSWRPreRenderNodes(container) {
  if (!container) return false;
  if (typeof container.querySelectorAll === 'function') {
    const candidates = container.querySelectorAll('.chat-msg, [data-swr-prerender="true"]');
    for (const node of candidates) {
      if (!node) continue;
      if ((node.dataset && node.dataset.swrPrerender === 'true') ||
          (typeof node.getAttribute === 'function' && node.getAttribute('data-swr-prerender') === 'true')) {
        return true;
      }
    }
  } else if (Array.isArray(container.children)) {
    for (const node of container.children) {
      if (node && node.dataset && node.dataset.swrPrerender === 'true') {
        return true;
      }
    }
  }
  return false;
}

function clearStaleSWRDomNodes(container) {
  if (!container) return;
  if (typeof container.querySelectorAll === 'function') {
    const candidates = container.querySelectorAll('.chat-msg, .chat-load-more-container, [data-swr-prerender="true"]');
    for (const node of candidates) {
      if (!node) continue;
      const isBanner = node.classList && node.classList.contains('chat-load-more-container');
      const isSwrMsg = (node.dataset && node.dataset.swrPrerender === 'true') ||
        (typeof node.getAttribute === 'function' && node.getAttribute('data-swr-prerender') === 'true');
      if (!isBanner && !isSwrMsg) continue;
      if (typeof node.remove === 'function') {
        node.remove();
      } else if (typeof container.removeChild === 'function') {
        container.removeChild(node);
      }
    }
  } else if (Array.isArray(container.children)) {
    for (let i = container.children.length - 1; i >= 0; i--) {
      const node = container.children[i];
      if (!node) continue;
      const isBanner = node.classList && node.classList.contains('chat-load-more-container');
      const isSwrMsg = node.dataset && node.dataset.swrPrerender === 'true';
      if (isBanner || isSwrMsg) {
        if (typeof node.remove === 'function') node.remove();
        else if (typeof container.removeChild === 'function') container.removeChild(node);
      }
    }
  }
}

function clearSWRPreRenderMarkers(domMsgs) {
  if (!domMsgs) return;
  for (const el of domMsgs) {
    if (el && el.dataset && el.dataset.swrPrerender !== undefined) {
      delete el.dataset.swrPrerender;
    }
  }
}

// Load past conversation messages from daemon transcript (latest first, paginated upward)
async function loadChatTranscript(tabObj) {
  if (!tabObj || !tabObj.chatMessagesEl || !tabObj.session) return;
  if (tabObj._inFlightTranscriptPromise) {
    if (getSessionProgressMs(tabObj.session) > (tabObj._inFlightTranscriptProgressMs || 0)) {
      tabObj._pendingTranscriptReload = true;
      return tabObj._inFlightTranscriptPromise;
    }
    if ((Date.now() - (tabObj._lastTranscriptLoadAt || 0)) < 50) {
      return tabObj._inFlightTranscriptPromise;
    }
    tabObj._pendingTranscriptReload = true;
    return tabObj._inFlightTranscriptPromise;
  }

  const inFlightPromise = (async () => {
    const sessionId = tabObj.session.id;
    const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);
    const reqId = (tabObj._transcriptReqId || 0) + 1;
    tabObj._transcriptReqId = reqId;
    tabObj._lastTranscriptLoadAt = Date.now();
    const initialSessionProgressMs = getSessionProgressMs(tabObj.session);
    tabObj._inFlightTranscriptProgressMs = initialSessionProgressMs;

    const container = tabObj.chatMessagesEl;
    clearTranscriptSyncError(container);
    if (tabObj._syncIndicatorTimer) {
      clearTimeout(tabObj._syncIndicatorTimer);
      tabObj._syncIndicatorTimer = null;
    }
    const hadRenderedContent = hasRenderedTranscriptContent(container);
    const isInitialLoad = !hadRenderedContent;
    let hadSWRPreRender = false;

    if (isInitialLoad) {
      const cachedTail = getCachedTranscriptTail(sessionId);
      if (cachedTail && Array.isArray(cachedTail.messages) && cachedTail.messages.length > 0) {
        const cachedTotal = Math.max(
          typeof cachedTail.total === 'number' ? cachedTail.total : 0,
          (typeof cachedTail.startIndex === 'number' ? cachedTail.startIndex : 0) + cachedTail.messages.length
        );
        const cachedStart = Math.max(
          0,
          Math.min(cachedTotal - cachedTail.messages.length, typeof cachedTail.startIndex === 'number' ? cachedTail.startIndex : 0)
        );
        tabObj.allTranscriptMessages = new Array(cachedTotal);
        for (let i = 0; i < cachedTail.messages.length; i++) {
          const idx = cachedStart + i;
          tabObj.allTranscriptMessages[idx] = { ...cachedTail.messages[i], index: idx };
        }
        tabObj.loadedTranscriptStartIndex = cachedStart;
        tabObj._isRenderingTranscript = true;
  try {
          clearTranscriptLoadingState(container);
          container.innerHTML = '';
          if (cachedStart > 0) {
            renderLoadMoreBanner(tabObj);
          }
          for (let i = 0; i < cachedTail.messages.length; i++) {
            const msg = tabObj.allTranscriptMessages[cachedStart + i];
            if (msg) {
              const msgEl = appendChatMessage(tabObj, msg);
              if (msgEl && msgEl.dataset) {
                msgEl.dataset.swrPrerender = 'true';
              }
            }
          }
          scrollChatToBottom(tabObj, { force: true });
        } finally {
          tabObj._isRenderingTranscript = false;
        }
        hadSWRPreRender = true;
      } else {
        showTranscriptLoadingState(container);
      }
    }

    const distanceFromBottom = container.scrollHeight - container.scrollTop - container.clientHeight;
    const shouldStickToBottom = isInitialLoad || (!tabObj._chatUserScrolledUp && (distanceFromBottom < 120 || hasActiveTurnUI(tabObj)));
    const prevScrollTop = container.scrollTop;
    const allowForceInitialScroll = isInitialLoad && !hadSWRPreRender;
    tabObj._hasUnverifiedSWR = Boolean(hadSWRPreRender || tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container));

    if (hadRenderedContent || hadSWRPreRender) {
      const syncDelayMs = typeof tabObj._syncIndicatorDelayMs === 'number'
        ? tabObj._syncIndicatorDelayMs
        : CHAT_SYNC_INDICATOR_DELAY_MS;
      tabObj._syncIndicatorTimer = setTimeout(() => {
        tabObj._syncIndicatorTimer = null;
        if (tabObj._transcriptReqId === reqId) {
          showTranscriptSyncingState(container);
        }
      }, syncDelayMs);
    }

    try {
      const res = await fetch(`${baseUrl}/v1/sessions/transcript?id=${encodeURIComponent(sessionId)}&format=ndjson&tail=${CHAT_PAGE_SIZE}&include_subagents=false`);
      if (tabObj._transcriptReqId !== reqId) return;
      if (!res.ok) {
        if (res.status === 401 || res.status === 403) {
          clearAllCachedTranscriptTails();
          if (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container)) {
            clearStaleSWRDomNodes(container);
            tabObj.allTranscriptMessages = [];
            tabObj.loadedTranscriptStartIndex = 0;
            tabObj._hasUnverifiedSWR = false;
          }
        } else if (res.status === 404 || res.status === 410) {
          clearCachedTranscriptTail(sessionId);
          if (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container)) {
            clearStaleSWRDomNodes(container);
            tabObj.allTranscriptMessages = [];
            tabObj.loadedTranscriptStartIndex = 0;
            tabObj._hasUnverifiedSWR = false;
          }
          if (initialSessionProgressMs > 0) {
            tabObj._lastTranscriptSessionUpdatedAt = Math.max(
              parseSessionUpdatedAtMs(tabObj._lastTranscriptSessionUpdatedAt),
              initialSessionProgressMs
            );
          }
        } else if (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container)) {
          showTranscriptSyncError(tabObj, container);
        }
        return;
      }

      const contentType = (res.headers && typeof res.headers.get === 'function')
        ? (res.headers.get('content-type') || '')
        : '';
      const isNDJSON = contentType.includes('application/x-ndjson') || contentType.includes('ndjson');

      let applied = false;
      tabObj._isRenderingTranscript = true;
      if (isNDJSON && ((res.body && typeof res.body.getReader === 'function') || typeof res.text === 'function')) {
        applied = await processNDJSONTranscript(tabObj, res, reqId, container, shouldStickToBottom, prevScrollTop, allowForceInitialScroll);
      } else {
        const data = await res.json();
        if (tabObj._transcriptReqId !== reqId) return;
        applied = processJSONTranscript(tabObj, data, container, shouldStickToBottom, prevScrollTop, allowForceInitialScroll);
      }
      if (tabObj._transcriptReqId === reqId) {
        if (applied) {
          clearTranscriptSyncError(container);
          if (initialSessionProgressMs > 0) {
            tabObj._lastTranscriptSessionUpdatedAt = Math.max(
              parseSessionUpdatedAtMs(tabObj._lastTranscriptSessionUpdatedAt),
              initialSessionProgressMs
            );
          }
        } else if (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container)) {
          showTranscriptSyncError(tabObj, container);
        }
      }
    } catch (e) {
      console.warn('Failed to load chat transcript:', e);
      if (tabObj._transcriptReqId === reqId && (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container))) {
        showTranscriptSyncError(tabObj, container);
      }
    } finally {
      tabObj._isRenderingTranscript = false;
      if (tabObj._transcriptReqId === reqId) {
        if (tabObj._syncIndicatorTimer) {
          clearTimeout(tabObj._syncIndicatorTimer);
          tabObj._syncIndicatorTimer = null;
        }
        clearTranscriptLoadingState(container);
        clearTranscriptSyncingState(container);
      }
    }
  })();

  tabObj._inFlightTranscriptPromise = inFlightPromise;
  try {
    return await inFlightPromise;
  } finally {
    if (tabObj._inFlightTranscriptPromise === inFlightPromise) {
      tabObj._inFlightTranscriptPromise = null;
      tabObj._inFlightTranscriptProgressMs = 0;
    }
    if (tabObj._pendingTranscriptReload) {
      tabObj._pendingTranscriptReload = false;
      return await loadChatTranscript(tabObj);
    }
  }
}

function syncSessionStateEntry(session) {
  if (!session || !Array.isArray(state.sessions)) return;
  const match = state.sessions.find(s =>
    s.id === session.id || (session.native_id && s.native_id === session.native_id)
  );
  if (match) {
    match.state = session.state;
    match.blocked = session.blocked;
  }
}

function applyInFlightTurnMeta(tabObj, inFlightTurn) {
  if (!tabObj || !inFlightTurn) return;
  if (inFlightTurn.blocked) {
    if (!tabObj.session) tabObj.session = {};
    tabObj.session.blocked = inFlightTurn.blocked;
    tabObj.session.state = 2;
    syncSessionStateEntry(tabObj.session);
    updateStatusPills(tabObj);
    setChatSending(tabObj, false);
  }
  if (inFlightTurn.active && !isSessionBlocked(tabObj.session)) {
    tabObj.daemonActivityStartedAt = inFlightTurn.activity_started_at || inFlightTurn.timestamp || null;
    tabObj.daemonActivityKind = inFlightTurn.activity_kind || null;
  } else if (!isSessionWorking(tabObj.session)) {
    tabObj.daemonActivityStartedAt = null;
    tabObj.daemonActivityKind = null;
  }
  const turnSeq = typeof inFlightTurn.last_seq === 'number' ? inFlightTurn.last_seq : 0;
  const hasOpenLiveStream = Boolean(
    tabObj.chatEventSource && tabObj.chatEventSource.readyState !== 2
  );
  const sameActiveTurn = Boolean(tabObj.activeTurnId && tabObj.activeTurnId === inFlightTurn.turn_id);
  if (hasOpenLiveStream && sameActiveTurn) {
    // Do not advance lastStreamSeq ahead of an open live SSE stream for the same turn;
    // in-transit text, thought, or tool_start events with higher seq must not be dropped.
    return;
  }
  if (inFlightTurn.active || inFlightTurn.blocked) {
    if (tabObj.activeTurnId !== inFlightTurn.turn_id) {
      tabObj.activeTurnId = inFlightTurn.turn_id;
      tabObj.lastStreamSeq = turnSeq;
    } else if (turnSeq > (tabObj.lastStreamSeq || 0)) {
      tabObj.lastStreamSeq = turnSeq;
    }
  } else if (!tabObj.activeTurnId || tabObj.activeTurnId === inFlightTurn.turn_id) {
    tabObj.activeTurnId = inFlightTurn.turn_id;
    if (turnSeq > (tabObj.lastStreamSeq || 0)) {
      tabObj.lastStreamSeq = turnSeq;
    }
  }
}

async function processNDJSONTranscript(tabObj, res, reqId, container, shouldStickToBottom, prevScrollTop, isInitialLoad = false) {
  let meta = null;
  let total = 0;
  let inFlightTurn = null;
  let activePromptFromDaemon = null;
  let daemonActiveTs = NaN;
  let liveTurnMsgEl = null;
  let liveActivityEl = null;
  let inFlightPrompt = null;
  let recentTurn = null;
  let prevMessages = null;
  let prevTotal = 0;
  let startIndex = 0;
  let windowEnd = 0;
  let visibleCount = 0;
  let firstBatchStart = 0;
  let renderedFirstBatch = false;
  let canReuseDom = false;
  let isTurnActive = false;
  let inFlightOnDisk = false;

  const reader = (res.body && typeof res.body.getReader === 'function') ? res.body.getReader() : null;
  const decoder = new TextDecoder();
  let buffer = '';

  const processLine = async (line) => {
    if (!line) return;
    let item;
  try {
      item = JSON.parse(line);
    } catch (_) {
      return;
    }
    if (!item) return;

    if (item.type === 'meta') {
      meta = item;
      total = typeof item.total === 'number' ? item.total : 0;

      inFlightTurn = (item.in_flight_turn && typeof item.in_flight_turn === 'object' && item.in_flight_turn.turn_id)
        ? item.in_flight_turn
        : null;
      applyInFlightTurnMeta(tabObj, inFlightTurn);

      activePromptFromDaemon = (item.active_prompt && item.active_prompt.text)
        ? item.active_prompt
        : (inFlightTurn && inFlightTurn.active && inFlightTurn.prompt
          ? { text: inFlightTurn.prompt, timestamp: inFlightTurn.timestamp, turn_id: inFlightTurn.turn_id }
          : null);
      if (!tabObj.daemonActivityStartedAt && activePromptFromDaemon && activePromptFromDaemon.timestamp) {
        tabObj.daemonActivityStartedAt = activePromptFromDaemon.timestamp;
      }
      daemonActiveTs = (activePromptFromDaemon && activePromptFromDaemon.timestamp)
        ? new Date(activePromptFromDaemon.timestamp).getTime()
        : NaN;

      if (tabObj.inFlightPrompt && activePromptFromDaemon &&
          ((activePromptFromDaemon.turn_id && tabObj.inFlightPrompt.turnId === activePromptFromDaemon.turn_id) ||
           promptsMatchForTurn(tabObj.inFlightPrompt.text, activePromptFromDaemon.text))) {
        if (!isNaN(daemonActiveTs)) {
          tabObj.inFlightPrompt.timestamp = daemonActiveTs;
        }
        if (activePromptFromDaemon.turn_id) {
          tabObj.inFlightPrompt.turnId = activePromptFromDaemon.turn_id;
          if (tabObj.inFlightPrompt.el) {
            tabObj.inFlightPrompt.el.dataset.turnId = activePromptFromDaemon.turn_id;
          }
        }
      }

      liveTurnMsgEl = (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.classList.contains('in-flight'))
        ? tabObj.activeTurnMsgEl
        : null;
      liveActivityEl = tabObj.activeInStreamActivityEl || null;
      inFlightPrompt = tabObj.inFlightPrompt || null;
      recentTurn = (!liveTurnMsgEl && tabObj.lastCompletedTurn && (Date.now() - tabObj.lastCompletedTurn.timestamp) < 10000)
        ? tabObj.lastCompletedTurn
        : null;

      if (total === 0) {
        if (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container)) {
          clearStaleSWRDomNodes(container);
        }
        tabObj._hasUnverifiedSWR = false;
        tabObj.isLoadingOlderTranscript = false;
        tabObj._olderTranscriptReqId = (tabObj._olderTranscriptReqId || 0) + 1;
        tabObj.allTranscriptMessages = [];
        tabObj.loadedTranscriptStartIndex = 0;
        finalizeTranscriptLoad(tabObj, container, 0, [], inFlightPrompt, inFlightTurn, activePromptFromDaemon, daemonActiveTs, liveTurnMsgEl, liveActivityEl, recentTurn, true, false, shouldStickToBottom, prevScrollTop, meta, isInitialLoad);
        return;
      }

      prevMessages = Array.isArray(tabObj.allTranscriptMessages) ? tabObj.allTranscriptMessages : null;
      prevTotal = prevMessages ? prevMessages.length : 0;

      const defaultStartIndex = total <= CHAT_PAGE_SIZE ? 0 : (total - CHAT_PAGE_SIZE);
      const hasWindowStart = typeof item.window_start === 'number' && item.window_start >= 0;
      const hasWindowEnd = typeof item.window_end === 'number' && item.window_end >= 0;
      windowEnd = hasWindowEnd ? Math.min(total, item.window_end) : total;
      startIndex = hasWindowStart ? Math.max(0, Math.min(total, item.window_start)) : defaultStartIndex;
      visibleCount = Math.max(0, windowEnd - startIndex);
      firstBatchStart = Math.max(startIndex, windowEnd - 5);

      tabObj.allTranscriptMessages = new Array(total);
      const domMsgs = container.querySelectorAll('.chat-msg');
      canReuseDom = !liveTurnMsgEl && domMsgs.length >= visibleCount && domMsgs.length > 0;
      if (!canReuseDom) {
        tabObj.loadedTranscriptStartIndex = startIndex;
      }
      return;
    }

    if (item.type === 'msg' && typeof item.index === 'number' && item.message) {
      const msgIdx = item.index;
      const msg = { ...item.message, index: msgIdx };
      if (tabObj.allTranscriptMessages) {
        tabObj.allTranscriptMessages[msgIdx] = msg;
      }

      if (!canReuseDom && total > 0) {
        if (!renderedFirstBatch && msgIdx === firstBatchStart) {
          clearTranscriptLoadingState(container);
          tabObj._hasUnverifiedSWR = false;
          tabObj.isLoadingOlderTranscript = false;
          tabObj._olderTranscriptReqId = (tabObj._olderTranscriptReqId || 0) + 1;
          container.innerHTML = '';
          for (let i = firstBatchStart; i < windowEnd; i++) {
            if (tabObj.allTranscriptMessages[i]) {
              appendChatMessage(tabObj, tabObj.allTranscriptMessages[i]);
            }
          }
          if (shouldStickToBottom && (isInitialLoad || !tabObj._chatUserScrolledUp)) {
            scrollChatToBottom(tabObj, { force: isInitialLoad });
          }
          renderedFirstBatch = true;
        }

        if (renderedFirstBatch && startIndex < firstBatchStart && msgIdx === startIndex) {
          // rAF pauses in hidden tabs, which would hang _inFlightTranscriptPromise
          if (typeof document !== 'undefined' && document.hidden) {
            await new Promise(resolve => setTimeout(resolve, 0));
            if (tabObj._transcriptReqId !== reqId) return;
          } else if (typeof requestAnimationFrame === 'function') {
            await new Promise(resolve => requestAnimationFrame(resolve));
            if (tabObj._transcriptReqId !== reqId) return;
          }
          const fragment = (typeof document !== 'undefined' && typeof document.createDocumentFragment === 'function')
            ? document.createDocumentFragment()
            : null;
          const firstMsgEl = container.querySelector('.chat-msg');
          const oldScrollHeight = container.scrollHeight;
          const oldScrollTop = container.scrollTop;

          if (fragment) {
            for (let i = startIndex; i < firstBatchStart; i++) {
              if (tabObj.allTranscriptMessages[i]) {
                const el = createChatMessageElement(tabObj, tabObj.allTranscriptMessages[i]);
                if (el) fragment.appendChild(el);
              }
            }
            if (firstMsgEl) {
              container.insertBefore(fragment, firstMsgEl);
            } else {
              container.appendChild(fragment);
            }
          } else {
            for (let i = startIndex; i < firstBatchStart; i++) {
              if (tabObj.allTranscriptMessages[i]) {
                const el = createChatMessageElement(tabObj, tabObj.allTranscriptMessages[i]);
                if (el) {
                  if (firstMsgEl) container.insertBefore(el, firstMsgEl);
                  else container.appendChild(el);
                }
              }
            }
          }
          if (!shouldStickToBottom) {
            container.scrollTop = oldScrollTop + (container.scrollHeight - oldScrollHeight);
          }
          if (startIndex > 0 || total > CHAT_PAGE_SIZE) {
            renderLoadMoreBanner(tabObj);
          }
        }
      }
    }
  };

  if (reader) {
    while (true) {
      const { done, value } = await reader.read();
      if (tabObj._transcriptReqId !== reqId) {
  try { reader.cancel(); } catch (_) {}
        return false;
      }
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop();
      for (const line of lines) {
        await processLine(line.trim());
      }
    }
    buffer += decoder.decode();
    if (buffer.trim()) {
      await processLine(buffer.trim());
    }
  } else if (typeof res.text === 'function') {
    const text = await res.text();
    if (tabObj._transcriptReqId !== reqId) return false;
    for (const line of text.split('\n')) {
      await processLine(line.trim());
    }
  }

  if (tabObj._transcriptReqId !== reqId || !meta) return false;
  if (total === 0) return true;

  const coalesced = tabObj.allTranscriptMessages || [];
  const visibleMessages = coalesced.slice(startIndex, windowEnd);
  inFlightOnDisk = !inFlightPrompt || isPromptInTranscriptTail(coalesced, inFlightPrompt.text, inFlightPrompt.timestamp, tabObj);
  isTurnActive = !isSessionBlocked(tabObj.session) && Boolean(tabObj.sending || isSessionWorking(tabObj.session) || activePromptFromDaemon || (inFlightTurn && inFlightTurn.active));

  let reusedDom = false;
  if (canReuseDom && inFlightOnDisk) {
    const domMsgs = container.querySelectorAll('.chat-msg');
    if (domMsgs.length >= visibleMessages.length && domMsgs.length > 0) {
      const offset = domMsgs.length - visibleMessages.length;
      let prefixMatches = true;
      for (let i = 0; i < visibleMessages.length - 1; i++) {
        if (!domMessageMatchesTranscript(domMsgs[offset + i], visibleMessages[i])) {
          prefixMatches = false;
          break;
        }
      }
      if (prefixMatches) {
        const lastIdx = visibleMessages.length - 1;
        const lastDomEl = domMsgs[offset + lastIdx];
        const lastVisibleMsg = visibleMessages[lastIdx];
        if (domMessageMatchesTranscript(lastDomEl, lastVisibleMsg)) {
          reusedDom = true;
          clearSWRPreRenderMarkers(domMsgs);
          tabObj._hasUnverifiedSWR = false;
          tabObj.loadedTranscriptStartIndex = Math.max(0, startIndex - offset);
          const startMsgIdx = Math.max(0, windowEnd - domMsgs.length);
          for (let j = 0; j < domMsgs.length; j++) {
            domMsgs[j].dataset.msgIndex = String(startMsgIdx + j);
          }
          for (let i = 0; i < visibleMessages.length; i++) {
            if (visibleMessages[i]?.turn_id) {
              domMsgs[offset + i].dataset.turnId = visibleMessages[i].turn_id;
            }
          }
          if (inFlightPrompt && !isTurnActive) {
            tabObj.inFlightPrompt = null;
          }
          tabObj.lastCompletedTurn = null;
        } else if (lastVisibleMsg && lastVisibleMsg.role === 'assistant' && lastDomEl.classList.contains('assistant-msg')) {
          const recentPending = recentTurn && recentTurn.assistantText && !diskCoversStreamedAssistantText(lastVisibleMsg.content || '', recentTurn.assistantText);
          if (!recentPending) {
            const replacementEl = createChatMessageElement(tabObj, lastVisibleMsg);
            if (replacementEl) {
              container.insertBefore(replacementEl, lastDomEl);
              lastDomEl.remove();
              reusedDom = true;
              tabObj.loadedTranscriptStartIndex = Math.max(0, startIndex - offset);
              const remainingDomMsgs = container.querySelectorAll('.chat-msg');
              clearSWRPreRenderMarkers(remainingDomMsgs);
              tabObj._hasUnverifiedSWR = false;
              const startMsgIdx = Math.max(0, windowEnd - remainingDomMsgs.length);
              for (let j = 0; j < remainingDomMsgs.length; j++) {
                remainingDomMsgs[j].dataset.msgIndex = String(startMsgIdx + j);
              }
              for (let i = 0; i < visibleMessages.length - 1; i++) {
                if (visibleMessages[i]?.turn_id) {
                  remainingDomMsgs[offset + i].dataset.turnId = visibleMessages[i].turn_id;
                }
              }
              if (inFlightPrompt && !isTurnActive) {
                tabObj.inFlightPrompt = null;
              }
              tabObj.lastCompletedTurn = null;
            }
          }
        }
      }
    }
  }

  if (reusedDom && prevMessages && total >= prevTotal) {
    for (let i = 0; i < startIndex && i < prevTotal; i++) {
      if (prevMessages[i] && !tabObj.allTranscriptMessages[i]) {
        tabObj.allTranscriptMessages[i] = prevMessages[i];
      }
    }
  }

  if (!reusedDom && !renderedFirstBatch) {
    clearTranscriptLoadingState(container);
    tabObj._hasUnverifiedSWR = false;
    tabObj.isLoadingOlderTranscript = false;
    tabObj._olderTranscriptReqId = (tabObj._olderTranscriptReqId || 0) + 1;
    container.innerHTML = '';
    tabObj.loadedTranscriptStartIndex = startIndex;
    if (startIndex > 0 || total > CHAT_PAGE_SIZE) {
      renderLoadMoreBanner(tabObj);
    }
    for (const msg of visibleMessages) {
      if (msg) appendChatMessage(tabObj, msg);
    }
  } else if (!reusedDom && renderedFirstBatch && !container.querySelector('.chat-load-more-container') && (startIndex > 0 || total > CHAT_PAGE_SIZE)) {
    renderLoadMoreBanner(tabObj);
  }

  finalizeTranscriptLoad(tabObj, container, total, coalesced, inFlightPrompt, inFlightTurn, activePromptFromDaemon, daemonActiveTs, liveTurnMsgEl, liveActivityEl, recentTurn, inFlightOnDisk, isTurnActive, shouldStickToBottom, prevScrollTop, meta, isInitialLoad);
  return true;
}

function processJSONTranscript(tabObj, data, container, shouldStickToBottom, prevScrollTop, isInitialLoad = false) {
  clearTranscriptLoadingState(container);
  if (!data || !Array.isArray(data.messages)) {
    fetchRunningSubagents(tabObj);
    if (tabObj.session && tabObj.session.blocked && (tabObj.session.state === 2 || tabObj.session.state === 'blocked')) {
      renderInteractiveBlockCard(tabObj, tabObj.session.blocked);
    }
    return false;
  }

  const coalesced = coalesceTranscriptMessages(data.messages);
  tabObj.allTranscriptMessages = coalesced;

  const inFlightTurn = (data.in_flight_turn && typeof data.in_flight_turn === 'object' && data.in_flight_turn.turn_id)
    ? data.in_flight_turn
    : null;
  applyInFlightTurnMeta(tabObj, inFlightTurn);

  const activePromptFromDaemon = (data.active_prompt && data.active_prompt.text)
    ? data.active_prompt
    : (inFlightTurn && inFlightTurn.active && inFlightTurn.prompt
      ? { text: inFlightTurn.prompt, timestamp: inFlightTurn.timestamp, turn_id: inFlightTurn.turn_id }
      : null);
  if (!tabObj.daemonActivityStartedAt && activePromptFromDaemon && activePromptFromDaemon.timestamp) {
    tabObj.daemonActivityStartedAt = activePromptFromDaemon.timestamp;
  }
  const daemonActiveTs = (activePromptFromDaemon && activePromptFromDaemon.timestamp)
    ? new Date(activePromptFromDaemon.timestamp).getTime()
    : NaN;

  if (tabObj.inFlightPrompt && activePromptFromDaemon &&
      ((activePromptFromDaemon.turn_id && tabObj.inFlightPrompt.turnId === activePromptFromDaemon.turn_id) ||
       promptsMatchForTurn(tabObj.inFlightPrompt.text, activePromptFromDaemon.text))) {
    if (!isNaN(daemonActiveTs)) {
      tabObj.inFlightPrompt.timestamp = daemonActiveTs;
    }
    if (activePromptFromDaemon.turn_id) {
      tabObj.inFlightPrompt.turnId = activePromptFromDaemon.turn_id;
      if (tabObj.inFlightPrompt.el) {
        tabObj.inFlightPrompt.el.dataset.turnId = activePromptFromDaemon.turn_id;
      }
    }
  }

  const liveTurnMsgEl = (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.classList.contains('in-flight'))
    ? tabObj.activeTurnMsgEl
    : null;
  const liveActivityEl = tabObj.activeInStreamActivityEl || null;
  const inFlightPrompt = tabObj.inFlightPrompt || null;
  const recentTurn = (!liveTurnMsgEl && tabObj.lastCompletedTurn && (Date.now() - tabObj.lastCompletedTurn.timestamp) < 10000)
    ? tabObj.lastCompletedTurn
    : null;

  const total = coalesced.length;
  if (total === 0) {
    if (tabObj._hasUnverifiedSWR || hasSWRPreRenderNodes(container)) {
      clearStaleSWRDomNodes(container);
    }
    tabObj._hasUnverifiedSWR = false;
    tabObj.isLoadingOlderTranscript = false;
    tabObj._olderTranscriptReqId = (tabObj._olderTranscriptReqId || 0) + 1;
    finalizeTranscriptLoad(tabObj, container, 0, coalesced, inFlightPrompt, inFlightTurn, activePromptFromDaemon, daemonActiveTs, liveTurnMsgEl, liveActivityEl, recentTurn, true, false, shouldStickToBottom, prevScrollTop, data, isInitialLoad);
    return true;
  }

  const startIndex = total <= CHAT_PAGE_SIZE ? 0 : (total - CHAT_PAGE_SIZE);
  const visibleMessages = total <= CHAT_PAGE_SIZE ? coalesced : coalesced.slice(startIndex);
  const inFlightOnDisk = !inFlightPrompt || isPromptInTranscriptTail(coalesced, inFlightPrompt.text, inFlightPrompt.timestamp, tabObj);
  const isTurnActive = !isSessionBlocked(tabObj.session) && Boolean(tabObj.sending || isSessionWorking(tabObj.session) || activePromptFromDaemon || (inFlightTurn && inFlightTurn.active));

  let reusedDom = false;
  if (!liveTurnMsgEl && inFlightOnDisk) {
    const domMsgs = container.querySelectorAll('.chat-msg');
    if (domMsgs.length >= visibleMessages.length && domMsgs.length > 0) {
      const offset = domMsgs.length - visibleMessages.length;
      let prefixMatches = true;
      for (let i = 0; i < visibleMessages.length - 1; i++) {
        if (!domMessageMatchesTranscript(domMsgs[offset + i], visibleMessages[i])) {
          prefixMatches = false;
          break;
        }
      }
      if (prefixMatches) {
        const lastIdx = visibleMessages.length - 1;
        const lastDomEl = domMsgs[offset + lastIdx];
        const lastVisibleMsg = visibleMessages[lastIdx];
        if (domMessageMatchesTranscript(lastDomEl, lastVisibleMsg)) {
          reusedDom = true;
          clearSWRPreRenderMarkers(domMsgs);
          tabObj._hasUnverifiedSWR = false;
          tabObj.loadedTranscriptStartIndex = Math.max(0, startIndex - offset);
          const startMsgIdx = Math.max(0, total - domMsgs.length);
          for (let j = 0; j < domMsgs.length; j++) {
            domMsgs[j].dataset.msgIndex = String(startMsgIdx + j);
          }
          for (let i = 0; i < visibleMessages.length; i++) {
            if (visibleMessages[i].turn_id) {
              domMsgs[offset + i].dataset.turnId = visibleMessages[i].turn_id;
            }
          }
          if (inFlightPrompt && !isTurnActive) {
            tabObj.inFlightPrompt = null;
          }
          tabObj.lastCompletedTurn = null;
        } else if (lastVisibleMsg.role === 'assistant' && lastDomEl.classList.contains('assistant-msg')) {
          const recentPending = recentTurn && recentTurn.assistantText && !diskCoversStreamedAssistantText(lastVisibleMsg.content || '', recentTurn.assistantText);
          if (!recentPending) {
            const replacementEl = createChatMessageElement(tabObj, lastVisibleMsg);
            if (replacementEl) {
              container.insertBefore(replacementEl, lastDomEl);
              lastDomEl.remove();
              reusedDom = true;
              tabObj.loadedTranscriptStartIndex = Math.max(0, startIndex - offset);
              const remainingDomMsgs = container.querySelectorAll('.chat-msg');
              clearSWRPreRenderMarkers(remainingDomMsgs);
              tabObj._hasUnverifiedSWR = false;
              const startMsgIdx = Math.max(0, total - remainingDomMsgs.length);
              for (let j = 0; j < remainingDomMsgs.length; j++) {
                remainingDomMsgs[j].dataset.msgIndex = String(startMsgIdx + j);
              }
              for (let i = 0; i < visibleMessages.length - 1; i++) {
                if (visibleMessages[i].turn_id) {
                  remainingDomMsgs[offset + i].dataset.turnId = visibleMessages[i].turn_id;
                }
              }
              if (inFlightPrompt && !isTurnActive) {
                tabObj.inFlightPrompt = null;
              }
              tabObj.lastCompletedTurn = null;
            }
          }
        }
      }
    }
  }

  if (!reusedDom) {
    tabObj._hasUnverifiedSWR = false;
    tabObj.isLoadingOlderTranscript = false;
    tabObj._olderTranscriptReqId = (tabObj._olderTranscriptReqId || 0) + 1;
    container.innerHTML = '';
    tabObj.loadedTranscriptStartIndex = startIndex;
    if (total > CHAT_PAGE_SIZE) {
      renderLoadMoreBanner(tabObj);
    }
    for (const msg of visibleMessages) {
      appendChatMessage(tabObj, msg);
    }
  }

  finalizeTranscriptLoad(tabObj, container, total, coalesced, inFlightPrompt, inFlightTurn, activePromptFromDaemon, daemonActiveTs, liveTurnMsgEl, liveActivityEl, recentTurn, inFlightOnDisk, isTurnActive, shouldStickToBottom, prevScrollTop, data, isInitialLoad);
  return true;
}

function syncTranscriptProgressPanel(tabObj, coalesced, inFlightTurn, liveTurnMsgEl, recentTurn = null) {
  if (!tabObj) return;
  let effectiveInFlight = inFlightTurn;
  if (liveTurnMsgEl) {
    if (tabObj.activeTurnChecklistCleared) {
      effectiveInFlight = { checklist_cleared: true };
    } else if (Array.isArray(tabObj.activeTurnChecklist) && tabObj.activeTurnChecklist.length > 0) {
      effectiveInFlight = { checklist: tabObj.activeTurnChecklist };
    }
  } else if (!inFlightTurn && recentTurn && (recentTurn.checklistCleared || (Array.isArray(recentTurn.checklist) && recentTurn.checklist.length > 0))) {
    effectiveInFlight = {
      checklist: recentTurn.checklist,
      checklist_cleared: Boolean(recentTurn.checklistCleared)
    };
  }
  syncSessionProgressPanel(tabObj, deriveSessionChecklist(coalesced, effectiveInFlight));
}

function finalizeTranscriptLoad(tabObj, container, total, coalesced, inFlightPrompt, inFlightTurn, activePromptFromDaemon, daemonActiveTs, liveTurnMsgEl, liveActivityEl, recentTurn, inFlightOnDisk, isTurnActive, shouldStickToBottom, prevScrollTop, data, isInitialLoad = false) {
  if (!recentTurn) {
    tabObj.lastCompletedTurn = null;
  }
  if (total === 0) {
    clearTranscriptLoadingState(container);
    const sid = tabObj && tabObj.session && tabObj.session.id;
    if (sid) {
      clearCachedTranscriptTail(sid);
    }
    tabObj.loadedTranscriptStartIndex = 0;
    if (!inFlightPrompt && !liveTurnMsgEl && !liveActivityEl && !container.querySelector('.chat-msg, .chat-interactive-card')) {
      container.innerHTML = '';
    }
    if (inFlightPrompt && inFlightPrompt.el && !inFlightPrompt.el.isConnected) {
      if (liveTurnMsgEl && liveTurnMsgEl.parentNode === container) {
        container.insertBefore(inFlightPrompt.el, liveTurnMsgEl);
      } else if (liveActivityEl && liveActivityEl.parentNode === container) {
        container.insertBefore(inFlightPrompt.el, liveActivityEl);
      } else {
        container.appendChild(inFlightPrompt.el);
      }
    }
    if (isSessionBlocked(tabObj.session)) {
      if (hasActiveTurnUI(tabObj)) {
        setChatSending(tabObj, false);
      }
    } else if (!liveTurnMsgEl && !liveActivityEl && (tabObj.sending || isSessionWorking(tabObj.session))) {
      setChatSending(tabObj, true);
    } else {
      const actEl = (tabObj.activeInStreamActivityEl && tabObj.activeInStreamActivityEl.isConnected) ? tabObj.activeInStreamActivityEl : liveActivityEl;
      if (actEl && hasActiveTurnUI(tabObj)) {
        if (!actEl.isConnected) {
          container.appendChild(actEl);
        }
        tabObj.activeInStreamActivityEl = actEl;
        deduplicateInStreamActivities(tabObj);
        resumeInStreamActivity(tabObj);
      }
    }
    if (recentTurn && !tabObj._pendingTranscriptFollowup) {
      tabObj._pendingTranscriptFollowup = setTimeout(() => {
        tabObj._pendingTranscriptFollowup = null;
        loadChatTranscript(tabObj);
      }, 600);
    }
    if (isSessionBlocked(tabObj.session) && tabObj.session.blocked) {
      renderInteractiveBlockCard(tabObj, tabObj.session.blocked);
    }
    syncTranscriptProgressPanel(tabObj, [], inFlightTurn, liveTurnMsgEl, recentTurn);
    return;
  }

  if (Array.isArray(tabObj.ephemeralCards)) {
    for (const card of tabObj.ephemeralCards) {
      if (card && !card.isConnected) {
        container.appendChild(card);
      }
    }
  }

  // Re-attach optimistic in-flight user prompt if not yet present in on-disk transcript
  if (inFlightPrompt && inFlightPrompt.el) {
    if (inFlightOnDisk) {
      if (isTurnActive) {
        const userBubbles = container.querySelectorAll('.chat-msg.user-msg');
        if (userBubbles.length > 0) {
          const lastUserEl = userBubbles[userBubbles.length - 1];
          if (!inFlightPrompt.el.querySelector('.chat-msg-attachments') || lastUserEl.querySelector('.chat-msg-attachments')) {
            tabObj.inFlightPrompt.el = lastUserEl;
          }
        }
      } else {
        tabObj.inFlightPrompt = null;
      }
    } else {
      container.appendChild(inFlightPrompt.el);
    }
  }

  // Re-attach live streaming assistant bubble and activity indicator if a turn is currently in flight
  if (liveTurnMsgEl) {
    const lastMsg = coalesced[coalesced.length - 1];
    if (lastMsg && lastMsg.role === 'assistant' &&
        (inFlightOnDisk || lastMsg.in_flight || (lastMsg.turn_id && liveTurnMsgEl.dataset.turnId === lastMsg.turn_id) || assistantTextsOverlap(tabObj.activeTurnBuffer || '', lastMsg.content || ''))) {
      if (container.lastElementChild && container.lastElementChild.classList.contains('assistant-msg')) {
        container.lastElementChild.remove();
      }
    }
    container.appendChild(liveTurnMsgEl);
    tabObj.activeTurnMsgEl = liveTurnMsgEl;
  } else if (recentTurn) {
    // Preserve just-completed turn bubbles if on-disk transcript hasn't flushed the final turn yet
    let missingUser = false;
    if (recentTurn.userEl && recentTurn.userText) {
      if (!isPromptInTranscriptTail(coalesced, recentTurn.userText, recentTurn.timestamp - 60000, tabObj)) {
        missingUser = true;
      }
    }
    let missingAssistant = false;
    if (recentTurn.assistantEl) {
      const lastMsg = coalesced[coalesced.length - 1];
      if (!lastMsg || lastMsg.role !== 'assistant' ||
          (recentTurn.assistantText && !diskCoversStreamedAssistantText(lastMsg.content || '', recentTurn.assistantText))) {
        missingAssistant = true;
      }
    }
    if (missingUser && recentTurn.userEl) {
      container.appendChild(recentTurn.userEl);
    }
    if (missingAssistant && recentTurn.assistantEl) {
      if (!missingUser && container.lastElementChild && container.lastElementChild.classList.contains('assistant-msg')) {
        container.lastElementChild.remove();
      }
      container.appendChild(recentTurn.assistantEl);
    }
    if (missingUser || missingAssistant) {
      const retries = (recentTurn.followupRetries || 0) + 1;
      recentTurn.followupRetries = retries;
      if (retries <= 3 && !tabObj._pendingTranscriptFollowup) {
        tabObj._pendingTranscriptFollowup = setTimeout(() => {
          tabObj._pendingTranscriptFollowup = null;
          loadChatTranscript(tabObj);
        }, 600);
      }
    } else {
      tabObj.lastCompletedTurn = null;
      recentTurn = null;
    }
  }

  deduplicateTurnDomBubbles(container);

  if (inFlightTurn && inFlightTurn.active && !liveTurnMsgEl && !isSessionBlocked(tabObj.session)) {
    const restoredInFlight = container.querySelector('.chat-msg.assistant-msg.in-flight');
    if (restoredInFlight) {
      tabObj.activeTurnMsgEl = restoredInFlight;
      const spoolText = inFlightTurn.assistant_text || restoredInFlight.dataset.rawContent || '';
      if (!tabObj.activeTurnBuffer || (inFlightTurn.assistant_text && inFlightTurn.assistant_text.length > tabObj.activeTurnBuffer.length)) {
        tabObj.activeTurnBuffer = spoolText;
      }
      if (inFlightTurn.thinking && (!tabObj.activeTurnThinking || inFlightTurn.thinking.length > tabObj.activeTurnThinking.length)) {
        tabObj.activeTurnThinking = inFlightTurn.thinking;
      }
      const toolRunningOnRestore = inFlightTurn.activity_kind === 'tool' && Array.isArray(inFlightTurn.tool_calls) && inFlightTurn.tool_calls.length > 0;
      if ((!tabObj.activeTurnTools || tabObj.activeTurnTools.length === 0) && Array.isArray(inFlightTurn.tool_calls) && inFlightTurn.tool_calls.length > 0) {
        tabObj.activeTurnTools = inFlightTurn.tool_calls.map((tc, idx, arr) => {
          const parsed = parseToolCall(tc);
          const isLastRunning = toolRunningOnRestore && idx === arr.length - 1;
          return { name: parsed.name, detail: parsed.detail, status: isLastRunning ? 'running' : 'done', output: '' };
        });
        if (toolRunningOnRestore && typeof renderToolGroupHtml === 'function') {
          const existingGroup = restoredInFlight.querySelector('.chat-tool-group');
          if (existingGroup) {
            existingGroup.outerHTML = renderToolGroupHtml(inFlightTurn.tool_calls);
          }
        }
      }
      if (inFlightTurn.checklist_cleared) {
        tabObj.activeTurnChecklist = null;
        tabObj.activeTurnChecklistCleared = true;
        upsertTurnChecklistCard(restoredInFlight, []);
      } else if (Array.isArray(inFlightTurn.checklist) && inFlightTurn.checklist.length > 0) {
        tabObj.activeTurnChecklist = inFlightTurn.checklist;
        tabObj.activeTurnChecklistCleared = false;
        upsertTurnChecklistCard(restoredInFlight, inFlightTurn.checklist);
      }
      if (toolRunningOnRestore && typeof showInStreamActivity === 'function' && typeof formatToolActivity === 'function') {
        const lastTool = tabObj.activeTurnTools[tabObj.activeTurnTools.length - 1];
        const activity = formatToolActivity(lastTool.name, lastTool.detail);
        showInStreamActivity(tabObj, {
          ...activity,
          phaseKey: `tool:restored:${lastTool.name || 'run'}`,
          startedAt: inFlightTurn.activity_started_at || undefined
        });
      }
      if (typeof inFlightTurn.last_seq === 'number' && inFlightTurn.last_seq > (tabObj.lastStreamSeq || 0)) {
        tabObj.lastStreamSeq = inFlightTurn.last_seq;
      }
    }
    setChatSending(tabObj, true);
  }

  syncTranscriptProgressPanel(tabObj, coalesced, inFlightTurn, liveTurnMsgEl, recentTurn);

  if (isTurnActive && !tabObj.inFlightPrompt && activePromptFromDaemon) {
    const userBubbles = container.querySelectorAll('.chat-msg.user-msg');
    if (userBubbles.length > 0) {
      const lastUserEl = userBubbles[userBubbles.length - 1];
      const uBody = lastUserEl.querySelector('.chat-msg-body');
      const domUserText = lastUserEl.dataset.rawPrompt || (uBody ? uBody.textContent : '') || '';
      const turnIdMatches = Boolean(activePromptFromDaemon.turn_id && lastUserEl.dataset.turnId === activePromptFromDaemon.turn_id);
      if (turnIdMatches || promptsMatchForTurn(domUserText, activePromptFromDaemon.text)) {
        if (activePromptFromDaemon.turn_id) {
          lastUserEl.dataset.turnId = activePromptFromDaemon.turn_id;
        }
        tabObj.inFlightPrompt = {
          text: normalizePromptText(activePromptFromDaemon.text),
          el: lastUserEl,
          turnId: activePromptFromDaemon.turn_id || null,
          timestamp: !isNaN(daemonActiveTs) ? daemonActiveTs : Date.now()
        };
      }
    }
  }

  const currentActivityEl = (tabObj.activeInStreamActivityEl && tabObj.activeInStreamActivityEl.isConnected) ? tabObj.activeInStreamActivityEl : liveActivityEl;
  const suppressThinkingBubble = hasActiveTurnAssistantThinkingOrBody(tabObj) && !hasRunningActiveTurnTool(tabObj, inFlightTurn);
  if (isSessionBlocked(tabObj.session)) {
    if (hasActiveTurnUI(tabObj)) {
      setChatSending(tabObj, false);
    }
  } else if (suppressThinkingBubble) {
    hideInStreamActivity(tabObj, { preserveTimerState: true });
  } else if (currentActivityEl && hasActiveTurnUI(tabObj)) {
    if (!currentActivityEl.isConnected) {
      container.appendChild(currentActivityEl);
    }
    tabObj.activeInStreamActivityEl = currentActivityEl;
    deduplicateInStreamActivities(tabObj);
    resumeInStreamActivity(tabObj);
  } else if (!liveTurnMsgEl && (tabObj.sending || isSessionWorking(tabObj.session))) {
    setChatSending(tabObj, true);
  }

  if (shouldStickToBottom) {
    if (isInitialLoad || !tabObj._chatUserScrolledUp) {
      scrollChatToBottom(tabObj, { force: isInitialLoad });
      requestAnimationFrame(() => {
        if (tabObj.chatMessagesEl && !tabObj._chatUserScrolledUp) {
          scrollChatToBottom(tabObj);
        }
      });
    }
  } else {
    setProgrammaticScrollTop(tabObj, prevScrollTop);
  }

  if (data && Array.isArray(data.running_subagents)) {
    tabObj.runningSubagents = data.running_subagents;
    renderSubagentsBar(tabObj);
  } else if (data && Array.isArray(data.subagents)) {
    tabObj.runningSubagents = data.subagents;
    renderSubagentsBar(tabObj);
  } else {
    fetchRunningSubagents(tabObj);
  }

  const sid = tabObj && tabObj.session && tabObj.session.id;
  if (sid && Array.isArray(coalesced) && coalesced.length > 0) {
    const tailStart = Math.max(0, total - CHAT_PAGE_SIZE);
    const tailMessages = [];
    for (let i = tailStart; i < total && i < coalesced.length; i++) {
      if (coalesced[i]) {
        tailMessages.push(coalesced[i]);
      }
    }
    if (tailMessages.length > 0 && tailMessages.length === (total - tailStart)) {
      scheduleCachedTranscriptTail(sid, {
        total,
        startIndex: tailStart,
        messages: tailMessages,
        savedAt: Date.now()
      });
    }
  }

  if (tabObj.session && tabObj.session.blocked && (tabObj.session.state === 2 || tabObj.session.state === 'blocked')) {
    renderInteractiveBlockCard(tabObj, tabObj.session.blocked);
  }

  refreshChatImagePreviews(tabObj, { allowSeed: !isTurnActive }).catch(() => {});
}

// Copy text to clipboard with modern API and textarea fallback
async function copyTextToClipboard(text) {
  if (!text) return false;
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch (e) {
    // fallback below
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    ta.style.left = '-9999px';
    ta.style.pointerEvents = 'none';
    document.body.appendChild(ta);
    ta.select();
    const success = document.execCommand('copy');
    document.body.removeChild(ta);
    return success;
  } catch (e) {
    console.warn('Failed to copy to clipboard:', e);
    return false;
  }
}

// Attach code block copy buttons and header bars to <pre> elements inside container
function attachCodeBlockCopyButtons(container, options = {}) {
  if (!container) return;
  const preEls = container.querySelectorAll('pre');
  preEls.forEach(pre => {
    if (pre.closest('.mermaid-diagram-block')) return;
    if (pre.closest('.chat-thinking') || pre.closest('.chat-tool-card')) return;
    const codeEl = pre.querySelector('code');
    const codeClass = codeEl ? (codeEl.className || '') : '';
    const classTokens = codeClass.split(/\s+/).filter(Boolean);
    const langToken = classTokens.find(c => c.startsWith('language-') && c.length > 'language-'.length);
    const rawLang = langToken ? langToken.slice('language-'.length) : '';
    if (rawLang === 'mermaid' || classTokens.includes('mermaid')) return;
    const isExplicitOtherLang = Boolean(rawLang && rawLang !== 'text' && rawLang !== 'plaintext');
    if (!isExplicitOtherLang && isMermaidSource(codeEl ? (codeEl.textContent || '') : (pre.textContent || ''))) {
      return;
    }
    if (pre.classList.contains('has-code-header') || pre.querySelector('.btn-copy-code')) return;

    const copyBtn = document.createElement('button');
    copyBtn.className = 'btn-copy-code';
    copyBtn.type = 'button';
    copyBtn.title = 'Copy code';
    copyBtn.setAttribute('aria-label', 'Copy code snippet');
    copyBtn.innerHTML = `
      <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <rect x="9" y="9" width="13" height="13" rx="2" ry="2"></rect>
        <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>
      </svg>
      <span>Copy</span>
    `;
    copyBtn.addEventListener('click', async (e) => {
      e.stopPropagation();
      e.preventDefault();
      const liveCodeEl = pre.querySelector('code');
      let text = '';
      if (liveCodeEl) {
        text = liveCodeEl.innerText ?? liveCodeEl.textContent ?? '';
      } else {
        const clone = pre.cloneNode(true);
        clone.querySelectorAll('.chat-code-header, .btn-copy-code').forEach(el => el.remove());
        text = clone.innerText ?? clone.textContent ?? '';
      }
      text = text.replace(/\r\n/g, '\n').replace(/\n+$/, '');
      const ok = await copyTextToClipboard(text);
      if (ok) {
        copyBtn.classList.add('copied');
        copyBtn.innerHTML = `
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="20 6 9 17 4 12"></polyline>
          </svg>
          <span>Copied!</span>
        `;
        setTimeout(() => {
          copyBtn.classList.remove('copied');
          copyBtn.innerHTML = `
            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <rect x="9" y="9" width="13" height="13" rx="2" ry="2"></rect>
              <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>
            </svg>
            <span>Copy</span>
          `;
        }, 1500);
      }
    });

    if (codeEl) {
      const headerEl = document.createElement('div');
      headerEl.className = 'chat-code-header';
      headerEl.innerHTML = `<span class="chat-code-lang">${escapeHtml(rawLang || 'code')}</span>`;
      headerEl.appendChild(copyBtn);
      pre.insertBefore(headerEl, pre.firstChild || null);
      pre.classList.add('has-code-header');
    } else {
      pre.appendChild(copyBtn);
    }
  });
  if (!options || !options.skipMermaid) {
    renderMermaidDiagrams(container, copyTextToClipboard);
  }
}

// Known file extensions for linkification & action pills
const KNOWN_CHAT_FILE_EXTS = new Set([
  'png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'avif', 'bmp', 'ico',
  'html', 'htm', 'pdf', 'md', 'markdown', 'txt', 'csv', 'json', 'yaml', 'yml', 'xml', 'log',
  'js', 'jsx', 'ts', 'tsx', 'go', 'py', 'rs', 'sh', 'bash', 'zsh', 'css', 'scss',
  'sql', 'java', 'c', 'cpp', 'h', 'swift', 'kt', 'dart', 'zip', 'tar', 'gz', 'mp4', 'webm', 'mp3', 'wav'
]);

const CHAT_IMAGE_EXTS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'avif', 'bmp', 'ico']);
const CHAT_VIDEO_EXTS = new Set(['mp4', 'webm']);
const CHAT_AUDIO_EXTS = new Set(['mp3', 'wav']);

// Parse file paths with optional line numbers / line ranges:
// e.g. /path/to/file.go#L75-L176, /path/to/file.go#L75, /path/to/file.go:75:10, /path/to/file.go:75-176, /path/to/file.go:75
function parseLineRange(filePath) {
  let clean = (filePath || '').trim();
  if (clean.startsWith('file://localhost/')) {
    clean = '/' + clean.slice('file://localhost/'.length);
  } else if (clean.startsWith('file:///')) {
    const after = clean.slice('file:///'.length);
    clean = /^[a-zA-Z]:[\\/]/.test(after) ? after : '/' + after;
  } else if (clean.startsWith('file://')) {
    clean = clean.replace(/^file:\/\//, '');
  }
  let baseFilePath = clean;
  let lineSuffix = '';
  let startLine = null;
  let endLine = null;
  let isColonCol = false;

  const qIdx = baseFilePath.indexOf('?');
  if (qIdx !== -1) {
    baseFilePath = baseFilePath.slice(0, qIdx);
  }

  const hashMatch = baseFilePath.match(/#L(\d+)(?:-L?(\d+))?$/i);
  const colonMatch = baseFilePath.match(/:(\d+)(?:([-:])(\d+))?$/);

  if (hashMatch) {
    baseFilePath = baseFilePath.slice(0, hashMatch.index);
    startLine = hashMatch[1];
    endLine = hashMatch[2];
    lineSuffix = endLine ? `:${startLine}-${endLine}` : `:${startLine}`;
  } else if (colonMatch) {
    baseFilePath = baseFilePath.slice(0, colonMatch.index);
    startLine = colonMatch[1];
    const sep = colonMatch[2];
    endLine = colonMatch[3];
    if (endLine) {
      if (sep === ':') {
        isColonCol = true;
        lineSuffix = `:${startLine}:${endLine}`;
      } else {
        lineSuffix = `:${startLine}-${endLine}`;
      }
    } else {
      lineSuffix = `:${startLine}`;
    }
  }

  if (baseFilePath.includes('%')) {
  try {
      baseFilePath = decodeURIComponent(baseFilePath);
    } catch (_) {}
  }

  const vscodePath = startLine
    ? (isColonCol && endLine ? `${baseFilePath}:${startLine}:${endLine}` : `${baseFilePath}:${startLine}`)
    : baseFilePath;

  return {
    rawPath: filePath,
    baseFilePath,
    lineSuffix,
    startLine,
    endLine,
    vscodePath
  };
}

// Construct URL to stream/view file content through the daemon
function getChatFileContentUrl(filePath, session, download = false, version = '') {
  const { baseFilePath } = parseLineRange(filePath);
  let url = `/v1/files/content?path=${encodeURIComponent(baseFilePath)}`;
  if (session) {
    if (session.id) url += `&session_id=${encodeURIComponent(session.id)}`;
    if (session.host) url += `&host=${encodeURIComponent(session.host)}`;
    if (session.cwd) url += `&cwd=${encodeURIComponent(session.cwd)}`;
  }
  if (download) url += '&download=1';
  if (version) url += `&v=${encodeURIComponent(version)}`;
  const token = getAuthToken();
  if (token) url += `&token=${encodeURIComponent(token)}`;
  return url;
}

// Open file in local application (e.g. Preview, Browser, VS Code)
async function openChatFileInApp(filePath, session, app = 'default') {
  const host = session ? session.host : null;
  const sessionId = session ? session.id : null;
  const cwd = session && session.cwd ? session.cwd : '';
  const { baseFilePath, vscodePath } = parseLineRange(filePath);
  const reqPath = app === 'vscode' ? vscodePath : baseFilePath;
  try {
    const res = await fetch('/v1/files/open', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        path: reqPath,
        session_id: sessionId,
        host: host,
        app: app,
        cwd: cwd
      })
    });
    const filename = baseFilePath.split('/').pop();
    if (!res.ok) {
      const errText = await res.text().catch(() => res.statusText);
      showUploadToast(`Failed to open ${filename}: ${errText}`, 'error');
    } else {
      const data = await res.json().catch(() => ({}));
      if (app === 'vscode' && data.uri && typeof document !== 'undefined' && document.body) {
        const a = document.createElement('a');
        a.href = data.uri;
        a.style.display = 'none';
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
      }
      const appLabel = app === 'vscode' ? 'VS Code' : (app === 'preview' ? 'Preview' : (data.remote ? 'macOS App (staged from remote)' : 'App'));
      showUploadToast(`Opened ${filename} in ${appLabel}`, 'success');
    }
  } catch (err) {
    showUploadToast(`Error opening file: ${err.message}`, 'error');
  }
}

// Check if string looks like a file path
function isChatFilePath(str) {
  if (!str || typeof str !== 'string') return false;
  const trimmed = str.trim();
  if (trimmed.length < 3 || trimmed.length > 1024) return false;
  if (trimmed.includes('\n') || trimmed.includes('\r')) return false;

  const lower = trimmed.toLowerCase();
  if (lower.startsWith('//') || lower.startsWith('http://') || lower.startsWith('https://') || lower.startsWith('conversation://') || lower.startsWith('mailto:') || lower.startsWith('javascript:') || lower.startsWith('data:') || lower.startsWith('blob:')) {
    return false;
  }

  let pathStr = trimmed;
  if (pathStr.startsWith('file://localhost/')) {
    pathStr = '/' + pathStr.slice('file://localhost/'.length);
  } else if (pathStr.startsWith('file:///')) {
    const after = pathStr.slice('file:///'.length);
    pathStr = /^[a-zA-Z]:[\\/]/.test(after) ? after : '/' + after;
  } else if (pathStr.startsWith('file://')) {
    pathStr = pathStr.slice('file://'.length);
  }

  if (pathStr.includes('%')) {
  try {
      pathStr = decodeURIComponent(pathStr);
    } catch (_) {}
  }

  if (/[<>*?"|]/.test(pathStr)) return false;

  if (/^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+:/.test(pathStr)) return false;
  if (/^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$/.test(pathStr) && !/@\d+x\.[a-z0-9]+$/i.test(pathStr)) return false;
  if (pathStr.includes('@') && !pathStr.includes('/') && !pathStr.startsWith('~') && !/@\d+x\.[a-z0-9]+$/i.test(pathStr)) return false;

  if (pathStr.includes(' ')) {
    const isPrefixed = pathStr.startsWith('/') || pathStr.startsWith('~/') || pathStr.startsWith('./') || pathStr.startsWith('../') || /^[a-zA-Z]:[\\/]/.test(pathStr);
    const isRelWithSlash = pathStr.includes('/') && !/\s{2,}/.test(pathStr) && pathStr.split(/\s+/).length <= 6;
    if (!isPrefixed && !isRelWithSlash) return false;
    if (/[!?]/.test(pathStr)) return false;
  }

  let pathWithoutQuery = pathStr.split('?')[0];
  pathWithoutQuery = pathWithoutQuery.replace(/#L\d+(?:-L?\d+)?$/i, '').replace(/:\d+(?:[-:]\d+)?$/, '');
  pathWithoutQuery = pathWithoutQuery.split('#')[0];

  const parts = pathWithoutQuery.split('.');
  if (parts.length < 2) return false;
  const ext = parts.pop().toLowerCase();
  if (!KNOWN_CHAT_FILE_EXTS.has(ext)) return false;

  const slashIdx = Math.max(pathWithoutQuery.lastIndexOf('/'), pathWithoutQuery.lastIndexOf('\\'));
  const basename = slashIdx >= 0 ? pathWithoutQuery.slice(slashIdx + 1) : pathWithoutQuery;
  const stem = basename.slice(0, -(ext.length + 1));
  if (!stem || stem === '.' || stem === '..') return false;

  if (/^[a-zA-Z0-9_]+\.[a-zA-Z0-9_]+$/.test(pathWithoutQuery) && !['html', 'htm', 'png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'avif', 'pdf', 'md', 'txt', 'csv', 'json', 'yaml', 'yml', 'css', 'js', 'ts', 'go', 'py', 'mp4', 'webm', 'mp3', 'wav'].includes(ext)) {
    return false;
  }

  return true;
}

const CHAT_FILE_EXISTS_TTL_MS = 30000;
const CHAT_FILE_EXISTS_MAX_PER_SESSION = 500;
const CHAT_FILE_EXISTS_MAX_SESSIONS = 64;
const CHAT_FILE_EXISTS_BATCH_SIZE = 100;
const chatFileExistsCache = new Map();
const chatMediaRevisionMap = new Map();
let nextChatMediaRevision = 0;
let chatFileExistsEpoch = 0;

function getChatFileExistsSessionKey(session) {
  if (!session) return '__default__';
  return `${session.id || ''}\0${session.host || ''}\0${session.cwd || ''}`;
}

function getSessionMediaRevision(session) {
  if (!session) return 0;
  return chatMediaRevisionMap.get(getChatFileExistsSessionKey(session)) || 0;
}

function bumpSessionMediaRevision(session) {
  if (!session) return 0;
  chatFileExistsEpoch++;
  const key = getChatFileExistsSessionKey(session);
  const next = ++nextChatMediaRevision;
  if (chatMediaRevisionMap.has(key)) {
    chatMediaRevisionMap.delete(key);
  } else if (chatMediaRevisionMap.size >= CHAT_FILE_EXISTS_MAX_SESSIONS) {
    const oldestKey = chatMediaRevisionMap.keys().next().value;
    if (oldestKey !== undefined) chatMediaRevisionMap.delete(oldestKey);
  }
  chatMediaRevisionMap.set(key, next);
  return next;
}

function clearSessionMediaRevision(session = null) {
  if (session) {
    chatMediaRevisionMap.delete(getChatFileExistsSessionKey(session));
    return;
  }
  chatMediaRevisionMap.clear();
  nextChatMediaRevision = 0;
}

function getOrCreateFileExistsSessionMap(session) {
  const key = getChatFileExistsSessionKey(session);
  let sessionMap = chatFileExistsCache.get(key);
  if (sessionMap) {
    chatFileExistsCache.delete(key);
    chatFileExistsCache.set(key, sessionMap);
    return sessionMap;
  }
  if (chatFileExistsCache.size >= CHAT_FILE_EXISTS_MAX_SESSIONS) {
    const oldestSessionKey = chatFileExistsCache.keys().next().value;
    if (oldestSessionKey !== undefined) chatFileExistsCache.delete(oldestSessionKey);
  }
  sessionMap = new Map();
  chatFileExistsCache.set(key, sessionMap);
  return sessionMap;
}

function getCachedFileExistsEntry(sessionMap, rawPath, now) {
  const entry = sessionMap.get(rawPath);
  if (!entry) return undefined;
  if (entry.expiresAt <= now) {
    sessionMap.delete(rawPath);
    return undefined;
  }
  sessionMap.delete(rawPath);
  sessionMap.set(rawPath, entry);
  return entry;
}

function getCachedFileVersion(rawPath, session) {
  if (!rawPath) return '';
  const sessionMap = chatFileExistsCache.get(getChatFileExistsSessionKey(session));
  if (!sessionMap) return '';
  const entry = getCachedFileExistsEntry(sessionMap, rawPath, Date.now());
  return (entry && entry.exists && entry.version) ? entry.version : '';
}

function setCachedFileExistsEntry(sessionMap, rawPath, exists, now, version = '') {
  if (sessionMap.has(rawPath)) {
    sessionMap.delete(rawPath);
  } else if (sessionMap.size >= CHAT_FILE_EXISTS_MAX_PER_SESSION) {
    const oldestKey = sessionMap.keys().next().value;
    if (oldestKey !== undefined) sessionMap.delete(oldestKey);
  }
  sessionMap.set(rawPath, {
    exists: Boolean(exists),
    version: typeof version === 'string' ? version : '',
    expiresAt: now + CHAT_FILE_EXISTS_TTL_MS
  });
}

function clearChatFileExistsCache(session = null) {
  chatFileExistsEpoch++;
  if (session) {
    chatFileExistsCache.delete(getChatFileExistsSessionKey(session));
    return;
  }
  chatFileExistsCache.clear();
}

function readChatFileExistsCache(paths, session) {
  const results = new Map();
  const versions = new Map();
  const uncached = [];
  const seen = new Set();
  const sessionMap = chatFileExistsCache.get(getChatFileExistsSessionKey(session)) || null;
  const now = Date.now();

  for (const p of paths || []) {
    if (typeof p !== 'string' || !p || seen.has(p)) continue;
    seen.add(p);
    if (sessionMap) {
      const cached = getCachedFileExistsEntry(sessionMap, p, now);
      if (cached !== undefined) {
        results.set(p, cached.exists);
        if (cached.exists && cached.version) {
          versions.set(p, cached.version);
        }
        continue;
      }
    }
    uncached.push(p);
  }
  return { results, versions, uncached };
}

async function fetchChatFilesStatus(paths, session, { bypassCache = false } = {}) {
  let existing;
  let versions;
  let uncached;
  const unversionedPaths = new Set();
  if (bypassCache) {
    existing = new Map();
    versions = new Map();
    uncached = [];
    const seen = new Set();
    for (const p of paths || []) {
      if (typeof p !== 'string' || !p || seen.has(p)) continue;
      seen.add(p);
      uncached.push(p);
    }
  } else {
    const cached = readChatFileExistsCache(paths, session);
    existing = cached.results;
    versions = cached.versions;
    uncached = cached.uncached;
  }

  if (uncached.length === 0) {
    return { existing, versions, unversionedPaths };
  }
  if (typeof fetch !== 'function') {
    for (const p of uncached) existing.set(p, false);
    return { existing, versions, unversionedPaths };
  }

  const token = getAuthToken();
  const headers = { 'Content-Type': 'application/json' };
  if (token) headers['Authorization'] = `Bearer ${token}`;

  const sessionPayload = {
    session_id: (session && session.id) ? session.id : '',
    host: (session && session.host) ? session.host : '',
    cwd: (session && session.cwd) ? session.cwd : ''
  };
  const startEpoch = chatFileExistsEpoch;

  for (let i = 0; i < uncached.length; i += CHAT_FILE_EXISTS_BATCH_SIZE) {
    const chunk = uncached.slice(i, i + CHAT_FILE_EXISTS_BATCH_SIZE);
    try {
      const res = await fetch('/v1/files/exists', {
        method: 'POST',
        headers,
        body: JSON.stringify({
          ...sessionPayload,
          paths: chunk
        })
      });
      if (!res || !res.ok) {
        for (const p of chunk) existing.set(p, false);
        continue;
      }
      const data = await res.json();
      if (!data || typeof data !== 'object' || !data.existing || typeof data.existing !== 'object') {
        for (const p of chunk) existing.set(p, false);
        continue;
      }
      const batchHasVersions = Boolean(data.versions && typeof data.versions === 'object');
      const canCache = chatFileExistsEpoch === startEpoch;
      const sessionMap = canCache ? getOrCreateFileExistsSessionMap(session) : null;
      const now = Date.now();
      for (const p of chunk) {
        const exists = Object.prototype.hasOwnProperty.call(data.existing, p) && data.existing[p] === true;
        const version = (batchHasVersions && typeof data.versions[p] === 'string') ? data.versions[p] : '';
        existing.set(p, exists);
        if (exists && version) {
          versions.set(p, version);
        } else if (exists && !batchHasVersions) {
          unversionedPaths.add(p);
        }
        if (canCache) {
          setCachedFileExistsEntry(sessionMap, p, exists, now, version);
        }
      }
    } catch (_) {
      for (const p of chunk) existing.set(p, false);
    }
  }
  return { existing, versions, unversionedPaths };
}

async function checkChatFilesExist(paths, session) {
  const { existing } = await fetchChatFilesStatus(paths, session);
  return existing;
}

// Authentic Application SVG Icons for File Context Menu
const APP_ICONS = {
  vscode: `<svg width="18" height="18" viewBox="0 0 256 256" fill="none" class="menu-app-svg">
    <path d="M177.6 2.3a12.8 12.8 0 0 0-11 3.5L78 88.6 36.3 56.4a12.8 12.8 0 0 0-16.7 1.7L4.7 74.2a12.8 12.8 0 0 0 1.6 17.6l38.7 34.6L6.3 161a12.8 12.8 0 0 0-1.6 17.6l14.9 16.1a12.8 12.8 0 0 0 16.7 1.7l41.7-32.2 88.6 82.8a12.8 12.8 0 0 0 20.3-9.5V11.8a12.8 12.8 0 0 0-9.3-9.5z" fill="#007ACC"/>
    <path d="M177.6 2.3a12.8 12.8 0 0 0-11 3.5L78 88.6l19.8 18.2 68.8-63.4a6.4 6.4 0 0 1 10.8 4.7v-36a12.8 12.8 0 0 0-9.8-9.8z" fill="#1F9CF0"/>
    <path d="M166.6 207.9l-68.8-63.4L78 162.7l88.6 82.8a12.8 12.8 0 0 0 20.3-9.5v-36a6.4 6.4 0 0 1-10.8 4.7l.5 3.2z" fill="#0065A9"/>
    <path d="M177.4 48.1a6.4 6.4 0 0 0-10.8-4.7L78 125.7l88.6 82.2a6.4 6.4 0 0 0 10.8-4.7V48.1z" fill="#007ACC"/>
  </svg>`,

  preview: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" class="menu-app-svg">
    <defs>
      <linearGradient id="previewSky" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#38bdf8"/>
        <stop offset="50%" stop-color="#60a5fa"/>
        <stop offset="100%" stop-color="#818cf8"/>
      </linearGradient>
      <linearGradient id="previewGlass" x1="0" y1="0" x2="1" y2="1">
        <stop offset="0%" stop-color="#ffffff" stop-opacity="0.85"/>
        <stop offset="50%" stop-color="#e0f2fe" stop-opacity="0.3"/>
        <stop offset="100%" stop-color="#38bdf8" stop-opacity="0.1"/>
      </linearGradient>
      <linearGradient id="previewHandle" x1="0" y1="0" x2="1" y2="1">
        <stop offset="0%" stop-color="#475569"/>
        <stop offset="50%" stop-color="#1e293b"/>
        <stop offset="100%" stop-color="#0f172a"/>
      </linearGradient>
    </defs>
    <rect x="2.5" y="3.5" width="15" height="15" rx="2" fill="#cbd5e1" transform="rotate(-7 10 11)"/>
    <rect x="2.5" y="2" width="16" height="17" rx="2" fill="#ffffff"/>
    <rect x="3.8" y="3.2" width="13.4" height="11" rx="1.2" fill="url(#previewSky)"/>
    <circle cx="13" cy="5.8" r="1.8" fill="#fbbf24"/>
    <path d="M3.8 12.5l3.8-4.2 3 3 2.2-2 4.4 4.8v.1H3.8v-1.7z" fill="#22c55e"/>
    <path d="M6 14.2l3.4-3.2 2.8 2.2 2.8-2.6 2.2 2.4v1.2H6vz" fill="#15803d"/>
    <circle cx="14" cy="11" r="5" fill="none" stroke="#94a3b8" stroke-width="1.8"/>
    <circle cx="14" cy="11" r="4.1" fill="url(#previewGlass)"/>
    <path d="M11.8 8.8a3.2 3.2 0 0 1 3.2-0.2" stroke="#ffffff" stroke-width="1" stroke-linecap="round" fill="none"/>
    <circle cx="17.6" cy="14.6" r="1" fill="#94a3b8"/>
    <line x1="17.6" y1="14.6" x2="22.2" y2="19.2" stroke="url(#previewHandle)" stroke-width="2.6" stroke-linecap="round"/>
    <line x1="18.2" y1="15.2" x2="21.6" y2="18.6" stroke="#94a3b8" stroke-width="1" stroke-linecap="round"/>
  </svg>`,

  browser: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" class="menu-app-svg">
    <circle cx="12" cy="12" r="10" fill="#0284c7"/>
    <circle cx="12" cy="12" r="9" fill="none" stroke="#ffffff" stroke-width="0.8" stroke-dasharray="1.2 1.5" opacity="0.6"/>
    <polygon points="12,4.5 14.2,12 12,19.5 9.8,12" fill="#ffffff" opacity="0.25"/>
    <polygon points="12,4.5 14.2,12 12,12" fill="#ef4444"/>
    <polygon points="12,4.5 9.8,12 12,12" fill="#dc2626"/>
    <polygon points="12,19.5 14.2,12 12,12" fill="#ffffff"/>
    <polygon points="12,19.5 9.8,12 12,12" fill="#e2e8f0"/>
    <circle cx="12" cy="12" r="1.3" fill="#ffffff"/>
  </svg>`,

  app: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" class="menu-app-svg">
    <rect x="2.5" y="3" width="19" height="18" rx="4" fill="#3b82f6"/>
    <rect x="2.5" y="3" width="19" height="5.5" rx="3" fill="#1d4ed8"/>
    <circle cx="5.5" cy="5.7" r="1.1" fill="#ef4444"/>
    <circle cx="8.5" cy="5.7" r="1.1" fill="#eab308"/>
    <circle cx="11.5" cy="5.7" r="1.1" fill="#22c55e"/>
    <path d="M7 14.5l3.2 3.2 6.8-6.8" stroke="#ffffff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
  </svg>`,

  copy: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="menu-app-svg">
    <rect x="9" y="9" width="13" height="13" rx="2" ry="2"/>
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>
  </svg>`,

  markdown: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" class="menu-app-svg">
    <rect x="2.5" y="3" width="19" height="18" rx="3" fill="#6366f1"/>
    <path d="M6 15V9l3 3.2L12 9v6" stroke="#ffffff" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>
    <path d="M15 12l2.5 3 2.5-3M17.5 9v6" stroke="#ffffff" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>
  </svg>`,

  lightbox: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" class="menu-app-svg">
    <rect x="2.5" y="3" width="19" height="18" rx="3" fill="#0ea5e9"/>
    <path d="M8 7H6v2M16 7h2v2M8 17H6v-2M16 17h2v-2" stroke="#ffffff" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>
    <circle cx="9.5" cy="10.5" r="1.4" fill="#fde047"/>
    <path d="M7.5 15.5l2.8-2.8 2 2 1.8-1.8 2.4 2.6h-9z" fill="#ffffff"/>
  </svg>`
};

function createChatFilePill(filePath, session, customLabel = '') {
  const { baseFilePath, lineSuffix, vscodePath } = parseLineRange(filePath);
  const ext = baseFilePath.split('?')[0].split('.').pop().toLowerCase();
  const isMarkdown = (ext === 'md' || ext === 'markdown');
  const isImg = CHAT_IMAGE_EXTS.has(ext);
  const isVideo = CHAT_VIDEO_EXTS.has(ext);
  const isAudio = CHAT_AUDIO_EXTS.has(ext);
  const isHtml = (ext === 'html' || ext === 'htm');
  const isPdf = (ext === 'pdf');
  const filename = baseFilePath.split('/').pop();

  let icon = '📄';
  if (isImg) icon = '🖼️';
  else if (isVideo) icon = '🎬';
  else if (isAudio) icon = '🎵';
  else if (isHtml) icon = '🌐';
  else if (isPdf) icon = '📑';
  else if (['js', 'jsx', 'ts', 'tsx', 'go', 'py', 'rs', 'c', 'cpp', 'swift'].includes(ext)) icon = '💻';

  const cleanLabel = (customLabel || '').trim();
  let displayName = `${filename}${lineSuffix}`;
  if (cleanLabel && cleanLabel !== filePath && cleanLabel !== filename && cleanLabel !== baseFilePath && !cleanLabel.startsWith('file://')) {
    displayName = `${cleanLabel} (${filename}${lineSuffix})`;
  }

  const pill = document.createElement('span');
  pill.className = 'chat-file-pill';
  pill.title = isMarkdown
    ? `${vscodePath} (Click to view in Ackbar, ▾ or right-click for actions)`
    : `${vscodePath} (Click for actions)`;

  pill.innerHTML = `
    <span class="chat-file-icon">${icon}</span>
    <span class="chat-file-name">${escapeHtml(displayName)}</span>
    <span class="chat-file-chevron">▾</span>
  `;

  pill.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    const clickedChevron = !!e.target.closest('.chat-file-chevron');
    if (isMarkdown && !clickedChevron) {
      hideChatFileContextMenu();
      openDocViewerTab(baseFilePath, filename, (session && session.host) || 'local', session);
      return;
    }
    if (activeFileMenuPill === pill && fileContextMenuEl && fileContextMenuEl.style.display !== 'none') {
      hideChatFileContextMenu();
    } else {
      showChatFileContextMenu(pill, vscodePath, session);
    }
  });

  pill.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    e.stopPropagation();
    showChatFileContextMenu(pill, vscodePath, session, e.clientX, e.clientY);
  });

  return pill;
}

function handleChatPreviewMediaError(card, fallbackText = '') {
  if (!card || card._mediaErrorHandled) return;
  card._mediaErrorHandled = true;
  if (card.dataset) {
    delete card.dataset.lightboxMedia;
    delete card.dataset.lightboxKind;
    delete card.dataset.lightboxUrl;
    delete card.dataset.lightboxPath;
    delete card.dataset.lightboxFilename;
    delete card.dataset.lightboxCaption;
    delete card.dataset.lightboxMime;
    delete card.dataset.fileVersion;
    delete card.dataset.mediaRev;
  }
  delete card._lightboxSession;

  const pill = card._associatedPill;
  if (pill && pill.parentNode && pill.isConnected !== false) {
    const codeEl = document.createElement('code');
    codeEl.textContent = card._originalText || (pill.dataset && pill.dataset.originalText) || fallbackText || '';
    codeEl.dataset.fileLinkified = 'reverted';
    if (typeof pill.replaceWith === 'function') {
      pill.replaceWith(codeEl);
    } else {
      pill.parentNode.replaceChild(codeEl, pill);
    }
  }
  card._associatedPill = null;

  if (typeof card.remove === 'function') {
    card.remove();
  } else if (card.parentNode) {
    card.parentNode.removeChild(card);
  }
}

// Build an inline media preview card (Video or Audio)
function createChatMediaPreviewCard(filePath, session, caption = '') {
  const { baseFilePath } = parseLineRange(filePath);
  const ext = baseFilePath.split('?')[0].split('.').pop().toLowerCase();
  const isVideo = CHAT_VIDEO_EXTS.has(ext);
  const filename = baseFilePath.split('/').pop();
  const contentUrl = getChatFileContentUrl(baseFilePath, session);

  const cleanCaption = (caption || '').trim();
  const hasCaption = cleanCaption && cleanCaption !== filename;
  const captionHtml = hasCaption ? `<div class="chat-file-preview-caption">${escapeHtml(cleanCaption)}</div>` : '';
  const icon = isVideo ? '🎬' : '🎵';

  const mimeType = isVideo ? (ext === 'webm' ? 'video/webm' : 'video/mp4') : (ext === 'wav' ? 'audio/wav' : 'audio/mpeg');
  const lightboxBtnHtml = isVideo ? `
      <button class="chat-file-btn" data-action="lightbox" title="View in Lightbox" style="display:inline-flex;align-items:center;gap:4px;">
        ${APP_ICONS.lightbox} <span>Lightbox</span>
      </button>
  ` : '';

  const card = document.createElement('div');
  card.className = 'chat-file-preview-card';
  if (isVideo) {
    card.dataset.lightboxMedia = 'true';
    card.dataset.lightboxKind = 'video';
    card.dataset.lightboxUrl = contentUrl;
    card.dataset.lightboxPath = baseFilePath;
    card.dataset.lightboxFilename = filename;
    card.dataset.lightboxCaption = cleanCaption;
    card.dataset.lightboxMime = mimeType;
    card._lightboxSession = session || null;
  }
  card.innerHTML = `
    <div class="chat-file-preview-header">
      <span>${icon} ${escapeHtml(filename)}</span>
      <span class="chat-file-preview-header-actions">
        ${lightboxBtnHtml}
        <button class="chat-file-btn" data-action="preview" title="Open in System App" style="display:inline-flex;align-items:center;gap:4px;">
          ${APP_ICONS.app} <span>Open in App</span>
        </button>
      </span>
    </div>
    ${captionHtml}
    <div class="chat-file-preview-body">
      ${isVideo ? `
        <video controls preload="metadata" style="max-width:100%;border-radius:6px;max-height:400px;background:#000;">
          <source src="${escapeHtml(contentUrl)}" type="${mimeType}">
          Your browser does not support the video tag.
        </video>
      ` : `
        <audio controls preload="metadata" style="width:100%;">
          <source src="${escapeHtml(contentUrl)}" type="${mimeType}">
          Your browser does not support the audio element.
        </audio>
      `}
    </div>
  `;

  const lightboxBtn = card.querySelector('button[data-action="lightbox"]');
  if (lightboxBtn && isVideo) {
    lightboxBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      const inlineVideo = card.querySelector('video');
      if (inlineVideo && typeof inlineVideo.pause === 'function') {
  try { inlineVideo.pause(); } catch (_) {}
      }
      openMediaLightboxFromElement(card, {
        kind: 'video',
        url: contentUrl,
        filePath: baseFilePath,
        filename,
        caption: cleanCaption,
        mimeType,
        session
      }, openChatFileInApp);
    });
  }

  const mediaEl = card.querySelector('video, audio');
  if (mediaEl) {
    mediaEl.addEventListener('error', () => {
      handleChatPreviewMediaError(card, filePath);
    });
  }
  const sourceEl = card.querySelector('source');
  if (sourceEl) {
    sourceEl.addEventListener('error', () => {
      handleChatPreviewMediaError(card, filePath);
    });
  }

  const previewBtn = card.querySelector('button[data-action="preview"]');
  if (previewBtn) {
    previewBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      openChatFileInApp(baseFilePath, session, 'default');
    });
  }

  return card;
}

// Build an inline image preview card
function createChatImagePreviewCard(filePath, session, caption = '', fileVersion = '') {
  const { baseFilePath: cleanPath } = parseLineRange(filePath);
  const filename = cleanPath.split('/').pop();
  const knownVersion = fileVersion || getCachedFileVersion(cleanPath, session) || '';
  const mediaRev = getSessionMediaRevision(session);
  const urlVersion = knownVersion || (mediaRev > 0 ? `r${mediaRev}` : '');
  const contentUrl = getChatFileContentUrl(cleanPath, session, false, urlVersion);

  const cleanCaption = (caption || '').trim();
  const hasCaption = cleanCaption && cleanCaption !== filename;
  const captionHtml = hasCaption ? `<div class="chat-file-preview-caption">${escapeHtml(cleanCaption)}</div>` : '';
  const altText = cleanCaption || filename;

  const card = document.createElement('div');
  card.className = 'chat-file-preview-card';
  card.dataset.lightboxMedia = 'true';
  card.dataset.lightboxKind = 'image';
  card.dataset.lightboxUrl = contentUrl;
  card.dataset.lightboxPath = cleanPath;
  card.dataset.lightboxFilename = filename;
  card.dataset.lightboxCaption = cleanCaption;
  card.dataset.fileVersion = knownVersion;
  card.dataset.mediaRev = String(mediaRev);
  card._lightboxSession = session || null;
  card.innerHTML = `
    <div class="chat-file-preview-header">
      <span>🖼️ ${escapeHtml(filename)}</span>
      <button class="chat-file-btn" data-action="preview" title="Open in macOS Preview" style="display:inline-flex;align-items:center;gap:4px;">
        ${APP_ICONS.preview} <span>Open in Preview</span>
      </button>
    </div>
    ${captionHtml}
    <div class="chat-file-preview-body">
      <img src="${escapeHtml(contentUrl)}" alt="${escapeHtml(altText)}" loading="lazy" title="Click to view in lightbox" />
    </div>
  `;

  const img = card.querySelector('img');
  if (img) {
    img.addEventListener('error', () => {
      handleChatPreviewMediaError(card, filePath);
    });
    img.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      openMediaLightboxFromElement(card, {
        kind: 'image',
        url: card.dataset.lightboxUrl || contentUrl,
        filePath: cleanPath,
        filename,
        caption: cleanCaption,
        mimeType: '',
        session
      }, openChatFileInApp);
    });
  }

  const previewBtn = card.querySelector('button[data-action="preview"]');
  if (previewBtn) {
    previewBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      openChatFileInApp(cleanPath, session, 'preview');
    });
  }

  return card;
}

function isBareChatFilename(filePath) {
  const trimmed = (filePath || '').trim();
  return !trimmed.includes('/') &&
    !trimmed.includes('\\') &&
    !trimmed.startsWith('~/') &&
    !trimmed.toLowerCase().startsWith('file://');
}

function setPreviewImgSrc(img, newUrl) {
  if (!img) return;
  if (typeof img.setAttribute === 'function') {
    img.setAttribute('src', newUrl);
  } else {
    img.src = newUrl;
  }
}

async function refreshChatImagePreviews(tabObj, { allowSeed = true } = {}) {
  if (!tabObj || !tabObj.chatMessagesEl || !tabObj.session) return;
  if (typeof tabObj.chatMessagesEl.querySelectorAll !== 'function') return;

  const cards = Array.from(tabObj.chatMessagesEl.querySelectorAll('.chat-file-preview-card'))
    .filter(card => !card._mediaErrorHandled && card.isConnected !== false && card.dataset && card.dataset.lightboxKind === 'image' && card.dataset.lightboxPath);
  const chips = Array.from(tabObj.chatMessagesEl.querySelectorAll('.chat-attachment-chip'))
    .map(chip => ({ chip, img: chip.querySelector('img.chat-attachment-thumb') }))
    .filter(({ chip, img }) => {
      if (!img || chip.isConnected === false || !chip.dataset || !chip.dataset.path) return false;
      const src = img.src || (typeof img.getAttribute === 'function' ? img.getAttribute('src') : '') || '';
      return !(src.startsWith('data:') || src.startsWith('blob:'));
    });

  if (cards.length === 0 && chips.length === 0) return;

  const uniquePaths = [];
  const seen = new Set();
  for (const card of cards) {
    const p = card.dataset.lightboxPath;
    if (p && !seen.has(p)) {
      seen.add(p);
      uniquePaths.push(p);
    }
  }
  for (const { chip } of chips) {
    const p = chip.dataset.path;
    if (p && !seen.has(p)) {
      seen.add(p);
      uniquePaths.push(p);
    }
  }
  if (uniquePaths.length === 0) return;

  const seq = (tabObj._imageRefreshSeq || 0) + 1;
  tabObj._imageRefreshSeq = seq;

  const { versions, unversionedPaths } = await fetchChatFilesStatus(uniquePaths, tabObj.session, { bypassCache: true });
  if (tabObj._imageRefreshSeq !== seq) return;

  const currentRev = String(getSessionMediaRevision(tabObj.session));

  const applyRefresh = (el, img, rawPath, isCard) => {
    if (!el || el.isConnected === false || (isCard && el._mediaErrorHandled)) return;
    const prevVersion = el.dataset.fileVersion || '';
    const nodeRev = el.dataset.mediaRev || '0';
    if (versions.has(rawPath)) {
      const diskVersion = versions.get(rawPath);
      if (!prevVersion && nodeRev === currentRev) {
        if (allowSeed) {
          el.dataset.fileVersion = diskVersion;
        }
      } else if (prevVersion !== diskVersion) {
        const newUrl = getChatFileContentUrl(rawPath, tabObj.session, false, diskVersion);
        el.dataset.fileVersion = diskVersion;
        el.dataset.mediaRev = currentRev;
        if (isCard) el.dataset.lightboxUrl = newUrl;
        setPreviewImgSrc(img, newUrl);
      }
    } else if (unversionedPaths.has(rawPath) && currentRev !== '0' && nodeRev !== currentRev) {
      const newUrl = getChatFileContentUrl(rawPath, tabObj.session, false, `r${currentRev}`);
      el.dataset.mediaRev = currentRev;
      if (isCard) el.dataset.lightboxUrl = newUrl;
      setPreviewImgSrc(img, newUrl);
    }
  };

  for (const card of cards) {
    applyRefresh(card, card.querySelector('img'), card.dataset.lightboxPath, true);
  }
  for (const { chip, img } of chips) {
    applyRefresh(chip, img, chip.dataset.path, false);
  }
}

function applyInlineCodeLinkification(candidates, existsMap, session, checkConnected, versionsMap = null) {
  for (const { code, text } of candidates) {
    const stillAttached = Boolean(code.parentNode) && (!checkConnected || code.isConnected !== false);
    const exists = existsMap.get(text) === true;
    if (!exists || !stillAttached) {
      if (code.dataset.fileLinkified === 'pending') {
        delete code.dataset.fileLinkified;
      }
      continue;
    }

    code.dataset.fileLinkified = 'true';
    const pill = createChatFilePill(text, session);
    pill.dataset.originalText = text;

    if (isBareChatFilename(text) || code.closest('table')) {
      code.parentNode.replaceChild(pill, code);
      continue;
    }

    const { baseFilePath } = parseLineRange(text);
    const ext = baseFilePath.split('?')[0].split('.').pop().toLowerCase();
    if (CHAT_IMAGE_EXTS.has(ext)) {
      const version = versionsMap
        ? (versionsMap.get(text) || getCachedFileVersion(text, session) || '')
        : '';
      const preview = createChatImagePreviewCard(text, session, '', version);
      preview._associatedPill = pill;
      preview._originalText = text;
      code.parentNode.replaceChild(pill, code);
      if (!pill.nextElementSibling?.classList?.contains('chat-file-preview-card')) {
        pill.parentNode.insertBefore(preview, pill.nextSibling);
      }
    } else if (CHAT_VIDEO_EXTS.has(ext) || CHAT_AUDIO_EXTS.has(ext)) {
      const preview = createChatMediaPreviewCard(text, session);
      preview._associatedPill = pill;
      preview._originalText = text;
      code.parentNode.replaceChild(pill, code);
      if (!pill.nextElementSibling?.classList?.contains('chat-file-preview-card')) {
        pill.parentNode.insertBefore(preview, pill.nextSibling);
      }
    } else {
      code.parentNode.replaceChild(pill, code);
    }
  }
}

// Linkify file paths inside chat message container
function linkifyChatFiles(containerEl, session) {
  if (!containerEl) return Promise.resolve();

  // 1. Process <a> markdown links
  containerEl.querySelectorAll('a').forEach(a => {
    if (a.dataset.fileLinkified) return;
    const href = a.getAttribute('href') || '';
    const customLabel = (a.textContent || '').trim();

    // 1a. Detect conversation:// links
    if (href.startsWith('conversation://')) {
      a.dataset.fileLinkified = 'true';
      const convId = href.replace(/^conversation:\/\//, '').split('?')[0].split('#')[0].trim();
      const displayText = customLabel && customLabel !== href ? customLabel : convId.slice(0, 8);
      const pill = document.createElement('span');
      pill.className = 'chat-subagent-pill';
      pill.dataset.conversationId = convId;
      pill.title = `Subagent conversation: ${convId} (Click to open session)`;
      pill.innerHTML = `🤖 ${escapeHtml(displayText)}`;
      pill.addEventListener('click', (e) => {
        e.preventDefault();
        e.stopPropagation();
        const matchedSess = (state.sessions || []).find(s =>
          s.native_id === convId ||
          (s.id && (s.id === convId || s.id.endsWith(convId) || s.id.endsWith(`:${convId}`)))
        );
        if (matchedSess) {
          openSessionInTab(matchedSess);
        } else {
          if (typeof openTranscriptViewerTab === 'function') {
            openTranscriptViewerTab({ id: convId, native_id: convId, title: `Subagent ${convId.slice(0, 8)}` });
          } else {
            showUploadToast(`Subagent session ${convId.slice(0, 8)} not found`, 'info');
          }
        }
      });
      a.replaceWith(pill);
      return;
    }

    let cleanPath = '';
    if (href.startsWith('file://')) {
      const { baseFilePath } = parseLineRange(href);
      cleanPath = baseFilePath;
    } else if (!href.startsWith('http://') && !href.startsWith('https://') && !href.startsWith('#') && !href.startsWith('mailto:')) {
      const { baseFilePath } = parseLineRange(href);
      const ext = baseFilePath.split('?')[0].split('.').pop().toLowerCase();
      if (KNOWN_CHAT_FILE_EXTS.has(ext)) {
        cleanPath = baseFilePath;
      }
    }
    if (cleanPath && isChatFilePath(cleanPath)) {
      a.dataset.fileLinkified = 'true';
      const pill = createChatFilePill(cleanPath, session, customLabel);
      const ext = parseLineRange(cleanPath).baseFilePath.split('.').pop().toLowerCase();
      const inTable = !!a.closest('table');
      a.replaceWith(pill);
      if (!inTable && !pill.nextElementSibling?.classList?.contains('chat-file-preview-card')) {
        if (CHAT_IMAGE_EXTS.has(ext)) {
          const preview = createChatImagePreviewCard(cleanPath, session, customLabel);
          preview._associatedPill = pill;
          preview._originalText = cleanPath;
          pill.parentNode?.insertBefore(preview, pill.nextSibling);
        } else if (CHAT_VIDEO_EXTS.has(ext) || CHAT_AUDIO_EXTS.has(ext)) {
          const preview = createChatMediaPreviewCard(cleanPath, session, customLabel);
          preview._associatedPill = pill;
          preview._originalText = cleanPath;
          pill.parentNode?.insertBefore(preview, pill.nextSibling);
        }
      }
    } else if (!href.startsWith('#') && !href.startsWith('javascript:')) {
      a.setAttribute('target', '_blank');
      a.setAttribute('rel', 'noopener noreferrer');
    }
  });

  // 2. Process inline <code> elements (excluding multiline <pre><code> blocks)
  const codeCandidates = [];
  containerEl.querySelectorAll('code').forEach(code => {
    if (code.closest('pre')) return;
    if (code.dataset.fileLinkified) return;
    const text = (code.textContent || '').trim();
    if (isChatFilePath(text)) {
      code.dataset.fileLinkified = 'pending';
      codeCandidates.push({ code, text });
    }
  });

  let pendingLinkifyPromise = null;
  if (codeCandidates.length > 0) {
    const candidatePaths = codeCandidates.map(c => c.text);
    const { results, versions, uncached } = readChatFileExistsCache(candidatePaths, session);
    if (uncached.length === 0) {
      applyInlineCodeLinkification(codeCandidates, results, session, false, versions);
    } else {
      const startRev = getSessionMediaRevision(session);
      pendingLinkifyPromise = fetchChatFilesStatus(candidatePaths, session).then(({ existing: resolvedMap, versions: resolvedVersions }) => {
        applyInlineCodeLinkification(codeCandidates, resolvedMap, session, true, getSessionMediaRevision(session) === startRev ? resolvedVersions : null);
      });
    }
  }

  // 3. Process tool cards (Write, Edit, Read tools)
  containerEl.querySelectorAll('.chat-tool-card').forEach(card => {
    if (card.dataset.fileBarProcessed) return;
    card.dataset.fileBarProcessed = 'true';

    const contentEl = card.querySelector('.chat-tool-content');
    const text = contentEl ? contentEl.textContent || '' : '';

    // Match path parameter in tool input (e.g. {"path": "...", "file_path": "..."})
    const pathMatches = text.match(/"(?:file_)?path"\s*:\s*"([^"]+)"/i) ||
                        text.match(/(?:created|written|saved|editing|writing|reading)\s+(?:file\s+)?([a-zA-Z0-9_\-\.\/]+)/i);

    if (pathMatches && pathMatches[1] && isChatFilePath(pathMatches[1])) {
      const filePath = pathMatches[1];
      const bar = document.createElement('div');
      bar.className = 'chat-tool-file-bar';
      bar.innerHTML = `<span style="font-size: 10.5px; color: var(--text-dim);">File:</span>`;
      bar.appendChild(createChatFilePill(filePath, session));
      if (card.querySelector('.chat-tool-content')) {
        card.insertBefore(bar, card.querySelector('.chat-tool-content'));
      } else {
        card.appendChild(bar);
      }
    }
  });

  // 4. Process local markdown <img> elements
  containerEl.querySelectorAll('img').forEach(img => {
    if (img.dataset.fileLinkified || img.closest('.chat-file-preview-card') || img.classList.contains('chat-attachment-thumb')) return;
    const rawSrc = (img.getAttribute('src') || '').trim();
    if (!rawSrc || rawSrc.startsWith('http://') || rawSrc.startsWith('https://') || rawSrc.startsWith('data:') || rawSrc.startsWith('blob:') || rawSrc.startsWith('/v1/files/content')) {
      return;
    }
    const { baseFilePath: cleanPath } = parseLineRange(rawSrc);

    if (isChatFilePath(cleanPath)) {
      img.dataset.fileLinkified = 'true';
      const altText = (img.getAttribute('alt') || '').trim();
      const { baseFilePath } = parseLineRange(cleanPath);
      const ext = baseFilePath.split('?')[0].split('.').pop().toLowerCase();
      let card;
      if (CHAT_VIDEO_EXTS.has(ext) || CHAT_AUDIO_EXTS.has(ext)) {
        card = createChatMediaPreviewCard(cleanPath, session, altText);
      } else {
        card = createChatImagePreviewCard(cleanPath, session, altText);
      }
      const parentP = (img.parentElement && img.parentElement.tagName.toLowerCase() === 'p' && img.parentElement.childNodes.length === 1)
        ? img.parentElement
        : null;
      if (parentP) {
        parentP.replaceWith(card);
      } else {
        img.replaceWith(card);
      }
    }
  });

  // 5. Initialize interactive carousel controls on .chat-carousel
  containerEl.querySelectorAll('.chat-carousel').forEach(carouselEl => {
    if (carouselEl.dataset.carouselInitialized) return;
    carouselEl.dataset.carouselInitialized = 'true';

    const slides = Array.from(carouselEl.querySelectorAll('.chat-carousel-slide'));
    if (slides.length <= 1) return;

    if (!carouselEl.dataset.carouselMode) {
      carouselEl.dataset.carouselMode = 'slide';
    }

    let currentIndex = slides.findIndex(s => s.dataset.active === 'true');
    if (currentIndex === -1) {
      currentIndex = 0;
      slides[0].dataset.active = 'true';
    }

    const headerEl = document.createElement('div');
    headerEl.className = 'chat-carousel-header';
    headerEl.innerHTML = `
      <div class="chat-carousel-title">
        <span>🖼️ Carousel</span>
        <span class="chat-carousel-counter">${currentIndex + 1} / ${slides.length}</span>
      </div>
      <div class="chat-carousel-nav">
        <button type="button" class="chat-carousel-btn chat-carousel-prev" title="Previous slide" aria-label="Previous slide">‹ Prev</button>
        <button type="button" class="chat-carousel-btn chat-carousel-next" title="Next slide" aria-label="Next slide">Next ›</button>
        <button type="button" class="chat-carousel-btn chat-carousel-mode-btn" title="Toggle Grid / Slide View" aria-label="Toggle Grid / Slide View">
          <span class="mode-icon">⊞</span> <span class="mode-label">Grid</span>
        </button>
      </div>
    `;

    carouselEl.insertBefore(headerEl, carouselEl.firstChild);

    const counterEl = headerEl.querySelector('.chat-carousel-counter');
    const prevBtn = headerEl.querySelector('.chat-carousel-prev');
    const nextBtn = headerEl.querySelector('.chat-carousel-next');
    const modeBtn = headerEl.querySelector('.chat-carousel-mode-btn');
    const modeLabel = headerEl.querySelector('.mode-label');

    function updateSlideVisibility() {
      slides.forEach((slide, idx) => {
        if (idx === currentIndex) {
          slide.dataset.active = 'true';
        } else {
          delete slide.dataset.active;
        }
      });
      if (counterEl) {
        counterEl.textContent = `${currentIndex + 1} / ${slides.length}`;
      }
    }

    prevBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      currentIndex = (currentIndex - 1 + slides.length) % slides.length;
      updateSlideVisibility();
    });

    nextBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      currentIndex = (currentIndex + 1) % slides.length;
      updateSlideVisibility();
    });

    modeBtn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      const currentMode = carouselEl.dataset.carouselMode || 'slide';
      const newMode = currentMode === 'slide' ? 'grid' : 'slide';
      carouselEl.dataset.carouselMode = newMode;
      if (modeLabel) {
        modeLabel.textContent = newMode === 'grid' ? 'Slide' : 'Grid';
      }
      if (prevBtn) prevBtn.style.display = newMode === 'grid' ? 'none' : 'inline-flex';
      if (nextBtn) nextBtn.style.display = newMode === 'grid' ? 'none' : 'inline-flex';
      if (counterEl) counterEl.style.display = newMode === 'grid' ? 'none' : 'inline';
    });

    updateSlideVisibility();
  });

  return pendingLinkifyPromise || Promise.resolve();
}

// Attach message-level copy and speech button handlers
function attachChatMessageListeners(msgEl, rawContent, tabObj) {
  if (!msgEl) return;
  if (rawContent) {
    msgEl.dataset.rawContent = rawContent;
  }
  const copyBtn = msgEl.querySelector('.btn-copy-chat-msg');
  if (copyBtn && !copyBtn._bound) {
    copyBtn._bound = true;
    copyBtn.addEventListener('click', async (e) => {
      e.stopPropagation();
      e.preventDefault();
      let textToCopy = msgEl.dataset.rawContent || rawContent;
      if (!textToCopy) {
        const bodyEl = msgEl.querySelector('.chat-msg-body') || msgEl.querySelector('.msg-body') || msgEl.querySelector('.markdown-body');
        if (bodyEl) {
          const clone = bodyEl.cloneNode(true);
          clone.querySelectorAll('.chat-code-header, .btn-copy-code, .chat-streaming-cursor').forEach(el => el.remove());
          textToCopy = clone.innerText || clone.textContent || '';
        }
      }
      if (!textToCopy) return;
      textToCopy = textToCopy.replace(/\r\n/g, '\n').trim();
      const ok = await copyTextToClipboard(textToCopy);
      if (ok) {
        const actionsEl = (typeof copyBtn.closest === 'function' ? copyBtn.closest('.chat-msg-actions') : null) || msgEl.querySelector('.chat-msg-actions');
        copyBtn.classList.add('copied');
        if (actionsEl) actionsEl.classList.add('has-copied');
        copyBtn.title = 'Copied!';
        const origSvg = copyBtn.innerHTML;
        copyBtn.innerHTML = `
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="20 6 9 17 4 12"></polyline>
          </svg>
        `;
        setTimeout(() => {
          copyBtn.classList.remove('copied');
          if (actionsEl) actionsEl.classList.remove('has-copied');
          copyBtn.title = 'Copy message';
          copyBtn.innerHTML = origSvg;
        }, 1500);
      }
    });
  }

  const readBtn = msgEl.querySelector('.btn-read-chat-msg');
  if (readBtn && !readBtn._bound) {
    readBtn._bound = true;
    readBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      e.preventDefault();
      handleReadChatMessage(tabObj, msgEl, false);
    });
  }

  const stopBtn = msgEl.querySelector('.btn-stop-chat-msg');
  if (stopBtn && !stopBtn._bound) {
    stopBtn._bound = true;
    stopBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      e.preventDefault();
      stopActiveSpeech();
    });
  }

  const replayBtn = msgEl.querySelector('.btn-replay-chat-msg');
  if (replayBtn && !replayBtn._bound) {
    replayBtn._bound = true;
    replayBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      e.preventDefault();
      handleReplayChatMessage(tabObj, msgEl);
    });
  }

  const fullReadBtn = msgEl.querySelector('.btn-full-read-chat-msg');
  if (fullReadBtn && !fullReadBtn._bound) {
    fullReadBtn._bound = true;
    fullReadBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      e.preventDefault();
      handleReadChatMessage(tabObj, msgEl, true);
    });
  }
}

// Parse tool call string (or pre-parsed object) into tool name and detail
function parseToolCall(tc) {
  if (!tc) return { name: 'tool', detail: '' };
  if (typeof tc === 'object') {
    return { name: String(tc.name || 'tool'), detail: String(tc.detail || '') };
  }
  if (typeof tc !== 'string') return { name: 'tool', detail: '' };
  const trimmed = tc.trim();
  // Pattern 1: "ToolName: detail"
  const colonIdx = trimmed.indexOf(': ');
  if (colonIdx > 0 && colonIdx < 80) {
    return {
      name: trimmed.substring(0, colonIdx).trim(),
      detail: trimmed.substring(colonIdx + 2).trim()
    };
  }
  // Pattern 2: "tool_name (action description)"
  const parenMatch = trimmed.match(/^([a-zA-Z0-9_.\-/]+)\s*\((.+)\)$/);
  if (parenMatch) {
    return {
      name: parenMatch[1].trim(),
      detail: parenMatch[2].trim()
    };
  }
  return { name: trimmed, detail: '' };
}

// Generate collapsed tool group summary label (e.g. "Bash x12" or "5 tools (Bash x3, Grep x2)")
function getToolGroupSummaryLabel(toolCalls) {
  if (!toolCalls || toolCalls.length === 0) return '⚡ Tools';
  const parsed = toolCalls.map(parseToolCall);
  const counts = new Map();
  for (const p of parsed) {
    counts.set(p.name, (counts.get(p.name) || 0) + 1);
  }
  const uniqueTools = Array.from(counts.keys());
  const total = toolCalls.length;

  if (uniqueTools.length === 1) {
    const name = uniqueTools[0];
    if (total > 1) {
      return `⚡ ${name} x${total}`;
    }
    if (parsed[0].detail) {
      const shortDetail = parsed[0].detail.length > 50 ? parsed[0].detail.substring(0, 47) + '...' : parsed[0].detail;
      return `⚡ ${name}: ${shortDetail}`;
    }
    return `⚡ ${name}`;
  }

  // Multiple unique tools
  const breakdown = uniqueTools.map(name => `${name} x${counts.get(name)}`).join(', ');
  return `⚡ ${total} tools (${breakdown})`;
}

// Render a collapsed tool group card for assistant messages
function renderToolGroupHtml(toolCalls) {
  if (!toolCalls || toolCalls.length === 0) return '';
  const summaryLabel = getToolGroupSummaryLabel(toolCalls);
  const parsed = toolCalls.map(parseToolCall);
  const total = toolCalls.length;

  const itemsHtml = parsed.map((item, idx) => {
    const detailHtml = item.detail
      ? `<div class="chat-tool-call-detail"><code>${escapeHtml(item.detail)}</code></div>`
      : '';
    return `
      <div class="chat-tool-call-item">
        <div class="chat-tool-call-header">
          <span class="chat-tool-call-idx">#${idx + 1}</span>
          <span class="chat-tool-call-badge">${escapeHtml(item.name)}</span>
        </div>
        ${detailHtml}
      </div>
    `;
  }).join('');

  return `
    <details class="chat-tool-card chat-tool-group">
      <summary>
        <span class="tool-group-title">${escapeHtml(summaryLabel)}</span>
        <span class="tool-group-pill">${total} ${total === 1 ? 'action' : 'actions'}</span>
      </summary>
      <div class="chat-tool-content chat-tool-group-content">
        <div class="chat-tool-call-list">
          ${itemsHtml}
        </div>
      </div>
    </details>
  `;
}

function formatChatMessageTimeParts(timestamp) {
  if (!timestamp) return { timeStr: '', fullTimeStr: '' };
  const d = timestamp instanceof Date ? timestamp : new Date(timestamp);
  if (isNaN(d.getTime())) return { timeStr: '', fullTimeStr: '' };
  return {
    timeStr: d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
    fullTimeStr: d.toLocaleString()
  };
}

function buildChatMessageActionsHtml({ timeStr = '', fullTimeStr = '', includeSpeech = false } = {}) {
  const timeHtml = timeStr
    ? `<span class="chat-msg-time"${fullTimeStr ? ` title="${escapeHtml(fullTimeStr)}"` : ''}>${escapeHtml(timeStr)}</span>`
    : '';
  const speechHtml = includeSpeech ? `
        <button class="btn-read-chat-msg" title="Read message aloud" type="button" aria-label="Read message aloud">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"></polygon>
            <path d="M19.07 4.93a10 10 0 0 1 0 14.14M15.54 8.46a5 5 0 0 1 0 7.07"></path>
          </svg>
        </button>
        <button class="btn-stop-chat-msg" title="Stop speech" type="button" aria-label="Stop speech" style="display:none;">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor">
            <rect x="6" y="6" width="12" height="12" rx="2"></rect>
          </svg>
        </button>
        <button class="btn-replay-chat-msg" title="Replay spoken briefing" type="button" aria-label="Replay spoken briefing" style="display:none;">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="1 4 1 10 7 10"></polyline>
            <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10"></path>
          </svg>
        </button>
        <button class="btn-full-read-chat-msg" title="Read full text" type="button" aria-label="Read full text" style="display:none;">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z"></path>
            <path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z"></path>
          </svg>
        </button>` : '';
  return `
      <div class="chat-msg-actions">
        ${timeHtml}
        ${speechHtml}
        <button class="btn-copy-chat-msg" title="Copy message" type="button" aria-label="Copy message">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="9" y="9" width="13" height="13" rx="2" ry="2"></rect>
            <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>
          </svg>
        </button>
      </div>
  `;
}

// Create a chat message DOM element from message object
function createChatMessageElement(tabObj, msg) {
  if (!tabObj || !msg) return null;
  const msgEl = document.createElement('div');
  const { timeStr, fullTimeStr } = formatChatMessageTimeParts(msg.timestamp);
  if (msg.timestamp) {
    msgEl.dataset.timestamp = msg.timestamp;
  }
  if (msg.turn_id) {
    msgEl.dataset.turnId = msg.turn_id;
  }
  if (typeof msg.index === 'number') {
    msgEl.dataset.msgIndex = String(msg.index);
  }

  if (msg.role === 'user') {
    msgEl.className = 'chat-msg user-msg';
    if (msg.inFlight) {
      msgEl.dataset.inFlight = 'true';
    }
    const rawVal = msg.rawPrompt || msg.content || '';
    if (rawVal) {
      msgEl.dataset.rawPrompt = normalizePromptText(rawVal);
    }

    let displayContent = msg.content || '';
    const attachments = msg.attachments ? [...msg.attachments] : [];

    // Extract attachments embedded in the prompt format [Attached file: "..."]
    if (!msg.attachments && displayContent.includes('[Attached file: "')) {
      const regex = /\[Attached file:\s*"([^"]+)"\](?:\s*Please inspect the attached file\.)?/g;
      let match;
      while ((match = regex.exec(msg.content)) !== null) {
        const filePath = match[1];
        const fname = filePath.split('/').pop();
        const ext = fname.split('.').pop().toLowerCase();
        const isImg = ['png', 'jpg', 'jpeg', 'webp', 'gif', 'avif', 'bmp', 'svg'].includes(ext);
        const knownVersion = isImg ? (getCachedFileVersion(filePath, tabObj.session) || '') : '';
        const mediaRev = isImg ? getSessionMediaRevision(tabObj.session) : 0;
        const urlVersion = knownVersion || (mediaRev > 0 ? `r${mediaRev}` : '');
        attachments.push({
          filename: fname,
          path: filePath,
          isImage: isImg,
          previewUrl: isImg ? getChatFileContentUrl(filePath, tabObj.session, false, urlVersion) : null,
          fileVersion: knownVersion,
          mediaRev
        });
      }
      displayContent = displayContent.replace(/\[Attached file:\s*"[^"]+"\](?:\s*Please inspect the attached file\.)?/g, '').trim();
    }

    let attachmentsHtml = '';
    if (attachments.length > 0) {
      const chipsHtml = attachments.map(att => {
        let thumb = '';
        if (att.previewUrl) {
          thumb = `<img class="chat-attachment-thumb" src="${att.previewUrl}" alt="${escapeHtml(att.filename)}" />`;
        } else {
          thumb = `<span class="chat-attachment-icon">${getAttachmentIcon(att.filename, att.type)}</span>`;
        }
        const versionAttrs = att.isImage
          ? ` data-file-version="${escapeHtml(att.fileVersion || '')}" data-media-rev="${escapeHtml(String(att.mediaRev ?? 0))}"`
          : '';
        return `
          <div class="chat-attachment-chip" data-path="${escapeHtml(att.path || '')}"${versionAttrs} title="Click to open or preview">
            ${thumb}
            <div class="chat-attachment-info">
              <span class="chat-attachment-name" title="${escapeHtml(att.filename)}">${escapeHtml(att.filename)}</span>
              ${att.size ? `<span class="chat-attachment-size">${formatBytes(att.size)}</span>` : ''}
            </div>
          </div>
        `;
      }).join('');
      attachmentsHtml = `<div class="chat-msg-attachments">${chipsHtml}</div>`;
    }

    let bodyHtml = '';
    let hasMarkdownVisuals = false;
    if (displayContent) {
      hasMarkdownVisuals = hasMarkdownSyntax(displayContent);
      if (hasMarkdownVisuals) {
        bodyHtml = `<div class="chat-msg-body markdown-body">${renderMarkdown(displayContent)}</div>`;
      } else {
        bodyHtml = `<div class="chat-msg-body">${escapeHtml(displayContent)}</div>`;
      }
    }

    msgEl.innerHTML = `
      ${attachmentsHtml}
      ${bodyHtml}
      ${buildChatMessageActionsHtml({ timeStr, fullTimeStr, includeSpeech: false })}
    `;

    msgEl.querySelectorAll('.chat-msg-attachments .chat-attachment-chip').forEach(chip => {
      chip.addEventListener('click', (e) => {
        const path = chip.dataset.path;
        if (path) {
          showChatFileContextMenu(chip, path, tabObj.session, e.clientX, e.clientY);
        }
      });
    });
  } else if (msg.role === 'assistant') {
    const isInFlightAssistant = Boolean(msg.in_flight);
    msgEl.className = isInFlightAssistant ? 'chat-msg assistant-msg in-flight' : 'chat-msg assistant-msg';
    if (typeof msg.index === 'number') {
      msgEl.dataset.msgIndex = String(msg.index);
    }
    msgEl.dataset.rawContent = msg.content || '';
    let thinkingHtml = '';
    if (msg.thinking) {
      thinkingHtml = `
        <details class="chat-thinking">
          <summary>💭 Thinking...</summary>
          <div class="thinking-text">${escapeHtml(msg.thinking)}</div>
        </details>
      `;
    }
    let toolsHtml = '';
    if (msg.tool_calls && msg.tool_calls.length > 0) {
      toolsHtml = renderToolGroupHtml(msg.tool_calls);
    }
    const hasChecklist = Array.isArray(msg.checklist) && msg.checklist.length > 0;
    const bodyHtml = renderMarkdown(msg.content || '') + (isInFlightAssistant ? '<span class="chat-streaming-cursor"></span>' : '');
    const slotsHtml = isInFlightAssistant
      ? `<div class="chat-thinking-slot">${thinkingHtml}</div><div class="chat-tools-slot">${toolsHtml}</div>`
      : `${thinkingHtml}${(toolsHtml || hasChecklist) ? `<div class="chat-tools">${toolsHtml}</div>` : ''}`;
    msgEl.innerHTML = `
      ${slotsHtml}
      <div class="chat-msg-body markdown-body">${bodyHtml}</div>
      ${buildChatMessageActionsHtml({ timeStr, fullTimeStr, includeSpeech: true })}
    `;
    if (isInFlightAssistant && msg.tool_calls && msg.tool_calls.length > 0) {
      const groupCard = msgEl.querySelector('.chat-tool-group');
      if (groupCard) {
        groupCard.open = true;
        groupCard.dataset.toolCalls = JSON.stringify(msg.tool_calls.map(tc => parseToolCall(tc)));
      }
    }
    if (hasChecklist) {
      upsertTurnChecklistCard(msgEl, msg.checklist);
    }
  } else {
    msgEl.className = 'chat-msg system-msg';
    msgEl.innerHTML = `<span class="system-tag">ℹ️ ${escapeHtml(msg.content)}</span>`;
  }

  attachChatMessageListeners(msgEl, msg.content, tabObj);
  attachCodeBlockCopyButtons(msgEl);
  if (tabObj.session) {
    linkifyChatFiles(msgEl, tabObj.session);
  }

  return msgEl;
}

// Append a message bubble into the chat messages container
function appendChatMessage(tabObj, msg) {
  if (!tabObj || !tabObj.chatMessagesEl) return null;
  const msgEl = createChatMessageElement(tabObj, msg);
  if (msgEl) {
    tabObj.chatMessagesEl.appendChild(msgEl);
  }
  return msgEl;
}

// Check whether a session is currently in Working state
function isSessionWorking(session) {
  if (!session) return false;
  return session.state === 1 || session.state === 'working';
}

function isSessionBlocked(session) {
  return Boolean(session && (session.state === 2 || session.state === 'blocked'));
}

// Check whether a chat tab has active or lingering turn UI indicators
function hasActiveTurnUI(tabObj) {
  if (!tabObj) return false;
  return Boolean(
    tabObj.sending ||
    tabObj.activeInStreamActivityEl ||
    tabObj.activeTurnMsgEl ||
    (tabObj.chatCancelBtn && tabObj.chatCancelBtn.style.display !== 'none') ||
    (tabObj.chatStatusBadge && tabObj.chatStatusBadge.textContent && tabObj.chatStatusBadge.textContent.includes('Working')) ||
    (tabObj.chatSendBtn && tabObj.chatSendBtn.classList.contains('is-queue'))
  );
}

function hasActiveTurnAssistantThinkingOrBody(tabObj) {
  if (!tabObj) return false;
  if (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.isConnected) return true;
  if ((tabObj.sending || isSessionWorking(tabObj.session)) && tabObj.chatMessagesEl) {
    const msgEls = tabObj.chatMessagesEl.querySelectorAll('.chat-msg');
    if (msgEls.length > 0) {
      const lastMsg = msgEls[msgEls.length - 1];
      if (lastMsg && lastMsg.classList.contains('assistant-msg')) {
        if (lastMsg.classList.contains('in-flight')) return true;
        const hasThinking = Boolean(lastMsg.querySelector('.chat-thinking'));
        if (hasThinking) {
          if (tabObj.inFlightPrompt && tabObj.inFlightPrompt.el && tabObj.inFlightPrompt.el.parentNode === tabObj.chatMessagesEl) {
            let isAfter = false;
            let node = tabObj.inFlightPrompt.el.nextElementSibling;
            while (node) {
              if (node === lastMsg) {
                isAfter = true;
                break;
              }
              node = node.nextElementSibling;
            }
            if (isAfter) return true;
          } else {
            return true;
          }
        }
      }
    }
  }
  return false;
}

function hasRunningActiveTurnTool(tabObj, inFlightTurn) {
  if (tabObj && Array.isArray(tabObj.activeTurnTools) && tabObj.activeTurnTools.some(t => t && t.status === 'running')) {
    return true;
  }
  if (inFlightTurn && inFlightTurn.active && (inFlightTurn.activity_kind === 'tool' || inFlightTurn.activity_kind === 'processing')) {
    return true;
  }
  return false;
}

// Toggle sending/working UI state on a chat tab
function setChatSending(tabObj, isSending) {
  if (!tabObj) return;
  tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
  tabObj.sending = Boolean(isSending);
  if (isSending) {
    if (tabObj.session) {
      tabObj.session.state = 1;
      if (Array.isArray(state.sessions)) {
        const match = state.sessions.find(s => s.id === tabObj.session.id || (tabObj.session.native_id && s.native_id === tabObj.session.native_id));
        if (match) match.state = 1;
      }
    }
    if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'inline-flex';
    if (tabObj.chatStatusBadge) tabObj.chatStatusBadge.textContent = '⚡ Working...';
    const hasLiveTurnMsg = Boolean(tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.isConnected);
    const hasLiveActivity = Boolean(tabObj.activeInStreamActivityEl && tabObj.activeInStreamActivityEl.isConnected);
    if (!hasLiveTurnMsg && !hasLiveActivity) {
      if (!hasActiveTurnAssistantThinkingOrBody(tabObj)) {
        showInStreamActivity(tabObj, {
          icon: '💭',
          text: 'Thinking...',
          badge: null,
          phaseKey: 'thinking',
          startedAt: resolveFallbackActivityStartTime(tabObj)
        });
      }
    } else if (hasLiveTurnMsg && hasLiveActivity && tabObj.activeActivityPhaseKey === 'thinking' && !hasRunningActiveTurnTool(tabObj, null)) {
      hideInStreamActivity(tabObj, { preserveTimerState: true });
    } else if (hasLiveActivity) {
      resumeInStreamActivity(tabObj);
    }
    updateComposerButtonState(tabObj);
  } else {
    resetChatComposer(tabObj);
  }
}

// Update composer send button state based on active turn
function updateComposerButtonState(tabObj) {
  if (!tabObj || !tabObj.chatSendBtn) return;
  const isTurnActive = Boolean(tabObj.sending) ||
                       (tabObj.activeTurnMsgEl !== null && tabObj.activeTurnMsgEl !== undefined) ||
                       (tabObj.activeInStreamActivityEl !== null && tabObj.activeInStreamActivityEl !== undefined) ||
                       (tabObj.chatCancelBtn && tabObj.chatCancelBtn.style.display !== 'none');
  if (isTurnActive) {
    if (!tabObj.dispatchingPrompt) {
      tabObj.chatSendBtn.disabled = false;
    }
    if (tabObj.chatSendBtn.dataset.mode !== 'queue') {
      tabObj.chatSendBtn.dataset.mode = 'queue';
      tabObj.chatSendBtn.classList.add('is-queue');
      tabObj.chatSendBtn.title = 'Queue prompt (Enter)';
      tabObj.chatSendBtn.innerHTML = `
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
          <line x1="12" y1="5" x2="12" y2="19"></line>
          <line x1="5" y1="12" x2="19" y2="12"></line>
        </svg>
      `;
    }
    if (tabObj.chatInputEl) {
      const nextPlaceholder = 'Queue a follow-up prompt... (Enter to queue, Shift+Enter for newline)';
      if (tabObj.chatInputEl.placeholder !== nextPlaceholder) {
        tabObj.chatInputEl.placeholder = nextPlaceholder;
      }
    }
  } else {
    if (!tabObj.dispatchingPrompt) {
      tabObj.chatSendBtn.disabled = false;
    }
    if (tabObj.chatSendBtn.dataset.mode !== 'send') {
      tabObj.chatSendBtn.dataset.mode = 'send';
      tabObj.chatSendBtn.classList.remove('is-queue');
      tabObj.chatSendBtn.title = 'Send Prompt (Enter)';
      tabObj.chatSendBtn.innerHTML = SEND_BUTTON_ICON_SVG;
    }
    if (tabObj.chatInputEl) {
      const nextPlaceholder = `Ask ${escapeHtml(formatAgentChatName(tabObj.session ? tabObj.session.agent : null))} anything... (Enter to send, Shift+Enter for newline)`;
      if (tabObj.chatInputEl.placeholder !== nextPlaceholder) {
        tabObj.chatInputEl.placeholder = nextPlaceholder;
      }
    }
  }
}

// Render Prompt Queue box docked above composer
function renderChatQueue(tabObj) {
  if (!tabObj || !tabObj.chatQueueContainer) return;
  const q = tabObj.promptQueue || [];

  if (q.length === 0) {
    if (tabObj.scheduledQueueTimer) {
      clearInterval(tabObj.scheduledQueueTimer);
      tabObj.scheduledQueueTimer = null;
    }
    tabObj.chatQueueContainer.style.display = 'none';
    tabObj.isQueueExpanded = false;
    tabObj.isQueuePaused = false;
    updateComposerButtonState(tabObj);
    return;
  }

  const hasScheduled = q.some(item => item.deliver_at && !isNaN(new Date(item.deliver_at).getTime()));
  if (hasScheduled) {
    if (!tabObj.scheduledQueueTimer) {
      tabObj.scheduledQueueTimer = setInterval(() => {
        if (!tabObj.promptQueue || tabObj.promptQueue.length === 0) {
          clearInterval(tabObj.scheduledQueueTimer);
          tabObj.scheduledQueueTimer = null;
          return;
        }
        renderChatQueue(tabObj);
      }, 15000);
    }
  } else if (tabObj.scheduledQueueTimer) {
    clearInterval(tabObj.scheduledQueueTimer);
    tabObj.scheduledQueueTimer = null;
  }

  tabObj.chatQueueContainer.style.display = 'flex';
  const countText = q.length === 1 ? '1 message queued up' : `${q.length} messages queued up`;
  if (tabObj.chatQueueCountText) {
    if (tabObj.isQueuePaused) {
      tabObj.chatQueueCountText.textContent = `⏸️ Queue paused (${countText})`;
    } else {
      tabObj.chatQueueCountText.textContent = countText;
    }
  }

  if (tabObj.chatQueueResumeBtn) {
    tabObj.chatQueueResumeBtn.style.display = tabObj.isQueuePaused ? 'inline-flex' : 'none';
  }

  if (tabObj.chatQueueChevron) {
    tabObj.chatQueueChevron.textContent = tabObj.isQueueExpanded ? '▴' : '▾';
  }

  if (!tabObj.isQueueExpanded) {
    if (tabObj.chatQueueList) tabObj.chatQueueList.style.display = 'none';
  } else {
    if (tabObj.chatQueueList) {
      tabObj.chatQueueList.style.display = 'flex';
      tabObj.chatQueueList.innerHTML = '';

      q.forEach((item, idx) => {
        const itemEl = document.createElement('div');
        itemEl.className = `chat-queue-item ${item.expanded ? 'expanded' : ''}`;
        itemEl.dataset.id = item.id;

        let scheduledBadgeHtml = '';
        let isFutureScheduled = false;
        if (item.deliver_at) {
          const deliverDate = new Date(item.deliver_at);
          if (!isNaN(deliverDate.getTime())) {
            const now = Date.now();
            const diffMs = deliverDate.getTime() - now;
            const diffMinutes = Math.max(1, Math.round(diffMs / 60000));
            const timeStr = deliverDate.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
            if (diffMs > 0) {
              isFutureScheduled = true;
              scheduledBadgeHtml = `<span class="chat-queue-badge-scheduled" title="Scheduled to deliver at ${escapeHtml(deliverDate.toLocaleString())}">⏳ Sends at ${escapeHtml(timeStr)} (in ${diffMinutes}m)</span>`;
            } else {
              scheduledBadgeHtml = `<span class="chat-queue-badge-scheduled" title="Ready to send">⏳ Sending now...</span>`;
            }
          }
        }

        itemEl.innerHTML = `
          <div class="chat-queue-item-header">
            <span class="chat-queue-item-index">#${idx + 1}</span>
            ${scheduledBadgeHtml}
            <div class="chat-queue-item-preview" title="Click to ${item.expanded ? 'collapse' : 'expand full message'}">
              ${escapeHtml(item.text)}
            </div>
            <div class="chat-queue-item-actions">
              ${isFutureScheduled ? `
                <button class="btn-queue-item-send-now" type="button" title="Send now" aria-label="Send now">
                  ▶ Send Now
                </button>
              ` : ''}
              <button class="btn-queue-item-toggle" type="button" title="${item.expanded ? 'Collapse' : 'Expand'}">
                ${item.expanded ? '▴' : '▾'}
              </button>
              <button class="btn-queue-item-trash" type="button" title="Remove from queue" aria-label="Remove message">
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <polyline points="3 6 5 6 21 6"></polyline>
                  <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"></path>
                  <line x1="10" y1="11" x2="10" y2="17"></line>
                  <line x1="14" y1="11" x2="14" y2="17"></line>
                </svg>
              </button>
            </div>
          </div>
          ${item.expanded ? `
            <div class="chat-queue-item-body">
              <div class="chat-queue-item-full">${escapeHtml(item.text)}</div>
            </div>
          ` : ''}
        `;

        const previewEl = itemEl.querySelector('.chat-queue-item-preview');
        const toggleBtn = itemEl.querySelector('.btn-queue-item-toggle');
        const toggleFn = (e) => {
          e.stopPropagation();
          item.expanded = !item.expanded;
          renderChatQueue(tabObj);
        };
        if (previewEl) previewEl.addEventListener('click', toggleFn);
        if (toggleBtn) toggleBtn.addEventListener('click', toggleFn);

        const sendNowBtn = itemEl.querySelector('.btn-queue-item-send-now');
        if (sendNowBtn) {
          sendNowBtn.addEventListener('click', async (e) => {
            e.stopPropagation();
            sendNowBtn.disabled = true;
            const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
              await fetch(`${baseUrl}/v1/sessions/prompt/queue`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                  session_id: tabObj.session.id,
                  item_id: item.id,
                  action: 'send_now'
                })
              });
              loadChatQueue(tabObj);
            } catch (err) {
              console.error('Failed to trigger send_now for queue item:', err);
            }
          });
        }

        const trashBtn = itemEl.querySelector('.btn-queue-item-trash');
        if (trashBtn) {
          trashBtn.addEventListener('click', async (e) => {
            e.stopPropagation();
            const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
              await fetch(`${baseUrl}/v1/sessions/prompt/queue?session_id=${encodeURIComponent(tabObj.session.id)}&item_id=${encodeURIComponent(item.id)}`, {
                method: 'DELETE'
              });
            } catch (err) {
              console.error('Failed to delete queue item on daemon:', err);
            }
            tabObj.promptQueue = tabObj.promptQueue.filter(p => p.id !== item.id);
            renderChatQueue(tabObj);
          });
        }

        tabObj.chatQueueList.appendChild(itemEl);
      });
    }
  }

  updateComposerButtonState(tabObj);
}

// Render running subagents box directly above prompt composer
function renderSubagentsBar(tabObj) {
  if (!tabObj || !tabObj.chatSubagentsContainer) return;
  const running = (tabObj.runningSubagents || []).filter(s => s.state === 'running');
  if (running.length === 0) {
    tabObj.chatSubagentsContainer.style.display = 'none';
    if (tabObj.chatSubagentsList) tabObj.chatSubagentsList.style.display = 'none';
    return;
  }

  tabObj.chatSubagentsContainer.style.display = 'flex';
  const countText = running.length === 1 ? '1 subagent running...' : `${running.length} subagents running...`;
  if (tabObj.chatSubagentsCountText) {
    tabObj.chatSubagentsCountText.textContent = countText;
  }

  if (tabObj.isSubagentsExpanded) {
    if (tabObj.chatSubagentsList) {
      tabObj.chatSubagentsList.style.display = 'flex';
      tabObj.chatSubagentsList.innerHTML = running.map((sub, idx) => {
        const name = sub.name || sub.role || `Subagent #${idx + 1}`;
        const role = sub.role && sub.role !== name ? sub.role : '';
        const prompt = (sub.prompt || '').trim();
        return `
          <div class="chat-subagent-item">
            <div class="chat-subagent-header">
              <div class="chat-subagent-role">
                <span class="chat-subagents-pulse"></span>
                <span class="chat-subagent-name">${escapeHtml(name)}</span>
                ${role ? `<span class="chat-subagent-badge">${escapeHtml(role)}</span>` : ''}
              </div>
              ${prompt ? `
                <button class="btn-copy-subagent-prompt" title="Copy prompt" type="button" data-prompt="${escapeHtml(prompt)}">
                  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <rect x="9" y="9" width="13" height="13" rx="2" ry="2"></rect>
                    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path>
                  </svg>
                </button>
              ` : ''}
            </div>
            ${prompt ? `<div class="chat-subagent-prompt">${escapeHtml(prompt)}</div>` : ''}
          </div>
        `;
      }).join('');

      tabObj.chatSubagentsList.querySelectorAll('.btn-copy-subagent-prompt').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          const p = btn.getAttribute('data-prompt') || '';
          copyToClipboard(p, btn);
        });
      });
    }
    if (tabObj.chatSubagentsChevron) {
      tabObj.chatSubagentsChevron.style.transform = 'rotate(180deg)';
    }
  } else {
    if (tabObj.chatSubagentsList) {
      tabObj.chatSubagentsList.style.display = 'none';
    }
    if (tabObj.chatSubagentsChevron) {
      tabObj.chatSubagentsChevron.style.transform = 'none';
    }
  }
}

// Fetch running subagents for tabObj
async function fetchRunningSubagents(tabObj) {
  if (!tabObj || !tabObj.session) return;
  const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  const token = getAuthToken();
  let url = `${baseUrl}/v1/sessions/subagents?id=${encodeURIComponent(tabObj.session.id)}`;
  if (token) {
    url += `&token=${encodeURIComponent(token)}`;
  }
  try {
    const res = await fetch(url);
    if (res.ok) {
      const data = await res.json();
      if (Array.isArray(data.subagents)) {
        tabObj.runningSubagents = data.subagents;
        renderSubagentsBar(tabObj);
      }
    }
  } catch (e) {
    // Background fetch ignore
  }
}

// Pop and dispatch the next queued prompt if idle
async function dispatchNextQueuedPrompt(tabObj) {
  if (!tabObj || !tabObj.session) return;
  const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
    await fetch(`${baseUrl}/v1/sessions/prompt/queue/resume?session_id=${encodeURIComponent(tabObj.session.id)}`, {
      method: 'POST'
    });
  } catch (err) {
    console.error('Failed to resume queue dispatch on daemon:', err);
  }
}

function showInStreamActivity(tabObj, opts) {
  showActivityIndicator(tabObj, opts, updateComposerButtonState);
}

function hideInStreamActivity(tabObj, opts) {
  hideActivityIndicator(tabObj, updateComposerButtonState, opts);
}

// Render buffered tool calls into the message tool slot
function renderBufferedToolsIntoSlot(slot, tools) {
  if (!slot || !Array.isArray(tools) || tools.length === 0) return;

  const toolStringList = tools.map(t => t.detail ? `${t.name}: ${t.detail}` : t.name);
  const summaryLabel = getToolGroupSummaryLabel(toolStringList);

  const groupCard = document.createElement('details');
  groupCard.className = 'chat-tool-card chat-tool-group';
  groupCard.open = true;
  groupCard.dataset.toolCalls = JSON.stringify(tools.map(t => ({ name: t.name, detail: t.detail })));
  groupCard.innerHTML = `
    <summary>
      <span class="tool-group-title">${escapeHtml(summaryLabel)}</span>
      <span class="tool-group-pill">${tools.length} ${tools.length === 1 ? 'action' : 'actions'}</span>
    </summary>
    <div class="chat-tool-content chat-tool-group-content">
      <div class="chat-tool-call-list">
        ${tools.map((t, idx) => `
          <div class="chat-tool-call-item ${t.status === 'running' ? 'in-progress' : ''}">
            <div class="chat-tool-call-header">
              <span class="chat-tool-call-idx">#${idx + 1}</span>
              <span class="chat-tool-call-badge">${escapeHtml(t.name)}</span>
              <span class="chat-tool-status">${escapeHtml(t.status || 'done')}</span>
            </div>
            ${t.detail ? `<div class="chat-tool-call-detail"><code>${escapeHtml(t.detail)}</code></div>` : ''}
            ${t.output ? `<div class="chat-tool-output">${escapeHtml(t.output)}</div>` : ''}
          </div>
        `).join('')}
      </div>
    </div>
  `;
  slot.appendChild(groupCard);
}

// Ensure assistant message bubble exists, creating it only when real message content arrives
function ensureActiveAssistantMessage(tabObj) {
  if (!tabObj || !tabObj.chatMessagesEl) return null;
  if (tabObj.activeInStreamActivityEl) {
    hideInStreamActivity(tabObj);
  }
  if (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.isConnected) {
    if (tabObj.activeTurnId && !tabObj.activeTurnMsgEl.dataset.turnId) {
      tabObj.activeTurnMsgEl.dataset.turnId = tabObj.activeTurnId;
    }
    if (!tabObj.activeTurnBuffer && tabObj.activeTurnMsgEl.dataset && tabObj.activeTurnMsgEl.dataset.rawContent) {
      tabObj.activeTurnBuffer = tabObj.activeTurnMsgEl.dataset.rawContent;
    }
    return tabObj.activeTurnMsgEl;
  }
  if (tabObj.activeTurnId) {
    const inFlightAssistants = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg.in-flight');
    for (let i = inFlightAssistants.length - 1; i >= 0; i--) {
      if (inFlightAssistants[i].dataset.turnId === tabObj.activeTurnId) {
        tabObj.activeTurnMsgEl = inFlightAssistants[i];
        if (!tabObj.activeTurnBuffer && inFlightAssistants[i].dataset.rawContent) {
          tabObj.activeTurnBuffer = inFlightAssistants[i].dataset.rawContent;
        }
        return inFlightAssistants[i];
      }
    }
  }
  tabObj.activeTurnMsgEl = null;

  const assistantMsgEl = document.createElement('div');
  assistantMsgEl.className = 'chat-msg assistant-msg in-flight';
  const msgIdx = tabObj.chatMessagesEl ? tabObj.chatMessagesEl.querySelectorAll('.chat-msg').length : 0;
  assistantMsgEl.dataset.msgIndex = String(msgIdx);
  if (tabObj.activeTurnId) {
    assistantMsgEl.dataset.turnId = tabObj.activeTurnId;
  }
  const nowDate = new Date();
  const nowIso = nowDate.toISOString();
  assistantMsgEl.dataset.timestamp = nowIso;
  const { timeStr, fullTimeStr } = formatChatMessageTimeParts(nowDate);
  assistantMsgEl.dataset.rawContent = tabObj.activeTurnBuffer || '';
  assistantMsgEl.innerHTML = `
    <div class="chat-thinking-slot"></div>
    <div class="chat-tools-slot"></div>
    <div class="chat-msg-body markdown-body"><span class="chat-streaming-cursor"></span></div>
    ${buildChatMessageActionsHtml({ timeStr, fullTimeStr, includeSpeech: true })}
  `;

  if (tabObj.activeTurnThinking) {
    const slot = assistantMsgEl.querySelector('.chat-thinking-slot');
    if (slot) {
      const thinkBlock = document.createElement('details');
      thinkBlock.className = 'chat-thinking';
      thinkBlock.open = false;
      thinkBlock.innerHTML = `<summary>💭 Thinking</summary><div class="thinking-text">${escapeHtml(tabObj.activeTurnThinking)}</div>`;
      slot.appendChild(thinkBlock);
      tabObj._pendingThinkingDelta = '';
    }
  }

  if (Array.isArray(tabObj.activeTurnTools) && tabObj.activeTurnTools.length > 0) {
    const slot = assistantMsgEl.querySelector('.chat-tools-slot');
    if (slot) {
      renderBufferedToolsIntoSlot(slot, tabObj.activeTurnTools);
    }
  }
  if (Array.isArray(tabObj.activeTurnChecklist) && tabObj.activeTurnChecklist.length > 0) {
    upsertTurnChecklistCard(assistantMsgEl, tabObj.activeTurnChecklist);
  }

  attachChatMessageListeners(assistantMsgEl, tabObj.activeTurnBuffer || '', tabObj);
  tabObj.chatMessagesEl.appendChild(assistantMsgEl);
  tabObj.activeTurnMsgEl = assistantMsgEl;
  updateComposerButtonState(tabObj);
  scrollChatToBottom(tabObj);

  return assistantMsgEl;
}

// Send Prompt to daemon (/v1/sessions/prompt) or queue if turn is in progress
async function sendChatPrompt(tabObj, forcedPromptText, schedulingOptions) {
  if (!tabObj || !tabObj.chatInputEl) return;
  if (tabObj.dispatchingPrompt) return;
  stopActiveSpeech();
  if (tabObj.chatSuggestedChipsEl) {
    tabObj.chatSuggestedChipsEl.style.display = 'none';
    tabObj.chatSuggestedChipsEl.innerHTML = '';
  }
  let promptText = '';
  if (typeof forcedPromptText === 'string') {
    promptText = forcedPromptText.trim();
  } else {
    promptText = tabObj.chatInputEl.value.trim();
  }

  if (promptText === '/config') {
    toggleChatConfigPopover(tabObj);
    tabObj.chatInputEl.value = '';
    resetPromptInputUndoHistory(tabObj.chatInputEl);
    if (typeof forcedPromptText !== 'string') {
      clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    }
    return;
  }
  if (promptText === '/plan') {
    togglePlanMode(tabObj);
    tabObj.chatInputEl.value = '';
    resetPromptInputUndoHistory(tabObj.chatInputEl);
    if (typeof forcedPromptText !== 'string') {
      clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    }
    return;
  }
  if (promptText === '/clear') {
    tabObj.chatInputEl.value = '';
    resetPromptInputUndoHistory(tabObj.chatInputEl);
    if (typeof forcedPromptText !== 'string') {
      clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    }
    executeClientAction(tabObj, 'clear');
    return;
  }
  if (promptText === '/terminal') {
    tabObj.chatInputEl.value = '';
    resetPromptInputUndoHistory(tabObj.chatInputEl);
    if (typeof forcedPromptText !== 'string') {
      clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    }
    executeClientAction(tabObj, 'terminal');
    return;
  }
  if (promptText === '/handover') {
    tabObj.chatInputEl.value = '';
    resetPromptInputUndoHistory(tabObj.chatInputEl);
    if (typeof forcedPromptText !== 'string') {
      clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    }
    executeClientAction(tabObj, 'handover');
    return;
  }

  const pending = tabObj.pendingAttachments || [];
  if (pending.some(a => a.status === 'uploading')) {
    showUploadToast('Please wait for file upload to finish...', 'info', 2500);
    return;
  }

  const failed = pending.filter(a => a.status === 'error');
  if (failed.length > 0) {
    showUploadToast(`Attachment "${failed[0].filename}" failed to upload. Please remove or retry.`, 'error', 3000);
    return;
  }

  const readyAttachments = pending.filter(a => a.status === 'ready' && a.path);

  if (!promptText && readyAttachments.length === 0) return;

  if (readyAttachments.length === 0 && (promptText.startsWith('!') || promptText.startsWith('/'))) {
    const intercepted = await interceptChatInput(tabObj, promptText);
    if (intercepted) {
      return;
    }
  }

  if (typeof forcedPromptText !== 'string') {
    tabObj.chatInputEl.value = '';
    resetPromptInputUndoHistory(tabObj.chatInputEl);
    clearChatDraft(tabObj.id || (tabObj.session && tabObj.session.id));
    tabObj.chatInputEl.style.height = 'auto';
    tabObj.chatInputEl.focus();
  }

  let daemonPrompt = promptText;
  if (readyAttachments.length > 0) {
    const attachInstructions = readyAttachments.map(att =>
      `[Attached file: "${att.path}"]\nPlease inspect the attached file.`
    ).join('\n\n');
    if (daemonPrompt) {
      daemonPrompt = `${daemonPrompt}\n\n${attachInstructions}`;
    } else {
      daemonPrompt = `Please inspect the attached file(s).\n\n${attachInstructions}`;
    }
  }

  const sentAttachments = [...readyAttachments];
  tabObj.pendingAttachments = [];
  renderPendingAttachments(tabObj);

  if (tabObj._pendingTranscriptFollowup) {
    clearTimeout(tabObj._pendingTranscriptFollowup);
    tabObj._pendingTranscriptFollowup = null;
  }
  if (tabObj._idleReconcileTimer) {
    clearTimeout(tabObj._idleReconcileTimer);
    tabObj._idleReconcileTimer = null;
  }

  // Optimistically append user message immediately to give instant UI feedback
  const optimisticMsgEl = appendChatMessage(tabObj, {
    role: 'user',
    content: promptText || 'Please inspect the attached file(s).',
    rawPrompt: daemonPrompt,
    attachments: sentAttachments,
    inFlight: true,
    timestamp: new Date().toISOString()
  });
  scrollChatToBottom(tabObj, { force: true });

  tabObj.inFlightPrompt = {
    text: normalizePromptText(daemonPrompt),
    el: optimisticMsgEl,
    timestamp: Date.now()
  };

  // Temporarily disable send button during dispatch to prevent double-submitting
  if (tabObj.chatSendBtn) {
    tabObj.chatSendBtn.disabled = true;
  }
  if (typeof forcedPromptText !== 'string' && tabObj.viewMode === 'chat' && tabObj.chatInputEl) {
    tabObj.chatInputEl.focus();
  }

  const hadActiveTurnBeforeDispatch = hasActiveTurnUI(tabObj);
  if (!hadActiveTurnBeforeDispatch) {
    resetActiveTurnState(tabObj);
  }

  connectChatStream(tabObj);
  const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  tabObj.dispatchingPrompt = true;
  try {
    const payload = {
      session_id: tabObj.session.id,
      prompt: daemonPrompt
    };
    if (schedulingOptions && typeof schedulingOptions === 'object') {
      if (typeof schedulingOptions.delay_seconds === 'number') {
        payload.delay_seconds = schedulingOptions.delay_seconds;
      }
      if (typeof schedulingOptions.deliver_at === 'string') {
        payload.deliver_at = schedulingOptions.deliver_at;
      }
    }
    const res = await fetch(`${baseUrl}/v1/sessions/prompt`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    tabObj.dispatchingPrompt = false;

    if (!res.ok) {
      let errMsg = '';
  try {
        const errData = await res.json();
        errMsg = errData.message || errData.error || '';
      } catch (_) {
        errMsg = await res.text().catch(() => '');
      }
      throw new Error(errMsg || `HTTP ${res.status}`);
    }

    const data = await res.json().catch(() => ({}));
    if (data && (data.status === 'queued' || data.status === 'scheduled')) {
      // Prompt queued or scheduled on daemon - remove optimistic bubble from active chat and update queue box.
      // Do not touch active turn buffers or stream activity so ongoing assistant streams continue undisturbed.
      if (optimisticMsgEl && optimisticMsgEl.parentNode) {
        optimisticMsgEl.parentNode.removeChild(optimisticMsgEl);
      }
      tabObj.inFlightPrompt = null;
      loadChatQueue(tabObj);
      updateComposerButtonState(tabObj);
      return;
    }

    // If a terminal SSE done/error event already resolved this turn while fetch was in flight, do not re-enter working state.
    if (!hadActiveTurnBeforeDispatch && (!tabObj.inFlightPrompt || tabObj.inFlightPrompt.el !== optimisticMsgEl)) {
      updateComposerButtonState(tabObj);
      return;
    }

    // Prompt accepted for immediate execution (running/sent):
    // Only reset turn buffers if a previous turn was active when dispatch began and no new stream events arrived yet
    tabObj._lastPromptDispatchedAt = Date.now();
    if (hadActiveTurnBeforeDispatch && !tabObj.activeTurnMsgEl && !tabObj.activeTurnBuffer) {
      resetActiveTurnState(tabObj);
    }
    setChatSending(tabObj, true);

    // Retain tabObj.inFlightPrompt so turn_start can claim it.
    // Safety cleanup after 15s in case turn_start is never emitted by this agent.
    setTimeout(() => {
      if (tabObj.inFlightPrompt && tabObj.inFlightPrompt.el === optimisticMsgEl) {
        if (optimisticMsgEl) delete optimisticMsgEl.dataset.inFlight;
        if (!tabObj.sending && !isSessionWorking(tabObj.session)) {
          tabObj.inFlightPrompt = null;
        }
      }
    }, 15000);
  } catch (err) {
    tabObj.dispatchingPrompt = false;
    tabObj._lastPromptDispatchedAt = 0;
    console.error('Failed to dispatch prompt:', err);
    if (!tabObj.activeTurnMsgEl) {
      hideInStreamActivity(tabObj);
    }
    tabObj.inFlightPrompt = null;
    if (optimisticMsgEl) {
      delete optimisticMsgEl.dataset.inFlight;
      optimisticMsgEl.classList.add('prompt-error');
    }
    const errEl = document.createElement('div');
    errEl.className = 'chat-msg assistant-msg';
    errEl.innerHTML = `
      <div class="chat-msg-body markdown-body">
        <span style="color: var(--accent-red);">⚠️ Error sending prompt: ${escapeHtml(err.message)}</span>
      </div>
    `;
    tabObj.chatMessagesEl.appendChild(errEl);
    scrollChatToBottom(tabObj);
    setChatSending(tabObj, false);
    if (typeof forcedPromptText !== 'string' &&
        tabObj.chatInputEl &&
        !tabObj.chatInputEl.value.trim() &&
        (!tabObj.pendingAttachments || tabObj.pendingAttachments.length === 0)) {
      tabObj.chatInputEl.value = promptText;
      resizePromptInput(tabObj.chatInputEl);
      tabObj.pendingAttachments = [...sentAttachments];
      renderPendingAttachments(tabObj);
      saveChatDraft(
        tabObj.id || (tabObj.session && tabObj.session.id),
        tabObj.chatInputEl.value,
        tabObj.pendingAttachments
      );
      updateComposerButtonState(tabObj);
    }
  }
}

function clearChatRafHandle(id) {
  if (!id) return;
  if (typeof window !== 'undefined' && typeof window.cancelAnimationFrame === 'function') {
    window.cancelAnimationFrame(id);
    return;
  }
  clearTimeout(id);
}

function clearTabChatTimers(tabObj) {
  if (!tabObj) return;
  if (tabObj.scheduledQueueTimer) {
    clearInterval(tabObj.scheduledQueueTimer);
  }
  tabObj.scheduledQueueTimer = null;
  clearChatRafHandle(tabObj._streamRenderRafId);
  tabObj._streamRenderRafId = null;
  if (tabObj._streamRenderTimerId) {
    clearTimeout(tabObj._streamRenderTimerId);
  }
  tabObj._streamRenderTimerId = null;
  clearChatRafHandle(tabObj._thoughtRenderRafId);
  tabObj._thoughtRenderRafId = null;
  if (tabObj._thoughtRenderTimerId) {
    clearTimeout(tabObj._thoughtRenderTimerId);
  }
  tabObj._thoughtRenderTimerId = null;
  if (tabObj._syncIndicatorTimer) {
    clearTimeout(tabObj._syncIndicatorTimer);
  }
  tabObj._syncIndicatorTimer = null;
}

function disconnectChatStream(tabObj) {
  if (!tabObj) return;
  tabObj._lastPromptDispatchedAt = 0;
  if (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.isConnected) {
    if (tabObj._pendingThinkingDelta) {
      flushActiveTurnThinkingRender(tabObj);
    }
    if (tabObj._streamRenderTimerId || tabObj._streamRenderRafId) {
      flushActiveTurnStreamRender(tabObj, { streaming: true });
    }
  }
  clearTabChatTimers(tabObj);
  if (tabObj.chatReconnectTimer) {
    clearTimeout(tabObj.chatReconnectTimer);
    tabObj.chatReconnectTimer = null;
  }
  if (tabObj._pendingTranscriptFollowup) {
    clearTimeout(tabObj._pendingTranscriptFollowup);
    tabObj._pendingTranscriptFollowup = null;
  }
  if (tabObj._idleReconcileTimer) {
    clearTimeout(tabObj._idleReconcileTimer);
    tabObj._idleReconcileTimer = null;
  }
  if (tabObj.chatEventSource) {
  try {
      tabObj.chatEventSource.close();
    } catch (e) {}
    tabObj.chatEventSource = null;
  }
  tabObj.chatStreamSessionId = null;
  pauseInStreamActivity(tabObj);
}

// Connect SSE for active session turn events (headless sessions only)
function connectChatStream(tabObj) {
  if (!tabObj || !tabObj.session) return;
  // Terminal/tmux sessions stream via WebSocket PTY, not headless SSE stream
  if (tabObj.session.engine_type !== 'headless') {
    return;
  }
  // Only connect if currently in chat view mode
  if (tabObj.viewMode !== 'chat') {
    return;
  }
  // Only connect if the tab is active
  if (tabObj.tabEl && !tabObj.tabEl.classList.contains('active')) {
    return;
  }
  const sessionId = tabObj.session.id;
  if (tabObj.chatEventSource && tabObj.chatEventSource.readyState !== EventSource.CLOSED) {
    if (tabObj.chatStreamSessionId === sessionId) {
      return;
    }
  try {
      tabObj.chatEventSource.close();
    } catch (e) {}
    tabObj.chatEventSource = null;
    tabObj.chatStreamSessionId = null;
  }
  if (tabObj.chatReconnectTimer) {
    clearTimeout(tabObj.chatReconnectTimer);
    tabObj.chatReconnectTimer = null;
  }

  const baseUrl = getSessionBaseUrl(sessionId, tabObj.session);
  const token = getAuthToken();
  let sseUrl = `${baseUrl}/v1/sessions/chat/stream?session_id=${encodeURIComponent(sessionId)}`;
  if (token) {
    sseUrl += `&token=${encodeURIComponent(token)}`;
  }
  if (tabObj.activeTurnId && typeof tabObj.lastStreamSeq === 'number' && tabObj.lastStreamSeq > 0) {
    sseUrl += `&turn_id=${encodeURIComponent(tabObj.activeTurnId)}&after_seq=${encodeURIComponent(tabObj.lastStreamSeq)}`;
  }

  try {
    const es = new EventSource(sseUrl);
    tabObj.chatEventSource = es;
    tabObj.chatStreamSessionId = sessionId;

    es.onmessage = (event) => {
      if (!event.data) return;
  try {
        const evt = JSON.parse(event.data);
        handleChatStreamEvent(tabObj, evt);
      } catch (e) {
        console.warn('Failed to parse SSE event data:', e);
      }
    };
    es.onerror = () => {
      if (es.readyState === EventSource.CLOSED || tabObj.chatEventSource === es) {
  try { es.close(); } catch (e) {}
        if (tabObj.chatEventSource === es) {
          tabObj.chatEventSource = null;
          tabObj.chatStreamSessionId = null;
        }
      }
      if (tabObj.chatReconnectTimer) {
        clearTimeout(tabObj.chatReconnectTimer);
      }
      // If the tab is still open in state.openTabs, reconcile state and schedule a reconnect
      if (state.openTabs && state.openTabs.has(tabObj.id)) {
        tabObj.chatReconnectTimer = setTimeout(async () => {
          tabObj.chatReconnectTimer = null;
          if (!state.openTabs || !state.openTabs.has(tabObj.id)) return;
          if (!tabObj.tabEl || !tabObj.tabEl.classList.contains('active') || tabObj.viewMode !== 'chat') return;
          const sessMatch = state.sessions.find(s => s.id === tabObj.session.id || (tabObj.session.native_id && s.native_id === tabObj.session.native_id));
          const currentSess = sessMatch || tabObj.session;
          if (currentSess && !isSessionWorking(currentSess) && hasActiveTurnUI(tabObj)) {
            setChatSending(tabObj, false);
            loadChatTranscript(tabObj);
            loadChatQueue(tabObj);
          }
          if (currentSess && currentSess.engine_type === 'headless') {
            connectChatStream(tabObj);
          }
        }, 1500);
      }
    };
  } catch (e) {
    console.error('Failed to open EventSource:', e);
  }
}

const STREAM_RENDER_THROTTLE_MS = 100;
const THOUGHT_RENDER_THROTTLE_MS = 80;

function flushActiveTurnStreamRender(tabObj, options = {}) {
  if (!tabObj) return;
  if (tabObj._streamRenderTimerId) {
    clearTimeout(tabObj._streamRenderTimerId);
    tabObj._streamRenderTimerId = null;
  }
  if (tabObj._streamRenderRafId) {
    clearChatRafHandle(tabObj._streamRenderRafId);
    tabObj._streamRenderRafId = null;
  }
  tabObj._lastStreamRenderAt = Date.now();
  const isStreaming = Boolean(options && options.streaming && !options.final);
  const currentMsgEl = tabObj.activeTurnMsgEl || (tabObj.chatMessagesEl ? tabObj.chatMessagesEl.querySelector('.chat-msg.assistant-msg.in-flight') : null);
  if (!currentMsgEl) return;
  currentMsgEl.dataset.rawContent = tabObj.activeTurnBuffer || '';
  const bodyEl = currentMsgEl.querySelector('.chat-msg-body');
  if (bodyEl && tabObj.activeTurnBuffer !== undefined) {
    const html = renderMarkdown(tabObj.activeTurnBuffer);
    bodyEl.innerHTML = html + '<span class="chat-streaming-cursor"></span>';
    if (!isStreaming && tabObj.session) {
      linkifyChatFiles(bodyEl, tabObj.session);
    }
    attachCodeBlockCopyButtons(bodyEl, { skipMermaid: true });
    if (tabObj.activeTurnBuffer) {
      const hasMermaid = !isStreaming || /```mermaid/i.test(tabObj.activeTurnBuffer);
      if (hasMermaid) {
        const fenceCount = (tabObj.activeTurnBuffer.match(/```/g) || []).length;
        if (fenceCount >= 2) {
          renderMermaidDiagrams(bodyEl, copyTextToClipboard, { cacheOnly: fenceCount % 2 !== 0 });
        }
      }
    }
  }
  scrollChatToBottom(tabObj);
}

function scheduleActiveTurnStreamRender(tabObj) {
  if (!tabObj) return;
  if (typeof window === 'undefined' || typeof window.requestAnimationFrame !== 'function') {
    flushActiveTurnStreamRender(tabObj, { streaming: true });
    return;
  }
  if (tabObj._streamRenderRafId || tabObj._streamRenderTimerId) return;
  const elapsed = Date.now() - (tabObj._lastStreamRenderAt || 0);
  const remaining = STREAM_RENDER_THROTTLE_MS - elapsed;
  const enqueueRaf = () => {
    if (tabObj._streamRenderRafId) return;
    tabObj._streamRenderRafId = window.requestAnimationFrame(() => {
      tabObj._streamRenderRafId = null;
      flushActiveTurnStreamRender(tabObj, { streaming: true });
    });
  };
  if (remaining <= 0) {
    enqueueRaf();
  } else {
    tabObj._streamRenderTimerId = setTimeout(() => {
      tabObj._streamRenderTimerId = null;
      enqueueRaf();
    }, remaining);
  }
}

function appendTextIncremental(el, text) {
  if (!el || !text) return;
  const last = el.lastChild;
  if (last && last.nodeType === 3 && typeof last.appendData === 'function') {
    last.appendData(text);
    return;
  }
  if (typeof document !== 'undefined' && typeof document.createTextNode === 'function') {
    el.appendChild(document.createTextNode(text));
    return;
  }
  el.textContent += text;
}

function flushActiveTurnThinkingRender(tabObj) {
  if (!tabObj) return;
  if (tabObj._thoughtRenderTimerId) {
    clearTimeout(tabObj._thoughtRenderTimerId);
    tabObj._thoughtRenderTimerId = null;
  }
  if (tabObj._thoughtRenderRafId) {
    clearChatRafHandle(tabObj._thoughtRenderRafId);
    tabObj._thoughtRenderRafId = null;
  }
  const delta = tabObj._pendingThinkingDelta;
  if (!delta) return;
  tabObj._lastThoughtRenderAt = Date.now();
  if (!tabObj.activeTurnMsgEl) return;
  const slot = tabObj.activeTurnMsgEl.querySelector('.chat-thinking-slot');
  if (!slot) return;
  tabObj._pendingThinkingDelta = '';
  let thinkBlock = slot.querySelector('.chat-thinking');
  if (!thinkBlock) {
    thinkBlock = document.createElement('details');
    thinkBlock.className = 'chat-thinking';
    thinkBlock.open = true;
    thinkBlock.innerHTML = `<summary>💭 Thinking...</summary><div class="thinking-text"></div>`;
    slot.appendChild(thinkBlock);
  }
  const thinkText = thinkBlock.querySelector('.thinking-text');
  if (thinkText) {
    appendTextIncremental(thinkText, delta);
  }
  scrollChatToBottom(tabObj);
}

function scheduleActiveTurnThinkingRender(tabObj) {
  if (!tabObj) return;
  if (typeof window === 'undefined' || typeof window.requestAnimationFrame !== 'function') {
    flushActiveTurnThinkingRender(tabObj);
    return;
  }
  if (tabObj._thoughtRenderRafId || tabObj._thoughtRenderTimerId) return;
  const elapsed = Date.now() - (tabObj._lastThoughtRenderAt || 0);
  const remaining = THOUGHT_RENDER_THROTTLE_MS - elapsed;
  const enqueueRaf = () => {
    if (tabObj._thoughtRenderRafId) return;
    tabObj._thoughtRenderRafId = window.requestAnimationFrame(() => {
      tabObj._thoughtRenderRafId = null;
      flushActiveTurnThinkingRender(tabObj);
    });
  };
  if (remaining <= 0) {
    enqueueRaf();
  } else {
    tabObj._thoughtRenderTimerId = setTimeout(() => {
      tabObj._thoughtRenderTimerId = null;
      enqueueRaf();
    }, remaining);
  }
}

function applyLiveChecklistEvent(tabObj, activeMsg, evt) {
  if (!tabObj || !evt) return;
  const cleared = Boolean(evt.checklist_cleared || (Array.isArray(evt.checklist) && evt.checklist.length === 0));
  if (cleared) {
    if (activeMsg) upsertTurnChecklistCard(activeMsg, []);
    tabObj.activeTurnChecklist = null;
    tabObj.activeTurnChecklistCleared = true;
    syncSessionProgressPanel(tabObj, []);
    return;
  }
  if (Array.isArray(evt.checklist) && evt.checklist.length > 0) {
    const normalized = normalizeChecklistItems(evt.checklist);
    tabObj.activeTurnChecklist = normalized;
    tabObj.activeTurnChecklistCleared = false;
    if (activeMsg) upsertTurnChecklistCard(activeMsg, normalized);
    syncSessionProgressPanel(tabObj, normalized);
  }
}

function finalizeActiveInFlightBubbleForBlock(tabObj) {
  if (!tabObj) return;
  const activeMsg = tabObj.activeTurnMsgEl ||
    (tabObj.chatMessagesEl ? tabObj.chatMessagesEl.querySelector('.chat-msg.assistant-msg.in-flight') : null);
  if (activeMsg && !tabObj.activeTurnBuffer && activeMsg.dataset && activeMsg.dataset.rawContent) {
    tabObj.activeTurnBuffer = activeMsg.dataset.rawContent;
  }
  flushActiveTurnThinkingRender(tabObj);
  flushActiveTurnStreamRender(tabObj, { final: true });
  if (activeMsg) {
    const groupCard = activeMsg.querySelector('.chat-tool-group');
    if (groupCard) {
      groupCard.open = false;
      let toolList = [];
  try {
        toolList = JSON.parse(groupCard.dataset.toolCalls || '[]');
      } catch (_) {}
      const label = getToolGroupSummaryLabel(toolList.map(t => t.detail ? `${t.name}: ${t.detail}` : t.name));
      const summaryTitle = groupCard.querySelector('.tool-group-title');
      if (summaryTitle) summaryTitle.textContent = label;
      groupCard.querySelectorAll('.chat-tool-call-item.in-progress').forEach(item => {
        item.classList.remove('in-progress');
        const statusEl = item.querySelector('.chat-tool-status');
        if (statusEl) statusEl.textContent = 'waiting';
      });
    }
    activeMsg.classList.remove('in-flight');
    activeMsg.querySelectorAll('.chat-streaming-cursor').forEach(c => c.remove());
    attachCodeBlockCopyButtons(activeMsg);
    attachChatMessageListeners(activeMsg, tabObj.activeTurnBuffer || activeMsg.dataset.rawContent || '', tabObj);
    linkifyChatFiles(activeMsg, tabObj.session);
  }
  resetActiveTurnState(tabObj);
}

// Handle stream event from SSE
function handleChatStreamEvent(tabObj, evt) {
  if (!tabObj || !tabObj.chatMessagesEl || !evt) return;
  if (evt.type === 'session_init') return;

  if (evt.turn_id) {
    const evtSeq = (typeof evt.seq === 'number' && evt.seq > 0) ? evt.seq : 0;
    if (tabObj.activeTurnId === evt.turn_id) {
      if (evtSeq > 0 && evtSeq <= (tabObj.lastStreamSeq || 0)) {
        return;
      }
      if (evtSeq > (tabObj.lastStreamSeq || 0)) {
        tabObj.lastStreamSeq = evtSeq;
      }
    } else {
      if (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.dataset.turnId && tabObj.activeTurnMsgEl.dataset.turnId !== evt.turn_id) {
        tabObj.activeTurnMsgEl.classList.remove('in-flight');
        const staleCursor = tabObj.activeTurnMsgEl.querySelector('.chat-streaming-cursor');
        if (staleCursor) staleCursor.remove();
        resetActiveTurnState(tabObj);
      }
      tabObj.activeActivityPhaseKey = null;
      tabObj.activeActivityStartTime = 0;
      tabObj.activeActivityStartTimeSource = null;
      tabObj.daemonActivityStartedAt = null;
      tabObj.activeTurnId = evt.turn_id;
      tabObj.lastStreamSeq = evtSeq;
    }
  }

  if (!tabObj.activeTurnMsgEl || !tabObj.activeTurnMsgEl.isConnected) {
    const expectedTurnId = evt.turn_id || tabObj.activeTurnId || '';
    const inFlightNodes = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg.in-flight');
    let existingInFlight = null;
    for (let i = inFlightNodes.length - 1; i >= 0; i--) {
      const node = inFlightNodes[i];
      const nodeTurnId = node.dataset && node.dataset.turnId;
      if (expectedTurnId && nodeTurnId && nodeTurnId !== expectedTurnId) {
        continue;
      }
      existingInFlight = node;
      break;
    }
    tabObj.activeTurnMsgEl = existingInFlight || null;
    if (existingInFlight && !tabObj.activeTurnBuffer && existingInFlight.dataset && existingInFlight.dataset.rawContent) {
      tabObj.activeTurnBuffer = existingInFlight.dataset.rawContent;
    }
  }

  switch (evt.type) {
    case 'interactive_block': {
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
      finalizeActiveInFlightBubbleForBlock(tabObj);
      tabObj.inFlightPrompt = null;
      if (evt.blocked) {
        if (!tabObj.session) tabObj.session = {};
        tabObj.session.blocked = evt.blocked;
        tabObj.session.state = 2;
        syncSessionStateEntry(tabObj.session);
        updateStatusPills(tabObj);
      }
      tabObj.sending = false;
      setChatSending(tabObj, false);
      updateComposerButtonState(tabObj);
      if (evt.blocked) {
        renderInteractiveBlockCard(tabObj, evt.blocked, evt.tool_name);
      }
      break;
    }

    case 'control_resolved': {
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
      tabObj.chatMessagesEl?.querySelectorAll('.chat-interactive-card:not(.answered)').forEach(card => card.remove());
      if (!tabObj.session) tabObj.session = {};
      tabObj.session.blocked = null;
      tabObj.session.state = 1;
      syncSessionStateEntry(tabObj.session);
      updateStatusPills(tabObj);
      setChatSending(tabObj, true);
      break;
    }

    case 'auth_complete': {
      const existingAuthCard = tabObj.chatMessagesEl?.querySelector('.card-auth');
      if (existingAuthCard) existingAuthCard.remove();
      if (tabObj.session) {
        tabObj.session.blocked = null;
        if (tabObj.session.state === 2) tabObj.session.state = 3;
      }
      const mcpSec = tabObj.chatConfigPopover?.querySelector('.config-mcp-status-section');
      if (mcpSec && tabObj.chatConfigPopover?.style.display !== 'none') {
        mountMCPStatus(mcpSec, tabObj.session?.id, tabObj, { submenu: true });
      }
      break;
    }

    case 'queue_update':
      tabObj.promptQueue = Array.isArray(evt.queue_items) ? evt.queue_items : [];
      tabObj.isQueuePaused = !!evt.queue_paused;
      renderChatQueue(tabObj);
      break;

    case 'subagents_update':
      if (Array.isArray(evt.subagents)) {
        tabObj.runningSubagents = evt.subagents;
        renderSubagentsBar(tabObj);
      }
      break;

    case 'turn_start':
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
      tabObj._lastPromptDispatchedAt = 0;
      if (tabObj._idleReconcileTimer) {
        clearTimeout(tabObj._idleReconcileTimer);
        tabObj._idleReconcileTimer = null;
      }
      tabObj.lastCompletedTurn = null;
      if (evt.text) {
        const evtNorm = normalizePromptText(evt.text);
        const evtTime = evt.timestamp ? new Date(evt.timestamp).getTime() : NaN;
        let isAlreadyRendered = false;

        if (evt.turn_id) {
          const userMsgsByTurn = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.user-msg');
          for (let i = userMsgsByTurn.length - 1; i >= 0; i--) {
            if (userMsgsByTurn[i].dataset.turnId === evt.turn_id) {
              isAlreadyRendered = true;
              delete userMsgsByTurn[i].dataset.inFlight;
              tabObj.inFlightPrompt = {
                text: evtNorm,
                el: userMsgsByTurn[i],
                turnId: evt.turn_id,
                timestamp: !isNaN(evtTime) ? evtTime : Date.now()
              };
              break;
            }
          }
        }

        // 1. Match against currently in-flight client prompt
        if (!isAlreadyRendered && tabObj.inFlightPrompt && tabObj.inFlightPrompt.el && tabObj.inFlightPrompt.el.parentNode === tabObj.chatMessagesEl) {
          const inFlightNorm = tabObj.inFlightPrompt.text;
          if (promptsMatchForTurn(inFlightNorm, evtNorm)) {
            isAlreadyRendered = true;
            delete tabObj.inFlightPrompt.el.dataset.inFlight;
            if (evt.turn_id) {
              tabObj.inFlightPrompt.turnId = evt.turn_id;
              tabObj.inFlightPrompt.el.dataset.turnId = evt.turn_id;
            }
            tabObj.inFlightPrompt.text = evtNorm;
            if (!isNaN(evtTime)) {
              tabObj.inFlightPrompt.timestamp = evtTime;
            }
          }
        }

        // 2. Check DOM for matching user message bubble (only the last user message)
        if (!isAlreadyRendered) {
          const userMsgs = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.user-msg');
          if (userMsgs.length > 0) {
            const lastMsg = userMsgs[userMsgs.length - 1];
            const isUnconfirmed = lastMsg.dataset.inFlight === 'true';
            const raw = normalizePromptText(lastMsg.dataset.rawPrompt || '');
            const uBody = lastMsg.querySelector('.chat-msg-body');
            const bodyText = normalizePromptText(uBody ? uBody.textContent : '');
            const lastMsgTime = lastMsg.dataset.timestamp ? new Date(lastMsg.dataset.timestamp).getTime() : NaN;

            let hasCompletedAssistantAfter = false;
            let sib = lastMsg.nextElementSibling;
            while (sib) {
              if (sib.classList.contains('assistant-msg') && !sib.classList.contains('in-flight')) {
                const sibTime = sib.dataset.timestamp ? new Date(sib.dataset.timestamp).getTime() : NaN;
                const belongsToActiveTurn = !isNaN(evtTime) && (
                  (!isNaN(sibTime) && sibTime >= (evtTime - 5000)) ||
                  (!isNaN(lastMsgTime) && lastMsgTime >= (evtTime - 5000))
                );
                if (!belongsToActiveTurn) {
                  hasCompletedAssistantAfter = true;
                  break;
                }
              }
              sib = sib.nextElementSibling;
            }

            const textMatches = promptsMatchForTurn(raw, evtNorm) || promptsMatchForTurn(bodyText, evtNorm);
            const resolvedTs = !isNaN(evtTime)
              ? evtTime
              : (!isNaN(lastMsgTime) ? lastMsgTime : (tabObj.inFlightPrompt ? tabObj.inFlightPrompt.timestamp : Date.now()));

            if (isUnconfirmed) {
              if (textMatches) {
                isAlreadyRendered = true;
                delete lastMsg.dataset.inFlight;
                if (evt.turn_id) lastMsg.dataset.turnId = evt.turn_id;
                tabObj.inFlightPrompt = {
                  text: evtNorm,
                  el: lastMsg,
                  turnId: evt.turn_id || null,
                  timestamp: resolvedTs
                };
              }
            } else {
              if (textMatches && !hasCompletedAssistantAfter) {
                isAlreadyRendered = true;
                if (evt.turn_id) lastMsg.dataset.turnId = evt.turn_id;
                tabObj.inFlightPrompt = {
                  text: evtNorm,
                  el: lastMsg,
                  turnId: evt.turn_id || null,
                  timestamp: resolvedTs
                };
              }
            }
          }
        }

        if (!isAlreadyRendered) {
          const newMsgEl = appendChatMessage(tabObj, {
            role: 'user',
            content: evt.text,
            rawPrompt: evt.text,
            turn_id: evt.turn_id || undefined,
            timestamp: evt.timestamp || new Date().toISOString()
          });
          if (tabObj.activeInStreamActivityEl && tabObj.activeInStreamActivityEl.parentNode === tabObj.chatMessagesEl) {
            tabObj.chatMessagesEl.insertBefore(newMsgEl, tabObj.activeInStreamActivityEl);
          } else if (tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.parentNode === tabObj.chatMessagesEl) {
            tabObj.chatMessagesEl.insertBefore(newMsgEl, tabObj.activeTurnMsgEl);
          }
          tabObj.inFlightPrompt = {
            text: evtNorm,
            el: newMsgEl,
            turnId: evt.turn_id || null,
            timestamp: !isNaN(evtTime) ? evtTime : Date.now()
          };
        }
      }
      if (evt.timestamp) tabObj.daemonActivityStartedAt = evt.timestamp;
      setChatSending(tabObj, true);
      break;

    case 'text_delta': {
      const incoming = evt.text || '';
      if (incoming) {
        tabObj.sending = true;
        if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'inline-flex';
        if (tabObj.chatStatusBadge) tabObj.chatStatusBadge.textContent = '⚡ Working...';
        const currentMsgEl = ensureActiveAssistantMessage(tabObj);
        if (currentMsgEl) {
          if (tabObj._pendingThinkingDelta) {
            flushActiveTurnThinkingRender(tabObj);
          }
          tabObj.activeTurnBuffer = (tabObj.activeTurnBuffer || '') + incoming;
          scheduleActiveTurnStreamRender(tabObj);
        }
      }
      break;
    }

    case 'thought_delta':
      if (evt.thinking) {
        tabObj.sending = true;
        if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'inline-flex';
        if (tabObj.chatStatusBadge) tabObj.chatStatusBadge.textContent = '⚡ Working...';
        tabObj.activeTurnThinking = (tabObj.activeTurnThinking || '') + evt.thinking;
        if (tabObj.activeTurnMsgEl) {
          if (tabObj.activeInStreamActivityEl && tabObj.activeActivityPhaseKey === 'thinking') {
            hideInStreamActivity(tabObj, { preserveTimerState: true });
          }
          tabObj._pendingThinkingDelta = (tabObj._pendingThinkingDelta || '') + evt.thinking;
          scheduleActiveTurnThinkingRender(tabObj);
        } else {
          const alreadyShowingThinking =
            tabObj.activeActivityPhaseKey === 'thinking' &&
            tabObj.activeInStreamActivityEl &&
            tabObj.activeInStreamActivityEl.isConnected &&
            !(tabObj.activeActivityStartTimeSource === 'client_fallback' && evt.timestamp);
          if (!alreadyShowingThinking) {
            showInStreamActivity(tabObj, {
              icon: '💭',
              text: 'Thinking...',
              badge: null,
              phaseKey: 'thinking',
              startedAt: evt.timestamp || resolveFallbackActivityStartTime(tabObj)
            });
          }
        }
      }
      break;

    case 'tool_start': {
      flushActiveTurnThinkingRender(tabObj);
      flushActiveTurnStreamRender(tabObj, { final: true });
      tabObj.sending = true;
      if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'inline-flex';
      if (tabObj.chatStatusBadge) tabObj.chatStatusBadge.textContent = '⚡ Working...';

      const activeMsg = tabObj.activeTurnMsgEl || ensureActiveAssistantMessage(tabObj);
      if (tabObj._pendingThinkingDelta) {
        flushActiveTurnThinkingRender(tabObj);
      }
      tabObj.activeTurnTools = tabObj.activeTurnTools || [];

      const resolvedTool = resolveToolDisplay(evt.tool_name, evt.tool_input);

      tabObj.activeTurnTools.push({
        name: resolvedTool.name,
        rawName: evt.tool_name || 'tool',
        detail: resolvedTool.detail,
        status: 'running',
        output: ''
      });

      applyLiveChecklistEvent(tabObj, activeMsg, evt);

      if (activeMsg && evt.tool_name) {
        const slot = activeMsg.querySelector('.chat-tools-slot');
        if (slot) {
          let groupCard = slot.querySelector('.chat-tool-group');
          if (!groupCard) {
            groupCard = document.createElement('details');
            groupCard.className = 'chat-tool-card chat-tool-group';
            groupCard.open = true;
            groupCard.dataset.toolCalls = JSON.stringify([]);
            groupCard.innerHTML = `
              <summary>
                <span class="tool-group-title">⚡ ${escapeHtml(resolvedTool.name)}: running...</span>
                <span class="tool-group-pill">1 action</span>
              </summary>
              <div class="chat-tool-content chat-tool-group-content">
                <div class="chat-tool-call-list"></div>
              </div>
            `;
            slot.appendChild(groupCard);
          }

          let toolList = [];
  try {
            toolList = JSON.parse(groupCard.dataset.toolCalls || '[]');
          } catch (_) {}

          toolList.push({ name: resolvedTool.name, detail: resolvedTool.detail });
          groupCard.dataset.toolCalls = JSON.stringify(toolList);

          const summaryTitle = groupCard.querySelector('.tool-group-title');
          const summaryPill = groupCard.querySelector('.tool-group-pill');
          const label = getToolGroupSummaryLabel(toolList.map(t => t.detail ? `${t.name}: ${t.detail}` : t.name));
          if (summaryTitle) summaryTitle.textContent = `${label} (running...)`;
          if (summaryPill) summaryPill.textContent = `${toolList.length} ${toolList.length === 1 ? 'action' : 'actions'}`;

          const listEl = groupCard.querySelector('.chat-tool-call-list');
          if (listEl) {
            const itemEl = document.createElement('div');
            itemEl.className = 'chat-tool-call-item in-progress';
            itemEl.innerHTML = `
              <div class="chat-tool-call-header">
                <span class="chat-tool-call-idx">#${toolList.length}</span>
                <span class="chat-tool-call-badge">${escapeHtml(resolvedTool.name)}</span>
                <span class="chat-tool-status">running...</span>
              </div>
              ${resolvedTool.detail ? `<div class="chat-tool-call-detail"><code>${escapeHtml(resolvedTool.detail)}</code></div>` : ''}
            `;
            listEl.appendChild(itemEl);
          }
          scrollChatToBottom(tabObj);
        }
      }

      // Always show/update in-stream activity for the active tool
      const activity = formatToolActivity(evt.tool_name, evt.tool_input);
      showInStreamActivity(tabObj, {
        ...activity,
        phaseKey: `tool:${evt.seq || evt.tool_name || Date.now()}`,
        startedAt: evt.timestamp
      });

      const isSubagentTool = (name) =>
        name === 'Agent' || name === 'Task' || name === 'invoke_subagent' || (typeof name === 'string' && name.startsWith('Task:'));
      if (isSubagentTool(evt.tool_name)) {
        let promptText = '';
        if (evt.tool_input && typeof evt.tool_input === 'object') {
          promptText = evt.tool_input.prompt || evt.tool_input.description || '';
        } else if (typeof evt.tool_input === 'string') {
          promptText = evt.tool_input;
        }
        const sub = {
          id: 'sub-' + Date.now(),
          name: evt.tool_name,
          prompt: promptText,
          state: 'running'
        };
        tabObj.runningSubagents = tabObj.runningSubagents || [];
        tabObj.runningSubagents.push(sub);
        renderSubagentsBar(tabObj);
      }
      break;
    }

    case 'checklist_update': {
      flushActiveTurnThinkingRender(tabObj);
      flushActiveTurnStreamRender(tabObj, { final: true });
      tabObj.sending = true;
      if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'inline-flex';
      if (tabObj.chatStatusBadge) tabObj.chatStatusBadge.textContent = '⚡ Working...';
      const activeMsg = tabObj.activeTurnMsgEl || ensureActiveAssistantMessage(tabObj);
      applyLiveChecklistEvent(tabObj, activeMsg, evt);
      if (activeMsg) scrollChatToBottom(tabObj);
      break;
    }

    case 'tool_result': {
      tabObj.sending = true;
      if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'inline-flex';
      if (tabObj.chatStatusBadge) tabObj.chatStatusBadge.textContent = '⚡ Working...';
      tabObj.activeTurnTools = tabObj.activeTurnTools || [];
      const lastTool = tabObj.activeTurnTools.length > 0 ? tabObj.activeTurnTools[tabObj.activeTurnTools.length - 1] : null;
      if (lastTool) {
        lastTool.status = evt.is_error ? 'error' : 'done';
        lastTool.output = evt.tool_output || '';
      }

      const rawToolName = evt.tool_name || (lastTool ? (lastTool.rawName || lastTool.name) : '');
      const resolvedResult = resolveToolDisplay(rawToolName, evt.tool_input);

      const isSubagentToolResult =
        rawToolName === 'Agent' || rawToolName === 'Task' || rawToolName === 'invoke_subagent' || (typeof rawToolName === 'string' && rawToolName.startsWith('Task:'));
      if (isSubagentToolResult) {
        tabObj.runningSubagents = (tabObj.runningSubagents || []).filter(s => s.name !== rawToolName && s.role !== rawToolName);
        renderSubagentsBar(tabObj);
      }

      const upgraded = lastTool && lastTool.name === 'call_mcp_tool' && resolvedResult.name !== 'call_mcp_tool';
      if (upgraded) {
        lastTool.name = resolvedResult.name;
        if (!lastTool.detail && resolvedResult.detail) {
          lastTool.detail = resolvedResult.detail;
        }
      }

      if (tabObj.activeTurnMsgEl) {
        const slot = tabObj.activeTurnMsgEl.querySelector('.chat-tools-slot');
        if (slot) {
          const groupCard = slot.querySelector('.chat-tool-group');
          if (groupCard) {
            if (upgraded) {
              let toolList = [];
  try {
                toolList = JSON.parse(groupCard.dataset.toolCalls || '[]');
              } catch (_) {}
              if (toolList.length > 0) {
                const lastItemData = toolList[toolList.length - 1];
                lastItemData.name = resolvedResult.name;
                if (!lastItemData.detail && resolvedResult.detail) {
                  lastItemData.detail = resolvedResult.detail;
                }
                groupCard.dataset.toolCalls = JSON.stringify(toolList);
                const summaryTitle = groupCard.querySelector('.tool-group-title');
                if (summaryTitle) {
                  const label = getToolGroupSummaryLabel(toolList.map(t => t.detail ? `${t.name}: ${t.detail}` : t.name));
                  summaryTitle.textContent = `${label} (running...)`;
                }
              }
            }

            const listEl = groupCard.querySelector('.chat-tool-call-list');
            const lastItem = listEl ? (listEl.querySelector('.chat-tool-call-item.in-progress:last-child') || listEl.lastElementChild) : null;
            if (lastItem) {
              lastItem.classList.remove('in-progress');
              const statusEl = lastItem.querySelector('.chat-tool-status');
              if (statusEl) statusEl.textContent = evt.is_error ? 'error' : 'done';

              if (upgraded) {
                const badgeEl = lastItem.querySelector('.chat-tool-call-badge');
                if (badgeEl) badgeEl.textContent = resolvedResult.name;
                if (resolvedResult.detail && !lastItem.querySelector('.chat-tool-call-detail')) {
                  const detailEl = document.createElement('div');
                  detailEl.className = 'chat-tool-call-detail';
                  detailEl.innerHTML = `<code>${escapeHtml(resolvedResult.detail)}</code>`;
                  const headerEl = lastItem.querySelector('.chat-tool-call-header');
                  if (headerEl && headerEl.nextSibling) {
                    lastItem.insertBefore(detailEl, headerEl.nextSibling);
                  } else {
                    lastItem.appendChild(detailEl);
                  }
                }
              }

              if (evt.tool_output) {
                const outEl = document.createElement('div');
                outEl.className = 'chat-tool-output';
                outEl.textContent = evt.tool_output;
                lastItem.appendChild(outEl);
              }
              linkifyChatFiles(lastItem, tabObj.session);
            }
          }
        }
        scrollChatToBottom(tabObj);
      }

      const displayToolName = (lastTool && lastTool.name && lastTool.name !== 'call_mcp_tool') ? lastTool.name : (resolvedResult.name || rawToolName);
      showInStreamActivity(tabObj, {
        icon: '✓',
        text: `Completed ${displayToolName || 'tool'} • Processing next step...`,
        badge: displayToolName || null,
        phaseKey: `tool_done:${evt.seq || displayToolName || Date.now()}`,
        startedAt: evt.timestamp
      });
      break;
    }

    case 'done':
    case 'turn_complete': {
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
      tabObj._lastPromptDispatchedAt = 0;
      if (tabObj._idleReconcileTimer) {
        clearTimeout(tabObj._idleReconcileTimer);
        tabObj._idleReconcileTimer = null;
      }
      clearChatFileExistsCache(tabObj.session);
      bumpSessionMediaRevision(tabObj.session);
      flushActiveTurnThinkingRender(tabObj);
      flushActiveTurnStreamRender(tabObj, { final: true });
      if (tabObj.session && tabObj.session.running_subagents > 0) {
        fetchRunningSubagents(tabObj);
      } else {
        tabObj.runningSubagents = [];
        renderSubagentsBar(tabObj);
      }
      hideInStreamActivity(tabObj);

      const hasTurnContext = Boolean(
        tabObj.sending ||
        tabObj.inFlightPrompt ||
        tabObj.activeTurnMsgEl ||
        tabObj.activeTurnBuffer ||
        (tabObj.activeTurnTools && tabObj.activeTurnTools.length > 0) ||
        (tabObj.activeTurnChecklist && tabObj.activeTurnChecklist.length > 0)
      );
      if (!hasTurnContext) {
        if (!evt.text) {
          setChatSending(tabObj, false);
          loadChatTranscript(tabObj);
          break;
        }
        const domAssistants = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg');
        const lastDomAssistant = domAssistants.length > 0 ? domAssistants[domAssistants.length - 1] : null;
        const lastDomText = lastDomAssistant
          ? (lastDomAssistant.dataset.rawContent || (lastDomAssistant.querySelector('.chat-msg-body') && lastDomAssistant.querySelector('.chat-msg-body').textContent) || '')
          : '';
        if ((lastDomText && assistantTextsOverlap(lastDomText, evt.text)) ||
            (tabObj.lastCompletedTurn && assistantTextsOverlap(tabObj.lastCompletedTurn.assistantText || '', evt.text))) {
          setChatSending(tabObj, false);
          refreshChatImagePreviews(tabObj).catch(() => {});
          break;
        }
      }

      if (!tabObj.activeTurnMsgEl && evt.turn_id && tabObj.chatMessagesEl) {
        const assistantMsgs = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg');
        if (assistantMsgs.length > 0) {
          const lastAssistant = assistantMsgs[assistantMsgs.length - 1];
          if (lastAssistant && lastAssistant.dataset.turnId === evt.turn_id) {
            tabObj.activeTurnMsgEl = lastAssistant;
            if (!tabObj.activeTurnBuffer && lastAssistant.dataset.rawContent) {
              tabObj.activeTurnBuffer = lastAssistant.dataset.rawContent;
            }
          }
        }
      }

      if (!tabObj.activeTurnBuffer && evt.text) {
        tabObj.activeTurnBuffer = evt.text;
      }

      // If message bubble does not exist yet, create it if there is text or executed tools
      if (!tabObj.activeTurnMsgEl && (tabObj.activeTurnBuffer || (tabObj.activeTurnTools && tabObj.activeTurnTools.length > 0) || (tabObj.activeTurnChecklist && tabObj.activeTurnChecklist.length > 0))) {
        ensureActiveAssistantMessage(tabObj);
      }

      const activeMsg = tabObj.activeTurnMsgEl;
      if (activeMsg) {
        const groupCard = activeMsg.querySelector('.chat-tool-group');
        if (groupCard) {
          groupCard.open = false; // collapse on completion so it doesn't pollute
          let toolList = [];
  try {
            toolList = JSON.parse(groupCard.dataset.toolCalls || '[]');
          } catch (_) {}
          const label = getToolGroupSummaryLabel(toolList.map(t => t.detail ? `${t.name}: ${t.detail}` : t.name));
          const summaryTitle = groupCard.querySelector('.tool-group-title');
          if (summaryTitle) summaryTitle.textContent = label;
        }

        if (tabObj.activeTurnBuffer) {
          activeMsg.dataset.rawContent = tabObj.activeTurnBuffer;
          const bodyEl = activeMsg.querySelector('.chat-msg-body');
          if (bodyEl) {
            const existingErrors = Array.from(bodyEl.querySelectorAll('.chat-turn-error'));
            const html = renderMarkdown(tabObj.activeTurnBuffer);
            bodyEl.innerHTML = html;
            existingErrors.forEach(el => bodyEl.appendChild(el));
          }
        }
        activeMsg.classList.remove('in-flight');
        const cursor = activeMsg.querySelector('.chat-streaming-cursor');
        if (cursor) cursor.remove();
        attachCodeBlockCopyButtons(activeMsg);
        attachChatMessageListeners(activeMsg, tabObj.activeTurnBuffer, tabObj);
        linkifyChatFiles(activeMsg, tabObj.session);
        if (isChatAutoReadEnabled()) {
          handleReadChatMessage(tabObj, activeMsg, false);
        }
      }
      refreshChatImagePreviews(tabObj).catch(() => {});
      const prevCompleted = tabObj.lastCompletedTurn;
      const userMsgs = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.user-msg');
      const lastUserEl = userMsgs.length > 0 ? userMsgs[userMsgs.length - 1] : null;
      const lastUserBody = lastUserEl ? lastUserEl.querySelector('.chat-msg-body') : null;
      const lastUserText = normalizePromptText(
        (lastUserEl && lastUserEl.dataset.rawPrompt) ||
        (lastUserBody && lastUserBody.textContent) ||
        ''
      );
      tabObj.lastCompletedTurn = {
        userEl: lastUserEl || (prevCompleted && prevCompleted.userEl) || null,
        assistantEl: activeMsg || (prevCompleted && prevCompleted.assistantEl) || null,
        userText: lastUserText || (prevCompleted && prevCompleted.userText) || '',
        assistantText: normalizePromptText(tabObj.activeTurnBuffer || evt.text || '') || (prevCompleted && prevCompleted.assistantText) || '',
        checklist: Array.isArray(tabObj.activeTurnChecklist) ? tabObj.activeTurnChecklist : null,
        checklistCleared: Boolean(tabObj.activeTurnChecklistCleared),
        timestamp: Date.now()
      };
      tabObj.inFlightPrompt = null;
      setChatSending(tabObj, false);
      // Asynchronously fetch the authoritative on-disk transcript so any missed SSE chunks or tool outputs are reconciled
      loadChatTranscript(tabObj);
      loadChatQueue(tabObj);
      fetchSessions();
      break;
    }

    case 'turn_cancelled': {
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
      tabObj._lastPromptDispatchedAt = 0;
      if (tabObj._idleReconcileTimer) {
        clearTimeout(tabObj._idleReconcileTimer);
        tabObj._idleReconcileTimer = null;
      }
      clearChatFileExistsCache(tabObj.session);
      bumpSessionMediaRevision(tabObj.session);
      flushActiveTurnThinkingRender(tabObj);
      flushActiveTurnStreamRender(tabObj, { final: true });
      stopActiveSpeech();
      tabObj.runningSubagents = [];
      renderSubagentsBar(tabObj);
      hideInStreamActivity(tabObj);

      if (!tabObj.activeTurnMsgEl && (tabObj.activeTurnBuffer || (tabObj.activeTurnTools && tabObj.activeTurnTools.length > 0) || (tabObj.activeTurnChecklist && tabObj.activeTurnChecklist.length > 0))) {
        ensureActiveAssistantMessage(tabObj);
      }

      const activeMsg = tabObj.activeTurnMsgEl;
      if (activeMsg) {
        activeMsg.classList.remove('in-flight');
        const cursor = activeMsg.querySelector('.chat-streaming-cursor');
        if (cursor) cursor.remove();
        const bodyEl = activeMsg.querySelector('.chat-msg-body');
        if (bodyEl) {
          bodyEl.innerHTML += `<div style="margin-top: 8px; color: var(--text-dim); font-style: italic;">[Turn cancelled by user]</div>`;
        }
        attachCodeBlockCopyButtons(activeMsg);
        attachChatMessageListeners(activeMsg, tabObj.activeTurnBuffer, tabObj);
        linkifyChatFiles(activeMsg, tabObj.session);
      }
      refreshChatImagePreviews(tabObj).catch(() => {});
      tabObj.inFlightPrompt = null;
      setChatSending(tabObj, false);
      if (tabObj.promptQueue && tabObj.promptQueue.length > 0) {
        tabObj.isQueuePaused = true;
        renderChatQueue(tabObj);
      }
      fetchSessions();
      break;
    }

    case 'error': {
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
      tabObj._lastPromptDispatchedAt = 0;
      if (tabObj._idleReconcileTimer) {
        clearTimeout(tabObj._idleReconcileTimer);
        tabObj._idleReconcileTimer = null;
      }
      clearChatFileExistsCache(tabObj.session);
      bumpSessionMediaRevision(tabObj.session);
      flushActiveTurnThinkingRender(tabObj);
      flushActiveTurnStreamRender(tabObj, { final: true });
      stopActiveSpeech();
      tabObj.runningSubagents = [];
      renderSubagentsBar(tabObj);
      hideInStreamActivity(tabObj);

      if (!tabObj.activeTurnMsgEl && evt.turn_id && tabObj.chatMessagesEl) {
        const assistantMsgs = tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg');
        if (assistantMsgs.length > 0) {
          const lastAssistant = assistantMsgs[assistantMsgs.length - 1];
          if (lastAssistant && lastAssistant.dataset.turnId === evt.turn_id) {
            tabObj.activeTurnMsgEl = lastAssistant;
          }
        }
      }

      const activeMsg = ensureActiveAssistantMessage(tabObj);
      if (activeMsg) {
        const groupCard = activeMsg.querySelector('.chat-tool-group');
        if (groupCard) {
          groupCard.open = false;
          groupCard.classList.remove('open');
          let toolList = [];
  try {
            toolList = JSON.parse(groupCard.dataset.toolCalls || '[]');
          } catch (_) {}
          const label = getToolGroupSummaryLabel(toolList.map(t => t.detail ? `${t.name}: ${t.detail}` : t.name));
          const summaryTitle = groupCard.querySelector('.tool-group-title');
          if (summaryTitle) summaryTitle.textContent = label;
          const inProgressItems = groupCard.querySelectorAll('.chat-tool-call-item.in-progress');
          inProgressItems.forEach(item => {
            item.classList.remove('in-progress');
            item.classList.add('error');
            const statusEl = item.querySelector('.chat-tool-status');
            if (statusEl) statusEl.textContent = 'error';
          });
        }

        activeMsg.classList.remove('in-flight');
        const cursor = activeMsg.querySelector('.chat-streaming-cursor');
        if (cursor) cursor.remove();
        const bodyEl = activeMsg.querySelector('.chat-msg-body');
        if (bodyEl) {
          const errRaw = evt.text || 'Turn error';
          const errMsg = escapeHtml(errRaw);
          const existingErrors = bodyEl.querySelectorAll('.chat-turn-error');
          let alreadyRendered = false;
          for (let i = 0; i < existingErrors.length; i++) {
            if (existingErrors[i].textContent.includes(errRaw)) {
              alreadyRendered = true;
              break;
            }
          }
          if (!alreadyRendered) {
            bodyEl.innerHTML += `<div class="chat-turn-error" style="margin-top: 8px; color: var(--accent-red);">⚠️ Error: ${errMsg}</div>`;
          }
        }
        attachCodeBlockCopyButtons(activeMsg);
        attachChatMessageListeners(activeMsg, tabObj.activeTurnBuffer, tabObj);
        linkifyChatFiles(activeMsg, tabObj.session);
      }
      refreshChatImagePreviews(tabObj).catch(() => {});
      tabObj.inFlightPrompt = null;
      setChatSending(tabObj, false);
      if (tabObj.promptQueue && tabObj.promptQueue.length > 0) {
        tabObj.isQueuePaused = true;
        renderChatQueue(tabObj);
      }
      loadChatQueue(tabObj);
      fetchSessions();
      break;
    }
  }
}

function resetActiveTurnState(tabObj) {
  if (!tabObj) return;
  const finalizeEl = (el) => {
    if (!el) return;
    if (el.classList) el.classList.remove('in-flight');
    if (typeof el.querySelectorAll === 'function') {
      el.querySelectorAll('.chat-streaming-cursor').forEach(c => c.remove());
    }
  };
  finalizeEl(tabObj.activeTurnMsgEl);
  if (tabObj.chatMessagesEl && typeof tabObj.chatMessagesEl.querySelectorAll === 'function') {
    tabObj.chatMessagesEl.querySelectorAll('.chat-msg.assistant-msg.in-flight').forEach(finalizeEl);
  }
  tabObj.activeTurnMsgEl = null;
  tabObj.activeTurnBuffer = '';
  tabObj.activeTurnTools = [];
  tabObj.activeTurnChecklist = null;
  tabObj.activeTurnChecklistCleared = false;
  tabObj.activeTurnThinking = '';
  tabObj._pendingThinkingDelta = '';
  tabObj._lastStreamRenderAt = 0;
  tabObj._lastThoughtRenderAt = 0;
}

function resetChatComposer(tabObj) {
  if (!tabObj) return;
  tabObj.inFlightPrompt = null;
  tabObj.daemonActivityStartedAt = null;
  tabObj.daemonActivityKind = null;
  clearTabChatTimers(tabObj);
  tabObj.sending = false;
  tabObj.dispatchingPrompt = false;
  tabObj._lastPromptDispatchedAt = 0;
  if (tabObj.session && isSessionWorking(tabObj.session)) {
    tabObj.session.state = 3;
    if (Array.isArray(state.sessions)) {
      const match = state.sessions.find(s => s.id === tabObj.session.id || (tabObj.session.native_id && s.native_id === tabObj.session.native_id));
      if (match && isSessionWorking(match)) match.state = 3;
    }
  }
  hideInStreamActivity(tabObj);
  resetActiveTurnState(tabObj);
  if (tabObj.chatCancelBtn) tabObj.chatCancelBtn.style.display = 'none';
  if (tabObj.chatStatusBadge) {
    const bgCount = tabObj.session && typeof tabObj.session.running_subagents === 'number' ? tabObj.session.running_subagents : 0;
    tabObj.chatStatusBadge.textContent = bgCount > 0 ? `⏳ Waiting (${bgCount} background)` : '🟢 Ready';
  }
  updateComposerButtonState(tabObj);
  if (tabObj.chatInputEl && state.activeTabId === tabObj.id && tabObj.viewMode === 'chat' && !isAuxiliaryInputFocused(tabObj.chatInputEl)) {
    tabObj.chatInputEl.focus();
  }
}

function snapshotActiveTurnAsCompleted(tabObj) {
  if (!tabObj || tabObj.lastCompletedTurn) return;
  const hasStreamed = Boolean(
    tabObj.activeTurnMsgEl ||
    (tabObj.activeTurnBuffer && tabObj.activeTurnBuffer.trim()) ||
    (Array.isArray(tabObj.activeTurnChecklist) && tabObj.activeTurnChecklist.length > 0) ||
    tabObj.activeTurnChecklistCleared
  );
  if (!hasStreamed) return;
  tabObj.lastCompletedTurn = {
    userText: tabObj.inFlightPrompt ? tabObj.inFlightPrompt.text : '',
    userEl: tabObj.inFlightPrompt ? tabObj.inFlightPrompt.el : null,
    assistantText: tabObj.activeTurnBuffer || '',
    assistantEl: tabObj.activeTurnMsgEl || null,
    checklist: Array.isArray(tabObj.activeTurnChecklist) ? tabObj.activeTurnChecklist : null,
    checklistCleared: Boolean(tabObj.activeTurnChecklistCleared),
    timestamp: Date.now(),
    followupRetries: 0
  };
}

function isInPromptDispatchGrace(tabObj) {
  return Boolean(
    tabObj &&
    tabObj._lastPromptDispatchedAt &&
    (Date.now() - tabObj._lastPromptDispatchedAt) < 3000 &&
    tabObj.inFlightPrompt
  );
}

function scheduleIdleReconcile(tabObj, delayMs) {
  if (!tabObj || tabObj._idleReconcileTimer) return;
  tabObj._idleReconcileTimer = setTimeout(() => {
    tabObj._idleReconcileTimer = null;
    if (!isSessionWorking(tabObj.session) && hasActiveTurnUI(tabObj) && !tabObj.dispatchingPrompt && !isInPromptDispatchGrace(tabObj)) {
      snapshotActiveTurnAsCompleted(tabObj);
      setChatSending(tabObj, false);
      loadChatTranscript(tabObj);
      loadChatQueue(tabObj);
    }
  }, delayMs);
}

// Reconcile open chat tabs when a session update arrives via main SSE (/v1/events) or poll
function onSessionUpdated(updatedSess) {
  if (!updatedSess || !updatedSess.id || !state.openTabs) return;

  for (const [, tabObj] of state.openTabs.entries()) {
    if (!tabObj || !tabObj.session) continue;
    const isMatch = tabObj.session.id === updatedSess.id ||
      (updatedSess.old_id && tabObj.session.id === updatedSess.old_id) ||
      (tabObj.session.native_id && updatedSess.native_id && tabObj.session.native_id === updatedSess.native_id);
    if (!isMatch) continue;

    const prevState = tabObj.session.state;
    const prevBlockedReq = tabObj.session.blocked && tabObj.session.blocked.request_id;
    const prevSessionProgressMs = getSessionProgressMs(tabObj.session);
    const nextRunningSubagents = typeof updatedSess.running_subagents === 'number' ? updatedSess.running_subagents : 0;
    tabObj.session = {
      ...tabObj.session,
      ...updatedSess,
      id: updatedSess.id,
      native_id: updatedSess.native_id || tabObj.session.native_id,
      name: updatedSess.name || tabObj.session.name,
      model: updatedSess.model || '',
      effort: updatedSess.effort || '',
      resolved_model: updatedSess.resolved_model || '',
      resolved_effort: updatedSess.resolved_effort || '',
      running_subagents: nextRunningSubagents
    };
    const nextBlockedReq = tabObj.session.blocked && tabObj.session.blocked.request_id;
    if (updatedSess.state !== prevState || nextBlockedReq !== prevBlockedReq) {
      tabObj._chatStateSeq = (tabObj._chatStateSeq || 0) + 1;
    }

    updateStatusPills(tabObj);
    if (tabObj.session.blocked && (tabObj.session.state === 2 || tabObj.session.state === 'blocked')) {
      renderInteractiveBlockCard(tabObj, tabObj.session.blocked);
    }

    if (tabObj.chatStreamSessionId && tabObj.chatStreamSessionId !== updatedSess.id) {
      if (updatedSess.old_id && tabObj.chatStreamSessionId === updatedSess.old_id &&
          tabObj.chatEventSource && tabObj.chatEventSource.readyState !== 2) {
        tabObj.chatStreamSessionId = updatedSess.id;
      } else {
        connectChatStream(tabObj);
      }
    }

    if (nextRunningSubagents === 0) {
      if (tabObj.runningSubagents && tabObj.runningSubagents.length > 0) {
        tabObj.runningSubagents = [];
        renderSubagentsBar(tabObj);
      }
    } else if (!tabObj.runningSubagents || tabObj.runningSubagents.length !== nextRunningSubagents) {
      fetchRunningSubagents(tabObj);
    }
    if (tabObj.chatStatusBadge && !isSessionWorking(updatedSess) && !isSessionBlocked(updatedSess)) {
      tabObj.chatStatusBadge.textContent = nextRunningSubagents > 0
        ? `⏳ Waiting (${nextRunningSubagents} background)`
        : '🟢 Ready';
    }

    const working = isSessionWorking(updatedSess);
    const activeTurnUI = hasActiveTurnUI(tabObj);

    if (!working && activeTurnUI && !tabObj.dispatchingPrompt) {
      if (isSessionBlocked(updatedSess)) {
        finalizeActiveInFlightBubbleForBlock(tabObj);
        setChatSending(tabObj, false);
      } else if (isInPromptDispatchGrace(tabObj)) {
        // Defer idle reconciliation so a poll before StateWorking/turn_start does not wipe the optimistic prompt.
        const remainingMs = Math.max(50, 3010 - (Date.now() - tabObj._lastPromptDispatchedAt));
        scheduleIdleReconcile(tabObj, remainingMs);
      } else {
        const hasOpenStream = tabObj.session.engine_type === 'headless' &&
          tabObj.chatEventSource && tabObj.chatEventSource.readyState !== 2;
        if (hasOpenStream) {
          scheduleIdleReconcile(tabObj, 350);
        } else {
          snapshotActiveTurnAsCompleted(tabObj);
          setChatSending(tabObj, false);
          loadChatTranscript(tabObj);
          loadChatQueue(tabObj);
        }
      }
    } else if (working) {
      tabObj._lastPromptDispatchedAt = 0;
      if (tabObj._idleReconcileTimer) {
        clearTimeout(tabObj._idleReconcileTimer);
        tabObj._idleReconcileTimer = null;
      }
      if (tabObj.session.engine_type === 'headless' || tabObj.viewMode === 'chat') {
        setChatSending(tabObj, true);
        if (tabObj.session.engine_type === 'headless' && tabObj.viewMode === 'chat') {
          connectChatStream(tabObj);
        }
      }
    } else if (!working && !activeTurnUI && !tabObj.dispatchingPrompt) {
      const nextProgressMs = getSessionProgressMs(updatedSess);
      const lastLoadedProgressMs = parseSessionUpdatedAtMs(tabObj._lastTranscriptSessionUpdatedAt);
      const baselineProgressMs = (lastLoadedProgressMs > 0 || tabObj._transcriptReqId > 0)
        ? lastLoadedProgressMs
        : prevSessionProgressMs;
      if (
        nextProgressMs > 0 &&
        nextProgressMs > baselineProgressMs &&
        (!tabObj._inFlightTranscriptPromise || nextProgressMs > (tabObj._inFlightTranscriptProgressMs || 0)) &&
        (tabObj.session.engine_type === 'headless' || tabObj.viewMode === 'chat')
      ) {
        loadChatTranscript(tabObj);
      }
    }
  }
}

// Deterministically handle document-level paste events (including Wispr Flow voice dictation clipboard injection
// even when document.activeElement === activeTab.chatInputEl during macOS NSPanel responder transitions)
document.addEventListener('paste', async (e) => {
  if (e._ackbarPasteHandled) return;
  if (!e.clipboardData) return;
  if (!state.openTabs || !state.activeTabId) return;
  const activeTab = state.openTabs.get(state.activeTabId);
  if (!activeTab || activeTab.type !== 'terminal' || activeTab.viewMode !== 'chat' || !activeTab.chatInputEl) return;
  if (isAuxiliaryInputFocused(activeTab.chatInputEl)) return;

  const files = extractPastedAttachmentFiles(e.clipboardData);
  if (files.length > 0) {
    e._ackbarPasteHandled = true;
    activeTab._lastPasteHandledAt = Date.now();
    e.preventDefault();
    e.stopPropagation();
    activeTab.chatInputEl.focus();
    for (const file of files) {
      await addPendingAttachment(activeTab, file);
    }
    return;
  }

  const pastedText = e.clipboardData.getData('text/plain');
  if (pastedText) {
    e._ackbarPasteHandled = true;
    activeTab._lastPasteHandledAt = Date.now();
    e.preventDefault();
    e.stopPropagation();
    insertTextIntoPromptInput(activeTab.chatInputEl, pastedText);
  }
}, true);

// Fallback for synthetic Cmd+V / Ctrl+V keydowns (e.g. Wispr Flow CGEvent when macOS drops native paste event)
document.addEventListener('keydown', (e) => {
  if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
  if (e.key !== 'v' && e.key !== 'V') return;
  if (!state.openTabs || !state.activeTabId) return;
  const activeTab = state.openTabs.get(state.activeTabId);
  if (!activeTab || activeTab.type !== 'terminal' || activeTab.viewMode !== 'chat' || !activeTab.chatInputEl) return;
  if (isAuxiliaryInputFocused(activeTab.chatInputEl)) return;

  const keydownAt = Date.now();
  setTimeout(async () => {
    if ((activeTab._lastPasteHandledAt || 0) >= keydownAt) return;
    if ((activeTab._lastInputAt || 0) >= keydownAt) return;
    if (!navigator.clipboard || typeof navigator.clipboard.readText !== 'function') return;
  try {
      const clipText = await navigator.clipboard.readText();
      if (clipText && (activeTab._lastPasteHandledAt || 0) < keydownAt && (activeTab._lastInputAt || 0) < keydownAt) {
        activeTab._lastPasteHandledAt = Date.now();
        insertTextIntoPromptInput(activeTab.chatInputEl, clipText);
      }
    } catch (_) {}
  }, 60);
}, true);

// Reconcile transcript and reconnect headless stream when browser tab wakes or regains visibility
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState !== 'visible') return;
  if (!state.openTabs || !state.activeTabId) return;
  const activeTab = state.openTabs.get(state.activeTabId);
  if (!activeTab || !activeTab.session || activeTab.viewMode !== 'chat') return;

  const sessMatch = (state.sessions || []).find(s =>
    s.id === activeTab.session.id ||
    (activeTab.session.native_id && s.native_id === activeTab.session.native_id)
  );
  if (sessMatch) {
    onSessionUpdated(sessMatch);
  }
  loadChatTranscript(activeTab);
  loadChatQueue(activeTab);
  if (activeTab.session.engine_type === 'headless' &&
      (!activeTab.chatEventSource || activeTab.chatEventSource.readyState === EventSource.CLOSED)) {
    connectChatStream(activeTab);
  }
});

async function cancelChatTurn(tabObj) {
  if (!tabObj || !tabObj.session) return;
  tabObj._lastPromptDispatchedAt = 0;
  const baseUrl = getSessionBaseUrl(tabObj.session.id, tabObj.session);
  try {
    await fetch(`${baseUrl}/v1/sessions/cancel`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: tabObj.session.id })
    });
  } catch (e) {
    console.warn('Failed to cancel turn:', e);
  }
}

if (typeof window !== 'undefined') {
  window.AckbarChat = {
    onSessionUpdated,
    setChatSending,
    loadChatTranscript,
    connectChatStream,
    disconnectChatStream,
    insertTextIntoPromptInput,
    replacePromptInputRange
  };
}

// Open Session in Terminal/Chat Tab

export {
  CHAT_PAGE_SIZE,
  KNOWN_CHAT_FILE_EXTS,
  CHAT_IMAGE_EXTS,
  APP_ICONS,
  extractPastedAttachmentFiles,
  replacePromptInputRange,
  handlePromptInputUndoKeydown,
  resetPromptInputUndoHistory,
  insertTextIntoPromptInput,
  isChatNearBottom,
  scrollChatToBottom,
  setupChatInterface,
  loadChatQueue,
  renderLoadMoreBanner,
  loadOlderTranscriptMessages,
  fetchOlderTranscriptPage,
  showTranscriptLoadingState,
  clearTranscriptLoadingState,
  clearCachedTranscriptTail,
  clearAllCachedTranscriptTails,
  normalizePromptText,
  isPromptInTranscriptTail,
  coalesceTranscriptMessages,
  loadChatTranscript,
  copyTextToClipboard,
  attachCodeBlockCopyButtons,
  renderMermaidDiagrams,
  getChatFileContentUrl,
  openChatFileInApp,
  isChatFilePath,
  checkChatFilesExist,
  clearChatFileExistsCache,
  bumpSessionMediaRevision,
  clearSessionMediaRevision,
  refreshChatImagePreviews,
  parseLineRange,
  CHAT_VIDEO_EXTS,
  CHAT_AUDIO_EXTS,
  createChatFilePill,
  createChatImagePreviewCard,
  createChatMediaPreviewCard,
  linkifyChatFiles,
  attachChatMessageListeners,
  parseToolCall,
  getToolGroupSummaryLabel,
  renderToolGroupHtml,
  createChatMessageElement,
  appendChatMessage,
  isSessionWorking,
  isSessionBlocked,
  hasActiveTurnUI,
  setChatSending,
  updateComposerButtonState,
  renderChatQueue,
  renderSubagentsBar,
  fetchRunningSubagents,
  dispatchNextQueuedPrompt,
  sendChatPrompt,
  disconnectChatStream,
  connectChatStream,
  handleChatStreamEvent,
  hideInStreamActivity,
  pauseInStreamActivity,
  resumeInStreamActivity,
  resetChatComposer,
  onSessionUpdated,
  cancelChatTurn,
  sanitizeMarkdownForSpeech,
  isSimpleSpeechCandidate,
  resolveLiveMessageEl,
  stopActiveSpeech,
  speakText,
  handleReadChatMessage,
  handleReplayChatMessage,
  toggleVoiceMic,
  renderSuggestedChips,
  isChatAutoReadEnabled,
  updateStatusPills,
  toggleChatConfigPopover,
  toggleSchedulePopover,
  renderConfigPopoverContent,
  togglePlanMode,
  renderInteractiveBlockCard,
  renderChecklistCard,
  upsertTurnChecklistCard,
  deriveSessionChecklist,
  syncSessionProgressPanel,
  toggleSessionProgressPanel,
  syncTranscriptProgressPanel,
  finalizeTranscriptLoad,
  deduplicateTurnDomBubbles,
  ensureActiveAssistantMessage,
  applyInFlightTurnMeta,
  resetActiveTurnState,
  submitSessionResponse,
  executeClientAction,
  ANTIGRAVITY_DEFAULT_MODELS,
  CLAUDE_DEFAULT_MODELS,
  GROK_DEFAULT_MODELS,
  getAgentModelOptions,
  formatModelLabel,
  formatEffortLabel,
  fetchSessionAgentModels,
  setupChatAutocomplete,
  selectAutocompleteItem,
  setupChatConfigPopover,
  setupChatSchedulePopover,
  flushActiveTurnStreamRender,
  scheduleActiveTurnStreamRender,
  flushActiveTurnThinkingRender,
  scheduleActiveTurnThinkingRender
};
