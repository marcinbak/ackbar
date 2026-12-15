let fleetRunState = { status: 'idle', steps: [], hostStatuses: {}, completedSteps: 0, totalSteps: 0 };
let lastModalData = {};
let modalOpen = false;
let fleetTickerId = null;
let singleTickerId = null;
let doneExpiryTimerId = null;
let fleetBadgeWasVisible = false;
let uiDeps = {};

const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const pad2 = n => String(n).padStart(2, '0');

export const formatTimerClock = ms => {
  const t = Math.max(0, Math.floor((ms || 0) / 100));
  const s = Math.floor(t / 10);
  return `${Math.floor(s / 60)}:${pad2(s % 60)}.${t % 10}`;
};

export const formatBadgeElapsed = ms => {
  const s = Math.max(0, Math.floor((ms || 0) / 1000));
  return `${Math.floor(s / 60)}:${pad2(s % 60)}`;
};

export const formatStepDuration = ms => {
  const s = Math.max(0, (ms || 0) / 1000);
  return s < 60 ? `${s.toFixed(1)}s` : `${Math.floor(s / 60)}m ${pad2(Math.floor(s % 60))}s`;
};

export const formatUpdateElapsed = formatStepDuration;

export function computeCurrentStepNumber(completedSteps, totalSteps, isDone) {
  if (!totalSteps || totalSteps <= 0) return 0;
  return isDone ? totalSteps : Math.min(totalSteps, Math.max(1, (completedSteps || 0) + 1));
}

export function formatUpdateButtonLabel(runState, latestVer) {
  if (!runState || runState.status === 'idle') return `⚡ Upgrade All Outdated Hosts to v${latestVer || 'latest'}`;
  if (runState.status === 'running') {
    return runState.totalSteps > 0 ? `⏳ Updating ${computeCurrentStepNumber(runState.completedSteps, runState.totalSteps, false)}/${runState.totalSteps}...` : '⏳ Preparing Update...';
  }
  if (runState.status === 'reloading') return '✅ All Hosts Updated! Reloading...';
  if (runState.status === 'error' || (runState.failedCount || 0) > 0) return '⚠️ Retry Failed Hosts';
  if (runState.reloadPending) return `🔄 Reload UI to Apply v${runState.newVersion || latestVer || 'latest'}`;
  if (runState.localDeferred) return '⏳ Restart Scheduled After Active Turn';
  if (runState.remoteDeferred) return '⏳ Remote Daemon(s) Draining';
  return runState.totalSteps > 0 ? `✅ Fleet Updated (${runState.totalSteps}/${runState.totalSteps})` : '✅ Up to Date';
}

function getActiveStepShortLabel(runState) {
  const running = (runState?.steps || []).filter(s => s?.status === 'running');
  const active = running.find(s => s.step_id !== 'preflight') || running[running.length - 1];
  if (!active) return '';
  if (active.step_id === 'restarting_local') return 'restarting';
  if (active.host) return active.host;
  if (active.step_id?.startsWith('compile:')) return active.step_id.slice(8);
  if (active.step_id?.startsWith('download:')) return active.step_id.slice(9);
  return active.step_id === 'preflight' ? 'preflight' : '';
}

function computeRunElapsedMs(runState, nowMs) {
  if (!runState?.startedAtMs) return 0;
  const active = runState.status === 'running' || runState.status === 'reloading';
  if (!active && runState.finalElapsedMs != null) return runState.finalElapsedMs;
  return Math.max(0, (!active && runState.finishedAtMs ? runState.finishedAtMs : nowMs) - runState.startedAtMs);
}

