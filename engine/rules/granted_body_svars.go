package rules

import (
	"maps"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

// grantOffer names the grant whose ability the legal-actions walk is judging
// right now (the granted-ability offer loop sets it around
// abilityTargetsAvailable, when no cast or stack object exists yet): the
// recipient carrying the ability, the grantor whose SVar-named line it is, and
// that body. Set and restored around the one call, so it is zero at every
// clone boundary.
type grantOffer struct {
	recipient, grantor state.ObjID
	body               *cards.SA
}

// grantedBodySVars layers the grantor's SVar table over base, the table the
// recipient would otherwise lend a granted body (CR 113.7a: the granted
// ability's text is its source's, so a name the grantor defines is the
// grantor's; the recipient fills only the names the grantor does not define).
// A multi-face grantor reads the face whose table names the body
// (grantedBodyFace), else its active face. A grantor with no face or an empty
// table leaves base unchanged.
func grantedBodySVars(base map[string]string, g *state.Object, body *cards.SA) map[string]string {
	if g == nil || g.Face() == nil {
		return base
	}
	f := grantedBodyFace(g, body)
	if f == nil {
		f = g.Face()
	}
	grantor := f.SVars
	if len(grantor) == 0 {
		return base
	}
	if len(base) > 0 {
		merged := maps.Clone(base)
		maps.Copy(merged, grantor)
		return merged
	}
	return grantor
}

// targetGrantor names the grantor (and the granted body) of the ability whose
// target census targetSpecContext is building for source/stack: the stack
// object's GrantedBy once the ability is on the stack, the pending
// activation's grantSource while its targets are asked, or the grant the
// offer walk is judging (Engine.offerGrant). Zero when the ability is not a
// cross-object grant.
func (e *Engine) targetGrantor(source, stack state.ObjID) (state.ObjID, *cards.SA) {
	if o := e.G.Obj(stack); o != nil && o.Ability != nil && o.GrantedBy != 0 && o.GrantedBy != o.Source {
		return o.GrantedBy, o.Ability
	}
	if pc := e.cast; pc != nil && (pc.card == source || pc.stackObj == source) &&
		pc.grantSVar != "" && pc.grantSource != 0 && pc.grantSource != pc.card {
		return pc.grantSource, e.pcAbility(pc)
	}
	if og := e.offerGrant; og.grantor != 0 && og.recipient == source && og.grantor != source {
		return og.grantor, og.body
	}
	return 0, nil
}
