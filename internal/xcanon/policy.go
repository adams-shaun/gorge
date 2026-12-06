package xcanon

// CanonCtx is the context a CanonPolicy receives at each canonical decision.
type CanonCtx struct {
	Seed       uint64
	Seat       uint8
	K          uint32
	Turn       uint16
	Step       uint8
	Active     uint8
	StackEmpty bool
	Live       uint8
	Commanders [MaxSeats]uint8
}

// CanonPolicy is a pure parity policy over sorted canonical action options.
type CanonPolicy interface {
	// Reset clears per-game memory for a new game and seat.
	Reset(seed uint64, seat uint8)
	// Pick returns the chosen index into the sorted options (0 when empty).
	Pick(options []uint64, kind uint8, purpose uint64, cx *CanonCtx) uint16
}

// CanonFixed is the primary parity policy: deterministic rules over object
// refs.
type CanonFixed struct {
	turn        uint16
	activations uint8
}

// NewCanonFixed returns a fresh CanonFixed.
func NewCanonFixed() *CanonFixed {
	return &CanonFixed{turn: 0xFFFF}
}

func findAct(options []uint64, target uint8) (uint16, bool) {
	for i, code := range options {
		if Unpack(code).Act == target {
			return uint16(i), true
		}
	}
	return 0, false
}

func findActOr0(options []uint64, target uint8) uint16 {
	i, _ := findAct(options, target)
	return i
}

func (p *CanonFixed) pickPriority(options []uint64, cx *CanonCtx) uint16 {
	if cx.Active == cx.Seat && cx.StackEmpty {
		if cx.Step == StepPrecombatMain {
			if i, ok := findAct(options, ActPlayLand); ok {
				return i
			}
			cmdN := cx.Commanders[int(cx.Seat)%MaxSeats]
			for i, code := range options {
				u := Unpack(code)
				if u.Act != ActCast {
					continue
				}
				seat, ok := DealtSeat(u.A)
				if !ok || seat != cx.Seat {
					continue
				}
				if pos, ok := DealtPos(u.A); ok && pos < cmdN {
					return uint16(i)
				}
			}
		} else if cx.Step == StepPostcombatMain {
			if i, ok := findAct(options, ActCast); ok {
				return i
			}
			if p.turn != cx.Turn {
				p.turn = cx.Turn
				p.activations = 0
			}
			if p.activations < 4 {
				if i, ok := findAct(options, ActActivate); ok {
					p.activations++
					return i
				}
			}
		}
	}
	if i, ok := findAct(options, ActPass); ok {
		return i
	}
	return 0
}

func pickAttack(options []uint64, cx *CanonCtx) uint16 {
	var bestOpp, bestOppIdx uint16
	haveOpp := false
	var firstAtk uint16
	haveFirst := false
	for i, code := range options {
		u := Unpack(code)
		if u.Act != ActAttack {
			continue
		}
		if !haveFirst {
			firstAtk = uint16(i)
			haveFirst = true
		}
		if IsSeatRef(u.B) && uint8(u.B) != cx.Seat && (cx.Live&(uint8(1)<<u.B)) != 0 {
			if !haveOpp || u.B < bestOpp {
				bestOpp, bestOppIdx = u.B, uint16(i)
				haveOpp = true
			}
		}
	}
	if haveOpp {
		return bestOppIdx
	}
	if haveFirst {
		return firstAtk
	}
	return findActOr0(options, ActNoAttack)
}

func pickTarget(options []uint64, cx *CanonCtx) uint16 {
	var oppSeat, oppSeatIdx uint16
	haveSeat := false
	var oppObj uint16
	haveObj := false
	for i, code := range options {
		u := Unpack(code)
		if u.Act != ActTarget {
			continue
		}
		if IsSeatRef(u.B) && uint8(u.B) != cx.Seat {
			if !haveSeat || u.B < oppSeat {
				oppSeat, oppSeatIdx = u.B, uint16(i)
				haveSeat = true
			}
		} else if !haveObj {
			if owner, ok := FlagOwner(u.Flags); ok && owner != cx.Seat {
				oppObj = uint16(i)
				haveObj = true
			}
		}
	}
	if haveSeat {
		return oppSeatIdx
	}
	if haveObj {
		return oppObj
	}
	return 0
}

// Reset implements CanonPolicy.
func (p *CanonFixed) Reset(seed uint64, seat uint8) {
	p.turn = 0xFFFF
	p.activations = 0
}

// Pick implements CanonPolicy.
func (p *CanonFixed) Pick(options []uint64, kind uint8, purpose uint64, cx *CanonCtx) uint16 {
	if len(options) == 0 {
		return 0
	}
	switch kind {
	case KindMulligan:
		return findActOr0(options, ActKeep)
	case KindPriority:
		return p.pickPriority(options, cx)
	case KindAttack:
		return pickAttack(options, cx)
	case KindBlock:
		return findActOr0(options, ActNoBlock)
	case KindChoose:
		return pickTarget(options, cx)
	}
	return 0
}

// CanonRandom is the secondary parity policy: a stateless uniform draw using
// the shared seeding contract (DecisionSeed reduced into 0..n).
type CanonRandom struct{}

// Reset implements CanonPolicy.
func (CanonRandom) Reset(seed uint64, seat uint8) {}

// Pick implements CanonPolicy.
func (CanonRandom) Pick(options []uint64, kind uint8, purpose uint64, cx *CanonCtx) uint16 {
	if len(options) == 0 {
		return 0
	}
	d := DecisionSeed(cx.Seed, cx.Seat, uint64(cx.K))
	return uint16(Reduce(d, uint32(len(options))))
}
