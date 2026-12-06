package dirac

import "github.com/adams-shaun/gorge/dirac/kop"

// CR 702.19b: a trampler's controller divides its combat damage among its
// blockers and the player, planeswalker or battle it attacks, the attacked
// recipient taking a point only once every blocker holds its lethal. gorge
// (engine/rules/combat_trample_division.go) poses it as the combat damage
// division with the attacked recipient as one more bin after the blockers:
// the legal splits in lexicographic order of (blocker shares in block order,
// recipient's share), asked when there are two to 128 of them. Without a live
// recipient (a planeswalker or battle gone) it is a plain division among the
// blockers. The answer stores each blocker's share (divAmtFor); combatDamage's
// divDone branch already sends the rest to the recipient.

// blockerLethal is what attacker damage blocker b still needs to be lethal
// (gorge lethalDamageNeed): its lethal threshold less its marked damage, 1
// with deathtouch, 0 once a deathtouch mark is on it.
func (s *State) blockerLethal(k *prep, b Slot, dt bool) int {
	bp, t := s.pt(k, b)
	lethal := s.lethalThreshold(k, b, bp, t) - int(s.perms[b].damage)
	if dt {
		if s.perms[b].flags&pfDeathtouched != 0 {
			lethal = 0
		} else if lethal > 1 {
			lethal = 1
		}
	}
	if lethal < 0 {
		lethal = 0
	}
	return lethal
}

// trampleDiv reports whether attacker a's damage divides as a trampler's and
// fills its blockers' lethal amounts in block order: nb live blockers (at
// least one), hasDef when the attacked recipient is still there.
func (s *State) trampleDiv(k *prep, a Slot, lethal *[MaxPerm]uint8) (nb int, hasDef, ok bool) {
	kw := s.kw(k, a)
	if kw&kop.KwTrample == 0 || s.perms[a].flags&pfAttacking == 0 {
		return 0, false, false
	}
	var bl [MaxPerm]Slot
	nb = s.liveBlockers(a, &bl)
	if nb == 0 {
		return 0, false, false
	}
	dt := kw&kop.KwDeathtouch != 0
	for i := range nb {
		l := s.blockerLethal(k, bl[i], dt)
		if l > 255 {
			l = 255
		}
		lethal[i] = uint8(l)
	}
	hasDef = (isPlayerOrNone(s.perms[a].atk) && !s.defLeft(s.perms[a].atk)) || s.attackedPerm(k, a) != NoSlot
	return nb, hasDef, true
}

// TrampleSplits is the number of legal trampler splits of p damage over the
// n blockers whose lethal amounts lethal[:n] holds (gorge
// trampleDivisionCount): every split over the blockers alone, plus, with an
// attacked recipient, every split that gives each blocker its lethal and the
// recipient at least one point. Saturates above 128.
func TrampleSplits(p int, lethal []uint8, hasDef bool) int {
	c := splits(p, len(lethal))
	if hasDef {
		if r := p - 1 - sumU8(lethal); r >= 0 {
			c += splits(r, len(lethal)+1)
		}
	}
	if c > 128 {
		return 129
	}
	return c
}

func sumU8(v []uint8) int {
	t := 0
	for _, x := range v {
		t += int(x)
	}
	return t
}

// trampleTail counts the legal completions once blockers [0, j) are fixed
// with r damage left: the blocker-only splits of r over blockers [j, n), and
// (when hasDef and every fixed blocker met its lethal, ok) the splits that
// give each remaining blocker its lethal and the recipient at least one.
func trampleTail(r int, lethal []uint8, j int, hasDef, ok bool) int {
	n := len(lethal)
	c := 0
	if n-j == 0 {
		if r == 0 {
			c = 1
		}
	} else {
		c = splits(r, n-j)
	}
	if hasDef && ok {
		if rr := r - 1 - sumU8(lethal[j:]); rr >= 0 {
			c += splits(rr, n-j+1)
		}
	}
	return c
}

