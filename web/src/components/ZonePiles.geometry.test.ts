import { type Browser, type Page } from 'playwright';
import { browserURL, sharedBrowser } from '../test/browser';
import { beforeAll, describe, expect, it } from 'vitest';
import { PILE_MAX_W, PILE_MIN_W, pileStackHeight, pileStep } from '../lib/cardsizing';

/**
 * ZonePiles.geometry.test.ts holds the zone-piles column's shape in a real
 * Chromium: library, exile and graveyard are ONE vertical stack of cards,
 * not the two-column grid whose three tiles read as a triangle. Every pile
 * has the same x and the same size, each top is one fixed step below the
 * last, the graveyard on top is fully visible, and each covered pile still
 * shows its count and opens its pile.
 */

let browser: Browser;
let url = '';

beforeAll(async () => {
  url = browserURL;
  browser = await sharedBrowser();
});

interface Slot {
  slot: number;
  zone: string | null;
  left: number;
  top: number;
  width: number;
  height: number;
  /** the count badge's box, when the pile shows one */
  badge: { top: number; bottom: number } | null;
}

interface Stack {
  step: number;
  height: number;
  slots: Slot[];
}

function measure(page: Page, host: string): Promise<Stack> {
  return page.evaluate((sel) => {
    const root = document.querySelector(`${sel} [data-zone-piles]`)!;
    const slots = [...root.querySelectorAll<HTMLElement>('[data-pile-slot]')].map((el) => {
      const b = el.getBoundingClientRect();
      const n = el.querySelector(':scope > .n');
      const nb = n?.getBoundingClientRect();
      return {
        slot: Number(el.dataset.pileSlot),
        zone: el.dataset.pile ?? el.dataset.motionAnchor?.split(':')[1] ?? null,
        left: b.left, top: b.top, width: b.width, height: b.height,
        badge: nb ? { top: nb.top, bottom: nb.bottom } : null,
      };
    });
    return { step: Number(root.getAttribute('data-pile-step')), height: root.getBoundingClientRect().height, slots };
  }, host);
}

/** hitSlot is the pile slot the topmost element at (x, y) belongs to. */
function hitSlot(page: Page, x: number, y: number): Promise<number | null> {
  return page.evaluate(([px, py]) => {
    const el = document.elementFromPoint(px, py)?.closest<HTMLElement>('[data-pile-slot]');
    return el ? Number(el.dataset.pileSlot) : null;
  }, [x, y] as const);
}

describe('ZonePiles: library, exile and graveyard are one vertical stack', () => {
  for (const [host, width] of [['#full', PILE_MAX_W], ['#empty', PILE_MAX_W], ['#small', PILE_MIN_W]] as const) {
    it(`${host}: every pile has the same x and size, and each top is one fixed step below the last`, async () => {
      const page = await browser.newPage({ viewport: { width: 800, height: 800 } });
      await page.goto(`${url}src/components/ZonePiles.geometry.html`);
      await page.locator(`${host} [data-zone-piles]`).waitFor();
      const s = await measure(page, host);

      expect(s.step).toBe(pileStep(width));
      expect(s.slots.map((x) => x.slot)).toEqual([0, 1, 2]);
      expect(s.slots.map((x) => x.zone)).toEqual(['library', 'exile', 'graveyard']);
      for (const x of s.slots) {
        expect(Math.abs(x.left - s.slots[0].left)).toBeLessThan(0.5);
        expect(Math.abs(x.width - width)).toBeLessThan(0.5);
        expect(Math.abs(x.height - s.slots[0].height)).toBeLessThan(0.5);
      }
      for (let i = 1; i < s.slots.length; i++) {
        expect(Math.abs(s.slots[i].top - s.slots[i - 1].top - s.step)).toBeLessThan(0.5);
      }
      // The column is exactly as tall as the stack the sizing maths budgets.
      expect(Math.abs(s.height - pileStackHeight(width))).toBeLessThan(1);
      const last = s.slots[2];
      expect(last.top + last.height - s.slots[0].top).toBeLessThanOrEqual(pileStackHeight(width) + 0.5);
      await page.close();
    });
  }

  it('the graveyard on top is fully visible, and each covered pile shows a strip of itself with its count', async () => {
    const page = await browser.newPage({ viewport: { width: 800, height: 800 } });
    await page.goto(`${url}src/components/ZonePiles.geometry.html`);
    await page.locator('#full [data-zone-piles]').waitFor();
    const s = await measure(page, '#full');
    const [lib, exile, grave] = s.slots;

    // Every corner and the centre of the top pile hit the top pile.
    const inset = 3;
    for (const [x, y] of [
      [grave.left + inset, grave.top + inset], [grave.left + grave.width - inset, grave.top + inset],
      [grave.left + inset, grave.top + grave.height - inset], [grave.left + grave.width - inset, grave.top + grave.height - inset],
      [grave.left + grave.width / 2, grave.top + grave.height / 2],
    ]) {
      expect(await hitSlot(page, x, y)).toBe(2);
    }
    // A covered pile is hit inside its visible strip, and its count sits in that strip.
    for (const p of [lib, exile]) {
      expect(await hitSlot(page, p.left + p.width / 2, p.top + s.step / 2)).toBe(p.slot);
      expect(p.badge).not.toBeNull();
      expect(p.badge!.top).toBeGreaterThanOrEqual(p.top - 0.5);
      expect(p.badge!.bottom).toBeLessThanOrEqual(p.top + s.step + 0.5);
    }
    await page.close();
  });

  it('the counts read the zones, and clicking a covered pile opens that pile', async () => {
    const page = await browser.newPage({ viewport: { width: 800, height: 800 } });
    await page.goto(`${url}src/components/ZonePiles.geometry.html`);
    await page.locator('#full [data-zone-piles]').waitFor();
    expect(await page.locator('#full [data-pile-slot="0"] .n').textContent()).toBe('41');
    expect(await page.locator('#full [data-pile="exile"] .n').textContent()).toBe('1');
    expect(await page.locator('#full [data-pile="graveyard"] .n').textContent()).toBe('3');

    // The exile pile is covered by the graveyard but for its strip; a real
    // click there (Playwright refuses one an overlapping pile would take)
    // opens the exile through the shared opener.
    const s = await measure(page, '#full');
    await page.locator('#full [data-pile="exile"]').click({ position: { x: s.slots[1].width / 2, y: s.step / 2 } });
    expect(await page.evaluate(() => (window as unknown as { __pile: { current: { zone: string; seat: number } | null } }).__pile.current)).toMatchObject({ zone: 'exile', seat: 0 });
    expect(await page.getByRole('dialog').count()).toBe(1);
    await page.keyboard.press('Escape');
    await expect.poll(() => page.getByRole('dialog').count()).toBe(0);

    await page.locator('#full [data-pile="graveyard"]').click();
    expect(await page.evaluate(() => (window as unknown as { __pile: { current: { zone: string } | null } }).__pile.current?.zone)).toBe('graveyard');
    await page.close();
  });

  it('an empty zone keeps its slot as an opaque outline, so the stack never reflows as cards arrive', async () => {
    const page = await browser.newPage({ viewport: { width: 800, height: 800 } });
    await page.goto(`${url}src/components/ZonePiles.geometry.html`);
    await page.locator('#empty [data-zone-piles]').waitFor();
    expect(await page.locator('#empty [data-pile]').count()).toBe(0);
    expect(await page.locator('#empty .pile.empty').count()).toBe(2);
    const bg = await page.locator('#empty .pile.empty').first().evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bg).not.toBe('rgba(0, 0, 0, 0)');
    await page.close();
  });
});
