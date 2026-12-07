import test from 'node:test';
import assert from 'node:assert/strict';
import {
  createSessionHistory,
  initSessionHistory,
  recordSessionVisit,
  removeSessionFromHistory,
  migrateSessionHistoryId,
  runWithoutHistoryRecording,
  resetSessionHistory,
} from './session-history.js';

function createMockBrowser(initialUrl = 'http://127.0.0.1:7777/') {
  const stack = [{ state: null, title: '', url: initialUrl }];
  let index = 0;
  const listeners = new Map();
  const replaceCalls = [];
  const pushCalls = [];
  const backCalls = [];
  const forwardCalls = [];

  const windowObj = {
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(event) {
      const set = listeners.get(event.type);
      if (!set) return;
      for (const fn of Array.from(set)) {
        fn(event);
      }
    },
    listenerCount(type) {
      return listeners.get(type)?.size || 0;
    },
  };

  function firePopState() {
    windowObj.dispatchEvent({ type: 'popstate', state: stack[index].state });
  }

  const historyObj = {
    get state() {
      return stack[index].state;
    },
    get length() {
      return stack.length;
    },
    replaceState(state, title, url) {
      replaceCalls.push({ state, title, url });
      stack[index] = {
        state,
        title: title ?? '',
        url: url !== undefined ? url : stack[index].url,
      };
    },
    pushState(state, title, url) {
      pushCalls.push({ state, title, url });
      stack.splice(index + 1);
      stack.push({
        state,
        title: title ?? '',
        url: url !== undefined ? url : stack[index].url,
      });
      index = stack.length - 1;
    },
    back() {
      backCalls.push(index);
      if (index > 0) {
        index -= 1;
        firePopState();
      }
    },
    forward() {
      forwardCalls.push(index);
      if (index < stack.length - 1) {
        index += 1;
        firePopState();
      }
    },
  };

  return {
    windowObj,
    historyObj,
    stack,
    replaceCalls,
    pushCalls,
    backCalls,
    forwardCalls,
    getIndex: () => index,
    getCurrentUrl: () => stack[index].url,
  };
}

test('initial visit uses replaceState, subsequent visits use pushState, URL is never modified', () => {
  const browser = createMockBrowser('http://127.0.0.1:7777/app');
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
  });

  nav.record({ id: 's1', native_id: 'n1' }, 'ws1');
  const token = nav.getState().navToken;
  assert.ok(token);
  assert.equal(browser.replaceCalls.length, 1);
  assert.equal(browser.pushCalls.length, 0);
  assert.deepEqual(browser.replaceCalls[0].state, { ackbarNav: true, navToken: token, entryId: 1 });
  assert.equal(browser.replaceCalls[0].url, undefined);
  assert.equal(browser.getCurrentUrl(), 'http://127.0.0.1:7777/app');

  nav.record({ id: 's2' }, 'ws1');
  assert.equal(browser.replaceCalls.length, 1);
  assert.equal(browser.pushCalls.length, 1);
  assert.deepEqual(browser.pushCalls[0].state, { ackbarNav: true, navToken: token, entryId: 2 });
  assert.equal(browser.pushCalls[0].url, undefined);
  assert.equal(browser.getCurrentUrl(), 'http://127.0.0.1:7777/app');
  assert.equal(browser.stack.length, 2);

  nav.record({ id: 's3' }, 'ws2', { replace: true });
  assert.equal(browser.replaceCalls.length, 2);
  assert.equal(browser.stack.length, 2);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's3']);
});

test('consecutive duplicate visits are deduped', () => {
  const browser = createMockBrowser();
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');

  assert.equal(browser.replaceCalls.length, 1);
  assert.equal(browser.pushCalls.length, 1);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's2']);
});

test('navigating back then visiting a new session truncates forward branch', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's3' }, 'ws1');

  browser.historyObj.back();
  assert.deepEqual(visited, ['s2']);
  assert.equal(nav.getState().cursor, 1);

  nav.record({ id: 's4' }, 'ws1');
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's2', 's4']);
  assert.equal(nav.getState().cursor, 2);
  assert.equal(browser.stack.length, 3);

  browser.historyObj.forward();
  assert.deepEqual(visited, ['s2']);
});

