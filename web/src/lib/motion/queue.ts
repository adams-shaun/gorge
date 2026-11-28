/**
 * MotionQueue runs the table's motion batches. It knows nothing about the
 * DOM: a batch is a duration plus a `start` callback that begins its
 * animations and returns a handle to finish them early. The clock is
 * injected so tests are exact.
 *
 * A batch always starts at once. `play` is called right after the board
 * has rendered the batch's view and before the browser paints it, so a
 * flight begins on the frame where its card first stands at its
 * destination: the card is hidden under its flyer from the start, and is
 * seen once. A newer batch therefore finishes the one still running (its
 * cards jump to where the board already shows them) instead of waiting
 * behind it. It once waited: a queued batch's view was painted the moment
 * it arrived, so every moved card was drawn at its destination first and
 * then flown in again when its turn came, and a spectated game (a view at
 * most every 200 ms, a flight into a pile 880 ms) queued nearly every batch.
 * Falling behind the game is worse than cutting a replay short.
 *
 * Motion never blocks input, so the queue is always interruptible:
 * `finishAll` completes the running batch at once.
 */

export interface MotionClock {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(id: unknown): void;
}

export interface Running {
  finish(): void;
}

const realClock: MotionClock = {
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: (id) => clearTimeout(id as Parameters<typeof clearTimeout>[0]),
};

export class MotionQueue {
  #clock: MotionClock;
  #running: { handle: Running; timer: unknown } | null = null;

  constructor(clock: MotionClock = realClock) {
    this.#clock = clock;
  }

  get busy(): boolean {
    return this.#running !== null;
  }

  /** play finishes whatever is still running and starts this batch now. An empty batch changes nothing. */
  play(duration: number, start: () => Running): void {
    if (duration <= 0) return;
    this.finishAll();
    let handle: Running;
    try {
      handle = start();
    } catch {
      return;
    }
    const timer = this.#clock.setTimeout(() => {
      if (this.#running?.timer !== timer) return;
      this.#running = null;
      handle.finish();
    }, duration);
    this.#running = { handle, timer };
  }

  finishAll(): void {
    const r = this.#running;
    this.#running = null;
    if (r) {
      this.#clock.clearTimeout(r.timer);
      r.handle.finish();
    }
  }
}
