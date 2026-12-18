// Remote MCP Tokens & OAuth Grants Settings Panel (Multi-Host)
import { state } from './state.js';
import { escapeHtml, formatHostLabel, isLocalHost, getSelfHostName, getSelfDisplayName } from './utils.js';
import {
  fetchMCPTokens,
  createMCPToken,
  revokeMCPToken,
  fetchOAuthGrants,
  revokeOAuthGrant,
  revokeAllOAuthTokens
} from './api.js';

const MCP_HOST_STORAGE_KEY = 'ackbar.mcp_settings_host';

function getStoredMCPHost() {
  try {
    return typeof localStorage !== 'undefined' ? (localStorage.getItem(MCP_HOST_STORAGE_KEY) || '') : '';
  } catch (_) {
    return '';
  }
}

function saveStoredMCPHost(host) {
  try {
    if (typeof localStorage !== 'undefined') {
      if (host) localStorage.setItem(MCP_HOST_STORAGE_KEY, String(host));
      else localStorage.removeItem(MCP_HOST_STORAGE_KEY);
    }
  } catch (_) {}
}

function formatWorkspaceAllowlist(allowedWorkspaces, workspaces = []) {
  if (!Array.isArray(allowedWorkspaces) || allowedWorkspaces.length === 0) {
    return 'All Workspaces';
  }
  const byId = new Map();
  for (const ws of workspaces || []) {
    if (ws && ws.id) {
      byId.set(ws.id, ws.name || ws.id);
    }
  }
  const resolved = allowedWorkspaces
    .map(id => String(id || '').trim())
    .filter(Boolean)
    .map(id => byId.get(id) || id);
  return resolved.length > 0 ? resolved.join(', ') : 'All Workspaces';
}

function buildMCPTokenPayload({ label = '', scope = 'ackbar:read ackbar:control', allWorkspaces = true, selectedWorkspaceIds = [] } = {}) {
  const cleanLabel = String(label || '').trim();
  const cleanScope = String(scope || '').trim() === 'ackbar:read'
    ? 'ackbar:read'
    : 'ackbar:read ackbar:control';
  const cleanWorkspaces = allWorkspaces
    ? []
    : Array.from(new Set((selectedWorkspaceIds || []).map(id => String(id || '').trim()).filter(Boolean)));
  return {
    label: cleanLabel,
    scope: cleanScope,
    allowed_workspaces: cleanWorkspaces
  };
}

function formatMCPScopeLabel(scope) {
  const raw = String(scope || '').trim();
  if (raw.includes('ackbar:control')) {
    return 'Full Control';
  }
  return 'Read-Only';
}

function formatMCPTimestamp(unixSeconds) {
  const n = Number(unixSeconds);
  if (!n || !Number.isFinite(n) || n <= 0) {
    return 'Never';
  }
  try {
    return new Date(n * 1000).toLocaleString();
  } catch (_) {
    return String(n);
  }
}

function formatMCPError(err, hostLabel = 'this host') {
  const status = err && typeof err.status === 'number' ? err.status : 0;
  const code = err && err.code ? String(err.code) : '';
  const message = err && err.message ? String(err.message) : 'Request failed';
  if (status === 403 || code === 'oauth_disabled') {
    return `Remote MCP & OAuth is disabled on ${hostLabel} (ACKBAR_TOKEN is not configured).`;
  }
  if (status === 404) {
    if (code === 'host_not_found') {
      return `Host "${hostLabel}" was not found on the local daemon.`;
    }
    return `Remote MCP token management is not supported on ${hostLabel} (update daemon to the latest version).`;
  }
  if (status === 502 && code === 'upstream_auth_failed') {
    return `Authentication failed on ${hostLabel}. Verify both hosts share the same ACKBAR_TOKEN.`;
  }
  if (status === 502 || code === 'upstream_unreachable') {
    return `Host "${hostLabel}" is offline or unreachable.`;
  }
  return message;
}

