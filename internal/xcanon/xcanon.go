// Package xcanon is the engine-neutral canonical vocabulary for cross-engine
// parity runs, ported line for line from the contract in
// crates/gx-oracle/src/canon.rs and trace.rs of the gaussian repository
// (tools/xengine/parity/golden/ holds the vectors this port is tested
// against). It imports nothing outside the standard library and never ranges
// over a map, so every byte it writes is a pure function of its arguments.
//
// # Object ref (uint16)
//
//	0..=7                 seat s
//	16 + seat*128 + pos   dealt card: pos counts the seat's commanders, then
//	                      opening hand, then library top first, as listed in
//	                      the start file
//	0x4000 + n            n-th object created during play
//	0xFFFF                RefNone (not attached, no object)
//
// # Canonical action (uint64)
//
// act<<56 | a<<40 | b<<24 | x<<8 | flags. flags bits 0..3 carry
// owner_seat+1 of the object in a (b for Target and Attack), 0 when not an
// object. Options of a decision are sorted ascending; the choice index is
// the position in that sorted list.
//
// # Grain rules (the adapters' obligations)
//
//  1. Mana abilities are never listed as options.
//  2. Payment uses the engine's auto-pay, or the canonical payment rule:
//     coloured symbols first in W, U, B, R, G order, then generic; each paid
//     from the untapped source with the lowest ref that produces it.
//  3. A decision with one option is elided and counted.
//  4. Attackers and blockers are asked one creature at a time in ascending ref.
//  5. Cast choices follow CR 601.2 order: modes, X, targets in order, division.
//  6. Trigger order is one placement per decision.
//
// # Arrange, division and unless
//
// Three decision kinds are a sequence of small decisions, never one large
// option list (as a multi-discard is already one decision per card).
//
// Arrange (KindArrange, CR 701.22 scry, CR 701.25 surveil) is two phases over
// the cards one ask offers. Phase one is one decision per card in ascending
// canonical ref order whose options are the destinations that card may take:
// ActTop (the card stays on top, in the order phase two gives), ActBottom (the
// bottom of its owner's library) or ActGraveyard (its owner's graveyard); the
// card is in A and its owner in Flags. A destination the ask's bounds force is
// the decision's only option and is elided. Phase two is one decision per
// position of the cards sent ActTop: ActNextOnTop with the card in A, the first
// position naming the next card drawn, the last position elided.
//
// Division (KindDivision, CR 601.2d, CR 510.1c) is one decision per point of
// damage: ActAssign with the recipient in B (a target's ref, or a seat ref for
// a player) and that recipient's owner in Flags, options ascending so the
// recipients come in canonical ref order. Combat damage has no floor, so its
// sequence is one pick per point; a total divided among targets gives each
// target one point first, so its sequence places only the points above it.
//
// Unless (KindUnless, CR 118.12) is the two-option election ActPay or
// ActDecline; the payment a ActPay leads to is the ordinary payment decisions.
package xcanon

import "sort"

// Limits of the canonical vocabulary.
const (
	MaxSeats     = 8
	MaxDeckCards = 128
	MaxDeckName  = 128
)

// Ref bases.
const (
	DealtBase   uint16 = 16
	DealtStride uint16 = 128
	CreatedBase uint16 = 0x4000
	RefNone     uint16 = 0xFFFF
)

// SeatRef is the object ref of seat s.
func SeatRef(seat uint8) uint16 { return uint16(seat) }

// IsSeatRef reports whether r names a seat (0..=7).
func IsSeatRef(r uint16) bool { return r < MaxSeats }

// DealtRef is the ref of the dealt card at (seat, pos).
func DealtRef(seat, pos uint8) uint16 {
	return DealtBase + uint16(seat)*DealtStride + uint16(pos)
}

// IsDealtRef reports whether r is a dealt-card ref.
func IsDealtRef(r uint16) bool {
	return r >= DealtBase && r < DealtBase+MaxSeats*DealtStride
}

