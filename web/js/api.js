// Daemon REST API Client
import { state, el } from './state.js';
import {
  getSelfHostName,
  getSelfDisplayName,
  isLocalHost,
  findHostRecord,
  sessionBelongsToHost,
  formatHostLabel,
  escapeHtml,
  recordGroupSpawn
} from './utils.js';
import { renderTree, getSessionTimestamp, sortSessionsByInteraction } from './tree.js';
import { updateOpenTabsState, applyTabStripVisibility } from './tabs.js';
import { showModal, hideModal, showHostSummaryModal, showUpdateModal } from './modals.js';
import { isFleetUpdateBadgeActive, syncNavbarUpdateBadge, configureFleetUpdateUI, runSingleHostUpdate } from './fleet-update.js';
import { applyTheme, getStoredThemeId, applyChatWidth, getStoredChatWidthId } from './theme.js';
import { resolveActiveWorkspace, saveStoredWorkspaceId } from './workspaces.js';

// Fetch Providers
async function fetchProviders() {
  try {
    const res = await fetch('/v1/providers');
    if (res.ok) {
      state.providers = await res.json() || [];
    }
  } catch (e) {
    console.warn('Failed to fetch providers:', e);
  }
}


function compareVersions(vA, vB) {
  const clean = v => String(v || '').trim().replace(/^v/i, '');
  const a = clean(vA);
  const b = clean(vB);
  if (a === b) return 0;
  if (!a) return -1;
  if (!b) return 1;
  const partsA = a.split('.');
  const partsB = b.split('.');
  const len = Math.max(partsA.length, partsB.length);
  for (let i = 0; i < len; i++) {
    const nA = parseInt(partsA[i] || '0', 10);
    const nB = parseInt(partsB[i] || '0', 10);
    if (!isNaN(nA) && !isNaN(nB)) {
      if (nA > nB) return 1;
      if (nA < nB) return -1;
    } else if ((partsA[i] || '') !== (partsB[i] || '')) {
      return (partsA[i] || '') > (partsB[i] || '') ? 1 : -1;
    }
  }
  return 0;
}

function refreshUpdateBadge() {
  const curVer = state.version && state.version !== 'unknown' ? state.version : '';
  let targetVer = curVer;
  if (state.latestVersion && compareVersions(state.latestVersion, targetVer) > 0) {
    targetVer = state.latestVersion;
  }

  const localNeedsUpdate = !!(state.updateAvailable && state.latestVersion && compareVersions(state.latestVersion, curVer) > 0);
  const remoteHosts = (state.hosts || []).filter(h => !isLocalHost(h.name));
  const outdatedRemotes = remoteHosts.filter(h => h.online && h.version && h.version !== 'online' && compareVersions(targetVer, h.version) > 0);

  const modalData = {
    latest_version: targetVer || state.latestVersion || curVer,
    release_url: state.releaseUrl || (targetVer ? `https://github.com/marcinbak/ackbar/releases/tag/v${targetVer}` : ''),
    is_homebrew: !!state.isHomebrew
  };

  const versionEl = el.appVersion || document.getElementById('appVersion');
  if (!versionEl) return;

  configureFleetUpdateUI({ onBadgeInactive: refreshUpdateBadge });
  if (isFleetUpdateBadgeActive()) {
    syncNavbarUpdateBadge();
    return;
  }

  const iconEl = document.getElementById('appVersionIcon');
  versionEl.setAttribute('aria-busy', 'false');
  versionEl.onclick = () => {
    if (typeof showUpdateModal === 'function') {
      showUpdateModal(modalData);
    }
  };

  if (localNeedsUpdate || outdatedRemotes.length > 0) {
    let tooltip;
    if (localNeedsUpdate && outdatedRemotes.length > 0) {
      tooltip = `Update All (${1 + outdatedRemotes.length}): v${targetVer} — click to update`;
    } else if (outdatedRemotes.length > 0) {
      tooltip = `Update ${outdatedRemotes.length} Host${outdatedRemotes.length > 1 ? 's' : ''}: v${targetVer} — click to update`;
    } else {
      tooltip = `Update available: v${targetVer} — click to update`;
    }
    versionEl.className = 'brand-badge brand-version has-update';
    versionEl.title = tooltip;
    versionEl.setAttribute('aria-label', tooltip);
    if (iconEl) {
      iconEl.className = 'brand-version-icon';
      iconEl.textContent = '↑';
    }
  } else {
    const label = curVer ? `Ackbar v${curVer} — click to inspect fleet versions` : 'Click to inspect fleet versions & update hosts';
    versionEl.className = 'brand-badge brand-version';
    versionEl.title = 'Click to inspect fleet versions & update hosts';
    versionEl.setAttribute('aria-label', label);
    if (iconEl) {
      iconEl.className = 'brand-version-icon';
      iconEl.textContent = '';
    }
  }
}

