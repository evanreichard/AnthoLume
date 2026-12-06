import type { ShelfmarkBook, ShelfmarkRelease } from '../src/api/shelfmark';
import { test, expect, register } from './fixtures';

const book: ShelfmarkBook = {
  provider: 'hardcover',
  id: '69589',
  title: 'The Time Machine',
  author: 'H. G. Wells',
  description: '',
  year: 1895,
  has_cover: false,
  request_count: 0,
};
const recommended: ShelfmarkRelease = {
  key: 'best',
  source: 'indexer',
  title: 'H. G. Wells - The Time Machine [EPUB]',
  format: 'epub',
  size: '',
  language: 'en',
  indexer: '',
  selection: 'best-selection',
};
const other = { ...recommended, key: 'other', title: 'Other listing', selection: 'other-selection' };

test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

test('Request Books explains a recommendation without submitting, then queues the chosen release and shows it in history', async ({
  page,
  server,
}) => {
  const saved: ShelfmarkRelease = {
    ...recommended,
    selection: undefined,
    request: { username: 'request-reader', requested_at: '2026-01-02T12:00:00Z', state: 'queued' },
  };
  const submissions: unknown[] = [];
  await page.route('**/api/v1/shelfmark/settings', (route) =>
    route.fulfill({ json: { enabled: true, configured: true, sources: null } }),
  );
  await page.route('**/api/v1/shelfmark/search?*', (route) => route.fulfill({ json: [book] }));
  await page.route('**/api/v1/shelfmark/releases?*', (route) =>
    route.fulfill({
      json: {
        releases: [recommended, other],
        partial: false,
        recommendation: { release_key: recommended.key, basis: 'isbn' },
      },
    }),
  );
  await page.route('**/api/v1/shelfmark/requests**', (route) => {
    const request = route.request();
    if (request.method() === 'POST') {
      submissions.push(request.postDataJSON());
      return route.fulfill({ json: { release: saved, request_count: 1 } });
    }
    if (!submissions.length) return route.fulfill({ json: [] });
    const history = new URL(request.url()).pathname.endsWith('/releases');
    return route.fulfill({ json: history ? [saved] : [{ ...book, request_count: 1 }] });
  });
  await register(page, server.origin, 'request-reader');
  await page.getByRole('link', { name: 'Request', exact: true }).tap();
  await page.getByRole('searchbox', { name: 'Search Books to Request' }).fill(book.title);
  await page.getByRole('button', { name: 'Search Books', exact: true }).tap();
  await page
    .getByRole('group', { name: 'Search Results' })
    .getByRole('button', { name: /The Time Machine/ })
    .tap();

  const dialog = page.getByRole('dialog', { name: book.title });
  const first = dialog.getByRole('region', { name: 'Ebook Releases' }).getByRole('listitem').first();
  await expect(first).toContainText(recommended.title);
  const badge = first.getByRole('button', { name: 'Recommended', exact: true });
  await expect(badge).toHaveAccessibleDescription('ISBN match');
  await badge.tap();
  const tooltip = dialog.getByRole('tooltip');
  await expect(tooltip).toHaveText('ISBN match');
  const { y } = (await dialog.boundingBox())!;
  await page.touchscreen.tap(195, y / 2);
  await expect(tooltip).toBeHidden();
  await expect(dialog).toBeVisible();
  expect(submissions).toEqual([]);
  await first.getByRole('button', { name: `Download ${recommended.title}`, exact: true }).tap();
  await expect(dialog.getByRole('button', { name: `Queued ${recommended.title}`, exact: true })).toBeDisabled();
  expect(submissions).toEqual([
    { provider: book.provider, id: book.id, release_key: recommended.key, selection: recommended.selection },
  ]);

  await dialog.getByRole('button', { name: 'Close Dialog' }).tap();
  await page.getByRole('button', { name: 'History', exact: true }).tap();
  await page
    .getByRole('region', { name: 'Request History' })
    .getByRole('button', { name: /The Time Machine/ })
    .tap();
  const history = dialog.getByRole('region', { name: 'Requested Releases' });
  await expect(history.getByRole('listitem')).toContainText(recommended.title);
  await expect(history.getByText('Recommended', { exact: true })).toHaveCount(0);
});
