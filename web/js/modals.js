// Modal Dialogs (New Session, Hosts, Groups, Settings, Handover)
import { state, el, saveCollapsedGroups } from './state.js';
import {
  escapeHtml,
  formatBytes,
  formatHostLabel,
  isLocalHost,
  translatePathForHost,
  getFoldersForHost,
  getGroupPreferences,
  recordGroupSpawn,
  renderMarkdown,
  ensureExternalLinksTargetBlank,
  getSelfHostName,
  getSelfDisplayName
} from './utils.js';
import {
  fetchVersion,
  fetchHosts,
  fetchSessions,
  fetchTreeNodes,
  fetchWorkspaces,
  createWorkspace,
  createProject,
  createSubproject,
  updateWorkspace,
  deleteWorkspace,
  fetchSettings,
  updateSettings,
  handleReconnectHost,
  handleUpdateHost,
  lastReconnectAttempt
} from './api.js';
import { renderTree } from './tree.js';
import { openSessionInTab, setTabViewMode } from './tabs.js';
import { rotateSessionTabInPlace } from './chat-commands.js';
import { openDocViewerTab } from './details.js';
import { showUploadToast } from './terminal.js';
import { openFleetUpdateModal, notifyUpdateModalClosed } from './fleet-update.js';
import {
  THEMES,
  applyTheme,
  getActiveThemeId,
  resolveThemeId,
  CHAT_WIDTHS,
  applyChatWidth,
  getActiveChatWidthId,
  resolveChatWidthId
} from './theme.js';
import {
  getActiveWorkspace,
  resolveWorkspaceSpawnDefaultsUI,
  saveStoredWorkspaceId,
  notifyWorkspaceSelectorRender,
  resolveWorkspaceHierarchyTarget,
  resolveNewGroupModalTarget,
  buildSessionSpawnPayload,
} from './workspaces.js';
import { syncWorkBoardToActiveWorkspace } from './tasks.js';
import { renderNotes, refreshNotes } from './notes.js';
import { renderMCPSettingsSection } from './mcp-settings.js';


