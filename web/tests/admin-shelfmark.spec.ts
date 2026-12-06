import { DatabaseSync } from 'node:sqlite';
import type { components } from '../src/api/schema.gen';
import { test, expect, register } from './fixtures';

type Settings = components['schemas']['ShelfmarkSettings'];
const available = [
  { name: 'alpha', display_name: 'Alpha Books' },
  { name: 'beta', display_name: 'Beta Books' },
];

test.beforeEach(async ({ page, server }) => {
  await register(page, server.origin, 'source-admin');
  const db = new DatabaseSync(`${server.data}/browser.db`);
  try {
    db.prepare('UPDATE users SET admin=1 WHERE id=?').run('source-admin');
  } finally {
    db.close();
  }
});

test('source choices persist separately from the immediate enable switch', async ({ page, server }, testInfo) => {
  let saved: Settings = { configured: true, enabled: true, sources: null };
  const writes: unknown[] = [];
  await page.route('**/api/v1/shelfmark/settings', (route) => route.fulfill({ json: saved }));
  await page.route('**/api/v1/admin/shelfmark/sources', (route) => route.fulfill({ json: available }));
  await page.route('**/api/v1/admin/shelfmark', (route) => {
    const body = route.request().postDataJSON();
    writes.push(body);
    saved = { ...saved, ...body };
    return route.fulfill({ json: saved });
  });
  await page.goto(`${server.origin}/admin/library`);
  const card = page.getByRole('region', { name: 'Shelfmark', exact: true });
  const alpha = card.getByRole('checkbox', { name: 'Alpha Books', exact: true });
  const beta = card.getByRole('checkbox', { name: 'Beta Books', exact: true });
  const toggle = card.getByRole('switch', { name: 'Enable Shelfmark Requests' });
  const save = card.getByRole('button', { name: 'Save Sources', exact: true });
  await expect(alpha).toBeChecked();
  await expect(beta).toBeChecked();

  await beta.uncheck();
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await beta.click({ trial: true });
    await toggle.click({ trial: true });
    await save.click({ trial: true });
    expect(await card.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);
    await card.screenshot({ path: testInfo.outputPath(`sources-${width}.png`) });
  }

  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  expect(writes).toEqual([{ enabled: false, sources: null }]);
  await expect(beta).not.toBeChecked();
  await expect(save).toBeEnabled();
  await save.click();
  await expect(save).toBeDisabled();
  expect(saved.sources).toEqual(['alpha']);
  await expect(page.getByRole('status').filter({ hasText: 'Sources saved.' })).toBeVisible();

  await page.reload();
  await expect(alpha).toBeChecked();
  await expect(beta).not.toBeChecked();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'true');
  expect(writes.at(-1)).toEqual({ enabled: true, sources: ['alpha'] });
  await alpha.uncheck();
  await expect(card).toContainText('No sources selected.');
  await save.click();
  await expect(save).toBeDisabled();
  expect(saved.sources).toEqual([]);
  await page.reload();
  await expect(alpha).not.toBeChecked();
  await expect(beta).not.toBeChecked();
  await expect(card.getByRole('checkbox', { name: /Use All Enabled Sources/ })).not.toBeChecked();
});

test('unavailable sources survive discovery failures and can be removed without losing a rejected draft', async ({
  page,
  server,
}) => {
  let saved: Settings = { configured: true, enabled: true, sources: ['alpha', 'missing'] };
  let discover = false;
  let rejectSave = true;
  await page.route('**/api/v1/shelfmark/settings', (route) => route.fulfill({ json: saved }));
  await page.route('**/api/v1/admin/shelfmark/sources', (route) =>
    discover
      ? route.fulfill({ json: available })
      : route.fulfill({
          status: 502,
          contentType: 'application/problem+json',
          json: {
            type: 'about:blank',
            status: 502,
            code: 'shelfmark_upstream_error',
            title: 'Bad Gateway',
            detail: 'Discovery unavailable',
          },
        }),
  );
  await page.route('**/api/v1/admin/shelfmark', (route) => {
    if (rejectSave) {
      return route.fulfill({
        status: 400,
        contentType: 'application/problem+json',
        json: {
          type: 'about:blank',
          status: 400,
          code: 'invalid_request',
          title: 'Bad Request',
          detail: 'Could not save sources',
        },
      });
    }
    saved = { ...saved, ...route.request().postDataJSON() };
    return route.fulfill({ json: saved });
  });
  await page.goto(`${server.origin}/admin/library`);
  const card = page.getByRole('region', { name: 'Shelfmark', exact: true });
  await expect(card).toContainText('Couldn’t discover sources.');
  const toggle = card.getByRole('switch', { name: 'Enable Shelfmark Requests' });
  rejectSave = false;
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  expect(saved.sources).toEqual(['alpha', 'missing']);

  discover = true;
  await card.getByRole('button', { name: 'Retry Source Discovery' }).click();
  await expect(card).toContainText('Unavailable in Shelfmark');
  const missing = card.getByRole('checkbox', { name: /missing/ });
  await expect(missing).toBeChecked();
  await missing.uncheck();
  const save = card.getByRole('button', { name: 'Save Sources', exact: true });
  rejectSave = true;
  await save.click();
  await expect(card.getByRole('alert')).toContainText('Could not save sources');
  await expect(missing).not.toBeChecked();
  expect(saved.sources).toEqual(['alpha', 'missing']);
  rejectSave = false;
  await save.click();
  await expect(save).toBeDisabled();
  expect(saved.sources).toEqual(['alpha']);
  await expect(missing).toHaveCount(0);
});