export function formatNavbarUpdateBadge(runState, nowMs = Date.now()) {
  if (!runState || runState.status === 'idle') return { visible: false, text: '', icon: '', isSpinner: false, className: '', action: '' };
  const elapsedMs = computeRunElapsedMs(runState, nowMs);
  if (runState.status === 'running' || runState.status === 'reloading') {
    const n = computeCurrentStepNumber(runState.completedSteps, runState.totalSteps, false);
    const short = getActiveStepShortLabel(runState);
    const text = runState.totalSteps > 0
      ? `Updating ${n}/${runState.totalSteps}${short ? ` · ${short}` : ''} (${formatBadgeElapsed(elapsedMs)})`
      : `Updating... (${formatBadgeElapsed(elapsedMs)})`;
    return { visible: true, text, icon: '', isSpinner: true, className: 'is-updating', action: 'open_modal' };
  }
  if (runState.reloadPending) return { visible: true, text: `Updated to v${runState.newVersion || 'latest'} — Click to Reload`, icon: '↻', isSpinner: false, className: 'is-ready', action: 'reload' };
  if (runState.status === 'error' || (runState.failedCount || 0) > 0) return { visible: true, text: `Update Failed (${runState.failedCount || 1}) — View Log`, icon: '!', isSpinner: false, className: 'is-error', action: 'open_modal' };
  if (runState.status === 'done' && runState.showDoneBadgeUntil && nowMs < runState.showDoneBadgeUntil) {
    return { visible: true, text: `Fleet Updated (${formatStepDuration(elapsedMs)})`, icon: '✓', isSpinner: false, className: 'is-ready', action: 'open_modal' };
  }
  return { visible: false, text: '', icon: '', isSpinner: false, className: '', action: '' };
}

export function parseSSEUpdateChunk(buffer, chunk) {
  const parts = (((buffer || '') + (chunk || '')).replace(/\r\n/g, '\n')).split('\n\n');
  const rest = parts.pop() || '';
  const events = [];
  for (const frame of parts) {
    const lines = frame.split('\n').filter(l => l.startsWith('data:')).map(l => l.slice(5).trimStart());
    if (lines.length) try { events.push(JSON.parse(lines.join('\n'))); } catch (_) {}
  }
  return { events, rest };
}

export function createFleetRunState(targetVersion = '', nowMs = Date.now()) {
  return {
    status: 'running', targetVersion, newVersion: targetVersion, startedAtMs: nowMs,
    finishedAtMs: null, finalElapsedMs: null, completedSteps: 0, totalSteps: 0,
    steps: [], hostStatuses: {}, failedCount: 0, localDeferred: false,
    remoteDeferred: false, restartingLocal: false, reloadPending: false,
    showDoneBadgeUntil: 0, errorMessage: '', result: null
  };
}

export function applyUpdateProgressEvent(runState, event, nowMs = Date.now()) {
  if (!event || typeof event !== 'object') return runState;
  const next = { ...runState, steps: (runState.steps || []).map(s => ({ ...s })), hostStatuses: { ...(runState.hostStatuses || {}) } };
  if (event.total_steps > 0) next.totalSteps = event.total_steps;
  if (typeof event.completed_steps === 'number') next.completedSteps = Math.max(next.completedSteps || 0, event.completed_steps);

  if (event.type === 'step') {
    const id = event.step_id || `${event.phase || 'step'}:${event.host || ''}`;
    const idx = next.steps.findIndex(s => s.step_id === id), prev = idx >= 0 ? next.steps[idx] : null;
    const startedAtMs = prev?.startedAtMs || nowMs;
    const terminal = ['done', 'error', 'up_to_date', 'skipped_offline', 'restart_deferred'].includes(event.status);
    const detail = event.detail ? event.detail : (terminal ? '' : (prev?.detail || ''));
    const entry = {
      step_id: id, phase: event.phase || prev?.phase || '', host: event.host || prev?.host || '',
      label: event.label || prev?.label || id, detail, status: event.status || prev?.status || 'running',
      startedAtMs, elapsedMs: event.step_elapsed_ms > 0 ? event.step_elapsed_ms : Math.max(0, nowMs - startedAtMs)
    };
    if (idx >= 0) next.steps[idx] = entry; else next.steps.push(entry);
    if (id === 'local') next.hostStatuses.__local__ = { status: entry.status, detail, label: entry.label };
    else if (entry.host && entry.phase === 'updating_host') next.hostStatuses[entry.host] = { status: entry.status, detail, label: entry.label };
  } else if (event.type === 'complete') {
    const res = event.result || {}, hostResults = Array.isArray(res.host_results) ? res.host_results : [];
    for (const hr of hostResults) {
      if (hr?.host) next.hostStatuses[hr.host] = { status: hr.status === 'success' || hr.status === 'updated' ? 'done' : hr.status, detail: hr.message || '', label: hr.new_version ? `v${hr.new_version}` : '' };
    }
    const failed = hostResults.filter(h => h?.status === 'error');
    Object.assign(next, { result: res, finishedAtMs: nowMs, finalElapsedMs: event.elapsed_ms > 0 ? event.elapsed_ms : Math.max(0, nowMs - (next.startedAtMs || nowMs)), failedCount: failed.length, localDeferred: Boolean(res.restart_deferred), remoteDeferred: hostResults.some(h => h?.status === 'restart_deferred'), restartingLocal: Boolean(res.restarting_local), newVersion: res.new_version || res.version || next.targetVersion });
    if (failed.length > 0 || res.status === 'error') {
      Object.assign(next, { status: 'error', failedCount: Math.max(1, failed.length), errorMessage: res.message || `${failed.length} host(s) failed to update` });
    } else if (next.restartingLocal) {
      next.status = 'reloading';
    } else {
      Object.assign(next, { status: 'done', showDoneBadgeUntil: nowMs + 6000 });
    }
  } else if (event.type === 'error') {
    Object.assign(next, { status: 'error', errorMessage: event.message || 'Update failed', failedCount: Math.max(1, next.failedCount || 0), finishedAtMs: nowMs, finalElapsedMs: event.elapsed_ms > 0 ? event.elapsed_ms : Math.max(0, nowMs - (next.startedAtMs || nowMs)) });
  }
  return next;
}

