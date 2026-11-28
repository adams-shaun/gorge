<script lang="ts">
  import type { PlayerView } from '../protocol';
  import type { CardOptions } from '../lib/cardoptions';
  import { pileTone } from '../lib/cardoptions';
  import { pileStackHeight, pileStep } from '../lib/cardsizing';
  import { pileLabel, pileOpener } from '../lib/pileopener.svelte';
  import { pointerRelease } from '../lib/pointer';
  import { zonesFor } from '../lib/zones';
  import CardImage from './CardImage.svelte';

  /**
   * ZonePiles is a seat's zone-piles column: library, exile and graveyard as
   * ONE vertical stack of cards beside the board, sized from the panel
   * height by cardsizing.pileWidth (the `width` prop). Every pile sits at
   * the same x, each a fixed step (cardsizing.pileStep) below the one
   * before it, so a covered pile still shows a strip with its count; the
   * graveyard, the pile players read most, is last and fully visible. The
   * slots never move as cards arrive (an empty zone keeps its slot as an
   * outline), so a motion flight always lands where the pile is. The
   * graveyard and exile show their top card and open the shared pile modal.
   * The column is not mounted at all when cards are art tiles or in a focus
   * side strip — the header counts replace it there.
   */
  let { player, who, width, options = null }: { player: PlayerView; who: string; width: number; options?: CardOptions | null } = $props();

  // Top to bottom: library, then exile, then graveyard on top of the stack
  // (zonesFor lists graveyard first, so the stack reads its list reversed).
  const faced = $derived([...zonesFor(player)].reverse());
  const step = $derived(pileStep(width));
</script>

<div class="piles" style:--pile-w="{width}px" style:height="{pileStackHeight(width)}px" data-zone-piles={player.seat} data-pile-step={step}>
  <div class="pile back" data-pile-slot="0" style:top="0px" data-motion-anchor={`${player.seat}:library`} title={`Library: ${player.library_size}`} aria-label={`Library, ${player.library_size} cards`}>
    <span class="oval" aria-hidden="true"></span>
    <span class="n">{player.library_size}</span>
  </div>
  {#each faced as z, i (z.zone)}
    {#if z.cards.length > 0}
      {@const tone = pileTone(options, z.cards)}
      <button
        type="button"
        class="pile face"
        data-pile={z.zone}
        data-pile-slot={i + 1}
        style:top="{(i + 1) * step}px"
        data-motion-anchor={`${player.seat}:${z.zone}`}
        data-tone={tone === 'idle' ? undefined : tone}
        aria-label={pileLabel(who, z.zone, z.count)}
        title={pileLabel(who, z.zone, z.count)}
        use:pointerRelease
        onclick={(e) => pileOpener.open(player.seat, z.zone, e.currentTarget as HTMLElement, e.detail > 0)}
      >
        <CardImage card={z.cards[0]} pt={false} />
        <span class="n">{z.count}</span>
      </button>
    {:else}
      <div class="pile empty" data-pile-slot={i + 1} style:top="{(i + 1) * step}px" data-motion-anchor={`${player.seat}:${z.zone}`} title={`${z.zone === 'graveyard' ? 'Graveyard' : 'Exile'}: ${z.count}`}>
        <span class="label" aria-hidden="true">{z.zone === 'graveyard' ? 'Grave' : 'Exile'}</span>
        {#if z.count > 0}<span class="n">{z.count}</span>{/if}
      </div>
    {/if}
  {/each}
</div>

<style>
  .piles {
    flex: none;
    position: relative;
    align-self: center;
    width: var(--pile-w);
    --card-w: var(--pile-w);
  }
  /* Every pile is the same card-sized box at the same x; only its top
     changes, by one fixed step per slot. Later slots paint over earlier
     ones, so each covered pile shows exactly one step of itself. */
  .pile {
    position: absolute;
    left: 0;
    width: var(--pile-w);
    aspect-ratio: 63 / 88;
    padding: 0;
    border: 0;
    border-radius: 4px;
    background: none;
    color: inherit;
    line-height: 0;
    box-shadow: 0 -1px 3px rgba(0, 0, 0, 0.45);
  }
  .pile.face {
    cursor: pointer;
  }
  .pile.back {
    display: grid;
    place-items: center;
    background: repeating-linear-gradient(135deg, #3a2a1c 0 6px, #33251a 6px 12px);
    box-shadow: inset 0 0 0 2px #1d140d;
  }
  .oval {
    width: 55%;
    height: 45%;
    border-radius: 50%;
    background: #8a6a3e;
    opacity: 0.8;
  }
  /* An empty zone keeps its slot, opaque so it hides the pile under it. */
  .pile.empty {
    box-sizing: border-box;
    border: 1px dashed var(--edge-felt);
    background: var(--felt-sunk);
  }
  .label {
    position: absolute;
    left: 4px;
    top: 3px;
    max-width: calc(100% - 8px);
    overflow: hidden;
    white-space: nowrap;
    color: var(--ink-faint);
    font-family: var(--font-data);
    font-size: var(--t-10);
    line-height: 1.3;
  }
  .pile[data-tone] {
    box-shadow: 0 0 0 2px var(--verdigris);
  }
  /* The count sits in the pile's top strip, the part a covering pile leaves showing. */
  .n {
    position: absolute;
    right: -4px;
    top: 1px;
    min-width: 1.5em;
    padding: 0 0.3em;
    border-radius: 999px;
    background: var(--felt-sunk);
    border: 1px solid var(--edge-felt);
    color: var(--ink);
    font-family: var(--font-data);
    font-size: var(--t-11);
    line-height: 1.5;
    text-align: center;
  }
</style>