function showSettingsModal() {
  const s = state.settings || {
    auto_done_enabled: 'true',
    auto_done_hours: '24',
    auto_archive_enabled: 'true',
    auto_archive_days: '7',
    done_collapsed_by_default: 'true',
    later_collapsed_by_default: 'false',
    hide_session_tabs: 'false',
    web_theme: getActiveThemeId(),
    web_chat_width: getActiveChatWidthId()
  };

  const initialTheme = resolveThemeId(s.web_theme || getActiveThemeId());
  const initialChatWidth = resolveChatWidthId(s.web_chat_width || getActiveChatWidthId());
  let selectedTheme = initialTheme;
  let selectedChatWidth = initialChatWidth;
  let saved = false;

  const autoDoneEnabled = s.auto_done_enabled !== 'false';
  const autoDoneHours = s.auto_done_hours || '24';
  const autoArchiveEnabled = s.auto_archive_enabled !== 'false';
  const autoArchiveDays = s.auto_archive_days || '7';
  const doneCollapsed = s.done_collapsed_by_default !== 'false';
  const laterCollapsed = s.later_collapsed_by_default === 'true';
  const hideSessionTabs = s.hide_session_tabs === 'true';
  const handoverSuggestionEnabled = s.handover_suggestion_enabled !== 'false';
  const handoverThresholdPct = s.handover_threshold_pct || '60';
  const ntfyTopic = s.ntfy_topic || '';
  const ntfyServer = s.ntfy_server || 'https://ntfy.sh';

  const SETTINGS_TABS = [
    { id: 'general', icon: '🖥️', label: 'General' },
    { id: 'appearance', icon: '🎨', label: 'Appearance' },
    { id: 'lifecycle', icon: '🔄', label: 'Lifecycle' },
    { id: 'notifications', icon: '🔔', label: 'Notifications' },
    { id: 'accounts', icon: '👤', label: 'Accounts' },
    { id: 'integrations', icon: '🔌', label: 'Integrations' }
  ];

  const settingsNavHtml = SETTINGS_TABS.map((tab, index) => {
    const isActive = index === 0;
    return `
      <button
        type="button"
        class="settings-nav-item${isActive ? ' active' : ''}"
        id="settings-tab-${tab.id}"
        data-settings-tab="${tab.id}"
        role="tab"
        aria-selected="${isActive ? 'true' : 'false'}"
        aria-controls="settings-panel-${tab.id}"
        tabindex="${isActive ? '0' : '-1'}"
      >
        <span aria-hidden="true">${tab.icon}</span>
        <span>${tab.label}</span>
      </button>
    `;
  }).join('');

  const themeCardsHtml = THEMES.map(theme => {
    const isActive = theme.id === selectedTheme;
    return `
      <button
        type="button"
        class="theme-preset-card${isActive ? ' active' : ''}"
        data-theme-id="${escapeHtml(theme.id)}"
        aria-pressed="${isActive ? 'true' : 'false'}"
      >
        <div class="theme-preset-swatches" aria-hidden="true">
          <span class="theme-swatch theme-swatch-bg" style="background: ${escapeHtml(theme.swatches.bg)};"></span>
          <span class="theme-swatch theme-swatch-surface" style="background: ${escapeHtml(theme.swatches.surface)};"></span>
          <span class="theme-swatch theme-swatch-text" style="background: ${escapeHtml(theme.swatches.text)};"></span>
          <span class="theme-swatch theme-swatch-accent" style="background: ${escapeHtml(theme.swatches.accent)};"></span>
        </div>
        <div class="theme-preset-meta">
          <div class="theme-preset-name">${escapeHtml(theme.label)}</div>
          <div class="theme-preset-subtitle">${escapeHtml(theme.subtitle)}</div>
        </div>
      </button>
    `;
  }).join('');

  const WIDTH_BAR_PCT = { narrow: '34%', medium: '54%', wide: '76%', fill: '100%' };
  const widthCardsHtml = CHAT_WIDTHS.map(w => {
    const isActive = w.id === selectedChatWidth;
    const barPct = WIDTH_BAR_PCT[w.id] || '34%';
    return `
      <button
        type="button"
        class="chat-width-card${isActive ? ' active' : ''}"
        data-chat-width-id="${escapeHtml(w.id)}"
        aria-pressed="${isActive ? 'true' : 'false'}"
        title="${escapeHtml(w.description)}"
      >
        <div class="chat-width-preview" aria-hidden="true">
          <span class="chat-width-bar" style="width: ${barPct};"></span>
          <span class="chat-width-bar chat-width-bar-short" style="width: ${w.id === 'fill' ? '82%' : barPct};"></span>
        </div>
        <div class="chat-width-meta">
          <span class="chat-width-label">${escapeHtml(w.label)}</span>
          <span class="chat-width-scale">${escapeHtml(w.scale)}</span>
        </div>
      </button>
    `;
  }).join('');

  const bodyHtml = `
    <div class="settings-modal-content">
      <div class="settings-layout">
        <nav class="settings-nav" role="tablist" aria-label="Settings categories" aria-orientation="vertical">
          ${settingsNavHtml}
        </nav>
        <div class="settings-content">
          <div class="settings-panel active" id="settings-panel-general" data-settings-panel="general" role="tabpanel" aria-labelledby="settings-tab-general">
            <div class="settings-section">
              <div class="settings-section-title"><span>🖥️</span> Host Identity &amp; Display Name</div>
              <div class="settings-section-desc">Configure the canonical machine identifier and human-friendly display name for this machine across the Ackbar control plane.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingHostName">Host Identifier</label>
                <div class="settings-input-group" style="flex: 1; max-width: 250px;">
                  <input type="text" id="settingHostName" class="form-input" value="${escapeHtml(s.host_name || getSelfHostName())}" placeholder="e.g. macbook" />
                </div>
              </div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingDisplayName">Display Name (Optional Alias)</label>
                <div class="settings-input-group" style="flex: 1; max-width: 250px;">
                  <input type="text" id="settingDisplayName" class="form-input" value="${escapeHtml(s.display_name !== undefined ? s.display_name : (state.selfHost ? state.selfHost.displayName : ''))}" placeholder="e.g. MacBook Air" />
                </div>
              </div>
            </div>

            <div class="settings-section" id="settingsWorkspaceSection">
              <div class="settings-section-title"><span>🗂️</span> Active Workspace Defaults</div>
              <div class="settings-section-desc">Configure default agent and per-agent account profile for the selected workspace, or create a new workspace.</div>
              <div id="settingsWorkspaceBody" style="margin-top: 10px; display: flex; flex-direction: column; gap: 8px;">
                <div style="display: flex; gap: 8px; flex-wrap: wrap;">
                  <input type="text" id="settingWsName" class="form-input" placeholder="Workspace name" maxlength="64" style="flex: 1; min-width: 140px;" />
                  <select id="settingWsDefaultAgent" class="form-input" style="flex: 1; min-width: 140px;">
                    <option value="">No default agent</option>
                    <option value="claude-code">Claude Code</option>
                    <option value="antigravity">Antigravity</option>
                    <option value="codex">OpenAI Codex</option>
                    <option value="grok">xAI Grok</option>
                    <option value="opencode">OpenCode</option>
                  </select>
                  <select id="settingWsDefaultAccount" class="form-input" style="flex: 1; min-width: 150px;">
                    <option value="">Host default profile</option>
                  </select>
                </div>
                <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap;">
                  <button class="btn btn-secondary btn-sm" id="btnSaveWorkspaceDefaults" type="button">Save Workspace Defaults</button>
                  <button class="btn btn-secondary btn-sm" id="btnDeleteWorkspace" type="button" style="color: #ff5555;">Delete Workspace</button>
                  <input type="text" id="settingNewWsName" class="form-input" placeholder="New workspace name..." maxlength="64" style="width: 180px;" />
                  <button class="btn btn-secondary btn-sm" id="btnCreateWorkspace" type="button">＋ New Workspace</button>
                  <span id="wsSettingsStatus" style="font-size: 11px; color: var(--text-muted);"></span>
                </div>
              </div>
            </div>
          </div>

          <div class="settings-panel" id="settings-panel-appearance" data-settings-panel="appearance" role="tabpanel" aria-labelledby="settings-tab-appearance" hidden>
            <div class="settings-section">
              <div class="settings-section-title"><span>🎨</span> Reading Theme</div>
              <div class="settings-section-desc">Choose a color palette and reading typography optimized for long sessions. Click a preset to preview live; save to persist across reloads.</div>
              <div class="theme-preset-grid" id="themePresetGrid" role="group" aria-label="Appearance & Reading Theme">
                ${themeCardsHtml}
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>↔️</span> Conversation Width</div>
              <div class="settings-section-desc">Adjust the maximum reading and composer column width inside headless chat sessions. Click a preset to preview live; save to persist across reloads.</div>
              <div class="chat-width-grid" id="chatWidthGrid" role="group" aria-label="Conversation width">
                ${widthCardsHtml}
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>🗂️</span> Workspace Tab Bar</div>
              <div class="settings-section-desc">Hide the top session tab bar to reclaim vertical space. When enabled, selecting a session in the sidebar tree opens it in the same single window, replacing the previously open view.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingHideSessionTabs">Hide Session Tabs (Single-View Mode)</label>
                <input type="checkbox" id="settingHideSessionTabs" ${hideSessionTabs ? 'checked' : ''} />
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>📂</span> Done Section Presentation</div>
              <div class="settings-section-desc">Configure the initial display state of the Done section in the session sidebar tree.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingDoneCollapsed">Start Done Sections Collapsed</label>
                <input type="checkbox" id="settingDoneCollapsed" ${doneCollapsed ? 'checked' : ''} />
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>⏳</span> Later Section Presentation</div>
              <div class="settings-section-desc">Configure the initial display state of the Later section in the session sidebar tree.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingLaterCollapsed">Start Later Sections Collapsed</label>
                <input type="checkbox" id="settingLaterCollapsed" ${laterCollapsed ? 'checked' : ''} />
              </div>
            </div>
          </div>

          <div class="settings-panel" id="settings-panel-lifecycle" data-settings-panel="lifecycle" role="tabpanel" aria-labelledby="settings-tab-lifecycle" hidden>
            <div class="settings-section">
              <div class="settings-section-title"><span>🔄</span> Context Handover &amp; Rotation</div>
              <div class="settings-section-desc">Configure automated context rotation suggestions when agent token usage reaches high thresholds.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingHandoverSuggestionEnabled">Enable Handover Suggestions</label>
                <input type="checkbox" id="settingHandoverSuggestionEnabled" ${handoverSuggestionEnabled ? 'checked' : ''} />
              </div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingHandoverThresholdPct">Suggestion Threshold</label>
                <div class="settings-input-group">
                  <input type="number" id="settingHandoverThresholdPct" class="settings-number-input" min="10" max="95" value="${escapeHtml(handoverThresholdPct)}" />
                  <span style="font-size: 12px; color: var(--text-muted);">% context</span>
                </div>
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>✓</span> Auto-Move to Done</div>
              <div class="settings-section-desc">Automatically move inactive sessions from the Active list into the per-group Done section. Submitting a prompt or active agent behavior automatically revives them back to Active.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingAutoDoneEnabled">Enable Auto-Move to Done</label>
                <input type="checkbox" id="settingAutoDoneEnabled" ${autoDoneEnabled ? 'checked' : ''} />
              </div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingAutoDoneHours">Inactivity Threshold</label>
                <div class="settings-input-group">
                  <input type="number" id="settingAutoDoneHours" class="settings-number-input" min="1" max="720" value="${escapeHtml(autoDoneHours)}" />
                  <span style="font-size: 12px; color: var(--text-muted);">hours</span>
                </div>
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>📦</span> Auto-Archive from Done</div>
              <div class="settings-section-desc">Automatically hide sessions that have remained in Done for an extended period. Archived sessions can still be viewed by toggling "Show Archived".</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingAutoArchiveEnabled">Enable Auto-Archive</label>
                <input type="checkbox" id="settingAutoArchiveEnabled" ${autoArchiveEnabled ? 'checked' : ''} />
              </div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingAutoArchiveDays">Archive Inactivity Threshold</label>
                <div class="settings-input-group">
                  <input type="number" id="settingAutoArchiveDays" class="settings-number-input" min="1" max="365" value="${escapeHtml(autoArchiveDays)}" />
                  <span style="font-size: 12px; color: var(--text-muted);">days</span>
                </div>
              </div>
            </div>
          </div>

          <div class="settings-panel" id="settings-panel-notifications" data-settings-panel="notifications" role="tabpanel" aria-labelledby="settings-tab-notifications" hidden>
            <div class="settings-section">
              <div class="settings-section-title"><span>🔔</span> Push Notifications (ntfy.sh)</div>
              <div class="settings-section-desc">Receive instant mobile push notifications with direct <code>ackbar://</code> session deep-links when tasks reach PR review or sessions block on permissions/questions.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingNtfyTopic">ntfy Topic</label>
                <div class="settings-input-group" style="flex: 1; max-width: 280px;">
                  <input type="text" id="settingNtfyTopic" class="form-input" value="${escapeHtml(ntfyTopic)}" placeholder="e.g. ackbar-marcin-9f8a7b6" autocomplete="off" />
                </div>
              </div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingNtfyServer">ntfy Server URL</label>
                <div class="settings-input-group" style="flex: 1; max-width: 280px;">
                  <input type="text" id="settingNtfyServer" class="form-input" value="${escapeHtml(ntfyServer)}" placeholder="https://ntfy.sh" />
                </div>
              </div>
              <div class="settings-row" style="margin-top: 6px;">
                <label class="settings-row-label" for="settingNtfyPropagateAll" style="cursor: pointer;">Propagate topic to all connected fleet hosts</label>
                <input type="checkbox" id="settingNtfyPropagateAll" checked />
              </div>
              <div style="display: flex; align-items: center; gap: 10px; margin-top: 8px;">
                <button type="button" class="btn btn-secondary btn-sm" id="btnTestNtfyNotification">🔔 Send Test Notification</button>
                <span id="ntfyTestStatus" style="font-size: 11px; color: var(--text-muted);"></span>
              </div>
            </div>
          </div>

          <div class="settings-panel" id="settings-panel-accounts" data-settings-panel="accounts" role="tabpanel" aria-labelledby="settings-tab-accounts" hidden>
            <div class="settings-section">
              <div class="settings-section-title"><span>👤</span> Agent Accounts &amp; Profiles</div>
              <div class="settings-section-desc">Manage multi-account profiles for Claude Code and Antigravity across local and fleet machines.</div>
              <div id="settingsAccountsList" style="margin-top: 10px; font-size: 13px;">
                <em style="color: var(--text-muted);">Loading accounts...</em>
              </div>

              <div style="margin-top: 14px; padding-top: 10px; border-top: 1px dashed var(--border-color);">
                <div style="font-size: 12px; font-weight: 600; margin-bottom: 8px; color: var(--text-dim);">Add New Account Profile</div>
                <div style="display: flex; gap: 8px; margin-bottom: 8px; flex-wrap: wrap;">
                  <select id="newAccAgent" class="form-input" style="flex: 1; min-width: 120px;">
                    <option value="claude-code">Claude Code</option>
                    <option value="antigravity">Antigravity</option>
                    <option value="codex">OpenAI Codex</option>
                    <option value="grok">xAI Grok</option>
                    <option value="opencode">OpenCode</option>
                  </select>
                  <input type="text" id="newAccName" class="form-input" placeholder="profile-name (e.g. work)" style="flex: 1; min-width: 140px;" />
                  <input type="text" id="newAccDisplayName" class="form-input" placeholder="Display Name (optional)" style="flex: 1; min-width: 160px;" />
                </div>
                <div style="display: flex; gap: 8px; margin-bottom: 8px;">
                  <input type="password" id="newAccApiKey" class="form-input" placeholder="Optional API Key (e.g. ANTHROPIC_API_KEY)" style="flex: 1;" />
                </div>
                <div style="display: flex; gap: 16px; align-items: center; margin-bottom: 10px; font-size: 12px; color: var(--text-dim);">
                  <label style="display: flex; align-items: center; gap: 6px; cursor: pointer;">
                    <input type="checkbox" id="newAccDefault" /> Set as Default
                  </label>
                  <label style="display: flex; align-items: center; gap: 6px; cursor: pointer;">
                    <input type="checkbox" id="newAccAllHosts" /> Propagate to all connected fleet hosts
                  </label>
                </div>
                <div style="display: flex; align-items: center; gap: 10px;">
                  <button class="btn btn-secondary btn-sm" id="btnAddNewAccount">＋ Create Profile</button>
                  <span id="accountAddStatus" style="font-size: 11px; color: var(--text-muted);"></span>
                </div>
              </div>
            </div>
          </div>

          <div class="settings-panel" id="settings-panel-integrations" data-settings-panel="integrations" role="tabpanel" aria-labelledby="settings-tab-integrations" hidden>
            <div class="settings-section">
              <div class="settings-section-title"><span>⚡</span> TypeSafe AI (Jev) Integration</div>
              <div class="settings-section-desc">Configure your TypeSafe API Key for ultra-fast (70–200ms) System-1 dispatch routing and decision making. If omitted, Ackbar automatically uses local project heuristics.</div>
              <div class="settings-row">
                <label class="settings-row-label" for="settingTypesafeApiKey">TypeSafe API Key</label>
                <div class="settings-input-group" style="flex: 1; max-width: 320px;">
                  <input type="password" id="settingTypesafeApiKey" class="form-input" value="${escapeHtml(s.typesafe_api_key || '')}" placeholder="Enter API key..." autocomplete="off" />
                </div>
              </div>
            </div>

            <div class="settings-section">
              <div class="settings-section-title"><span>🤖</span> Agent Tools &amp; Skills Setup</div>
              <div class="settings-section-desc">Provision the Ackbar Tasks MCP server and workflow skills across your coding agents (Claude Code, Antigravity, OpenAI Codex, etc.).</div>
              <div style="margin-top: 10px;">
                <button class="btn btn-secondary btn-sm" id="btnOpenAgentSetupFromSettings">⚙️ Agent Tool &amp; Skill Setup</button>
              </div>
            </div>

            <div class="settings-section" id="settingsMCPContainer"></div>
          </div>
        </div>
      </div>
    </div>
  `;

  const footerHtml = `
    <button class="btn btn-secondary" id="btnCancelSettings">Cancel</button>
    <button class="btn btn-primary" id="btnSaveSettings">Save Settings</button>
  `;

  let mcpSettingsController = null;

  showModal('⚙️ Settings', bodyHtml, footerHtml, {
    wide: true,
    onClose: () => {
      mcpSettingsController?.clearSecretBanner?.();
      const banner = document.getElementById('mcpTokenSecretBanner');
      if (banner) {
        banner.innerHTML = '';
        banner.hidden = true;
        banner.setAttribute?.('hidden', '');
      }
      if (!saved) {
        applyTheme(initialTheme, { persist: false });
        applyChatWidth(initialChatWidth, { persist: false });
      }
    }
  });

  document.getElementById('btnCancelSettings')?.addEventListener('click', hideModal);

  const settingsContent = document.querySelector('.settings-content');
  const navItems = Array.from(document.querySelectorAll('.settings-nav .settings-nav-item'));
  const panels = Array.from(document.querySelectorAll('.settings-content .settings-panel'));

  function activateSettingsTab(tabId, { focusTab = false } = {}) {
    navItems.forEach(btn => {
      const active = btn.getAttribute('data-settings-tab') === tabId;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
      btn.setAttribute('tabindex', active ? '0' : '-1');
      if (active && focusTab && typeof btn.focus === 'function') {
        btn.focus();
      }
    });
    panels.forEach(panel => {
      const active = panel.getAttribute('data-settings-panel') === tabId;
      panel.classList.toggle('active', active);
      if (active) {
        panel.hidden = false;
        panel.removeAttribute?.('hidden');
      } else {
        panel.hidden = true;
        panel.setAttribute?.('hidden', '');
      }
    });
    if (settingsContent) {
      settingsContent.scrollTop = 0;
    }
  }

  navItems.forEach((btn, idx) => {
    btn.addEventListener('click', () => {
      activateSettingsTab(btn.getAttribute('data-settings-tab'));
    });
    btn.addEventListener('keydown', (e) => {
      let nextIdx = -1;
      if (e.key === 'ArrowDown' || e.key === 'ArrowRight') {
        nextIdx = (idx + 1) % navItems.length;
      } else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') {
        nextIdx = (idx - 1 + navItems.length) % navItems.length;
      } else if (e.key === 'Home') {
        nextIdx = 0;
      } else if (e.key === 'End') {
        nextIdx = navItems.length - 1;
      }
      if (nextIdx >= 0 && navItems[nextIdx]) {
        e.preventDefault?.();
        activateSettingsTab(navItems[nextIdx].getAttribute('data-settings-tab'), { focusTab: true });
      }
    });
  });

  function bindPresetGrid(selector, attrName, resolveFn, onSelect) {
    const cards = Array.from(document.querySelectorAll(selector));
    cards.forEach(card => {
      card.addEventListener('click', () => {
        const nextId = resolveFn(card.getAttribute(attrName));
        cards.forEach(btn => {
          const active = btn.getAttribute(attrName) === nextId;
          btn.classList.toggle('active', active);
          btn.setAttribute('aria-pressed', active ? 'true' : 'false');
        });
        onSelect(nextId);
      });
    });
  }

  bindPresetGrid('#themePresetGrid .theme-preset-card', 'data-theme-id', resolveThemeId, (id) => {
    selectedTheme = id;
    applyTheme(selectedTheme, { persist: false });
  });

  bindPresetGrid('#chatWidthGrid .chat-width-card', 'data-chat-width-id', resolveChatWidthId, (id) => {
    selectedChatWidth = id;
    applyChatWidth(selectedChatWidth, { persist: false });
  });

  document.getElementById('btnOpenAgentSetupFromSettings')?.addEventListener('click', () => {
    hideModal();
    import('./tasks.js').then(m => {
      m.showAgentSetupModal();
    });
  });

  const mcpContainer = document.getElementById('settingsMCPContainer');
  if (mcpContainer) {
    renderMCPSettingsSection(mcpContainer)
      .then(ctrl => {
        mcpSettingsController = ctrl;
      })
      .catch(err => {
        console.warn('Failed to render MCP settings section:', err);
      });
  }

  // Render Accounts List
  async function renderSettingsAccountsList() {
    const container = document.getElementById('settingsAccountsList');
    if (!container) return;
    try {
      const res = await fetch('/v1/accounts');
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const accounts = await res.json() || [];
      if (accounts.length === 0) {
        container.innerHTML = '<div style="color: var(--text-muted);">No accounts configured.</div>';
        return;
      }
      let html = '<div style="display: flex; flex-direction: column; gap: 6px;">';
      accounts.forEach(a => {
        const isDef = a.is_default;
        const logStatus = a.is_logged_in ? '<span style="color: var(--accent-green); font-size: 11px;">🟢 Logged In</span>' : '<span style="color: var(--text-muted); font-size: 11px;">⚪ Not Logged In</span>';
        const defBadge = isDef ? '<span style="background: rgba(34,197,94,0.15); color: var(--accent-green); font-size: 10px; padding: 1px 5px; border-radius: 3px; margin-left: 4px;">DEFAULT</span>' : '';
        html += `
          <div style="display: flex; align-items: center; justify-content: space-between; padding: 6px 10px; background: var(--bg-app); border: 1px solid var(--border-color); border-radius: 4px;">
            <div>
              <span style="font-weight: 600; color: var(--text-bright);">${a.display_name || a.name}</span>
              <span style="color: var(--text-muted); font-size: 11px; margin-left: 6px;">(${a.agent}:${a.name})</span>
              ${defBadge}
              <div style="margin-top: 2px;">${logStatus}</div>
            </div>
            <div style="display: flex; gap: 6px;">
              ${!isDef ? `<button class="btn btn-secondary btn-sm btn-set-default" data-id="${a.id}" style="padding: 2px 7px; font-size: 11px;">Make Default</button>` : ''}
              ${a.name !== 'default' ? `<button class="btn btn-secondary btn-sm btn-del-acc" data-id="${a.id}" style="padding: 2px 7px; font-size: 11px; color: #ff5555;">Delete</button>` : ''}
            </div>
          </div>
        `;
      });
      html += '</div>';
      container.innerHTML = html;

      container.querySelectorAll('.btn-set-default').forEach(btn => {
        btn.addEventListener('click', async () => {
          const id = btn.getAttribute('data-id');
          await fetch(`/v1/accounts/${encodeURIComponent(id)}/default`, { method: 'POST' });
          renderSettingsAccountsList();
        });
      });

      container.querySelectorAll('.btn-del-acc').forEach(btn => {
        btn.addEventListener('click', async () => {
          const id = btn.getAttribute('data-id');
          if (confirm(`Delete account profile '${id}'?`)) {
            await fetch(`/v1/accounts/${encodeURIComponent(id)}`, { method: 'DELETE' });
            renderSettingsAccountsList();
          }
        });
      });
    } catch (err) {
      container.innerHTML = `<div style="color: #ff5555;">Error loading accounts: ${err.message}</div>`;
    }
  }
  renderSettingsAccountsList();

  (async function initWorkspaceDefaultsSettings() {
    const wsNameEl = document.getElementById('settingWsName');
    const wsAgentEl = document.getElementById('settingWsDefaultAgent');
    const wsAccEl = document.getElementById('settingWsDefaultAccount');
    const wsStatusEl = document.getElementById('wsSettingsStatus');
    const btnSaveWs = document.getElementById('btnSaveWorkspaceDefaults');
    const btnDeleteWs = document.getElementById('btnDeleteWorkspace');
    const newWsInput = document.getElementById('settingNewWsName');
    const btnCreateWs = document.getElementById('btnCreateWorkspace');
    if (!wsNameEl || !wsAgentEl || !wsAccEl) return;

    let allAccounts = [];
    try {
      const res = await fetch('/v1/accounts');
      if (res.ok) allAccounts = (await res.json()) || [];
    } catch (_) {}

    const activeWs = getActiveWorkspace(state);
    const populateWsAccountOptions = (agentKey, selectedAcc) => {
      wsAccEl.innerHTML = '<option value="">Host default profile</option>';
      if (!agentKey) return;
      allAccounts
        .filter(a => a && a.agent === agentKey)
        .forEach(a => {
          const opt = document.createElement('option');
          opt.value = a.id;
          opt.textContent = a.display_name || a.name;
          if (selectedAcc && (a.id === selectedAcc || a.name === selectedAcc)) {
            opt.selected = true;
          }
          wsAccEl.appendChild(opt);
        });
    };

    const syncWorkspaceForm = (ws) => {
      if (ws) {
        wsNameEl.disabled = false;
        wsAgentEl.disabled = false;
        wsAccEl.disabled = false;
        if (btnSaveWs) btnSaveWs.disabled = false;
        if (btnDeleteWs) btnDeleteWs.disabled = false;
        wsNameEl.value = ws.name || '';
        wsAgentEl.value = ws.default_agent || '';
        const mappedAcc = (ws.agent_accounts && ws.default_agent)
          ? ws.agent_accounts[ws.default_agent] || ''
          : '';
        populateWsAccountOptions(wsAgentEl.value, mappedAcc);
      } else {
        wsNameEl.disabled = true;
        wsAgentEl.disabled = true;
        wsAccEl.disabled = true;
        if (btnSaveWs) btnSaveWs.disabled = true;
        if (btnDeleteWs) btnDeleteWs.disabled = true;
      }
    };
    syncWorkspaceForm(activeWs);

    wsAgentEl.addEventListener('change', () => {
      const curWs = getActiveWorkspace(state);
      const mapped = (curWs && curWs.agent_accounts && wsAgentEl.value)
        ? curWs.agent_accounts[wsAgentEl.value] || ''
        : '';
      populateWsAccountOptions(wsAgentEl.value, mapped);
    });

    if (btnSaveWs) {
      btnSaveWs.addEventListener('click', async () => {
        const curWs = getActiveWorkspace(state);
        if (!curWs) return;
        btnSaveWs.disabled = true;
        if (wsStatusEl) wsStatusEl.textContent = 'Saving...';
        try {
          const nextAccounts = { ...(curWs.agent_accounts || {}) };
          if (wsAgentEl.value) {
            if (wsAccEl.value) nextAccounts[wsAgentEl.value] = wsAccEl.value;
            else delete nextAccounts[wsAgentEl.value];
          }
          await updateWorkspace(curWs.id, {
            name: wsNameEl.value.trim() || curWs.name,
            default_agent: wsAgentEl.value,
            agent_accounts: nextAccounts,
          });
          await fetchWorkspaces();
          notifyWorkspaceSelectorRender();
          renderTree();
          syncWorkBoardToActiveWorkspace();
          renderNotes();
          if (wsStatusEl) wsStatusEl.textContent = 'Saved';
        } catch (err) {
          if (wsStatusEl) wsStatusEl.textContent = `Error: ${err.message}`;
        } finally {
          btnSaveWs.disabled = false;
        }
      });
    }

    if (btnDeleteWs) {
      btnDeleteWs.addEventListener('click', async () => {
        const curWs = getActiveWorkspace(state);
        if (!curWs) return;
        if (!confirm(`Delete workspace "${curWs.name}" and its project folders? Sessions will remain unassigned.`)) return;
        btnDeleteWs.disabled = true;
        if (wsStatusEl) wsStatusEl.textContent = 'Deleting...';
        try {
          await deleteWorkspace(curWs.id);
          await fetchWorkspaces();
          syncWorkspaceForm(getActiveWorkspace(state));
          notifyWorkspaceSelectorRender();
          renderTree();
          syncWorkBoardToActiveWorkspace();
          await refreshNotes();
          if (wsStatusEl) wsStatusEl.textContent = `Deleted "${curWs.name}"`;
        } catch (err) {
          if (wsStatusEl) wsStatusEl.textContent = `Error: ${err.message}`;
        } finally {
          btnDeleteWs.disabled = !getActiveWorkspace(state);
        }
      });
    }

    if (btnCreateWs && newWsInput) {
      btnCreateWs.addEventListener('click', async () => {
        const name = newWsInput.value.trim();
        if (!name) return;
        btnCreateWs.disabled = true;
        if (wsStatusEl) wsStatusEl.textContent = 'Creating...';
        try {
          const created = await createWorkspace({ name });
          state.activeWorkspaceId = created.id;
          saveStoredWorkspaceId(created.id);
          await fetchWorkspaces();
          syncWorkspaceForm(getActiveWorkspace(state));
          notifyWorkspaceSelectorRender();
          renderTree();
          syncWorkBoardToActiveWorkspace();
          renderNotes();
          newWsInput.value = '';
          if (wsStatusEl) wsStatusEl.textContent = `Created "${created.name}"`;
        } catch (err) {
          if (wsStatusEl) wsStatusEl.textContent = `Error: ${err.message}`;
        } finally {
          btnCreateWs.disabled = false;
        }
      });
    }
  })();

  const btnAddAcc = document.getElementById('btnAddNewAccount');
  if (btnAddAcc) {
    btnAddAcc.addEventListener('click', async () => {
      const agent = document.getElementById('newAccAgent')?.value;
      const name = document.getElementById('newAccName')?.value?.trim();
      const displayName = document.getElementById('newAccDisplayName')?.value?.trim();
      const apiKey = document.getElementById('newAccApiKey')?.value?.trim();
      const isDefault = document.getElementById('newAccDefault')?.checked || false;
      const propagateAll = document.getElementById('newAccAllHosts')?.checked || false;
      const statusEl = document.getElementById('accountAddStatus');

      if (!name) {
        alert('Please enter a profile name (e.g. work).');
        return;
      }

      const env = {};
      if (apiKey) {
        if (agent === 'claude-code') env['ANTHROPIC_API_KEY'] = apiKey;
        else if (agent === 'antigravity') env['GEMINI_API_KEY'] = apiKey;
        else if (agent === 'grok') env['XAI_API_KEY'] = apiKey;
      }

      btnAddAcc.disabled = true;
      if (statusEl) statusEl.textContent = 'Creating...';

      try {
        const res = await fetch('/v1/accounts', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            agent,
            name,
            display_name: displayName,
            env,
            is_default: isDefault,
            propagate_all: propagateAll
          })
        });
        if (!res.ok) {
          const errBody = await res.text();
          throw new Error(errBody || `HTTP ${res.status}`);
        }
        if (statusEl) {
          statusEl.style.color = 'var(--accent-green)';
          statusEl.textContent = '✅ Created!';
        }
        document.getElementById('newAccName').value = '';
        document.getElementById('newAccDisplayName').value = '';
        document.getElementById('newAccApiKey').value = '';
        renderSettingsAccountsList();
      } catch (e) {
        if (statusEl) {
          statusEl.style.color = '#ff5555';
          statusEl.textContent = `❌ ${e.message}`;
        }
      } finally {
        btnAddAcc.disabled = false;
      }
    });
  }

  const btnTestNtfy = document.getElementById('btnTestNtfyNotification');
  if (btnTestNtfy) {
    btnTestNtfy.addEventListener('click', async () => {
      const topic = document.getElementById('settingNtfyTopic')?.value?.trim();
      const server = document.getElementById('settingNtfyServer')?.value?.trim() || 'https://ntfy.sh';
      const statusEl = document.getElementById('ntfyTestStatus');

      if (!topic) {
        if (statusEl) {
          statusEl.style.color = '#ff5555';
          statusEl.textContent = '❌ Please enter an ntfy topic first';
        }
        return;
      }

      btnTestNtfy.disabled = true;
      if (statusEl) {
        statusEl.style.color = 'var(--text-muted)';
        statusEl.textContent = 'Sending test notification...';
      }

      try {
        const res = await fetch('/v1/notifications/test', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            ntfy_topic: topic,
            ntfy_server: server
          })
        });
        if (!res.ok) {
          const errText = await res.text();
          throw new Error(errText || `HTTP ${res.status}`);
        }
        if (statusEl) {
          statusEl.style.color = 'var(--accent-green)';
          statusEl.textContent = '✅ Test notification sent!';
        }
      } catch (err) {
        if (statusEl) {
          statusEl.style.color = '#ff5555';
          statusEl.textContent = `❌ ${err.message}`;
        }
      } finally {
        btnTestNtfy.disabled = false;
      }
    });
  }

  const btnSave = document.getElementById('btnSaveSettings');
  if (btnSave) {
    btnSave.addEventListener('click', async () => {
      btnSave.disabled = true;
      btnSave.textContent = 'Saving...';
      const newSettings = {
        web_theme: selectedTheme,
        web_chat_width: selectedChatWidth,
        host_name: document.getElementById('settingHostName')?.value?.trim() || getSelfHostName(),
        display_name: document.getElementById('settingDisplayName')?.value?.trim() || '',
        auto_done_enabled: document.getElementById('settingAutoDoneEnabled')?.checked ? 'true' : 'false',
        auto_done_hours: document.getElementById('settingAutoDoneHours')?.value?.trim() || '24',
        auto_archive_enabled: document.getElementById('settingAutoArchiveEnabled')?.checked ? 'true' : 'false',
        auto_archive_days: document.getElementById('settingAutoArchiveDays')?.value?.trim() || '7',
        done_collapsed_by_default: document.getElementById('settingDoneCollapsed')?.checked ? 'true' : 'false',
        later_collapsed_by_default: document.getElementById('settingLaterCollapsed')?.checked ? 'true' : 'false',
        hide_session_tabs: document.getElementById('settingHideSessionTabs')?.checked ? 'true' : 'false',
        typesafe_api_key: document.getElementById('settingTypesafeApiKey')?.value?.trim() || '',
        handover_suggestion_enabled: document.getElementById('settingHandoverSuggestionEnabled')?.checked ? 'true' : 'false',
        handover_threshold_pct: document.getElementById('settingHandoverThresholdPct')?.value?.trim() || '60',
        ntfy_topic: document.getElementById('settingNtfyTopic')?.value?.trim() || '',
        ntfy_server: document.getElementById('settingNtfyServer')?.value?.trim() || 'https://ntfy.sh',
        propagate_ntfy: (document.getElementById('settingNtfyPropagateAll')?.checked && document.getElementById('settingNtfyTopic')?.value?.trim()) ? 'true' : 'false'
      };

      const ok = await updateSettings(newSettings);
      if (ok) {
        saved = true;
        await fetchSessions();
        hideModal();
      } else {
        btnSave.disabled = false;
        btnSave.textContent = 'Save Failed - Retry';
      }
    });
  }
}

