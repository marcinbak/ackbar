import test from 'node:test';
import assert from 'node:assert/strict';
import {
  mergeSessionUpdate,
  hasMeaningfulSessionChange,
  createSessionUpdateBatcher
} from './sse-batch.js';

test('createSessionUpdateBatcher coalesces burst updates for same and multiple sessions into one frame flush', () => {
  const scheduled = [];
  const flushes = [];
  const batcher = createSessionUpdateBatcher({
    scheduleFrame: (cb) => scheduled.push(cb),
    onFlush: (batch) => flushes.push(batch)
  });

  batcher.enqueue({ id: 's1', state: 'working', activity: 'Step 1' });
  batcher.enqueue({ id: 's2', state: 'idle', activity: 'Ready' });
  batcher.enqueue({ id: 's1', state: 'idle', activity: 'Step 2' });

  assert.equal(scheduled.length, 1);
  assert.equal(batcher.size(), 2);

  scheduled.shift()();

  assert.equal(flushes.length, 1);
  assert.equal(flushes[0].length, 2);
  assert.deepEqual(
    flushes[0].map((s) => [s.id, s.state, s.activity]),
    [
      ['s1', 'idle', 'Step 2'],
      ['s2', 'idle', 'Ready']
    ]
  );
  assert.equal(batcher.size(), 0);
});

test('createSessionUpdateBatcher deletePending drops queued session before flush', () => {
  const scheduled = [];
  const flushes = [];
  const batcher = createSessionUpdateBatcher({
    scheduleFrame: (cb) => scheduled.push(cb),
    onFlush: (batch) => flushes.push(batch)
  });

  batcher.enqueue({ id: 's1', state: 'working' });
  batcher.enqueue({ id: 's2', state: 'idle' });
  batcher.deletePending('s1');

  scheduled.shift()();

  assert.equal(flushes.length, 1);
  assert.deepEqual(flushes[0].map((s) => s.id), ['s2']);
});

test('hasMeaningfulSessionChange ignores metadata_updated_at and updated_at timestamp-only updates', () => {
  const existing = {
    id: 's1',
    name: 'My Session',
    state: 'idle',
    activity: '',
    model: 'claude-sonnet',
    effort: 'medium',
    resolved_model: 'claude-sonnet-4',
    running_subagents: 0,
    metadata_updated_at: '2026-12-07T00:00:00Z',
    updated_at: '2026-12-07T00:00:00Z'
  };

  const timestampOnly = mergeSessionUpdate(existing, {
    id: 's1',
    name: 'My Session',
    state: 'idle',
    activity: '',
    model: 'claude-sonnet',
    effort: 'medium',
    resolved_model: 'claude-sonnet-4',
    running_subagents: 0,
    metadata_updated_at: '2026-12-07T00:05:00Z',
    updated_at: '2026-12-07T00:05:00Z'
  });
  assert.equal(hasMeaningfulSessionChange(existing, timestampOnly), false);

  const stateChanged = mergeSessionUpdate(existing, {
    id: 's1',
    name: 'My Session',
    state: 'working',
    activity: 'Running tests',
    model: 'claude-sonnet',
    effort: 'medium',
    resolved_model: 'claude-sonnet-4',
    running_subagents: 1,
    metadata_updated_at: '2026-12-07T00:06:00Z'
  });
  assert.equal(hasMeaningfulSessionChange(existing, stateChanged), true);
  assert.equal(hasMeaningfulSessionChange(null, stateChanged), true);
});

test('mergeSessionUpdate resets omitted Go omitempty fields and detects clearing as a meaningful change', () => {
  const existing = {
    id: 's1',
    name: 'My Session',
    host: 'macmini',
    hostUrl: 'https://macmini.example',
    state: 3,
    is_unread: true,
    is_done: true,
    blocked: { kind: 'question', reason: 'Need input' },
    extra_dirs: ['/tmp/extra'],
    context_pct: 42
  };

  const clearedPayload = {
    id: 's1',
    name: 'My Session',
    host: 'macmini',
    state: 3,
    running_subagents: 0
  };

  const merged = mergeSessionUpdate(existing, clearedPayload);
  assert.equal(merged.is_unread, false);
  assert.equal(merged.is_done, false);
  assert.equal(merged.blocked, null);
  assert.equal(merged.extra_dirs, null);
  assert.equal(merged.context_pct, 0);
  assert.equal(merged.hostUrl, 'https://macmini.example');
  assert.equal(hasMeaningfulSessionChange(existing, merged), true);
});

test('hasMeaningfulSessionChange treats undefined optional fields from fetchSessions as zero values', () => {
  const fetchedSession = {
    id: 's1',
    name: 'My Session',
    host: 'macmini',
    hostUrl: '',
    state: 3,
    running_subagents: 0,
    metadata_updated_at: '2026-12-07T00:00:00Z'
  };

  const metadataOnlyPayload = {
    id: 's1',
    name: 'My Session',
    host: 'macmini',
    state: 3,
    running_subagents: 0,
    metadata_updated_at: '2026-12-07T00:05:00Z',
    updated_at: '2026-12-07T00:05:00Z'
  };

  const merged = mergeSessionUpdate(fetchedSession, metadataOnlyPayload);
  assert.equal(hasMeaningfulSessionChange(fetchedSession, merged), false);
});

test('createSessionUpdateBatcher clear() discards queued updates before flush', () => {
  const scheduled = [];
  const flushes = [];
  const batcher = createSessionUpdateBatcher({
    scheduleFrame: (cb) => scheduled.push(cb),
    onFlush: (batch) => flushes.push(batch)
  });

  batcher.enqueue({ id: 's1', state: 1 });
  batcher.enqueue({ id: 's2', state: 3 });
  assert.equal(batcher.size(), 2);

  batcher.clear();
  assert.equal(batcher.size(), 0);

  scheduled.shift()();
  assert.equal(flushes.length, 0);
});

test('createSessionUpdateBatcher clearUpTo drops pre-boundary entries and preserves in-flight entries', () => {
  const scheduled = [];
  const flushes = [];
  const batcher = createSessionUpdateBatcher({
    scheduleFrame: (cb) => scheduled.push(cb),
    onFlush: (batch) => flushes.push(batch)
  });

  batcher.enqueue({ id: 's1', state: 1 });
  batcher.enqueue({ id: 's2', state: 1 });
  const boundarySeq = batcher.getSequence();

  // Arrives while fetchSessions() is in flight: updates s1 and adds s3.
  batcher.enqueue({ id: 's1', state: 3 });
  batcher.enqueue({ id: 's3', state: 2 });

  batcher.clearUpTo(boundarySeq);
  assert.equal(batcher.size(), 2);

  scheduled.shift()();
  assert.equal(flushes.length, 1);
  assert.deepEqual(
    flushes[0].map((s) => [s.id, s.state]),
    [
      ['s1', 3],
      ['s3', 2]
    ]
  );
});

test('mergeSessionUpdate propagates and clears resolved_effort via omitempty defaults', () => {
  const initial = mergeSessionUpdate(null, {
    id: 's-eff',
    agent: 'claude-code',
    resolved_effort: 'xhigh'
  });
  assert.equal(initial.resolved_effort, 'xhigh');

  const cleared = mergeSessionUpdate(initial, {
    id: 's-eff',
    agent: 'claude-code'
  });
  assert.equal(cleared.resolved_effort, '');
  assert.equal(hasMeaningfulSessionChange(initial, cleared), true);
});
