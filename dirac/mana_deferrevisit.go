package dirac

// The pass chain's revisit (gorge's visited set inside a prefix's resolutions).
//
// gorge's prefix search (potential_script.go scriptSearch.visit) lets a
// sorcery-speed play's queued triggers resolve one pass at a time, and every
// payer priority the chain reaches is a node keyed by scriptStateKey: the pool,
// the own permanents (tapped, counters), and the stack, hand and graveyard
// SIZES. A resolution that queues a trigger of its own leaves a payer state
// whose key an earlier node of the chain already holds: Manabarbs' 1 damage
// for a Swamp's {B} sets off Valgavoth, Harrower of Souls' first-life-loss
// trigger, so the stack is as deep as before the pass, with the same pool and
// taps, and gorge's visit returns at the visited key. The line is dead there:
// the chain never reaches the empty stack a sorcery-speed play needs (CR
// 117.5, 307.1), and the play is not offered through it. deferGapWalk's
// node resolves the whole chain at once (resolvePrefixPlay), so without this
// check it offered the play gorge's search cannot reach (hosted-cmdr pod 191:
// Gravecrawler cast from the graveyard, decision 1455).

// maxChainRevisit bounds the payer states one chain records. A chain longer
// than this is checked over its first maxChainRevisit states only.
const maxChainRevisit = 32

// deferChainRevisits reports whether resolving t's prefix triggers down to
// depth sp0 one pass at a time, as gorge's search does, reaches a payer
// priority whose scriptKey an earlier one of the chain already had. It runs on
// a fork of t; t is unchanged.
func (t *State) deferChainRevisits(k *prep, p uint8, sp0 uint8) bool {
	f := t.fork()
	defer t.unfork()
	f.resolvePrefixStack(k, ^uint8(0), true) // the queued triggers placed: the node's own payer priority
	var seen [maxChainRevisit]filtKey
	for n := 0; n < len(seen) && !f.over && f.ctl == ctlPriority && f.prio == p && f.sp > sp0; n++ {
		key := f.scriptKey(k, p, slotMask{})
		for i := 0; i < n; i++ {
			if seen[i] == key {
				return true
			}
		}
		seen[n] = key
		f.passes = f.aliveCount() - 1 // the other seats passed (resolvePrefixStackRaw's round)
		f.pass(k)
		f.resolvePrefixStack(k, ^uint8(0), true) // what the resolution queued, placed
	}
	return false
}