async function fetchVersion() {
  try {
    const res = await fetch('/v1/version');
    if (res.ok) {
      const data = await res.json();
      state.version = data.version || 'unknown';
      const versionTextEl = document.getElementById('appVersionText') || el.appVersion;
      if (versionTextEl) versionTextEl.textContent = `v${state.version}`;

      state.updateAvailable = !!data.update_available;
      state.latestVersion = data.latest_version || data.version || '';
      state.releaseUrl = data.release_url || '';
      state.isHomebrew = !!data.is_homebrew;

      if (data.host) {
        state.selfHost = {
          name: data.host,
          displayName: data.display_name || '',
          url: '',
          online: true,
          isSelf: true
        };
        renderHosts();
      }
      refreshUpdateBadge();
    }
  } catch (err) {
    console.warn('Failed to fetch version:', err);
  }
}

// Fetch and Live-Probe Hosts
async function fetchHosts() {
  try {
    const res = await fetch('/v1/hosts');
    if (res.ok) {
      const rawHosts = await res.json() || [];
      const prevHosts = state.hosts || [];

      // Probe each host's live health & latency
      const probedHosts = await Promise.all(rawHosts.map(async (h) => {
        const fetchUrl = h.url ? `${h.url.replace(/\/$/, '')}/v1/version` : '/v1/version';
        const start = Date.now();
        try {
          const controller = new AbortController();
          const timer = setTimeout(() => controller.abort(), 6000);
          const vRes = await fetch(fetchUrl, { signal: controller.signal });
          clearTimeout(timer);
          if (vRes.ok) {
            const vData = await vRes.json();
            const rawDisp = vData.display_name || h.display_name || '';
            const cleanDisp = (!isLocalHost(h.name) && rawDisp.trim().toLowerCase() === 'local') ? '' : rawDisp;
            const rawRepHost = vData.host || '';
            const cleanRepHost = (!isLocalHost(h.name) && rawRepHost.trim().toLowerCase() === 'local') ? '' : rawRepHost;
            return {
              ...h,
              online: true,
              version: vData.version || 'online',
              displayName: cleanDisp,
              reportedHost: cleanRepHost,
              latencyMs: Date.now() - start
            };
          }
        } catch (e) {}
        // Fall back to daemon-reported live health if direct browser fetch timed out or failed
        if (h.online !== undefined) {
          const fallbackDisp = h.display_name || h.displayName || '';
          const cleanFallbackDisp = (!isLocalHost(h.name) && fallbackDisp.trim().toLowerCase() === 'local') ? '' : fallbackDisp;
          return {
            ...h,
            online: !!h.online,
            version: h.version || 'online',
            displayName: cleanFallbackDisp,
            latencyMs: h.latency_ms != null ? h.latency_ms : (h.latencyMs != null ? h.latencyMs : null)
          };
        }
        return {
          ...h,
          online: false,
          latencyMs: null
        };
      }));

      let hadHostStateChange = false;
      probedHosts.forEach(ph => {
        const prev = prevHosts.find(p => p.name === ph.name);
        if (prev && prev.online !== ph.online) {
          hadHostStateChange = true;
        }
      });

      state.hosts = probedHosts;
      renderHosts();
      refreshUpdateBadge();

      if (hadHostStateChange) {
        fetchSessions();
        fetchTreeNodes();
      }
    }
  } catch (err) {
    console.warn('Failed to fetch hosts:', err);
  }
}

function renderHosts() {
  if (!el.hostList) return;
  el.hostList.innerHTML = '';
  const selfName = getSelfHostName();
  const selfDisp = getSelfDisplayName();
  const localHost = {
    name: selfName,
    displayName: selfDisp,
    url: '',
    online: true,
    isSelf: true
  };
  const remoteHosts = (state.hosts || []).filter(h => !isLocalHost(h.name));
  const hostsToRender = [localHost, ...remoteHosts];

  hostsToRender.forEach(h => {
    const span = document.createElement('span');
    span.className = `host-badge ${h.online ? 'host-online' : 'host-offline'}`;
    const statusDot = h.online ? '🟢' : '🔴';
    const cleanDisp = (!h.isSelf && h.displayName && h.displayName.trim().toLowerCase() === 'local') ? '' : h.displayName;
    const label = cleanDisp || formatHostLabel(h.name);
    span.textContent = `${label} ${statusDot}`;
    span.title = h.online
      ? `${label} is ONLINE (${h.latencyMs != null ? h.latencyMs + 'ms' : 'connected'}, v${h.version || '?'})`
      : `${label} is OFFLINE (Click to reconnect SSH tunnel / inspect)`;
    span.style.cursor = 'pointer';
    span.addEventListener('click', () => showHostSummaryModal(h));
    el.hostList.appendChild(span);
  });
}

