import { state } from './state.js';
import { getActiveWorkspace, resolveWorkspaceHierarchyTarget, buildSessionSpawnPayload } from './workspaces.js';
import { fetchTasks, createTask, updateTask, deleteTask, fetchStandup, mergeTaskPR, fetchAgentStatuses, provisionAgents, fetchAllAgentStatuses, provisionAllHosts, syncSkillsRepo, fetchTaskDeliverable, fetchSessions } from './api.js';
import { escapeHtml, getSelfHostName, renderMarkdown } from './utils.js';
import { attachCodeBlockCopyButtons, CHAT_IMAGE_EXTS, getChatFileContentUrl, linkifyChatFiles, openChatFileInApp } from './chat.js';
import { openMediaLightbox } from './media-lightbox.js';
import { activateTab, openSessionInTab } from './tabs.js';
import { showModal, hideModal } from './modals.js';
import { renderTree } from './tree.js';
import { computeStatusTransitionPatch, initKanbanDragAndDrop, isTaskDragging } from './tasks-dnd.js';
import {
  getCanonicalTaskProject,
  getCanonicalTaskNodePath,
  matchesTaskProjectFilter,
  collectSelectableNodePaths,
  computeDefaultNewTaskNodePath,
  buildProjectNodeSelectorHtml,
  wireProjectNodeSelector,
  readSelectedNodePath,
  showMoveTaskModal,
} from './tasks-project.js';

let boardTasks = [];
let currentGroupFilter = 'all';
let currentProjectFilter = 'all';
let currentSearchQuery = '';
let currentMode = 'workspace';
let showAllDoneTasks = false;
let pendingRefreshAfterDrag = false;

export function getGroupIcon(groupName) {
  if (!groupName) return '📁';
  const g = groupName.toLowerCase();
  if (g.includes('personal')) return '👤';
  if (g.includes('mode') || g.includes('work')) return '🏢';
  return '📁';
}

export function getDiscoveredTopGroups() {
  const groupMap = new Map();
  // 1. Discovered from registered tree nodes
  if (state.treeNodes && Array.isArray(state.treeNodes)) {
    state.treeNodes.forEach(n => {
      if (n.path) {
        const top = n.path.split('/')[0].trim();
        if (top && top !== 'Unassigned' && !groupMap.has(top.toLowerCase())) {
          groupMap.set(top.toLowerCase(), top);
        }
      }
    });
  }
  // 2. Discovered from current tasks on board
  boardTasks.forEach(t => {
    if (t.group_name && t.group_name.trim()) {
      const g = t.group_name.trim();
      if (!groupMap.has(g.toLowerCase())) {
        groupMap.set(g.toLowerCase(), g);
      }
    }
  });
  if (groupMap.size === 0) {
    groupMap.set('personal', 'Personal');
    groupMap.set('modemobile', 'Modemobile');
  }
  const sorted = Array.from(groupMap.values()).sort((a, b) => a.localeCompare(b));
  // If currentGroupFilter is set to a group that no longer exists, reset to 'all'
  if (!getActiveWorkspace(state) && currentGroupFilter !== 'all' && !sorted.some(g => g.toLowerCase() === currentGroupFilter.toLowerCase())) {
    currentGroupFilter = 'all';
  }
  return sorted;
}

export function syncWorkBoardToActiveWorkspace() {
  const activeWs = getActiveWorkspace(state);
  const nextGroup = activeWs ? activeWs.name : 'all';
  if (currentGroupFilter !== nextGroup) {
    currentGroupFilter = nextGroup;
    currentProjectFilter = 'all';
  }
  renderGroupFilters();
  updateProjectFilterDropdown();
  if (currentMode === 'workboard') {
    renderWorkBoard();
  }
}

export function renderGroupFilters() {
  const container = document.getElementById('taskGroupFilters');
  if (!container) return;

  const activeWs = getActiveWorkspace(state);
  if (activeWs) {
    currentGroupFilter = activeWs.name;
    container.style.display = 'none';
    return;
  }
  container.style.display = '';

  const groups = getDiscoveredTopGroups();
  let html = `<button class="task-group-filter-btn ${currentGroupFilter === 'all' ? 'active' : ''}" data-group="all">All Work</button>`;

  groups.forEach(g => {
    const isActive = currentGroupFilter.toLowerCase() === g.toLowerCase();
    const icon = getGroupIcon(g);
    html += `<button class="task-group-filter-btn ${isActive ? 'active' : ''}" data-group="${escapeHtml(g)}">${icon} ${escapeHtml(g)}</button>`;
  });

  container.innerHTML = html;

  container.querySelectorAll('.task-group-filter-btn').forEach(btn => {
    btn.addEventListener('click', () => {
      container.querySelectorAll('.task-group-filter-btn').forEach(b => b.classList.remove('active'));
      btn.classList.add('active');
      currentGroupFilter = btn.getAttribute('data-group') || 'all';
      updateProjectFilterDropdown();
      renderWorkBoard();
    });
  });
}

export function getAppMode() {
  return currentMode;
}

import { refreshNotes } from './notes.js';

export function switchAppMode(mode) {
  currentMode = mode;
  const workspaceView = document.getElementById('workspaceView');
  const workBoardView = document.getElementById('workBoardView');
  const notesView = document.getElementById('notesView');
  const btnWorkspace = document.getElementById('btnModeWorkspace');
  const btnWorkBoard = document.getElementById('btnModeWorkBoard');
  const btnNotes = document.getElementById('btnModeNotes');

  if (mode === 'workboard') {
    if (workspaceView) workspaceView.style.display = 'none';
    if (notesView) notesView.style.display = 'none';
    if (workBoardView) workBoardView.style.display = 'flex';
    btnWorkspace?.classList.remove('active');
    btnNotes?.classList.remove('active');
    btnWorkBoard?.classList.add('active');
    refreshWorkBoard();
  } else if (mode === 'notes') {
    if (workspaceView) workspaceView.style.display = 'none';
    if (workBoardView) workBoardView.style.display = 'none';
    if (notesView) notesView.style.display = 'flex';
    btnWorkspace?.classList.remove('active');
    btnWorkBoard?.classList.remove('active');
    btnNotes?.classList.add('active');
    refreshNotes({ federated: true });
  } else {
    if (workBoardView) workBoardView.style.display = 'none';
    if (notesView) notesView.style.display = 'none';
    if (workspaceView) workspaceView.style.display = 'flex';
    btnWorkBoard?.classList.remove('active');
    btnNotes?.classList.remove('active');
    btnWorkspace?.classList.add('active');
    // Dispatch window resize event so Xterm.js fit addon re-fits terminal layout
    window.dispatchEvent(new Event('resize'));
  }
}

export async function refreshWorkBoard() {
  if (isTaskDragging()) {
    pendingRefreshAfterDrag = true;
    return;
  }
  try {
    const tasks = await fetchTasks({ reconcilePRs: true });
    if (Array.isArray(tasks)) {
      boardTasks = tasks;
      state.tasks = boardTasks;
      try { renderTree(); } catch (_) {}
    }
  } catch (err) {
    console.warn('Failed to refresh tasks:', err);
  }
  renderGroupFilters();
  updateProjectFilterDropdown();
  renderWorkBoard();
}

function updateProjectFilterDropdown() {
  const select = document.getElementById('taskProjectFilter');
  if (!select) return;

  const previousValue = select.value || 'all';
  const projects = new Set();

  // 1. Projects from registered treeNodes under selected group
  if (state.treeNodes && Array.isArray(state.treeNodes)) {
    state.treeNodes.forEach(n => {
      if (n.path) {
        const parts = n.path.split('/');
        const top = parts[0].trim();
        if (top && top !== 'Unassigned') {
          if (currentGroupFilter === 'all' || top.toLowerCase() === currentGroupFilter.toLowerCase()) {
            if (parts.length > 1) {
              projects.add(parts.slice(1).join('/'));
            } else {
              projects.add(top);
            }
          }
        }
      }
    });
  }

  // 2. Projects from current tasks on board
  boardTasks.forEach(t => {
    const cp = getCanonicalTaskProject(t);
    if (cp) {
      if (currentGroupFilter === 'all' || ((t.group_name || 'Personal').toLowerCase() === currentGroupFilter.toLowerCase())) {
        projects.add(cp);
      }
    }
  });

  let html = '<option value="all">All Projects</option>';
  Array.from(projects).sort((a, b) => a.localeCompare(b)).forEach(p => {
    const selected = p === previousValue ? 'selected' : '';
    html += `<option value="${escapeHtml(p)}" ${selected}>${escapeHtml(p)}</option>`;
  });
  select.innerHTML = html;

  if (previousValue !== 'all' && !projects.has(previousValue)) {
    select.value = 'all';
  }
  currentProjectFilter = select.value;
}

export function renderWorkBoard() {
  const colNew = document.getElementById('colNewTasks');
  const colInProgress = document.getElementById('colInProgressTasks');
  const colReview = document.getElementById('colReviewTasks');
  const colDone = document.getElementById('colDoneTasks');

  const countNew = document.getElementById('countNewTasks');
  const countInProgress = document.getElementById('countInProgressTasks');
  const countReview = document.getElementById('countReviewTasks');
  const countDone = document.getElementById('countDoneTasks');

  if (!colNew || !colInProgress || !colReview || !colDone) return;

  const activeWs = getActiveWorkspace(state);
  const filtered = boardTasks.filter(t => {
    if (activeWs && t.workspace_id) {
      if (t.workspace_id !== activeWs.id) return false;
      if (currentProjectFilter !== 'all' && !matchesTaskProjectFilter(t, 'all', currentProjectFilter)) {
        return false;
      }
    } else if (!matchesTaskProjectFilter(t, currentGroupFilter, currentProjectFilter)) {
      return false;
    }

    // Search Query
    if (currentSearchQuery.trim()) {
      const q = currentSearchQuery.toLowerCase();
      const matchTitle = (t.title || '').toLowerCase().includes(q);
      const matchNotes = (t.notes || '').toLowerCase().includes(q);
      const matchBranch = (t.branch || '').toLowerCase().includes(q);
      const matchRefs = (t.external_refs || []).some(r => (r.ref_key || '').toLowerCase().includes(q));
      if (!matchTitle && !matchNotes && !matchBranch && !matchRefs) return false;
    }

    return true;
  });

  // Sort tasks by updated_at descending
  filtered.sort((a, b) => (new Date(b.updated_at || 0)) - (new Date(a.updated_at || 0)));

  // Simple ID dedup
  const seenIds = new Set();
  const dedupedTasks = [];
  filtered.forEach(task => {
    if (task.id && !seenIds.has(task.id)) {
      seenIds.add(task.id);
      dedupedTasks.push(task);
    }
  });

  const columns = {
    NEW: [],
    IN_PROGRESS: [],
    REVIEW: [],
    DONE: []
  };

  dedupedTasks.forEach(task => {
    const status = (task.status || 'NEW').toUpperCase();
    if (columns[status]) {
      columns[status].push(task);
    } else {
      columns.NEW.push(task);
    }
  });

  // Cap DONE Column to Last 7 Days
  const nowMs = Date.now();
  const sevenDaysMs = 7 * 24 * 3600 * 1000;
  const recentDoneTasks = [];
  const olderDoneTasks = [];

  columns.DONE.forEach(t => {
    const ts = new Date(t.completed_at || t.updated_at || 0).getTime();
    if (nowMs - ts <= sevenDaysMs) {
      recentDoneTasks.push(t);
    } else {
      olderDoneTasks.push(t);
    }
  });

  const displayedDoneTasks = showAllDoneTasks ? columns.DONE : recentDoneTasks;
  const olderDoneCount = olderDoneTasks.length;

  // Update counts
  if (countNew) countNew.textContent = columns.NEW.length;
  if (countInProgress) countInProgress.textContent = columns.IN_PROGRESS.length;
  if (countReview) countReview.textContent = columns.REVIEW.length;
  if (countDone) countDone.textContent = columns.DONE.length;

  // Render cards for each column
  colNew.innerHTML = renderTaskCards(columns.NEW);
  colInProgress.innerHTML = renderTaskCards(columns.IN_PROGRESS);
  colReview.innerHTML = renderTaskCards(columns.REVIEW);

  let doneHtml = renderTaskCards(displayedDoneTasks);
  if (olderDoneCount > 0) {
    doneHtml += `<button class="btn btn-secondary btn-xs" id="btnToggleOlderDone" style="width:100%; margin-top:8px;">${showAllDoneTasks ? 'Hide older completed tasks' : `Show older (${olderDoneCount})`}</button>`;
  }
  colDone.innerHTML = doneHtml;

  // Attach card event listeners
  attachCardEventListeners();
}

