import test from 'node:test';
import assert from 'node:assert/strict';
import {
  filterAndSortNotes,
  splitChecklistItems,
  convertNoteKind,
  reorderChecklistItems,
  generateClientNoteId
} from './notes-logic.js';

test('filterAndSortNotes orders pinned first then updated_at desc and filters by archive/query', () => {
  const sample = [
    { id: '1', title: 'Older', body: 'alpha', pinned: false, archived: false, updated_at: '2026-12-05T01:00:00Z' },
    { id: '2', title: 'Pinned', body: 'beta', pinned: true, archived: false, updated_at: '2026-12-05T00:30:00Z' },
    { id: '3', title: 'Newer', body: 'gamma', pinned: false, archived: false, updated_at: '2026-12-05T02:00:00Z' },
    { id: '4', title: 'Archived', body: 'alpha', pinned: false, archived: true, updated_at: '2026-12-05T03:00:00Z' },
    { id: '5', title: 'Checklist', kind: 'checklist', items: [{ id: 'i1', text: 'macmini tunnel', checked: false }], pinned: false, archived: false, updated_at: '2026-12-05T01:30:00Z' }
  ];

  const active = filterAndSortNotes(sample, { archived: false });
  assert.deepEqual(active.map(n => n.id), ['2', '3', '5', '1']);

  const archived = filterAndSortNotes(sample, { archived: true });
  assert.deepEqual(archived.map(n => n.id), ['4']);

  const matchedItem = filterAndSortNotes(sample, { archived: false, query: 'TUNNEL' });
  assert.deepEqual(matchedItem.map(n => n.id), ['5']);
});

test('splitChecklistItems separates open and completed items', () => {
  const { open, completed } = splitChecklistItems([
    { id: 'a', text: 'One', checked: false },
    { id: 'b', text: 'Two', checked: true },
    { id: 'c', text: 'Three', checked: false }
  ]);
  assert.deepEqual(open.map(i => i.id), ['a', 'c']);
  assert.deepEqual(completed.map(i => i.id), ['b']);
});

test('convertNoteKind converts text to checklist and back', () => {
  const textNote = { id: 'n1', title: 'T', kind: 'text', body: 'First\n\nSecond', items: [] };
  const asList = convertNoteKind(textNote, 'checklist');
  assert.equal(asList.kind, 'checklist');
  assert.equal(asList.items.length, 2);
  assert.equal(asList.items[0].text, 'First');
  assert.equal(asList.items[1].text, 'Second');

  const backToText = convertNoteKind(asList, 'text');
  assert.equal(backToText.kind, 'text');
  assert.equal(backToText.body, 'First\nSecond');
  assert.equal(backToText.items.length, 0);
});

test('reorderChecklistItems moves item and normalizes order', () => {
  const items = [
    { id: 'a', text: 'A', order: 0 },
    { id: 'b', text: 'B', order: 1 },
    { id: 'c', text: 'C', order: 2 }
  ];
  const moved = reorderChecklistItems(items, 2, 0);
  assert.deepEqual(moved.map(i => `${i.id}:${i.order}`), ['c:0', 'a:1', 'b:2']);
});

test('generateClientNoteId returns UUIDv4 format', () => {
  const id = generateClientNoteId();
  assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i);
});

test('filterAndSortNotes filters by workspaceId when provided', () => {
  const sample = [
    { id: '1', title: 'Personal note', workspace_id: 'ws_personal', pinned: false, archived: false, updated_at: '2026-12-05T01:00:00Z' },
    { id: '2', title: 'Work note', workspace_id: 'ws_work', pinned: true, archived: false, updated_at: '2026-12-05T02:00:00Z' },
    { id: '3', title: 'Unassigned note', workspace_id: '', pinned: false, archived: false, updated_at: '2026-12-05T03:00:00Z' },
    { id: '4', title: 'Archived work', workspace_id: 'ws_work', pinned: false, archived: true, updated_at: '2026-12-05T04:00:00Z' }
  ];

  const personal = filterAndSortNotes(sample, { archived: false, workspaceId: 'ws_personal' });
  assert.deepEqual(personal.map(n => n.id), ['1']);

  const work = filterAndSortNotes(sample, { archived: false, workspaceId: 'ws_work' });
  assert.deepEqual(work.map(n => n.id), ['2']);

  const workArchived = filterAndSortNotes(sample, { archived: true, workspaceId: 'ws_work' });
  assert.deepEqual(workArchived.map(n => n.id), ['4']);

  const allActive = filterAndSortNotes(sample, { archived: false, workspaceId: '' });
  assert.deepEqual(allActive.map(n => n.id), ['2', '3', '1']);
});
