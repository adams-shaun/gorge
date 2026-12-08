package xcanon

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// Errors returned by ParseStart.
var (
	ErrStartSyntax        = errors.New("start: invalid JSON syntax")
	ErrStartMissingField  = errors.New("start: missing required field")
	ErrStartSchema        = errors.New("start: unsupported schema version")
	ErrStartTooManySeats  = errors.New("start: more than 8 seats")
	ErrStartTooManyCards  = errors.New("start: more than 128 cards in seat")
	ErrStartDeckNameLong  = errors.New("start: deck name exceeds 128 bytes")
	ErrStartInvalidNumber = errors.New("start: invalid integer")
)

// StartSeat is one seat's deal from a start-file line. Indices are 0-based
// into the seat's expanded deck list.
type StartSeat struct {
	Deck       string
	Commanders []uint16
	Hand       []uint16
	Library    []uint16 // top first
}

// Cards returns commanders ++ hand ++ library: a card's deal position is its
// index in this list.
func (s *StartSeat) Cards() []uint16 {
	out := make([]uint16, 0, len(s.Commanders)+len(s.Hand)+len(s.Library))
	out = append(out, s.Commanders...)
	out = append(out, s.Hand...)
	return append(out, s.Library...)
}

// StartGame is one game's deal parsed from a start-file JSON line:
//
//	{"schema":1,"game":g,"seed":S,"first":seat,"life":40,"seats":[{"deck":"<file>","commanders":[i...],"hand":[i...],"library":[i...]}]}
type StartGame struct {
	Schema uint32
	Game   uint32
	Seed   uint64
	First  uint8
	Life   int32
	Seats  []StartSeat
}

type startSeatJSON struct {
	Deck       *string  `json:"deck"`
	Commanders []uint16 `json:"commanders"`
	Hand       []uint16 `json:"hand"`
	Library    []uint16 `json:"library"`
}

type startJSON struct {
	Schema *uint32          `json:"schema"`
	Game   *uint32          `json:"game"`
	Seed   *uint64          `json:"seed"`
	First  *uint8           `json:"first"`
	Life   *int32           `json:"life"`
	Seats  *[]startSeatJSON `json:"seats"`
}

// IsStartLine reports whether line looks like a canonical start line (a JSON
// object carrying a "schema" key), as opposed to the older -start formats.
func IsStartLine(line []byte) bool {
	line = bytes.TrimSpace(line)
	return len(line) > 0 && line[0] == '{' && bytes.Contains(line, []byte(`"schema"`))
}

// ParseStart parses one JSON Lines record into a StartGame.
func ParseStart(line []byte) (StartGame, error) {
	var raw startJSON
	dec := json.NewDecoder(bytes.NewReader(line))
	if err := dec.Decode(&raw); err != nil {
		var ute *json.UnmarshalTypeError
		if errors.As(err, &ute) {
			return StartGame{}, ErrStartInvalidNumber
		}
		return StartGame{}, ErrStartSyntax
	}
	if dec.More() {
		return StartGame{}, ErrStartSyntax
	}
	if raw.Schema == nil {
		return StartGame{}, ErrStartMissingField
	}
	if *raw.Schema != 1 {
		return StartGame{}, ErrStartSchema
	}
	if raw.Seats == nil || raw.Game == nil || raw.Seed == nil || raw.First == nil || raw.Life == nil {
		return StartGame{}, ErrStartMissingField
	}
	if len(*raw.Seats) > MaxSeats {
		return StartGame{}, ErrStartTooManySeats
	}
	g := StartGame{Schema: *raw.Schema, Game: *raw.Game, Seed: *raw.Seed, First: *raw.First, Life: *raw.Life}
	for _, rs := range *raw.Seats {
		if rs.Deck == nil {
			return StartGame{}, ErrStartMissingField
		}
		if len(*rs.Deck) > MaxDeckName {
			return StartGame{}, ErrStartDeckNameLong
		}
		if len(rs.Commanders)+len(rs.Hand)+len(rs.Library) > MaxDeckCards {
			return StartGame{}, ErrStartTooManyCards
		}
		g.Seats = append(g.Seats, StartSeat{Deck: *rs.Deck, Commanders: rs.Commanders, Hand: rs.Hand, Library: rs.Library})
	}
	return g, nil
}

func appendU16JSON(dst []byte, items []uint16) []byte {
	dst = append(dst, '[')
	for i, v := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = strconv.AppendUint(dst, uint64(v), 10)
	}
	return append(dst, ']')
}

// AppendStart appends the game as one JSON Lines record (no trailing newline).
func AppendStart(dst []byte, g *StartGame) []byte {
	dst = append(dst, `{"schema":`...)
	dst = strconv.AppendUint(dst, uint64(g.Schema), 10)
	dst = append(dst, `,"game":`...)
	dst = strconv.AppendUint(dst, uint64(g.Game), 10)
	dst = append(dst, `,"seed":`...)
	dst = strconv.AppendUint(dst, g.Seed, 10)
	dst = append(dst, `,"first":`...)
	dst = strconv.AppendUint(dst, uint64(g.First), 10)
	dst = append(dst, `,"life":`...)
	dst = strconv.AppendInt(dst, int64(g.Life), 10)
	dst = append(dst, `,"seats":[`...)
	for i := range g.Seats {
		s := &g.Seats[i]
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `{"deck":"`...)
		dst = append(dst, s.Deck...)
		dst = append(dst, `","commanders":`...)
		dst = appendU16JSON(dst, s.Commanders)
		dst = append(dst, `,"hand":`...)
		dst = appendU16JSON(dst, s.Hand)
		dst = append(dst, `,"library":`...)
		dst = appendU16JSON(dst, s.Library)
		dst = append(dst, '}')
	}
	return append(dst, "]}"...)
}