function safeUrl(rawUrl) {
  if (!rawUrl || typeof rawUrl !== 'string') return '#';
  const trimmed = rawUrl.trim();
  if (trimmed.startsWith('https://') || trimmed.startsWith('http://') || trimmed.startsWith('/v1/') || trimmed.startsWith('#')) {
    return trimmed;
  }
  return '#';
}

export function getDeliverableIcon(d) {
  if (!d) return '📦';
  const provider = (d.provider || '').toLowerCase();
  if (provider === 'gdocs') return '📄';
  if (provider === 'gslides') return '📊';
  if (provider === 'gsheets') return '📈';
  if (provider === 'gdrive') return '📁';
  if (provider === 'claude_artifact') return '🟠';
  if (provider === 'github') return '🐙';

  const kind = (d.kind || '').toLowerCase();
  if (kind === 'learnings') return '🧠';
  if (kind === 'plan') return '📋';
  if (kind === 'prd') return '📝';
  if (kind === 'retro' || kind === 'retrospective') return '🔍';
  if (kind === 'html_ui' || kind === 'mockup') return '🎨';
  if (kind === 'video') return '📹';
  if (kind === 'screenshot') return '🖼️';
  return '📦';
}

export function getDeliverableCwd(filePath) {
  if (!filePath || typeof filePath !== 'string') return '';
  let trimmed = filePath.trim();
  if (!trimmed) return '';
  if (trimmed.startsWith('file://localhost/')) {
    trimmed = '/' + trimmed.slice('file://localhost/'.length);
  } else if (trimmed.startsWith('file://')) {
    trimmed = trimmed.slice('file://'.length);
  }
  if (/^\/[A-Za-z]:/.test(trimmed)) {
    trimmed = trimmed.slice(1);
  }
  const lastSlash = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'));
  if (lastSlash === -1) return '';
  if (lastSlash === 0) return trimmed[0];
  if (lastSlash === 2 && trimmed[1] === ':') return trimmed.slice(0, 3);
  return trimmed.slice(0, lastSlash);
}