// TrampleSplitAt writes legal trampler split number idx of p damage into out,
// in gorge's order (trampleSplits): the lethal-first default split first when
// it is legal, then the others in lexicographic order. One share per blocker,
// then the attacked recipient's when hasDef. It returns how many shares it
// wrote.
func TrampleSplitAt(p int, lethal []uint8, hasDef bool, idx int, out []uint8) int {
	var def [MaxPerm + 1]uint8
	if n, ok := trampleDefault(p, lethal, hasDef, def[:]); ok {
		if idx == 0 {
			copy(out, def[:n])
			return n
		}
		idx--
		if idx >= trampleRank(p, lethal, hasDef, def[:n]) {
			idx++
		}
	}
	return trampleLexAt(p, lethal, hasDef, idx, out)
}

// trampleDefault writes gorge's trampleDefaultSplit: each blocker its lethal
// (or what is left) in block order, the rest to the attacked recipient. ok is
// false when there is no recipient and something is left (no legal split).
func trampleDefault(p int, lethal []uint8, hasDef bool, out []uint8) (int, bool) {
	rem := p
	for i, l := range lethal {
		g := min(int(l), rem)
		out[i] = uint8(g)
		rem -= g
	}
	if hasDef {
		out[len(lethal)] = uint8(rem)
		return len(lethal) + 1, true
	}
	return len(lethal), rem == 0
}

// trampleRank is split sp's index in the lexicographic order trampleLexAt
// decodes.
func trampleRank(p int, lethal []uint8, hasDef bool, sp []uint8) int {
	n := len(lethal)
	ok := true
	r := 0
	for j := 0; j < n; j++ {
		if j == n-1 && !hasDef {
			break // the last blocker takes what is left
		}
		for x := 0; x < int(sp[j]); x++ {
			r += trampleTail(p-x, lethal, j+1, hasDef, ok && x >= int(lethal[j]))
		}
		ok = ok && int(sp[j]) >= int(lethal[j])
		p -= int(sp[j])
	}
	return r
}

// trampleLexAt is TrampleSplitAt over the lexicographic order alone.
func trampleLexAt(p int, lethal []uint8, hasDef bool, idx int, out []uint8) int {
	n := len(lethal)
	ok := true
	for j := 0; j < n; j++ {
		last := j == n-1 && !hasDef
		for x := 0; x <= p; x++ {
			if last && x != p {
				continue
			}
			okx := ok && x >= int(lethal[j])
			c := trampleTail(p-x, lethal, j+1, hasDef, okx)
			if idx < c {
				out[j] = uint8(x)
				p -= x
				ok = okx
				break
			}
			idx -= c
		}
	}
	if hasDef {
		out[n] = uint8(p)
		return n + 1
	}
	return n
}

// FeatTrampleSplit is split number idx of the pending division when it is a
// trampler's (CR 702.19b): one share per blocker in block order, then the
// attacked recipient's when it is there. ok is false for any other division.
func (s *State) FeatTrampleSplit(idx int, out *[MaxPerm + 1]uint8) (n int, ok bool) {
	if s.divA == NoSlot || s.perms[s.divA].flags&pfBlocking != 0 {
		return 0, false
	}
	var lethal [MaxPerm]uint8
	nb, hasDef, tr := s.trampleDiv(s.k(), s.divA, &lethal)
	if !tr {
		return 0, false
	}
	return TrampleSplitAt(int(s.divRem), lethal[:nb], hasDef, idx, out[:]), true
}

// FeatDivisionRecipient is the pending trampler division's attacked recipient
// (the last share of FeatTrampleSplit): a player's seat, or the planeswalker
// or battle object.
func (s *State) FeatDivisionRecipient() (o Obj, seat uint8, isPlayer bool) {
	if s.divA == NoSlot {
		return NoObj, 0, false
	}
	if t := s.perms[s.divA].atk; isPlayerOrNone(t) {
		return NoObj, CodeSeat(t), true
	}
	if q := s.attackedPerm(s.k(), s.divA); q != NoSlot {
		return s.perms[q].obj, 0, false
	}
	return NoObj, 0, false
}