export function configureFleetUpdateUI(deps) { if (deps && typeof deps === 'object') uiDeps = { ...uiDeps, ...deps }; }
export function isFleetUpdateBadgeActive() { return formatNavbarUpdateBadge(fleetRunState, Date.now()).visible; }
export function getFleetRunState() { return fleetRunState; }
export function resetFleetRunState() {
  stopFleetTicker();
  if (singleTickerId) { clearInterval(singleTickerId); singleTickerId = null; }
  if (doneExpiryTimerId) { clearTimeout(doneExpiryTimerId); doneExpiryTimerId = null; }
  fleetBadgeWasVisible = false; modalOpen = false; lastModalData = {};
  fleetRunState = { status: 'idle', steps: [], hostStatuses: {}, completedSteps: 0, totalSteps: 0 };
}
export function notifyUpdateModalClosed() {
  modalOpen = false;
  if (singleTickerId) { clearInterval(singleTickerId); singleTickerId = null; }
  syncNavbarUpdateBadge();
}

const isFleetModalMounted = () => typeof document !== 'undefined' && modalOpen && Boolean(document.getElementById('fleetExecRoot')?.isConnected && document.getElementById('modalOverlay')?.style.display !== 'none');

const STEP_ICON_SPECS = {
  running: { className: 'fleet-step-spinner', text: '', ariaHidden: true },
  done: { className: 'fleet-step-icon is-done', text: '✓' },
  up_to_date: { className: 'fleet-step-icon is-done', text: '✓' },
  skipped_offline: { className: 'fleet-step-icon is-muted', text: '○' },
  restart_deferred: { className: 'fleet-step-icon is-warn', text: '⏳' },
  error: { className: 'fleet-step-icon is-error', text: '✗' }
};
const DEFAULT_STEP_ICON_SPEC = { className: 'fleet-step-icon', text: '•' };

const formatStepDurText = (step, nowMs) => {
  const status = step.status || 'running';
  if (status === 'up_to_date' || status === 'skipped_offline') return '';
  const durMs = status === 'running' ? Math.max(0, nowMs - (step.startedAtMs || nowMs)) : (step.elapsedMs || 0);
  return formatStepDuration(durMs);
};

function renderStepRowsHtml(runState, nowMs) {
  return (runState.steps || []).map(step => {
    const status = step.status || 'running';
    const spec = STEP_ICON_SPECS[status] || DEFAULT_STEP_ICON_SPEC;
    const iconHtml = `<span class="${spec.className}"${spec.ariaHidden ? ' aria-hidden="true"' : ''}>${spec.text}</span>`;
    const det = step.detail ? `<span class="fleet-exec-detail">${esc(step.detail)}</span>` : '';
    return `<div class="fleet-exec-step is-${esc(status)}">${iconHtml}<div class="fleet-exec-step-text"><span class="fleet-exec-label">${esc(step.label)}</span>${det}</div><span class="fleet-exec-dur">${esc(formatStepDurText(step, nowMs))}</span></div>`;
  }).join('');
}

