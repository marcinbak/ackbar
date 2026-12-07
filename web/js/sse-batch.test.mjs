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
