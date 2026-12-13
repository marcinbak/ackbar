// Ackbar Application State & DOM Cache
import { loadStoredWorkspaceId } from './workspaces.js';

function loadCollapsedGroups() {
  try {
    const saved = localStorage.getItem('ackbar_collapsed_groups');
    if (saved) {
      return new Set(JSON.parse(saved));
    }
  } catch (e) {
    console.error('Failed to load collapsed groups from localStorage:', e);
  }
  return new Set();
}

function saveCollapsedGroups() {
  try {
    localStorage.setItem('ackbar_collapsed_groups', JSON.stringify(Array.from(state.collapsedGroups)));
  } catch (e) {
    console.error('Failed to save collapsed groups to localStorage:', e);
  }
}

function loadCollapsedDoneGroups() {
  try {
    const saved = localStorage.getItem('ackbar_collapsed_done_groups');
    if (saved) {
      return new Set(JSON.parse(saved));
    }
  } catch (e) {
    console.error('Failed to load collapsed done groups from localStorage:', e);
  }
  return new Set();
}

function loadExpandedDoneGroups() {
  try {
    const saved = localStorage.getItem('ackbar_expanded_done_groups');
    if (saved) {
      return new Set(JSON.parse(saved));
    }
  } catch (e) {
    console.error('Failed to load expanded done groups from localStorage:', e);
  }
  return new Set();
}

function saveCollapsedDoneGroups() {
  try {
    localStorage.setItem('ackbar_collapsed_done_groups', JSON.stringify(Array.from(state.collapsedDoneGroups)));
    localStorage.setItem('ackbar_expanded_done_groups', JSON.stringify(Array.from(state.expandedDoneGroups)));
  } catch (e) {
    console.error('Failed to save collapsed done groups to localStorage:', e);
  }
}

function loadCollapsedLaterGroups() {
  try {
    const saved = localStorage.getItem('ackbar_collapsed_later_groups');
    if (saved) {
      return new Set(JSON.parse(saved));
    }
  } catch (e) {
    console.error('Failed to load collapsed later groups from localStorage:', e);
  }
  return new Set();
}

function loadExpandedLaterGroups() {
  try {
    const saved = localStorage.getItem('ackbar_expanded_later_groups');
    if (saved) {
      return new Set(JSON.parse(saved));
    }
  } catch (e) {
    console.error('Failed to load expanded later groups from localStorage:', e);
  }
  return new Set();
}

function saveCollapsedLaterGroups() {
  try {
    localStorage.setItem('ackbar_collapsed_later_groups', JSON.stringify(Array.from(state.collapsedLaterGroups)));
    localStorage.setItem('ackbar_expanded_later_groups', JSON.stringify(Array.from(state.expandedLaterGroups)));
  } catch (e) {
    console.error('Failed to save collapsed later groups to localStorage:', e);
  }
}

function loadChatDrafts() {
  try {
    const saved = localStorage.getItem('ackbar_chat_drafts');
    if (saved) {
      const parsed = JSON.parse(saved);
      if (parsed && typeof parsed === 'object') {
        const map = new Map();
        for (const [id, val] of Object.entries(parsed)) {
          if (typeof val === 'string') {
            map.set(id, { text: val, attachments: [] });
          } else if (val && typeof val === 'object') {
            map.set(id, {
              text: typeof val.text === 'string' ? val.text : '',
              attachments: Array.isArray(val.attachments) ? val.attachments : []
            });
          }
        }
        return map;
      }
    }
  } catch (e) {
    console.error('Failed to load chat drafts from localStorage:', e);
  }
  return new Map();
}

function persistChatDraftsToStorage() {
  try {
    if (!state.chatDrafts || state.chatDrafts.size === 0) {
      localStorage.removeItem('ackbar_chat_drafts');
      return;
    }
    const obj = {};
    let count = 0;
    for (const [id, draft] of state.chatDrafts.entries()) {
      if (draft && typeof draft.text === 'string' && draft.text) {
        obj[id] = draft.text;
        count++;
      }
    }
    if (count > 0) {
      localStorage.setItem('ackbar_chat_drafts', JSON.stringify(obj));
    } else {
      localStorage.removeItem('ackbar_chat_drafts');
    }
  } catch (e) {
    console.error('Failed to save chat drafts to localStorage:', e);
  }
}

