import type { ShelfmarkRelease } from '../src/api/shelfmark';
import { test, expect, register } from './fixtures';

const release: ShelfmarkRelease = {
  key: 'time-machine-epub',
  source: 'indexer',
  title: 'H. G. Wells - The Time Machine [EPUB]',
  format: 'epub',
  size: '1.2 MB',
  language: 'en',
  indexer: '',
  selection: 'time-machine-selection',
};

const shelf = {
  books: [
    { id: '100', title: 'Pride and Prejudice', author: 'Jane Austen', library_document_ids: ['book_001'] },
    { id: '69589', title: 'The Time Machine', author: 'H. G. Wells', library_document_ids: [] },
    {
      id: '200',
      title: 'A Room of One’s Own',
      author: 'Virginia Woolf',
      library_document_ids: ['book_002', 'book_003'],
    },
  ],
  next_offset: null,
};

const viewports = [
  { name: 'mobile', width: 390, height: 844 },
  { name: 'narrow', width: 320, height: 740 },
  { name: 'desktop', width: 1440, height: 1000 },
];

test('Hardcover shelf links library books and requests the exact book inline without losing the shelf', async ({
  page,
  server,
}, testInfo) => {
  const submissions: unknown[] = [];
  let finishRequest!: () => void;
  const requestGate = new Promise<void>((resolve) => (finishRequest = resolve));
  const saved = {
    ...release,
    selection: undefined,
    request: { username: 'shelf-reader', requested_at: '2026-01-02T12:00:00Z', state: 'queued' },
  };
  await page.route('**/api/v1/me/hardcover', (route) =>
    route.fulfill({ json: { enabled: true, username: 'shelf-reader', reconnect_required: false } }),
  );
  await page.route('**/api/v1/me/hardcover/shelf?*', (route) => route.fulfill({ json: shelf }));
  await page.route('**/api/v1/shelfmark/settings', (route) =>
    route.fulfill({ json: { enabled: true, configured: true, sources: null } }),
  );
  await page.route('**/api/v1/shelfmark/releases?*', (route) => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('provider')).toBe('hardcover');
    expect(query.get('id')).toBe('69589');
    return route.fulfill({ json: { releases: [release], partial: false } });
  });
  await page.route('**/api/v1/shelfmark/requests', async (route) => {
    submissions.push(route.request().postDataJSON());
    await requestGate;
    return route.fulfill({ json: { release: saved, request_count: 1 } });
  });
  await register(page, server.origin, 'shelf-reader');
  await page.goto(`${server.origin}/settings`);
  const connection = page.getByRole('button', { name: 'Hardcover', exact: true });
  await connection.click();
  const list = page.getByRole('dialog', { name: 'Want to Read', exact: true });
  const library = list.getByRole('link', { name: 'Open Pride and Prejudice in Library', exact: true });
  await expect(library).toContainText('In Library');
  const libraryURL = new URL((await library.getAttribute('href'))!, server.origin);
  expect(libraryURL.pathname).toBe('/books/server');
  expect(libraryURL.searchParams.get('id')).toBe('book_001');
  await expect(list.getByRole('button', { name: 'Request Pride and Prejudice' })).toHaveCount(0);
  const request = list.getByRole('button', { name: 'Request The Time Machine', exact: true });
  const picker = page.getByRole('dialog', { name: 'The Time Machine', exact: true });
  for (const viewport of viewports) {
    await page.setViewportSize(viewport);
    await expect(request).toBeVisible();
    await expect(library).toBeVisible();
    const title = await request.getByText('The Time Machine', { exact: true }).boundingBox();
    const pill = await request.getByText('Request', { exact: true }).boundingBox();
    expect(pill!.x).toBeGreaterThanOrEqual(title!.x + title!.width);
    const libraryPill = (await library.getByText('In Library', { exact: true }).boundingBox())!;
    expect(Math.abs(libraryPill.x + libraryPill.width - pill!.x - pill!.width)).toBeLessThan(1);
    expect((await list.boundingBox())!.height).toBeLessThan(500);
    const row = (await request.boundingBox())!;
    expect(row.x + row.width).toBeLessThanOrEqual(viewport.width);
    await list.getByRole('heading', { name: 'Want to Read', exact: true }).click();
    await page.mouse.move(0, 0);
    await page.screenshot({ path: testInfo.outputPath(`hardcover-shelf-${viewport.name}.png`) });
    await request.getByText('The Time Machine', { exact: true }).click();
    await expect(picker.getByRole('button', { name: `Download ${release.title}`, exact: true })).toBeEnabled();
    expect(submissions).toEqual([]);
    await page.screenshot({ path: testInfo.outputPath(`hardcover-picker-${viewport.name}.png`) });
    await page.keyboard.press('Escape');
    await expect(picker).toHaveCount(0);
    await expect(request).toBeFocused();
  }
  await request.click();
  await picker.getByRole('button', { name: `Download ${release.title}`, exact: true }).click();
  try {
    await expect.poll(() => submissions.length).toBe(1);
    await expect(picker.getByRole('button', { name: 'Close Dialog', exact: true })).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(picker).toBeVisible();
    await expect(picker.getByRole('button', { name: `Queueing… ${release.title}`, exact: true })).toBeDisabled();
  } finally {
    finishRequest();
  }
  const queued = picker.getByRole('button', { name: `Queued ${release.title}`, exact: true });
  await expect(queued).toBeDisabled();
  expect(submissions).toEqual([
    { provider: 'hardcover', id: '69589', release_key: release.key, selection: release.selection },
  ]);
  await page.screenshot({ path: testInfo.outputPath('hardcover-queued-desktop.png') });
  await picker.getByRole('button', { name: 'Close Dialog', exact: true }).click();
  await expect(request).toBeFocused();
  await request.click();
  await expect(queued).toBeDisabled();
  await picker.getByRole('button', { name: 'Close Dialog', exact: true }).click();
  const copies = list.getByRole('button', { name: 'Open A Room of One’s Own in Library', exact: true });
  await copies.click();
  const chooser = page.getByRole('dialog', { name: 'A Room of One’s Own', exact: true });
  for (const [index, id] of ['book_002', 'book_003'].entries()) {
    const link = chooser.getByRole('link', { name: `Library Copy ${index + 1}`, exact: true });
    expect(new URL((await link.getAttribute('href'))!, server.origin).searchParams.get('id')).toBe(id);
  }
  await page.keyboard.press('Escape');
  await expect(copies).toBeFocused();
  await library.click();
  await expect(page).toHaveURL(libraryURL.toString());
  await expect(page.getByRole('heading', { name: 'Public book 01', exact: true })).toBeVisible();
});

