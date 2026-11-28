import { test as base, expect, type Page } from '@playwright/test';
import { spawn, execFileSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import JSZip from 'jszip';

const root = fileURLToPath(new URL('../../', import.meta.url));
const password = 'synthetic-public-password';

async function epub(): Promise<Buffer> {
  const zip = new JSZip();
  zip.file('mimetype', 'application/epub+zip', { compression: 'STORE' });
  zip.file(
    'META-INF/container.xml',
    '<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>',
  );
  zip.file(
    'OEBPS/content.opf',
    '<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" unique-identifier="uid" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="uid">urn:uuid:381c001a-5672-4664-8fed-4b7d601fd8cf</dc:identifier><dc:title>Server public book</dc:title><dc:creator>Public Author</dc:creator><dc:language>en</dc:language><meta property="dcterms:modified">2026-01-01T00:00:00Z</meta></metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/><item id="nav" href="nav.xhtml" properties="nav" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="chapter"/></spine></package>',
  );
  zip.file(
    'OEBPS/nav.xhtml',
    '<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Contents</title></head><body><nav epub:type="toc"><ol><li><a href="chapter.xhtml">Public chapter</a></li><li><a href="chapter.xhtml#river">The river crossing</a></li></ol></nav></body></html>',
  );
  const text = Array.from(
    { length: 70 },
    (_, i) =>
      `${i === 35 ? '<h2 id="river">The river crossing</h2>' : ''}<p>Paragraph ${i + 1}. ${'The light fell across the open pages. '.repeat(18)}</p>`,
  ).join('');
  zip.file(
    'OEBPS/chapter.xhtml',
    `<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>Public chapter</title></head><body><h1>Public chapter</h1>${text}</body></html>`,
  );
  return zip.generateAsync({ type: 'nodebuffer', compression: 'DEFLATE' });
}

export const test = base.extend<{ server: { origin: string; data: string } }, { serverBinary: string }>({
  serverBinary: [
    // oxlint-disable-next-line no-empty-pattern -- Playwright requires destructuring even without dependencies.
    async ({}, provide) => {
      const dir = await mkdtemp(join(tmpdir(), 'antholume-router-'));
      const binary = join(dir, 'server');
      try {
        execFileSync(process.env.GO_BINARY || 'go', ['build', '-mod=readonly', '-o', binary, './web/tests/server'], {
          cwd: root,
          env: { ...process.env, GOTOOLCHAIN: 'local' },
          timeout: 180_000,
          stdio: 'pipe',
        });
        await provide(binary);
      } finally {
        await rm(dir, { recursive: true, force: true });
      }
    },
    { scope: 'worker', timeout: 240_000 },
  ],
  server: async ({ serverBinary }, provide, testInfo) => {
    const data = await mkdtemp(join(tmpdir(), 'antholume-browser-'));
    try {
      await mkdir(join(data, 'documents'));
      await writeFile(join(data, 'documents/public.epub'), await epub());
      const child = spawn(serverBinary, ['--root', root, '--data', data], {
        cwd: root,
        stdio: ['ignore', 'pipe', 'pipe'],
      });
      let stdout = '';
      let stderr = '';
      child.stdout.on('data', (chunk) => (stdout += chunk));
      child.stderr.on('data', (chunk) => (stderr += chunk));
      child.on('error', (error) => (stderr += String(error)));
      const exited = new Promise<string | number | null>((resolve) =>
        child.once('close', (code, signal) => resolve(code ?? signal)),
      );
      const announced = () => /^\{"origin":"(http:\/\/127\.0\.0\.1:\d+)"\}$/m.exec(stdout)?.[1];
      let status;
      try {
        await expect.poll(announced, { timeout: 20_000 }).toBeDefined();
        const origin = announced()!;
        await provide({ origin, data });
      } finally {
        child.kill('SIGTERM');
        const timer = setTimeout(() => child.kill('SIGKILL'), 8000);
        status = await exited.finally(() => clearTimeout(timer));
        await writeFile(testInfo.outputPath('server.log'), stdout + stderr);
      }
      expect(status, stderr).toBe(0);
    } finally {
      await rm(data, { recursive: true, force: true });
    }
  },
});

export { expect };
export async function register(page: Page, origin: string, username: string) {
  await page.goto(`${origin}/register`);
  await page.getByLabel('Username', { exact: true }).fill(username);
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Create Account', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Public book 01', exact: true })).toBeVisible();
}

export async function signIn(page: Page, origin: string, username: string) {
  await page.goto(`${origin}/login`);
  await page.getByLabel('Username', { exact: true }).fill(username);
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign In', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Library', exact: true })).toBeVisible();
}