test('caps entries at maxEntries (default 20) and bounces back at oldest retained entry', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      return true;
    },
  });

  for (let i = 1; i <= 22; i++) {
    nav.record({ id: `s${i}` }, 'ws1');
  }

  const state = nav.getState();
  assert.equal(state.entries.length, 20);
  assert.equal(state.entries[0].sessionId, 's3');
  assert.equal(state.entries[19].sessionId, 's22');

  for (let i = 0; i < 19; i++) {
    browser.historyObj.back();
  }
  assert.equal(visited[visited.length - 1], 's3');
  assert.equal(nav.getState().cursor, 0);

  // One more back enters evicted entry s2 (entryId 2), which must bounce forward to s3.
  browser.historyObj.back();
  assert.equal(visited[visited.length - 1], 's3');
  assert.equal(nav.getState().cursor, 0);
  assert.deepEqual(browser.historyObj.state, {
    ackbarNav: true,
    navToken: nav.getState().navToken,
    entryId: 3,
  });
});

test('deleted middle entry is skipped transparently on both Back and Forward', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2', native_id: 'nat2' }, 'ws1');
  nav.record({ id: 's3' }, 'ws1');

  nav.removeSession('s2', 'nat2');
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's3']);
  assert.equal(nav.getState().cursor, 1);

  browser.historyObj.back();
  assert.deepEqual(visited, ['s1']);
  assert.equal(nav.getState().cursor, 0);

  browser.historyObj.forward();
  assert.deepEqual(visited, ['s1', 's3']);
  assert.equal(nav.getState().cursor, 1);
});

test('deleting bridging entry collapses newly adjacent duplicates keeping higher entryId', () => {
  const browser = createMockBrowser();
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's3' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');

  nav.removeSession('s3');
  const st = nav.getState();
  assert.deepEqual(st.entries.map(e => ({ id: e.sessionId, eid: e.entryId })), [
    { id: 's1', eid: 1 },
    { id: 's2', eid: 4 },
  ]);
  assert.equal(st.cursor, 1);

  nav.removeSession('s1');
  nav.removeSession('s2');
  assert.equal(nav.getState().entries.length, 0);
  assert.equal(nav.getState().cursor, -1);
});

test('migrateSessionId rewrites matching IDs and collapses consecutive duplicates', () => {
  const browser = createMockBrowser();
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
  });

  nav.record({ id: 'tmp-1' }, 'ws1');
  nav.record({ id: 'real-1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');

  nav.migrateSessionId('tmp-1', 'real-1', 'ws2');
  const st = nav.getState();
  assert.deepEqual(st.entries, [
    { entryId: 2, sessionId: 'real-1', nativeId: '', workspaceId: 'ws1' },
    { entryId: 3, sessionId: 's2', nativeId: '', workspaceId: 'ws1' },
  ]);
  assert.equal(st.cursor, 1);

  nav.migrateSessionId('s2', 's2-new', 'ws3');
  assert.deepEqual(nav.getState().entries[1], {
    entryId: 3,
    sessionId: 's2-new',
    nativeId: '',
    workspaceId: 'ws3',
  });
});

test('re-entrancy guard prevents record() inside onNavigate from corrupting forward stack', () => {
  const browser = createMockBrowser();
  let nav;
  const visited = [];
  nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      // Simulate activateTab() calling record() synchronously while navigating.
      nav.record({ id: entry.sessionId }, entry.workspaceId);
      nav.record({ id: 'unexpected-push' }, 'ws1');
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');

  browser.historyObj.back();
  assert.deepEqual(visited, ['s1']);
  assert.equal(browser.stack.length, 2);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's2']);

  browser.historyObj.forward();
  assert.deepEqual(visited, ['s1', 's2']);
});

test('onNavigate returning false removes stale entry and skips or bounces cleanly', () => {
  const browser = createMockBrowser();
  const available = new Set(['s1', 's3']);
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      if (!available.has(entry.sessionId)) return false;
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's3' }, 'ws1');

  // Back from s3 hits missing s2, removes it, and skips to s1.
  browser.historyObj.back();
  assert.deepEqual(visited, ['s1']);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's3']);

  // Now delete s1 too and test bounce back to s3 when navigating back past oldest.
  available.delete('s1');
  browser.historyObj.forward();
  assert.deepEqual(visited, ['s1', 's3']);

  browser.historyObj.back();
  assert.deepEqual(visited, ['s1', 's3', 's3']);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s3']);

  // If the last remaining entry is also missing, terminates cleanly without infinite loop.
  available.delete('s3');
  nav.record({ id: 's4' }, 'ws1');
  available.add('s4');
  available.delete('s4');
  browser.historyObj.back();
  assert.equal(nav.getState().entries.length, 0);
  assert.equal(nav.getState().cursor, -1);
});

