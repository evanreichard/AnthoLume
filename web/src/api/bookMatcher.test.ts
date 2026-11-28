import { afterEach, expect, test, vi } from 'vitest';
import { matcherLookupRequest, readMatcherResults } from './bookMatcher';
import { InvalidResponse } from './validate';

const candidate = {
  work_id: 'OL1W',
  title: '雪 Café',
  author: '夏目',
  url: 'https://openlibrary.org/works/OL1W',
  edition_id: 'OL2M',
  isbn: '9780765391193',
};
const first = { document_id: 'a', candidates: [candidate] };
const empty = { document_id: 'b', candidates: [] };
const line = (value: unknown) => JSON.stringify(value) + '\n';
const signal = new AbortController().signal;

afterEach(() => vi.unstubAllGlobals());

async function matcherAPI() {
  const account = { origin: 'https://books.example', userId: 'reader', readingGeneration: 'generation' };
  const fetch = vi.fn<typeof globalThis.fetch>();
  vi.stubGlobal('window', { location: { origin: account.origin } });
  vi.stubGlobal('fetch', fetch);
  const { createAPI } = await import('./client');
  let epoch = 0;
  const api = createAPI({
    epoch: () => epoch,
    token: () => 'csrf',
    changed: vi.fn(),
    expired: vi.fn(),
    suspectOutage: vi.fn(),
    assert(initiating, startEpoch) {
      if (initiating !== account || startEpoch !== epoch) throw new DOMException('Account changed', 'AbortError');
    },
  });
  return { account, api, fetch, switchSession: () => epoch++ };
}

test('streams outcomes as they complete, including multibyte text split across chunks', async () => {
  const { readable, writable } = new TransformStream<Uint8Array>();
  const writer = writable.getWriter();
  const received = vi.fn();
  const reading = readMatcherResults(readable, ['a', 'b', 'c'], signal, received);
  for (const byte of new TextEncoder().encode(line(empty) + line(first))) await writer.write(Uint8Array.of(byte));
  await vi.waitFor(() => expect(received.mock.calls).toEqual([[empty], [first]]));
  const error = { document_id: 'c', error: 'rate_limited' };
  await writer.write(new TextEncoder().encode(line(error)));
  await writer.close();
  await reading;
  expect(received.mock.calls).toEqual([[empty], [first], [error]]);
});

test('rejects duplicate request IDs and streams with duplicate, foreign, missing or malformed results', async () => {
  expect(() => matcherLookupRequest('openlibrary', ['a', 'a'])).toThrow(TypeError);
  for (const badTail of [
    line(first),
    line({ ...empty, document_id: 'other' }),
    '',
    JSON.stringify(empty),
    line({ document_id: 'b', candidates: [{ ...candidate, url: 'javascript:void(0)' }] }),
  ]) {
    const receive = vi.fn();
    const stream = new Response(line(first) + badTail).body!;
    await expect(readMatcherResults(stream, ['a', 'b'], signal, receive)).rejects.toBeInstanceOf(InvalidResponse);
    expect(receive).toHaveBeenCalledExactlyOnceWith(first);
  }
});

test('aborting an idle lookup cancels the stream without delivering results', async () => {
  const controller = new AbortController();
  const cancel = vi.fn();
  const receive = vi.fn();
  const reading = readMatcherResults(new ReadableStream({ cancel }), ['a'], controller.signal, receive);
  controller.abort();
  await expect(reading).rejects.toBe(controller.signal.reason);
  expect(cancel).toHaveBeenCalledOnce();
  expect(receive).not.toHaveBeenCalled();
});

test('authenticated lookups send CSRF and account identity and stop delivering outcomes when the session changes', async () => {
  const { account, api, fetch, switchSession } = await matcherAPI();
  fetch.mockResolvedValueOnce(
    new Response(line(first) + line(empty), {
      headers: { 'Content-Type': 'application/x-ndjson' },
    }),
  );
  const receive = vi.fn(switchSession);
  await expect(api.matcherLookups(account, 'openlibrary', ['a', 'b'], signal, receive)).rejects.toMatchObject({
    name: 'AbortError',
  });
  expect(receive).toHaveBeenCalledExactlyOnceWith(first);
  const request = fetch.mock.calls[0]?.[0] as Request;
  expect(request).toMatchObject({ method: 'POST', url: `${account.origin}/api/v1/metadata/lookups` });
  expect(request.headers.get('x-antholume-account')).toBe(account.userId);
  expect(request.headers.get('x-antholume-reading-generation')).toBe(account.readingGeneration);
  expect(request.headers.get('x-csrf-token')).toBe('csrf');
  expect(await request.json()).toEqual({ provider: 'openlibrary', document_ids: ['a', 'b'] });
});

test('confirming a metadata update sends the selected edition; linking alone does not', async () => {
  const { account, api, fetch } = await matcherAPI();
  const { work_id, edition_id, isbn } = candidate;
  fetch.mockResolvedValueOnce(Response.json({ changed_fields: ['author', 'cover'] }));
  fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
  await expect(api.putMatcherLink(account, 'book', 'openlibrary', candidate, 'fill_missing')).resolves.toEqual({
    changed_fields: ['author', 'cover'],
  });
  await expect(api.putMatcherLink(account, 'book', 'openlibrary', candidate)).resolves.toBeNull();
  const [update, link] = fetch.mock.calls.map(([request]) => request as Request);
  expect(update).toMatchObject({ method: 'PUT', url: `${account.origin}/api/v1/documents/book/matches/openlibrary` });
  expect(await update!.json()).toEqual({ work_id, metadata_mode: 'fill_missing', edition_id, isbn });
  expect(await link!.json()).toEqual({ work_id });
});
