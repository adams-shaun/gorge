import { flushSync, mount } from 'svelte';
import type { ClientModelSource, ModelListener, Transition, Zone } from '../lib/clientmodel/types';
import { player, view } from '../lib/clientmodel/testkit';
import { motionStore } from '../lib/motion/settings.svelte';
import MotionLayer from './MotionLayer.svelte';

// The fixture for MotionLayer.motion.test.ts: the real MotionLayer (plan,
// capture, queue and play) over a hand-built board, driven by a stub
// client-model source in the order the table's adapters use: the step is
// emitted while the old board is drawn, then the board changes.

const listeners = new Set<ModelListener>();
const source: ClientModelSource = {
  view: null,
  clientDecision: null,
  onModel(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
  },
};

motionStore.speed = 'normal';
mount(MotionLayer, { target: document.querySelector('#ml')!, props: { source, viewerSeat: 0 } });
flushSync();

const zones: Record<string, HTMLElement> = {
  hand: document.querySelector('#hand')!,
  battlefield: document.querySelector('#bf')!,
};
const grave = document.querySelector<HTMLElement>('#gy')!;

function cardEl(id: number): HTMLElement {
  const el = document.createElement('div');
  el.dataset.obj = String(id);
  el.textContent = `card ${id}`;
  Object.assign(el.style, { width: '63px', height: '88px', background: '#888', flex: 'none' });
  return el;
}

for (const id of [1, 2]) zones.hand.appendChild(cardEl(id));
zones.battlefield.appendChild(cardEl(3));

const v = view([player(0)]);

/** move emits one step moving `obj` from one seat-0 zone to another (or into seat 1's exile), then redraws the board. */
function move(obj: number, from: Zone, to: Zone, toSeat = 0): void {
  const transitions: Transition[] = [{ kind: 'move', obj, from: { seat: 0, zone: from }, to: { seat: toSeat, zone: to } }];
  for (const fn of listeners) fn({ type: 'step', prev: v, next: v, transitions });
  const el = document.querySelector<HTMLElement>(`[data-obj="${obj}"]`)!;
  const pile = to === 'graveyard' && toSeat === 0 ? grave : to === 'exile' && toSeat === 1 ? document.querySelector<HTMLElement>('#ex1')! : null;
  if (pile) {
    el.remove();
    pile.innerHTML = `<span data-face="${obj}">card ${obj}</span>`;
  } else {
    zones[to].appendChild(el);
  }
}

// Every flyer the layer ever shows, by the card it carries.
const flown: string[] = [];
new MutationObserver((records) => {
  for (const r of records) {
    for (const n of r.addedNodes) {
      if (n instanceof HTMLElement && n.classList.contains('motion-flyer')) flown.push(n.textContent ?? '');
    }
  }
}).observe(document.body, { childList: true, subtree: true });

Object.assign(window, { __move: move, __flown: flown });
