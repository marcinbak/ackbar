// Sidebar Logical Tree View & Categorization
import {
  state,
  el,
  saveCollapsedGroups,
  saveCollapsedDoneGroups,
  saveCollapsedLaterGroups
} from './state.js';
import {
  escapeHtml,
  formatRelativeTime,
  formatFullDateTime,
  formatHostLabel,
  isSessionWaiting,
  getStateEmoji,
  getStateText,
  getAgentBadgeHtml,
  findHostRecord,
  isLocalHost,
  getSelfHostName,
  normalizeGitURL
} from './utils.js';
import {
  fetchSessions,
  setSessionDoneState,
  setSessionLaterState,
  moveSessionToGroup
} from './api.js';
import { openSessionInTab } from './tabs.js';
import {
  showContextMenu,
  showGroupContextMenu
} from './context-menu.js';
import { showNewSessionModal, openHandoverModal, showNewGroupModal } from './modals.js';
import { getActiveWorkspace, sessionMatchesWorkspace, nodePathMatchesWorkspace, rewritePathForWorkspace } from './workspaces.js';


function getSessionTimestamp(s) {
  if (!s) return 0;
  const t = s.last_event_at || s.last_message_at || s.started_at;
  if (!t) return 0;
  const d = new Date(t);
  return isNaN(d.getTime()) ? 0 : d.getTime();
}

// Helper: Sort sessions descending by latest interaction (newest / active first)
function sortSessionsByInteraction(list) {
  return [...(list || [])].sort((a, b) => {
    const timeA = getSessionTimestamp(a);
    const timeB = getSessionTimestamp(b);
    if (timeB !== timeA) {
      return timeB - timeA;
    }
    return (a.id || '').localeCompare(b.id || '');
  });
}

// Settings API

function isSessionLater(sess) {
  if (!sess) return false;
  return !!sess.is_later;
}

function isSessionDone(sess) {
  if (!sess) return false;
  // Sessions in Later section do not get auto completed
  if (isSessionLater(sess)) return false;
  if (sess.is_done) return true;

  const settings = state.settings || {};
  if (settings.auto_done_enabled === 'false') return false;

  // Active agent states (1 = Working, 2 = Question) and waiting-on-background sessions are never auto-done
  if (sess.state === 1 || sess.state === 2 || isSessionWaiting(sess)) return false;

  const hours = parseFloat(settings.auto_done_hours || '24');
  if (isNaN(hours) || hours <= 0) return false;

  const ts = getSessionTimestamp(sess);
  if (!ts) return false;

  const inactivityMs = Date.now() - ts;
  return inactivityMs > hours * 3600 * 1000;
}

// Session Auto-Archive Evaluation
function isSessionAutoArchived(sess) {
  if (!sess) return false;
  if (sess.archived) return true;
  // Sessions in Later section do not get auto archived
  if (isSessionLater(sess)) return false;

  const settings = state.settings || {};
  if (settings.auto_archive_enabled === 'false') return false;

  // Auto-archive only applies if session is Done
  if (!isSessionDone(sess)) return false;

  const days = parseFloat(settings.auto_archive_days || '7');
  if (isNaN(days) || days <= 0) return false;

  const ts = getSessionTimestamp(sess);
  if (!ts) return false;

  const inactivityMs = Date.now() - ts;
  return inactivityMs > days * 24 * 3600 * 1000;
}

// Control Session Later / Active State via Daemon API

function isLaterSectionCollapsed(groupKey) {
  const settings = state.settings || {};
  const defaultCollapsed = settings.later_collapsed_by_default === 'true';
  if (defaultCollapsed) {
    return !state.expandedLaterGroups.has(groupKey);
  } else {
    return state.collapsedLaterGroups.has(groupKey);
  }
}

function toggleLaterSection(groupKey, sectionEl) {
  const wasCollapsed = sectionEl.classList.contains('collapsed');
  if (wasCollapsed) {
    sectionEl.classList.remove('collapsed');
    state.collapsedLaterGroups.delete(groupKey);
    state.expandedLaterGroups.add(groupKey);
  } else {
    sectionEl.classList.add('collapsed');
    state.collapsedLaterGroups.add(groupKey);
    state.expandedLaterGroups.delete(groupKey);
  }
  saveCollapsedLaterGroups();
  renderTree();
}

