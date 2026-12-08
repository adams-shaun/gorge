package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/deck"
	"github.com/adams-shaun/gorge/engine/rules"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// fdcDecks are the five official Foundations Commander (FDC) precons
// (testkit/testutil/decks, pinned by TestFoundationsCommanderDecksAreOfficial).
// Pair "fdc" plays 4-seat Commander pods of them: game g leaves out deck
// (g/4)%5 and rotates the remaining four seats by g%4, so twenty games seat
// every pod in every seat order once. Commander is a four-player format here;
// there is no two-seat Commander row.
var fdcDecks = [...]string{
	"foundations-calling-all-angels",
	"foundations-keen-engineering",
	"foundations-reign-of-dragons",
	"foundations-tramplesaurus-rex",
	"foundations-wretched-ranks",
}

// podSeats is the seat count of a Commander pod row.
const podSeats = 4

// corpusMode names which corpus shim this build links. One value survives:
// every run opens the whole corpus.
var corpusMode = "full"

// The comparison's workloads.
var pairs = map[string][2]string{
	"A": {"FDN_top_04956_UG", "FDN_top_20626_WG"},
	"B": {"FDN_top_07961_WR", "FDN_top_02581_UR"},
}

// randomExpectedEvents is the random row's event-log size hint. Uniform-random
// play runs far longer logs than the bot: measured over 400 random
// pair-A games, final log length was min 2201, p50 6522, p95 8867, p99 9491,
// max 10299 -- 356 of 400 outgrew the default 4096 and paid a growEvents copy.
// 12288 (the next multiple of the 4096 preallocation above the observed max)
// lets a random game run its whole log without a single reallocation. The bot
// row keeps the default: its games (p50 2546, p95 3964) rarely reach 4096, so
// presizing there would only allocate more.
const randomExpectedEvents = 12288

type workload struct {
	reg     *cards.Registry
	deckDir string
	burn    string
	// expectedEvents is the event-capacity hint the row passes to every game
	// (rules.Config.ExpectedEvents). 0 keeps the engine default.
	expectedEvents int
	// paidManaCensus is the -paid-mana-census knob (default true, the engine
	// default): false sets rules.Config.DisablePaidManaCensus for every game
	// the row plays, so the census's cost can be measured against the narrow
	// census. A pre-flip binary reads the same flag as opt-in, so pairing
	// across the flip with -paid-mana-census runs the census on both sides.
	paidManaCensus bool
	// announceActivations sets rules.Config.AnnounceActivations (-pay-min): an
	// activation is paid in the announced CR 601.2g window, so the canonical
	// minimum covers activations as it covers casts.
	announceActivations bool
	// podDir, when set, holds the five FDC deck files pair fdc-sub seats
	// (dirac/cmd/dpod -write: the precons with the cards dirac does not play
	// replaced by basics), so gorge and dirac play the same pods.
	podDir string
}

// openCorpus opens the whole corpus. There is no subset route, so every run
// has one corpus open.
var openCorpus = func(dir string, names []string) (*cards.Registry, error) {
	reg, err := testutil.OpenCorpusRegistry(dir)
	if err != nil {
		return nil, fmt.Errorf("opening corpus %s: %w", dir, err)
	}
	return reg, nil
}

// decks resolves a pair name to its two decks (seat order A, B).
func (w workload) decks(pair string) ([2][]*cards.Card, [2]string, error) {
	var out [2][]*cards.Card
	if pair == "burn" {
		d, err := w.jsonDeck(w.burn)
		if err != nil {
			return out, [2]string{}, err
		}
		return [2][]*cards.Card{d, d}, [2]string{"Burn", "Burn"}, nil
	}
	names, ok := pairs[pair]
	if !ok {
		return out, names, fmt.Errorf("unknown pair %q", pair)
	}
	for i, n := range names {
		d, err := w.dckDeck(filepath.Join(w.deckDir, n+".dck"))
		if err != nil {
			return out, names, err
		}
		out[i] = d
	}
	return out, names, nil
}

// fdc holds resolved Commander pod decks and their commander indices
// (rules.Config.Commanders), in deck order (4 or more decks).
type fdc struct {
	names []string
	decks [][]*cards.Card
	cmds  [][]int
}

