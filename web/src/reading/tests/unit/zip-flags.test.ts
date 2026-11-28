import { expect, test } from 'vitest';
import { validZipFlags } from '../../zip-rules';

test('STORE and DEFLATE allow legacy option bits but reject encryption, reserved flags and unsupported methods', () => {
  for (const method of [0, 8]) {
    expect(validZipFlags(method, 0)).toBe(true);
    expect(validZipFlags(method, 0x081e)).toBe(true);
    for (const bit of [0, 5, 6, 7, 8, 9, 10, 12, 13, 14, 15]) {
      expect(validZipFlags(method, 1 << bit), `method ${method}, bit ${bit}`).toBe(false);
    }
  }
  expect(validZipFlags(99, 0)).toBe(false);
});