// Deduplication Algorithm (matches TUI mergeSessions)

async function showProjectDocsModal(cwd, title, host = 'local', session = null) {
  const isRemote = !isLocalHost(host);
  const targetHost = state.hosts.find(h => h.name === host);
  const baseUrl = (isRemote && targetHost && targetHost.url) ? targetHost.url.replace(/\/$/, '') : '';

  const agent = session?.agent || '';
  const nativeId = session?.native_id || '';
  const sessionId = session?.id || '';

  try {
    const qParams = new URLSearchParams({
      cwd: cwd || '',
      agent: agent,
      native_id: nativeId,
      session_id: sessionId
    });
    const res = await fetch(`${baseUrl}/v1/documents?${qParams.toString()}`);
    const docs = await res.json() || [];

    if (docs.length === 0) {
      alert(`No markdown documents (task.md, AGENTS.md, README.md, docs/, etc.) found for ${title || cwd}.`);
      return;
    }

    const renderDocCards = (items) => {
      if (items.length === 0) {
        return `<div style="text-align: center; padding: 24px 0; color: var(--text-dim); font-size: 13px;">No documents match your search.</div>`;
      }
      return items.map((d, index) => {
        const categoryClass = d.category || 'other';
        const categoryBadge = d.category_label ? `<span class="doc-badge-tag ${categoryClass}">${d.category_label}</span>` : '';
        const hostBadge = isRemote ? `<span class="badge-host">@${formatHostLabel(host)}</span>` : '';
        
        return `
          <div class="doc-card-item ${index === 0 ? 'selected' : ''}" data-path="${encodeURIComponent(d.path)}" data-title="${encodeURIComponent(d.title)}" data-host="${encodeURIComponent(host)}">
            <div class="doc-card-info">
              <span style="font-size: 18px; flex-shrink: 0;">📄</span>
              <div class="doc-card-details">
                <div class="doc-card-title-row">
                  <span class="doc-card-title">${escapeHtml(d.title)}</span>
                  ${categoryBadge}
                  ${hostBadge}
                </div>
                <div class="doc-card-path" title="${escapeHtml(d.path)}">${escapeHtml(d.rel_path || d.path)}</div>
              </div>
            </div>
            <div class="doc-card-meta">
              ${d.size ? `<span style="font-size: 10px; color: var(--text-dim); font-family: var(--font-mono);">${formatBytes(d.size)}</span>` : ''}
            </div>
          </div>
        `;
      }).join('');
    };

    const bodyHtml = `
      <div class="doc-search-box">
        <input type="text" id="docSearchInput" class="doc-search-input" placeholder="🔍 Search documents by name, category, or path..." autocomplete="off">
      </div>
      <div class="doc-list-scrollable" id="docListContainer">
        ${renderDocCards(docs)}
      </div>
    `;

    const footerHtml = `
      <span style="font-size: 11px; color: var(--text-dim); margin-right: auto;" id="docCountLabel">${docs.length} document${docs.length === 1 ? '' : 's'} found</span>
      <button class="btn btn-secondary" onclick="document.getElementById('modalOverlay').style.display='none'">Close</button>
    `;

    showModal(`Project Documents — ${title || cwd}`, bodyHtml, footerHtml);

    const searchInput = document.getElementById('docSearchInput');
    const listContainer = document.getElementById('docListContainer');
    const countLabel = document.getElementById('docCountLabel');

    let currentFiltered = [...docs];

    function attachItemClicks() {
      if (!listContainer) return;
      listContainer.querySelectorAll('.doc-card-item').forEach(card => {
        card.addEventListener('click', () => {
          const p = decodeURIComponent(card.dataset.path);
          const t = decodeURIComponent(card.dataset.title);
          const h = decodeURIComponent(card.dataset.host || getSelfHostName());
          hideModal();
          openDocViewerTab(p, t, h, session);
        });
      });
    }

    attachItemClicks();

    if (searchInput) {
      setTimeout(() => searchInput.focus(), 60);
      searchInput.addEventListener('input', (e) => {
        const query = e.target.value.toLowerCase().trim();
        if (!query) {
          currentFiltered = [...docs];
        } else {
          currentFiltered = docs.filter(d => {
            const t = (d.title || '').toLowerCase();
            const p = (d.path || '').toLowerCase();
            const r = (d.rel_path || '').toLowerCase();
            const c = (d.category_label || '').toLowerCase();
            return t.includes(query) || p.includes(query) || r.includes(query) || c.includes(query);
          });
        }
        if (listContainer) {
          listContainer.innerHTML = renderDocCards(currentFiltered);
          attachItemClicks();
        }
        if (countLabel) {
          countLabel.textContent = `${currentFiltered.length} of ${docs.length} documents`;
        }
      });

      searchInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          if (currentFiltered.length > 0) {
            hideModal();
            openDocViewerTab(currentFiltered[0].path, currentFiltered[0].title, host, session);
          }
        }
      });
    }
  } catch (err) {
    alert('Error fetching documents: ' + err.message);
  }
}