function createStepIconEl(status) {
  const spec = STEP_ICON_SPECS[status] || DEFAULT_STEP_ICON_SPEC;
  const el = document.createElement('span');
  el.className = spec.className;
  if (spec.ariaHidden) el.setAttribute('aria-hidden', 'true');
  if (spec.text) el.textContent = spec.text;
  return el;
}

function createStepRowEl(step) {
  const status = step.status || 'running';
  const row = document.createElement('div');
  row.className = `fleet-exec-step is-${status}`;
  row.setAttribute('data-step-id', String(step.step_id || ''));
  row.setAttribute('data-step-status', status);

  const textWrap = document.createElement('div');
  textWrap.className = 'fleet-exec-step-text';
  const labelEl = document.createElement('span');
  labelEl.className = 'fleet-exec-label';
  labelEl.textContent = String(step.label ?? '');
  textWrap.appendChild(labelEl);
  if (step.detail) {
    const detailEl = document.createElement('span');
    detailEl.className = 'fleet-exec-detail';
    detailEl.textContent = String(step.detail);
    textWrap.appendChild(detailEl);
  }

  const durEl = document.createElement('span');
  durEl.className = 'fleet-exec-dur';

  row.appendChild(createStepIconEl(status));
  row.appendChild(textWrap);
  row.appendChild(durEl);
  return row;
}

function updateStepRowEl(row, step, nowMs) {
  const status = step.status || 'running';
  const nextRowClass = `fleet-exec-step is-${status}`;
  if (row.className !== nextRowClass) row.className = nextRowClass;

  // Preserve the spinner DOM node across ticks/detail edits so CSS rotation does not restart.
  if (row.getAttribute('data-step-status') !== status) {
    row.setAttribute('data-step-status', status);
    const oldIcon = row.children[0];
    const nextIcon = createStepIconEl(status);
    if (oldIcon) {
      row.insertBefore(nextIcon, oldIcon);
      row.removeChild(oldIcon);
    } else {
      row.appendChild(nextIcon);
    }
  }

  const textWrap = row.children[1];
  if (textWrap) {
    const labelEl = textWrap.children[0];
    const nextLabel = String(step.label ?? '');
    if (labelEl && labelEl.textContent !== nextLabel) labelEl.textContent = nextLabel;

    const detailEl = textWrap.children[1];
    if (step.detail) {
      const nextDetail = String(step.detail);
      if (detailEl) {
        if (detailEl.textContent !== nextDetail) detailEl.textContent = nextDetail;
      } else {
        const nextDetailEl = document.createElement('span');
        nextDetailEl.className = 'fleet-exec-detail';
        nextDetailEl.textContent = nextDetail;
        textWrap.appendChild(nextDetailEl);
      }
    } else if (detailEl) {
      textWrap.removeChild(detailEl);
    }
  }

  const durEl = row.children[2];
  if (durEl) {
    const nextDur = formatStepDurText(step, nowMs);
    if (durEl.textContent !== nextDur) durEl.textContent = nextDur;
  }
}

function syncStepRowsDOM(listEl, runState, nowMs) {
  const steps = runState.steps || [];
  if (typeof document.createElement !== 'function' || typeof listEl.appendChild !== 'function') {
    const sig = JSON.stringify(steps.map(s => [s.step_id || '', s.status || '', s.label || '', s.detail || '']));
    const prevSig = listEl.getAttribute?.('data-step-sig');
    if (prevSig !== sig || !listEl.innerHTML) {
      listEl.setAttribute?.('data-step-sig', sig);
      listEl.innerHTML = renderStepRowsHtml(runState, nowMs);
    }
    return;
  }

  const wantedIds = new Set(steps.map(s => String(s.step_id || '')));
  const existingById = new Map();
  for (const child of Array.from(listEl.children || [])) {
    const sid = child.getAttribute?.('data-step-id');
    if (sid != null && wantedIds.has(sid) && !existingById.has(sid)) existingById.set(sid, child);
    else listEl.removeChild(child);
  }

  for (let i = 0; i < steps.length; i++) {
    const step = steps[i];
    const sid = String(step.step_id || '');
    let row = existingById.get(sid);
    if (row) existingById.delete(sid);
    else row = createStepRowEl(step);
    updateStepRowEl(row, step, nowMs);

    const currentAtI = (listEl.children || [])[i];
    if (currentAtI !== row) {
      if (currentAtI) listEl.insertBefore(row, currentAtI);
      else listEl.appendChild(row);
    }
  }
}

