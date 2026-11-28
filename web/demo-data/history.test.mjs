import assert from 'node:assert/strict';
import test from 'node:test';
import { readingSessions } from './history.mjs';

const dayMs = 86_400_000;

test('demo readers have separate multi-week histories with continuous per-book progress and no future turns', () => {
  const now = new Date('2026-07-10T00:00:01Z');
  const histories = [readingSessions(0, now), readingSessions(1, now)];
  for (const sessions of histories) {
    assert.ok(+now - sessions[0].start >= 21 * dayMs);
    const progress = new Map();
    let previousEnd = -Infinity;
    for (const { bookIndex, start, durations, startFraction, pageFraction } of sessions) {
      assert.ok(+start >= previousEnd);
      assert.ok(
        durations.length && durations.every((seconds) => Number.isInteger(seconds) && seconds >= 30 && seconds <= 60),
      );
      previousEnd = +start + 1000 * durations.reduce((sum, seconds) => sum + seconds, 0);
      assert.ok(previousEnd <= +now);
      assert.equal(startFraction, progress.get(bookIndex) ?? 0);
      const end = startFraction + durations.length * pageFraction;
      assert.ok(end > startFraction && end <= 1);
      progress.set(bookIndex, end);
    }
    assert.equal(previousEnd, +now);
    assert.ok(progress.size >= 3);
  }
  const [robin, other] = histories.map((sessions) => sessions.at(-1));
  assert.equal(robin.position, '/body/DocFragment[7]/body/div/h2');
  assert.notEqual(other.bookIndex, robin.bookIndex);
});