export function isImageDeliverable(deliverable) {
  if (!deliverable || deliverable.url || !deliverable.file_path) return false;
  const cleanPath = String(deliverable.file_path).split(/[?#]/)[0];
  const base = cleanPath.split(/[\\/]/).pop() || '';
  const dotIdx = base.lastIndexOf('.');
  const hasExt = dotIdx > 0 && dotIdx < base.length - 1;
  const ext = hasExt ? base.slice(dotIdx + 1).toLowerCase() : '';
  if (CHAT_IMAGE_EXTS.has(ext)) return true;
  return deliverable.kind === 'screenshot' && !hasExt;
}

export function openImageDeliverableLightbox(deliverable) {
  if (!deliverable || !deliverable.file_path) return false;
  // Omit cwd: file_path already carries its own directory prefix, so passing cwd would double relative paths.
  const session = { host: deliverable.host || '' };
  const url = getChatFileContentUrl(deliverable.file_path, session);
  const filename = deliverable.file_path.split(/[\\/]/).pop() || deliverable.title || 'image';
  return openMediaLightbox(
    [{
      kind: 'image',
      url,
      filePath: deliverable.file_path,
      filename,
      caption: deliverable.title || '',
      session
    }],
    0,
    { openInApp: openChatFileInApp }
  );
}

export function showDeliverableContentModal(deliverable) {
  if (!deliverable) return;
  const content = deliverable.content_md || '';
  const cwd = getDeliverableCwd(deliverable.file_path);
  let externalLinkBtn = '';
  if (deliverable.url || deliverable.file_path) {
    const targetUrl = deliverable.url ? safeUrl(deliverable.url) : getChatFileContentUrl(deliverable.file_path, { host: deliverable.host || '' });
    externalLinkBtn = `<a href="${escapeHtml(targetUrl)}" target="_blank" rel="noopener noreferrer" class="btn btn-primary">↗ Open External Link</a>`;
  }
  showModal(deliverable.title || 'Deliverable Content', `
    <div style="max-height: 70vh; overflow-y: auto; padding: 12px; background: var(--bg-card); border-radius: 6px; border: 1px solid var(--border-color);">
      <div class="markdown-body" id="mDeliverableMarkdownBody">${renderMarkdown(content)}</div>
    </div>
  `, `
    ${externalLinkBtn}
    <button class="btn btn-secondary" id="mBtnCloseDeliverableModal">Close</button>
  `);
  const bodyEl = document.getElementById('mDeliverableMarkdownBody');
  if (bodyEl) {
    attachCodeBlockCopyButtons(bodyEl);
    linkifyChatFiles(bodyEl, { host: deliverable.host || '', cwd });
  }
  document.getElementById('mBtnCloseDeliverableModal')?.addEventListener('click', hideModal);
}

function renderTaskCards(tasks) {
  if (tasks.length === 0) {
    return `<div class="kanban-empty-state">No tasks</div>`;
  }

  return tasks.map(task => {
    const cardStatus = (task.status || 'NEW').toUpperCase();
    const trackerBadges = (task.external_refs || []).map(ref => {
      const icon = ref.tracker === 'jira' ? '🔷' : ref.tracker === 'linear' ? '📐' : '🔗';
      const cleanUrl = safeUrl(ref.url);
      return `<a draggable="false" href="${escapeHtml(cleanUrl)}" target="_blank" rel="noopener noreferrer" class="task-tracker-badge" title="${escapeHtml(ref.tracker)}: ${escapeHtml(ref.ref_key)}">${icon} ${escapeHtml(ref.ref_key)}</a>`;
    }).join(' ');

    const projectLabel = getCanonicalTaskProject(task);
    const projectTag = projectLabel
      ? `<button type="button" class="task-project-tag" data-move-task-id="${escapeHtml(task.id)}" title="Click to move task to another project node">${escapeHtml(projectLabel)}</button>`
      : '';
    const kindBadge = task.task_kind === 'design'
      ? `<span class="task-kind-badge" title="Design Task">🎨 Design</span>`
      : `<span class="task-kind-badge" title="Code Task">⚙️ Code</span>`;

    let activeWorkflowNode = '';
    if (task.workers) {
      for (const w of task.workers) {
        if (w.workflow_node) {
          activeWorkflowNode = w.workflow_node;
          break;
        }
      }
    }
    if (!activeWorkflowNode && task.workstreams) {
      for (const ws of task.workstreams) {
        if (ws.workflow_node) {
          activeWorkflowNode = ws.workflow_node;
          break;
        }
      }
    }
    const nodeBadge = activeWorkflowNode ? `<span class="task-node-badge" title="dev-workflow ${escapeHtml(activeWorkflowNode)}">[${escapeHtml(activeWorkflowNode)}]</span>` : '';

    const substatusDot = getSubstatusBadge(task.substatus);

    const workerPills = (task.workers || []).map(w => {
      const activeClass = w.is_active ? 'active' : 'idle';
      const icon = w.agent?.includes('claude') ? '🟠' : w.agent?.includes('antigravity') ? '🟣' : w.agent?.includes('grok') ? '⚪' : '🟢';
      const nodeText = w.workflow_node ? ` [${escapeHtml(w.workflow_node)}]` : '';
      return `<button class="task-worker-pill ${activeClass}" data-session-id="${escapeHtml(w.session_id)}" title="Focus session: ${escapeHtml(w.session_id)}">
        ${icon} ${escapeHtml(w.agent || 'agent')}${nodeText} @${escapeHtml(w.host || 'local')}
      </button>`;
    }).join('');

    const workstreamsHtml = (task.workstreams || []).length > 0 ? `<div class="task-workstreams-bar">` + (task.workstreams || []).map(ws => {
      const cleanStatus = (ws.status || 'new').toLowerCase().replace(/[^a-z0-9_]/g, '');
      const statusClass = `status-${cleanStatus}`;
      const icon = ws.status === 'DONE' ? '✓' : ws.status === 'IN_PROGRESS' ? '▶' : ws.status === 'QUEUED' ? '⏳' : '○';
      const nodeLabel = ws.workflow_node ? ` [${escapeHtml(ws.workflow_node)}]` : '';
      const depTitle = ws.depends_on ? ` (depends on: ${escapeHtml(ws.depends_on)})` : '';
      return `<span class="task-workstream-pill ${statusClass}" title="${escapeHtml(ws.repo_node_path)}: ${escapeHtml(ws.status)}${depTitle}">
        ${icon} ${escapeHtml(ws.repo_node_path)}${nodeLabel}
      </span>`;
    }).join('') + `</div>` : '';

    const deliverablesHtml = (task.deliverables || []).map((d, idx) => {
      const kindIcon = getDeliverableIcon(d);
      const isContentMD = !!(d.has_content_md || (d.content_md && d.content_md.trim()));
      if (isContentMD) {
        return `<button class="task-deliverable-chip btn-view-deliverable-md" data-task-id="${escapeHtml(task.id)}" data-del-id="${escapeHtml(d.id || '')}" data-del-idx="${idx}" title="View ${escapeHtml(d.title)}">
          ${kindIcon} ${escapeHtml(d.title)}
        </button>`;
      }
      if (isImageDeliverable(d)) {
        return `<button class="task-deliverable-chip btn-view-deliverable-img" data-task-id="${escapeHtml(task.id)}" data-del-id="${escapeHtml(d.id || '')}" data-del-idx="${idx}" title="Preview ${escapeHtml(d.title)}">
          ${kindIcon} ${escapeHtml(d.title)}
        </button>`;
      }
      const targetUrl = d.url
        ? safeUrl(d.url)
        : (d.file_path ? getChatFileContentUrl(d.file_path, { host: d.host || '' }) : '#');
      return `<a draggable="false" href="${escapeHtml(targetUrl)}" target="_blank" rel="noopener noreferrer" class="task-deliverable-chip" title="${escapeHtml(d.title)} (${escapeHtml(d.provider || d.kind)})">
        ${kindIcon} ${escapeHtml(d.title)}
      </a>`;
    }).join('');

    // Contextual actions
    let actionButtons = '';
    const activeWorkersCount = (task.workers || []).filter(w => w.is_active).length;
    const isStalled = task.substatus === 'stalled' || (task.status === 'IN_PROGRESS' && activeWorkersCount === 0);

    if (task.status === 'NEW') {
      actionButtons += `<div style="margin-top: 6px;">
        <button class="btn btn-primary btn-xs btn-start-task" data-task-id="${escapeHtml(task.id)}">▶ Start</button>
      </div>`;
    } else if (isStalled) {
      actionButtons += `<div class="task-blocker-callout task-blocker-callout--stalled">
        <div class="task-blocker-q task-blocker-q--stalled">⏳ <strong>Stalled:</strong> No active worker session</div>
        <div style="display: flex; gap: 6px; margin-top: 6px; flex-wrap: wrap;">
          <button class="btn btn-primary btn-xs btn-start-task" data-task-id="${escapeHtml(task.id)}">▶ Resume / Start</button>
          <button class="btn btn-secondary btn-xs btn-mark-done-quick" data-task-id="${escapeHtml(task.id)}">✓ Mark Done</button>
          <button class="btn btn-danger btn-xs btn-delete-task-quick" data-task-id="${escapeHtml(task.id)}">🗑️ Delete</button>
        </div>
      </div>`;
    } else if (task.substatus === 'plan_review') {
      actionButtons += `<div class="task-blocker-callout task-blocker-callout--plan-review">
        <div class="task-blocker-q task-blocker-q--plan-review">📋 <strong>Plan Ready:</strong> Implementation plan ready for review</div>
        <button class="btn btn-primary btn-xs btn-approve-plan" data-task-id="${escapeHtml(task.id)}">✅ Approve Plan</button>
      </div>`;
    } else if (task.substatus === 'blocked' && task.blocker_question) {
      actionButtons += `<div class="task-blocker-callout">
        <div class="task-blocker-q">⚠️ <strong>Question:</strong> ${escapeHtml(task.blocker_question)}</div>
        <button class="btn btn-warning btn-xs btn-unblock-task" data-task-id="${escapeHtml(task.id)}">💬 Answer / Unblock</button>
      </div>`;
    } else if (task.substatus === 'question') {
      actionButtons += `<div class="task-blocker-callout task-blocker-callout--question">
        <div class="task-blocker-q task-blocker-q--question">❓ <strong>Question:</strong> Agent requires decision or clarification</div>
        <button class="btn btn-warning btn-xs btn-unblock-task" data-task-id="${escapeHtml(task.id)}">💬 Answer / Unblock</button>
      </div>`;
    }

    if (task.pr_url) {
      const cleanPrUrl = safeUrl(task.pr_url);
      const canMerge = task.status !== 'DONE' && (task.status === 'REVIEW' || task.substatus === 'approved' || task.substatus === 'pr_review') && task.pr_state !== 'MERGED';
      actionButtons += `<div class="task-pr-bar">
        <a draggable="false" href="${escapeHtml(cleanPrUrl)}" target="_blank" rel="noopener noreferrer" class="task-pr-link">
          🐙 PR #${escapeHtml(String(task.pr_number || ''))} (${escapeHtml(task.pr_state || 'OPEN')})
        </a>
        ${canMerge ? `<button class="btn btn-success btn-xs btn-merge-pr" data-task-id="${escapeHtml(task.id)}" data-pr-url="${escapeHtml(cleanPrUrl)}" title="Squash and merge pull request">⚡ Merge PR</button>` : ''}
      </div>`;
    }

    const updatedAtStr = task.updated_at ? formatRelativeTime(task.updated_at) : '';

    return `
      <div class="task-card" draggable="true" data-task-id="${escapeHtml(task.id)}" data-task-status="${escapeHtml(cardStatus)}">
        <div class="task-card-header">
          <div class="task-card-tags">
            ${kindBadge}
            ${nodeBadge}
            ${trackerBadges}
            ${projectTag}
          </div>
          ${substatusDot}
        </div>
        <div class="task-card-title">${escapeHtml(task.title)}</div>
        ${task.notes ? `<div class="task-card-notes">${escapeHtml(task.notes)}</div>` : ''}
        ${workstreamsHtml}
        ${actionButtons}
        ${deliverablesHtml ? `<div class="task-card-deliverables">${deliverablesHtml}</div>` : ''}
        <div class="task-card-footer">
          <div class="task-card-workers">${workerPills}</div>
          <div class="task-card-meta">
            <span class="task-card-time">${escapeHtml(updatedAtStr)}</span>
            <button class="task-card-menu-btn" data-task-id="${escapeHtml(task.id)}" title="Task Actions">⋯</button>
          </div>
        </div>
      </div>
    `;
  }).join('');
}

function getSubstatusBadge(substatus) {
  if (!substatus) return '';
  const s = substatus.toLowerCase();
  let color = 'var(--text-muted)';
  let label = substatus.replace('_', ' ');

  if (s === 'active' || s === 'running') {
    color = 'var(--accent-green)';
    label = 'active';
  } else if (s === 'blocked') {
    color = 'var(--accent-red)';
    label = 'blocked';
  } else if (s === 'question') {
    color = 'var(--accent-amber)';
    label = 'question';
  } else if (s === 'plan_review') {
    color = 'var(--accent-cyan)';
    label = 'plan review';
  } else if (s === 'stalled') {
    color = 'var(--accent-amber)';
    label = 'stalled';
  } else if (s === 'pr_review') {
    color = 'var(--accent-amber)';
    label = 'pr review';
  } else if (s === 'approved') {
    color = 'var(--accent-cyan)';
    label = 'approved';
  } else if (s === 'task_review' || s === 'in_review') {
    color = 'var(--accent-amber)';
    label = 'review';
  } else if (s === 'completed') {
    color = 'var(--accent-green)';
    label = 'completed';
  } else if (s === 'ready') {
    color = 'var(--accent-cyan)';
    label = 'ready';
  } else if (s === 'discovered') {
    color = 'var(--text-muted)';
    label = 'discovered';
  }

  return `<span class="task-substatus-badge" style="--substatus-color: ${color};">
    <span class="substatus-dot"></span>${escapeHtml(label)}
  </span>`;
}

function formatRelativeTime(isoStr) {
  try {
    if (!isoStr) return '';
    const date = new Date(isoStr);
    if (isNaN(date.getTime())) return '';
    const now = new Date();
    const diffSec = Math.floor((now - date) / 1000);
    if (diffSec < 0 || diffSec < 60) return 'just now';
    const diffMin = Math.floor(diffSec / 60);
    if (diffMin < 60) return `${diffMin}m ago`;
    const diffHours = Math.floor(diffMin / 60);
    if (diffHours < 24) return `${diffHours}h ago`;
    const diffDays = Math.floor(diffHours / 24);
    return `${diffDays}d ago`;
  } catch (e) {
    return '';
  }
}

function attachCardEventListeners() {
  // Move task to project node
  document.querySelectorAll('[data-move-task-id]').forEach(btn => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-move-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        showMoveTaskModal({
          task,
          treeNodes: state.treeNodes || [],
          boardTasks,
          showModal,
          hideModal,
          escapeHtml,
          updateTask,
          onMoved: refreshWorkBoard,
        });
      }
    });
  });

  // 1. Worker pill clicks -> switch to workspace and activate tab
  document.querySelectorAll('.task-worker-pill').forEach(btn => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const sessionId = btn.getAttribute('data-session-id');
      if (sessionId) {
        switchAppMode('workspace');
        // Find session in state
        const session = state.sessions.find(s => s.id === sessionId);
        if (session) {
          openSessionInTab(session);
        } else {
          activateTab(sessionId);
        }
      }
    });
  });

  // 2. Task card menu / click for edit
  document.querySelectorAll('.task-card-menu-btn').forEach(btn => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) showEditTaskModal(task);
    });
  });

  // 3. Unblock button -> focus session chat
  document.querySelectorAll('.btn-unblock-task').forEach(btn => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        const activeWorker = (task.workers || []).find(w => w.is_active) || (task.workers && task.workers[0]);
        if (activeWorker && activeWorker.session_id) {
          switchAppMode('workspace');
          const sId = activeWorker.session_id;
          const session = state.sessions.find(s => s.id === sId);
          if (session) openSessionInTab(session);
          else activateTab(sId);
        }
      }
    });
  });

  // 4. Merge PR button
  document.querySelectorAll('.btn-merge-pr').forEach(btn => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const prUrl = btn.getAttribute('data-pr-url');
      if (!taskId) {
        if (prUrl) window.open(prUrl, '_blank');
        return;
      }
      const task = boardTasks.find(t => t.id === taskId);
      const taskTitle = task ? task.title : 'this task';
      if (!confirm(`Are you sure you want to squash and merge PR for "${taskTitle}"?`)) {
        return;
      }
      btn.disabled = true;
      btn.textContent = '⏳ Merging...';
      try {
        await mergeTaskPR(taskId, 'squash');
        refreshWorkBoard();
      } catch (err) {
        alert(`Failed to merge PR: ${err.message}`);
        btn.disabled = false;
        btn.textContent = '⚡ Merge PR';
      }
    });
  });