async function fetchWorkspaces() {
  try {
    const res = await fetch('/v1/workspaces?include_tree=true');
    if (!res.ok) return state.workspaces || [];
    const list = (await res.json()) || [];
    state.workspaces = Array.isArray(list) ? list : [];
    const active = resolveActiveWorkspace(state.workspaces, state.activeWorkspaceId);
    const nextId = active ? active.id : '';
    if (nextId !== state.activeWorkspaceId) {
      state.activeWorkspaceId = nextId;
      saveStoredWorkspaceId(nextId);
    }
    return state.workspaces;
  } catch (err) {
    console.warn('Failed to fetch workspaces:', err);
    return state.workspaces || [];
  }
}

async function postHierarchyJSON(url, payload) {
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message || errObj.error) msg = errObj.message || errObj.error;
    } catch (_) {}
    throw new Error(msg || `HTTP ${res.status}`);
  }
  return res.json();
}

async function createWorkspace(payload) {
  return postHierarchyJSON('/v1/workspaces', payload);
}

async function createProject(workspaceId, payload) {
  return postHierarchyJSON(`/v1/workspaces/${encodeURIComponent(workspaceId)}/projects`, payload);
}

async function createSubproject(projectId, payload) {
  return postHierarchyJSON(`/v1/projects/${encodeURIComponent(projectId)}/subprojects`, payload);
}

async function updateWorkspace(id, payload) {
  const res = await fetch(`/v1/workspaces/${encodeURIComponent(id)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `HTTP ${res.status}`);
  }
  return res.json();
}

async function deleteWorkspace(id) {
  const res = await fetch(`/v1/workspaces/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `HTTP ${res.status}`);
  }
  return res.json();
}

// Fetch Tree Nodes across all available hosts

async function fetchTreeNodes() {
  try {
    const targetHosts = [
      { name: getSelfHostName(), url: '' },
      ...(state.hosts || []).filter(h => h.url && !isLocalHost(h.name))
    ];

    const nodeArrays = await Promise.all(targetHosts.map(async (h) => {
      try {
        const fetchUrl = h.url ? `${h.url.replace(/\/$/, '')}/v1/nodes` : '/v1/nodes';
        const res = await fetch(fetchUrl);
        if (res.ok) {
          return await res.json() || [];
        }
      } catch (e) {}
      return [];
    }));

    const rawNodes = nodeArrays.flat();
    const nodeMap = new Map();
    rawNodes.forEach(n => {
      if (n && n.path) {
        if (!nodeMap.has(n.path) || (!nodeMap.get(n.path).project_dir && n.project_dir)) {
          nodeMap.set(n.path, n);
        }
      }
    });
    state.treeNodes = Array.from(nodeMap.values());
  } catch (err) {
    console.warn('Failed to fetch tree nodes:', err);
  }
}

const lastReconnectAttempt = {};
let pendingSessionBoundaryCapturer = null;

function registerPendingSessionBoundaryCapture(fn) {
  pendingSessionBoundaryCapturer = typeof fn === 'function' ? fn : null;
}

// Client-Side Multi-Host Session Aggregation & Deduplication
async function fetchSessions() {
  try {
    const clearStalePending = pendingSessionBoundaryCapturer ? pendingSessionBoundaryCapturer() : null;
    const targetHosts = [
      { name: getSelfHostName(), url: '' },
      ...state.hosts.filter(h => h.url && !isLocalHost(h.name))
    ];

    const sessionArrays = await Promise.all(targetHosts.map(async (h) => {
      try {
        const fetchUrl = h.url ? `${h.url.replace(/\/$/, '')}/v1/sessions` : '/v1/sessions';
        const res = await fetch(fetchUrl);
        if (res.ok) {
          const list = await res.json() || [];
          return list
            .filter(s => sessionBelongsToHost(s, h))
            .map(s => ({
              ...s,
              host: !isLocalHost(h.name) ? h.name : (s.host || getSelfHostName()),
              hostUrl: h.url || ''
            }));
        }
      } catch (e) {
        console.warn(`Host ${h.name} unreachable:`, e);
        const now = Date.now();
        const lastAttempt = lastReconnectAttempt[h.name] || 0;
        if (now - lastAttempt > 15000 && h.url && (h.url.includes('127.0.0.1') || h.url.includes('localhost'))) {
          lastReconnectAttempt[h.name] = now;
          fetch('/v1/hosts/reconnect', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ name: h.name })
          }).catch(() => {});
        }
      }
      return [];
    }));

    const rawSessions = sessionArrays.flat();
    if (clearStalePending) {
      clearStalePending();
    }
    state.sessions = deduplicateSessions(rawSessions);
    renderTree();
    updateOpenTabsState();
  } catch (err) {
    console.error('Failed to fetch sessions:', err);
  }
}

// Helper: Get timestamp (ms) for latest interaction

