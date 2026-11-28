import { afterEach, expect, test, vi } from 'vitest';
import { OfflineShellError, WorkerCoordinator } from '../../worker-client';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

test('shell preparation failure stays local to Save to Device; a failed background update recovers on retry', async () => {
  const root = 'https://reader.example/';
  const update = vi.fn().mockRejectedValueOnce(new Error('offline')).mockRejectedValueOnce(new Error('offline'));
  const getRegistration = vi.fn(async () => ({ scope: root, installing: { scriptURL: `${root}sw.js` }, update }));
  vi.stubEnv('DEV', false);
  vi.stubGlobal('location', { href: `${root}app/` });
  vi.stubGlobal('navigator', { onLine: true, serviceWorker: { getRegistration } });
  const changed = vi.fn();
  const worker = new WorkerCoordinator(changed);

  await expect(worker.ensureOfflineShell(new AbortController().signal)).rejects.toBeInstanceOf(OfflineShellError);
  expect(worker.error).toBeNull();
  expect(changed).not.toHaveBeenCalled();
  await worker.connect();
  expect(worker.error).toContain('You can still read online');
  await worker.connect();
  expect(worker.error).toBeNull();
  expect(changed).toHaveBeenCalledTimes(2);
  expect(getRegistration).toHaveBeenCalledWith(root);
});