// fdcPod resolves the five FDC precons the way mtgsim's -format commander
// does: each deck's commander field validated and turned into indices.
func (w workload) fdcPod(dir string) (*fdc, error) {
	p := &fdc{
		names: make([]string, len(fdcDecks)),
		decks: make([][]*cards.Card, len(fdcDecks)),
		cmds:  make([][]int, len(fdcDecks)),
	}
	for i, name := range fdcDecks {
		var f deck.File
		var err error
		if dir == "" {
			f, err = testutil.LoadRepoDeckFile(name)
		} else {
			var raw []byte
			if raw, err = os.ReadFile(filepath.Join(dir, name+".json")); err == nil {
				f, err = deck.Parse(raw)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("deck %q: %w", name, err)
		}
		if len(f.CommanderNames()) == 0 {
			return nil, fmt.Errorf("deck %q names no commander", name)
		}
		if err := f.ValidateCommander(w.reg); err != nil {
			return nil, fmt.Errorf("deck %q: %w", name, err)
		}
		d, err := f.Resolve(w.reg)
		if err != nil {
			return nil, fmt.Errorf("deck %q: %w", name, err)
		}
		p.names[i], p.decks[i], p.cmds[i] = name, d, f.CommanderIndices()
	}
	return p, nil
}

// parseTextCommanderDeck parses a plain-text Commander decklist (.txt):
// optional "Commander" / "Deck" section headers or "COMMANDER: <name>" lines,
// plus "<count> <card name>" entries. If no commander is explicitly marked,
// the first card listed is treated as the commander.
func parseTextCommanderDeck(path string) (deck.File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return deck.File{}, err
	}
	var f deck.File
	f.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	f.Format = "commander"
	inCmd := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "commander:") {
			f.Commander = strings.TrimSpace(line[len("commander:"):])
			continue
		}
		if low == "commander" || low == "[commander]" {
			inCmd = true
			continue
		}
		if low == "deck" || low == "[deck]" || low == "[main]" || low == "main" {
			inCmd = false
			continue
		}
		if low == "sideboard" || low == "[sideboard]" {
			break
		}
		cnt := 1
		name := line
		if sp := strings.IndexByte(line, ' '); sp > 0 {
			if n, err := strconv.Atoi(strings.TrimSuffix(line[:sp], "x")); err == nil && n > 0 {
				cnt = n
				name = strings.TrimSpace(line[sp+1:])
			}
		}
		if strings.HasPrefix(name, "[") {
			if j := strings.IndexByte(name, ']'); j >= 0 {
				name = strings.TrimSpace(name[j+1:])
			}
		}
		if j := strings.IndexByte(name, '|'); j >= 0 {
			name = strings.TrimSpace(name[:j])
		}
		if inCmd && f.Commander == "" {
			f.Commander = name
			inCmd = false
		}
		f.Cards = append(f.Cards, deck.Entry{Name: name, Count: cnt})
	}
	if err := sc.Err(); err != nil {
		return deck.File{}, err
	}
	if f.Commander == "" && len(f.Cards) > 0 {
		f.Commander = f.Cards[0].Name
	}
	return f, nil
}

// commonPod loads 4 or more Commander deck lists from dir for pair fdc-common.
// If all five canonical FDC deck JSON files exist in dir, they are loaded in
// fdcDecks order; otherwise all sorted *.json (or *.txt) Commander deck files
// in dir are loaded.
func (w workload) commonPod(dir string) (*fdc, error) {
	if dir == "" {
		return nil, fmt.Errorf("pair fdc-common needs -pod-dir or -decks")
	}
	allCanonical := true
	for _, name := range fdcDecks {
		if _, err := os.Stat(filepath.Join(dir, name+".json")); err != nil {
			allCanonical = false
			break
		}
	}
	if allCanonical {
		return w.fdcPod(dir)
	}
	jsonPaths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(jsonPaths)
	p := &fdc{}
	for _, path := range jsonPaths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f, err := deck.Parse(raw)
		if err != nil || len(f.CommanderNames()) == 0 {
			continue
		}
		if err := f.ValidateCommander(w.reg); err != nil {
			return nil, fmt.Errorf("deck %q: %w", filepath.Base(path), err)
		}
		d, err := f.Resolve(w.reg)
		if err != nil {
			return nil, fmt.Errorf("deck %q: %w", filepath.Base(path), err)
		}
		p.names = append(p.names, deck.Stem(path))
		p.decks = append(p.decks, d)
		p.cmds = append(p.cmds, f.CommanderIndices())
	}
	if len(p.decks) == 0 {
		txtPaths, err := filepath.Glob(filepath.Join(dir, "*.txt"))
		if err != nil {
			return nil, err
		}
		sort.Strings(txtPaths)
		for _, path := range txtPaths {
			f, err := parseTextCommanderDeck(path)
			if err != nil {
				return nil, fmt.Errorf("deck %q: %w", filepath.Base(path), err)
			}
			if len(f.CommanderNames()) == 0 {
				continue
			}
			if err := f.ValidateCommander(w.reg); err != nil {
				return nil, fmt.Errorf("deck %q: %w", filepath.Base(path), err)
			}
			d, err := f.Resolve(w.reg)
			if err != nil {
				return nil, fmt.Errorf("deck %q: %w", filepath.Base(path), err)
			}
			p.names = append(p.names, deck.Stem(path))
			p.decks = append(p.decks, d)
			p.cmds = append(p.cmds, f.CommanderIndices())
		}
	}
	if len(p.decks) < podSeats {
		return nil, fmt.Errorf("dir %q: found %d commander decks, need at least %d", dir, len(p.decks), podSeats)
	}
	return p, nil
}

