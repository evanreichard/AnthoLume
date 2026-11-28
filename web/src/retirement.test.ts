import { afterEach, expect, test, vi } from 'vitest';
import { authPath, legacyDocument, retirementDestination } from './retirement';

afterEach(() => vi.unstubAllGlobals());

test('retired reader links carry one opaque document through login, not a trusted account', () => {
  vi.stubGlobal('window', { location: { origin: 'https://books.example' } });
  const account = { origin: 'https://books.example', userId: 'authorized-account' };
  const query = '?legacyDocument=a%2Fb&account=untrusted';
  const document = legacyDocument(query)!;
  expect(document).toBe('a/b');
  expect(authPath('login', document)).toBe('/login?legacyDocument=a%2Fb');
  expect(legacyDocument('?legacyDocument=one&legacyDocument=two')).toBeNull();
  expect(retirementDestination(document, { kind: 'anonymous' })).toBeNull();
  const foreign = { ...account, origin: 'https://other.example' };
  expect(retirementDestination(document, { kind: 'authenticated', account: foreign })).toBeNull();
  expect(retirementDestination(document, { kind: 'authenticated', account })).toBe(
    '/read/server?id=a%2Fb&account=authorized-account&origin=https%3A%2F%2Fbooks.example',
  );
});
