import { expect, test } from 'vitest';
import { ChapterPolicy } from '../../chapter-policy';
import { ArchiveReader, blobSource } from '../../source';
import type { BookManifest } from '../../book-manifest';

test('repeated EPUB assets reuse their dependency edge; too many distinct edges hit the metadata budget', () => {
  const roles: [string, string][] = Array.from({ length: 10000 }, (_, n) => [`i${n}.png`, 'image/png']);
  const manifest: BookManifest = {
    version: 2,
    integrity: { sha256: '', protocolHash: '', digests: [] },
    index: { entries: [], expanded: 0 },
    opf: 'package.opf',
    spine: [],
    navigation: [],
    roles,
    documents: {},
    dependencies: [],
    staticDependencies: [],
    images: {},
    pixels: {},
    title: null,
    author: null,
  };
  const policy = new ChapterPolicy(new ArchiveReader(blobSource(new Blob(['x'])), manifest.index), manifest);
  const entry = `${'c'.repeat(500)}.xhtml`;
  for (let i = 0; i < 20000; i++) policy.assetReference('i0.png', entry, 'image', false);
  expect(policy.dependencies.get(entry)?.size).toBe(1);
  expect(() => {
    for (const [asset] of roles) policy.assetReference(asset, entry, 'image', false);
  }).toThrow('metadata budget');
  expect(policy.dependencies.get(entry)?.size).toBeGreaterThan(1000);
  policy.dispose();
});