function renderLaterSection(groupKey, laterSessions) {
  const sectionEl = document.createElement('div');
  sectionEl.className = 'tree-later-section';

  const isCollapsed = isLaterSectionCollapsed(groupKey);
  if (isCollapsed) {
    sectionEl.classList.add('collapsed');
  }

  const headerEl = document.createElement('div');
  headerEl.className = 'tree-later-header';
  headerEl.title = `Later sessions in this group (${laterSessions.length}). Click to toggle. Drag sessions here to mark for Later.`;

  const chevron = document.createElement('span');
  chevron.className = 'tree-later-chevron';
  chevron.textContent = '▼';

  const title = document.createElement('span');
  title.className = 'tree-later-title';
  title.innerHTML = `⏳ Later <span class="tree-later-count">(${laterSessions.length})</span>`;

  headerEl.appendChild(chevron);
  headerEl.appendChild(title);

  headerEl.addEventListener('click', (e) => {
    e.stopPropagation();
    toggleLaterSection(groupKey, sectionEl);
  });

  headerEl.addEventListener('dragover', (e) => {
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = 'move';
    headerEl.classList.add('drag-over');
  });

  headerEl.addEventListener('dragleave', (e) => {
    e.stopPropagation();
    headerEl.classList.remove('drag-over');
  });

  headerEl.addEventListener('drop', async (e) => {
    e.preventDefault();
    e.stopPropagation();
    headerEl.classList.remove('drag-over');
    try {
      const data = JSON.parse(e.dataTransfer.getData('application/json'));
      if (data && data.sessionId) {
        if (groupKey !== 'Unassigned' && data.sessionPath !== groupKey) {
          await moveSessionToGroup(data.sessionId, data.sessionHost, groupKey);
        }
        await setSessionLaterState(data.sessionId, data.sessionHost, true);
      }
    } catch (err) {
      console.error('Later drop error:', err);
    }
  });

  const childrenListEl = document.createElement('div');
  childrenListEl.className = 'tree-later-children';
  if (!isCollapsed) {
    laterSessions.forEach(sess => {
      childrenListEl.appendChild(createSessionRowElement(sess));
    });
  }

  sectionEl.appendChild(headerEl);
  sectionEl.appendChild(childrenListEl);
  return sectionEl;
}

// Control Session Done / Active State via Daemon API

function isDoneSectionCollapsed(groupKey) {
  const settings = state.settings || {};
  const defaultCollapsed = settings.done_collapsed_by_default !== 'false';
  if (defaultCollapsed) {
    return !state.expandedDoneGroups.has(groupKey);
  } else {
    return state.collapsedDoneGroups.has(groupKey);
  }
}

function toggleDoneSection(groupKey, sectionEl) {
  const wasCollapsed = sectionEl.classList.contains('collapsed');
  if (wasCollapsed) {
    sectionEl.classList.remove('collapsed');
    state.collapsedDoneGroups.delete(groupKey);
    state.expandedDoneGroups.add(groupKey);
  } else {
    sectionEl.classList.add('collapsed');
    state.collapsedDoneGroups.add(groupKey);
    state.expandedDoneGroups.delete(groupKey);
  }
  saveCollapsedDoneGroups();
  renderTree();
}

function renderDoneSection(groupKey, doneSessions) {
  const sectionEl = document.createElement('div');
  sectionEl.className = 'tree-done-section';

  const isCollapsed = isDoneSectionCollapsed(groupKey);
  if (isCollapsed) {
    sectionEl.classList.add('collapsed');
  }

  const headerEl = document.createElement('div');
  headerEl.className = 'tree-done-header';
  headerEl.title = `Done sessions in this group (${doneSessions.length}). Click to toggle. Drag sessions here to mark as Done.`;

  const chevron = document.createElement('span');
  chevron.className = 'tree-done-chevron';
  chevron.textContent = '▼';

  const title = document.createElement('span');
  title.className = 'tree-done-title';
  title.innerHTML = `✅ Done <span class="tree-done-count">(${doneSessions.length})</span>`;

  headerEl.appendChild(chevron);
  headerEl.appendChild(title);

  headerEl.addEventListener('click', (e) => {
    e.stopPropagation();
    toggleDoneSection(groupKey, sectionEl);
  });

  headerEl.addEventListener('dragover', (e) => {
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = 'move';
    headerEl.classList.add('drag-over');
  });

  headerEl.addEventListener('dragleave', (e) => {
    e.stopPropagation();
    headerEl.classList.remove('drag-over');
  });

  headerEl.addEventListener('drop', async (e) => {
    e.preventDefault();
    e.stopPropagation();
    headerEl.classList.remove('drag-over');
    try {
      const data = JSON.parse(e.dataTransfer.getData('application/json'));
      if (data && data.sessionId) {
        if (groupKey !== 'Unassigned' && data.sessionPath !== groupKey) {
          await moveSessionToGroup(data.sessionId, data.sessionHost, groupKey);
        }
        await setSessionDoneState(data.sessionId, data.sessionHost, true);
      }
    } catch (err) {
      console.error('Done drop error:', err);
    }
  });

  const childrenListEl = document.createElement('div');
  childrenListEl.className = 'tree-done-children';
  if (!isCollapsed) {
    doneSessions.forEach(sess => {
      childrenListEl.appendChild(createSessionRowElement(sess));
    });
  }

  sectionEl.appendChild(headerEl);
  sectionEl.appendChild(childrenListEl);
  return sectionEl;
}