test('runWithoutHistoryRecording suppresses recording including nested calls and errors', () => {
  const browser = createMockBrowser();
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
  });

  nav.runWithoutRecording(() => {
    nav.record({ id: 's1' }, 'ws1');
    nav.runWithoutRecording(() => {
      nav.record({ id: 's2' }, 'ws1');
    });
    nav.record({ id: 's3' }, 'ws1');
  });

  assert.equal(nav.getState().entries.length, 0);
  assert.equal(browser.replaceCalls.length, 0);
  assert.equal(browser.pushCalls.length, 0);

  assert.throws(() => {
    nav.runWithoutRecording(() => {
      throw new Error('boom');
    });
  }, /boom/);

  nav.record({ id: 's4' }, 'ws1', { replace: true });
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s4']);
  assert.equal(browser.replaceCalls.length, 1);
});

test('initSessionHistory is idempotent, ignores non-ackbarNav popstate, and resets cleanly', () => {
  const browser = createMockBrowser();
  const visited = [];

  try {
    initSessionHistory({
      windowObj: browser.windowObj,
      historyObj: browser.historyObj,
      onNavigate: (entry) => {
        visited.push(`first:${entry.sessionId}`);
        return true;
      },
    });
    initSessionHistory({
      windowObj: browser.windowObj,
      historyObj: browser.historyObj,
      onNavigate: (entry) => {
        visited.push(`second:${entry.sessionId}`);
        return true;
      },
    });

    assert.equal(browser.windowObj.listenerCount('popstate'), 1);

    runWithoutHistoryRecording(() => {
      recordSessionVisit({ id: 'ignored' }, 'ws1');
    });
    recordSessionVisit({ id: 's1' }, 'ws1', { replace: true });
    recordSessionVisit({ id: 's2', native_id: 'nat2' }, 'ws1');
    recordSessionVisit({ id: 's3' }, 'ws1');

    // Non-ackbarNav popstate should be ignored.
    browser.windowObj.dispatchEvent({ type: 'popstate', state: { other: true } });
    assert.deepEqual(visited, []);

    removeSessionFromHistory('s2', 'nat2');
    migrateSessionHistoryId('s1', 's1-migrated', 'ws9');

    browser.historyObj.back();
    assert.deepEqual(visited, ['second:s1-migrated']);
  } finally {
    resetSessionHistory();
  }

  assert.equal(browser.windowObj.listenerCount('popstate'), 0);
});

test('popstate with stale navToken from a prior load is ignored', () => {
  const browser = createMockBrowser();
  const visited = [];

  const prevNav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(`prev:${entry.sessionId}`);
      return true;
    },
  });
  prevNav.record({ id: 'old-1' }, 'ws1');
  prevNav.record({ id: 'old-2' }, 'ws1');
  const staleState = browser.historyObj.state;
  prevNav.destroy();

  const currNav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(`curr:${entry.sessionId}`);
      return true;
    },
  });
  currNav.record({ id: 'new-1' }, 'ws1');

  browser.windowObj.dispatchEvent({
    type: 'popstate',
    state: { ...staleState, entryId: 1 },
  });

  assert.deepEqual(visited, []);
  assert.equal(currNav.getState().cursor, 0);
  assert.equal(currNav.getState().lastBrowserEntryId, 1);
});

test('re-recording active session after deleting newer entry syncs browser history slot', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's3' }, 'ws1');

  nav.removeSession('s3');
  const synced = nav.record({ id: 's2' }, 'ws1');
  assert.equal(synced, true);
  assert.equal(nav.getState().entries[1].entryId, nav.getState().lastBrowserEntryId);

  browser.historyObj.back();
  assert.deepEqual(visited, ['s1']);
  assert.equal(nav.getState().cursor, 0);
});

test('deleting index-0 current entry leaves cursor at -1 and supports both re-record and forward', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  browser.historyObj.back();
  assert.deepEqual(visited, ['s1']);
  assert.equal(nav.getState().cursor, 0);

  nav.removeSession('s1');
  assert.equal(nav.getState().cursor, -1);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s2']);

  // Activating s2 after deleting s1 truncates forward remnant and allows Back from s3 -> s2.
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's3' }, 'ws1');
  browser.historyObj.back();
  assert.deepEqual(visited, ['s1', 's2']);

  // Second scenario: delete index-0 current entry and press Forward without re-recording s2.
  const browser2 = createMockBrowser();
  const visited2 = [];
  const nav2 = createSessionHistory({
    windowObj: browser2.windowObj,
    historyObj: browser2.historyObj,
    onNavigate: (entry) => {
      visited2.push(entry.sessionId);
      return true;
    },
  });
  nav2.record({ id: 's1' }, 'ws1');
  nav2.record({ id: 's2' }, 'ws1');
  browser2.historyObj.back();
  nav2.removeSession('s1');
  assert.equal(nav2.getState().cursor, -1);

  browser2.historyObj.forward();
  assert.deepEqual(visited2, ['s1', 's2']);
  assert.equal(nav2.getState().cursor, 0);
});

