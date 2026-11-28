import { expect, test } from 'vitest';
import { matchesShell, shellPaths } from './app-routes';

test('shell routing serves concrete nested pages but not the client catch-all or encoded separators', () => {
  const pages = new Set(shellPaths());
  for (const path of [
    '/',
    '/library/matcher',
    '/admin/library/',
    '/insights/activity',
    '/read/server/',
    '/read/local',
  ]) {
    expect(matchesShell(pages, path), path).toBe(true);
  }
  for (const path of ['/api/v1/session', '/admin/typo', '/read/other', '/read%2Flocal', '/*']) {
    expect(matchesShell(pages, path), path).toBe(false);
  }
});
