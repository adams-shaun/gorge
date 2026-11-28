import { type Browser, type Page } from 'playwright';
import { browserURL, sharedBrowser } from '../test/browser';
import { beforeAll, describe, expect, it } from 'vitest';

/**
 * MotionLayer.motion.test.ts holds "one card, one flight" in a real
 * Chromium, through the real MotionLayer (plan, capture, queue, play):
 *
 * - a move that arrives while an earlier flight is still in the air plays
 *   at once, so from its first frame the moved card is hidden under its one
 *   flyer. (The double render: the old queue held that batch back, so its
 *   card was drawn at its destination first and then flown in again.)
 * - a flight into the graveyard covers the pile with what it showed before,
 *   so the card is not both in the air and already face up on the pile.
 * - each moved card gets exactly one flyer, ever.
 */

let browser: Browser;
let url = '';

beforeAll(async () => {
  url = browserURL;
  browser = await sharedBrowser();
});

interface Frame {
  /** the text of every flyer in the layer */
  flyers: string[];
  /** each card's computed opacity on the board, by id */
  opacity: Record<number, string>;
}

/** sample reads the layer and the board on the next animation frame: what the first painted frame of a step shows. */
async function sample(page: Page, ids: number[]): Promise<Frame> {
  return page.evaluate(async (list) => {
    await new Promise<void>((r) => requestAnimationFrame(() => r()));
    const layer = document.querySelector('[data-motion-layer]')!;
    const opacity: Record<number, string> = {};
    for (const id of list) {
      const el = document.querySelector(`#bf [data-obj="${id}"], #hand [data-obj="${id}"]`);
      if (el) opacity[id] = getComputedStyle(el).opacity;
    }
    return { flyers: [...layer.querySelectorAll('.motion-flyer')].map((f) => f.textContent ?? ''), opacity };
  }, ids);
}

const move = (page: Page, obj: number, from: string, to: string) =>
  page.evaluate(([o, f, t]) => (window as unknown as { __move: (o: number, f: string, t: string) => void }).__move(o, f, t), [obj, from, to] as const);

const flown = (page: Page) => page.evaluate(() => [...(window as unknown as { __flown: string[] }).__flown]);

interface CoverFrame {
  flyers: string[];
  cover: { first: boolean; faces: (string | null)[]; left: number; top: number; height: number } | null;
  pile: { left: number; top: number; height: number };
  anchors: number;
}

/** coverFrame reads the first frame of a flight into `pile`: the flyers, the pile's cover and the pile itself. */
function coverFrame(page: Page, pile: string): Promise<CoverFrame> {
  return page.evaluate(async (sel) => {
    await new Promise<void>((r) => requestAnimationFrame(() => r()));
    const layer = document.querySelector('[data-motion-layer]')!;
    const cover = layer.querySelector<HTMLElement>('[data-motion-cover]');
    const p = document.querySelector(sel)!;
    const pb = p.getBoundingClientRect();
    const box = cover?.getBoundingClientRect();
    return {
      flyers: [...layer.querySelectorAll('.motion-flyer')].map((f) => f.textContent ?? ''),
      cover: cover && box ? { first: layer.firstElementChild === cover, faces: [...cover.querySelectorAll('[data-face]')].map((f) => f.getAttribute('data-face')), left: box.left, top: box.top, height: box.height } : null,
      pile: { left: pb.left, top: pb.top, height: pb.height },
      anchors: document.querySelectorAll(`[data-motion-anchor="${p.getAttribute('data-motion-anchor')}"]`).length,
    };
  }, pile);
}

async function open(): Promise<Page> {
  const page = await browser.newPage({ viewport: { width: 900, height: 700 }, reducedMotion: 'no-preference' });
  await page.goto(`${url}src/components/MotionLayer.fixture.html`);
  await page.locator('[data-motion-layer]').waitFor({ state: 'attached' });
  return page;
}

describe('MotionLayer: every moved card renders once', () => {
  it('a move arriving mid-flight plays at once: its card is hidden under its one flyer from the first frame', async () => {
    const page = await open();

    await move(page, 1, 'hand', 'battlefield');
    const first = await sample(page, [1]);
    expect(first.flyers).toEqual(['card 1']);
    expect(first.opacity[1]).toBe('0');

    // Card 1 is still in the air (a flight is 460 ms) when card 2 moves.
    await move(page, 2, 'hand', 'battlefield');
    const second = await sample(page, [1, 2]);
    // Exactly one copy of each card: card 2 only as its flyer (not also
    // standing on the battlefield), card 1 only on the battlefield.
    expect(second.flyers).toEqual(['card 2']);
    expect(second.opacity[2]).toBe('0');
    expect(second.opacity[1]).toBe('1');

    // Once everything lands: no flyer left, both cards shown, one flight each.
    await expect.poll(() => sample(page, [1, 2]), { timeout: 3000 }).toEqual({ flyers: [], opacity: { 1: '1', 2: '1' } });
    expect(await flown(page)).toEqual(['card 1', 'card 2']);
    await page.close();
  });

  it('a flight into the graveyard covers the pile with its old face until it lands', async () => {
    const page = await open();

    await move(page, 3, 'battlefield', 'graveyard');
    const at = await coverFrame(page, '#gy');
    expect(at.flyers).toEqual(['card 3']);
    // The pile shows what it showed before the move (the new face is under the cover)...
    expect(at.cover).not.toBeNull();
    expect(at.cover!.first).toBe(true);
    expect(at.cover!.faces).toEqual(['0']);
    expect(Math.abs(at.cover!.left - at.pile.left)).toBeLessThan(0.5);
    expect(Math.abs(at.cover!.top - at.pile.top)).toBeLessThan(0.5);
    expect(Math.abs(at.cover!.height - at.pile.height)).toBeLessThan(0.5);
    // The cover never doubles as the pile for anchor or pile queries.
    expect(at.anchors).toBe(1);

    // ...and once the flyer lands the cover is gone: the card is on the pile, once.
    await expect.poll(() => page.evaluate(() => document.querySelectorAll('[data-motion-layer] > *').length), { timeout: 3000 }).toBe(0);
    expect(await page.locator('#gy [data-face="3"]').count()).toBe(1);
    expect(await flown(page)).toEqual(['card 3']);
    await page.close();
  });

  it('a cover over a pile under the next one in its stack hides only that pile\'s strip', async () => {
    const page = await open();
    await page.evaluate(() => (window as unknown as { __move: (o: number, f: string, t: string, s: number) => void }).__move(3, 'battlefield', 'exile', 1));
    const at = await coverFrame(page, '#ex1');
    expect(at.flyers).toEqual(['card 3']);
    expect(at.cover).not.toBeNull();
    expect(at.cover!.faces).toEqual(['0']);
    expect(Math.abs(at.cover!.top - at.pile.top)).toBeLessThan(0.5);
    // the exile shows 27px above the graveyard slot: the cover is that strip, not the whole card
    expect(Math.abs(at.cover!.height - 27)).toBeLessThan(0.5);
    await page.close();
  });

  it('a pointer press finishes the motion at once: no flyer or cover outlives it', async () => {
    const page = await open();
    await move(page, 3, 'battlefield', 'graveyard');
    await move(page, 1, 'hand', 'battlefield');
    await page.mouse.click(850, 650);
    const left = await page.evaluate(() => document.querySelectorAll('[data-motion-layer] > *').length);
    expect(left).toBe(0);
    expect((await sample(page, [1])).opacity[1]).toBe('1');
    await page.close();
  });
});