function renderExecLogDOM(listId, timerId, summaryId, runState, active, nowMs) {
  const listEl = document.getElementById(listId), timerEl = document.getElementById(timerId), summaryEl = document.getElementById(summaryId);
  if (timerEl) timerEl.textContent = formatTimerClock(computeRunElapsedMs(runState, nowMs));
  if (listEl) syncStepRowsDOM(listEl, runState, nowMs);
  if (summaryEl) {
    const msg = runState.status === 'error' ? runState.errorMessage : (runState.result?.message || '');
    summaryEl.style.display = msg && !active ? 'block' : 'none';
    if (msg && !active) summaryEl.textContent = msg;
  }
}

function renderHostBadgeHtml(hs, def) {
  if (!hs) return def;
  const map = { running: `<span class="fleet-host-running">⏳ ${esc(hs.detail || 'Updating...')}</span>`, done: `<span class="fleet-host-done">✅ ${esc(hs.label || 'Updated')}</span>`, up_to_date: '<span class="fleet-host-done">✅ Up to date</span>', skipped_offline: '<span class="fleet-host-muted">🔴 Offline (skipped)</span>', restart_deferred: '<span class="fleet-host-warn">⏳ Restart deferred</span>', error: '<span class="fleet-host-err">❌ Failed</span>' };
  return map[hs.status] || def;
}

export function syncNavbarUpdateBadge() {
  if (typeof document === 'undefined') return false;
  const badgeEl = document.getElementById('appVersion');
  if (!badgeEl) return false;
  const iconEl = document.getElementById('appVersionIcon');
  const info = formatNavbarUpdateBadge(fleetRunState, Date.now());
  if (!info.visible) {
    badgeEl.classList.remove('is-updating', 'is-ready', 'is-error');
    badgeEl.setAttribute('aria-busy', 'false');
    if (iconEl) iconEl.classList.remove('is-spinner');
    if (fleetBadgeWasVisible) { fleetBadgeWasVisible = false; uiDeps.onBadgeInactive?.(); }
    return false;
  }
  fleetBadgeWasVisible = true;
  const nextClass = `brand-badge brand-version ${info.className}`.trim();
  if (badgeEl.className !== nextClass) badgeEl.className = nextClass;
  badgeEl.setAttribute('aria-busy', info.isSpinner ? 'true' : 'false');
  if (iconEl) {
    const nextIconClass = info.isSpinner ? 'brand-version-icon is-spinner' : 'brand-version-icon';
    if (iconEl.className !== nextIconClass) iconEl.className = nextIconClass;
    const nextIconText = info.isSpinner ? '' : (info.icon || '');
    if (iconEl.textContent !== nextIconText) iconEl.textContent = nextIconText;
  }
  if (badgeEl.title !== info.text) badgeEl.title = info.text;
  badgeEl.setAttribute('aria-label', info.text);
  badgeEl.onclick = info.action === 'reload' ? () => globalThis.window?.location?.reload?.() : () => openFleetUpdateModal(lastModalData);
  return true;
}

function syncFleetModalDOM() {
  if (!isFleetModalMounted()) return;
  const nowMs = Date.now(), root = document.getElementById('fleetExecRoot'), logBox = document.getElementById('fleetExecLog');
  const countEl = document.getElementById('fleetExecStepCount'), execBtn = document.getElementById('btnExecuteUpdate'), dismissBtn = document.getElementById('btnDismissUpdate');
  const active = fleetRunState.status === 'running' || fleetRunState.status === 'reloading';
  const show = fleetRunState.status !== 'idle' || fleetRunState.steps.length > 0;
  if (logBox) logBox.style.display = show ? 'block' : 'none';
  renderExecLogDOM('fleetExecList', 'fleetExecTimer', 'fleetExecSummary', fleetRunState, active, nowMs);
  if (countEl) {
    countEl.textContent = fleetRunState.totalSteps > 0
      ? `Step ${computeCurrentStepNumber(fleetRunState.completedSteps, fleetRunState.totalSteps, !active && fleetRunState.status === 'done')}/${fleetRunState.totalSteps}`
      : (active ? 'Checking...' : 'Ready');
  }
  root?.querySelectorAll('[data-fleet-host-status]').forEach(span => {
    const key = span.getAttribute('data-fleet-host-status');
    const def = span.getAttribute('data-default-html') || span.innerHTML;
    if (!span.hasAttribute('data-default-html')) span.setAttribute('data-default-html', def);
    const nextHtml = renderHostBadgeHtml(fleetRunState.hostStatuses?.[key], def);
    if (span.innerHTML !== nextHtml) span.innerHTML = nextHtml;
  });
  if (execBtn) {
    execBtn.textContent = formatUpdateButtonLabel(fleetRunState, root?.getAttribute('data-latest-ver') || fleetRunState.targetVersion || 'latest');
    const canAct = fleetRunState.status === 'idle' || (!active && (fleetRunState.reloadPending || fleetRunState.status === 'error' || (fleetRunState.failedCount || 0) > 0));
    execBtn.disabled = !canAct;
  }
  if (dismissBtn) {
    dismissBtn.disabled = false;
    dismissBtn.textContent = active ? 'Run in Background' : (fleetRunState.status === 'idle' ? 'Dismiss' : 'Close');
  }
}