async function fetchSettings() {
  try {
    const res = await fetch('/v1/settings');
    if (res.ok) {
      state.settings = await res.json();
    }
  } catch (err) {
    console.warn('Failed to fetch settings:', err);
    state.settings = {
      auto_done_enabled: 'true',
      auto_done_hours: '24',
      auto_archive_enabled: 'true',
      auto_archive_days: '7',
      done_collapsed_by_default: 'true',
      later_collapsed_by_default: 'false',
      hide_session_tabs: 'false',
      web_theme: getStoredThemeId(),
      web_chat_width: getStoredChatWidthId()
    };
  }
  applyTheme(state.settings?.web_theme || getStoredThemeId(), { persist: true });
  applyChatWidth(state.settings?.web_chat_width || getStoredChatWidthId(), { persist: true });
  applyTabStripVisibility();
}

async function updateSettings(newSettings) {
  try {
    const res = await fetch('/v1/settings', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(newSettings)
    });
    if (res.ok) {
      state.settings = await res.json();
      if (state.settings.host_name) state.selfHost.name = state.settings.host_name;
      if (state.settings.display_name !== undefined) state.selfHost.displayName = state.settings.display_name;
      applyTheme(state.settings.web_theme, { persist: true });
      applyChatWidth(state.settings?.web_chat_width || getStoredChatWidthId(), { persist: true });
      applyTabStripVisibility();
      renderHosts();
      renderTree();
      return true;
    }
  } catch (err) {
    console.error('Failed to save settings:', err);
  }
  return false;
}

// Session Done Evaluation (Dynamic Virtual Attribute)

async function setSessionDoneState(sessionId, sessionHost, isDone) {
  try {
    const sess = state.sessions.find(s => s.id === sessionId);
    if (sess) {
      sess.is_done = isDone;
      if (isDone) {
        sess.is_later = false;
      }
      renderTree();
    }
    const hostRec = (state.hosts || []).find(h => h.name === sessionHost);
    const baseUrl = (sess && sess.hostUrl) ? sess.hostUrl.replace(/\/$/, '') : (hostRec && hostRec.url && !isLocalHost(sessionHost) ? hostRec.url.replace(/\/$/, '') : '');
    const action = isDone ? 'done' : 'active';
    const url = `${baseUrl}/v1/sessions/control?id=${encodeURIComponent(sessionId)}&action=${action}`;
    const res = await fetch(url, { method: 'POST' });
    if (res.ok) {
      await fetchSessions();
    }
  } catch (err) {
    console.error(`Failed to set session ${sessionId} done state:`, err);
  }
}

async function setSessionLaterState(sessionId, sessionHost, isLater) {
  try {
    const sess = state.sessions.find(s => s.id === sessionId);
    if (sess) {
      sess.is_later = isLater;
      if (isLater) {
        sess.is_done = false;
      }
      renderTree();
    }
    const hostRec = (state.hosts || []).find(h => h.name === sessionHost);
    const baseUrl = (sess && sess.hostUrl) ? sess.hostUrl.replace(/\/$/, '') : (hostRec && hostRec.url && !isLocalHost(sessionHost) ? hostRec.url.replace(/\/$/, '') : '');
    const action = isLater ? 'later' : 'active';
    const url = `${baseUrl}/v1/sessions/control?id=${encodeURIComponent(sessionId)}&action=${action}`;
    const res = await fetch(url, { method: 'POST' });
    if (res.ok) {
      await fetchSessions();
    }
  } catch (err) {
    console.error(`Failed to set session ${sessionId} later state:`, err);
  }
}


function deduplicateSessions(list) {
  const merged = new Map();

  list.forEach(sess => {
    let dedupKey = '';
    const host = isLocalHost(sess.host) ? getSelfHostName() : sess.host;
    const nativeId = sess.native_id || '';

    if (nativeId && !nativeId.startsWith('proc-')) {
      dedupKey = `${host}::native::${nativeId}`;
    } else if (sess.pid && sess.pid > 0) {
      dedupKey = `${host}::pid::${sess.pid}`;
    } else if (sess.tmux_name && sess.tmux_name.startsWith('ackbar-')) {
      const parts = sess.tmux_name.split('-');
      if (parts.length >= 3) {
        const suffix = parts.slice(2).join('-');
        dedupKey = `${host}::native::${suffix}`;
      } else {
        dedupKey = `${host}::tmux::${sess.tmux_name}`;
      }
    } else {
      dedupKey = `${host}::id::${sess.id || (sess.host + ':' + sess.native_id)}`;
    }

    if (!merged.has(dedupKey)) {
      merged.set(dedupKey, { ...sess });
    } else {
      const existing = merged.get(dedupKey);
      if (sess.name && !isRawSessionName(sess.name)) {
        existing.name = sess.name;
      } else if (!existing.name || isRawSessionName(existing.name)) {
        if (sess.name) existing.name = sess.name;
      }

      if (sess.is_supervisor) {
        existing.is_supervisor = true;
      }
      if (sess.current_task_id && !existing.current_task_id) {
        existing.current_task_id = sess.current_task_id;
      }
      if (sess.node_path && !existing.node_path) {
        existing.node_path = sess.node_path;
      }

      if (sess.managed || (sess.state && sess.state !== 4)) {
        existing.id = sess.id;
        existing.managed = true;
        existing.state = sess.state || existing.state;
        existing.pid = sess.pid || existing.pid;
        existing.tmux_name = sess.tmux_name || existing.tmux_name;
        existing.context_pct = sess.context_pct || existing.context_pct;
        existing.started_at = sess.started_at || existing.started_at;

        const sessTime = getSessionTimestamp(sess);
        const existingTime = getSessionTimestamp(existing);
        if (sessTime > existingTime) {
          existing.last_event_at = sess.last_event_at || existing.last_event_at;
        }

        existing.first_prompt = sess.first_prompt || existing.first_prompt;
        existing.last_prompt = sess.last_prompt || existing.last_prompt;
      }
    }
  });

  return sortSessionsByInteraction(Array.from(merged.values()));
}

