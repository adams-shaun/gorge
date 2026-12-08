// Portable canon-heuristic bot policy: one pure function of BotView, sorted
// canonical options, and game seed, ported line for line from
// crates/gx-oracle/src/canon/heuristic.rs of the gaussian repository
// (tools/xengine/parity/golden/heuristic.tsv holds the golden vectors this
// port is tested against).
//
// # Rules (in order; the first that yields an index answers)
//
//   - KindMulligan: count Hand entries with TypeLand; first ActKeep if
//     v.Mulligans >= 1 or 2 <= lands <= 5, else first ActMulligan; else 0.
//   - KindPriority: pass = first ActPass, else 0. Non-empty stack -> pass.
//     Active == seat and StepPrecombatMain | StepPostcombatMain: first
//     ActPlayLand, else ActCast whose fact(A) lacks TypeInstant with highest
//     ManaValue, else pass. Active != seat and StepEnd: ActCast whose fact(A)
//     has TypeInstant with highest ManaValue, else pass. Otherwise pass.
//     Never ActActivate.
//   - KindAttack: na = first ActNoAttack, else 0. Focus F: live opponent with
//     lowest Life (ties broken in ascending seat order by
//     Draw(seed, seat, uint64(turn), FocusSalt, count)). ai = first ActAttack
//     with B == F. If c = row(options[0].A) has pw(c) > 0 and either lethal
//     untapped non-defender non-sick-or-haste friendly power >= Life(F) or no
//     untapped F blocker can block, survive, and kill c, answer ai; else na.
//   - KindBlock (one pick list of ActBlock pairs, then ActDone): done = first
//     ActDone, else 0. Blockers are taken in ascending ref; for each, candidates
//     are its ActBlock options whose attacker has a row, is not in Declared's
//     Other, and lacks KwMenace. (1) candidate where blocker survives and kills
//     attacker, highest pw; (2) if unblocked incoming attacking seat >=
//     Life(seat), candidate with highest pw; (3) the next blocker. When no
//     blocker yields a candidate, done.
//   - KindChoose: if any ActTarget option: (1) live opponent seat with lowest
//     Life; (2) opponent creature with highest pw; (3) own creature with
//     highest pw; else 0.
//   - KindOrder, any other: 0.
//
// # Deliberately not done
//
// Activated abilities, responses on a non-empty stack, X and modes (index 0),
// trigger order, planeswalker or battle attacks, double blocks, first strike,
// double strike, trample, lifelink, indestructible, effect prediction, keeping
// blockers home, memory between decisions.
package xcanon

// CanonHeuristicName is the canonical policy name for CanonHeuristic.
const CanonHeuristicName = "canon-heuristic"

// FocusSalt is the domain-separation salt for canon-heuristic's focus-opponent
// tiebreak (the eight big-endian ASCII bytes "tiebreak", matching
// gx_policy::seed::tag::TIEBREAK).
const FocusSalt uint64 = 0x746965627265616b

// Draw is the stateless salted draw matching gaussian's canon::seed::draw:
// Reduce(Child(DecisionSeed(gameSeed, seat, ordinal), salt), bound).
func Draw(gameSeed uint64, seat uint8, ordinal, salt uint64, bound uint32) uint32 {
	return Reduce(Child(DecisionSeed(gameSeed, seat, ordinal), salt), bound)
}

// CanonHeuristic is the stateless portable heuristic over a BotView, sorted
// canonical options, decision kind, unused purpose (kept for symmetry with
// CanonPolicy.Pick), and game seed.
//
// Integer only, no allocation, never panics. Returns 0 when options is empty
// or v is nil; otherwise always returns an index strictly below len(options).
//
// Deliberately not done: activated abilities, responses on a non-empty stack,
// X and modes (index 0), trigger order, planeswalker or battle attacks, double
// blocks, first strike, double strike, trample, lifelink, indestructible,
// effect prediction, keeping blockers home, memory between decisions.
func CanonHeuristic(v *BotView, options []uint64, kind uint8, purpose uint64, seed uint64) uint16 {
	_ = purpose
	if v == nil || len(options) == 0 {
		return 0
	}
	switch kind {
	case KindMulligan:
		return heuristicMulligan(v, options)
	case KindPriority:
		return heuristicPriority(v, options)
	case KindAttack:
		return heuristicAttack(v, options, seed)
	case KindBlock:
		return heuristicBlock(v, options)
	case KindChoose:
		return heuristicChoose(v, options)
	default:
		return 0
	}
}