async function sendSessionRespondSafe(sessionId, action, value) {
  if (!sessionId) return;
  try {
    await fetch('/v1/sessions/respond', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id: sessionId, action, value })
    });
  } catch (_) {
    // Ignore network errors if session daemon is offline or detached
  }
}

  // 5. Approve plan button -> advances to N3 / active
  document.querySelectorAll('.btn-approve-plan').forEach(btn => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        btn.disabled = true;
        btn.textContent = '⏳ Approving...';
        try {
          await updateTask({
            ...task,
            status: 'IN_PROGRESS',
            substatus: 'active',
            workflow_node: 'N3'
          });
          const activeWorker = (task.workers || []).find(w => w.is_active) || (task.workers && task.workers[0]);
          if (activeWorker && activeWorker.session_id) {
            await sendSessionRespondSafe(activeWorker.session_id, 'answer', 'Approved. Proceed to next dev-workflow node.');
          }
          refreshWorkBoard();
        } catch (err) {
          alert(`Failed to approve plan: ${err.message}`);
          btn.disabled = false;
          btn.textContent = '✅ Approve Plan';
        }
      }
    });
  });

  // 6. Nudge stalled task button
  document.querySelectorAll('.btn-nudge-task').forEach(btn => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        btn.disabled = true;
        btn.textContent = '⏳ Nudging...';
        try {
          await updateTask({
            ...task,
            status: 'IN_PROGRESS',
            substatus: 'active'
          });
          const activeWorker = (task.workers || []).find(w => w.is_active) || (task.workers && task.workers[0]);
          if (activeWorker && activeWorker.session_id) {
            await sendSessionRespondSafe(activeWorker.session_id, 'answer', 'Continue dev-workflow from current node.');
          }
          refreshWorkBoard();
        } catch (err) {
          alert(`Failed to nudge task: ${err.message}`);
          btn.disabled = false;
          btn.textContent = '▶ Nudge';
        }
      }
    });
  });

  // 7. View deliverable Markdown modal button (with lazy loading if content_md is omitted)
  document.querySelectorAll('.btn-view-deliverable-md').forEach(btn => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const delId = btn.getAttribute('data-del-id');
      const delIdx = parseInt(btn.getAttribute('data-del-idx'), 10);
      const task = boardTasks.find(t => t.id === taskId);
      if (!task || !task.deliverables || !task.deliverables[delIdx]) return;
      const del = task.deliverables[delIdx];

      if (del.content_md && del.content_md.trim()) {
        showDeliverableContentModal(del);
      } else {
        try {
          btn.disabled = true;
          const fullDel = await fetchTaskDeliverable(del.id || delId);
          if (fullDel && fullDel.content_md) {
            del.content_md = fullDel.content_md;
          }
          showDeliverableContentModal(del);
        } catch (err) {
          alert('Failed to load deliverable content: ' + err.message);
        } finally {
          btn.disabled = false;
        }
      }
    });
  });

  // 7b. Preview image deliverable in Media Lightbox
  document.querySelectorAll('.btn-view-deliverable-img').forEach(btn => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const delIdx = parseInt(btn.getAttribute('data-del-idx'), 10);
      const task = boardTasks.find(t => t.id === taskId);
      if (!task || !task.deliverables || !task.deliverables[delIdx]) return;
      openImageDeliverableLightbox(task.deliverables[delIdx]);
    });
  });

  // 8. Start / Resume task action
  document.querySelectorAll('.btn-start-task').forEach(btn => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        showStartTaskModal(task);
      }
    });
  });

  // 9. Mark Done quick action on stalled cards
  document.querySelectorAll('.btn-mark-done-quick').forEach(btn => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        btn.disabled = true;
        try {
          await updateTask({
            ...task,
            status: 'DONE',
            substatus: 'completed',
            completed_at: new Date().toISOString()
          });
          refreshWorkBoard();
        } catch (err) {
          alert('Failed to mark task done: ' + err.message);
          btn.disabled = false;
        }
      }
    });
  });

  // 10. Delete quick action on stalled cards
  document.querySelectorAll('.btn-delete-task-quick').forEach(btn => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const taskId = btn.getAttribute('data-task-id');
      const task = boardTasks.find(t => t.id === taskId);
      if (task) {
        if (!confirm(`Are you sure you want to delete task "${task.title}"?`)) return;
        btn.disabled = true;
        try {
          await deleteTask(taskId);
          refreshWorkBoard();
        } catch (err) {
          alert('Failed to delete task: ' + err.message);
          btn.disabled = false;
        }
      }
    });
  });

  // 11. Toggle older completed tasks
  document.getElementById('btnToggleOlderDone')?.addEventListener('click', () => {
    showAllDoneTasks = !showAllDoneTasks;
    renderWorkBoard();
  });
}

export function showNewTaskModal() {
  const treeNodes = (state.treeNodes && Array.isArray(state.treeNodes)) ? state.treeNodes : [];
  const nodePaths = collectSelectableNodePaths(treeNodes, boardTasks);
  const defaultPath = computeDefaultNewTaskNodePath(nodePaths, currentGroupFilter, currentProjectFilter);

  const selectorHtml = buildProjectNodeSelectorHtml({
    selectId: 'mTaskNodePath',
    customInputId: 'mTaskCustomPath',
    nodePaths,
    currentPath: defaultPath,
    requireExplicitChoice: defaultPath === '',
    escapeHtml,
  });

  showModal('Create New Task', `
    <div style="display: flex; flex-direction: column; gap: 12px; padding: 4px;">
      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">PROJECT / TREE NODE</label>
        ${selectorHtml}
      </div>

      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">TASK TITLE</label>
        <input type="text" id="mTaskTitle" placeholder="e.g. Implement WebSocket reconnection" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 8px 10px; font-size: 13px;" />
      </div>

      <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 12px;">
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">TASK KIND</label>
          <select id="mTaskKind" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;">
            <option value="code" selected>⚙️ Code (Engineering)</option>
            <option value="design">🎨 Design (Prototyping / Research)</option>
          </select>
        </div>
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">TRACKER REF (OPTIONAL)</label>
          <input type="text" id="mTaskRefKey" placeholder="e.g. NGL-409" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;" />
        </div>
      </div>

      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">SUMMARY & NOTES</label>
        <textarea id="mTaskNotes" rows="3" placeholder="Brief summary of requirements or notes..." style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 8px 10px; font-size: 12px; font-family: inherit; resize: vertical;"></textarea>
      </div>
    </div>
  `, `
    <button class="btn btn-secondary" id="mBtnCancelTask">Cancel</button>
    <button class="btn btn-primary" id="mBtnSaveTask">Create Task</button>
  `);

  wireProjectNodeSelector(document, 'mTaskNodePath', 'mTaskCustomPath');

  document.getElementById('mBtnCancelTask')?.addEventListener('click', hideModal);
  document.getElementById('mBtnSaveTask')?.addEventListener('click', async () => {
    const title = document.getElementById('mTaskTitle')?.value?.trim();
    if (!title) {
      alert('Task title is required');
      return;
    }

    const nodePath = readSelectedNodePath(document, 'mTaskNodePath', 'mTaskCustomPath');
    if (!nodePath) {
      alert('Please select a project node');
      return;
    }

    let groupName = 'Personal';
    let projectName = 'General';
    const parts = nodePath.split('/');
    if (parts.length > 1) {
      groupName = parts[0].trim();
      projectName = parts.slice(1).join('/').trim();
    } else {
      projectName = parts[0].trim();
    }

    const taskKind = document.getElementById('mTaskKind')?.value || 'code';
    const notes = document.getElementById('mTaskNotes')?.value?.trim() || '';
    const refKey = document.getElementById('mTaskRefKey')?.value?.trim();

    const newTask = {
      title,
      project_node_path: nodePath,
      group_name: groupName,
      project_name: projectName,
      subproject_name: '',
      task_kind: taskKind,
      status: 'NEW',
      substatus: 'ready',
      notes,
      external_refs: refKey ? [{ tracker: 'jira', ref_key: refKey }] : [],
      workers: [],
      deliverables: []
    };

    try {
      await createTask(newTask);
      hideModal();
      refreshWorkBoard();
    } catch (err) {
      alert(`Error creating task: ${err.message}`);
    }
  });
}

export function showStartTaskModal(task) {
  if (!task) return;

  const hierarchy = resolveWorkspaceHierarchyTarget(state.workspaces, state.activeWorkspaceId, {
    workspaceId: task.workspace_id || '',
    projectId: task.project_id || '',
    subprojectId: task.subproject_id || '',
    group_name: task.group_name || '',
    project_name: task.project_name || '',
    subproject_name: task.subproject_name || '',
  });
  const fullNodePath = hierarchy.nodePath || (
    task.group_name && task.project_name
      ? (task.project_name.startsWith(task.group_name + '/') ? task.project_name : `${task.group_name}/${task.project_name}`)
      : (task.project_name || '')
  );
  const hasHierarchyTarget = Boolean(hierarchy.projectId || hierarchy.subprojectId);

  let matchedNode = null;
  if (state.treeNodes && Array.isArray(state.treeNodes)) {
    matchedNode = state.treeNodes.find(n => n.path === fullNodePath || n.path === task.project_name || (task.project_name && n.path.endsWith('/' + task.project_name)));
  }

  const availableHosts = (state.hosts && state.hosts.length > 0)
    ? state.hosts.map(h => h.name)
    : [getSelfHostName() || 'macbook'];

  const hostPathsMap = {};
  if (matchedNode) {
    if (matchedNode.project_dir) {
      hostPathsMap[getSelfHostName() || 'macbook'] = matchedNode.project_dir;
    }
    if (matchedNode.host_paths && Array.isArray(matchedNode.host_paths)) {
      matchedNode.host_paths.forEach(hp => {
        if (hp.host && hp.project_dir) {
          hostPathsMap[hp.host] = hp.project_dir;
        }
      });
    }
  }

  let defaultHost = getSelfHostName() || 'macbook';
  if (matchedNode && matchedNode.host_paths && matchedNode.host_paths.length > 0) {
    const foundHost = matchedNode.host_paths.find(hp => hp.host === defaultHost) || matchedNode.host_paths[0];
    defaultHost = foundHost.host;
  }

  const defaultCwd = hasHierarchyTarget
    ? (task.worktree_path || '')
    : (hostPathsMap[defaultHost] || matchedNode?.project_dir || task.worktree_path || '');
  const cwdPlaceholder = hasHierarchyTarget ? 'Managed workspace (auto)' : 'e.g. /Users/dev4u/Work/repo';

  const hostOptionsHtml = availableHosts.map(h => {
    return `<option value="${escapeHtml(h)}" ${h === defaultHost ? 'selected' : ''}>${escapeHtml(h)}</option>`;
  }).join('');

  let prompt = task.title;
  if (task.external_refs && task.external_refs.length > 0 && task.external_refs[0].ref_key) {
    prompt = `${task.external_refs[0].ref_key}: ${prompt}`;
  }
  if (task.notes && task.notes.trim()) {
    prompt += `\n\n${task.notes.trim()}`;
  }

  showModal(`Start Task — ${escapeHtml(task.title)}`, `
    <div style="display: flex; flex-direction: column; gap: 12px; padding: 4px;">
      <div style="font-size: 12px; color: var(--text-muted);">
        Launching a dedicated worker session bound to <strong>${escapeHtml(task.title)}</strong>.
      </div>
      <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 12px;">
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">TARGET HOST</label>
          <select id="mStartTaskHost" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;">
            ${hostOptionsHtml}
          </select>
        </div>
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">CODING AGENT</label>
          <select id="mStartTaskAgent" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;">
            <option value="claude-code" selected>Claude Code</option>
            <option value="antigravity">Antigravity</option>
            <option value="codex">OpenAI Codex</option>
            <option value="grok">xAI Grok</option>
          </select>
        </div>
      </div>
      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">WORKING DIRECTORY</label>
        <input type="text" id="mStartTaskCwd" value="${escapeHtml(defaultCwd)}" placeholder="${escapeHtml(cwdPlaceholder)}" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 8px 10px; font-size: 12px;" />
      </div>
      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">INITIAL PROMPT</label>
        <textarea id="mStartTaskPrompt" rows="3" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 8px 10px; font-size: 12px; font-family: inherit; resize: vertical;">${escapeHtml(prompt)}</textarea>
      </div>
    </div>
  `, `
    <button class="btn btn-secondary" id="mBtnCancelStartTask">Cancel</button>
    <button class="btn btn-primary" id="mBtnConfirmStartTask">🚀 Launch Worker Session</button>
  `);

  const hostSelect = document.getElementById('mStartTaskHost');
  hostSelect?.addEventListener('change', () => {
    const selHost = hostSelect.value;
    if (!hasHierarchyTarget && hostPathsMap[selHost]) {
      const cwdInput = document.getElementById('mStartTaskCwd');
      if (cwdInput) cwdInput.value = hostPathsMap[selHost];
    }
  });

  document.getElementById('mBtnCancelStartTask')?.addEventListener('click', hideModal);
  document.getElementById('mBtnConfirmStartTask')?.addEventListener('click', async () => {
    const host = document.getElementById('mStartTaskHost')?.value || defaultHost;
    const agent = document.getElementById('mStartTaskAgent')?.value || 'claude-code';
    const cwd = document.getElementById('mStartTaskCwd')?.value?.trim() || '';
    const initialPrompt = document.getElementById('mStartTaskPrompt')?.value?.trim() || prompt;

    const btn = document.getElementById('mBtnConfirmStartTask');
    if (btn) {
      btn.disabled = true;
      btn.textContent = (!cwd && hasHierarchyTarget) ? '⏳ Cloning / Starting...' : '⏳ Starting...';
    }

    try {
      const spawnPayload = buildSessionSpawnPayload({
        host,
        agent,
        cwd,
        hierarchy,
        nodePath: fullNodePath,
        name: task.title,
        prompt: initialPrompt,
        taskId: task.id,
        currentTaskId: task.id,
      });
      const spawnRes = await fetch('/v1/sessions/spawn', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(spawnPayload),
      });

      if (!spawnRes.ok) {
        const errText = await spawnRes.text();
        throw new Error(errText || 'Failed to spawn session');
      }

      const spawnResult = await spawnRes.json();
      const spawnedNativeId = spawnResult.session_id || spawnResult.native_id || '';
      const spawnedSessId = spawnResult.id || `${agent}:${host}:${spawnedNativeId}`;

      // Update task to IN_PROGRESS / active with worker
      await updateTask({
        ...task,
        status: 'IN_PROGRESS',
        substatus: 'active',
        workers: [
          ...(task.workers || []).filter(w => w.session_id !== spawnedSessId),
          {
            task_id: task.id,
            session_id: spawnedSessId,
            agent,
            host,
            is_active: true
          }
        ]
      });

      hideModal();
      await fetchSessions();
      await refreshWorkBoard();

      // Switch to Workspace mode and open session tab
      switchAppMode('workspace');
      const newSess = state.sessions.find(s => s.id === spawnedSessId || s.native_id === spawnedNativeId || (spawnedNativeId && s.id.includes(spawnedNativeId)));
      if (newSess) {
        openSessionInTab(newSess);
        activateTab(newSess.id);
      }
    } catch (err) {
      alert(`Failed to launch session: ${err.message}`);
      if (btn) {
        btn.disabled = false;
        btn.textContent = '🚀 Launch Worker Session';
      }
    }
  });
}

