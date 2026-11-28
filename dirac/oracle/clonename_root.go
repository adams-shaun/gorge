package oracle

import (
	"slices"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// renamedRootTriggerCount is rootTriggerCount for a copy whose name is a copy
// exception (NewName$, CR 707.9b; gorge events foldClonePermanent sets the
// copy face's Name and keeps every other copiable value of the template):
// Irma, Part-Time Mutant as a copy of Grizzly Bears is named Irma, so the
// printed face pf its name names is not the root. When f's body (mana cost,
// P/T, type line) differs from pf's, the root is the printed face of a card
// of the game with f's body whose triggers are the longest prefix of f's; ok
// false when f is pf's body or no such face is found (the caller keeps the
// name's root).
func renamedRootTriggerCount(g *state.Game, f, pf *cards.Face) (n int, ok bool) {
	if sameCopyBody(f, pf) {
		return 0, false
	}
	n = -1
	for i := range g.Objs {
		c := g.Objs[i].Card
		if c == nil {
			continue
		}
		for _, cf := range c.Faces {
			if cf == nil || cf == f || !sameCopyBody(f, cf) || len(cf.Triggers) > len(f.Triggers) || len(cf.Triggers) <= n {
				continue
			}
			if triggersPrefix(cf.Triggers, f.Triggers) {
				n = len(cf.Triggers)
			}
		}
	}
	return n, n >= 0
}

// sameCopyBody: a and b print one mana cost, P/T and type line.
func sameCopyBody(a, b *cards.Face) bool {
	return a.ManaCost == b.ManaCost && a.PT == b.PT && slices.Equal(a.Types, b.Types)
}

// triggersPrefix: p is a prefix of trigs (rootTokenCard's trigger compare).
func triggersPrefix(p, trigs []cards.Trigger) bool {
	for i := range p {
		if p[i].Mode != trigs[i].Mode || trigKey(p[i].Params) != trigKey(trigs[i].Params) {
			return false
		}
	}
	return true
}

// copyRenamed reports whether o's face is a copy renamed by a name exception
// (renamedRootTriggerCount found its root by body): its name names a printed
// card whose triggers are not the copy's printed ones.
func copyRenamed(g *state.Game, o *state.Object) bool {
	f := o.Face()
	if f == nil || g.NameUniverse == nil {
		return false
	}
	ord, fi, ok := g.NameUniverse.FaceByName(f.Name)
	if !ok {
		return false
	}
	_, ok = renamedRootTriggerCount(g, f, g.NameUniverse.Card(ord).Faces[fi])
	return ok
}
