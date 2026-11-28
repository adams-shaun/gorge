import { mount } from 'svelte';
import type { CardView, PlayerView, SeatInfo, View } from '../protocol';
import { PILE_MAX_W, PILE_MIN_W } from '../lib/cardsizing';
import { pileOpener } from '../lib/pileopener.svelte';
import '../app.css';
import PileHost from './PileHost.svelte';
import ZonePiles from './ZonePiles.svelte';

// The fixture for ZonePiles.geometry.test.ts: three real ZonePiles mounts
// (and the table's one PileHost), measured in Chromium.

const card = (id: number, name: string): CardView => ({
  id, name, types: 'Instant', printing: { name }, token: '', tapped: false,
  power: 0, toughness: 0, damage: 0, attacking: false, controller: 0, owner: 0, summon_sick: false,
});

const player = (seat: number, graveyard: CardView[], exile: CardView[]): PlayerView => ({
  seat, name: `P${seat}`, life: 20, lost: false, spells_cast_this_turn: 0, life_gained_this_turn: 0, life_lost_this_turn: 0, tokens_created_this_turn: 0,
  library_size: 41, hand_size: 0, graveyard_size: graveyard.length, hand: [], battlefield: [], graveyard, exile, pool: {},
  completed_dungeons: 0, command: [], commanders: [], commander_casts: [],
});

const full = player(0, [card(1, 'Bolt'), card(2, 'Shock'), card(3, 'Opt')], [card(9, 'Exiled Thing')]);
const empty = player(1, [], []);
const small = player(2, [card(4, 'Duress')], [card(5, 'Path')]);

mount(ZonePiles, { target: document.querySelector('#full')!, props: { player: full, who: 'P0', width: PILE_MAX_W } });
mount(ZonePiles, { target: document.querySelector('#empty')!, props: { player: empty, who: 'P1', width: PILE_MAX_W } });
mount(ZonePiles, { target: document.querySelector('#small')!, props: { player: small, who: 'P2', width: PILE_MIN_W } });

const view: View = {
  viewer: 0, visibility: 'seat', turn: 1, round: 1, step: 'main1', phase: 'main1',
  active: 0, priority: 0, over: false, draw: false, winner: null, stack: [], pending: [], players: [full, empty, small],
};
const seats: SeatInfo[] = [{ name: 'P0', deck: 'd', colour: '#e5484d' }, { name: 'P1', deck: 'd', colour: '#3e63dd' }, { name: 'P2', deck: 'd', colour: '#30a46c' }];
mount(PileHost, { target: document.querySelector('#pilehost')!, props: { view, seats, options: null } });

(window as unknown as { __pile: typeof pileOpener }).__pile = pileOpener;