export function showEditTaskModal(task) {
  const currentPath = getCanonicalTaskNodePath(task);
  const nodePaths = collectSelectableNodePaths(state.treeNodes || [], boardTasks);
  if (currentPath && !nodePaths.some(p => p.toLowerCase() === currentPath.toLowerCase())) {
    nodePaths.push(currentPath);
    nodePaths.sort((a, b) => a.localeCompare(b));
  }
  const projectSelectorHtml = buildProjectNodeSelectorHtml({
    selectId: 'mEditNodePath',
    customInputId: 'mEditCustomPath',
    nodePaths,
    currentPath,
    requireExplicitChoice: false,
    escapeHtml,
  });

  showModal(`Edit Task: ${task.title}`, `
    <div style="display: flex; flex-direction: column; gap: 12px; padding: 4px;">
      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">TASK TITLE</label>
        <input type="text" id="mEditTitle" value="${escapeHtml(task.title)}" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 8px 10px; font-size: 13px;" />
      </div>
      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">PROJECT / TREE NODE</label>
        ${projectSelectorHtml}
      </div>
      <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 12px;">
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">TASK KIND</label>
          <select id="mEditKind" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;">
            <option value="code" ${task.task_kind !== 'design' ? 'selected' : ''}>⚙️ Code (Engineering)</option>
            <option value="design" ${task.task_kind === 'design' ? 'selected' : ''}>🎨 Design (Prototyping / Research)</option>
          </select>
        </div>
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">DEV-WORKFLOW NODE</label>
          <input type="text" id="mEditWorkflowNode" value="${escapeHtml(task.workflow_node || (task.workers && task.workers[0] && task.workers[0].workflow_node) || '')}" placeholder="e.g. N0, N2, N11" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;" />
        </div>
      </div>
      <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 12px;">
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">STATUS</label>
          <select id="mEditStatus" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;">
            <option value="NEW" ${task.status === 'NEW' ? 'selected' : ''}>NEW (Backlog)</option>
            <option value="IN_PROGRESS" ${task.status === 'IN_PROGRESS' ? 'selected' : ''}>IN_PROGRESS (Agent Executing)</option>
            <option value="REVIEW" ${task.status === 'REVIEW' ? 'selected' : ''}>REVIEW (Human Evaluation)</option>
            <option value="DONE" ${task.status === 'DONE' ? 'selected' : ''}>DONE (Closed / Merged)</option>
          </select>
        </div>
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">SUBSTATUS</label>
          <input type="text" id="mEditSubstatus" value="${escapeHtml(task.substatus || '')}" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;" />
        </div>
      </div>
      <div>
        <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">SUMMARY & NOTES</label>
        <textarea id="mEditNotes" rows="3" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 8px 10px; font-size: 12px; font-family: inherit; resize: vertical;">${escapeHtml(task.notes || '')}</textarea>
      </div>
      <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 12px;">
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">GIT BRANCH</label>
          <input type="text" id="mEditBranch" value="${escapeHtml(task.branch || '')}" style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;" />
        </div>
        <div>
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted); display: block; margin-bottom: 4px;">PR URL</label>
          <input type="text" id="mEditPRURL" value="${escapeHtml(task.pr_url || '')}" placeholder="https://github.com/..." style="width: 100%; background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 7px 10px; font-size: 12px;" />
        </div>
      </div>
    </div>
  `, `
    <div style="display: flex; justify-content: space-between; align-items: center; width: 100%;">
      <button class="btn btn-danger btn-xs" id="mBtnDeleteTask" style="background: rgba(239, 68, 68, 0.15); border: 1px solid var(--accent-red); color: var(--accent-red); padding: 6px 12px; border-radius: 4px; font-size: 12px; cursor: pointer;">🗑️ Delete Task</button>
      <div style="display: flex; gap: 8px;">
        <button class="btn btn-secondary" id="mBtnCancelEdit">Cancel</button>
        <button class="btn btn-primary" id="mBtnUpdateTask">Save Changes</button>
      </div>
    </div>
  `);

  wireProjectNodeSelector(document, 'mEditNodePath', 'mEditCustomPath');

  document.getElementById('mBtnCancelEdit')?.addEventListener('click', hideModal);

  document.getElementById('mBtnDeleteTask')?.addEventListener('click', async () => {
    if (!confirm(`Are you sure you want to permanently delete task "${task.title}"?`)) {
      return;
    }
    try {
      await deleteTask(task.id);
      hideModal();
      refreshWorkBoard();
    } catch (err) {
      alert(`Error deleting task: ${err.message}`);
    }
  });

  document.getElementById('mBtnUpdateTask')?.addEventListener('click', async () => {
    const titleVal = document.getElementById('mEditTitle')?.value?.trim();
    if (!titleVal) {
      alert('Task title is required');
      return;
    }

    const nodePath = readSelectedNodePath(document, 'mEditNodePath', 'mEditCustomPath');
    if (!nodePath) {
      alert('Please select a project node');
      return;
    }
    let groupName = task.group_name || 'Personal';
    let projectName = task.project_name || 'General';
    if (nodePath) {
      const parts = nodePath.split('/');
      if (parts.length > 1) {
        groupName = parts[0].trim();
        projectName = parts.slice(1).join('/').trim();
      } else {
        projectName = parts[0].trim();
      }
    }

    const substatusInput = document.getElementById('mEditSubstatus');
    const updated = {
      ...task,
      title: titleVal,
      project_node_path: nodePath,
      group_name: groupName,
      project_name: projectName,
      subproject_name: '',
      task_kind: document.getElementById('mEditKind')?.value || task.task_kind || 'code',
      workflow_node: document.getElementById('mEditWorkflowNode')?.value?.trim() || '',
      status: document.getElementById('mEditStatus')?.value || task.status,
      substatus: substatusInput ? substatusInput.value.trim() : (task.substatus || ''),
      notes: document.getElementById('mEditNotes')?.value?.trim() || '',
      branch: document.getElementById('mEditBranch')?.value?.trim() || '',
      pr_url: document.getElementById('mEditPRURL')?.value?.trim() || ''
    };

    try {
      await updateTask(updated);
      hideModal();
      refreshWorkBoard();
    } catch (err) {
      alert(`Error updating task: ${err.message}`);
    }
  });
}

