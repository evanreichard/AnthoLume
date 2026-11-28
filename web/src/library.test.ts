import { expect, test } from 'vitest';
import { bookPath, combineBooks, matcherReturn, sortBooks } from './library';
import type { StoredBook } from './reading';

const account = { origin: 'https://books.example', userId: 'a', readingGeneration: 'current' };
const previous = { ...account, readingGeneration: 'previous' };
const document = {
  id: 'book',
  title: 'Live title',
  author: 'Writer',
  series: null,
  description: null,
  lang: null,
  file_available: true,
  cover_available: false,
  media_type: 'application/epub+zip',
  file_size_bytes: 100,
};

test('the shelf merges repeated server results with only this generation’s copy, keeping the local ID separate', () => {
  const local: StoredBook = {
    ref: { kind: 'local', localId: document.id },
    title: 'Local title',
    author: null,
    cover: null,
    availability: 'available',
    checkpoint: { position: null, fraction: null },
  };
  const cached: StoredBook = {
    ...local,
    lastReadAt: '2026-01-03T00:00:00Z',
    ref: { kind: 'server', account, documentId: document.id },
  };
  const old: StoredBook = { ...cached, ref: { kind: 'server', account: previous, documentId: document.id } };
  const live = { ...document, last_read_at: '2026-01-01T00:00:00Z' };
  const newer = { ...document, id: 'newer', last_read_at: '2026-01-02T00:00:00Z' };
  const merged = sortBooks(combineBooks([local, old, cached], [live, newer, live], account), 'read');
  expect(merged.map((entry) => entry.ref)).toEqual([
    { kind: 'server', account, documentId: 'newer' },
    cached.ref,
    local.ref,
  ]);
  expect(merged[1]).toMatchObject({ title: live.title, stored: cached });
  expect(combineBooks([old], [live], account)[0]?.stored).toBeUndefined();
});

test('matcher navigation resumes only for its original account and generation', () => {
  const state = { account, search: 'q=Public+book&sort=author&dialog=add', pages: 3 };
  expect(matcherReturn(state, account)).toEqual({ ...state, search: 'q=Public+book&sort=author' });
  expect(matcherReturn(state, { ...account, userId: 'b' })).toBeNull();
  expect(matcherReturn(state, previous)).toBeNull();
  expect(matcherReturn({ ...state, account: { ...account, origin: `${account.origin}/` } }, account)).toBeNull();
});

test('reader URLs preserve opaque document IDs and bind them to the initiating account and origin', () => {
  const ref = { kind: 'server' as const, account, documentId: 'literal%2F/slash' };
  expect(bookPath(ref, 'read')).toBe(
    '/read/server?id=literal%252F%2Fslash&account=a&origin=https%3A%2F%2Fbooks.example',
  );
});
