package dirac

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac/cardset"
	"github.com/adams-shaun/gorge/dirac/cardset/cardsettest"
	"github.com/adams-shaun/gorge/dirac/kop"
)

// TestSetEachPlayerWalksFromActive: a bare Defined$ Player set lists the
// seats from the active player whoever controls the reading ability (CR 101.4;
// gorge's definedSpec walks AliveFrom(Active)); a set the Player base is
// combined into keeps the controller-first walk.
func TestSetEachPlayerWalksFromActive(t *testing.T) {
	deck := []cardset.Entry{{Name: "Plains", Count: 20}}
	set := cardsettest.Set(t, "optask")
	tbl, _, _, err := set.Matchup(deck, deck)
	if err != nil {
		t.Fatal(err)
	}
	sc := newScenTable(t, tbl, Config{NoElide: true})
	s := sc.s
	s.active = 0
	members := func(e kop.SetExpr, ctrl uint8) []TCode {
		v := s.evalSetExpr(sc.k, e, setCtx{ev: evalCtx{src: NoObj, srcSl: NoSlot, ctrl: ctrl}})
		var list [MaxObj + MaxSeats]TCode
		var vers [MaxObj + MaxSeats]uint8
		n := s.setMembers(&v, ctrl, &list, &vers)
		return list[:n]
	}
	bare := kop.SetExpr{{Kind: kop.SetEachPlayer}}
	if got := members(bare, 1); len(got) != 2 || got[0] != PlayerCode(0) || got[1] != PlayerCode(1) {
		t.Fatalf("bare Player set under controller 1, active 0: %v, want seat 0 then seat 1", got)
	}
	both := kop.SetExpr{{Kind: kop.SetEachPlayer}, {Kind: kop.SetController}, {Kind: kop.SetUnion}}
	if got := members(both, 1); len(got) != 2 || got[0] != PlayerCode(1) || got[1] != PlayerCode(0) {
		t.Fatalf("a combined set under controller 1: %v, want the controller first", got)
	}
}