export async function showStandupModal() {
  const activeWs = getActiveWorkspace(state);
  const initialGroup = activeWs ? activeWs.name : (currentGroupFilter !== 'all' ? currentGroupFilter : '');
  let activeDays = 1;
  let activeGroup = initialGroup;
  let currentMarkdown = '';
  let currentSpoken = '';
  let isVoicePlaying = false;
  let synth = window.speechSynthesis;
  let utterance = null;

  const groupOptionsHtml = activeWs
    ? `<option value="${escapeHtml(activeWs.name)}" selected>${getGroupIcon(activeWs.name)} ${escapeHtml(activeWs.name)}</option>`
    : `<option value="" ${!activeGroup ? 'selected' : ''}>All Work</option>` +
      getDiscoveredTopGroups().map(g => {
        const icon = getGroupIcon(g);
        return `<option value="${escapeHtml(g)}" ${activeGroup.toLowerCase() === g.toLowerCase() ? 'selected' : ''}>${icon} ${escapeHtml(g)}</option>`;
      }).join('');

  const bodyHtml = `
    <div style="display: flex; flex-direction: column; gap: 14px; width: 100%;">
      <div style="display: flex; gap: 12px; align-items: center; justify-content: space-between; flex-wrap: wrap;">
        <div style="display: flex; gap: 8px; align-items: center;">
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted);">SCOPE:</label>
          <select id="mStandupGroupSelect" style="background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 6px 10px; font-size: 12px;">
            ${groupOptionsHtml}
          </select>
        </div>
        <div style="display: flex; gap: 8px; align-items: center;">
          <label style="font-size: 11px; font-weight: 600; color: var(--text-muted);">WINDOW:</label>
          <select id="mStandupDaysSelect" style="background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 4px; padding: 6px 10px; font-size: 12px;">
            <option value="1" selected>Last 24 Hours (Daily Standup)</option>
            <option value="2">Last 48 Hours</option>
            <option value="7">Last 7 Days (Weekly Retro)</option>
          </select>
        </div>
        <div style="display: flex; gap: 6px;">
          <button class="btn btn-secondary btn-xs" id="mBtnToggleVoice" title="Listen to conversational audio briefing">🎙️ Audio Briefing</button>
        </div>
      </div>

      <!-- Spoken Audio Player Card -->
      <div id="mVoicePlayerCard" style="display: none; background: rgba(59, 130, 246, 0.08); border: 1px solid rgba(59, 130, 246, 0.25); border-radius: 6px; padding: 12px; font-size: 13px;">
        <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px;">
          <span style="font-weight: 600; color: var(--accent-blue); display: flex; align-items: center; gap: 6px; font-size: 12px;">
            <span>🔊</span> Conversational Voice Companion Briefing
          </span>
          <div style="display: flex; gap: 6px;">
            <button class="btn btn-primary btn-xs" id="mBtnPlayVoice">▶ Play</button>
            <button class="btn btn-secondary btn-xs" id="mBtnStopVoice" disabled>⏹ Stop</button>
          </div>
        </div>
        <div id="mVoiceText" style="color: var(--text-main); line-height: 1.5; font-size: 12px; max-height: 80px; overflow-y: auto;">
          Loading audio briefing...
        </div>
      </div>

      <!-- Markdown Output Box -->
      <div style="position: relative;">
        <div id="mStandupPreview" style="background: var(--bg-card); color: var(--text-main); border: 1px solid var(--border-color); border-radius: 6px; padding: 14px; max-height: 480px; overflow-y: auto; overflow-x: hidden; word-break: break-word; overflow-wrap: break-word; font-size: 13px; line-height: 1.6; user-select: text;">
          <div style="text-align: center; color: var(--text-muted); padding: 24px;">Generating standup report...</div>
        </div>
      </div>
    </div>
  `;

  const footerHtml = `
    <button class="btn btn-secondary" id="mBtnCloseStandup">Close</button>
    <button class="btn btn-primary" id="mBtnCopyStandup" style="background: var(--accent-blue); border-color: var(--accent-blue); color: #fff;">
      📋 Copy to Clipboard
    </button>
  `;

  showModal('📋 Daily Standup & Work Briefing', bodyHtml, footerHtml, { wide: true });

  async function loadReport() {
    const previewEl = document.getElementById('mStandupPreview');
    const voiceTextEl = document.getElementById('mVoiceText');
    if (previewEl) previewEl.innerHTML = '<div style="text-align: center; color: var(--text-muted); padding: 24px;">Generating standup report...</div>';

    try {
      const report = await fetchStandup(activeGroup, activeDays, 'json');
      currentMarkdown = report.markdown || '';
      currentSpoken = report.spoken_briefing || '';

      if (previewEl) {
        if (window.marked && typeof window.marked.parse === 'function') {
          const rawHtml = window.marked.parse(currentMarkdown);
          const parser = new DOMParser();
          const doc = parser.parseFromString(rawHtml, 'text/html');
          doc.querySelectorAll('script, iframe, object, embed, style').forEach(el => el.remove());
          doc.querySelectorAll('*').forEach(el => {
            for (const attr of Array.from(el.attributes)) {
              if (attr.name.startsWith('on') || (attr.value && attr.value.trim().toLowerCase().startsWith('javascript:'))) {
                el.removeAttribute(attr.name);
              }
            }
          });
          doc.querySelectorAll('pre, code').forEach(el => {
            el.style.whiteSpace = 'pre-wrap';
            el.style.wordBreak = 'break-word';
            el.style.overflowWrap = 'break-word';
          });
          previewEl.replaceChildren(...doc.body.childNodes);
        } else {
          previewEl.innerHTML = `<pre style="white-space: pre-wrap; word-break: break-word; overflow-x: hidden; font-family: monospace; font-size: 12px;">${escapeHtml(currentMarkdown)}</pre>`;
        }
      }
      if (voiceTextEl) {
        voiceTextEl.textContent = currentSpoken || 'No audio briefing available for this period.';
      }
    } catch (err) {
      if (previewEl) {
        previewEl.innerHTML = `<div style="color: var(--accent-red); padding: 16px;">Failed to load standup: ${escapeHtml(err.message)}</div>`;
      }
    }
  }

  // Voice player controls
  function playVoice() {
    if (!synth) {
      alert('Speech synthesis is not supported by your browser.');
      return;
    }
    if (!currentSpoken || !currentSpoken.trim()) {
      return;
    }
    synth.cancel();
    utterance = new SpeechSynthesisUtterance(currentSpoken);
    utterance.rate = 1.05;
    utterance.pitch = 1.0;

    const voices = synth.getVoices();
    const natural = voices.find(v => v.lang && v.lang.startsWith('en') && (v.name.includes('Natural') || v.name.includes('Google') || v.name.includes('Samantha') || v.name.includes('Siri')));
    if (natural) utterance.voice = natural;

    utterance.onend = () => {
      isVoicePlaying = false;
      const playBtn = document.getElementById('mBtnPlayVoice');
      const stopBtn = document.getElementById('mBtnStopVoice');
      if (playBtn) playBtn.disabled = false;
      if (stopBtn) stopBtn.disabled = true;
    };
    utterance.onerror = () => {
      isVoicePlaying = false;
      const playBtn = document.getElementById('mBtnPlayVoice');
      const stopBtn = document.getElementById('mBtnStopVoice');
      if (playBtn) playBtn.disabled = false;
      if (stopBtn) stopBtn.disabled = true;
    };

    isVoicePlaying = true;
    const playBtn = document.getElementById('mBtnPlayVoice');
    const stopBtn = document.getElementById('mBtnStopVoice');
    if (playBtn) playBtn.disabled = true;
    if (stopBtn) stopBtn.disabled = false;
    synth.speak(utterance);
  }

  function stopVoice() {
    if (synth) synth.cancel();
    isVoicePlaying = false;
    const playBtn = document.getElementById('mBtnPlayVoice');
    const stopBtn = document.getElementById('mBtnStopVoice');
    if (playBtn) playBtn.disabled = false;
    if (stopBtn) stopBtn.disabled = true;
  }

  document.getElementById('mStandupGroupSelect')?.addEventListener('change', (e) => {
    activeGroup = e.target.value;
    stopVoice();
    loadReport();
  });

  document.getElementById('mStandupDaysSelect')?.addEventListener('change', (e) => {
    activeDays = parseInt(e.target.value, 10) || 1;
    stopVoice();
    loadReport();
  });

  document.getElementById('mBtnToggleVoice')?.addEventListener('click', () => {
    const card = document.getElementById('mVoicePlayerCard');
    if (card) {
      card.style.display = card.style.display === 'none' ? 'block' : 'none';
    }
  });

  document.getElementById('mBtnPlayVoice')?.addEventListener('click', playVoice);
  document.getElementById('mBtnStopVoice')?.addEventListener('click', stopVoice);

  document.getElementById('mBtnCopyStandup')?.addEventListener('click', async () => {
    if (!currentMarkdown) return;
    try {
      await navigator.clipboard.writeText(currentMarkdown);
      const btn = document.getElementById('mBtnCopyStandup');
      if (btn) {
        const origText = btn.innerHTML;
        btn.innerHTML = '✓ Copied to Clipboard!';
        btn.style.background = 'var(--accent-green)';
        btn.style.borderColor = 'var(--accent-green)';
        setTimeout(() => {
          if (btn) {
            btn.innerHTML = origText;
            btn.style.background = 'var(--accent-blue)';
            btn.style.borderColor = 'var(--accent-blue)';
          }
        }, 2000);
      }
    } catch (err) {
      alert('Failed to copy to clipboard: ' + err.message);
    }
  });

  document.getElementById('mBtnCloseStandup')?.addEventListener('click', () => {
    stopVoice();
    hideModal();
  });

  document.getElementById('modalCloseBtn')?.addEventListener('click', stopVoice, { once: true });

  // Initial load
  loadReport();
}
export async function showAgentSetupModal() {
  let selectedHost = 'all';
  let cachedHostStatuses = [];

  const bodyHtml = `
    <div style="display: flex; flex-direction: column; gap: 14px;">
      <div style="font-size: 13px; color: var(--text-muted); line-height: 1.5;">
        Configure connected AI coding agents to natively report task status, blockers, deliverables, and discovered work to Ackbar using the versioned <code>ackbar mcp</code> server and <code>ackbar-tasks</code> skill.
      </div>
      <div id="mAgentHostTabs" style="display: none; gap: 8px; border-bottom: 1px solid var(--border-color); padding-bottom: 10px; overflow-x: auto;"></div>
      <div id="mAgentCardsContainer" style="display: flex; flex-direction: column; gap: 14px; max-height: 60vh; overflow-y: auto;">
        <div style="text-align: center; color: var(--text-muted); padding: 24px;">Detecting agent configurations across hosts...</div>
      </div>
    </div>
  `;

  const footerHtml = `
    <button class="btn btn-secondary" id="mBtnCloseAgentSetup">Close</button>
    <button class="btn btn-primary" id="mBtnAutoConfigureAgents" style="background: var(--accent-blue); border-color: var(--accent-blue); color: #fff;">
      ⚡ Auto-Configure Agents
    </button>
  `;

  showModal('⚙️ Agent Tool & Skill Setup', bodyHtml, footerHtml);

  function renderAgentCard(a, hostVersion) {
    const icon = a.key.includes('claude') ? '🟠' : a.key.includes('antigravity') ? '🟣' : a.key.includes('grok') ? '⚪' : '🟢';
    const detectedBadge = a.detected
      ? '<span style="background: rgba(34, 197, 94, 0.15); color: var(--accent-green); padding: 2px 8px; border-radius: 10px; font-size: 11px; font-weight: 600;">Detected</span>'
      : '<span style="background: rgba(156, 163, 175, 0.15); color: var(--text-muted); padding: 2px 8px; border-radius: 10px; font-size: 11px;">Not Found</span>';

    const mcpBadge = a.mcp_installed
      ? '<span style="color: var(--accent-green); font-size: 12px; font-weight: 600;">✓ Configured</span>'
      : '<span style="color: var(--accent-red); font-size: 12px; font-weight: 600;">✗ Missing</span>';

    const skillBadge = a.skill_installed
      ? `<span style="color: var(--accent-green); font-size: 12px; font-weight: 600;">✓ Installed (v${escapeHtml(a.skill_version || hostVersion || '')})</span>`
      : '<span style="color: var(--accent-red); font-size: 12px; font-weight: 600;">✗ Missing</span>';

    const rulesBadge = a.rules_installed
      ? `<span style="color: var(--accent-green); font-size: 12px; font-weight: 600;">✓ Installed (v${escapeHtml(a.rules_version || hostVersion || '')})</span>`
      : '<span style="color: var(--accent-red); font-size: 12px; font-weight: 600;">✗ Missing</span>';

    const driftWarning = a.drift_detected
      ? '<span style="background: rgba(239, 68, 68, 0.12); color: var(--accent-red); border: 1px solid rgba(239, 68, 68, 0.3); padding: 2px 8px; border-radius: 4px; font-size: 11px; font-weight: 600;">⚠️ Drift Detected</span>'
      : '<span style="background: rgba(34, 197, 94, 0.12); color: var(--accent-green); border: 1px solid rgba(34, 197, 94, 0.3); padding: 2px 8px; border-radius: 4px; font-size: 11px; font-weight: 600;">Up to Date</span>';

    return `
      <div style="background: var(--bg-card); border: 1px solid var(--border-color); border-radius: 6px; padding: 14px; display: flex; flex-direction: column; gap: 8px;">
        <div style="display: flex; justify-content: space-between; align-items: center;">
          <div style="display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; color: var(--text-main);">
            <span>${icon}</span> ${escapeHtml(a.display_name)}
            ${detectedBadge}
          </div>
          <div>${driftWarning}</div>
        </div>

        <div style="display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 10px; margin-top: 4px; font-size: 12px;">
          <div style="background: var(--bg-subtle, rgba(0,0,0,0.15)); padding: 8px; border-radius: 4px; border: 1px solid var(--border-color);">
            <div style="color: var(--text-muted); font-size: 11px; margin-bottom: 2px;">MCP SERVER</div>
            <div style="margin-bottom: 4px;">${mcpBadge}</div>
            <div style="color: var(--text-muted); font-family: monospace; font-size: 10px; word-break: break-all;">${escapeHtml(a.config_file)}</div>
          </div>
          <div style="background: var(--bg-subtle, rgba(0,0,0,0.15)); padding: 8px; border-radius: 4px; border: 1px solid var(--border-color);">
            <div style="color: var(--text-muted); font-size: 11px; margin-bottom: 2px;">SKILL (SKILL.md)</div>
            <div style="margin-bottom: 4px;">${skillBadge}</div>
            <div style="color: var(--text-muted); font-family: monospace; font-size: 10px; word-break: break-all;">${escapeHtml(a.skills_dir)}/ackbar-tasks</div>
          </div>
          <div style="background: var(--bg-subtle, rgba(0,0,0,0.15)); padding: 8px; border-radius: 4px; border: 1px solid var(--border-color);">
            <div style="color: var(--text-muted); font-size: 11px; margin-bottom: 2px;">GLOBAL RULES</div>
            <div style="margin-bottom: 4px;">${rulesBadge}</div>
            <div style="color: var(--text-muted); font-family: monospace; font-size: 10px; word-break: break-all;">${escapeHtml(a.rules_file || 'N/A (Desktop App)')}</div>
          </div>
        </div>
      </div>
    `;
  }

  function renderSkillsRepoCard(h) {
    if (!h.online) return '';

    const sr = h.skillsRepo;
    const isCloned = sr && sr.cloned;

    if (isCloned) {
      let statusBadge = '<span style="background: rgba(34, 197, 94, 0.12); color: var(--accent-green); border: 1px solid rgba(34, 197, 94, 0.3); padding: 2px 8px; border-radius: 4px; font-size: 11px; font-weight: 600;">Up to Date</span>';
      if (sr.dirty) {
        statusBadge = '<span style="background: rgba(239, 68, 68, 0.12); color: var(--accent-red); border: 1px solid rgba(239, 68, 68, 0.3); padding: 2px 8px; border-radius: 4px; font-size: 11px; font-weight: 600;">⚠️ Dirty Working Tree</span>';
      } else if (sr.behind_count > 0) {
        statusBadge = `<span style="background: rgba(234, 179, 8, 0.12); color: #eab308; border: 1px solid rgba(234, 179, 8, 0.3); padding: 2px 8px; border-radius: 4px; font-size: 11px; font-weight: 600;">Behind by ${sr.behind_count} commits</span>`;
      }

      const installerText = sr.installer_found ? '✓ install.sh found' : 'Fallback directory copy';

      return `
        <div style="background: var(--bg-card); border: 1px solid var(--border-color); border-radius: 6px; padding: 14px; display: flex; flex-direction: column; gap: 8px;">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <div style="display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; color: var(--text-main);">
              <span>📦</span> Shared Skills Repository
              <span style="background: rgba(34, 197, 94, 0.15); color: var(--accent-green); padding: 2px 8px; border-radius: 10px; font-size: 11px; font-weight: 600;">Cloned</span>
            </div>
            <div style="display: flex; align-items: center; gap: 10px;">
              ${statusBadge}
              <button class="btn btn-secondary btn-sync-skills-repo" data-host-key="${escapeHtml(h.host)}" style="padding: 3px 10px; font-size: 11px;">
                🔄 Sync Skills
              </button>
            </div>
          </div>

          <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-top: 4px; font-size: 12px;">
            <div style="background: var(--bg-subtle, rgba(0,0,0,0.15)); padding: 8px; border-radius: 4px; border: 1px solid var(--border-color);">
              <div style="color: var(--text-muted); font-size: 11px; margin-bottom: 2px;">LOCAL REPOSITORY</div>
              <div style="font-family: monospace; font-size: 11px; word-break: break-all; margin-bottom: 2px;">${escapeHtml(sr.repo_path || '')}</div>
              <div style="color: var(--text-muted); font-size: 10px;">Branch: <code>${escapeHtml(sr.branch || 'main')}</code> @ <code>${escapeHtml(sr.local_sha || '')}</code></div>
            </div>
            <div style="background: var(--bg-subtle, rgba(0,0,0,0.15)); padding: 8px; border-radius: 4px; border: 1px solid var(--border-color);">
              <div style="color: var(--text-muted); font-size: 11px; margin-bottom: 2px;">SYNC & INSTALLER</div>
              <div style="color: var(--text-main); font-size: 11px; margin-bottom: 2px;">${installerText}</div>
              <div style="color: var(--text-muted); font-family: monospace; font-size: 10px; word-break: break-all;">${sr.repo_url ? escapeHtml(sr.repo_url) : 'Local repository'}</div>
            </div>
          </div>
        </div>
      `;
    }

    // Not cloned or not configured
    // Check if any other host in cachedHostStatuses has a repo_url configured
    const otherWithURL = cachedHostStatuses.find(other => other.skillsRepo && other.skillsRepo.repo_url);
    const knownURL = (sr && sr.repo_url) || (otherWithURL ? otherWithURL.skillsRepo.repo_url : '');
    const defaultRepoName = knownURL ? knownURL.split('/').pop().replace(/\.git$/, '') : 'skills';
    const suggestedPath = (sr && sr.suggested_path) || (defaultRepoName ? `~/Work/Personal/${defaultRepoName}` : '~/Work/Personal/skills');

    if (knownURL) {
      return `
        <div style="background: var(--bg-card); border: 1px solid var(--border-color); border-radius: 6px; padding: 14px; display: flex; flex-direction: column; gap: 10px;">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <div style="display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; color: var(--text-main);">
              <span>📦</span> Shared Skills Repository
              <span style="background: rgba(234, 179, 8, 0.15); color: #eab308; padding: 2px 8px; border-radius: 10px; font-size: 11px; font-weight: 600;">Not Cloned</span>
            </div>
            <span style="font-size: 11px; color: var(--text-muted);">Configured on cluster</span>
          </div>

          <div style="font-size: 12px; color: var(--text-muted);">
            Clone <code>${escapeHtml(knownURL)}</code> onto this host to sync shared agent skills.
          </div>

          <div style="display: flex; gap: 8px; align-items: center;">
            <input type="text" class="input-skills-target-path" data-host-key="${escapeHtml(h.host)}" value="${escapeHtml(suggestedPath)}" style="flex: 1; padding: 5px 8px; font-size: 12px; font-family: monospace; background: var(--bg-subtle, rgba(0,0,0,0.15)); border: 1px solid var(--border-color); border-radius: 4px; color: var(--text-main);" placeholder="Target clone directory" />
            <button class="btn btn-primary btn-clone-skills-repo" data-host-key="${escapeHtml(h.host)}" data-repo-url="${escapeHtml(knownURL)}" style="padding: 5px 12px; font-size: 12px; white-space: nowrap;">
              📥 Clone & Sync
            </button>
          </div>
        </div>
      `;
    }

    // No repo URL known yet
    return `
      <div style="background: var(--bg-card); border: 1px solid var(--border-color); border-radius: 6px; padding: 14px; display: flex; flex-direction: column; gap: 10px;">
        <div style="display: flex; justify-content: space-between; align-items: center;">
          <div style="display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; color: var(--text-main);">
            <span>📦</span> Shared Skills Repository
            <span style="background: rgba(156, 163, 175, 0.15); color: var(--text-muted); padding: 2px 8px; border-radius: 10px; font-size: 11px;">Not Configured</span>
          </div>
        </div>

        <div style="font-size: 12px; color: var(--text-muted);">
          Connect an external Git repository to distribute and synchronize custom skills across all agents.
        </div>

        <div style="display: flex; flex-direction: column; gap: 8px;">
          <div style="display: flex; gap: 8px;">
            <input type="text" class="input-custom-repo-url" data-host-key="${escapeHtml(h.host)}" placeholder="Git URL (e.g. https://github.com/org/skills.git)" style="flex: 1; padding: 5px 8px; font-size: 12px; font-family: monospace; background: var(--bg-subtle, rgba(0,0,0,0.15)); border: 1px solid var(--border-color); border-radius: 4px; color: var(--text-main);" />
            <input type="text" class="input-custom-repo-path" data-host-key="${escapeHtml(h.host)}" placeholder="Destination path (e.g. ~/Work/Personal/skills)" style="flex: 1; padding: 5px 8px; font-size: 12px; font-family: monospace; background: var(--bg-subtle, rgba(0,0,0,0.15)); border: 1px solid var(--border-color); border-radius: 4px; color: var(--text-main);" />
          </div>
          <div style="display: flex; justify-content: flex-end;">
            <button class="btn btn-secondary btn-configure-custom-skills-repo" data-host-key="${escapeHtml(h.host)}" style="padding: 4px 12px; font-size: 12px;">
              📥 Configure & Sync
            </button>
          </div>
        </div>
      </div>
    `;
  }

  function renderHostSections() {
    const container = document.getElementById('mAgentCardsContainer');
    const tabsContainer = document.getElementById('mAgentHostTabs');
    const actionBtn = document.getElementById('mBtnAutoConfigureAgents');
    if (!container) return;

    if (cachedHostStatuses.length === 0) {
      container.innerHTML = '<div style="color: var(--text-muted); padding: 16px;">No connected hosts found.</div>';
      return;
    }

    // Update Host Tabs if multiple hosts
    if (tabsContainer) {
      if (cachedHostStatuses.length > 1) {
        tabsContainer.style.display = 'flex';
        tabsContainer.innerHTML = [
          `<button class="task-group-filter-btn ${selectedHost === 'all' ? 'active' : ''}" data-host-tab="all" style="padding: 4px 12px; font-size: 12px; border-radius: 14px;">🌐 All Hosts (${cachedHostStatuses.length})</button>`,
          ...cachedHostStatuses.map(h => {
            const dot = h.online ? '🟢' : '🔴';
            const icon = h.isSelf ? '💻' : '🖥️';
            const label = h.displayName || h.host;
            return `<button class="task-group-filter-btn ${selectedHost === h.host ? 'active' : ''}" data-host-tab="${escapeHtml(h.host)}" style="padding: 4px 12px; font-size: 12px; border-radius: 14px;">${icon} ${escapeHtml(label)} ${dot}</button>`;
          })
        ].join('');

        tabsContainer.querySelectorAll('button[data-host-tab]').forEach(btn => {
          btn.addEventListener('click', () => {
            selectedHost = btn.getAttribute('data-host-tab');
            renderHostSections();
          });
        });
      } else {
        tabsContainer.style.display = 'none';
      }
    }

    // Update Action Button Text
    if (actionBtn) {
      if (selectedHost === 'all') {
        actionBtn.innerHTML = cachedHostStatuses.length > 1 ? '⚡ Auto-Configure All Hosts' : '⚡ Auto-Configure Agents';
      } else {
        const target = cachedHostStatuses.find(h => h.host === selectedHost);
        const name = target ? (target.displayName || target.host) : 'Host';
        actionBtn.innerHTML = `⚡ Configure ${escapeHtml(name)}`;
      }
    }

    // Filter hosts to render
    const hostsToRender = selectedHost === 'all'
      ? cachedHostStatuses
      : cachedHostStatuses.filter(h => h.host === selectedHost);

    if (hostsToRender.length === 0) {
      container.innerHTML = '<div style="color: var(--text-muted); padding: 16px;">Selected host not found.</div>';
      return;
    }

    container.innerHTML = hostsToRender.map(h => {
      const icon = h.isSelf ? '💻' : '🖥️';
      const label = h.displayName || h.host;
      const statusBadge = h.online
        ? '<span style="background: rgba(34, 197, 94, 0.15); color: var(--accent-green); padding: 2px 8px; border-radius: 10px; font-size: 11px; font-weight: 600;">ONLINE</span>'
        : '<span style="background: rgba(239, 68, 68, 0.15); color: var(--accent-red); padding: 2px 8px; border-radius: 10px; font-size: 11px; font-weight: 600;">OFFLINE</span>';

      const showHostHeader = cachedHostStatuses.length > 1;

      let contentHtml = '';
      if (!h.online) {
        contentHtml = `
          <div style="color: var(--accent-red); font-size: 12px; padding: 14px; background: rgba(239, 68, 68, 0.08); border-radius: 6px; border: 1px dashed rgba(239, 68, 68, 0.3);">
            ⚠️ Host is offline or unreachable: ${escapeHtml(h.error || 'Connection failed')}
          </div>
        `;
      } else {
        const skillsCardHtml = renderSkillsRepoCard(h);
        const agentsHtml = (!h.agents || h.agents.length === 0)
          ? '<div style="color: var(--text-muted); padding: 12px;">No supported agents found on this host.</div>'
          : `<div style="display: flex; flex-direction: column; gap: 10px;">${h.agents.map(a => renderAgentCard(a, h.version)).join('')}</div>`;

        contentHtml = `
          <div style="display: flex; flex-direction: column; gap: 12px;">
            ${skillsCardHtml}
            ${agentsHtml}
          </div>
        `;
      }

      if (!showHostHeader) {
        return contentHtml;
      }

      return `
        <div class="agent-host-section" style="display: flex; flex-direction: column; gap: 12px; background: rgba(255,255,255,0.02); border: 1px solid var(--border-color); border-radius: 8px; padding: 14px;">
          <div style="display: flex; justify-content: space-between; align-items: center; border-bottom: 1px solid var(--border-color); padding-bottom: 10px;">
            <div style="display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; color: var(--text-main);">
              <span>${icon}</span>
              <span>${escapeHtml(label)}</span>
              <span style="font-size: 11px; color: var(--text-muted); font-family: monospace;">(${h.url ? escapeHtml(h.url) : 'local'})</span>
              ${statusBadge}
            </div>
            ${h.online ? `
              <button class="btn btn-secondary btn-configure-single-host" data-host-key="${escapeHtml(h.host)}" style="padding: 3px 10px; font-size: 11px;">
                ⚡ Configure Host
              </button>
            ` : ''}
          </div>
          ${contentHtml}
        </div>
      `;
    }).join('');

    // Bind per-host configure buttons
    container.querySelectorAll('.btn-configure-single-host').forEach(btn => {
      btn.addEventListener('click', async () => {
        const hostKey = btn.getAttribute('data-host-key');
        const target = cachedHostStatuses.find(h => h.host === hostKey);
        if (!target) return;

        const origText = btn.innerHTML;
        btn.disabled = true;
        btn.innerHTML = '⚡ Configuring...';
        try {
          await provisionAgents(['all'], target.url);
          btn.innerHTML = '✓ Configured';
          btn.style.color = 'var(--accent-green)';
          await loadStatuses();
        } catch (err) {
          alert(`Failed to configure ${target.displayName || target.host}: ${err.message}`);
          btn.disabled = false;
          btn.innerHTML = origText;
        }
      });
    });

    // Bind skills repo sync buttons
    container.querySelectorAll('.btn-sync-skills-repo').forEach(btn => {
      btn.addEventListener('click', async () => {
        const hostKey = btn.getAttribute('data-host-key');
        const target = cachedHostStatuses.find(h => h.host === hostKey);
        if (!target) return;

        const origText = btn.innerHTML;
        btn.disabled = true;
        btn.innerHTML = '🔄 Syncing...';
        try {
          await syncSkillsRepo(target.url, {
            repo_path: target.skillsRepo?.repo_path || '',
            repo_url: target.skillsRepo?.repo_url || ''
          });
          btn.innerHTML = '✓ Synced';
          btn.style.color = 'var(--accent-green)';
          await loadStatuses();
        } catch (err) {
          alert(`Failed to sync skills on ${target.displayName || target.host}: ${err.message}`);
          btn.disabled = false;
          btn.innerHTML = origText;
        }
      });
    });

    // Bind skills repo clone buttons
    container.querySelectorAll('.btn-clone-skills-repo').forEach(btn => {
      btn.addEventListener('click', async () => {
        const hostKey = btn.getAttribute('data-host-key');
        const repoURL = btn.getAttribute('data-repo-url');
        const target = cachedHostStatuses.find(h => h.host === hostKey);
        if (!target) return;

        const safeKey = (window.CSS && CSS.escape) ? CSS.escape(hostKey) : hostKey;
        const inputPath = container.querySelector(`.input-skills-target-path[data-host-key="${safeKey}"]`);
        const targetPath = inputPath ? inputPath.value.trim() : '';

        const origText = btn.innerHTML;
        btn.disabled = true;
        btn.innerHTML = '📥 Cloning...';
        try {
          await syncSkillsRepo(target.url, {
            repo_path: targetPath,
            repo_url: repoURL,
            clone_if_missing: true
          });
          btn.innerHTML = '✓ Cloned & Synced';
          btn.style.color = 'var(--accent-green)';
          await loadStatuses();
        } catch (err) {
          alert(`Failed to clone skills on ${target.displayName || target.host}: ${err.message}`);
          btn.disabled = false;
          btn.innerHTML = origText;
        }
      });
    });

    // Bind custom skills repo configure buttons
    container.querySelectorAll('.btn-configure-custom-skills-repo').forEach(btn => {
      btn.addEventListener('click', async () => {
        const hostKey = btn.getAttribute('data-host-key');
        const target = cachedHostStatuses.find(h => h.host === hostKey);
        if (!target) return;

        const safeKey = (window.CSS && CSS.escape) ? CSS.escape(hostKey) : hostKey;
        const inputURL = container.querySelector(`.input-custom-repo-url[data-host-key="${safeKey}"]`);
        const inputPath = container.querySelector(`.input-custom-repo-path[data-host-key="${safeKey}"]`);
        const urlVal = inputURL ? inputURL.value.trim() : '';
        const pathVal = inputPath ? inputPath.value.trim() : '';

        if (!urlVal) {
          alert('Please enter a Git repository URL');
          return;
        }

        const origText = btn.innerHTML;
        btn.disabled = true;
        btn.innerHTML = '📥 Configuring...';
        try {
          await syncSkillsRepo(target.url, {
            repo_path: pathVal,
            repo_url: urlVal,
            clone_if_missing: true
          });
          btn.innerHTML = '✓ Configured';
          btn.style.color = 'var(--accent-green)';
          await loadStatuses();
        } catch (err) {
          alert(`Failed to configure skills on ${target.displayName || target.host}: ${err.message}`);
          btn.disabled = false;
          btn.innerHTML = origText;
        }
      });
    });
  }

  async function loadStatuses() {
    const container = document.getElementById('mAgentCardsContainer');
    if (!container) return;

    try {
      cachedHostStatuses = await fetchAllAgentStatuses();
      renderHostSections();
    } catch (err) {
      container.innerHTML = `<div style="color: var(--accent-red); padding: 16px;">Failed to load agent statuses: ${escapeHtml(err.message)}</div>`;
    }
  }

  document.getElementById('mBtnAutoConfigureAgents')?.addEventListener('click', async () => {
    const btn = document.getElementById('mBtnAutoConfigureAgents');
    if (!btn) return;
    const origHtml = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = '⚡ Configuring Agents...';

    try {
      if (selectedHost === 'all') {
        const results = await provisionAllHosts(['all']);
        const successCount = results.filter(r => r.success).length;
        const totalCount = results.length;
        btn.innerHTML = `✓ Configured ${successCount}/${totalCount} Host(s)`;
      } else {
        const target = cachedHostStatuses.find(h => h.host === selectedHost);
        await provisionAgents(['all'], target ? target.url : '');
        btn.innerHTML = '✓ Configured Successfully!';
      }

      btn.style.background = 'var(--accent-green)';
      btn.style.borderColor = 'var(--accent-green)';
      await loadStatuses();
      setTimeout(() => {
        if (btn) {
          btn.disabled = false;
          btn.innerHTML = origHtml;
          btn.style.background = 'var(--accent-blue)';
          btn.style.borderColor = 'var(--accent-blue)';
        }
      }, 2500);
    } catch (err) {
      alert('Failed to configure agents: ' + err.message);
      btn.disabled = false;
      btn.innerHTML = origHtml;
    }
  });

  document.getElementById('mBtnCloseAgentSetup')?.addEventListener('click', hideModal);

  // Initial load
  loadStatuses();
}