func firstAct(options []uint64, targetAct uint8) (uint16, bool) {
	for i, code := range options {
		if Unpack(code).Act == targetAct {
			if i > 0xFFFF {
				return 0, false
			}
			return uint16(i), true
		}
	}
	return 0, false
}

func rowCount(v *BotView) int {
	n := len(v.Projection.Battlefield)
	if len(v.Perm) < n {
		n = len(v.Perm)
	}
	return n
}

func findRow(v *BotView, objRef uint16) (int, bool) {
	n := rowCount(v)
	for i := 0; i < n; i++ {
		if v.Projection.Battlefield[i].ObjRef == objRef {
			return i, true
		}
	}
	return 0, false
}

func isLive(v *BotView, seat int) bool {
	return seat >= 0 && seat < len(v.Projection.Seats) && v.Projection.Seats[seat].Lost == 0
}

func permPower(v *BotView, i int) int32 {
	return int32(v.Perm[i].Power)
}

func permRemainingToughness(v *BotView, i int) int32 {
	return int32(v.Perm[i].Toughness) - int32(v.Projection.Battlefield[i].Damage)
}

func permHasKw(v *BotView, i int, mask uint8) bool {
	return (v.Perm[i].Keywords & mask) != 0
}

func permIsCreature(v *BotView, i int) bool {
	return (v.Perm[i].Types & TypeCreature) != 0
}

func permIsUntapped(v *BotView, i int) bool {
	return v.Projection.Battlefield[i].Tapped == 0
}

func permController(v *BotView, i int) uint8 {
	return v.Projection.Battlefield[i].Controller
}

func cardFact(v *BotView, card uint16) (uint8, uint8) {
	for i := range v.Hand {
		if v.Hand[i].Card == card {
			return v.Hand[i].ManaValue, v.Hand[i].Types
		}
	}
	for i := range v.Castable {
		if v.Castable[i].Card == card {
			return v.Castable[i].ManaValue, v.Castable[i].Types
		}
	}
	return 0, 0
}

func permSurvives(v *BotView, x, y int) bool {
	py := permPower(v, y)
	return py <= 0 || (!permHasKw(v, y, KwDeathtouch) && py < permRemainingToughness(v, x))
}

func permKills(v *BotView, x, y int) bool {
	px := permPower(v, x)
	return px > 0 && (permHasKw(v, x, KwDeathtouch) || px >= permRemainingToughness(v, y))
}

func isDeclaredAttacker(v *BotView, attackerRef uint16) bool {
	for i := range v.Declared {
		if v.Declared[i].Other == attackerRef {
			return true
		}
	}
	return false
}

func heuristicMulligan(v *BotView, options []uint64) uint16 {
	lands := 0
	for i := range v.Hand {
		if (v.Hand[i].Types & TypeLand) != 0 {
			lands++
		}
	}
	want := ActMulligan
	if v.Mulligans >= 1 || (lands >= 2 && lands <= 5) {
		want = ActKeep
	}
	idx, _ := firstAct(options, want)
	return idx
}

func bestCast(v *BotView, options []uint64, wantInstant bool) (uint16, bool) {
	var bestMV uint8
	var bestIdx uint16
	have := false
	for i, code := range options {
		u := Unpack(code)
		if u.Act != ActCast || i > 0xFFFF {
			continue
		}
		mv, types := cardFact(v, u.A)
		isInstant := (types & TypeInstant) != 0
		if isInstant == wantInstant && (!have || mv > bestMV) {
			bestMV = mv
			bestIdx = uint16(i)
			have = true
		}
	}
	return bestIdx, have
}

