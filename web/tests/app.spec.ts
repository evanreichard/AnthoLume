import { test, expect, register } from './fixtures';

test('the library recovers from a paging failure, sorts at compact widths and renders imported descriptions as text', async ({
  page,
  server,
}) => {
  await register(page, server.origin, 'library-reader');
  const book = (number: string) => page.getByRole('heading', { name: `Public book ${number}`, exact: true });
  await expect(book('25')).toHaveCount(0);
  await page.route(
    (url) => url.pathname === '/api/v1/documents' && url.searchParams.get('page') === '2',
    (route) => route.fulfill({ status: 500 }),
    { times: 1 },
  );
  await page.getByRole('button', { name: 'Load More Shared Books' }).scrollIntoViewIfNeeded();
  const retry = page.getByRole('button', { name: 'Retry Loading Shared Books' });
  await expect(retry).toBeEnabled();
  await expect(book('24')).toBeAttached();
  await retry.click();
  await expect(
    page.getByRole('article').filter({ has: page.getByRole('heading', { name: /^Public book \d+$/ }) }),
  ).toHaveCount(30);

  const sort = page.getByRole('button', { name: 'Sort Books' });
  const options = page.getByRole('group', { name: 'Sort Books', exact: true });
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await sort.click();
    const authorSort = options.getByRole('button', { name: 'Author A–Z' });
    await authorSort.click();
    await expect(page).toHaveURL(/sort=author$/);
    await expect(sort).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }

  await page.goto(`${server.origin}/library?q=Public+book+01`);
  await expect(page.getByRole('article')).toHaveCount(1);
  await book('01').click();
  await expect(page.getByText('<script>window.__untrusted = true</script>', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => '__untrusted' in window)).toBe(false);
  await page.getByRole('main').getByRole('link', { name: 'Library', exact: true }).click();
  await expect(page).toHaveURL(/q=Public\+book\+01/);
});