function renderActiveSubsection(groupKey, sectionKey, labelText, sessions) {
  const sectionEl = document.createElement('div');
  sectionEl.className = `tree-active-subsection tree-subsection-${sectionKey}`;

  const headerEl = document.createElement('div');
  headerEl.className = 'tree-subsection-header';
  headerEl.innerHTML = `<span class="tree-subsection-title">${labelText} <span class="tree-subsection-count">(${sessions.length})</span></span>`;

  const childrenListEl = document.createElement('div');
  childrenListEl.className = 'tree-subsection-children';
  sessions.forEach(sess => {
    childrenListEl.appendChild(createSessionRowElement(sess));
  });

  sectionEl.appendChild(headerEl);
  sectionEl.appendChild(childrenListEl);
  return sectionEl;
}

function appendCategorizedActiveSessions(containerEl, groupKey, activeSessions) {
  const supervisorSessions = [];
  const taskSessions = [];
  const manualSessions = [];

  activeSessions.forEach(sess => {
    if (sess.is_supervisor) {
      supervisorSessions.push(sess);
    } else if (sess.current_task_id) {
      taskSessions.push(sess);
    } else {
      manualSessions.push(sess);
    }
  });

  if (supervisorSessions.length > 0) {
    containerEl.appendChild(renderActiveSubsection(groupKey, 'supervisors', '⚓ Supervisors', supervisorSessions));
  }
  if (taskSessions.length > 0) {
    containerEl.appendChild(renderActiveSubsection(groupKey, 'tasks', '📋 Tasks', taskSessions));
  }
  if (manualSessions.length > 0) {
    containerEl.appendChild(renderActiveSubsection(groupKey, 'manual', '💻 Manual Sessions', manualSessions));
  }
}

// Settings Modal Dialog

let renderTreeRafId = null;
let renderTreeTimerId = null;

function scheduleRenderTree(delayMs = 0) {
  if (delayMs > 0) {
    if (renderTreeTimerId !== null) return;
    renderTreeTimerId = setTimeout(() => {
      renderTreeTimerId = null;
      renderTree();
    }, delayMs);
    return;
  }
  if (renderTreeRafId !== null) return;
  const runner = () => {
    renderTreeRafId = null;
    renderTree();
  };
  if (typeof requestAnimationFrame === 'function') {
    renderTreeRafId = requestAnimationFrame(runner);
  } else {
    renderTreeRafId = setTimeout(runner, 0);
  }
}

