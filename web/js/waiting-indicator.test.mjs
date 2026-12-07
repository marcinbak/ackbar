import test from 'node:test';
import assert from 'node:assert/strict';

globalThis.window = {
  location: { origin: 'http://localhost:7777', protocol: 'http:', host: 'localhost:7777' },
  addEventListener: () => {},
  matchMedia: () => ({ matches: false, addEventListener: () => {} }),
};
globalThis.document = {
  getElementById: () => null,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: () => {},
  createElement: () => ({
    style: {},
    classList: { add: () => {}, remove: () => {}, toggle: () => {}, contains: () => false },
    setAttribute: () => {},
    appendChild: () => {},
    addEventListener: () => {},
  }),
};
globalThis.localStorage = {
  getItem: () => null,
  setItem: () => {},
  removeItem: () => {},
};

const {
  isSessionWaiting,
  getStateText,
  getStateRawEmoji,
  getStateEmoji,
} = await import('./utils.js');
const { state } = await import('./state.js');
const { isSessionDone } = await import('./tree.js');
const { onSessionUpdated } = await import('./chat.js');

test('isSessionWaiting detects idle sessions with active background tasks', () => {
  assert.equal(isSessionWaiting({ state: 3, running_subagents: 2 }), true);
  assert.equal(isSessionWaiting({ state: 'idle', running_subagents: 1 }), true);
  assert.equal(isSessionWaiting({ state: 3, running_subagents: 0 }), false);
  assert.equal(isSessionWaiting({ state: 1, running_subagents: 2 }), false);
  assert.equal(isSessionWaiting({ state: 2, running_subagents: 2 }), false);
  assert.equal(isSessionWaiting({ state: 4, running_subagents: 2 }), false);
  assert.equal(isSessionWaiting(null), false);
});

test('getStateText, getStateRawEmoji, and getStateEmoji render Waiting for idle + bg > 0 and Ended for state 4', () => {
  const waitingSess = { state: 3, running_subagents: 2 };
  assert.equal(getStateText(waitingSess), 'Waiting');
  assert.equal(getStateRawEmoji(waitingSess), '⏳');
  const waitingHtml = getStateEmoji(waitingSess);
  assert.ok(waitingHtml.includes('state-waiting-pulse'), waitingHtml);
  assert.ok(waitingHtml.includes('Waiting on 2 background task(s) / subagent(s)'), waitingHtml);
  assert.ok(waitingHtml.includes('⏳'), waitingHtml);

  const idleSess = { state: 3, running_subagents: 0 };
  assert.equal(getStateText(idleSess), 'Idle');
  assert.equal(getStateRawEmoji(idleSess), '✅');

  const endedWithBg = { state: 4, running_subagents: 2 };
  assert.equal(getStateText(endedWithBg), 'Ended');
  assert.equal(getStateRawEmoji(endedWithBg), '⏹️');
  assert.ok(getStateEmoji(endedWithBg).includes('Ended'), getStateEmoji(endedWithBg));
});

test('isSessionDone never auto-completes waiting sessions', () => {
  state.settings = { auto_done_enabled: 'true', auto_done_hours: '1' };
  const oldTs = new Date(Date.now() - 48 * 3600 * 1000).toISOString();
  const waitingOld = { state: 3, running_subagents: 1, last_event_at: oldTs };
  const idleOld = { state: 3, running_subagents: 0, last_event_at: oldTs };

  assert.equal(isSessionDone(waitingOld), false);
  assert.equal(isSessionDone(idleOld), true);
});

test('onSessionUpdated sets chatStatusBadge to Waiting when idle with background tasks', () => {
  const badge = { textContent: '' };
  const tabObj = {
    id: 'tab-wait-1',
    session: { id: 'sess-wait-1', state: 3, running_subagents: 0 },
    chatStatusBadge: badge,
    runningSubagents: [],
  };
  state.openTabs = new Map([['tab-wait-1', tabObj]]);

  onSessionUpdated({ id: 'sess-wait-1', state: 3, running_subagents: 2 });
  assert.equal(badge.textContent, '⏳ Waiting (2 background)');

  onSessionUpdated({ id: 'sess-wait-1', state: 3, running_subagents: 0 });
  assert.equal(badge.textContent, '🟢 Ready');

  // Regression: omitted running_subagents in SSE payload must normalize to 0 and clear stale waiting state.
  onSessionUpdated({ id: 'sess-wait-1', state: 3, running_subagents: 2 });
  tabObj.runningSubagents = [{ id: 'bg-1', name: 'bg', state: 'running' }];
  assert.equal(badge.textContent, '⏳ Waiting (2 background)');

  onSessionUpdated({ id: 'sess-wait-1', state: 3 });
  assert.equal(tabObj.session.running_subagents, 0);
  assert.deepEqual(tabObj.runningSubagents, []);
  assert.equal(badge.textContent, '🟢 Ready');

  state.openTabs.clear();
});
