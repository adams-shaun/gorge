package xcanon

import (
	"fmt"
	"strconv"
	"strings"
)

// Trace record formats (TSV, one record per line), a port of
// crates/gx-oracle/src/trace.rs. Hashes and canonical actions are always 16
// lowercase hex digits. Every Append function appends one record WITHOUT a
// trailing newline.
//
//	# engine=<e> commit=<c> policy=<p> view=<masked|clairvoyant> start=<sha256> seats=<N>
//	D g k seat kind purpose n options-hash chosen action
//	S g k projection-hash
//	E g winner turns canonical-decisions native-decisions elided
//	X g k class detail          (class: chance, stall, unencodable, error, panic, follow)
//	M g k seat purpose n steps cost pool  (the payment a leader made; side data)
//	O g k action,action,...     (verbose: sorted options)
//	P g k projection-bytes-hex  (verbose: raw projection bytes)
//	B g k view-hash             (bot view hash, before the D it informed)
//	U g k view-bytes-hex        (verbose: raw bot view bytes)

// Exception classes of an X record.
const (
	ClassChance      = "chance"
	ClassStall       = "stall"
	ClassUnencodable = "unencodable"
	ClassError       = "error"
	ClassPanic       = "panic"
	// ClassFollow is a follower that could not take the leader's payment step
	// (M record). parity.py reads it as a first-difference class, not an
	// exclusion.
	ClassFollow = "follow"
)

// panicDetailLimit bounds a recovered panic's X detail, in bytes, so a huge
// panic value cannot bloat a trace.
const panicDetailLimit = 200

// PanicDetail is the X detail of a recovered panic: the turn it ended and the
// recovered value, truncated to panicDetailLimit bytes.
func PanicDetail(turn uint32, value any) string {
	s := fmt.Sprintf("panic at turn %d: %v", turn, value)
	if len(s) > panicDetailLimit {
		s = s[:panicDetailLimit]
	}
	return s
}

// View modes of a trace header.
const (
	ViewMasked      = "masked"
	ViewClairvoyant = "clairvoyant"
)

// Header is the trace header line.
type Header struct {
	Engine string
	Commit string
	Policy string
	View   string
	Start  string
	Seats  int
	// Pay is the payment role (PayLead or PayFollow). Empty writes no pay key,
	// so a header without one is byte-identical to the older format.
	Pay string
}

// Payment roles of the header's pay key.
const (
	PayLead   = "lead"
	PayFollow = "follow"
)

// DecisionRec is the canonical decision record (D).
type DecisionRec struct {
	Game        uint32
	K           uint32
	Seat        uint8
	Kind        uint8
	Purpose     uint64
	N           uint16
	OptionsHash uint64
	Chosen      uint16
	Action      uint64
}

// SyncRec is the sync-point projection hash record (S).
type SyncRec struct {
	Game           uint32
	K              uint32
	ProjectionHash uint64
}

// EndRec is the game-end summary record (E). Winner is -1 for a draw or no
// winner, else 0..7.
type EndRec struct {
	Game               uint32
	Winner             int8
	Turns              uint32
	CanonicalDecisions uint32
	NativeDecisions    uint32
	Elided             uint32
}

func appendHex16(dst []byte, v uint64) []byte {
	s := strconv.FormatUint(v, 16)
	for i := len(s); i < 16; i++ {
		dst = append(dst, '0')
	}
	return append(dst, s...)
}

func appendUint(dst []byte, v uint64) []byte { return strconv.AppendUint(dst, v, 10) }

// AppendHeader appends the header record.
func AppendHeader(dst []byte, h Header) []byte {
	dst = append(dst, "# engine="...)
	dst = append(dst, h.Engine...)
	dst = append(dst, " commit="...)
	dst = append(dst, h.Commit...)
	dst = append(dst, " policy="...)
	dst = append(dst, h.Policy...)
	dst = append(dst, " view="...)
	dst = append(dst, h.View...)
	dst = append(dst, " start="...)
	dst = append(dst, h.Start...)
	dst = append(dst, " seats="...)
	dst = strconv.AppendInt(dst, int64(h.Seats), 10)
	if h.Pay != "" {
		dst = append(dst, " pay="...)
		dst = append(dst, h.Pay...)
	}
	return dst
}

// AppendDecision appends a D record.
func AppendDecision(dst []byte, r DecisionRec) []byte {
	dst = append(dst, "D\t"...)
	dst = appendUint(dst, uint64(r.Game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.K))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.Seat))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.Kind))
	dst = append(dst, '\t')
	dst = appendHex16(dst, r.Purpose)
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.N))
	dst = append(dst, '\t')
	dst = appendHex16(dst, r.OptionsHash)
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.Chosen))
	dst = append(dst, '\t')
	return appendHex16(dst, r.Action)
}