async function showNewSessionModal(prefillGroup = '') {
  const modal = document.getElementById('modalNewSession');
  if (!modal) return;

  if (!Array.isArray(state.workspaces) || state.workspaces.length === 0) {
    await fetchWorkspaces();
  }

  const wsSelect = document.getElementById('newSessionWorkspace');
  const projSelect = document.getElementById('newSessionProject');
  const subSelect = document.getElementById('newSessionSubproject');
  const advDetails = document.getElementById('newSessionAdvancedDetails');
  const hostSelect = document.getElementById('newSessionHost');
  const agentSelect = document.getElementById('newSessionAgent');
  const folderInput = document.getElementById('newSessionFolder');
  const folderList = document.getElementById('folderSuggestions');

  const submitBtn = document.getElementById('btnSubmitNewSession');

  const activeTab = state.openTabs.get(state.activeTabId);
  let targetInput = typeof prefillGroup === 'string' ? prefillGroup : '';
  if (!targetInput && activeTab && activeTab.session) {
    const sess = activeTab.session;
    if (sess.workspace_id || sess.project_id || sess.subproject_id || sess.node_path) {
      targetInput = {
        workspaceId: sess.workspace_id || '',
        projectId: sess.project_id || '',
        subprojectId: sess.subproject_id || '',
        nodePath: sess.node_path || '',
      };
    }
  } else if (!targetInput && state.lastActiveGroup) {
    targetInput = state.lastActiveGroup;
  }

  const initialHierarchy = resolveWorkspaceHierarchyTarget(state.workspaces, state.activeWorkspaceId, targetInput);
  const initialGroupPath = initialHierarchy.nodePath || (typeof targetInput === 'string' ? targetInput : '');

  function getSelectedWorkspace() {
    const wsId = wsSelect ? wsSelect.value : '';
    return (state.workspaces || []).find(w => w && w.id === wsId) || null;
  }

  function getSelectedHierarchy() {
    return resolveWorkspaceHierarchyTarget(state.workspaces, state.activeWorkspaceId, {
      workspaceId: wsSelect ? wsSelect.value : '',
      projectId: projSelect ? projSelect.value : '',
      subprojectId: subSelect ? subSelect.value : '',
    });
  }

  function populateSubprojectSelect(ws, projId, selectedSubId = '') {
    if (!subSelect) return;
    const proj = ws ? (ws.projects || []).find(p => p && p.id === projId) : null;
    const subs = proj && Array.isArray(proj.subprojects) ? proj.subprojects : [];
    subSelect.innerHTML = '';
    const noneOpt = document.createElement('option');
    noneOpt.value = '';
    noneOpt.textContent = subs.length === 0 ? '(No subprojects)' : '(None — Project root)';
    subSelect.appendChild(noneOpt);
    subs.forEach(s => {
      const opt = document.createElement('option');
      opt.value = s.id;
      opt.textContent = s.name;
      if (s.id === selectedSubId) opt.selected = true;
      subSelect.appendChild(opt);
    });
    subSelect.disabled = subs.length === 0;
    subSelect.value = (selectedSubId && subs.some(s => s.id === selectedSubId)) ? selectedSubId : '';
  }

  function populateProjectSelect(wsId, selectedProjId = '', selectedSubId = '') {
    if (!projSelect) return;
    const ws = (state.workspaces || []).find(w => w && w.id === wsId) || null;
    const projs = ws && Array.isArray(ws.projects) ? ws.projects : [];
    projSelect.innerHTML = '';
    const noneOpt = document.createElement('option');
    noneOpt.value = '';
    noneOpt.textContent = '(None — Workspace root)';
    projSelect.appendChild(noneOpt);
    projs.forEach(p => {
      const opt = document.createElement('option');
      opt.value = p.id;
      opt.textContent = p.name;
      if (p.id === selectedProjId) opt.selected = true;
      projSelect.appendChild(opt);
    });
    projSelect.disabled = !ws;
    const validProjId = (selectedProjId && projs.some(p => p.id === selectedProjId)) ? selectedProjId : '';
    projSelect.value = validProjId;
    populateSubprojectSelect(ws, validProjId, selectedSubId);
  }

  function updateEngineOptions(selectedAgent) {
    const engineSelect = document.getElementById('newSessionEngine');
    if (!engineSelect) return;
    const headlessOpt = engineSelect.querySelector('option[value="headless"]');
    const supportsHeadless = (selectedAgent === 'claude-code' || selectedAgent === 'antigravity' || selectedAgent === 'grok');
    if (headlessOpt) {
      headlessOpt.disabled = !supportsHeadless;
    }
    if (!supportsHeadless && engineSelect.value === 'headless') {
      engineSelect.value = 'tmux';
    }
  }

  // Helper: Dynamically fetch & populate available agents for the chosen host
  async function updateAgentOptions(targetHost, preferredAgent = null) {
    if (!agentSelect) return;
    const preferredList = Array.isArray(preferredAgent)
      ? preferredAgent.filter(Boolean)
      : (preferredAgent ? [preferredAgent] : []);
    agentSelect.innerHTML = '<option value="">⏳ Detecting agents on host...</option>';

    try {
      const hostRec = (state.hosts || []).find(h => h.name === targetHost);
      const baseUrl = hostRec && hostRec.url && !isLocalHost(targetHost) ? hostRec.url.replace(/\/$/, '') : '';
      const controller = new AbortController();
      const timeoutId = setTimeout(() => controller.abort(), 5000);
      let res;
      try {
        res = await fetch(`${baseUrl}/v1/agents/discovery`, { signal: controller.signal });
      } finally {
        clearTimeout(timeoutId);
      }
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const discovery = await res.json() || [];

      const agentDisplayNames = {
        'claude-code': 'Claude Code (Anthropic)',
        'antigravity': 'Google Antigravity (agy)',
        'codex': 'OpenAI Codex',
        'grok': 'xAI Grok',
        'opencode': 'OpenCode'
      };

      const installed = discovery.filter(d => d.installed);
      agentSelect.innerHTML = '';

      if (installed.length === 0) {
        agentSelect.innerHTML = '<option value="" disabled selected>(No supported agents detected on this host)</option>';
        if (submitBtn) {
          submitBtn.disabled = true;
          submitBtn.title = 'No supported agents installed on target host';
        }
        return;
      }

      if (submitBtn) {
        submitBtn.disabled = false;
        submitBtn.title = '';
      }

      const availableAgents = installed.map(d => d.agent);

      // Determine which agent should be selected
      // Priority: first available entry in preferredList -> 'claude-code' (if available) -> first available
      let selectedAgent = preferredList.find(a => availableAgents.includes(a)) || null;
      if (!selectedAgent && availableAgents.includes('claude-code')) {
        selectedAgent = 'claude-code';
      }
      if (!selectedAgent && availableAgents.length > 0) {
        selectedAgent = availableAgents[0];
      }

      installed.forEach(d => {
        const opt = document.createElement('option');
        opt.value = d.agent;
        opt.textContent = d.display_name || agentDisplayNames[d.agent] || d.agent;
        if (d.agent === selectedAgent) {
          opt.selected = true;
        }
        agentSelect.appendChild(opt);
      });

      if (selectedAgent) {
        agentSelect.value = selectedAgent;
      }
      updateEngineOptions(agentSelect ? agentSelect.value : '');
    } catch (err) {
      console.warn('Agent discovery fallback for host:', targetHost, err);
      agentSelect.innerHTML = `
        <option value="claude-code">Claude Code (Anthropic)</option>
        <option value="antigravity">Google Antigravity (agy)</option>
        <option value="codex">OpenAI Codex</option>
        <option value="grok">xAI Grok</option>
        <option value="opencode">OpenCode</option>
      `;
      agentSelect.value = preferredList[0] || 'claude-code';
      updateEngineOptions(agentSelect.value);
    }
  }

  // Helper: Update folder suggestions datalist and adapt folderInput.value on host change
  function updateFolderSuggestions(targetHost, prevHost = null, targetGroup = '') {
    if (!folderList) return;
    const hostFolders = getFoldersForHost(targetHost);
    const groupPrefs = getGroupPreferences(targetGroup, targetHost);
    const recentGroupPaths = (groupPrefs && groupPrefs.recentPaths) ? groupPrefs.recentPaths : [];

    // Combine suggestions: group's recent paths first, then hostFolders (deduplicated)
    const combined = Array.from(new Set([...recentGroupPaths, ...hostFolders]));

    folderList.innerHTML = '';
    combined.forEach(c => {
      const opt = document.createElement('option');
      opt.value = c;
      if (recentGroupPaths.includes(c)) {
        opt.label = 'Recent in group';
      }
      folderList.appendChild(opt);
    });

    if (prevHost && prevHost !== targetHost && folderInput) {
      const oldVal = folderInput.value.trim();
      if (oldVal) {
        const translated = translatePathForHost(oldVal, prevHost, targetHost);
        if (translated && translated !== oldVal) {
          folderInput.value = translated;
        }
      }
    }
  }

  let currentSelectedHost = getSelfHostName();
  if (initialGroupPath) {
    const groupPrefs = getGroupPreferences(initialGroupPath, getSelfHostName());
    if (groupPrefs.preferredHost) {
      currentSelectedHost = groupPrefs.preferredHost;
    } else {
      const matchedNode = (state.treeNodes || []).find(n => n.path === initialGroupPath);
      if (matchedNode && matchedNode.host) {
        currentSelectedHost = matchedNode.host;
      }
    }
  } else if (activeTab && activeTab.session && activeTab.session.host) {
    currentSelectedHost = isLocalHost(activeTab.session.host) ? getSelfHostName() : activeTab.session.host;
  }

  const resolvePreferredAgents = (ws, groupPrefs) => {
    const wsDefaults = resolveWorkspaceSpawnDefaultsUI(ws, '');
    return [wsDefaults.agent, groupPrefs && groupPrefs.preferredAgent, 'claude-code'].filter(Boolean);
  };

  const resolvePreferredAccount = (groupPrefs, chosenAgent, accDefaults) => (
    groupPrefs && groupPrefs.preferredAgent === chosenAgent
      ? (groupPrefs.preferredAccount || accDefaults.accountId)
      : accDefaults.accountId
  );

  if (hostSelect) {
    hostSelect.innerHTML = `<option value="${getSelfHostName()}">${getSelfDisplayName()} (This Machine)</option>`;
    (state.hosts || []).forEach(h => {
      if (!isLocalHost(h.name)) {
        const opt = document.createElement('option');
        opt.value = h.name;
        opt.textContent = `${h.displayName || formatHostLabel(h.name)} (${h.url || 'remote'})`;
        if (h.name === currentSelectedHost) opt.selected = true;
        hostSelect.appendChild(opt);
      }
    });
    hostSelect.value = currentSelectedHost;

    hostSelect.onchange = () => {
      const newHost = hostSelect.value;
      const selectedGroup = getSelectedHierarchy().nodePath;
      const selectedWs = getSelectedWorkspace();
      const prevHost = currentSelectedHost;
      currentSelectedHost = newHost;
      updateFolderSuggestions(newHost, prevHost, selectedGroup);
      const groupPrefs = getGroupPreferences(selectedGroup, newHost);
      const preferredAgents = resolvePreferredAgents(selectedWs, groupPrefs);
      updateAgentOptions(newHost, preferredAgents).then(() => {
        const chosenAgent = agentSelect ? agentSelect.value : 'claude-code';
        const accDefaults = resolveWorkspaceSpawnDefaultsUI(selectedWs, chosenAgent);
        updateAccountOptions(newHost, chosenAgent, resolvePreferredAccount(groupPrefs, chosenAgent, accDefaults));
      });
    };
  }

  // Helper: Update account profile options for chosen host and agent
  async function updateAccountOptions(targetHost, targetAgent, preferredAccount = '') {
    const accountGroup = document.getElementById('newSessionAccountGroup');
    const accountSelect = document.getElementById('newSessionAccount');
    if (!accountGroup || !accountSelect) return;

    if (!targetAgent) {
      accountGroup.style.display = 'none';
      return;
    }

    try {
      const hostRec = (state.hosts || []).find(h => h.name === targetHost);
      const baseUrl = hostRec && hostRec.url && !isLocalHost(targetHost) ? hostRec.url.replace(/\/$/, '') : '';
      const res = await fetch(`${baseUrl}/v1/accounts`);
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const allAccounts = await res.json() || [];

      const agentAccounts = allAccounts.filter(a => a.agent === targetAgent);

      // If 0 or 1 accounts (e.g. only default), hide selector to keep UI clean
      if (agentAccounts.length <= 1) {
        accountGroup.style.display = 'none';
        accountSelect.innerHTML = '<option value="default">Default</option>';
        accountSelect.value = 'default';
        return;
      }

      accountGroup.style.display = 'block';
      accountSelect.innerHTML = '';

      let matched = false;
      agentAccounts.forEach(a => {
        const opt = document.createElement('option');
        opt.value = a.name;
        const statusIcon = a.is_logged_in ? '🟢' : '⚪';
        const defaultLabel = a.is_default ? ' (Default)' : '';
        opt.textContent = `${statusIcon} ${a.display_name || a.name}${defaultLabel}`;
        if (preferredAccount && (a.name === preferredAccount || a.id === preferredAccount)) {
          opt.selected = true;
          matched = true;
        }
        accountSelect.appendChild(opt);
      });

      if (!matched) {
        const defAcc = agentAccounts.find(a => a.is_default);
        if (defAcc) {
          accountSelect.value = defAcc.name;
        } else if (agentAccounts.length > 0) {
          accountSelect.value = agentAccounts[0].name;
        }
      }
    } catch (err) {
      console.warn('Account options detection fallback for host:', targetHost, err);
      accountGroup.style.display = 'none';
    }
  }

  if (agentSelect) {
    agentSelect.onchange = () => {
      const selAgent = agentSelect.value;
      const curGroup = getSelectedHierarchy().nodePath;
      const prefs = getGroupPreferences(curGroup, currentSelectedHost);
      const wsDefaults = resolveWorkspaceSpawnDefaultsUI(getSelectedWorkspace(), selAgent);
      updateAccountOptions(currentSelectedHost, selAgent, prefs.preferredAccount || wsDefaults.accountId);
      updateEngineOptions(selAgent);
    };
  }

  function applyHierarchyChange() {
    const hierarchy = getSelectedHierarchy();
    const selectedWs = getSelectedWorkspace();
    const groupPrefs = getGroupPreferences(hierarchy.nodePath, currentSelectedHost);
    if (groupPrefs.preferredHost && groupPrefs.preferredHost !== currentSelectedHost) {
      currentSelectedHost = groupPrefs.preferredHost;
      if (hostSelect) hostSelect.value = currentSelectedHost;
    }
    updateFolderSuggestions(currentSelectedHost, null, hierarchy.nodePath);
    const preferredAgents = resolvePreferredAgents(selectedWs, groupPrefs);
    updateAgentOptions(currentSelectedHost, preferredAgents).then(() => {
      const chosenAgent = agentSelect ? agentSelect.value : 'claude-code';
      const accDefaults = resolveWorkspaceSpawnDefaultsUI(selectedWs, chosenAgent);
      updateAccountOptions(currentSelectedHost, chosenAgent, resolvePreferredAccount(groupPrefs, chosenAgent, accDefaults));
    });
  }

  const workspaces = Array.isArray(state.workspaces) ? state.workspaces : [];
  if (wsSelect) {
    wsSelect.innerHTML = '';
    const noneOpt = document.createElement('option');
    noneOpt.value = '';
    noneOpt.textContent = workspaces.length === 0 ? '(No workspaces)' : '(Unassigned)';
    wsSelect.appendChild(noneOpt);
    workspaces.forEach(w => {
      if (!w) return;
      const opt = document.createElement('option');
      opt.value = w.id;
      opt.textContent = w.name;
      if (w.id === initialHierarchy.workspaceId) opt.selected = true;
      wsSelect.appendChild(opt);
    });
    const activeWs = getActiveWorkspace(state);
    const hasLegacyNodePath = !initialHierarchy.workspaceId && Boolean(initialHierarchy.nodePath);
    const defaultWsId = initialHierarchy.workspaceId || (hasLegacyNodePath ? '' : (activeWs ? activeWs.id : ''));
    wsSelect.value = (defaultWsId && workspaces.some(w => w && w.id === defaultWsId)) ? defaultWsId : '';
    if (modal.dataset) {
      modal.dataset.legacyNodePath = hasLegacyNodePath ? initialHierarchy.nodePath : '';
    }
    populateProjectSelect(wsSelect.value, initialHierarchy.projectId, initialHierarchy.subprojectId);

    wsSelect.onchange = () => {
      if (modal.dataset) modal.dataset.legacyNodePath = '';
      populateProjectSelect(wsSelect.value, '', '');
      applyHierarchyChange();
    };
  }
  if (projSelect) {
    projSelect.onchange = () => {
      populateSubprojectSelect(getSelectedWorkspace(), projSelect.value, '');
      applyHierarchyChange();
    };
  }
  if (subSelect) {
    subSelect.onchange = () => {
      applyHierarchyChange();
    };
  }

  const initialGroupPrefs = getGroupPreferences(initialGroupPath, currentSelectedHost);
  updateFolderSuggestions(currentSelectedHost, null, initialGroupPath);

  if (advDetails) advDetails.open = workspaces.length === 0;
  if (folderInput) folderInput.value = '';

  modal.style.display = 'flex';
  setTimeout(() => {
    if (workspaces.length === 0 && folderInput) {
      folderInput.focus();
    } else if (projSelect && !projSelect.disabled) {
      projSelect.focus();
    } else if (wsSelect) {
      wsSelect.focus();
    }
  }, 50);

  const selectedInitWs = getSelectedWorkspace();
  const initPreferredAgents = resolvePreferredAgents(selectedInitWs, initialGroupPrefs);
  await updateAgentOptions(currentSelectedHost, initPreferredAgents);
  const initChosenAgent = agentSelect ? agentSelect.value : 'claude-code';
  const initAccDefaults = resolveWorkspaceSpawnDefaultsUI(selectedInitWs, initChosenAgent);
  await updateAccountOptions(currentSelectedHost, initChosenAgent, resolvePreferredAccount(initialGroupPrefs, initChosenAgent, initAccDefaults));
  updateEngineOptions(agentSelect ? agentSelect.value : '');
}