// podConfig is game g of a Commander pod row: a 4-seat Commander game at 40
// life. With 5+ decks, deck (g/4)%N is left out and four of the remaining are
// seated rotated by g%4; with 4 decks, all four are seated rotated by g%4.
func (w workload) podConfig(p *fdc, base uint64, g int) rules.Config {
	n := len(p.decks)
	rot := g % podSeats
	var order []int
	if n == podSeats {
		order = []int{0, 1, 2, 3}
	} else {
		skip := (g / podSeats) % n
		for i := 0; i < n && len(order) < podSeats; i++ {
			if i != skip {
				order = append(order, i)
			}
		}
	}
	cfg := rules.Config{
		Seed:                  base + uint64(g),
		Format:                rules.FormatCommander,
		StartingLife:          40,
		Tokens:                w.reg.Tokens,
		NameUniverse:          w.reg.Universe(),
		ExpectedEvents:        w.expectedEvents,
		DisablePaidManaCensus: !w.paidManaCensus,
		AnnounceActivations:   w.announceActivations,
	}
	for s := range podSeats {
		i := order[(s+rot)%podSeats]
		cfg.Names = append(cfg.Names, p.names[i])
		cfg.Decks = append(cfg.Decks, p.decks[i])
		cfg.Commanders = append(cfg.Commanders, p.cmds[i])
	}
	return cfg
}

// twoSeatDir loads two non-Commander decks from dir for pair "pair-common"
// (--seats 2). It tries *.dck, then *.json (cards JSON), then *.txt in sorted
// filename order. If dir holds the repo's default FDN deck directory (both
// Pair A files exist alongside other FDN decks), it selects Pair A.
func (w workload) twoSeatDir(dir string) ([2][]*cards.Card, [2]string, error) {
	var out [2][]*cards.Card
	var names [2]string
	if dir == "" {
		return out, names, fmt.Errorf("pair pair-common needs -decks")
	}
	// Default repo deck dir contains both pairs A and B; select pair A cleanly.
	pairA := pairs["A"]
	_, errA0 := os.Stat(filepath.Join(dir, pairA[0]+".dck"))
	_, errA1 := os.Stat(filepath.Join(dir, pairA[1]+".dck"))
	pairB := pairs["B"]
	_, errB0 := os.Stat(filepath.Join(dir, pairB[0]+".dck"))
	if errA0 == nil && errA1 == nil && errB0 == nil {
		return w.decks("A")
	}
	loadEntries := func(path string) ([]deckEntry, error) {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json":
			return jsonEntries(path)
		default:
			return dckEntries(path)
		}
	}
	for _, pat := range []string{"*.dck", "*.json", "*.txt"} {
		paths, err := filepath.Glob(filepath.Join(dir, pat))
		if err != nil {
			return out, names, err
		}
		sort.Strings(paths)
		if len(paths) < 2 {
			continue
		}
		for i := 0; i < 2; i++ {
			es, err := loadEntries(paths[i])
			if err != nil {
				return out, names, err
			}
			d, err := w.resolve(paths[i], es)
			if err != nil {
				return out, names, err
			}
			out[i] = d
			names[i] = deck.Stem(paths[i])
		}
		return out, names, nil
	}
	return out, names, fmt.Errorf("dir %q: need at least 2 deck files (.dck, .json, or .txt)", dir)
}

