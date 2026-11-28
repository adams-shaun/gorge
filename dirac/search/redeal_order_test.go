package search

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/vanilla"
)

// gorgeDeal is bots/searchprobe redealPlayer's open-list deal of one player
// with no pinned cards beyond the hand kind: unknown is the hidden cards in
// (name, card) order, handFree how many of them go to the hand (0 when the
// hand is known). It returns the hand in deal order and the library top
// first.
func gorgeDeal(t *dirac.Table, r *rand.Rand, unknown []dirac.CardID, handFree int) (hand, lib []dirac.CardID) {
	canon := slices.Clone(unknown)
	slices.SortStableFunc(canon, func(x, y dirac.CardID) int {
		if c := strings.Compare(t.CardName(x), t.CardName(y)); c != 0 {
			return c
		}
		return int(x) - int(y)
	})
	idx := make([]int, len(canon))
	for i := range idx {
		idx[i] = i
	}
	r.Shuffle(len(idx), func(i, j int) { idx[i], idx[j] = idx[j], idx[i] })
	dealt := make([]bool, len(canon))
	for _, k := range idx[:handFree] {
		hand = append(hand, canon[k])
		dealt[k] = true
	}
	for i, c := range canon {
		if !dealt[i] {
			lib = append(lib, c)
		}
	}
	r.Shuffle(len(lib), func(i, j int) { lib[i], lib[j] = lib[j], lib[i] })
	return hand, lib
}

// TestRedealDrawsGorgesStream: the open-list world deal of both seats is
// gorge's redealPlayer under the same (a, b) seed, card for card: the
// searching seat's library (its hand kept, the hand shuffle still drawn),
// then the opponent's hand and library.
func TestRedealDrawsGorgesStream(t *testing.T) {
	s := beliefGame(7)
	tab := s.Table()
	for seat := uint8(0); seat < 2; seat++ {
		if s.HandSize(seat) == 0 || s.LibrarySize(seat) < 2 {
			t.Fatalf("seat %d: hand %d library %d, want both dealt", seat, s.HandSize(seat), s.LibrarySize(seat))
		}
	}
	sr := NewSearcher(DefaultOptions(), nil, nil)
	sr.seat = 0
	moved := false
	for i := 0; i < 8; i++ {
		var w dirac.State
		w.CopyFrom(s)
		a, b := redealSeed(uint64(i)*0x9e37, i)
		sr.redeal(&w, a, b)
		r := rand.New(rand.NewPCG(a, b))
		for p := uint8(0); p < 2; p++ {
			root, got := hiddenOf(s, p), hiddenOf(&w, p)
			h := s.HandSize(p)
			var hand, lib []dirac.CardID
			if p == sr.seat {
				hand = root[:h]
				_, lib = gorgeDeal(tab, r, root[h:], 0)
			} else {
				hand, lib = gorgeDeal(tab, r, root, h)
			}
			want := slices.Concat(hand, lib)
			if !slices.Equal(got, want) {
				t.Fatalf("world %d seat %d: dealt %v, gorge deals %v", i, p, got, want)
			}
			moved = moved || !slices.Equal(got, root)
		}
	}
	if !moved {
		t.Fatal("no world dealt anything but the root's own order")
	}
}

// departedGame is a three-seat game, past the point where seat 1 has left it,
// with seats 0 and 2 still playing and holding hidden cards.
func departedGame(t *testing.T) *dirac.State {
	t.Helper()
	var decks [dirac.MaxSeats][]dirac.CardID
	for p := range decks {
		decks[p] = vanilla.Decks[p%len(vanilla.Decks)]
	}
	var d dirac.Decision
	for seed := uint64(0); seed < 200; seed++ {
		s := new(dirac.State)
		s.InitN(vanilla.Table, decks, 3, seed, dirac.Config{})
		pol := dirac.NewRandomPolicy(seed)
		for i := 0; i < 4000 && !s.Over(); i++ {
			s.StepInto(&d)
			if d.Kind == dirac.DkNone {
				break
			}
			if s.FeatLost(1) && !s.FeatLost(0) && !s.FeatLost(2) && s.HandSize(2) > 0 && s.LibrarySize(2) > 1 {
				return s
			}
			s.Apply(pol.Pick(&d))
		}
	}
	t.Fatal("no three-seat game in which seat 1 leaves first")
	return nil
}

// TestRedealSkipsADepartedSeat: the deal draws nothing for a seat that has
// left the game (gorge NewRedealer plans no deal for it), so a later seat's
// cards come from the stream where the seat before the departed one left it.
// The closed-list draw is the one that would consume the stream for an empty
// seat: it picks a corpus list first.
func TestRedealSkipsADepartedSeat(t *testing.T) {
	s := departedGame(t)
	if n := s.HandSize(1) + s.LibrarySize(1); n != 0 {
		t.Fatalf("the departed seat holds %d hidden cards, want none", n)
	}
	opts := DefaultOptions()
	opts.ClosedList = true
	sr := NewSearcher(opts, nil, nil)
	sr.Belief = NewBelief(s.Table(), vanilla.Decks[:])
	sr.seat = 0
	if !sr.closedList() {
		t.Fatal("the deal does not draw from the closed list")
	}
	moved := false
	for i := 0; i < 8; i++ {
		a, b := redealSeed(uint64(i)*0x9e37, i)
		var got, want dirac.State
		got.CopyFrom(s)
		sr.redeal(&got, a, b)
		// seats 0 and 2 alone, on one stream
		want.CopyFrom(s)
		r := dirac.NewRand(a, b)
		sr.dealLibrary(&want, 0, &r)
		var seen [2 * dirac.MaxDeck]dirac.CardID
		ns := want.SeenCards(2, sr.seat, seen[:])
		slices.Sort(seen[:ns])
		var mask uint8
		for _, c := range seen[:ns] {
			mask |= CardColours(want.Table(), c)
		}
		pool := make([]dirac.CardID, want.HandSize(2)+want.LibrarySize(2))
		sr.Belief.deal(&r, seen[:ns], mask, len(pool), pool)
		want.DealHidden(2, &r, pool)
		for p := uint8(0); p < 3; p++ {
			if g, w := hiddenOf(&got, p), hiddenOf(&want, p); !slices.Equal(g, w) {
				t.Fatalf("world %d seat %d: dealt %v, the stream without seat 1 deals %v", i, p, g, w)
			}
		}
		moved = moved || !slices.Equal(hiddenOf(&got, 2), hiddenOf(s, 2))
	}
	if !moved {
		t.Fatal("no world dealt the later seat anything but the root's own order")
	}
}