function hideNewSessionModal() {
  const modal = document.getElementById('modalNewSession');
  if (modal) modal.style.display = 'none';
}

async function handleSpawnNewSession() {
  const modal = document.getElementById('modalNewSession');
  const wsSelect = document.getElementById('newSessionWorkspace');
  const projSelect = document.getElementById('newSessionProject');
  const subSelect = document.getElementById('newSessionSubproject');
  const advDetails = document.getElementById('newSessionAdvancedDetails');
  const hostSelect = document.getElementById('newSessionHost');
  const agentSelect = document.getElementById('newSessionAgent');
  const accountGroup = document.getElementById('newSessionAccountGroup');
  const accountSelect = document.getElementById('newSessionAccount');
  const folderInput = document.getElementById('newSessionFolder');
  const engineSelect = document.getElementById('newSessionEngine');
  const submitBtn = document.getElementById('btnSubmitNewSession');

  const host = hostSelect ? hostSelect.value : getSelfHostName();
  const agent = agentSelect ? agentSelect.value : 'claude-code';
  const account_id = (accountGroup && accountGroup.style.display !== 'none' && accountSelect) ? accountSelect.value : '';
  const cwd = folderInput ? folderInput.value.trim() : '';
  const engine_type = engineSelect ? engineSelect.value : 'headless';

  const selectedWsId = wsSelect ? wsSelect.value : '';
  const selectedProjId = projSelect ? projSelect.value : '';
  const selectedSubId = subSelect ? subSelect.value : '';
  const legacyNodePath = (!selectedWsId && modal && modal.dataset) ? (modal.dataset.legacyNodePath || '').trim() : '';

  const hierarchy = (selectedWsId || selectedProjId || selectedSubId)
    ? resolveWorkspaceHierarchyTarget(state.workspaces, state.activeWorkspaceId, {
        workspaceId: selectedWsId,
        projectId: selectedProjId,
        subprojectId: selectedSubId,
      })
    : { workspaceId: '', projectId: '', subprojectId: '', nodePath: legacyNodePath };

  if (!cwd && !hierarchy.workspaceId && !hierarchy.projectId && !hierarchy.subprojectId && !hierarchy.nodePath) {
    alert('Please select a workspace/project or enter a custom working directory.');
    if (advDetails) advDetails.open = true;
    if (folderInput) folderInput.focus();
    return;
  }

  if (!agent) {
    alert('No supported AI agent is installed on the selected host.');
    return;
  }

  const selectedWs = (state.workspaces || []).find(w => w && w.id === hierarchy.workspaceId) || null;
  const selectedProj = selectedWs ? (selectedWs.projects || []).find(p => p && p.id === hierarchy.projectId) : null;
  const selectedSub = selectedProj ? (selectedProj.subprojects || []).find(s => s && s.id === hierarchy.subprojectId) : null;
  const hasGitTarget = Boolean((selectedSub && selectedSub.git_url) || (selectedProj && selectedProj.git_url));

  if (submitBtn) {
    submitBtn.disabled = true;
    submitBtn.textContent = (!cwd && hasGitTarget) ? '⏳ Cloning / Starting...' : '⏳ Starting...';
  }

  try {
    const payload = buildSessionSpawnPayload({
      host,
      agent,
      cwd,
      hierarchy,
      accountId: account_id,
      engineType: engine_type,
    });
    const res = await fetch('/v1/sessions/spawn', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });

    if (!res.ok) {
      const errText = await res.text();
      let msg = errText;
      try {
        const errData = JSON.parse(errText);
        if (errData.message || errData.error) msg = errData.message || errData.error;
      } catch (_) {}
      throw new Error(msg || `HTTP ${res.status}`);
    }

    const spawnResult = await res.json();
    const spawnedNativeId = spawnResult.session_id || spawnResult.native_id || '';
    const spawnedSessId = spawnResult.id || `${agent}:${host}:${spawnedNativeId}`;
    const resolvedCwd = spawnResult.cwd || (spawnResult.session && spawnResult.session.cwd) || cwd;

    hideNewSessionModal();

    recordGroupSpawn({ group: hierarchy.nodePath, host, agent, cwd: resolvedCwd, account: account_id });

    await fetchSessions();

    const newSess = state.sessions.find(s => s.id === spawnedSessId || s.native_id === spawnedNativeId || (spawnedNativeId && s.id.includes(spawnedNativeId)));
    if (newSess) {
      openSessionInTab(newSess);
    } else {
      openSessionInTab({
        id: spawnedSessId,
        native_id: spawnedNativeId,
        name: agent,
        agent: agent,
        host: host,
        cwd: resolvedCwd,
        node_path: hierarchy.nodePath,
        workspace_id: hierarchy.workspaceId,
        project_id: hierarchy.projectId,
        subproject_id: hierarchy.subprojectId,
        managed: true,
        engine_type: engine_type,
        state: 3
      });
    }

    // Scroll to new session row and apply pulse glow highlight
    setTimeout(() => {
      const targetId = newSess ? newSess.id : spawnedSessId;
      const rowEl = document.querySelector(`[data-session-id="${targetId}"]`) ||
                    document.querySelector(`[data-session-id="${spawnedSessId}"]`);
      if (rowEl) {
        // Expand parent groups if collapsed
        let parent = rowEl.parentElement;
        while (parent && parent !== el.treeContainer) {
          if (parent.classList.contains('group-children')) {
            parent.classList.remove('hidden');
            const groupHeader = parent.previousElementSibling;
            if (groupHeader && groupHeader.querySelector('.group-arrow')) {
              groupHeader.querySelector('.group-arrow').textContent = '▼';
            }
          }
          parent = parent.parentElement;
        }

        rowEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
        rowEl.classList.remove('highlight-new');
        void rowEl.offsetWidth; // trigger reflow
        rowEl.classList.add('highlight-new');
      }
    }, 350);

  } catch (err) {
    alert('Failed to launch session: ' + err.message);
  } finally {
    if (submitBtn) {
      submitBtn.disabled = false;
      submitBtn.textContent = '🚀 Launch Session';
    }
  }
}

