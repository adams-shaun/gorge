import { describe, expect, it } from 'vitest';
import { MotionQueue, type MotionClock } from './queue';

function fakeClock() {
  let now = 0;
  let id = 0;
  const timers = new Map<number, { at: number; fn: () => void }>();
  const clock: MotionClock = {
    setTimeout: (fn, ms) => { timers.set(++id, { at: now + ms, fn }); return id; },
    clearTimeout: (t) => { timers.delete(t as number); },
  };
  const advance = (ms: number) => {
    const until = now + ms;
    for (;;) {
      const due = [...timers.entries()].filter(([, t]) => t.at <= until).sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!due) break;
      timers.delete(due[0]);
      now = due[1].at;
      due[1].fn();
    }
    now = until;
  };
  return { clock, advance };
}

function recorder(log: string[], name: string) {
  return () => { log.push(`start ${name}`); return { finish: () => log.push(`finish ${name}`) }; };
}

describe('MotionQueue', () => {
  it('plays a batch at once and finishes it when its time is up', () => {
    const { clock, advance } = fakeClock();
    const q = new MotionQueue(clock);
    const log: string[] = [];
    q.play(100, recorder(log, 'a'));
    expect(log).toEqual(['start a']);
    expect(q.busy).toBe(true);
    advance(99);
    expect(log).toEqual(['start a']);
    advance(1);
    expect(log).toEqual(['start a', 'finish a']);
    expect(q.busy).toBe(false);
  });

  it('a newer batch never waits: it finishes the running one and starts in the same call', () => {
    // A waiting batch is the double render: its view is already painted, so
    // its cards stand at their destinations before its flights begin.
    const { clock, advance } = fakeClock();
    const q = new MotionQueue(clock);
    const log: string[] = [];
    q.play(100, recorder(log, 'a'));
    advance(30);
    q.play(100, recorder(log, 'b'));
    expect(log).toEqual(['start a', 'finish a', 'start b']);
    // a's own timer is gone: it never finishes twice, and b runs its full time.
    advance(99);
    expect(log).toEqual(['start a', 'finish a', 'start b']);
    advance(1);
    expect(log).toEqual(['start a', 'finish a', 'start b', 'finish b']);
    expect(q.busy).toBe(false);
  });

  it('every batch starts exactly once, in arrival order, however fast they come', () => {
    const { clock, advance } = fakeClock();
    const q = new MotionQueue(clock);
    const log: string[] = [];
    for (const n of ['a', 'b', 'c', 'd']) {
      q.play(100, recorder(log, n));
      advance(10);
    }
    advance(500);
    expect(log.filter((l) => l.startsWith('start'))).toEqual(['start a', 'start b', 'start c', 'start d']);
    expect(log.filter((l) => l.startsWith('finish'))).toEqual(['finish a', 'finish b', 'finish c', 'finish d']);
  });

  it('finishAll completes the running batch', () => {
    const { clock, advance } = fakeClock();
    const q = new MotionQueue(clock);
    const log: string[] = [];
    q.play(100, recorder(log, 'a'));
    q.finishAll();
    advance(500);
    expect(log).toEqual(['start a', 'finish a']);
    expect(q.busy).toBe(false);
  });

  it('an empty batch never starts and leaves the running one alone; a throwing start is skipped', () => {
    const { clock, advance } = fakeClock();
    const q = new MotionQueue(clock);
    const log: string[] = [];
    q.play(50, recorder(log, 'a'));
    q.play(0, recorder(log, 'empty'));
    expect(log).toEqual(['start a']);
    q.play(10, () => { throw new Error('no dom'); });
    expect(q.busy).toBe(false);
    q.play(10, recorder(log, 'b'));
    advance(10);
    expect(log).toEqual(['start a', 'finish a', 'start b', 'finish b']);
  });
});