test('collapsing adjacent duplicates preserves cursor entryId when cursor is on earlier duplicate', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');
  nav.record({ id: 's1' }, 'ws1');

  browser.historyObj.back();
  browser.historyObj.back();
  assert.equal(nav.getState().cursor, 0);

  nav.removeSession('s2');
  const st = nav.getState();
  assert.equal(st.entries.length, 1);
  assert.equal(st.entries[0].entryId, 1);
  assert.equal(st.cursor, 0);

  nav.record({ id: 's4' }, 'ws1');
  browser.historyObj.back();
  assert.deepEqual(visited, ['s2', 's1', 's1']);
  assert.equal(nav.getState().cursor, 0);
});

test('migrateSessionId updates nativeId so removing old nativeId does not remove migrated entry', () => {
  const browser = createMockBrowser();
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
  });

  nav.record({ id: 's1', native_id: 'u1' }, 'ws1');
  nav.migrateSessionId('s1', 's2', 'ws1', 'u2');

  nav.removeSession('s1', 'u1');
  const st = nav.getState();
  assert.equal(st.entries.length, 1);
  assert.deepEqual(st.entries[0], {
    entryId: 1,
    sessionId: 's2',
    nativeId: 'u2',
    workspaceId: 'ws1',
  });
});

test('preserves monotonic entryIds and truncates forward slots when forward browser slots exist', () => {
  // Scenario (a): s1 -> s2 -> back() -> removeSession(s1) -> record(s2)
  const browserA = createMockBrowser();
  const visitedA = [];
  const navA = createSessionHistory({
    windowObj: browserA.windowObj,
    historyObj: browserA.historyObj,
    onNavigate: (entry) => {
      visitedA.push(entry.sessionId);
      return true;
    },
  });

  navA.record({ id: 's1' }, 'ws1');
  navA.record({ id: 's2' }, 'ws1');
  browserA.historyObj.back();
  navA.removeSession('s1');
  navA.record({ id: 's2' }, 'ws1');

  assert.equal(browserA.getIndex(), browserA.stack.length - 1);
  assert.deepEqual(browserA.stack.map(item => item.state.entryId), [1, 3]);
  assert.equal(navA.getState().maxBrowserEntryId, 3);

  browserA.historyObj.back();
  assert.equal(visitedA[visitedA.length - 1], 's2');
  assert.equal(browserA.getIndex(), browserA.stack.length - 1);

  // Scenario (b): s1 -> s2 -> s3 -> back() to s2 -> removeSession(s2) -> record(s1)
  const browserB = createMockBrowser();
  const visitedB = [];
  const navB = createSessionHistory({
    windowObj: browserB.windowObj,
    historyObj: browserB.historyObj,
    onNavigate: (entry) => {
      visitedB.push(entry.sessionId);
      return true;
    },
  });

  navB.record({ id: 's1' }, 'ws1');
  navB.record({ id: 's2' }, 'ws1');
  navB.record({ id: 's3' }, 'ws1');
  browserB.historyObj.back();
  navB.removeSession('s2');
  navB.record({ id: 's1' }, 'ws1');

  assert.equal(browserB.getIndex(), browserB.stack.length - 1);
  assert.deepEqual(browserB.stack.map(item => item.state.entryId), [1, 2, 4]);
  assert.deepEqual(navB.getState().entries.map(e => ({ id: e.sessionId, eid: e.entryId })), [
    { id: 's1', eid: 4 },
  ]);
  assert.equal(navB.getState().maxBrowserEntryId, 4);

  browserB.historyObj.forward();
  assert.deepEqual(visitedB, ['s2']);
});

test('failed navigation to closed shell_ tab does not purge live parent session sharing nativeId', () => {
  const browser = createMockBrowser();
  const visited = [];
  const nav = createSessionHistory({
    windowObj: browser.windowObj,
    historyObj: browser.historyObj,
    onNavigate: (entry) => {
      if (entry.sessionId === 'shell_s1') return false;
      visited.push(entry.sessionId);
      return true;
    },
  });

  nav.record({ id: 's1', native_id: 'u1' }, 'ws1');
  nav.record({ id: 'shell_s1', native_id: 'u1' }, 'ws1');
  nav.record({ id: 's2' }, 'ws1');

  browser.historyObj.back();
  assert.deepEqual(visited, ['s1']);
  assert.deepEqual(nav.getState().entries.map(e => e.sessionId), ['s1', 's2']);
  assert.equal(nav.getState().cursor, 0);
});