// Modals

let activeModalOnClose = null;

function showModal(title, bodyHtml, footerHtml, options = {}) {
  if (!el.modalOverlay) return;
  const prevOnClose = activeModalOnClose;
  activeModalOnClose = null;
  if (typeof prevOnClose === 'function') {
    prevOnClose();
  }
  notifyUpdateModalClosed();
  el.modalTitle.textContent = title;
  el.modalBody.innerHTML = bodyHtml;
  el.modalFooter.innerHTML = footerHtml;
  el.modalCard?.classList.toggle('modal-card-wide', Boolean(options?.wide));
  activeModalOnClose = typeof options?.onClose === 'function' ? options.onClose : null;
  el.modalOverlay.style.display = 'flex';
}

function hideModal() {
  if (el.modalCard) {
    el.modalCard.classList.remove('modal-card-wide');
  }
  if (el.modalOverlay) el.modalOverlay.style.display = 'none';
  const onClose = activeModalOnClose;
  activeModalOnClose = null;
  if (typeof onClose === 'function') {
    onClose();
  }
  notifyUpdateModalClosed();
}

// Handover Modal Dialog

function openHandoverModal(sessionId) {
  const session = state.sessions.find(s => s.id === sessionId || s.native_id === sessionId);
  if (!session) return;

  if (session.state === 'working') {
    alert('Cannot perform handover while session is actively running. Please wait for the current turn to complete or cancel it first.');
    return;
  }

  if (!el.handoverModalOverlay) return;

  state.handoverTargetSessionId = session.id;

  if (el.handoverModalTitle) {
    el.handoverModalTitle.innerHTML = `<span>🔄</span> Context Handover — ${escapeHtml(session.name || session.agent)}`;
  }

  if (el.handoverModalAlert) {
    const pct = session.context_pct || 0;
    el.handoverModalAlert.innerHTML = `Context window is at <strong>${pct}%</strong>. Rotating will generate an automated handover briefing, execute context reset, and seed the fresh turn with full task continuity.`;
  }

  if (el.handoverStrategySelect) {
    el.handoverStrategySelect.value = 'in_place';
  }

  if (el.handoverCustomInstruction) {
    el.handoverCustomInstruction.value = '';
  }

  if (el.btnHandoverConfirm) {
    el.btnHandoverConfirm.disabled = false;
    el.btnHandoverConfirm.textContent = 'Confirm Handover';
  }

  el.handoverModalOverlay.style.display = 'flex';
}

function closeHandoverModal() {
  if (el.handoverModalOverlay) {
    el.handoverModalOverlay.style.display = 'none';
  }
  state.handoverTargetSessionId = null;
}

async function submitHandover() {
  if (!state.handoverTargetSessionId) return;
  const sessionId = state.handoverTargetSessionId;
  const session = state.sessions.find(s => s.id === sessionId || s.native_id === sessionId);
  if (!session) return;

  const strategy = el.handoverStrategySelect ? el.handoverStrategySelect.value : 'in_place';
  const customInstruction = el.handoverCustomInstruction ? el.handoverCustomInstruction.value.trim() : '';

  if (el.btnHandoverConfirm) {
    el.btnHandoverConfirm.disabled = true;
    el.btnHandoverConfirm.textContent = 'Initiating...';
  }

  try {
    const baseUrl = session.hostUrl ? session.hostUrl.replace(/\/$/, '') : '';
    const res = await fetch(`${baseUrl}/v1/sessions/handover`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        id: session.id,
        strategy: strategy,
        custom_instruction: customInstruction
      })
    });

    if (!res.ok) {
      const errText = await res.text();
      throw new Error(errText || `HTTP ${res.status}`);
    }

    const data = await res.json().catch(() => null);
    closeHandoverModal();
    if (data && data.session && session.engine_type === 'headless') {
      const activeTab = state.openTabs.get(session.id);
      if (strategy === 'in_place' && activeTab) {
        await rotateSessionTabInPlace(activeTab, session.id, data.session, 'Handover briefing seeded in fresh conversation');
      } else if (strategy === 'new_session') {
        openSessionInTab(data.session);
      }
    }
    await fetchSessions();
  } catch (err) {
    alert(`Handover failed: ${err.message}`);
    if (el.btnHandoverConfirm) {
      el.btnHandoverConfirm.disabled = false;
      el.btnHandoverConfirm.textContent = 'Confirm Handover';
    }
  }
}

// New Group Modal

async function showNewGroupModal(prefillPath = '') {
  if (!Array.isArray(state.workspaces) || state.workspaces.length === 0) {
    await fetchWorkspaces();
  }

  const target = resolveNewGroupModalTarget(state.workspaces, state.activeWorkspaceId, prefillPath);
  const workspaces = Array.isArray(state.workspaces) ? state.workspaces : [];
  const isSubproject = target.mode === 'subproject' && target.project;

  let body = '';
  if (isSubproject) {
    body = `
      <div class="form-group">
        <label>Parent Project</label>
        <div style="font-size: 13px; font-weight: 600; padding: 6px 0; color: var(--text-bright);">
          ${escapeHtml(target.workspace.name)} / ${escapeHtml(target.project.name)}
        </div>
      </div>
      <div class="form-group">
        <label for="mSubprojectName">Subproject Name</label>
        <input type="text" id="mSubprojectName" placeholder="e.g. ios, android, api" value="${escapeHtml(target.prefillName || '')}" />
      </div>
      <div class="form-group">
        <label for="mSubprojectGitUrl">Git URL (optional, for separate repo)</label>
        <input type="text" id="mSubprojectGitUrl" placeholder="git@github.com:... or https://github.com/..." />
      </div>
      <div class="form-group">
        <label for="mSubprojectSubpath">Subpath (optional, monorepo subdirectory)</label>
        <input type="text" id="mSubprojectSubpath" placeholder="e.g. apps/mobile or packages/web" />
      </div>
    `;
  } else {
    const selectedWsId = target.workspace ? target.workspace.id : '';
    const wsOptions = workspaces.map(w => {
      const selected = w.id === selectedWsId ? 'selected' : '';
      return `<option value="${escapeHtml(w.id)}" ${selected}>${escapeHtml(w.name)}</option>`;
    }).join('');
    body = `
      <div class="form-group">
        <label for="mProjectWorkspace">Workspace</label>
        <select id="mProjectWorkspace">
          ${wsOptions || '<option value="">(No workspaces available)</option>'}
        </select>
      </div>
      <div class="form-group">
        <label for="mProjectName">Project Name</label>
        <input type="text" id="mProjectName" placeholder="e.g. ackbar, ngl-app" value="${escapeHtml(target.prefillName || '')}" />
      </div>
      <div class="form-group">
        <label for="mProjectGitUrl">Git URL (optional)</label>
        <input type="text" id="mProjectGitUrl" placeholder="git@github.com:... or https://github.com/..." />
      </div>
    `;
  }

  const submitLabel = isSubproject ? 'Create Subproject' : 'Create Project';
  const footer = `
    <button class="btn btn-secondary" id="mBtnCancel">Cancel</button>
    <button class="btn btn-primary" id="mBtnSubmit">${submitLabel}</button>
  `;

  showModal(isSubproject ? '＋ New Subproject' : '＋ New Project', body, footer);

  document.getElementById('mBtnCancel').addEventListener('click', hideModal);
  document.getElementById('mBtnSubmit').addEventListener('click', async () => {
    const submitBtn = document.getElementById('mBtnSubmit');
    let createdPath = '';

    try {
      if (isSubproject) {
        const name = (document.getElementById('mSubprojectName')?.value || '').trim();
        const gitUrl = (document.getElementById('mSubprojectGitUrl')?.value || '').trim();
        const subpath = (document.getElementById('mSubprojectSubpath')?.value || '').trim();
        if (!name) {
          document.getElementById('mSubprojectName')?.focus();
          return;
        }
        submitBtn.disabled = true;
        submitBtn.textContent = 'Creating...';
        await createSubproject(target.project.id, { name, git_url: gitUrl, subpath });
        createdPath = `${target.workspace.name}/${target.project.name}/${name}`;
      } else {
        const workspaceId = (document.getElementById('mProjectWorkspace')?.value || '').trim();
        const name = (document.getElementById('mProjectName')?.value || '').trim();
        const gitUrl = (document.getElementById('mProjectGitUrl')?.value || '').trim();
        if (!workspaceId) {
          alert('Please select or create a workspace first.');
          return;
        }
        if (!name) {
          document.getElementById('mProjectName')?.focus();
          return;
        }
        const ws = workspaces.find(w => w.id === workspaceId);
        submitBtn.disabled = true;
        submitBtn.textContent = 'Creating...';
        await createProject(workspaceId, { name, git_url: gitUrl });
        createdPath = ws ? `${ws.name}/${name}` : name;
      }

      const parts = createdPath.split('/').filter(Boolean);
      for (let i = 1; i <= parts.length; i++) {
        state.collapsedGroups.delete(parts.slice(0, i).join('/'));
      }
      saveCollapsedGroups();

      await fetchWorkspaces();
      notifyWorkspaceSelectorRender();
      await fetchTreeNodes();
      await fetchSessions();
      renderTree();
      syncWorkBoardToActiveWorkspace();
      renderNotes();
      hideModal();

      setTimeout(() => {
        const headerEl = Array.from(document.querySelectorAll('[data-group-path]'))
          .find(el => el.dataset.groupPath === createdPath);
        if (headerEl) {
          headerEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
          headerEl.classList.add('highlight-new');
          setTimeout(() => headerEl.classList.remove('highlight-new'), 2500);
        }
      }, 100);
    } catch (err) {
      alert(`Failed to create ${isSubproject ? 'subproject' : 'project'}: ${err.message}`);
      submitBtn.disabled = false;
      submitBtn.textContent = submitLabel;
    }
  });
}