// AppendSync appends an S record.
func AppendSync(dst []byte, r SyncRec) []byte {
	dst = append(dst, "S\t"...)
	dst = appendUint(dst, uint64(r.Game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.K))
	dst = append(dst, '\t')
	return appendHex16(dst, r.ProjectionHash)
}

// AppendEnd appends an E record.
func AppendEnd(dst []byte, r EndRec) []byte {
	dst = append(dst, "E\t"...)
	dst = appendUint(dst, uint64(r.Game))
	dst = append(dst, '\t')
	dst = strconv.AppendInt(dst, int64(r.Winner), 10)
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.Turns))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.CanonicalDecisions))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.NativeDecisions))
	dst = append(dst, '\t')
	return appendUint(dst, uint64(r.Elided))
}

// AppendException appends an X record. detail must not contain a tab or
// newline; AppendException replaces any with a space.
func AppendException(dst []byte, game, k uint32, class, detail string) []byte {
	dst = append(dst, "X\t"...)
	dst = appendUint(dst, uint64(game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(k))
	dst = append(dst, '\t')
	dst = append(dst, class...)
	dst = append(dst, '\t')
	for i := 0; i < len(detail); i++ {
		c := detail[i]
		if c == '\t' || c == '\n' || c == '\r' {
			c = ' '
		}
		dst = append(dst, c)
	}
	return dst
}

// AppendOptions appends an O record (verbose).
func AppendOptions(dst []byte, game, k uint32, options []uint64) []byte {
	dst = append(dst, "O\t"...)
	dst = appendUint(dst, uint64(game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(k))
	dst = append(dst, '\t')
	for i, o := range options {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendHex16(dst, o)
	}
	return dst
}

// AppendProjectionBytes appends a P record (verbose).
func AppendProjectionBytes(dst []byte, game, k uint32, b []byte) []byte {
	const digits = "0123456789abcdef"
	dst = append(dst, "P\t"...)
	dst = appendUint(dst, uint64(game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(k))
	dst = append(dst, '\t')
	for _, c := range b {
		dst = append(dst, digits[c>>4], digits[c&0x0F])
	}
	return dst
}

// AppendBotView appends a B record (bot view hash, never part of the rolling
// digest).
func AppendBotView(dst []byte, game, k uint32, viewHash uint64) []byte {
	dst = append(dst, "B\t"...)
	dst = appendUint(dst, uint64(game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(k))
	dst = append(dst, '\t')
	return appendHex16(dst, viewHash)
}

// AppendViewBytes appends a U record (verbose raw bot view bytes, never part
// of the rolling digest).
func AppendViewBytes(dst []byte, game, k uint32, b []byte) []byte {
	const digits = "0123456789abcdef"
	dst = append(dst, "U\t"...)
	dst = appendUint(dst, uint64(game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(k))
	dst = append(dst, '\t')
	for _, c := range b {
		dst = append(dst, digits[c>>4], digits[c&0x0F])
	}
	return dst
}

// PayRec is one payment a leader made (M), read by a follower. The line is
// `M g k seat purpose n steps cost pool[ offer=...]`; see trace/pay.rs for the
// grammar. Offer is XPAY5's optional set of sources the leader's window offered
// at its first pose (`RRRR:t,...`, or `-` for none), absent from every record
// written before it existed: an empty Offer means no trailer at all.
type PayRec struct {
	Game    uint32
	K       uint32
	Seat    uint8
	Purpose uint64
	N       uint16
	Steps   string
	Cost    string
	Pool    string
	Offer   string
}

func isHex(s string, digits int) bool {
	if len(s) != digits {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// validStep reports whether step is one mana step RRRR/WUBRGC, one of
// ~tap:RRRR, ~exile:RRRR, ~sac:RRRR, ~life:N, or the bare ~unknown for a part
// of the payment the leader could not name (trace/pay.rs's grammar).
func validStep(step string) bool {
	if step == "~unknown" {
		return true
	}
	if rest, ok := strings.CutPrefix(step, "~"); ok {
		tag, arg, ok := strings.Cut(rest, ":")
		if !ok {
			return false
		}
		switch tag {
		case "tap", "exile", "sac":
			return isHex(arg, 4)
		case "life":
			if arg == "" {
				return false
			}
			for i := 0; i < len(arg); i++ {
				if arg[i] < '0' || arg[i] > '9' {
					return false
				}
			}
			return true
		}
		return false
	}
	source, counts, ok := strings.Cut(step, "/")
	return ok && isHex(source, 4) && isHex(counts, 6)
}

func validSteps(steps string) bool {
	if steps == "-" {
		return true
	}
	if steps == "" {
		return false
	}
	for _, step := range strings.Split(steps, ",") {
		if !validStep(step) {
			return false
		}
	}
	return true
}

func validCost(cost string) bool {
	generic, counts, ok := strings.Cut(cost, "/")
	return ok && isHex(generic, 2) && isHex(counts, 6)
}

func validPool(pool string) bool {
	if pool == "" {
		return false
	}
	for _, group := range strings.Split(pool, ",") {
		counts, _ := strings.CutPrefix(group, "r")
		if !isHex(counts, 6) {
			return false
		}
	}
	return true
}

// validOffer reports whether s is an offer trailer's value: `-`, or a comma
// list of `RRRR:t` with t one of WUBRGC (XPAY5).
func validOffer(s string) bool {
	if s == "-" {
		return true
	}
	if s == "" {
		return false
	}
	for _, entry := range strings.Split(s, ",") {
		ref, sym, ok := strings.Cut(entry, ":")
		if !ok || !isHex(ref, 4) || len(sym) != 1 || !strings.Contains("WUBRGC", sym) {
			return false
		}
	}
	return true
}

// AppendPay appends an M record (the payment a leader made; side data, never
// part of the rolling digest).
func AppendPay(dst []byte, r PayRec) []byte {
	dst = append(dst, "M\t"...)
	dst = appendUint(dst, uint64(r.Game))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.K))
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.Seat))
	dst = append(dst, '\t')
	dst = appendHex16(dst, r.Purpose)
	dst = append(dst, '\t')
	dst = appendUint(dst, uint64(r.N))
	dst = append(dst, '\t')
	dst = append(dst, r.Steps...)
	dst = append(dst, '\t')
	dst = append(dst, r.Cost...)
	dst = append(dst, '\t')
	dst = append(dst, r.Pool...)
	if r.Offer != "" {
		dst = append(dst, "\toffer="...)
		dst = append(dst, r.Offer...)
	}
	return dst
}

// ParsePay parses one M line (an optional trailing newline is ignored) and
// checks its grammar. The error names the field the line breaks.
func ParsePay(line string) (PayRec, error) {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	f := strings.Split(line, "\t")
	if len(f) == 0 || f[0] != "M" {
		return PayRec{}, fmt.Errorf("pay: not an M record")
	}
	if len(f) != 9 && len(f) != 10 {
		return PayRec{}, fmt.Errorf("pay: want 8 or 9 fields after the tag, got %d", len(f)-1)
	}
	game, err := strconv.ParseUint(f[1], 10, 32)
	if err != nil {
		return PayRec{}, fmt.Errorf("pay: game %q: %w", f[1], err)
	}
	k, err := strconv.ParseUint(f[2], 10, 32)
	if err != nil {
		return PayRec{}, fmt.Errorf("pay: k %q: %w", f[2], err)
	}
	seat, err := strconv.ParseUint(f[3], 10, 8)
	if err != nil {
		return PayRec{}, fmt.Errorf("pay: seat %q: %w", f[3], err)
	}
	if !isHex(f[4], 16) {
		return PayRec{}, fmt.Errorf("pay: purpose %q", f[4])
	}
	purpose, err := strconv.ParseUint(f[4], 16, 64)
	if err != nil {
		return PayRec{}, fmt.Errorf("pay: purpose %q: %w", f[4], err)
	}
	n, err := strconv.ParseUint(f[5], 10, 16)
	if err != nil {
		return PayRec{}, fmt.Errorf("pay: n %q: %w", f[5], err)
	}
	if !validSteps(f[6]) {
		return PayRec{}, fmt.Errorf("pay: steps %q", f[6])
	}
	if !validCost(f[7]) {
		return PayRec{}, fmt.Errorf("pay: cost %q", f[7])
	}
	if !validPool(f[8]) {
		return PayRec{}, fmt.Errorf("pay: pool %q", f[8])
	}
	offer := ""
	if len(f) == 10 {
		value, ok := strings.CutPrefix(f[9], "offer=")
		if !ok || !validOffer(value) {
			return PayRec{}, fmt.Errorf("pay: field %q is not an offer set", f[9])
		}
		offer = value
	}
	return PayRec{Game: uint32(game), K: uint32(k), Seat: uint8(seat), Purpose: purpose,
		N: uint16(n), Steps: f[6], Cost: f[7], Pool: f[8], Offer: offer}, nil
}

// IsDigestLine reports whether line is a D, S or E record, the records a
// game's perf-mode rolling digest hashes.
func IsDigestLine(line []byte) bool {
	return len(line) >= 2 && line[1] == '\t' && (line[0] == 'D' || line[0] == 'S' || line[0] == 'E')
}