// games is the row's game source: game g's config for pair (A, B, burn,
// pair-common for 2-seat directories, the fdc pod, fdc-sub: the fdc pod read
// from -pod-dir, or fdc-common: 4+ decks read from -pod-dir or -decks).
func (w workload) games(pair string, base uint64) (func(g int) rules.Config, error) {
	if pair == "fdc" || pair == "fdc-sub" {
		dir := ""
		if pair == "fdc-sub" {
			if w.podDir == "" {
				return nil, fmt.Errorf("pair fdc-sub needs -pod-dir")
			}
			dir = w.podDir
		}
		p, err := w.fdcPod(dir)
		if err != nil {
			return nil, err
		}
		return func(g int) rules.Config { return w.podConfig(p, base, g) }, nil
	}
	if pair == "fdc-common" {
		dir := w.podDir
		if dir == "" {
			dir = w.deckDir
		}
		p, err := w.commonPod(dir)
		if err != nil {
			return nil, err
		}
		return func(g int) rules.Config { return w.podConfig(p, base, g) }, nil
	}
	if pair == "pair-common" {
		dir := w.deckDir
		if w.podDir != "" {
			dir = w.podDir
		}
		decks, names, err := w.twoSeatDir(dir)
		if err != nil {
			return nil, err
		}
		return func(g int) rules.Config { return w.config(decks, names, base, g) }, nil
	}
	decks, names, err := w.decks(pair)
	if err != nil {
		return nil, err
	}
	return func(g int) rules.Config { return w.config(decks, names, base, g) }, nil
}

type deckEntry struct {
	Name  string
	Count int
}

// dckEntries reads a Forge .dck main deck: "N [SET:num] Name" lines; NAME:
// and section headers are skipped, a [sideboard] section ends the main deck.
func dckEntries(path string) ([]deckEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []deckEntry
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "NAME:") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if strings.EqualFold(line, "[sideboard]") {
				break
			}
			continue
		}
		sp := strings.IndexByte(line, ' ')
		if sp < 0 {
			return nil, fmt.Errorf("%s: bad line %q", path, line)
		}
		n, err := strconv.Atoi(line[:sp])
		if err != nil {
			return nil, fmt.Errorf("%s: bad count in %q", path, line)
		}
		name := strings.TrimSpace(line[sp+1:])
		if strings.HasPrefix(name, "[") {
			if j := strings.IndexByte(name, ']'); j >= 0 {
				name = strings.TrimSpace(name[j+1:])
			}
		}
		if j := strings.IndexByte(name, '|'); j >= 0 {
			name = strings.TrimSpace(name[:j])
		}
		out = append(out, deckEntry{name, n})
	}
	return out, sc.Err()
}

// jsonEntries reads a SpellBench pauper-kernel deck JSON.
func jsonEntries(path string) ([]deckEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d struct {
		Cards []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"cards"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []deckEntry
	for _, e := range d.Cards {
		out = append(out, deckEntry{e.Name, e.Count})
	}
	return out, nil
}

func (w workload) dckDeck(path string) ([]*cards.Card, error) {
	es, err := dckEntries(path)
	if err != nil {
		return nil, err
	}
	return w.resolve(path, es)
}

func (w workload) jsonDeck(path string) ([]*cards.Card, error) {
	es, err := jsonEntries(path)
	if err != nil {
		return nil, err
	}
	return w.resolve(path, es)
}

func (w workload) resolve(path string, es []deckEntry) ([]*cards.Card, error) {
	var out []*cards.Card
	for _, e := range es {
		c, err := w.lookup(e.Name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for range e.Count {
			out = append(out, c)
		}
	}
	return out, nil
}

// allNames is every card name any workload seats (both FDN pairs and the
// Burn list), for a build whose corpus shim opens only those cards.
func allNames(deckDir, burn string) ([]string, error) {
	var names []string
	for _, pr := range []string{"A", "B"} {
		for _, n := range pairs[pr] {
			es, err := dckEntries(filepath.Join(deckDir, n+".dck"))
			if err != nil {
				return nil, err
			}
			for _, e := range es {
				names = append(names, e.Name)
			}
		}
	}
	es, err := jsonEntries(burn)
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		names = append(names, e.Name)
	}
	return names, nil
}

func (w workload) lookup(name string) (*cards.Card, error) {
	if c, ok := w.reg.Lookup(name); ok {
		return c, nil
	}
	return nil, fmt.Errorf("card %q is not in the corpus", name)
}

// config is game g of a pair: seats swap every game, and the
// engine seed is base+g.
func (w workload) config(decks [2][]*cards.Card, names [2]string, base uint64, g int) rules.Config {
	a, b := 0, 1
	if g%2 == 1 {
		a, b = 1, 0
	}
	return rules.Config{
		Seed:                  base + uint64(g),
		Names:                 []string{names[a], names[b]},
		Decks:                 [][]*cards.Card{decks[a], decks[b]},
		Tokens:                w.reg.Tokens,
		ExpectedEvents:        w.expectedEvents,
		DisablePaidManaCensus: !w.paidManaCensus,
		AnnounceActivations:   w.announceActivations,
	}
}