function getChatDraft(sessionId) {
  if (!sessionId || !state.chatDrafts) return null;
  return state.chatDrafts.get(sessionId) || null;
}

function saveChatDraft(sessionId, text, attachments) {
  if (!sessionId || !state.chatDrafts) return;
  const prev = state.chatDrafts.get(sessionId);
  const nextText = typeof text === 'string' ? text : (prev ? prev.text : '');
  const nextAttachments = Array.isArray(attachments) ? attachments : (prev && Array.isArray(prev.attachments) ? prev.attachments : []);
  if (!nextText && nextAttachments.length === 0) {
    state.chatDrafts.delete(sessionId);
  } else {
    state.chatDrafts.set(sessionId, { text: nextText, attachments: nextAttachments });
  }
  persistChatDraftsToStorage();
}

function clearChatDraft(sessionId) {
  if (!sessionId || !state.chatDrafts) return;
  if (state.chatDrafts.delete(sessionId)) {
    persistChatDraftsToStorage();
  }
}

function migrateChatDraft(oldId, newId) {
  if (!oldId || !newId || oldId === newId || !state.chatDrafts || !state.chatDrafts.has(oldId)) return;
  const oldDraft = state.chatDrafts.get(oldId);
  const existingNew = state.chatDrafts.get(newId);
  let merged;
  if (existingNew) {
    const mergedText = (existingNew.text && existingNew.text.length > 0) ? existingNew.text : (oldDraft ? oldDraft.text : '');
    const mergedAttachments = (Array.isArray(existingNew.attachments) && existingNew.attachments.length > 0)
      ? existingNew.attachments
      : (oldDraft && Array.isArray(oldDraft.attachments) ? oldDraft.attachments : []);
    merged = { text: mergedText, attachments: mergedAttachments };
  } else {
    merged = oldDraft;
  }
  state.chatDrafts.delete(oldId);
  if (merged && (merged.text || (merged.attachments && merged.attachments.length > 0))) {
    state.chatDrafts.set(newId, merged);
  }
  persistChatDraftsToStorage();
}


export const state = {
  version: '...',
  selfHost: { name: 'local', displayName: '', url: '', online: true, isSelf: true },
  settings: null,
  sessions: [],
  treeNodes: [],
  workspaces: [],
  activeWorkspaceId: loadStoredWorkspaceId(),
  hosts: [],
  openTabs: new Map(), // tabId -> { type: 'terminal', session, terminal, fitAddon, socket, containerEl, tabEl }
  activeTabId: null,
  chatDrafts: loadChatDrafts(),
  inspectorState: null,
  providers: [],
  collapsedGroups: loadCollapsedGroups(),
  collapsedDoneGroups: loadCollapsedDoneGroups(),
  expandedDoneGroups: loadExpandedDoneGroups(),
  collapsedLaterGroups: loadCollapsedLaterGroups(),
  expandedLaterGroups: loadExpandedLaterGroups(),
  sidebarViewMode: 'all',
  searchQuery: '',
  showArchived: false,
  draggedSession: null,
  contextMenuSession: null,
  contextMenuGroupPath: null,
  contextMenuTabId: null,
  contextMenuNote: null,
  lastActiveGroup: null,
  cmdPaletteSelectedIndex: 0,
  cmdPaletteItems: []
};


window.state = state;
window.__ackbarState = state;

