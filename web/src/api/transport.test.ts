import { afterEach, expect, test, vi } from 'vitest';
import { APIUnavailable, createTransport } from './transport';

afterEach(() => vi.unstubAllGlobals());

function setup() {
  const observer = { epoch: vi.fn(() => 0), suspectOutage: vi.fn() };
  const fetch = vi.fn<typeof globalThis.fetch>();
  vi.stubGlobal('fetch', fetch);
  return { observer, fetch, send: createTransport(observer) };
}
const request = (signal?: AbortSignal) => new Request('https://library.test/api/v1/test', { signal });

test('gateway errors suggest a session probe without consuming an operation response or probing recursively', async () => {
  const { observer, fetch, send } = setup();
  for (const status of [401, 500, 503]) {
    const response = new Response('original response', { status });
    fetch.mockResolvedValueOnce(response);
    expect(await send(request())).toBe(response);
    expect(response.bodyUsed).toBe(false);
    expect(observer.suspectOutage).toHaveBeenCalledTimes(status === 503 ? 1 : 0);
  }
  fetch.mockResolvedValueOnce(new Response(null, { status: 503 }));
  await expect(send(request(), 'session-probe')).rejects.toBeInstanceOf(APIUnavailable);
  expect(observer.suspectOutage).toHaveBeenCalledOnce();
});

test('a broken JSON body suggests an outage on deadline but preserves caller cancellation', async () => {
  const { observer, fetch, send } = setup();
  for (const reason of [new DOMException('Cancelled', 'AbortError'), new DOMException('Expired', 'TimeoutError')]) {
    const controller = new AbortController();
    const stream = new ReadableStream({
      pull(stream) {
        controller.abort(reason);
        stream.error(new TypeError('Connection reset'));
      },
    });
    fetch.mockResolvedValueOnce(new Response(stream, { headers: { 'Content-Type': 'application/json' } }));
    const result = send(request(controller.signal), 'operation', 'json');
    if (reason.name === 'AbortError') {
      await expect(result).rejects.toBe(reason);
      expect(observer.suspectOutage).not.toHaveBeenCalled();
    } else {
      await expect(result).rejects.toBeInstanceOf(APIUnavailable);
      expect(observer.suspectOutage).toHaveBeenCalledOnce();
    }
  }
});

test('only a network failure from the current identity can trigger a probe', async () => {
  const { observer, fetch, send } = setup();
  fetch.mockRejectedValue(new TypeError('Connection reset'));
  await expect(send(request())).rejects.toBeInstanceOf(APIUnavailable);
  expect(observer.suspectOutage).toHaveBeenCalledOnce();
  observer.suspectOutage.mockClear();
  const stale = send(request());
  observer.epoch.mockReturnValue(1);
  await expect(stale).rejects.toBeInstanceOf(APIUnavailable);
  expect(observer.suspectOutage).not.toHaveBeenCalled();
});