function normalizeHostOptions(rawHosts) {
  const seen = new Set();
  const list = [];
  const candidates = Array.isArray(rawHosts) ? rawHosts : [];

  for (const h of candidates) {
    if (!h || !h.name) continue;
    const local = Boolean(h.is_local) || isLocalHost(h.name);
    const value = local ? '' : String(h.name);
    const dedupKey = local ? '__local__' : value.toLowerCase();
    if (seen.has(dedupKey)) continue;
    seen.add(dedupKey);
    const labelBase = h.display_name || h.displayName || formatHostLabel(h.name);
    list.push({
      value,
      name: String(h.name),
      label: labelBase,
      online: local ? true : Boolean(h.online),
      isLocal: local
    });
  }

  if (!seen.has('__local__')) {
    const selfName = getSelfHostName();
    const selfDisp = getSelfDisplayName();
    list.unshift({
      value: '',
      name: selfName,
      label: selfDisp || formatHostLabel(selfName),
      online: true,
      isLocal: true
    });
  }

  return list;
}

async function renderMCPSettingsSection(container, options = {}) {
  if (!container) return null;

  const api = {
    fetchMCPTokens: options.fetchMCPTokens || fetchMCPTokens,
    createMCPToken: options.createMCPToken || createMCPToken,
    revokeMCPToken: options.revokeMCPToken || revokeMCPToken,
    fetchOAuthGrants: options.fetchOAuthGrants || fetchOAuthGrants,
    revokeOAuthGrant: options.revokeOAuthGrant || revokeOAuthGrant,
    revokeAllOAuthTokens: options.revokeAllOAuthTokens || revokeAllOAuthTokens,
    fetchFn: options.fetchFn || (typeof fetch === 'function' ? fetch.bind(globalThis) : null),
    clipboard: options.clipboard || (typeof navigator !== 'undefined' ? navigator.clipboard : null),
    confirmFn: options.confirmFn || (typeof confirm === 'function' ? confirm : () => true),
    workspaces: Array.isArray(options.workspaces) ? options.workspaces : null
  };

  container.innerHTML = `
    <div class="settings-section-title"><span>🔑</span> Remote MCP &amp; OAuth</div>
    <div class="settings-section-desc">Create scoped <code>ackbar_mcp_...</code> credentials and manage active OAuth 2.1 grants for any host in your fleet.</div>

    <div class="settings-row mcp-host-row">
      <label class="settings-row-label" for="mcpSettingsHostSelect">Target Host</label>
      <div class="settings-input-group mcp-host-select-wrap">
        <select id="mcpSettingsHostSelect" class="form-input"></select>
        <button type="button" class="btn btn-secondary btn-sm" id="btnRefreshMCPSettings">↻ Refresh</button>
      </div>
    </div>

    <div id="mcpTokenSecretBanner" class="mcp-secret-banner" hidden></div>

    <div class="mcp-create-box">
      <div class="mcp-subsection-title">Create MCP Token</div>
      <div class="mcp-create-grid">
        <input type="text" id="mcpTokenLabelInput" class="form-input" maxlength="100" placeholder="e.g. Gemini Personal, Claude Desktop" autocomplete="off" />
        <select id="mcpTokenScopeSelect" class="form-input">
          <option value="ackbar:read ackbar:control">Full Control (ackbar:read ackbar:control)</option>
          <option value="ackbar:read">Read-Only (ackbar:read)</option>
        </select>
      </div>
      <div class="mcp-workspaces-block">
        <div class="mcp-workspaces-label">Allowed Workspaces</div>
        <div id="mcpWorkspacesCheckboxes" class="mcp-workspaces-list"></div>
      </div>
      <div class="mcp-create-actions">
        <button type="button" class="btn btn-primary btn-sm" id="btnCreateMCPToken">＋ Create Token</button>
        <span id="mcpCreateStatus" class="mcp-inline-status"></span>
      </div>
    </div>

    <div class="mcp-list-block">
      <div class="mcp-list-header">
        <div class="mcp-subsection-title">MCP Tokens</div>
      </div>
      <div id="mcpTokensList" class="mcp-items-list">
        <div class="mcp-empty-state">Loading MCP tokens...</div>
      </div>
    </div>

    <div class="mcp-list-block">
      <div class="mcp-list-header">
        <div class="mcp-subsection-title">Active OAuth Grants</div>
        <button type="button" class="btn btn-secondary btn-sm mcp-danger-btn" id="btnRevokeAllOAuthGrants" disabled>Revoke All</button>
      </div>
      <div id="mcpOAuthGrantsList" class="mcp-items-list">
        <div class="mcp-empty-state">Loading OAuth grants...</div>
      </div>
    </div>
  `;

  const hostSelect = container.querySelector('#mcpSettingsHostSelect');
  const refreshBtn = container.querySelector('#btnRefreshMCPSettings');
  const secretBanner = container.querySelector('#mcpTokenSecretBanner');
  const labelInput = container.querySelector('#mcpTokenLabelInput');
  const scopeSelect = container.querySelector('#mcpTokenScopeSelect');
  const wsCheckboxesContainer = container.querySelector('#mcpWorkspacesCheckboxes');
  const createBtn = container.querySelector('#btnCreateMCPToken');
  const createStatus = container.querySelector('#mcpCreateStatus');
  const tokensListEl = container.querySelector('#mcpTokensList');
  const grantsListEl = container.querySelector('#mcpOAuthGrantsList');
  const revokeAllBtn = container.querySelector('#btnRevokeAllOAuthGrants');

  let hostOptions = [];
  let selectedHost = '';
  let loadSeq = 0;
  let workspaces = api.workspaces ? [...api.workspaces] : (Array.isArray(state.workspaces) ? [...state.workspaces] : []);

  function getSelectedHostLabel() {
    const match = hostOptions.find(h => h.value === selectedHost);
    return match ? match.label : (selectedHost || getSelfDisplayName() || formatHostLabel(getSelfHostName()));
  }

  function clearSecretBanner() {
    if (!secretBanner) return;
    secretBanner.innerHTML = '';
    secretBanner.hidden = true;
    secretBanner.setAttribute?.('hidden', '');
  }

  function showSecretBanner(rawToken, label) {
    if (!secretBanner) return;
    secretBanner.hidden = false;
    secretBanner.removeAttribute?.('hidden');
    secretBanner.innerHTML = `
      <div class="mcp-secret-header">
        <strong>Token Created: ${escapeHtml(label || 'MCP Token')}</strong>
        <span class="mcp-secret-notice">Shown once — copy now</span>
      </div>
      <div class="mcp-secret-row">
        <code id="mcpSecretTokenValue" class="mcp-secret-code">${escapeHtml(rawToken)}</code>
        <button type="button" class="btn btn-secondary btn-sm" id="btnCopyMCPToken">Copy</button>
        <button type="button" class="btn btn-secondary btn-sm" id="btnDismissMCPToken">Dismiss</button>
      </div>
    `;
    const copyBtn = secretBanner.querySelector('#btnCopyMCPToken');
    const dismissBtn = secretBanner.querySelector('#btnDismissMCPToken');
    copyBtn?.addEventListener('click', async () => {
      try {
        if (api.clipboard && typeof api.clipboard.writeText === 'function') {
          await api.clipboard.writeText(rawToken);
          copyBtn.textContent = 'Copied!';
        } else {
          copyBtn.textContent = 'Copy unavailable';
        }
      } catch (_) {
        copyBtn.textContent = 'Copy failed';
      }
    });
    dismissBtn?.addEventListener('click', clearSecretBanner);
  }

  function renderWorkspaceCheckboxes() {
    if (!wsCheckboxesContainer) return;
    let html = `
      <label class="mcp-ws-option">
        <input type="checkbox" id="mcpWsAllCheckbox" checked />
        <span>All Workspaces</span>
      </label>
    `;
    for (const ws of workspaces) {
      if (!ws || !ws.id) continue;
      html += `
        <label class="mcp-ws-option">
          <input type="checkbox" class="mcp-ws-checkbox" value="${escapeHtml(ws.id)}" data-workspace-id="${escapeHtml(ws.id)}" />
          <span>${escapeHtml(ws.name || ws.id)}</span>
        </label>
      `;
    }
    wsCheckboxesContainer.innerHTML = html;

    const allCb = wsCheckboxesContainer.querySelector('#mcpWsAllCheckbox');
    const wsCbs = Array.from(wsCheckboxesContainer.querySelectorAll('.mcp-ws-checkbox'));

    allCb?.addEventListener('change', () => {
      if (allCb.checked) {
        wsCbs.forEach(cb => { cb.checked = false; });
      }
    });

    wsCbs.forEach(cb => {
      cb.addEventListener('change', () => {
        if (cb.checked) {
          if (allCb) allCb.checked = false;
        } else {
          const anyChecked = wsCbs.some(other => other.checked);
          if (!anyChecked && allCb) allCb.checked = true;
        }
      });
    });
  }

  async function loadWorkspacesIfNeeded() {
    if (workspaces.length > 0 || !api.fetchFn) {
      renderWorkspaceCheckboxes();
      return;
    }
    try {
      const res = await api.fetchFn('/v1/workspaces');
      if (res && res.ok) {
        const data = await res.json();
        if (Array.isArray(data)) {
          workspaces = data;
        }
      }
    } catch (_) {}
    renderWorkspaceCheckboxes();
  }

  async function loadHostOptions() {
    let rawHosts = [];
    if (api.fetchFn) {
      try {
        const res = await api.fetchFn('/v1/hosts?include_local=true');
        if (res && res.ok) {
          const data = await res.json();
          if (Array.isArray(data)) rawHosts = data;
        }
      } catch (_) {}
    }
    if (rawHosts.length === 0 && Array.isArray(state.hosts) && state.hosts.length > 0) {
      rawHosts = state.hosts;
    }
    hostOptions = normalizeHostOptions(rawHosts);

    const stored = getStoredMCPHost();
    if (options.initialHost !== undefined) {
      const match = hostOptions.find(h => h.value === options.initialHost || h.name === options.initialHost);
      selectedHost = match ? match.value : '';
    } else if (stored && hostOptions.some(h => h.value === stored)) {
      selectedHost = stored;
    } else {
      selectedHost = '';
    }

    if (hostSelect) {
      hostSelect.innerHTML = hostOptions.map(h => {
        const statusDot = h.online ? '🟢' : '🔴';
        const localTag = h.isLocal ? ' (local)' : '';
        const selectedAttr = h.value === selectedHost ? ' selected' : '';
        return `<option value="${escapeHtml(h.value)}"${selectedAttr}>${statusDot} ${escapeHtml(h.label)}${localTag}</option>`;
      }).join('');
      hostSelect.value = selectedHost;
    }
  }

  async function loadTokens({ seq, targetHost, targetLabel } = {}) {
    if (!tokensListEl) return;
    const reqSeq = seq !== undefined ? seq : loadSeq;
    const host = targetHost !== undefined ? targetHost : selectedHost;
    const hostLabel = targetLabel !== undefined ? targetLabel : getSelectedHostLabel();
    tokensListEl.innerHTML = '<div class="mcp-empty-state">Loading MCP tokens...</div>';
    try {
      const tokens = await api.fetchMCPTokens(host);
      if (reqSeq !== loadSeq) return;
      const list = Array.isArray(tokens) ? tokens : [];
      if (list.length === 0) {
        tokensListEl.innerHTML = '<div class="mcp-empty-state">No MCP tokens created on this host yet.</div>';
        return;
      }
      tokensListEl.innerHTML = list.map(tok => {
        const wsText = formatWorkspaceAllowlist(tok.allowed_workspaces, workspaces);
        const scopeLabel = formatMCPScopeLabel(tok.scope);
        const lastUsed = formatMCPTimestamp(tok.last_used_at);
        const revokedBadge = tok.revoked
          ? '<span class="mcp-badge mcp-badge-revoked">Revoked</span>'
          : '';
        const revokeBtnHtml = tok.revoked
          ? ''
          : `<button type="button" class="btn btn-secondary btn-sm mcp-danger-btn btn-revoke-mcp-token" data-token-id="${escapeHtml(tok.id)}">Revoke</button>`;
        return `
          <div class="mcp-item-card${tok.revoked ? ' is-revoked' : ''}">
            <div class="mcp-item-main">
              <div class="mcp-item-title-row">
                <span class="mcp-item-title">${escapeHtml(tok.label || 'Unnamed Token')}</span>
                <code class="mcp-token-prefix">${escapeHtml(tok.token_prefix || '')}…</code>
                <span class="mcp-badge">${escapeHtml(scopeLabel)}</span>
                ${revokedBadge}
              </div>
              <div class="mcp-item-meta">
                <span>Workspaces: ${escapeHtml(wsText)}</span>
                <span>Last used: ${escapeHtml(lastUsed)}</span>
              </div>
            </div>
            <div class="mcp-item-actions">${revokeBtnHtml}</div>
          </div>
        `;
      }).join('');

      tokensListEl.querySelectorAll('.btn-revoke-mcp-token').forEach(btn => {
        btn.addEventListener('click', async () => {
          const id = btn.getAttribute('data-token-id');
          if (!id) return;
          btn.disabled = true;
          try {
            await api.revokeMCPToken(id, host);
            if (reqSeq === loadSeq) {
              await refreshAll();
            }
          } catch (err) {
            if (reqSeq !== loadSeq) return;
            btn.disabled = false;
            if (createStatus) {
              createStatus.textContent = formatMCPError(err, hostLabel);
              createStatus.className = 'mcp-inline-status is-error';
            }
          }
        });
      });
    } catch (err) {
      if (reqSeq !== loadSeq) return;
      tokensListEl.innerHTML = `<div class="mcp-error-state">${escapeHtml(formatMCPError(err, hostLabel))}</div>`;
    }
  }

  async function loadGrants({ seq, targetHost, targetLabel } = {}) {
    if (!grantsListEl) return;
    const reqSeq = seq !== undefined ? seq : loadSeq;
    const host = targetHost !== undefined ? targetHost : selectedHost;
    const hostLabel = targetLabel !== undefined ? targetLabel : getSelectedHostLabel();
    grantsListEl.innerHTML = '<div class="mcp-empty-state">Loading OAuth grants...</div>';
    if (revokeAllBtn) revokeAllBtn.disabled = true;
    try {
      const grants = await api.fetchOAuthGrants(host);
      if (reqSeq !== loadSeq) return;
      const list = Array.isArray(grants) ? grants : [];
      if (revokeAllBtn) revokeAllBtn.disabled = list.length === 0;
      if (list.length === 0) {
        grantsListEl.innerHTML = '<div class="mcp-empty-state">No active OAuth grants on this host.</div>';
        return;
      }
      grantsListEl.innerHTML = list.map(grant => {
        const clientTitle = grant.client_name || grant.client_id || 'OAuth Client';
        const labelHtml = grant.label ? `<span class="mcp-grant-label">(${escapeHtml(grant.label)})</span>` : '';
        const wsText = formatWorkspaceAllowlist(grant.allowed_workspaces, workspaces);
        const scopeLabel = formatMCPScopeLabel(grant.scope);
        const lastUsed = formatMCPTimestamp(grant.last_used_at);
        const expiresAt = formatMCPTimestamp(grant.expires_at);
        return `
          <div class="mcp-item-card">
            <div class="mcp-item-main">
              <div class="mcp-item-title-row">
                <span class="mcp-item-title">${escapeHtml(clientTitle)}</span>
                ${labelHtml}
                <span class="mcp-badge">${escapeHtml(scopeLabel)}</span>
              </div>
              <div class="mcp-item-meta">
                <span>Workspaces: ${escapeHtml(wsText)}</span>
                <span>Last used: ${escapeHtml(lastUsed)}</span>
                <span>Expires: ${escapeHtml(expiresAt)}</span>
              </div>
            </div>
            <div class="mcp-item-actions">
              <button type="button" class="btn btn-secondary btn-sm mcp-danger-btn btn-revoke-oauth-grant" data-family-id="${escapeHtml(grant.family_id)}">Revoke</button>
            </div>
          </div>
        `;
      }).join('');

      grantsListEl.querySelectorAll('.btn-revoke-oauth-grant').forEach(btn => {
        btn.addEventListener('click', async () => {
          const familyId = btn.getAttribute('data-family-id');
          if (!familyId) return;
          btn.disabled = true;
          try {
            await api.revokeOAuthGrant(familyId, host);
            if (reqSeq === loadSeq) {
              await loadGrants({ seq: reqSeq, targetHost: host, targetLabel: hostLabel });
            }
          } catch (err) {
            if (reqSeq !== loadSeq) return;
            btn.disabled = false;
            if (createStatus) {
              createStatus.textContent = formatMCPError(err, hostLabel);
              createStatus.className = 'mcp-inline-status is-error';
            }
          }
        });
      });
    } catch (err) {
      if (reqSeq !== loadSeq) return;
      grantsListEl.innerHTML = `<div class="mcp-error-state">${escapeHtml(formatMCPError(err, hostLabel))}</div>`;
    }
  }

  async function refreshAll() {
    const seq = ++loadSeq;
    const targetHost = selectedHost;
    const targetLabel = getSelectedHostLabel();
    await Promise.all([
      loadTokens({ seq, targetHost, targetLabel }),
      loadGrants({ seq, targetHost, targetLabel })
    ]);
  }

  hostSelect?.addEventListener('change', async () => {
    selectedHost = hostSelect.value || '';
    saveStoredMCPHost(selectedHost);
    clearSecretBanner();
    if (createStatus) {
      createStatus.textContent = '';
      createStatus.className = 'mcp-inline-status';
    }
    await refreshAll();
  });

  refreshBtn?.addEventListener('click', async () => {
    await refreshAll();
  });

  createBtn?.addEventListener('click', async () => {
    const allCb = wsCheckboxesContainer?.querySelector('#mcpWsAllCheckbox');
    const wsCbs = Array.from(wsCheckboxesContainer?.querySelectorAll('.mcp-ws-checkbox') || []);
    const selectedWsIds = wsCbs.filter(cb => cb.checked).map(cb => cb.value || cb.getAttribute('data-workspace-id') || '');
    const allWorkspaces = allCb ? Boolean(allCb.checked) : selectedWsIds.length === 0;

    if (!allWorkspaces && selectedWsIds.length === 0) {
      if (createStatus) {
        createStatus.textContent = 'Select at least one workspace or check All Workspaces.';
        createStatus.className = 'mcp-inline-status is-error';
      }
      return;
    }

    const payload = buildMCPTokenPayload({
      label: labelInput?.value || '',
      scope: scopeSelect?.value || 'ackbar:read ackbar:control',
      allWorkspaces,
      selectedWorkspaceIds: selectedWsIds
    });

    if (!payload.label) {
      if (createStatus) {
        createStatus.textContent = 'Enter a token label first.';
        createStatus.className = 'mcp-inline-status is-error';
      }
      return;
    }

    const targetHost = selectedHost;
    const targetLabel = getSelectedHostLabel();
    const createSeq = loadSeq;

    createBtn.disabled = true;
    if (createStatus) {
      createStatus.textContent = 'Creating...';
      createStatus.className = 'mcp-inline-status';
    }
    try {
      const created = await api.createMCPToken(payload, targetHost);
      if (createSeq !== loadSeq) return;
      const rawToken = created && created.token ? String(created.token) : '';
      if (rawToken) {
        showSecretBanner(rawToken, payload.label);
      }
      if (labelInput) labelInput.value = '';
      renderWorkspaceCheckboxes();
      if (createStatus) {
        createStatus.textContent = 'Token created.';
        createStatus.className = 'mcp-inline-status is-success';
      }
      await loadTokens({ seq: createSeq, targetHost, targetLabel });
    } catch (err) {
      if (createSeq !== loadSeq) return;
      if (createStatus) {
        createStatus.textContent = formatMCPError(err, targetLabel);
        createStatus.className = 'mcp-inline-status is-error';
      }
    } finally {
      createBtn.disabled = false;
    }
  });

  revokeAllBtn?.addEventListener('click', async () => {
    const targetHost = selectedHost;
    const targetLabel = getSelectedHostLabel();
    const revokeSeq = loadSeq;
    if (!api.confirmFn(`Revoke all active OAuth grants on ${targetLabel}?`)) {
      return;
    }
    revokeAllBtn.disabled = true;
    try {
      await api.revokeAllOAuthTokens(targetHost);
      if (revokeSeq === loadSeq) {
        await loadGrants({ seq: revokeSeq, targetHost, targetLabel });
      }
    } catch (err) {
      if (revokeSeq !== loadSeq) return;
      revokeAllBtn.disabled = false;
      if (createStatus) {
        createStatus.textContent = formatMCPError(err, targetLabel);
        createStatus.className = 'mcp-inline-status is-error';
      }
    }
  });

  await Promise.all([loadWorkspacesIfNeeded(), loadHostOptions()]);
  await refreshAll();

  return {
    refreshAll,
    getSelectedHost: () => selectedHost,
    clearSecretBanner
  };
}

export {
  renderMCPSettingsSection,
  formatWorkspaceAllowlist,
  buildMCPTokenPayload,
  formatMCPScopeLabel,
  formatMCPTimestamp,
  formatMCPError,
  normalizeHostOptions,
  escapeHtml
};