export const el = {
  appVersion: document.getElementById('appVersion'),
  workspaceSelect: document.getElementById('workspaceSelect'),
  hostList: document.getElementById('hostList'),
  searchInput: document.getElementById('searchInput'),
  treeContainer: document.getElementById('treeContainer'),
  tabStripWrapper: document.getElementById('tabStripWrapper') || document.querySelector('.tab-strip-wrapper'),
  tabStrip: document.getElementById('tabStrip'),
  terminalViewport: document.getElementById('terminalViewport'),
  emptyState: document.getElementById('emptyState'),
  tabOverflowDropdown: document.getElementById('tabOverflowDropdown'),
  tabOverflowCount: document.getElementById('tabOverflowCount'),
  overflowMenuContent: document.getElementById('overflowMenuContent'),
  btnTabOverflow: document.getElementById('btnTabOverflow'),
  btnNewTab: document.getElementById('btnNewTab'),
  btnAddHost: document.getElementById('btnAddHost'),
  btnSettings: document.getElementById('btnSettings'),
  btnDiscovery: document.getElementById('btnDiscovery'),
  btnToggleArchived: document.getElementById('btnToggleArchived'),
  btnSidebarNewProject: document.getElementById('btnSidebarNewProject'),
  btnCollapseAll: document.getElementById('btnCollapseAll'),
  btnExpandAll: document.getElementById('btnExpandAll'),
  btnSidebarModeAll: document.getElementById('btnSidebarModeAll'),
  btnSidebarModeSupervisors: document.getElementById('btnSidebarModeSupervisors'),
  btnNewSupervisor: document.getElementById('btnNewSupervisor'),
  btnNewSupervisorAgy: document.getElementById('btnNewSupervisorAgy'),
  sidebarPanel: document.getElementById('sidebarPanel'),
  sidebarResizer: document.getElementById('sidebarResizer'),
  // Right Inspector Pane elements
  inspectorResizer: document.getElementById('inspectorResizer'),
  inspectorPanel: document.getElementById('inspectorPanel'),
  inspectorHeaderLeft: document.getElementById('inspectorHeaderLeft'),
  inspectorTitle: document.getElementById('inspectorTitle'),
  inspectorActions: document.getElementById('inspectorActions'),
  btnCloseInspector: document.getElementById('btnCloseInspector'),
  inspectorBody: document.getElementById('inspectorBody'),
  // Statusbar elements
  sbSessionName: document.getElementById('sbSessionName'),
  sbHostBadge: document.getElementById('sbHostBadge'),
  sbCwd: document.getElementById('sbCwd'),
  sbGitBranch: document.getElementById('sbGitBranch'),
  sbContextGauge: document.getElementById('sbContextGauge'),
  sbModelBadge: document.getElementById('sbModelBadge'),
  sbPID: document.getElementById('sbPID'),
  sbModeToggle: document.getElementById('sbModeToggle'),
  sbLastActive: document.getElementById('sbLastActive'),
  // Dual Engine View Controls
  viewModeToggle: document.getElementById('viewModeToggle'),
  btnViewChat: document.getElementById('btnViewChat'),
  btnViewTerminal: document.getElementById('btnViewTerminal'),
  newSessionEngine: document.getElementById('newSessionEngine'),
  // Modal elements
  modalOverlay: document.getElementById('modalOverlay'),
  modalCard: document.getElementById('modalCard'),
  modalTitle: document.getElementById('modalTitle'),
  modalBody: document.getElementById('modalBody'),
  modalFooter: document.getElementById('modalFooter'),
  modalCloseBtn: document.getElementById('modalCloseBtn'),
  // Command Palette & Dispatcher
  cmdPaletteOverlay: document.getElementById('cmdPaletteOverlay'),
  cmdPaletteInput: document.getElementById('cmdPaletteInput'),
  cmdPaletteResults: document.getElementById('cmdPaletteResults'),
  dispatchPreview: document.getElementById('dispatchPreview'),
  dispatchMatchedBanner: document.getElementById('dispatchMatchedBanner'),
  dispatchMatchedTitle: document.getElementById('dispatchMatchedTitle'),
  dispatchMatchedSubtitle: document.getElementById('dispatchMatchedSubtitle'),
  btnDispatchSwitchActive: document.getElementById('btnDispatchSwitchActive'),
  dispatchPreviewSource: document.getElementById('dispatchPreviewSource'),
  dispatchHost: document.getElementById('dispatchHost'),
  dispatchAgent: document.getElementById('dispatchAgent'),
  dispatchGroup: document.getElementById('dispatchGroup'),
  dispatchCwd: document.getElementById('dispatchCwd'),
  dispatchPrompt: document.getElementById('dispatchPrompt'),
  btnDispatchCancel: document.getElementById('btnDispatchCancel'),
  btnDispatchLaunch: document.getElementById('btnDispatchLaunch'),
  // Session Context Menu
  contextMenu: document.getElementById('contextMenu'),
  cmItemInfo: document.getElementById('cmItemInfo'),
  cmItemTranscript: document.getElementById('cmItemTranscript'),
  cmItemViewChat: document.getElementById('cmItemViewChat'),
  cmItemViewTerminal: document.getElementById('cmItemViewTerminal'),
  cmItemRename: document.getElementById('cmItemRename'),
  cmItemCopyName: document.getElementById('cmItemCopyName'),
  cmItemCopyPath: document.getElementById('cmItemCopyPath'),
  cmItemHandover: document.getElementById('cmItemHandover'),
  cmItemTakeWheel: document.getElementById('cmItemTakeWheel'),
  cmItemSwitchHeadless: document.getElementById('cmItemSwitchHeadless'),
  cmItemResume: document.getElementById('cmItemResume'),
  cmItemNewTab: document.getElementById('cmItemNewTab'),
  cmItemVSCode: document.getElementById('cmItemVSCode'),
  cmItemDocs: document.getElementById('cmItemDocs'),
  cmItemRestart: document.getElementById('cmItemRestart'),
  cmItemKill: document.getElementById('cmItemKill'),
  cmItemLater: document.getElementById('cmItemLater'),
  cmItemDone: document.getElementById('cmItemDone'),
  cmItemArchive: document.getElementById('cmItemArchive'),
  cmItemDelete: document.getElementById('cmItemDelete'),
  // Group Context Menu
  groupContextMenu: document.getElementById('groupContextMenu'),
  gcmItemNewSession: document.getElementById('gcmItemNewSession'),
  gcmItemNewSubgroup: document.getElementById('gcmItemNewSubgroup'),
  gcmItemVSCode: document.getElementById('gcmItemVSCode'),
  gcmItemDocs: document.getElementById('gcmItemDocs'),
  gcmItemDelete: document.getElementById('gcmItemDelete'),
  // Tab Context Menu
  tabContextMenu: document.getElementById('tabContextMenu'),
  tcmItemHandover: document.getElementById('tcmItemHandover'),
  tcmItemClose: document.getElementById('tcmItemClose'),
  tcmItemCloseOthers: document.getElementById('tcmItemCloseOthers'),
  tcmItemCloseRight: document.getElementById('tcmItemCloseRight'),
  tcmItemCloseAll: document.getElementById('tcmItemCloseAll'),
  // Note Context Menu
  noteContextMenu: document.getElementById('noteContextMenu'),
  ncmItemDelete: document.getElementById('ncmItemDelete'),
  // Handover Modal
  handoverModalOverlay: document.getElementById('handoverModalOverlay'),
  handoverModalCard: document.getElementById('handoverModalCard'),
  handoverModalTitle: document.getElementById('handoverModalTitle'),
  handoverModalAlert: document.getElementById('handoverModalAlert'),
  handoverStrategySelect: document.getElementById('handoverStrategySelect'),
  handoverCustomInstruction: document.getElementById('handoverCustomInstruction'),
  btnHandoverCancel: document.getElementById('btnHandoverCancel'),
  btnHandoverConfirm: document.getElementById('btnHandoverConfirm'),
  btnHandoverModalClose: document.getElementById('btnHandoverModalClose')
};

export {
  loadCollapsedGroups,
  saveCollapsedGroups,
  loadCollapsedDoneGroups,
  loadExpandedDoneGroups,
  saveCollapsedDoneGroups,
  loadCollapsedLaterGroups,
  loadExpandedLaterGroups,
  saveCollapsedLaterGroups,
  loadChatDrafts,
  persistChatDraftsToStorage,
  getChatDraft,
  saveChatDraft,
  clearChatDraft,
  migrateChatDraft
};
