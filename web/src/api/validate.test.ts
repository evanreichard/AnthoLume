import { expect, test } from 'vitest';
import { InvalidResponse, isPage, isProblem, isSession, isState, validated } from './validate';

test('session validation requires an immutable account ID, restore generation and CSRF token', () => {
  const user = {
    id: 'reader',
    account_id: 'fe43a87f-48b6-43ef-afda-1ef2654c0844',
    reading_generation: 'a'.repeat(32),
    is_admin: false,
    timezone: 'UTC',
  };
  const session = { user, csrf_token: 'b'.repeat(32), expires_at: '2026-01-01T01:02:03.123456Z' };
  expect(isSession(session)).toBe(true);
  expect(isSession({ ...session, user: { ...user, account_id: user.id } })).toBe(false);
  expect(isSession({ ...session, user: { ...user, reading_generation: undefined } })).toBe(false);
  expect(isSession({ ...session, csrf_token: '' })).toBe(false);
});

test('catalog paging cannot accept repeated books or a non-advancing next page', () => {
  const document = {
    id: 'opaque/id',
    title: 'Book',
    author: null,
    series: null,
    description: null,
    lang: null,
    file_available: true,
    cover_available: false,
    media_type: 'application/epub+zip',
    file_size_bytes: 10,
  };
  const page = { items: [document], total: 2, page: 1, page_size: 24, next_page: 2 };
  expect(isPage(page)).toBe(true);
  expect(isPage({ ...page, next_page: 1 })).toBe(false);
  expect(isPage({ ...page, items: [document, document] })).toBe(false);
});

test('reading state and conflict responses require canonical revisions and finite fractions', () => {
  const state = {
    document_id: 'book',
    revision: '999999999999999999',
    position: '/body/p[1]',
    fraction: 0.2,
    device_id: 'device',
    updated_at: '2026-01-01T00:00:00Z',
  };
  expect(isState(state)).toBe(true);
  expect(isState({ ...state, revision: 1 })).toBe(false);
  expect(isState({ ...state, fraction: Infinity })).toBe(false);

  const problem = {
    type: 'about:blank',
    title: 'Conflict',
    status: 409,
    code: 'progress_conflict',
    detail: 'Refresh state',
    current_revision: '2',
  };
  expect(validated(problem, isProblem)).toEqual(problem);
  expect(() => validated({ ...problem, current_revision: '02' }, isProblem)).toThrow(InvalidResponse);
});
