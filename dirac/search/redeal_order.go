package search

import (
	"slices"
	"strings"

	"github.com/adams-shaun/gorge/dirac"
)

// The open-list deal draws gorge's stream (bots/searchprobe redeal.go
// redealPlayer): both of its shuffles start from the cards' canonical
// (name) order, the hand shuffle is drawn even when nothing is dealt to the
// hand, and the library shuffle starts from the undealt cards in name order,
// not from where the hand shuffle left them. With the same (a, b) seed the
// two engines then deal the same names to the same hand and library slots.

// dealOpen deals player p's hand and library from the cards they hold now:
// their positions in name order are shuffled, the first hand-size go to the
// hand, the rest stay in name order and are shuffled into the library top
// first.
func (sr *Searcher) dealOpen(s *dirac.State, p uint8, r *dirac.Rand) {
	n := s.HiddenCards(p, sr.pool[:])
	pool := sr.pool[:n]
	sr.byName(s, pool)
	// a position's draws are a card's: they depend on the length alone
	var pos, out [2 * dirac.MaxDeck]dirac.CardID
	var dealt [2 * dirac.MaxDeck]bool
	for i := range pool {
		pos[i] = dirac.CardID(i)
	}
	r.ShuffleCards(pos[:n])
	h := min(s.HandSize(p), n)
	for i, k := range pos[:h] {
		out[i], dealt[k] = pool[k], true
	}
	m := h
	for k, c := range pool {
		if !dealt[k] {
			out[m] = c
			m++
		}
	}
	r.ShuffleCards(out[h:n])
	copy(pool, out[:n])
	s.DealHiddenOrdered(p, pool)
}

// dealLibrary deals player p's library alone (its hand is known to the
// searching seat: the seat's own, or a hand revealed to it). gorge's hand
// shuffle is still drawn over the library's cards, then the library is
// shuffled from name order.
func (sr *Searcher) dealLibrary(s *dirac.State, p uint8, r *dirac.Rand) {
	h := s.HandSize(p)
	n := s.HiddenCards(p, sr.pool[:])
	lib := sr.pool[h:n]
	r.ShuffleCards(lib) // gorge's hand shuffle: its draws depend on the length alone
	sr.byName(s, lib)
	r.ShuffleCards(lib)
	s.DealLibrary(p, lib)
}

// byName sorts cards by printed name (gorge sortByName), then card.
func (sr *Searcher) byName(s *dirac.State, cards []dirac.CardID) {
	t := s.Table()
	if sr.rankTab != t {
		sr.rankTab = t
		sr.nameRank, sr.byRank = nameOrder(t)
	}
	// integer keys: this runs several times per simulation
	var keys [2 * dirac.MaxDeck]uint32
	for i, c := range cards {
		keys[i] = sr.nameRank[c]
	}
	slices.Sort(keys[:len(cards)])
	for i := range cards {
		cards[i] = sr.byRank[keys[i]]
	}
}

// nameOrder orders the table's cards by name, then card: rank is each card's
// position in that order and byRank the card at each position.
func nameOrder(t *dirac.Table) (rank []uint32, byRank []dirac.CardID) {
	byRank = make([]dirac.CardID, len(t.Cards))
	for i := range byRank {
		byRank[i] = dirac.CardID(i)
	}
	slices.SortStableFunc(byRank, func(x, y dirac.CardID) int {
		return strings.Compare(t.CardName(x), t.CardName(y))
	})
	rank = make([]uint32, len(byRank))
	for i, c := range byRank {
		rank[c] = uint32(i)
	}
	return rank, byRank
}