test('A long Hardcover shelf stays scrollable with library links when requests are disabled', async ({
  page,
  server,
}) => {
  await page.route('**/api/v1/me/hardcover', (route) =>
    route.fulfill({ json: { enabled: true, username: 'shelf-reader', reconnect_required: false } }),
  );
  await page.route('**/api/v1/me/hardcover/shelf?*', (route) =>
    route.fulfill({
      json: {
        ...shelf,
        books: [
          ...shelf.books,
          ...Array.from({ length: 22 }, (_, index) => ({
            id: String(1000 + index),
            title: `Shelf Book ${index + 1}`,
            author: 'Public Author',
            library_document_ids: [],
          })),
        ],
      },
    }),
  );
  await page.route('**/api/v1/shelfmark/settings', (route) =>
    route.fulfill({ json: { enabled: false, configured: false, sources: null } }),
  );
  await register(page, server.origin, 'shelf-reader');
  await page.goto(`${server.origin}/settings`);
  await page.getByRole('button', { name: 'Hardcover', exact: true }).click();
  const list = page.getByRole('dialog', { name: 'Want to Read', exact: true });
  await expect(list.getByRole('link', { name: 'Open Pride and Prejudice in Library', exact: true })).toBeVisible();
  await expect(list.getByRole('button', { name: /^Request / })).toHaveCount(0);
  const heading = list.getByRole('heading', { name: 'Want to Read', exact: true });
  const headingTop = (await heading.boundingBox())!.y;
  const last = list.getByRole('button', { name: 'Shelf Book 22', exact: true });
  await expect(last).toBeDisabled();
  await last.scrollIntoViewIfNeeded();
  await expect(last).toBeInViewport();
  expect((await heading.boundingBox())!.y).toBe(headingTop);
  await expect(list.getByRole('button', { name: 'Disconnect', exact: true })).toBeInViewport();
  await list.getByRole('button', { name: 'Close Dialog', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Hardcover', exact: true })).toBeFocused();
});
