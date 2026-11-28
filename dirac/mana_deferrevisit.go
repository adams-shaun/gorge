package dirac

// DebugNoDeferChainRevisit drops deferChainRevisits (the pass chain never
// revisits a state); tests only.
var DebugNoDeferChainRevisit bool

// deferChainRevisits reports whether gorge's prefix search loses the pass
// chain of the triggers a Taps-deferred prefix queued on node t (p the payer)
// to its visited set: the search passes for one queued trigger at a time, and
// each priority it gets back is a node keyed by scriptStateKey (the payer's
// pool, permanents, hand and graveyard sizes and the stack's size). A
// resolution that queues a trigger of its own and changes nothing else that
// key reads leaves the stack as large as before the pass and the key the
// node's own, so the visited set drops the line before the play is offered.
// Manabarbs' damage to the payer under an opponent's Valgavoth, Harrower of
// Souls ("whenever an opponent loses life for the first time during each of
// their turns") is that chain: every sorcery-speed cast the deferred lands
// fund is withheld (unsupported/census_incomplete), an instant is offered at
// the first tap's node. resolvePlay is the walk's: a play that does not wait
// for the stack runs no pass chain.
func (t *State) deferChainRevisits(k *prep, p uint8, resolvePlay bool) bool {
	if !resolvePlay || t.npend == 0 || DebugNoDeferChainRevisit {
		return false
	}
	u := t.fork()
	defer t.unfork()
	sp0 := u.sp
	u.resolvePrefixStack(k, sp0, false) // places the queued triggers, resolves none
	for guard := 0; !u.over && u.ctl == ctlPriority && u.sp > sp0 && guard < MaxPerm; guard++ {
		before := u.scriptKey(k, p, slotMask{})
		u.passes = u.aliveCount() - 1 // the other seats pass first (resolvePrefixStackRaw)
		u.pass(k)
		u.resolvePrefixStack(k, u.sp, false) // places what the resolution queued, resolves none
		if u.over || u.ctl != ctlPriority {
			return false
		}
		if u.scriptKey(k, p, slotMask{}) == before {
			return true
		}
	}
	return false
}