func heuristicPriority(v *BotView, options []uint64) uint16 {
	pass, _ := firstAct(options, ActPass)
	p := &v.Projection
	if len(p.Stack) != 0 {
		return pass
	}
	if p.Active == v.Seat && (p.Step == StepPrecombatMain || p.Step == StepPostcombatMain) {
		if i, ok := firstAct(options, ActPlayLand); ok {
			return i
		}
		if i, ok := bestCast(v, options, false); ok {
			return i
		}
		return pass
	}
	if p.Active != v.Seat && p.Step == StepEnd {
		if i, ok := bestCast(v, options, true); ok {
			return i
		}
		return pass
	}
	return pass
}

func focusOpponent(v *BotView, seed uint64) (int, bool) {
	me := int(v.Seat)
	have := false
	var minLife int32
	var count uint32
	first := 0
	for s := range v.Projection.Seats {
		sp := &v.Projection.Seats[s]
		if s == me || sp.Lost != 0 {
			continue
		}
		if !have || sp.Life < minLife {
			minLife = sp.Life
			have = true
			count = 1
			first = s
		} else if sp.Life == minLife {
			if count < 0xFFFFFFFF {
				count++
			}
		}
	}
	if !have {
		return 0, false
	}
	if count == 1 {
		return first, true
	}
	pick := Draw(seed, v.Seat, uint64(v.Projection.Turn), FocusSalt, count)
	var seen uint32
	for s := range v.Projection.Seats {
		sp := &v.Projection.Seats[s]
		if s == me || sp.Lost != 0 || sp.Life != minLife {
			continue
		}
		if seen == pick {
			return s, true
		}
		seen++
	}
	return first, true
}

func isLethalAttack(v *BotView, focus int) bool {
	n := rowCount(v)
	var total int64
	for i := 0; i < n; i++ {
		ready := (v.Perm[i].Status&StatusSick) == 0 || permHasKw(v, i, KwHaste)
		if permController(v, i) == v.Seat &&
			permIsCreature(v, i) &&
			permIsUntapped(v, i) &&
			!permHasKw(v, i, KwDefender) &&
			ready {
			p := permPower(v, i)
			if p > 0 {
				total += int64(p)
			}
		}
	}
	return total >= int64(v.Projection.Seats[focus].Life)
}

func isSafeAttack(v *BotView, c, focus int) bool {
	n := rowCount(v)
	atkFlying := permHasKw(v, c, KwFlying)
	for j := 0; j < n; j++ {
		if int(permController(v, j)) != focus || !permIsCreature(v, j) || !permIsUntapped(v, j) {
			continue
		}
		canBlock := !atkFlying || permHasKw(v, j, KwFlying) || permHasKw(v, j, KwReach)
		if canBlock && permSurvives(v, j, c) && permKills(v, j, c) {
			return false
		}
	}
	return true
}

func heuristicAttack(v *BotView, options []uint64, seed uint64) uint16 {
	na, _ := firstAct(options, ActNoAttack)
	focus, ok := focusOpponent(v, seed)
	if !ok || focus > 0xFFFF {
		return na
	}
	focusRef := uint16(focus)
	var ai uint16
	haveAI := false
	for i, code := range options {
		u := Unpack(code)
		if u.Act == ActAttack && u.B == focusRef && i <= 0xFFFF {
			ai = uint16(i)
			haveAI = true
			break
		}
	}
	if !haveAI {
		return na
	}
	c, ok := findRow(v, Unpack(options[0]).A)
	if !ok {
		return na
	}
	if permPower(v, c) <= 0 {
		return na
	}
	if isLethalAttack(v, focus) || isSafeAttack(v, c, focus) {
		return ai
	}
	return na
}