async function fetchSSEStream(url, init, onEvent) {
  const res = await fetch(url, init);
  const ct = res.headers?.get?.('content-type') || '';
  if (!ct.includes('text/event-stream') || !res.body?.getReader) {
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.message || res.statusText || `HTTP ${res.status}`);
    return onEvent({ type: 'complete', result: data });
  }
  const reader = res.body.getReader(), decoder = new TextDecoder();
  let buf = '';
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    const parsed = parseSSEUpdateChunk(buf, decoder.decode(value, { stream: true }));
    buf = parsed.rest;
    parsed.events.forEach(onEvent);
  }
  if (buf.trim()) parseSSEUpdateChunk(`${buf}\n\n`, '').events.forEach(onEvent);
}

async function waitForDaemonReady(expectedVer) {
  const deadline = Date.now() + 10000;
  await new Promise(r => setTimeout(r, 900));
  while (Date.now() < deadline) {
    try {
      const r = await fetch('/v1/version', { cache: 'no-store' });
      if (r.ok) { const d = await r.json(); if (!expectedVer || !d.version || d.version === expectedVer) return true; }
    } catch (_) {}
    await new Promise(r => setTimeout(r, 500));
  }
  return false;
}

const stopFleetTicker = () => { if (fleetTickerId) { clearInterval(fleetTickerId); fleetTickerId = null; } };

async function startFleetUpdate(targetVer) {
  if (fleetRunState.status === 'running' || fleetRunState.status === 'reloading') return;
  if (doneExpiryTimerId) { clearTimeout(doneExpiryTimerId); doneExpiryTimerId = null; }
  fleetRunState = createFleetRunState(targetVer, Date.now());
  stopFleetTicker();
  fleetTickerId = setInterval(() => { syncFleetModalDOM(); syncNavbarUpdateBadge(); }, 100);
  syncFleetModalDOM();
  syncNavbarUpdateBadge();

  try {
    await fetchSSEStream('/v1/update?stream=true', { method: 'POST', headers: { Accept: 'text/event-stream' } }, evt => {
      fleetRunState = applyUpdateProgressEvent(fleetRunState, evt, Date.now());
      syncFleetModalDOM();
      syncNavbarUpdateBadge();
    });
    if (fleetRunState.status === 'running') {
      fleetRunState = applyUpdateProgressEvent(fleetRunState, { type: 'error', message: 'Update stream ended before completion' }, Date.now());
    }
  } catch (err) {
    if (fleetRunState.status !== 'reloading' && fleetRunState.status !== 'done') {
      fleetRunState = applyUpdateProgressEvent(fleetRunState, { type: 'error', message: err.message || 'Connection lost during update' }, Date.now());
    }
  }

  if (fleetRunState.status === 'reloading') {
    const ver = fleetRunState.newVersion || targetVer;
    fleetRunState = applyUpdateProgressEvent(fleetRunState, { type: 'step', step_id: 'restarting_local', phase: 'restarting', label: `Restarting local daemon & waiting for v${ver}...`, status: 'running' }, Date.now());
    syncFleetModalDOM(); syncNavbarUpdateBadge();
    await waitForDaemonReady(ver);
    fleetRunState = applyUpdateProgressEvent(fleetRunState, { type: 'step', step_id: 'restarting_local', phase: 'restarting', label: `Local daemon ready (v${ver})`, status: 'done' }, Date.now());
    Object.assign(fleetRunState, { finishedAtMs: Date.now(), finalElapsedMs: Math.max(0, Date.now() - fleetRunState.startedAtMs) });
    stopFleetTicker();
    if (isFleetModalMounted()) { globalThis.window?.location?.reload?.(); return; }
    Object.assign(fleetRunState, { status: 'done', reloadPending: true, newVersion: ver });
    syncNavbarUpdateBadge();
    uiDeps.showToast?.(`Update to v${ver} ready — click badge to reload UI`, 'info', 5000);
    return;
  }

  stopFleetTicker();
  if (fleetRunState.localDeferred) uiDeps.showToast?.('Update installed — daemon will restart when active turn finishes', 'info', 4000);
  syncFleetModalDOM(); syncNavbarUpdateBadge();
  uiDeps.fetchVersion?.(); uiDeps.fetchHosts?.();
  if (fleetRunState.status === 'done' && fleetRunState.showDoneBadgeUntil > Date.now()) {
    doneExpiryTimerId = setTimeout(() => syncNavbarUpdateBadge(), Math.max(50, fleetRunState.showDoneBadgeUntil - Date.now() + 50));
  }
}

