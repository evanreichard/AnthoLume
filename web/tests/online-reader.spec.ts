import { expect, register, test } from './fixtures';
import { pendingIds, receipts } from './storage';

test('online progress replays after a failed save, and Resume restores the authored position from the cached EPUB', async ({
  page,
  server,
}) => {
  const user = 'online-reader';
  const progress = '**/api/v1/me/reading-progress';
  const file = '**/api/v1/documents/book_001/file';
  await register(page, server.origin, user);
  await page.getByRole('heading', { name: 'Public book 01', exact: true }).click();
  const original = page.waitForResponse(file);
  await page.getByRole('link', { name: 'Read', exact: true }).click();
  expect((await original).status()).toBe(200);
  const chapter = page.frameLocator('iframe').first();
  await expect(chapter.getByRole('heading', { name: 'Public chapter' })).toBeInViewport();
  const target = 'The river crossing';
  const heading = chapter.getByRole('heading', { name: target });
  await expect(heading).toBeAttached();
  await expect(heading).not.toBeInViewport();

  await page.route(progress, (route) => route.abort());
  const failed = page.waitForEvent('requestfailed', (request) => request.url().endsWith('/me/reading-progress'));
  await page.keyboard.press('c');
  await page.getByRole('button', { name: 'Contents', exact: true }).click();
  await page.getByRole('navigation', { name: 'Chapters' }).getByRole('button', { name: target }).click();
  const event = (await failed).postDataJSON();
  expect(event.position).toBe('/body/DocFragment[1]/body/h2[1]');
  await expect(heading).toBeInViewport({ ratio: 0.5 });
  await expect.poll(() => pendingIds(page)).toEqual([event.event_id]);
  expect(receipts(server.data, user)).toEqual([]);

  const replayed = page.waitForResponse((response) => response.url().endsWith('/me/reading-progress') && response.ok());
  await page.unroute(progress);
  await page.goto(`${server.origin}/library`);
  expect((await replayed).request().postDataJSON()).toEqual(event);
  expect(receipts(server.data, user)).toEqual([
    { event_id: event.event_id, kind: 'progress', status: 200, revision: '1' },
  ]);
  await expect.poll(() => pendingIds(page)).toEqual([]);

  const cached = page.waitForResponse(file);
  await page.getByRole('region', { name: 'Continue reading' }).getByRole('link', { name: 'Resume' }).click();
  expect((await cached).status()).toBe(304);
  await expect(heading).toBeInViewport({ ratio: 0.5 });
});