function isRawSessionName(n) {
  if (!n) return true;
  let s = String(n).trim();
  if (s.endsWith(':')) s = s.slice(0, -1).trim();
  const lower = s.toLowerCase();
  if (lower === 'antigravity' || lower === 'claude-code' || lower === 'codex' || lower === 'grok' || lower === 'cli' || lower === 'mock-agent') return true;
  if (lower.startsWith('ackbar-') || lower.startsWith('proc-')) return true;
  if (lower.startsWith('antigravity (') || lower.startsWith('claude-code (') || lower.startsWith('codex (') || lower.startsWith('grok (') || lower.startsWith('claude code (')) return true;
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(s)) return true;
  return false;
}

// Server-Sent Events (SSE) Multi-Host Stream for Live Updates

async function moveSessionToGroup(sessionId, sessionHost, targetPath) {
  try {
    const sess = state.sessions.find(s => s.id === sessionId);
    const hostRec = (state.hosts || []).find(h => h.name === sessionHost);
    const baseUrl = (sess && sess.hostUrl) ? sess.hostUrl.replace(/\/$/, '') : (hostRec && hostRec.url && !isLocalHost(sessionHost) ? hostRec.url.replace(/\/$/, '') : '');
    const url = `${baseUrl}/v1/sessions/control?id=${encodeURIComponent(sessionId)}&action=move&node_path=${encodeURIComponent(targetPath)}`;
    const res = await fetch(url, { method: 'POST' });
    if (res.ok) {
      if (sess && targetPath) {
        recordGroupSpawn({ group: targetPath, host: sess.host || sessionHost, agent: sess.agent, cwd: sess.cwd });
      }
      await fetchSessions();
    }
  } catch (err) {
    console.error('Failed to move session:', err);
  }
}

// Establish or Re-establish WebSocket Connection for a Terminal Tab

async function handleReconnectHost(h) {
  showModal(`Reconnecting ${h.name}`, `
    <div style="padding: 32px 20px; text-align: center;">
      <div class="modal-loading-spinner"></div>
      <div style="font-size: 15px; font-weight: 600; color: var(--text-bright); margin-bottom: 6px;">Reconnecting SSH tunnel to ${h.name}...</div>
      <div style="font-size: 12px; color: var(--text-muted); font-family: var(--font-mono);">${h.url || 'remote host'}</div>
    </div>
  `, '');

  try {
    const res = await fetch('/v1/hosts/reconnect', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: h.name })
    });
    const data = await res.json().catch(() => ({}));

    if (res.ok && data.status === 'success') {
      showModal(`Reconnecting ${h.name}`, `
        <div style="padding: 32px 20px; text-align: center;">
          <div style="font-size: 38px; margin-bottom: 12px; color: var(--accent-green);">✓</div>
          <div style="font-size: 16px; font-weight: 600; color: var(--accent-green); margin-bottom: 6px;">Connection Succeeded</div>
          <div style="font-size: 12px; color: var(--text-muted);">${data.message || 'SSH tunnel reconnected successfully.'}</div>
        </div>
      `, '');

      await fetchHosts();
      await fetchSessions();
      await fetchTreeNodes();

      setTimeout(() => {
        hideModal();
      }, 1000);
    } else {
      const errMsg = data.message || (data.error ? (data.error.message || data.error) : 'Unknown connection error');
      showModal(`Reconnection Failed: ${h.name}`, `
        <div style="padding: 24px 20px; text-align: center;">
          <div style="font-size: 38px; margin-bottom: 12px; color: var(--accent-red);">✗</div>
          <div style="font-size: 16px; font-weight: 600; color: var(--accent-red); margin-bottom: 8px;">Connection Failed</div>
          <div style="font-size: 12px; color: var(--text-muted); margin-bottom: 16px; line-height: 1.5; max-width: 440px; margin-left: auto; margin-right: auto; word-break: break-word;">
            ${escapeHtml(errMsg)}
          </div>
        </div>
      `, `
        <button class="btn btn-secondary" id="mBtnBackToDetails">← Go Back to Details</button>
        <button class="btn btn-primary" id="mBtnRetryReconnect" style="background: #10b981; border-color: #059669; color: #fff; font-weight: 600;">🔄 Retry</button>
      `);

      document.getElementById('mBtnBackToDetails')?.addEventListener('click', () => {
        showHostSummaryModal(h);
      });
      document.getElementById('mBtnRetryReconnect')?.addEventListener('click', () => {
        handleReconnectHost(h);
      });
    }
  } catch (err) {
    showModal(`Reconnection Failed: ${h.name}`, `
      <div style="padding: 24px 20px; text-align: center;">
        <div style="font-size: 38px; margin-bottom: 12px; color: var(--accent-red);">✗</div>
        <div style="font-size: 16px; font-weight: 600; color: var(--accent-red); margin-bottom: 8px;">Connection Failed</div>
        <div style="font-size: 12px; color: var(--text-muted); margin-bottom: 16px; line-height: 1.5; max-width: 440px; margin-left: auto; margin-right: auto; word-break: break-word;">
          ${escapeHtml(err.message)}
        </div>
      </div>
    `, `
      <button class="btn btn-secondary" id="mBtnBackToDetails">← Go Back to Details</button>
      <button class="btn btn-primary" id="mBtnRetryReconnect" style="background: #10b981; border-color: #059669; color: #fff; font-weight: 600;">🔄 Retry</button>
    `);

    document.getElementById('mBtnBackToDetails')?.addEventListener('click', () => {
      showHostSummaryModal(h);
    });
    document.getElementById('mBtnRetryReconnect')?.addEventListener('click', () => {
      handleReconnectHost(h);
    });
  }
}