// DealtSeat is the owner seat of a dealt-card ref.
func DealtSeat(r uint16) (uint8, bool) {
	if IsDealtRef(r) {
		return uint8((r - DealtBase) / DealtStride), true
	}
	return 0, false
}

// DealtPos is the deal position of a dealt-card ref.
func DealtPos(r uint16) (uint8, bool) {
	if IsDealtRef(r) {
		return uint8((r - DealtBase) % DealtStride), true
	}
	return 0, false
}

// CreatedRef is the ref of the n-th object created during play.
func CreatedRef(n uint16) uint16 { return CreatedBase + n }

// IsCreatedRef reports whether r names a created object (RefNone excluded).
func IsCreatedRef(r uint16) bool { return r >= CreatedBase && r != RefNone }

// Canonical action act bytes.
const (
	ActPass     uint8 = 0x00
	ActKeep     uint8 = 0x01
	ActMulligan uint8 = 0x02
	ActPlayLand uint8 = 0x10
	ActCast     uint8 = 0x30
	ActActivate uint8 = 0x40
	ActOrder    uint8 = 0x60
	ActAttack   uint8 = 0x70
	ActNoAttack uint8 = 0x71
	ActBlock    uint8 = 0x80
	ActNoBlock  uint8 = 0x81
	ActTarget   uint8 = 0x90
	ActMode     uint8 = 0x91
	ActNumber   uint8 = 0x92
	ActYes      uint8 = 0xA0
	ActNo       uint8 = 0xA1
	ActPick     uint8 = 0xB0
	ActDone     uint8 = 0xF0
	// ActTop is an arranged card that stays on top (Phase two orders it).
	ActTop uint8 = 0xC0
	// ActBottom is an arranged card that goes to the bottom of its library.
	ActBottom uint8 = 0xC1
	// ActGraveyard is an arranged card that goes to its owner's graveyard.
	ActGraveyard uint8 = 0xC2
	// ActNextOnTop is the next card of the kept cards' order (A is the card).
	ActNextOnTop uint8 = 0xC3
	// ActAssign is one point of damage to the recipient in B.
	ActAssign uint8 = 0xC4
	// ActPay is an unless election: pay the cost.
	ActPay uint8 = 0xC5
	// ActDecline is an unless election: decline.
	ActDecline uint8 = 0xC6
)

// Canonical decision kinds.
const (
	KindPriority uint8 = 0
	KindMulligan uint8 = 1
	KindAttack   uint8 = 2
	KindBlock    uint8 = 3
	KindChoose   uint8 = 4
	KindOrder    uint8 = 5
	KindArrange  uint8 = 6
	KindDivision uint8 = 7
	KindUnless   uint8 = 8
)

// Canonical turn steps (CR 500 to 514).
const (
	StepUntap          uint8 = 0
	StepUpkeep         uint8 = 1
	StepDraw           uint8 = 2
	StepPrecombatMain  uint8 = 3
	StepBeginCombat    uint8 = 4
	StepDeclareAttack  uint8 = 5
	StepDeclareBlock   uint8 = 6
	StepFirstStrike    uint8 = 7
	StepCombatDamage   uint8 = 8
	StepEndCombat      uint8 = 9
	StepPostcombatMain uint8 = 10
	StepEnd            uint8 = 11
	StepCleanup        uint8 = 12
)

// Unpacked holds the fields of a canonical action.
type Unpacked struct {
	Act   uint8
	A     uint16
	B     uint16
	X     uint16
	Flags uint8
}

// Pack packs (act, a, b, x, flags) into a canonical action.
func Pack(act uint8, a, b, x uint16, flags uint8) uint64 {
	return uint64(act)<<56 | uint64(a)<<40 | uint64(b)<<24 | uint64(x)<<8 | uint64(flags)
}