// Register Remote SSH Host Modal

function showAddHostModal() {
  const body = `
    <div class="form-group">
      <label>Host Alias (e.g. legion, gpu-server)</label>
      <input type="text" id="hHostName" placeholder="legion" />
    </div>
    <div class="form-group">
      <label>SSH Target (user@hostname or SSH config host)</label>
      <input type="text" id="hSshTarget" placeholder="dev4u@legion" />
    </div>
    <div class="form-group">
      <label>Local Forwarded URL (default http://127.0.0.1:7778)</label>
      <input type="text" id="hHostUrl" placeholder="http://127.0.0.1:7778" value="http://127.0.0.1:7778" />
    </div>
    <div style="background: var(--bg-code); border: 1px solid var(--border-color); border-radius: 6px; padding: 10px; font-size: 11px; font-family: var(--font-mono); color: var(--text-muted); margin-top: 6px;">
      💡 Tunnel Command:<br>
      <span style="color: var(--accent-cyan);">ssh -f -N -o ExitOnForwardFailure=yes -L 7778:127.0.0.1:7777 dev4u@legion</span>
    </div>
  `;

  const footer = `
    <button class="btn btn-secondary" id="hBtnCancel">Cancel</button>
    <button class="btn btn-primary" id="hBtnSubmit">Register Host</button>
  `;

  showModal('Register Remote SSH Host', body, footer);

  document.getElementById('hBtnCancel').addEventListener('click', hideModal);
  document.getElementById('hBtnSubmit').addEventListener('click', async () => {
    const name = document.getElementById('hHostName').value.trim();
    const ssh = document.getElementById('hSshTarget').value.trim();
    const url = document.getElementById('hHostUrl').value.trim();
    if (!name || !url) return;

    try {
      await fetch('/v1/hosts', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, ssh_target: ssh, url })
      });
      await fetchHosts();
      await fetchSessions();
      hideModal();
    } catch (err) {
      alert('Failed to register host: ' + err.message);
    }
  });
}

// Agent Hook Diagnostics / Host Inspector Modal
async function showHooksDashboardModal() {
  showHostSummaryModal(state.selfHost || { name: getSelfHostName(), displayName: getSelfDisplayName(), url: '' });
}

// Smooth Reconnection Flow with Progress, Auto-Dismiss on Success, and Retry on Failure

function showEditHostModal(h) {
  const isLocal = !h.url || isLocalHost(h.name);
  const currentTags = Array.isArray(h.policy_tags) ? h.policy_tags.join(', ') : (h.name && h.name.toLowerCase().includes('book') ? 'ephemeral' : '24/7');
  const currentWeight = typeof h.routing_weight === 'number' ? h.routing_weight : (h.name && h.name.toLowerCase().includes('legion') ? 75 : (h.name && h.name.toLowerCase().includes('mini') ? 25 : 0));

  const body = `
    <div class="form-group">
      <label>Host Alias (identifier)</label>
      <input type="text" id="editHostName" value="${escapeHtml(h.name)}" readonly style="opacity: 0.7; cursor: not-allowed;" />
    </div>
    ${!isLocal ? `
    <div class="form-group">
      <label>SSH Target (user@hostname or SSH config host)</label>
      <input type="text" id="editSshTarget" placeholder="e.g. dev4u@legion" value="${escapeHtml(h.ssh_target || '')}" />
    </div>
    <div class="form-group">
      <label>Daemon Endpoint URL</label>
      <input type="text" id="editHostUrl" placeholder="http://127.0.0.1:7778 or http://legion:7777" value="${escapeHtml(h.url || '')}" />
      <div style="font-size: 11px; color: var(--text-muted); margin-top: 4px;">
        Use <code>http://127.0.0.1:7778</code> for SSH tunnel, or direct Tailscale URL like <code>http://legion:7777</code>.
      </div>
    </div>
    ` : ''}
    <div class="form-group">
      <label>Policy Tags (comma-separated)</label>
      <input type="text" id="editHostPolicyTags" placeholder="24/7, ephemeral, priority, drain" value="${escapeHtml(currentTags)}" />
      <div style="font-size: 11px; color: var(--text-muted); margin-top: 4px;">
        Use <code>24/7</code> for always-on servers, <code>ephemeral</code> for laptops (never auto-routed unless all 24/7 hosts are offline), or <code>drain</code> to pause new auto-routed tasks.
      </div>
    </div>
    <div class="form-group">
      <label>Target Routing Share Weight (0–100): <strong id="editHostWeightVal">${currentWeight}%</strong></label>
      <input type="range" id="editHostWeight" min="0" max="100" step="5" value="${currentWeight}" style="width: 100%; accent-color: var(--accent-cyan);" />
      <div style="font-size: 11px; color: var(--text-muted); margin-top: 4px;">
        Relative share for non-capability-locked tasks (e.g. <code>legion = 75</code>, <code>macmini = 25</code>, <code>macbook = 0</code>).
      </div>
    </div>
  `;

  const footer = `
    <button class="btn btn-secondary" id="editBtnBack">← Back</button>
    <button class="btn btn-primary" id="editBtnSave">Save Changes</button>
  `;

  showModal(`Edit Host Policy & Routing: ${h.name}`, body, footer);

  const weightInput = document.getElementById('editHostWeight');
  const weightVal = document.getElementById('editHostWeightVal');
  weightInput?.addEventListener('input', () => {
    if (weightVal) weightVal.textContent = `${weightInput.value}%`;
  });

  document.getElementById('editBtnBack')?.addEventListener('click', () => {
    showHostSummaryModal(h);
  });

  document.getElementById('editBtnSave')?.addEventListener('click', async () => {
    const name = document.getElementById('editHostName').value.trim();
    const ssh = document.getElementById('editSshTarget')?.value.trim() || h.ssh_target || '';
    const url = document.getElementById('editHostUrl')?.value.trim() || h.url || '';
    const rawTags = document.getElementById('editHostPolicyTags')?.value || '';
    const policy_tags = rawTags.split(',').map(t => t.trim()).filter(Boolean);
    const routing_weight = parseInt(document.getElementById('editHostWeight')?.value || '0', 10) || 0;

    if (!name || (!isLocal && !url)) {
      alert('Host name and URL are required');
      return;
    }

    try {
      const res = await fetch('/v1/hosts', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name,
          ssh_target: ssh,
          url,
          remote_cwd: h.remote_cwd || '',
          policy_tags,
          routing_weight,
          has_explicit_weight: true
        })
      });
      if (!res.ok) {
        const errText = await res.text();
        throw new Error(errText || 'Failed to save host');
      }
      await fetchHosts();
      await fetchSessions();
      const updated = (state.hosts || []).find(x => x.name === name) || { ...h, name, ssh_target: ssh, url, policy_tags, routing_weight };
      showHostSummaryModal(updated);
    } catch (err) {
      alert('Failed to update host: ' + err.message);
    }
  });
}