async function handleUpdateHost(h) {
  return runSingleHostUpdate(h, {
    showModal,
    hideModal,
    fetchHosts,
    fetchSessions,
    showHostSummaryModal,
    getSnapshot: () => ({
      version: state.version,
      latestVersion: state.latestVersion
    })
  });
}

// Task API Endpoints
async function fetchTasks(options = {}) {
  const params = [];
  if (options.federated !== false) {
    params.push('federated=true');
  }
  if (options.reconcilePRs) {
    params.push('reconcile_prs=true');
  }
  if (options.includeContent) {
    params.push('include_content=true');
  }
  const qs = params.length > 0 ? '?' + params.join('&') : '';
  const res = await fetch('/v1/tasks' + qs);
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `Failed to fetch tasks (${res.status})`);
  }
  return await res.json() || [];
}

async function fetchTaskDeliverable(id) {
  const res = await fetch(`/v1/tasks/deliverable?id=${encodeURIComponent(id)}`);
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `Failed to fetch deliverable (${res.status})`);
  }
  return await res.json();
}

async function createTask(task) {
  const res = await fetch('/v1/tasks', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(task)
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || 'Failed to create task');
  }
  return await res.json();
}

async function updateTask(task) {
  const res = await fetch('/v1/tasks', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(task)
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || 'Failed to update task');
  }
  return await res.json();
}

async function sendTaskEvent(taskID, eventType, payload) {
  const res = await fetch('/v1/tasks/event', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      task_id: taskID,
      event_type: eventType,
      payload: payload
    })
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || 'Failed to send task event');
  }
  return await res.json();
}

async function fetchStandup(group = '', days = 1, format = 'json') {
  const params = new URLSearchParams();
  if (group && group !== 'all') params.set('group', group);
  if (days) params.set('days', days);
  if (format) params.set('format', format);
  const res = await fetch(`/v1/standup?${params.toString()}`);
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `Failed to fetch standup (${res.status})`);
  }
  if (format === 'json') {
    return await res.json();
  }
  return await res.text();
}

async function synthesizeBriefing(group = '', days = 1) {
  const res = await fetch('/v1/briefings/synthesize', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ group: group && group !== 'all' ? group : '', mode: 'standup', days: days || 1 })
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || 'Failed to synthesize briefing');
  }
  return await res.json();
}

async function mergeTaskPR(taskID, method = 'squash') {
  const res = await fetch('/v1/tasks/merge-pr', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ task_id: taskID, method })
  });
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message) msg = errObj.message;
    } catch (_) {}
    throw new Error(msg || 'Failed to merge PR');
  }
  return await res.json();
}

function getTargetHosts() {
  const selfName = getSelfHostName();
  const selfDisp = getSelfDisplayName();
  const localHost = {
    name: selfName,
    displayName: selfDisp || formatHostLabel(selfName),
    url: '',
    online: true,
    isSelf: true
  };
  const remoteHosts = (state.hosts || [])
    .filter(h => !isLocalHost(h.name))
    .map(h => ({
      name: h.name,
      displayName: h.displayName || formatHostLabel(h.name),
      url: (h.url || '').replace(/\/$/, ''),
      online: h.online !== false,
      isSelf: false
    }));
  return [localHost, ...remoteHosts];
}