// Unpack splits a canonical action into its fields.
func Unpack(code uint64) Unpacked {
	return Unpacked{
		Act:   uint8(code >> 56),
		A:     uint16(code >> 40),
		B:     uint16(code >> 24),
		X:     uint16(code >> 8),
		Flags: uint8(code),
	}
}

// FlagKicked is flags bit 4 of a CAST: the cast pays its one kicker (CR
// 601.2b, 702.33a). The kicked cast is its own option beside the plain cast of
// the same card, with the same A and X.
const FlagKicked uint8 = 0x10

// OwnerFlag encodes an owner seat into flags bits 0..3 (seat+1, or 0 for
// none). Pass a negative seat for none.
func OwnerFlag(ownerSeat int) uint8 {
	if ownerSeat < 0 {
		return 0
	}
	return uint8(ownerSeat+1) & 0x0F
}

// FlagOwner decodes the owner seat from flags bits 0..3.
func FlagOwner(flags uint8) (uint8, bool) {
	v := flags & 0x0F
	if v == 0 {
		return 0, false
	}
	return v - 1, true
}

// SortOptions sorts canonical action options ascending in place.
func SortOptions(options []uint64) {
	sort.Slice(options, func(i, j int) bool { return options[i] < options[j] })
}

// FNV-1a 64-bit constants.
const (
	FNV1aOffset uint64 = 0xcbf29ce484222325
	FNV1aPrime  uint64 = 0x00000100000001b3
)

// FNV1a64Update folds bytes into an FNV-1a 64-bit state.
func FNV1a64Update(h uint64, b []byte) uint64 {
	for _, c := range b {
		h ^= uint64(c)
		h *= FNV1aPrime
	}
	return h
}

// FNV1a64 is the FNV-1a 64-bit hash of b.
func FNV1a64(b []byte) uint64 { return FNV1a64Update(FNV1aOffset, b) }

// OptionsHash is FNV-1a 64 over the sorted options' little-endian bytes.
func OptionsHash(sorted []uint64) uint64 {
	h := FNV1aOffset
	var buf [8]byte
	for _, o := range sorted {
		for i := 0; i < 8; i++ {
			buf[i] = byte(o >> (8 * i))
		}
		h = FNV1a64Update(h, buf[:])
	}
	return h
}

// RollingInit is the initial state of a game's perf-mode rolling digest.
const RollingInit uint64 = FNV1aOffset

// Rolling folds one trace line (a D, S or E record without its trailing
// newline) and then a newline byte into a game's rolling digest.
func Rolling(state uint64, line []byte) uint64 {
	h := FNV1a64Update(state, line)
	return FNV1a64Update(h, []byte{'\n'})
}

// Seeding contract: matches gaussian's gx-policy seed bit for bit.

// SplitMix64 golden-ratio increment.
const seedGolden uint64 = 0x9e3779b97f4a7c15

// SplitMix64 is one SplitMix64 step from state x.
func SplitMix64(x uint64) uint64 {
	z := x + seedGolden
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// Mix is the combining step splitmix64(a ^ splitmix64(b)).
func Mix(a, b uint64) uint64 { return SplitMix64(a ^ SplitMix64(b)) }

// SeatSeed is game_seed ^ (seat + 1).
func SeatSeed(gameSeed uint64, seat uint8) uint64 { return gameSeed ^ (uint64(seat) + 1) }

// DecisionSeed is mix(seat_seed(game_seed, seat), ordinal).
func DecisionSeed(gameSeed uint64, seat uint8, ordinal uint64) uint64 {
	return Mix(SeatSeed(gameSeed, seat), ordinal)
}

// Child is the domain-separated child stream mix(parent, tag).
func Child(parent, tag uint64) uint64 { return Mix(parent, tag) }

// Reduce maps a 64-bit hash into 0..bound by multiply-shift (0 if bound is 0).
func Reduce(h uint64, bound uint32) uint32 {
	return uint32(((h >> 32) * uint64(bound)) >> 32)
}