async function moveTaskToStatus(taskId, targetStatus) {
  const idx = boardTasks.findIndex((t) => t.id === taskId);
  if (idx === -1) return;

  const transition = computeStatusTransitionPatch(boardTasks[idx], targetStatus);
  if (!transition) return;

  const previousTask = boardTasks[idx];
  boardTasks[idx] = transition.optimisticTask;
  state.tasks = boardTasks;
  renderWorkBoard();
  try { renderTree(); } catch (_) {}

  try {
    const saved = await updateTask(transition.patch);
    if (saved && saved.id) {
      const currentIdx = boardTasks.findIndex((t) => t.id === saved.id);
      if (currentIdx !== -1) {
        boardTasks[currentIdx] = saved;
        state.tasks = boardTasks;
        renderWorkBoard();
        try { renderTree(); } catch (_) {}
      }
    }
  } catch (err) {
    const currentIdx = boardTasks.findIndex((t) => t.id === taskId);
    if (currentIdx !== -1) {
      boardTasks[currentIdx] = previousTask;
    } else {
      boardTasks.push(previousTask);
    }
    state.tasks = boardTasks;
    renderWorkBoard();
    try { renderTree(); } catch (_) {}
    alert('Failed to move task: ' + err.message);
  }
}

export function initWorkBoard() {
  // Mode switcher listeners
  document.getElementById('btnModeWorkspace')?.addEventListener('click', () => switchAppMode('workspace'));
  document.getElementById('btnModeWorkBoard')?.addEventListener('click', () => switchAppMode('workboard'));
  document.getElementById('btnModeNotes')?.addEventListener('click', () => switchAppMode('notes'));

  // Dynamic group filter buttons
  renderGroupFilters();

  // Project filter
  document.getElementById('taskProjectFilter')?.addEventListener('change', (e) => {
    currentProjectFilter = e.target.value;
    renderWorkBoard();
  });

  // Search filter
  document.getElementById('taskSearchInput')?.addEventListener('input', (e) => {
    currentSearchQuery = e.target.value;
    renderWorkBoard();
  });

  // Standup, Refresh & New Task
  document.getElementById('btnDailyStandup')?.addEventListener('click', showStandupModal);
  document.getElementById('btnRefreshWorkBoard')?.addEventListener('click', refreshWorkBoard);
  document.getElementById('btnNewTask')?.addEventListener('click', showNewTaskModal);

  const kanbanGrid = document.querySelector('#workBoardView .kanban-grid') || document.querySelector('.kanban-grid');
  initKanbanDragAndDrop(kanbanGrid, {
    onDropTask: (taskId, targetStatus) => {
      pendingRefreshAfterDrag = false;
      moveTaskToStatus(taskId, targetStatus);
    },
    onDragEnd: () => {
      if (pendingRefreshAfterDrag) {
        pendingRefreshAfterDrag = false;
        refreshWorkBoard();
      }
    },
  });
}