async function fetchAgentStatuses(hostUrl = '') {
  const base = hostUrl ? hostUrl.replace(/\/$/, '') : '';
  const res = await fetch(`${base}/v1/agents/status`);
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message) msg = errObj.message;
    } catch (_) {}
    throw new Error(msg || 'Failed to fetch agent statuses');
  }
  return await res.json();
}

async function fetchAllAgentStatuses() {
  const targetHosts = getTargetHosts();
  const results = await Promise.allSettled(targetHosts.map(async (h) => {
    try {
      const data = await fetchAgentStatuses(h.url);
      return {
        host: h.name,
        displayName: h.displayName,
        url: h.url,
        isSelf: h.isSelf,
        online: true,
        agents: data.agents || [],
        skillsRepo: data.skills_repo || null,
        version: data.version || state.version || '',
        error: null
      };
    } catch (err) {
      return {
        host: h.name,
        displayName: h.displayName,
        url: h.url,
        isSelf: h.isSelf,
        online: false,
        agents: [],
        skillsRepo: null,
        version: '',
        error: err.message || 'Host unreachable'
      };
    }
  }));

  return results.map((r, i) => {
    if (r.status === 'fulfilled') {
      return r.value;
    }
    const h = targetHosts[i] || {};
    return {
      host: h.name || 'unknown',
      displayName: h.displayName || 'Unknown',
      url: h.url || '',
      isSelf: !!h.isSelf,
      online: false,
      agents: [],
      skillsRepo: null,
      version: '',
      error: r.reason ? (r.reason.message || String(r.reason)) : 'Request failed'
    };
  });
}

async function provisionAgents(agents = ['all'], hostUrl = '', extra = {}) {
  const base = hostUrl ? hostUrl.replace(/\/$/, '') : '';
  const payload = { agents, ...extra };
  const res = await fetch(`${base}/v1/agents/provision`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message) msg = errObj.message;
    } catch (_) {}
    throw new Error(msg || 'Failed to configure agents');
  }
  return await res.json();
}

async function syncSkillsRepo(hostUrl = '', options = {}) {
  const base = hostUrl ? hostUrl.replace(/\/$/, '') : '';
  const res = await fetch(`${base}/v1/agents/skills-repo/sync`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(options)
  });
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message) msg = errObj.message;
    } catch (_) {}
    throw new Error(msg || 'Failed to sync skills repository');
  }
  return await res.json();
}

async function provisionAllHosts(agents = ['all']) {
  const targetHosts = getTargetHosts();
  const results = await Promise.allSettled(targetHosts.map(async (h) => {
    try {
      const data = await provisionAgents(agents, h.url);
      return {
        host: h.name,
        displayName: h.displayName,
        url: h.url,
        isSelf: h.isSelf,
        success: true,
        agents: data.agents || [],
        error: null
      };
    } catch (err) {
      return {
        host: h.name,
        displayName: h.displayName,
        url: h.url,
        isSelf: h.isSelf,
        success: false,
        agents: [],
        error: err.message || 'Provisioning failed'
      };
    }
  }));

  return results.map((r, i) => {
    if (r.status === 'fulfilled') {
      return r.value;
    }
    const h = targetHosts[i] || {};
    return {
      host: h.name || 'unknown',
      displayName: h.displayName || 'Unknown',
      url: h.url || '',
      isSelf: !!h.isSelf,
      success: false,
      agents: [],
      error: r.reason ? (r.reason.message || String(r.reason)) : 'Request failed'
    };
  });
}

async function deleteTask(taskId) {
  const res = await fetch(`/v1/tasks?id=${encodeURIComponent(taskId)}`, {
    method: 'DELETE'
  });
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message) msg = errObj.message;
    } catch (_) {}
    throw new Error(msg || 'Failed to delete task');
  }
  return res.json();
}

async function deduplicateTasks() {
  const res = await fetch('/v1/tasks/deduplicate', {
    method: 'POST'
  });
  if (!res.ok) {
    const errText = await res.text();
    let msg = errText;
    try {
      const errObj = JSON.parse(errText);
      if (errObj.message) msg = errObj.message;
    } catch (_) {}
    throw new Error(msg || 'Failed to deduplicate tasks');
  }
  return res.json();
}

async function spawnZeroInputSupervisor(agent = 'claude-code', hostName = '') {
  let chosenAgent = 'claude-code';
  let chosenHost = hostName;
  if (agent === 'claude-code' || agent === 'antigravity' || agent === 'codex' || agent === 'grok') {
    chosenAgent = agent;
  } else if (agent && !hostName) {
    chosenHost = agent;
  } else if (agent) {
    chosenAgent = agent;
  }

  const res = await fetch('/v1/sessions/spawn', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      is_supervisor: true,
      agent: chosenAgent || 'claude-code',
      engine_type: 'headless',
      host: chosenHost || getSelfHostName()
    })
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || 'Failed to spawn supervisor session');
  }
  const data = await res.json();
  await fetchSessions();
  return data;
}