export function openFleetUpdateModal(data = {}, deps = null) {
  if (deps) configureFleetUpdateUI(deps);
  if (data && Object.keys(data).length > 0) lastModalData = data;
  const snap = uiDeps.getSnapshot ? uiDeps.getSnapshot() : {};
  const curVer = snap.version || '...', latestVer = lastModalData.latest_version || snap.latestVersion || curVer || 'latest';
  const rows = [
    { key: '__local__', name: `${snap.selfHostName || 'local'} (local)`, online: true, version: curVer },
    ...(snap.hosts || []).map(h => ({ key: h.name, name: h.name, online: !!h.online, version: h.version || 'unknown' }))
  ];
  const isOutdatedRow = r => r.online && r.version && r.version !== 'online' && r.version !== latestVer;
  const hasOutdated = rows.some(isOutdatedRow);
  const newerRelease = Boolean(fleetRunState.newVersion && latestVer && fleetRunState.newVersion !== latestVer);
  if (fleetRunState.status === 'done' && !fleetRunState.reloadPending && (newerRelease || (!fleetRunState.localDeferred && !fleetRunState.remoteDeferred && hasOutdated))) {
    fleetRunState = { status: 'idle', steps: [], hostStatuses: {}, completedSteps: 0, totalSteps: 0 };
  }
  const releaseUrl = lastModalData.release_url || snap.releaseUrl || `https://github.com/marcinbak/ackbar/releases/tag/v${latestVer}`;
  const methodStr = (lastModalData.is_homebrew ?? snap.isHomebrew) ? 'Homebrew (brew upgrade ackbar)' : 'Prebuilt Binary (~/.local/bin) + SSH Cross-Compile';
  const fleetHtml = rows.map(r => `<div class="fleet-host-row"><strong>${esc(r.name)}</strong><span class="fleet-host-status" data-fleet-host-status="${esc(r.key)}">${!r.online ? '<span class="fleet-host-muted">🔴 Offline (skipped)</span>' : isOutdatedRow(r) ? `<span class="fleet-host-warn">⚡ v${esc(r.version)} ➔ v${esc(latestVer)}</span>` : `<span class="fleet-host-done">✅ v${esc(r.version)} (Up to date)</span>`}</span></div>`).join('');

  uiDeps.showModal?.('⚡ Ackbar Fleet Update', `<div id="fleetExecRoot" data-latest-ver="${esc(latestVer)}" class="fleet-modal-root">
    <div class="fleet-banner-card"><div class="fleet-banner-left"><span class="fleet-banner-icon">⚡</span><div><div class="fleet-banner-title">Fleet Version & Update Manager</div><div class="fleet-banner-sub">Target Release: <code>v${esc(latestVer)}</code></div></div></div><div class="fleet-exec-timer" id="fleetExecTimer">0:00.0</div></div>
    <div class="fleet-host-table">${fleetHtml}</div>
    <div class="fleet-meta-line"><strong>Update Strategy:</strong> <code>${esc(methodStr)}</code></div>
    <div class="fleet-meta-line"><a href="${esc(releaseUrl)}" target="_blank" rel="noopener noreferrer" class="fleet-release-link">🔗 View Release Notes & Artifacts on GitHub</a></div>
    <div id="fleetExecLog" class="fleet-exec-log" style="display: none;"><div class="fleet-exec-header"><span>Execution Log</span><span id="fleetExecStepCount" class="fleet-exec-step-count">Ready</span></div><div id="fleetExecList" class="fleet-exec-list"></div><div id="fleetExecSummary" class="fleet-exec-summary" style="display: none;"></div></div>
  </div>`, `<button class="btn btn-secondary" id="btnDismissUpdate">Dismiss</button><button class="btn btn-primary fleet-upgrade-btn" id="btnExecuteUpdate">⚡ Upgrade All Outdated Hosts to v${esc(latestVer)}</button>`);
  modalOpen = true;
  syncFleetModalDOM();
  document.getElementById('btnDismissUpdate')?.addEventListener('click', () => uiDeps.hideModal?.());
  document.getElementById('btnExecuteUpdate')?.addEventListener('click', () => fleetRunState.reloadPending ? globalThis.window?.location?.reload?.() : startFleetUpdate(latestVer));
}

