package kgen

import (
	"strings"

	"github.com/adams-shaun/gorge/dirac/kop"
	"github.com/adams-shaun/gorge/engine/cards"
)

// The blind face-down exile of a ChangeZone or ChangeZoneAll move (Induced
// Amnesia, Triumph of Saint Katherine): ExileFaceDown$ True with no
// WithMayLook$, Foretold$ or DefinedExiler$, so gorge applyMoveFaceDown
// (engine/effects/zone_change.go) stamps the blind exiled_with_face_down
// marker on each moved card (FaceDown, ExiledWith the source, nobody the
// looker). The kernel marks the cards after the move (ExtExileFaceDown,
// dirac/zone_exilefacedownmove.go) from the resolution's remembered set, so
// the move must remember what it moved (RememberChanged$ True) and be the first
// instruction of its program: the set is then exactly the moved cards. Any
// other shape (a non-exile destination, a look, no remember: Inverter of
// Truth's whole-library exile, which would also outgrow the face-down link
// pool) keeps refusing.

func init() { instrOp("ExileFaceDown", (*instrCtx).opExileFaceDown) }

// moveFaceDown reads ExileFaceDown$ on a move to dest; ok reports that the
// caller emits the ExileFaceDown instruction right after the move.
func (lc *lowerCtx) moveFaceDown(ps *params, dest int) (ok bool, err error) {
	if _, has := ps.m["ExileFaceDown"]; !has {
		return false, nil
	}
	switch {
	case ps.peek("ExileFaceDown") != "True", dest != zExile:
		return false, refuse("ExileFaceDown$ %q to %s", ps.peek("ExileFaceDown"), zoneLabel[dest])
	case ps.peek("WithMayLook") != "", ps.peek("Foretold") != "", ps.peek("DefinedExiler") != "", ps.peek("FaceDown") != "":
		return false, refuse("ExileFaceDown$ beside a look, a foretell or an exiler")
	case ps.peek("RememberChanged") != "True":
		return false, refuse("ExileFaceDown$ without RememberChanged$")
	case len(lc.ab.Prog) != 0:
		return false, refuse("ExileFaceDown$ on a move after another instruction")
	}
	ps.consume("ExileFaceDown")
	return true, nil
}

// faceDownAfter emits the ExileFaceDown instruction after a move moveFaceDown
// accepted.
func (lc *lowerCtx) faceDownAfter(fd bool) {
	if fd {
		lc.emit(lInstr{Op: "ExileFaceDown", Note: "the moved cards are exiled face down"})
	}
}

// opExileFaceDown is the kop form: OpExt ExtExileFaceDown.
func (ic *instrCtx) opExileFaceDown() error {
	ic.ki.Op, ic.ki.A = kop.OpExt, kop.Const(int(kop.ExtExileFaceDown))
	return nil
}

// The seen face-down exile of a library search (Praetor's Grasp; Hoarding
// Broodlord keeps refusing, exileCastConvokeGrant): ExileFaceDown$ True on a ChangeType$ search of a library into
// exile. gorge's applyLibrarySearch (engine/effects/zone_search.go) stamps the
// blind marker, then seenFaceDownExile rewrites it to the may-look layout
// with the searching controller the looker (CR 701.23a: the searcher saw the
// card). The kernel marks the found cards face down after the Search
// (ExtExileFaceDown over the remembered set, the same "first instruction,
// RememberChanged$" guard moveFaceDown keeps: OpSearchEx's exile arm
// remembers each found card under SrRemember, so the set is the found set).
// The look the following Effect's static grants (MayLookAt$ You or True,
// beside MayPlay$ True over the remembered exiled card, CR 611.2c) is the
// controller's, who saw it already: partitionMayPlay consumes it through
// fdSeenLook, and the permission is the ordinary controller MayPlay record.

// searchFaceDown is moveFaceDown for a library search to dest; fd reports that
// the caller emits the ExileFaceDown instruction right after the Search.
func (lc *lowerCtx) searchFaceDown(ps *params, dest int) (fd bool, err error) {
	if fd, err = lc.moveFaceDown(ps, dest); fd {
		if lc.exileCastConvokeGrant() {
			return false, refuse("ExileFaceDown$ search beside a cast-from-exile Convoke grant (gorge hasCastConvoke reads Card.YouCtrl off the exiled card's owner, not its caster)")
		}
		lc.fdSeen = lc.fdSeenEffect(ps)
	}
	return fd, err
}

// exileCastConvokeGrant: the face also grants Convoke to the spells its
// controller casts from exile (Hoarding Broodlord). gorge's hasCastConvoke
// (engine/rules/cast_altcost.go) evaluates the grant on the card still in
// exile, whose controller is its owner, so the grant's holder's own card cast
// by another player from exile (Praetor's Grasp's) gets convoke in gorge and
// not by CR 601.2a; the kernel reads the caster. The face-down search feeds
// exactly that cast, so the card keeps refusing until gorge reads the caster.
func (lc *lowerCtx) exileCastConvokeGrant() bool {
	for _, st := range lc.face.Statics {
		if strings.Contains(st.Params["Affected"], "wasCastFromExile") && strings.Contains(st.Params["AddKeyword"], "Convoke") {
			return true
		}
	}
	return false
}

// fdSeenEffect: the search's SubAbility$ is an Effect whose single static
// grants the look (MayLookAt$ You or True) and the play of the remembered
// cards.
func (lc *lowerCtx) fdSeenEffect(ps *params) bool {
	sub := cards.ResolveSVar(lc.face.SVars, ps.str("SubAbility"))
	if sub == nil || sub.API != "Effect" {
		return false
	}
	ss, ok := cards.ParseStaticLines(lc.face.SVars[sub.Params["StaticAbilities"]])
	if !ok || len(ss) != 1 {
		return false
	}
	look := strings.TrimSpace(ss[0].Params["MayLookAt"])
	return (look == "You" || look == "True") && strings.TrimSpace(ss[0].Params["MayPlay"]) == "True"
}

// fdSeenLook consumes the pending searched-into-exile look on the Effect's
// static (MayLookAt$ You or True): the looker is the Effect's controller, the
// searcher gorge's seenFaceDownExile already made the looker.
func (lc *lowerCtx) fdSeenLook(may *params) {
	if lc.fdSeen && (may.is("MayLookAt", "You") || may.is("MayLookAt", "True")) {
		may.consume("MayLookAt")
		lc.fdSeen = false
	}
}