// Host Summary & Diagnostics Modal
async function showHostSummaryModal(h) {
  const baseUrl = h.url ? h.url.replace(/\/$/, '') : '';
  const isLocal = !h.url || isLocalHost(h.name);
  const hostLabel = formatHostLabel(h.name || getSelfHostName());

  showModal(`Server Inspector: ${hostLabel}`, `
    <div style="padding: 20px; text-align: center; color: var(--text-muted);">
      <div style="margin-bottom: 8px;">⏳ Connecting to daemon at <code>${h.url || '127.0.0.1:7777'}</code>...</div>
    </div>
  `, `<button class="btn btn-secondary" onclick="document.getElementById('modalOverlay').style.display='none'">Close</button>`);

  try {
    let daemonVersion = 'unknown';
    let isOnline = false;
    let vData = {};
    try {
      const vRes = await fetch(`${baseUrl}/v1/version`);
      if (vRes.ok) {
        vData = await vRes.json() || {};
        daemonVersion = vData.version || 'online';
        isOnline = true;
      }
    } catch (e) {
      console.warn('Version check failed:', e);
    }

    let fleetUtil = null;
    try {
      const uRes = await fetch('/v1/hosts/utilization?days=14');
      if (uRes.ok) {
        fleetUtil = await uRes.json();
      }
    } catch (e) {
      console.warn('Utilization check failed:', e);
    }

    let discovery = [];
    try {
      const dRes = await fetch(`${baseUrl}/v1/agents/discovery`);
      if (dRes.ok) {
        discovery = await dRes.json() || [];
      }
    } catch (e) {
      console.warn('Discovery check failed:', e);
    }

    const detectedCaps = vData.detected_capabilities || h.detected_capabilities || [];
    const policyTags = vData.policy_tags || h.policy_tags || [];
    const routingWeight = typeof vData.routing_weight === 'number' ? vData.routing_weight : (typeof h.routing_weight === 'number' ? h.routing_weight : 0);
    const loadSnap = vData.load || h.load || {};

    const policyPillsHtml = policyTags.map(tag => {
      const color = tag === '24/7' ? 'var(--accent-green)' : (tag === 'drain' ? 'var(--accent-red)' : 'var(--accent-yellow)');
      return `<span style="background: rgba(255,255,255,0.06); color: ${color}; border: 1px solid ${color}; padding: 2px 7px; border-radius: 4px; font-size: 11px; font-weight: 600;">${escapeHtml(tag)}</span>`;
    }).join(' ');

    const capPillsHtml = detectedCaps.length > 0 ? detectedCaps.map(cap => {
      const isHighlight = cap === 'ios' || cap === 'android' || cap.startsWith('mcp:');
      const border = isHighlight ? 'rgba(6, 182, 212, 0.45)' : 'var(--border-color)';
      const color = isHighlight ? 'var(--accent-cyan)' : 'var(--text-main)';
      return `<span style="background: var(--bg-tab-inactive); color: ${color}; border: 1px solid ${border}; padding: 2px 7px; border-radius: 4px; font-size: 11px; font-family: var(--font-mono);">${escapeHtml(cap)}</span>`;
    }).join(' ') : `<span style="color: var(--text-muted); font-size: 11px;">None reported</span>`;

    const overloadBadge = loadSnap.overloaded ? `<span style="background: rgba(239, 68, 68, 0.2); color: #f87171; border: 1px solid rgba(239, 68, 68, 0.5); padding: 2px 7px; border-radius: 4px; font-size: 11px; font-weight: 600;">⚠️ High Load</span>` : '';

    let heatmapHtml = '';
    const summaries = (fleetUtil && Array.isArray(fleetUtil.host_summaries)) ? fleetUtil.host_summaries : [];
    const heatmapCells = (fleetUtil && Array.isArray(fleetUtil.hourly_heatmap)) ? fleetUtil.hourly_heatmap : [];
    if (summaries.length > 0) {
      const rows = summaries.map(uh => {
        const hostName = uh.host || uh.name || '';
        const hrs = new Array(24).fill(0);
        heatmapCells.forEach(c => {
          if (c.host === hostName && c.hour_utc >= 0 && c.hour_utc < 24) {
            hrs[c.hour_utc] = c.avg_working_sessions || 0;
          }
        });
        const cells = hrs.map((val, hr) => {
          const intensity = Math.min(1, val / 3.0);
          const bg = val <= 0.05 ? 'var(--bg-heatmap-idle)' : `rgba(6, 182, 212, ${(0.2 + intensity * 0.75).toFixed(2)})`;
          return `<div title="${escapeHtml(hostName)} @ ${hr}:00 UTC — avg ${val.toFixed(1)} working sessions" style="flex: 1; height: 14px; background: ${bg}; border-radius: 2px;"></div>`;
        }).join('');
        const headroomPct = Math.max(0, 100 - (uh.avg_cpu_pct || 0));
        return `
          <div style="display: flex; align-items: center; gap: 8px; margin-bottom: 6px; font-size: 11px;">
            <div style="width: 90px; font-weight: 600; color: var(--text-bright); overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">
              ${escapeHtml(hostName)} <span style="color: var(--text-muted); font-weight: 400;">(${uh.routing_weight || 0}%)</span>
            </div>
            <div style="flex: 1; display: flex; gap: 2px;">${cells}</div>
            <div style="width: 120px; text-align: right; color: var(--text-muted); font-family: var(--font-mono); font-size: 10px;">
              ${(uh.actual_share_pct || 0).toFixed(0)}% tasks · ${headroomPct.toFixed(0)}% free
            </div>
          </div>
        `;
      }).join('');

      heatmapHtml = `
        <h4 style="font-size: 12px; color: var(--text-muted); text-transform: uppercase; margin: 14px 0 8px 0; letter-spacing: 0.5px;">Fleet 24h Utilization & Target Share (${fleetUtil.days || 14}d)</h4>
        <div style="background: rgba(255,255,255,0.02); border: 1px solid var(--border-color); border-radius: 6px; padding: 10px 12px;">
          ${rows}
          <div style="display: flex; justify-content: space-between; font-size: 10px; color: var(--text-muted); margin-top: 4px; padding-left: 98px; padding-right: 128px;">
            <span>00:00</span><span>06:00</span><span>12:00</span><span>18:00</span><span>23:00 UTC</span>
          </div>
        </div>
      `;
    }

    const installedAgents = discovery.filter(d => d.installed);
    const uninstalledAgents = discovery.filter(d => !d.installed);

    let installedRowsHtml = '';
    installedAgents.forEach(d => {
      const hookBadge = d.hook_configured ? '<span style="color: var(--accent-green);">🟢 Active</span>' : '<span style="color: var(--accent-yellow);">⚠️ Missing</span>';
      installedRowsHtml += `
        <tr>
          <td><strong>${escapeHtml(d.display_name || d.agent)}</strong> <span style="font-size: 11px; color: var(--text-muted);">(${escapeHtml(d.agent)})</span></td>
          <td><span style="color: var(--accent-green);">● Installed</span></td>
          <td>${hookBadge}</td>
          <td><code>${escapeHtml(d.setup_cmd || '—')}</code></td>
        </tr>
      `;
    });

    const installedSectionHtml = installedAgents.length > 0 ? `
      <table class="hook-table">
        <thead>
          <tr>
            <th>Installed Agent</th>
            <th>CLI Status</th>
            <th>Hook Status</th>
            <th>Configuration</th>
          </tr>
        </thead>
        <tbody>
          ${installedRowsHtml}
        </tbody>
      </table>
    ` : `
      <div style="padding: 12px; background: rgba(255,255,255,0.03); border: 1px dashed var(--border-color); border-radius: 6px; text-align: center; color: var(--text-muted); font-size: 12px;">
        No supported AI agent CLIs detected on this host.
      </div>
    `;

    const uninstalledSectionHtml = uninstalledAgents.length > 0 ? `
      <details style="margin-top: 12px; background: rgba(255,255,255,0.02); border: 1px solid var(--border-color); border-radius: 6px; padding: 8px 12px; font-size: 12px;">
        <summary style="cursor: pointer; color: var(--text-muted); user-select: none; font-weight: 500;">
          <span>Other Supported Adapters (${uninstalledAgents.length} not detected)</span>
        </summary>
        <div style="margin-top: 8px; display: flex; flex-wrap: wrap; gap: 6px;">
          ${uninstalledAgents.map(d => `<span style="background: rgba(255,255,255,0.05); padding: 3px 8px; border-radius: 4px; font-size: 11px; color: var(--text-dim); border: 1px solid rgba(255,255,255,0.05);">${escapeHtml(d.display_name || d.agent)} <span style="opacity: 0.6;">(not detected)</span></span>`).join('')}
        </div>
      </details>
    ` : '';

    const setupCmd = isLocal ? 'ackbar setup-hooks' : `ssh ${h.ssh_target || h.name} "ackbar setup-hooks"`;

    const isOutdated = !isLocal && isOnline && daemonVersion !== '...' && daemonVersion !== state.version;
    const updateBanner = isOutdated ? `
      <div style="margin-top: 10px; padding: 10px 12px; background: rgba(245, 158, 11, 0.15); border: 1px solid rgba(245, 158, 11, 0.4); border-radius: 6px; font-size: 11px; display: flex; align-items: center; justify-content: space-between; color: var(--accent-yellow);">
        <div>⚠️ <strong>Update Available:</strong> Remote host is running <code>v${daemonVersion}</code>, control plane is <code>v${state.version}</code>.</div>
      </div>
    ` : '';

    const body = `
      <div style="display: flex; gap: 12px; margin-bottom: 12px; align-items: center; background: var(--bg-card); padding: 12px; border-radius: 8px; border: 1px solid var(--border-color);">
        <div style="font-size: 24px;">🖥️</div>
        <div style="flex: 1;">
          <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap;">
            <span style="font-weight: 600; font-size: 14px; color: var(--text-bright);">${escapeHtml(h.name)}</span>
            ${isOnline ? '<span style="color: var(--accent-green); font-size: 12px;">🟢 Online</span>' : '<span style="color: var(--accent-red); font-size: 12px;">🔴 Offline</span>'}
            ${policyPillsHtml}
            <span style="background: rgba(6, 182, 212, 0.12); color: var(--accent-cyan); border: 1px solid rgba(6, 182, 212, 0.35); padding: 2px 7px; border-radius: 4px; font-size: 11px; font-weight: 600;">Target Share: ${routingWeight}%</span>
            ${overloadBadge}
          </div>
          <div style="font-size: 11px; color: var(--text-muted); font-family: var(--font-mono); margin-top: 4px;">
            Endpoint: ${h.url || 'http://127.0.0.1:7777'} &nbsp;|&nbsp; ackbard v${daemonVersion} ${h.ssh_target ? `&nbsp;|&nbsp; SSH: ${h.ssh_target}` : ''}
          </div>
          <div style="font-size: 11px; color: var(--text-muted); font-family: var(--font-mono); margin-top: 4px;">
            Active Working: <strong style="color: var(--text-bright);">${loadSnap.working_sessions || 0}</strong> &nbsp;|&nbsp;
            Queued: <strong style="color: var(--text-bright);">${loadSnap.queued_workstreams || 0}</strong> &nbsp;|&nbsp;
            CPU: <strong style="color: var(--text-bright);">${(loadSnap.cpu_load_pct || 0).toFixed(0)}%</strong> &nbsp;|&nbsp;
            Free RAM: <strong style="color: var(--text-bright);">${(loadSnap.ram_free_gb || 0).toFixed(1)} GB</strong>
          </div>
        </div>
      </div>
      ${updateBanner}

      <h4 style="font-size: 12px; color: var(--text-muted); text-transform: uppercase; margin: 14px 0 8px 0; letter-spacing: 0.5px;">Detected Host Capabilities</h4>
      <div style="display: flex; flex-wrap: wrap; gap: 6px; padding: 10px; background: rgba(255,255,255,0.02); border: 1px solid var(--border-color); border-radius: 6px;">
        ${capPillsHtml}
      </div>

      ${heatmapHtml}

      <h4 style="font-size: 12px; color: var(--text-muted); text-transform: uppercase; margin: 14px 0 8px 0; letter-spacing: 0.5px;">Agent Hook Configuration on ${escapeHtml(h.name)}</h4>
      ${installedSectionHtml}
      ${uninstalledSectionHtml}

      <div style="background: var(--bg-code); border: 1px solid var(--border-color); border-radius: 6px; padding: 10px; margin-top: 14px; font-size: 11px; font-family: var(--font-mono);">
        <span style="color: var(--accent-cyan); font-weight: 600;">⚡ 1-Click CLI Setup Command:</span><br>
        <span style="color: var(--text-bright);">${setupCmd}</span>
      </div>
    `;

    const footer = `
      ${!isLocal ? `<button class="btn btn-danger" id="hBtnDeleteHost" style="margin-right: auto;">🗑 Remove</button>` : ''}
      <button class="btn btn-secondary" id="hBtnEditHost">✏️ Edit Policy & Share</button>
      ${!isLocal && !isOnline ? `<button class="btn btn-primary" id="hBtnReconnectHost" style="background: #10b981; border-color: #059669; color: #fff; font-weight: 600;">🔄 Reconnect SSH Tunnel</button>` : ''}
      ${!isLocal && isOnline ? `<button class="btn btn-primary" id="hBtnUpdateHost" style="background: #06b6d4; border-color: #0891b2; color: #090a0f; font-weight: 600;">⬆ Update ackbard</button>` : ''}
      <button class="btn btn-secondary" id="hBtnPurgeHost">🔄 Safe Purge</button>
      <button class="btn btn-secondary" onclick="document.getElementById('modalOverlay').style.display='none'">Done</button>
    `;

    showModal(`Server Inspector: ${h.name}`, body, footer);

    const editBtn = document.getElementById('hBtnEditHost');
    if (editBtn) {
      editBtn.addEventListener('click', () => {
        showEditHostModal({ ...h, policy_tags: policyTags, routing_weight: routingWeight, detected_capabilities: detectedCaps });
      });
    }

    const reconnectBtn = document.getElementById('hBtnReconnectHost');
    if (reconnectBtn) {
      reconnectBtn.addEventListener('click', () => {
        handleReconnectHost(h);
      });
    }

    const updateBtn = document.getElementById('hBtnUpdateHost');
    if (updateBtn) {
      updateBtn.addEventListener('click', () => {
        handleUpdateHost(h);
      });
    }

    const purgeBtn = document.getElementById('hBtnPurgeHost');
    if (purgeBtn) {
      purgeBtn.addEventListener('click', async () => {
        if (confirm(`Safe Purge & Rescan on ${h.name}? Refresh live sessions from disk while strictly preserving groups.`)) {
          await fetch(`${baseUrl}/v1/maintenance/purge`, { method: 'POST' });
          await fetchSessions();
          showHostSummaryModal(h);
        }
      });
    }

    const delBtn = document.getElementById('hBtnDeleteHost');
    if (delBtn) {
      delBtn.addEventListener('click', async () => {
        if (confirm(`Remove remote host registration "${h.name}"?`)) {
          await fetch(`/v1/hosts?name=${encodeURIComponent(h.name)}`, { method: 'DELETE' });
          await fetchHosts();
          await fetchSessions();
          hideModal();
        }
      });
    }
  } catch (err) {
    showModal(`Server Inspector: ${h.name}`, `<div style="color: var(--accent-red); padding: 12px;">Error connecting to host: ${err.message}</div>`, `<button class="btn btn-secondary" onclick="document.getElementById('modalOverlay').style.display='none'">Close</button>`);
  }
}

function showUpdateModal(data = {}) {
  openFleetUpdateModal(data, {
    showModal,
    hideModal,
    showToast: showUploadToast,
    fetchVersion,
    fetchHosts,
    getSnapshot: () => ({
      version: state.version,
      latestVersion: state.latestVersion,
      releaseUrl: state.releaseUrl,
      isHomebrew: state.isHomebrew,
      selfHostName: getSelfHostName(),
      hosts: (state.hosts || []).filter(h => !isLocalHost(h.name))
    })
  });
}

// Sidebar Drag Resizer

export {
  showModal,
  hideModal,
  showProjectDocsModal,
  showSettingsModal,
  showNewSessionModal,
  hideNewSessionModal,
  handleSpawnNewSession,
  openHandoverModal,
  closeHandoverModal,
  submitHandover,
  showNewGroupModal,
  showAddHostModal,
  showHooksDashboardModal,
  showEditHostModal,
  showHostSummaryModal,
  showUpdateModal
};