func incomingDamage(v *BotView) int64 {
	meRef := uint16(v.Seat)
	n := rowCount(v)
	var total int64
	for i := 0; i < n; i++ {
		if (v.Perm[i].Status&StatusAttacking) != 0 &&
			v.Perm[i].Combat == meRef &&
			!isDeclaredAttacker(v, v.Projection.Battlefield[i].ObjRef) {
			p := permPower(v, i)
			if p > 0 {
				total += int64(p)
			}
		}
	}
	return total
}

// heuristicBlock reads the block pick list (BLOCK pairs sorted by blocker, then
// DONE): the first blocker in ascending ref whose own pairs yield a block, else
// DONE.
func heuristicBlock(v *BotView, options []uint64) uint16 {
	done, _ := firstAct(options, ActDone)
	for start := 0; start < len(options); {
		blocker := Unpack(options[start]).A
		end := start + 1
		for end < len(options) && Unpack(options[end]).A == blocker {
			end++
		}
		if Unpack(options[start]).Act == ActBlock {
			if idx, ok := heuristicBlockOf(v, options, start, end); ok {
				return idx
			}
		}
		start = end
	}
	return done
}

// heuristicBlockOf is the pair of one blocker (options[start:end]) the heuristic
// takes, if any.
func heuristicBlockOf(v *BotView, options []uint64, start, end int) (uint16, bool) {
	b, ok := findRow(v, Unpack(options[start]).A)
	if !ok {
		return 0, false
	}
	var bestFreePw, bestAnyPw int32
	var bestFreeIdx, bestAnyIdx uint16
	haveFree, haveAny := false, false
	for i := start; i < end; i++ {
		u := Unpack(options[i])
		if u.Act != ActBlock || isDeclaredAttacker(v, u.B) || i > 0xFFFF {
			continue
		}
		t, ok := findRow(v, u.B)
		if !ok || permHasKw(v, t, KwMenace) {
			continue
		}
		pt := permPower(v, t)
		if permSurvives(v, b, t) && permKills(v, b, t) && (!haveFree || pt > bestFreePw) {
			bestFreePw = pt
			bestFreeIdx = uint16(i)
			haveFree = true
		}
		if !haveAny || pt > bestAnyPw {
			bestAnyPw = pt
			bestAnyIdx = uint16(i)
			haveAny = true
		}
	}
	if haveFree {
		return bestFreeIdx, true
	}
	if int(v.Seat) < len(v.Projection.Seats) &&
		incomingDamage(v) >= int64(v.Projection.Seats[v.Seat].Life) &&
		haveAny {
		return bestAnyIdx, true
	}
	return 0, false
}

func heuristicChoose(v *BotView, options []uint64) uint16 {
	me := v.Seat
	var oppSeatLife, oppCrePw, ownCrePw int32
	var oppSeatIdx, oppCreIdx, ownCreIdx uint16
	haveOppSeat, haveOppCre, haveOwnCre := false, false, false
	for i, code := range options {
		u := Unpack(code)
		if u.Act != ActTarget || i > 0xFFFF {
			continue
		}
		if IsSeatRef(u.B) {
			s := int(u.B)
			if u.B != uint16(me) && isLive(v, s) {
				life := v.Projection.Seats[s].Life
				if !haveOppSeat || life < oppSeatLife {
					oppSeatLife = life
					oppSeatIdx = uint16(i)
					haveOppSeat = true
				}
			}
		} else if r, ok := findRow(v, u.B); ok && permIsCreature(v, r) {
			p := permPower(v, r)
			if permController(v, r) != me {
				if !haveOppCre || p > oppCrePw {
					oppCrePw = p
					oppCreIdx = uint16(i)
					haveOppCre = true
				}
			} else {
				if !haveOwnCre || p > ownCrePw {
					ownCrePw = p
					ownCreIdx = uint16(i)
					haveOwnCre = true
				}
			}
		}
	}
	if haveOppSeat {
		return oppSeatIdx
	}
	if haveOppCre {
		return oppCreIdx
	}
	if haveOwnCre {
		return ownCreIdx
	}
	return 0
}
