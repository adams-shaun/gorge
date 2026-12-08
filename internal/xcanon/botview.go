// The bot view: one record per decision that every engine can build and every
// bot copy reads, ported line for line from crates/gx-oracle/src/canon/view.rs
// of the gaussian repository (tools/xengine/parity/golden/botview.tsv holds
// the golden vectors this port is tested against).
//
// # Contract
//
// Bytes are little endian with a uint16 count before every list. Hash is
// FNV1a64 over all of them:
//
//  1. projection  exactly Projection.AppendBytes; the adapter sets Priority to
//     the answering seat
//  2. version     uint8 = ViewVersion = 1
//  3. seat        uint8, the answering seat
//  4. mulligans   uint8, mulligans the answering seat took this game (0 in
//     parity runs)
//  5. hand        uint16 n, then n x CardFacts { Card uint16, ManaValue uint8,
//     Types uint8 } (4 bytes), ascending Card: every card in the
//     answering seat's hand
//  6. castable    uint16 n, then n x CardFacts, ascending, no duplicates: the
//     A of every ActCast option whose card is not in Hand
//  7. perm        uint16 n (equal to the projection's battlefield count), then
//     n x PermFacts { Power int16, Toughness int16, Types uint8,
//     Keywords uint8, Status uint8, Combat uint16 } (9 bytes), in
//     the projection's battlefield order
//  8. declared    uint16 n, then n x Pick { Creature uint16, Other uint16 }
//     (4 bytes), in pick order
//
// Bit constants:
//
//   - Types: TypeLand 0x01, TypeCreature 0x02, TypeArtifact 0x04,
//     TypeEnchantment 0x08, TypePlaneswalker 0x10, TypeInstant 0x20,
//     TypeSorcery 0x40, TypeBattle 0x80.
//   - Keywords (current, after every effect): KwFlying 0x01, KwReach 0x02,
//     KwDeathtouch 0x04, KwMenace 0x08, KwHaste 0x10, KwDefender 0x20;
//     bits 6-7 zero.
//   - Status: StatusAttacking 0x01, StatusSick 0x02 (not continuously
//     controlled by its controller since that player's most recent turn began,
//     CR 302.6, whatever its keywords); bits 2-7 zero.
//   - Combat: the defender ref (seat ref or the attacked object's ref) while
//     attacking, else RefNone.
//   - Power, Toughness: current values (CR 208.3, after layers, CR 613),
//     clamped to int16.
//
// Facts file (facts.tsv, one per run, written by the driver, never committed):
// lines starting with '#' are comments (the first is "# facts/1 ..."); rows
// are deck<TAB>index<TAB>mana_value<TAB>types with deck the start line's deck
// string exactly, index a decimal deck index (expanded list, as the start
// file), mana_value decimal 0-255, types two lowercase hex digits. See
// ParseFactsLine and DealtIndex.
package xcanon

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// ViewVersion is the bot view layout version (part 2).
const ViewVersion uint8 = 1

// Types bits of CardFacts and PermFacts.
const (
	TypeLand         uint8 = 0x01
	TypeCreature     uint8 = 0x02
	TypeArtifact     uint8 = 0x04
	TypeEnchantment  uint8 = 0x08
	TypePlaneswalker uint8 = 0x10
	TypeInstant      uint8 = 0x20
	TypeSorcery      uint8 = 0x40
	TypeBattle       uint8 = 0x80
)

// Keywords bits of PermFacts (bits 6-7 stay zero).
const (
	KwFlying     uint8 = 0x01
	KwReach      uint8 = 0x02
	KwDeathtouch uint8 = 0x04
	KwMenace     uint8 = 0x08
	KwHaste      uint8 = 0x10
	KwDefender   uint8 = 0x20
)

// Status bits of PermFacts (bits 2-7 stay zero).
const (
	StatusAttacking uint8 = 0x01
	StatusSick      uint8 = 0x02
)

// Serialised byte lengths of bot view list entries.
const (
	CardFactsLen = 4
	PermFactsLen = 9
	PickLen      = 4
)

// CardFacts holds the static facts of one card, from the run's facts file.
type CardFacts struct {
	Card      uint16
	ManaValue uint8
	Types     uint8
}

// PermFacts holds the current facts of one battlefield permanent.
type PermFacts struct {
	Power     int16
	Toughness int16
	Types     uint8
	Keywords  uint8
	Status    uint8
	Combat    uint16
}

// Pick is one declaration pick already made: (creature, defender) for an
// attack, (blocker, attacker) for a block.
type Pick struct {
	Creature uint16
	Other    uint16
}

// BotView is the bot view of one decision.
type BotView struct {
	Projection Projection
	Seat       uint8
	Mulligans  uint8
	Hand       []CardFacts
	Castable   []CardFacts
	Perm       []PermFacts
	Declared   []Pick
}

func appendCardFactsList(dst []byte, list []CardFacts) []byte {
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(list)))
	for i := range list {
		c := &list[i]
		dst = binary.LittleEndian.AppendUint16(dst, c.Card)
		dst = append(dst, c.ManaValue, c.Types)
	}
	return dst
}