export async function runSingleHostUpdate(h, deps = null) {
  const d = { ...uiDeps, ...(deps || {}) };
  const snap = d.getSnapshot ? d.getSnapshot() : {};
  if (typeof confirm === 'function' && !confirm(`Upgrade and restart ackbard daemon & hook binaries on "${h.name}" to v${snap.version || 'latest'}?`)) return;

  let runState = createFleetRunState(snap.latestVersion || snap.version || '', Date.now());
  runState.totalSteps = 2;
  d.showModal?.(`Updating ${h.name}`, `<div id="singleHostExecRoot" class="fleet-modal-root"><div class="fleet-exec-log"><div class="fleet-exec-header"><span id="singleHostStepLabel">Updating 1/2 · ${esc(h.name)}</span><span id="singleHostTimer" class="fleet-exec-timer">0:00.0</span></div><div id="singleHostExecList" class="fleet-exec-list"></div><div id="singleHostSummary" class="fleet-exec-summary" style="display: none;"></div></div></div>`, '<button class="btn btn-secondary" id="mBtnBackToDetailsUpdate">Close</button>');
  const initBtn = document.getElementById('mBtnBackToDetailsUpdate');
  if (initBtn) initBtn.onclick = () => d.hideModal?.();

  const renderSingle = () => {
    const active = runState.status === 'running';
    renderExecLogDOM('singleHostExecList', 'singleHostTimer', 'singleHostSummary', runState, active, Date.now());
    const lbl = document.getElementById('singleHostStepLabel');
    if (lbl) {
      const n = computeCurrentStepNumber(runState.completedSteps, runState.totalSteps, runState.status === 'done');
      lbl.textContent = runState.status === 'done' ? `Updated ${h.name} (${n}/${runState.totalSteps})` : runState.status === 'error' ? `Failed updating ${h.name}` : `Updating ${n}/${runState.totalSteps} · ${h.name}`;
    }
  };
  if (singleTickerId) clearInterval(singleTickerId);
  singleTickerId = setInterval(renderSingle, 100);
  renderSingle();

  try {
    await fetchSSEStream('/v1/hosts/update?stream=true', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' }, body: JSON.stringify({ name: h.name }) }, evt => {
      runState = applyUpdateProgressEvent(runState, evt, Date.now());
      renderSingle();
    });
    if (runState.status === 'running') {
      runState = applyUpdateProgressEvent(runState, { type: 'error', message: 'Update stream ended before completion' }, Date.now());
    }
    if (runState.status !== 'error') { await d.fetchHosts?.(); await d.fetchSessions?.(); }
  } catch (err) {
    runState = applyUpdateProgressEvent(runState, { type: 'error', message: err.message }, Date.now());
  } finally {
    if (singleTickerId) { clearInterval(singleTickerId); singleTickerId = null; }
    renderSingle();
    const btn = document.getElementById('mBtnBackToDetailsUpdate');
    if (btn) { btn.textContent = '← Go Back to Details'; btn.onclick = () => d.showHostSummaryModal?.(h); }
  }
}