async function fetchNotes({ includeArchived = true, federated = false, workspaceId = '' } = {}) {
  const params = new URLSearchParams();
  if (includeArchived) params.set('include_archived', 'true');
  if (federated) params.set('federated', 'true');
  const cleanWsId = String(workspaceId || '').trim();
  if (cleanWsId) params.set('workspace_id', cleanWsId);
  const qs = params.toString();
  const res = await fetch(`/v1/notes${qs ? `?${qs}` : ''}`);
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `HTTP ${res.status}`);
  }
  return res.json();
}

async function saveNote(note) {
  const res = await fetch('/v1/notes', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(note)
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `HTTP ${res.status}`);
  }
  return res.json();
}

async function deleteNote(id) {
  const res = await fetch(`/v1/notes?id=${encodeURIComponent(id)}`, {
    method: 'DELETE'
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `HTTP ${res.status}`);
  }
  return res.json();
}

function withHostQuery(path, host = '') {
  const cleanHost = String(host || '').trim();
  if (!cleanHost) return path;
  const sep = path.includes('?') ? '&' : '?';
  return `${path}${sep}host=${encodeURIComponent(cleanHost)}`;
}

async function parseMCPAPIError(res, fallbackMsg) {
  const errText = await res.text().catch(() => '');
  let msg = errText;
  let code = '';
  try {
    const errObj = JSON.parse(errText);
    if (errObj && typeof errObj === 'object') {
      code = errObj.error || '';
      msg = errObj.error_description || errObj.message || errObj.error || errText;
    }
  } catch (_) {}
  const err = new Error(String(msg || fallbackMsg || `HTTP ${res.status}`).trim());
  err.status = res.status;
  if (code) err.code = code;
  return err;
}

async function fetchMCPTokens(host = '') {
  const res = await fetch(withHostQuery('/v1/mcp/tokens', host));
  if (!res.ok) {
    throw await parseMCPAPIError(res, `Failed to fetch MCP tokens (${res.status})`);
  }
  return (await res.json()) || [];
}

async function createMCPToken(payload, host = '') {
  const res = await fetch(withHostQuery('/v1/mcp/tokens', host), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload || {})
  });
  if (!res.ok) {
    throw await parseMCPAPIError(res, `Failed to create MCP token (${res.status})`);
  }
  return res.json();
}

async function revokeMCPToken(id, host = '') {
  const res = await fetch(withHostQuery(`/v1/mcp/tokens/${encodeURIComponent(id)}`, host), {
    method: 'DELETE'
  });
  if (!res.ok) {
    throw await parseMCPAPIError(res, `Failed to revoke MCP token (${res.status})`);
  }
  return res.json();
}

async function fetchOAuthGrants(host = '') {
  const res = await fetch(withHostQuery('/v1/oauth/grants', host));
  if (!res.ok) {
    throw await parseMCPAPIError(res, `Failed to fetch OAuth grants (${res.status})`);
  }
  return (await res.json()) || [];
}

async function revokeOAuthGrant(familyId, host = '') {
  const res = await fetch(withHostQuery(`/v1/oauth/grants/${encodeURIComponent(familyId)}`, host), {
    method: 'DELETE'
  });
  if (!res.ok) {
    throw await parseMCPAPIError(res, `Failed to revoke OAuth grant (${res.status})`);
  }
  return res.json();
}

async function revokeAllOAuthTokens(host = '') {
  const res = await fetch(withHostQuery('/v1/oauth/tokens', host), {
    method: 'DELETE'
  });
  if (!res.ok) {
    throw await parseMCPAPIError(res, `Failed to revoke all OAuth tokens (${res.status})`);
  }
  return res.json();
}

export {
  fetchProviders,
  fetchVersion,
  fetchHosts,
  renderHosts,
  fetchTreeNodes,
  fetchWorkspaces,
  createWorkspace,
  createProject,
  createSubproject,
  updateWorkspace,
  deleteWorkspace,
  lastReconnectAttempt,
  fetchSessions,
  fetchSettings,
  updateSettings,
  setSessionDoneState,
  setSessionLaterState,
  deduplicateSessions,
  isRawSessionName,
  registerPendingSessionBoundaryCapture,
  moveSessionToGroup,
  handleReconnectHost,
  handleUpdateHost,
  fetchTasks,
  fetchTaskDeliverable,
  createTask,
  updateTask,
  deleteTask,
  deduplicateTasks,
  spawnZeroInputSupervisor,
  sendTaskEvent,
  fetchStandup,
  synthesizeBriefing,
  mergeTaskPR,
  fetchAgentStatuses,
  provisionAgents,
  syncSkillsRepo,
  getTargetHosts,
  fetchAllAgentStatuses,
  provisionAllHosts,
  fetchNotes,
  saveNote,
  deleteNote,
  fetchMCPTokens,
  createMCPToken,
  revokeMCPToken,
  fetchOAuthGrants,
  revokeOAuthGrant,
  revokeAllOAuthTokens
};