// AppendBytes appends the little-endian bot view bytes to dst.
func (v *BotView) AppendBytes(dst []byte) []byte {
	dst = v.Projection.AppendBytes(dst)
	dst = append(dst, ViewVersion, v.Seat, v.Mulligans)
	dst = appendCardFactsList(dst, v.Hand)
	dst = appendCardFactsList(dst, v.Castable)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(v.Perm)))
	for i := range v.Perm {
		p := &v.Perm[i]
		dst = binary.LittleEndian.AppendUint16(dst, uint16(p.Power))
		dst = binary.LittleEndian.AppendUint16(dst, uint16(p.Toughness))
		dst = append(dst, p.Types, p.Keywords, p.Status)
		dst = binary.LittleEndian.AppendUint16(dst, p.Combat)
	}
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(v.Declared)))
	for i := range v.Declared {
		d := &v.Declared[i]
		dst = binary.LittleEndian.AppendUint16(dst, d.Creature)
		dst = binary.LittleEndian.AppendUint16(dst, d.Other)
	}
	return dst
}

// Hash is the FNV-1a 64-bit hash of the bot view bytes.
func (v *BotView) Hash() uint64 {
	return FNV1a64(v.AppendBytes(nil))
}

// Errors returned by ParseFactsLine.
var (
	ErrFactsMissingColumn = errors.New("facts: row has fewer than 4 columns")
	ErrFactsExtraColumn   = errors.New("facts: row has more than 4 columns")
	ErrFactsEmptyDeck     = errors.New("facts: row has an empty deck")
	ErrFactsBadIndex      = errors.New("facts: index is not a decimal 0..=65535")
	ErrFactsBadManaValue  = errors.New("facts: mana_value is not a decimal 0..=255")
	ErrFactsBadTypes      = errors.New("facts: types is not two lowercase hex digits")
)

// FactsRow is one data row of a facts file.
type FactsRow struct {
	Deck      string
	Index     uint16
	ManaValue uint8
	Types     uint8
}

func parseFactsDecimal(b []byte, max uint32) (uint32, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var v uint32
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint32(c - '0')
		if v > (max-d)/10 {
			return 0, false
		}
		v = v*10 + d
	}
	return v, true
}

func lowerHexNibble(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

// ParseFactsLine parses one facts-file line (a trailing \n or \r\n is
// ignored). It returns ok=false, err=nil for a blank line or a '#' comment.
func ParseFactsLine(line []byte) (FactsRow, bool, error) {
	line = bytes.TrimSuffix(line, []byte{'\n'})
	line = bytes.TrimSuffix(line, []byte{'\r'})
	if len(bytes.TrimSpace(line)) == 0 || line[0] == '#' {
		return FactsRow{}, false, nil
	}
	cols := bytes.Split(line, []byte{'\t'})
	if len(cols) < 4 {
		return FactsRow{}, false, ErrFactsMissingColumn
	}
	if len(cols) > 4 {
		return FactsRow{}, false, ErrFactsExtraColumn
	}
	if len(cols[0]) == 0 {
		return FactsRow{}, false, ErrFactsEmptyDeck
	}
	idx, ok := parseFactsDecimal(cols[1], 0xFFFF)
	if !ok {
		return FactsRow{}, false, ErrFactsBadIndex
	}
	mv, ok := parseFactsDecimal(cols[2], 0xFF)
	if !ok {
		return FactsRow{}, false, ErrFactsBadManaValue
	}
	if len(cols[3]) != 2 {
		return FactsRow{}, false, ErrFactsBadTypes
	}
	hi, okHi := lowerHexNibble(cols[3][0])
	lo, okLo := lowerHexNibble(cols[3][1])
	if !okHi || !okLo {
		return FactsRow{}, false, ErrFactsBadTypes
	}
	return FactsRow{
		Deck:      string(cols[0]),
		Index:     uint16(idx),
		ManaValue: uint8(mv),
		Types:     (hi << 4) | lo,
	}, true, nil
}

// DealtIndex returns the seat and deck index of dealt ref r in sg, or
// ok=false when r is not a dealt ref or sg does not deal that card.
func DealtIndex(sg *StartGame, r uint16) (seat uint8, index uint16, ok bool) {
	if sg == nil {
		return 0, 0, false
	}
	s, ok := DealtSeat(r)
	if !ok || int(s) >= len(sg.Seats) {
		return 0, 0, false
	}
	p, ok := DealtPos(r)
	if !ok {
		return 0, 0, false
	}
	pos := int(p)
	st := &sg.Seats[s]
	if pos < len(st.Commanders) {
		return s, st.Commanders[pos], true
	}
	pos -= len(st.Commanders)
	if pos < len(st.Hand) {
		return s, st.Hand[pos], true
	}
	pos -= len(st.Hand)
	if pos < len(st.Library) {
		return s, st.Library[pos], true
	}
	return 0, 0, false
}