function updateTreeActiveSelection(activeTabId) {
  if (!el.treeContainer) return;
  const currentActive = el.treeContainer.querySelectorAll('.session-item.active-tab');
  currentActive.forEach(node => {
    if (node.dataset.sessionId !== activeTabId) {
      node.classList.remove('active-tab');
    }
  });
  if (!activeTabId) return;
  try {
    const escaped = (typeof CSS !== 'undefined' && CSS.escape) ? CSS.escape(activeTabId) : activeTabId.replace(/["\\]/g, '\\$&');
    const target = el.treeContainer.querySelector(`.session-item[data-session-id="${escaped}"]`);
    if (target) {
      target.classList.add('active-tab');
      return;
    }
  } catch (_) {}
  const all = el.treeContainer.querySelectorAll('.session-item');
  for (const node of all) {
    if (node.dataset.sessionId === activeTabId) {
      node.classList.add('active-tab');
      break;
    }
  }
}

function updateTreeSessionUnread(sessionId, isUnread) {
  if (!el.treeContainer || !sessionId) return;
  let target = null;
  try {
    const escaped = (typeof CSS !== 'undefined' && CSS.escape) ? CSS.escape(sessionId) : sessionId.replace(/["\\]/g, '\\$&');
    target = el.treeContainer.querySelector(`.session-item[data-session-id="${escaped}"]`);
  } catch (_) {}
  if (!target) {
    const all = el.treeContainer.querySelectorAll('.session-item');
    for (const node of all) {
      if (node.dataset.sessionId === sessionId) {
        target = node;
        break;
      }
    }
  }
  if (!target) return;
  if (isUnread) {
    target.classList.add('session-unread');
    const left = target.querySelector('.session-item-left');
    if (left && !left.querySelector('.unread-dot')) {
      const unreadDot = document.createElement('span');
      unreadDot.className = 'unread-dot';
      unreadDot.title = 'Unread state update (click to view)';
      left.insertBefore(unreadDot, left.firstChild);
    }
  } else {
    target.classList.remove('session-unread');
    const dot = target.querySelector('.unread-dot');
    if (dot) dot.remove();
  }
}

function renderTree() {
  if (renderTreeTimerId !== null) {
    clearTimeout(renderTreeTimerId);
    renderTreeTimerId = null;
  }
  if (renderTreeRafId !== null) {
    if (typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(renderTreeRafId);
    } else {
      clearTimeout(renderTreeRafId);
    }
    renderTreeRafId = null;
  }
  if (!el.treeContainer) return;
  const hasFragment = typeof document !== 'undefined' && typeof document.createDocumentFragment === 'function';
  const treeRoot = hasFragment ? document.createDocumentFragment() : document.createElement('div');
  const commitTree = () => {
    if (hasFragment) {
      if (typeof el.treeContainer.replaceChildren === 'function') {
        el.treeContainer.replaceChildren(treeRoot);
      } else {
        el.treeContainer.innerHTML = '';
        el.treeContainer.appendChild(treeRoot);
      }
      return;
    }
    const nodes = Array.from(treeRoot.children || treeRoot.childNodes || []);
    if (typeof el.treeContainer.replaceChildren === 'function') {
      el.treeContainer.replaceChildren(...nodes);
    } else {
      el.treeContainer.innerHTML = '';
      nodes.forEach(n => el.treeContainer.appendChild(n));
    }
  };

  const query = state.searchQuery.toLowerCase().trim();
  const supervisorsOnly = state.sidebarViewMode === 'supervisors';
  const activeWorkspace = getActiveWorkspace(state);

  const knownGroupPaths = new Set();
  state.treeNodes.forEach(node => {
    if (node.path) {
      if (activeWorkspace && !nodePathMatchesWorkspace(node.path, activeWorkspace)) return;
      const parts = node.path.split('/');
      for (let i = 1; i <= parts.length; i++) {
        knownGroupPaths.add(parts.slice(0, i).join('/'));
      }
    }
  });
  if (activeWorkspace && Array.isArray(activeWorkspace.projects)) {
    knownGroupPaths.add(activeWorkspace.name);
    activeWorkspace.projects.forEach(p => {
      if (!p || !p.name) return;
      const projPath = `${activeWorkspace.name}/${p.name}`;
      knownGroupPaths.add(projPath);
      if (Array.isArray(p.subprojects)) {
        p.subprojects.forEach(sp => {
          if (sp && sp.name) knownGroupPaths.add(`${projPath}/${sp.name}`);
        });
      }
    });
  }

  // 1. Group sessions by exact logical node path
  const sessionsByPath = new Map();
  const unassigned = [];

  state.sessions.forEach(sess => {
    if (supervisorsOnly && !sess.is_supervisor) {
      return;
    }

    if ((sess.archived || isSessionAutoArchived(sess)) && !state.showArchived) {
      return;
    }

    if (query) {
      const match = (sess.name && sess.name.toLowerCase().includes(query)) ||
                    (sess.cwd && sess.cwd.toLowerCase().includes(query)) ||
                    (sess.host && sess.host.toLowerCase().includes(query)) ||
                    (sess.agent && sess.agent.toLowerCase().includes(query));
      if (!match) return;
    }

    let assignedPath = sess.node_path;
    if (!assignedPath && !sess.is_supervisor && (sess.cwd || sess.git_remote)) {
      for (const n of state.treeNodes) {
        // 1. Match by Git URL across any host
        if (n.git_url && sess.git_remote && (sess.git_remote === n.git_url || normalizeGitURL(sess.git_remote) === normalizeGitURL(n.git_url))) {
          assignedPath = n.path;
          break;
        }
        // 2. Match by exact workspace prefix
        if (n.project_dir && (sess.cwd === n.project_dir || sess.cwd.startsWith(n.project_dir + '/'))) {
          assignedPath = n.path;
          break;
        }
        // 3. Cross-machine basename match (e.g. /home/dev4u/Work/ngl-android -> Modemobile/NGL/ngl-android)
        if (n.path && sess.cwd) {
          const groupLeaf = n.path.split('/').pop().toLowerCase();
          const cwdParts = sess.cwd.toLowerCase().split('/');
          if (cwdParts.includes(groupLeaf) && groupLeaf.length > 3) {
            assignedPath = n.path;
            break;
          }
        }
      }

      // 4. Fallback: match by ancestor group path component (e.g. /home/dev4u/Work/modemobile/... -> Modemobile)
      if (!assignedPath && sess.cwd) {
        const cwdParts = sess.cwd.toLowerCase().split('/').filter(Boolean);
        for (const groupPath of knownGroupPaths) {
          const topGroup = groupPath.split('/')[0];
          if (topGroup.length > 3 && cwdParts.includes(topGroup.toLowerCase())) {
            assignedPath = topGroup;
            break;
          }
        }
      }
    }

    if (assignedPath) {
      if (activeWorkspace && !sessionMatchesWorkspace({ ...sess, node_path: assignedPath }, activeWorkspace)) {
        return;
      }
      if (activeWorkspace && sess.workspace_id === activeWorkspace.id && !nodePathMatchesWorkspace(assignedPath, activeWorkspace)) {
        assignedPath = rewritePathForWorkspace(assignedPath, activeWorkspace.name);
      }
      if (!sessionsByPath.has(assignedPath)) {
        sessionsByPath.set(assignedPath, []);
      }
      sessionsByPath.get(assignedPath).push(sess);
    } else if (!activeWorkspace || (supervisorsOnly && (!sess.workspace_id || sess.workspace_id === activeWorkspace.id))) {
      unassigned.push(sess);
    }
  });

  // 2. Discover all unique group paths and their parent prefixes
  const allGroupPaths = new Set();

  if (!supervisorsOnly) {
    knownGroupPaths.forEach(gp => allGroupPaths.add(gp));
  }

  sessionsByPath.forEach((sessList, path) => {
    if (path && sessList.length > 0) {
      const parts = path.split('/');
      for (let i = 1; i <= parts.length; i++) {
        allGroupPaths.add(parts.slice(0, i).join('/'));
      }
    }
  });

  const sortedGroupPaths = Array.from(allGroupPaths).sort();

  if (supervisorsOnly && sortedGroupPaths.length === 0 && unassigned.length === 0) {
    const emptySup = document.createElement('div');
    emptySup.className = 'tree-group-empty-hint';
    emptySup.style.padding = '16px 12px';
    emptySup.style.textAlign = 'center';
    emptySup.textContent = 'No ⚓ Supervisor sessions yet. Click "+ ⚓ New Supervisor" above to launch one with zero input.';
    treeRoot.appendChild(emptySup);
    commitTree();
    return;
  }

  // 3. Helper to recursively render a group node and its nested subgroups
  function renderGroupBranch(path, indentLevel) {
    const parts = path.split('/');
    const leafName = parts[parts.length - 1];
    const isCollapsed = query ? false : state.collapsedGroups.has(path);

    const groupEl = document.createElement('div');
    groupEl.className = `tree-group-node ${isCollapsed ? 'collapsed' : ''}`;

    const headerEl = document.createElement('div');
    headerEl.className = 'tree-group-header';
    headerEl.dataset.groupPath = path;
    headerEl.title = `Group: ${path} (Click to toggle, right-click for options)`;

    // Drop Target Handlers
    headerEl.addEventListener('dragover', (e) => {
      e.preventDefault();
      e.dataTransfer.dropEffect = 'move';
      headerEl.classList.add('drag-over');
    });

    headerEl.addEventListener('dragleave', () => {
      headerEl.classList.remove('drag-over');
    });

    headerEl.addEventListener('drop', async (e) => {
      e.preventDefault();
      headerEl.classList.remove('drag-over');
      try {
        const data = JSON.parse(e.dataTransfer.getData('application/json'));
        if (data && data.sessionId) {
          await moveSessionToGroup(data.sessionId, data.sessionHost, path);
          const sess = state.sessions.find(s => s.id === data.sessionId);
          if (sess && isSessionDone(sess)) {
            await setSessionDoneState(data.sessionId, data.sessionHost, false);
          }
          if (sess && isSessionLater(sess)) {
            await setSessionLaterState(data.sessionId, data.sessionHost, false);
          }
        }
      } catch (err) {
        console.error('Drop error:', err);
      }
    });

    headerEl.addEventListener('click', () => {
      state.lastActiveGroup = path;
      if (state.collapsedGroups.has(path)) {
        state.collapsedGroups.delete(path);
      } else {
        state.collapsedGroups.add(path);
      }
      saveCollapsedGroups();
      renderTree();
    });

    headerEl.addEventListener('contextmenu', (e) => {
      e.preventDefault();
      e.stopPropagation();
      showGroupContextMenu(e.clientX, e.clientY, path);
    });

    const chevron = document.createElement('span');
    chevron.className = 'tree-group-chevron';
    chevron.textContent = '▼';

    const title = document.createElement('span');
    title.className = 'tree-group-title';
    title.textContent = leafName;

    headerEl.appendChild(chevron);
    headerEl.appendChild(title);
    groupEl.appendChild(headerEl);

    // Children Container
    const childrenEl = document.createElement('div');
    childrenEl.className = 'tree-group-children';

    if (!isCollapsed) {
      // 3a. Direct Sessions matching this exact path (partitioned into active, later, and done)
      const directSessions = sortSessionsByInteraction(sessionsByPath.get(path) || []);
      const activeSessions = [];
      const laterSessions = [];
      const doneSessions = [];

      directSessions.forEach(sess => {
        if (isSessionDone(sess)) {
          doneSessions.push(sess);
        } else if (isSessionLater(sess)) {
          laterSessions.push(sess);
        } else {
          activeSessions.push(sess);
        }
      });

      appendCategorizedActiveSessions(childrenEl, path, activeSessions);

      // 3b. Later Subsection (if any sessions in Later state)
      if (laterSessions.length > 0) {
        childrenEl.appendChild(renderLaterSection(path, laterSessions));
      }

      // 3c. Done Subsection (if any sessions in Done state)
      if (doneSessions.length > 0) {
        childrenEl.appendChild(renderDoneSection(path, doneSessions));
      }

      // 3d. Direct Child Subgroups (nested recursive call)
      let childSubgroupsCount = 0;
      sortedGroupPaths.forEach(childPath => {
        if (childPath.startsWith(path + '/')) {
          const subparts = childPath.substring(path.length + 1).split('/');
          if (subparts.length === 1) { // direct descendant
            childSubgroupsCount++;
            const childEl = renderGroupBranch(childPath, indentLevel + 1);
            childrenEl.appendChild(childEl);
          }
        }
      });

      // 3e. Empty group placeholder hint
      if (activeSessions.length === 0 && laterSessions.length === 0 && doneSessions.length === 0 && childSubgroupsCount === 0) {
        const emptyHint = document.createElement('div');
        emptyHint.className = 'tree-group-empty-hint';
        emptyHint.textContent = 'Empty group (drag sessions here or right-click to spawn)';
        childrenEl.appendChild(emptyHint);
      }
    }

    groupEl.appendChild(childrenEl);
    return groupEl;
  }

  if (activeWorkspace) {
    const wsPrefix = activeWorkspace.name + '/';
    const projectPaths = sortedGroupPaths.filter(path => {
      if (!path.toLowerCase().startsWith(wsPrefix.toLowerCase())) return false;
      const rel = path.slice(wsPrefix.length);
      return rel.length > 0 && !rel.includes('/');
    });
    const directWsSessions = [];
    sessionsByPath.forEach((list, key) => {
      if (key && key.toLowerCase() === activeWorkspace.name.toLowerCase()) {
        directWsSessions.push(...list);
      }
    });

    if (projectPaths.length === 0 && directWsSessions.length === 0 && !supervisorsOnly) {
      const emptyBox = document.createElement('div');
      emptyBox.className = 'tree-group-empty-hint';
      emptyBox.style.padding = '16px 12px';
      emptyBox.style.textAlign = 'center';
      emptyBox.innerHTML = `<div style="margin-bottom:8px;">No projects in <strong>${escapeHtml(activeWorkspace.name)}</strong></div>`;
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'btn btn-secondary btn-sm';
      btn.textContent = '+ New Project';
      btn.addEventListener('click', () => showNewGroupModal(`${activeWorkspace.name}/`));
      emptyBox.appendChild(btn);
      treeRoot.appendChild(emptyBox);
    } else {
      if (directWsSessions.length > 0) {
        appendCategorizedActiveSessions(treeRoot, activeWorkspace.name, sortSessionsByInteraction(directWsSessions));
      }
      projectPaths.forEach(path => {
        treeRoot.appendChild(renderGroupBranch(path, 0));
      });
    }
  } else {
    sortedGroupPaths.forEach(path => {
      if (!path.includes('/')) {
        treeRoot.appendChild(renderGroupBranch(path, 0));
      }
    });
  }

  // 5. Render Unassigned Group if non-empty (sorted by newest/active interaction first)
  if (unassigned.length > 0) {
    const unassignedPath = 'Unassigned';
    const isCollapsed = query ? false : state.collapsedGroups.has(unassignedPath);

    const groupEl = document.createElement('div');
    groupEl.className = `tree-group-node ${isCollapsed ? 'collapsed' : ''}`;

    const headerEl = document.createElement('div');
    headerEl.className = 'tree-group-header';
    headerEl.textContent = '▼ Unassigned';
    headerEl.addEventListener('click', () => {
      if (state.collapsedGroups.has(unassignedPath)) {
        state.collapsedGroups.delete(unassignedPath);
      } else {
        state.collapsedGroups.add(unassignedPath);
      }
      saveCollapsedGroups();
      renderTree();
    });

    groupEl.appendChild(headerEl);

    const childrenEl = document.createElement('div');
    childrenEl.className = 'tree-group-children';
    if (!isCollapsed) {
      const sortedUnassigned = sortSessionsByInteraction(unassigned);
      const activeUnassigned = [];
      const laterUnassigned = [];
      const doneUnassigned = [];

      sortedUnassigned.forEach(sess => {
        if (isSessionDone(sess)) {
          doneUnassigned.push(sess);
        } else if (isSessionLater(sess)) {
          laterUnassigned.push(sess);
        } else {
          activeUnassigned.push(sess);
        }
      });

      appendCategorizedActiveSessions(childrenEl, 'Unassigned', activeUnassigned);

      if (laterUnassigned.length > 0) {
        childrenEl.appendChild(renderLaterSection('Unassigned', laterUnassigned));
      }

      if (doneUnassigned.length > 0) {
        childrenEl.appendChild(renderDoneSection('Unassigned', doneUnassigned));
      }
    }

    groupEl.appendChild(childrenEl);
    treeRoot.appendChild(groupEl);
  }
  commitTree();
}

// Create Interactive Draggable Session Card with Agent Badge & Context Menu
function createSessionRowElement(session) {
  const row = document.createElement('div');
  row.className = 'session-item';
  row.draggable = true;
  row.dataset.sessionId = session.id;
  if (state.activeTabId === session.id) {
    row.classList.add('active-tab');
  }

  // Drag start event
  row.addEventListener('dragstart', (e) => {
    state.draggedSession = session;
    row.classList.add('dragging');
    e.dataTransfer.setData('application/json', JSON.stringify({
      sessionId: session.id,
      sessionHost: session.host || getSelfHostName(),
      sessionPath: session.node_path || ''
    }));
    e.dataTransfer.effectAllowed = 'move';
  });

  row.addEventListener('dragend', () => {
    row.classList.remove('dragging');
    state.draggedSession = null;
  });

  // Click: Open interactive terminal tab (connects/resumes session automatically)
  row.addEventListener('click', () => {
    openSessionInTab(session);
  });

  // Right-Click Context Menu
  row.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    e.stopPropagation();
    showContextMenu(e.clientX, e.clientY, session);
  });

  const isManaged = session.managed || (session.tmux_name && session.state !== 4);
  const sessionFullName = session.name || session.agent || 'Unnamed Session';
  
  // Tooltip on hover displays the complete un-truncated session name
  row.title = sessionFullName;

  const left = document.createElement('div');
  left.className = 'session-item-left';

  const dot = document.createElement('span');
  dot.className = 'session-state-dot';
  dot.innerHTML = getStateEmoji(session);
  const bgRunning = typeof session.running_subagents === 'number' ? session.running_subagents : 0;
  const stateStr = session.state === 1 ? 'Work in progress (agent is working)' : (session.state === 2 ? 'Waiting for feedback (agent is asking a question)' : (session.state === 3 ? (bgRunning > 0 ? `Waiting on ${bgRunning} background task(s) / subagent(s)` : 'Idle (ready for prompt)') : (session.state === 4 ? 'Ended (process terminated)' : (session.state === 5 ? 'Failed (process error)' : 'Not connected / Status unknown'))));
  dot.title = `Status: ${stateStr}\nMode: ${isManaged ? 'Live tmux session' : 'Observed process/transcript'}`;

  if (session.is_unread) {
    row.classList.add('session-unread');
    const unreadDot = document.createElement('span');
    unreadDot.className = 'unread-dot';
    unreadDot.title = 'Unread state update (click to view)';
    left.appendChild(unreadDot);
  }

  if (session.archived) {
    row.classList.add('session-archived');
  }

  if (isSessionDone(session)) {
    row.classList.add('is-done');
  }

  if (isSessionLater(session)) {
    row.classList.add('is-later');
  }

  if (session.is_supervisor) {
    row.classList.add('session-supervisor');
  } else if (session.current_task_id) {
    row.classList.add('session-task');
  }

  const name = document.createElement('span');
  name.className = 'session-name';
  const displayTitle = (session.is_supervisor && !String(sessionFullName).trim().startsWith('⚓'))
    ? `⚓ ${sessionFullName}`
    : sessionFullName;
  name.textContent = displayTitle;
  name.title = displayTitle;

  left.appendChild(dot);
  left.appendChild(name);

  const right = document.createElement('div');
  right.className = 'session-item-right';

  if (session.current_task_id && !session.is_supervisor) {
    const taskBadge = document.createElement('span');
    taskBadge.className = 'badge-task';
    let badgeText = '📋';
    let taskTitle = session.current_task_id;
    if (state.tasks && Array.isArray(state.tasks)) {
      const task = state.tasks.find(t => t.id === session.current_task_id);
      if (task) {
        taskTitle = task.title || session.current_task_id;
        const kindIcon = task.task_kind === 'design' ? '🎨' : '⚙️';
        let activeNode = '';
        if (task.workers) {
          const w = task.workers.find(worker => worker.session_id === session.id);
          if (w && w.workflow_node) activeNode = w.workflow_node;
        }
        if (!activeNode && task.workstreams) {
          const ws = task.workstreams.find(s => s.workflow_node);
          if (ws) activeNode = ws.workflow_node;
        }
        badgeText = activeNode ? `${kindIcon} ${activeNode}` : kindIcon;
      }
    }
    taskBadge.textContent = badgeText;
    taskBadge.title = `Bound to Task: ${taskTitle}`;
    right.appendChild(taskBadge);
  }

  if (isSessionLater(session)) {
    const laterBadge = document.createElement('span');
    laterBadge.className = 'badge-later';
    laterBadge.textContent = '⏳';
    laterBadge.title = 'Parked for Later';
    right.appendChild(laterBadge);
  }

  if (session.archived) {
    const archBadge = document.createElement('span');
    archBadge.className = 'badge-archived';
    archBadge.textContent = '📦';
    archBadge.title = 'Archived Session';
    right.appendChild(archBadge);
  }

  // Agent badge with provider icon (compact icon-only with tooltip)
  const agentBadge = document.createElement('span');
  agentBadge.innerHTML = getAgentBadgeHtml(session.agent, true);
  right.appendChild(agentBadge);

  // Account badge (omitted for default profile)
  const rawAccount = session.account_id ? session.account_id.split(':').pop() : '';
  if (rawAccount && rawAccount !== 'default') {
    const accBadge = document.createElement('span');
    accBadge.className = 'badge-account';
    accBadge.textContent = rawAccount;
    accBadge.title = `Profile: ${rawAccount}`;
    right.appendChild(accBadge);
  }

  if (session.context_pct > 0) {
    const ctxBadge = document.createElement('span');
    ctxBadge.className = 'badge-ctx';
    ctxBadge.textContent = `${session.context_pct}%`;
    ctxBadge.title = `Context Window Used: ${session.context_pct}%`;

    const settings = state.settings || {};
    const handoverEnabled = settings.handover_suggestion_enabled !== 'false';
    const handoverThreshold = parseInt(settings.handover_threshold_pct || '60', 10);

    if (session.context_pct >= 80) {
      ctxBadge.classList.add('context-danger');
    } else if (session.context_pct >= handoverThreshold) {
      ctxBadge.classList.add('context-warning');
    }

    right.appendChild(ctxBadge);

    if (handoverEnabled && session.context_pct >= handoverThreshold && (session.managed || session.tmux_name) && session.state !== 'ended') {
      const btnHandover = document.createElement('button');
      btnHandover.className = 'btn-handover-quick';
      btnHandover.innerHTML = '🔄 Handover';
      btnHandover.title = `Context is at ${session.context_pct}%. Click to rotate to a clean turn with automated handover briefing.`;
      btnHandover.addEventListener('click', (e) => {
        e.stopPropagation();
        openHandoverModal(session.id);
      });
      right.appendChild(btnHandover);
    }
  }

  if (session.host && !isLocalHost(session.host)) {
    const hostBadge = document.createElement('span');
    hostBadge.className = 'badge-host';
    hostBadge.textContent = `@${formatHostLabel(session.host)}`;
    hostBadge.title = `Host: @${formatHostLabel(session.host)}`;
    right.appendChild(hostBadge);
  }

  const timeRel = formatRelativeTime(session.last_event_at || session.started_at);
  if (timeRel) {
    const timeBadge = document.createElement('span');
    timeBadge.className = 'badge-time';
    const d = new Date(session.last_event_at || session.started_at);
    const diffHour = (new Date() - d) / (1000 * 60 * 60);
    if (diffHour < 1) timeBadge.classList.add('time-recent');
    else if (diffHour < 24) timeBadge.classList.add('time-today');
    timeBadge.textContent = timeRel;
    timeBadge.title = `Last Activity: ${formatFullDateTime(session.last_event_at || session.started_at)}`;
    right.appendChild(timeBadge);
  }

  row.appendChild(left);
  row.appendChild(right);
  return row;
}

// Move Session to Group via API

export {
  getSessionTimestamp,
  sortSessionsByInteraction,
  isSessionLater,
  isSessionDone,
  isSessionAutoArchived,
  isLaterSectionCollapsed,
  toggleLaterSection,
  renderLaterSection,
  isDoneSectionCollapsed,
  toggleDoneSection,
  renderDoneSection,
  renderTree,
  scheduleRenderTree,
  updateTreeActiveSelection,
  updateTreeSessionUnread,
  createSessionRowElement
};
