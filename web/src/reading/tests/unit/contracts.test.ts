import { expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import JSZip from 'jszip';
import { crc32 } from '../../zip-rules';
import { measureActivity } from '../../activity';
import { parseKO } from '../../codec';
import { supportedCSS } from '../../css-policy';
import { requireSafeHTMLStyle } from '../../body-contract';
import { receiptFor, validSubmission, type Submission } from '../../wire';
import { validProblem } from '../../protocol';
import { rasterDimensions } from '../../media-budget';

test('KO paths preserve authored element coordinates but reject selectors', () => {
  expect(parseKO('/body/DocFragment[19]/body/p[2]/text()[1].23')).toEqual({
    spine: 18,
    steps: [{ tag: 'p', index: 2 }],
  });
  expect(() => parseKO('/body/DocFragment[1]/body/p,script')).toThrow();
});

test('forward page turns measure only plausible reading activity', () => {
  const turn = {
    forward: true,
    localOnly: false,
    pageWords: 100,
    totalWords: 10000,
    currentWord: 500,
    pageStartMs: 100000,
    nowMs: 130000,
  };
  expect(measureActivity(turn)).toEqual({ duration: 30, start_time: 100, page: 5, pages: 100 });
  expect(measureActivity({ ...turn, nowMs: 103000 })).toBeUndefined();
  expect(measureActivity({ ...turn, nowMs: 300000 })?.duration).toBe(60);
  expect(measureActivity({ ...turn, localOnly: true })).toBeUndefined();
});

test('replay only acknowledges the exact event and successor revision, even above safe integer range', () => {
  const event: Submission = {
    kind: 'progress',
    payload: {
      event_id: 'one',
      document_id: 'book',
      device_id: 'installation',
      observed_at: '2026-01-01T00:00:00Z',
      position: '/body/DocFragment[1]/body/p[1]',
      fraction: 0.2,
      base_revision: '9007199254740992',
    },
  };
  const receipt = { event_id: 'one', kind: 'progress', revision: '9007199254740993' };
  expect(validSubmission(event)).toBe(true);
  expect(receiptFor(receipt, event)).toBe(true);
  for (const fields of [
    { event_id: 'other' },
    { kind: 'activity' },
    { revision: '9007199254740992' },
    { extra: true },
  ]) {
    expect(receiptFor({ ...receipt, ...fields }, event)).toBe(false);
  }
  const conflict = {
    type: 'about:blank',
    title: 'Conflict',
    detail: 'Changed',
    code: 'progress_conflict',
    status: 409,
    current_revision: '2',
  };
  expect(validProblem(conflict, 409)).toBe(true);
  expect(validProblem(conflict, 500)).toBe(false);
});

test('EPUB styles preserve safe CSS but block unapproved assets and raw-text escapes', () => {
  const resolve = (url: string) => {
    if (url !== 'image.png') throw new Error('Unapproved asset');
    return 'blob:validated-asset';
  };
  expect(supportedCSS('p{unknown:1;color:red;background-image:url("image.png")}', resolve)).toBe(
    'p{color:red;background-image:url(blob:validated-asset)}',
  );
  expect(() => supportedCSS('unknown:url(other.png);color:red', resolve, 'declarationList')).toThrow(
    'Unapproved asset',
  );
  for (const css of [
    '@import "https://x.invalid/a.css";',
    'p{background:image-set("https://x.invalid/a" 1x)}',
    '@font-face{font-family:x;src:local("system")}',
  ])
    expect(() => supportedCSS(css, resolve)).toThrow();
  expect(() => requireSafeHTMLStyle('</StYle\n>')).toThrow();
  expect(() => requireSafeHTMLStyle('/* </stylesheet> */')).not.toThrow();
});

test('streamed CRC matches the standard vector across chunks', () => {
  const text = new TextEncoder();
  expect(crc32(text.encode('56789'), crc32(text.encode('1234')))).toBe(0xcbf43926);
});

test('image dimensions are bounded before the EPUB raster is decoded', async () => {
  const zip = await JSZip.loadAsync(readFileSync(new URL('../fixtures/synthetic.epub', import.meta.url)));
  const png = await zip.file('pixel.png')!.async('uint8array');
  expect(rasterDimensions('image/png', png)).toEqual({ width: 1, height: 1 });
  new DataView(png.buffer, png.byteOffset).setUint32(16, 16384);
  expect(() => rasterDimensions('image/png', png)).toThrow('pixel budget');
});
