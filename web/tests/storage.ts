import type { Page } from '@playwright/test';
import { DatabaseSync } from 'node:sqlite';

export async function pendingIds(page: Page): Promise<string[]> {
  return page.evaluate(
    () =>
      new Promise<string[]>((resolve, reject) => {
        const open = indexedDB.open('antholume-reading-v1');
        open.onupgradeneeded = () => open.transaction!.abort();
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const db = open.result;
          const tx = db.transaction('events', 'readonly');
          const keys = tx.objectStore('events').getAllKeys();
          tx.oncomplete = () => {
            db.close();
            resolve(keys.result as string[]);
          };
          tx.onabort = () => {
            db.close();
            reject(tx.error);
          };
        };
      }),
  );
}

export function receipts(data: string, user: string) {
  const db = new DatabaseSync(`${data}/browser.db`, { readOnly: true });
  try {
    return db.prepare('SELECT event_id,kind,status,revision FROM reading_receipts WHERE user_id=?').all(user);
  } finally {
    db.close();
  }
}
