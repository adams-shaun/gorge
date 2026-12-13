package rules

// The parameter census: the
// primitive coverage ratchet in engine/rules/acceptance_test.go only asks the
// registry whether each primitive is REGISTERED. A registered primitive with
// an unconsumed parameter passes -- Reanimate's `GainControl$` counted as
// supported while api:ChangeZone never read the key. This file closes that
// blind spot with a second ratchet over the same repo decks:
//
//   - reads are DERIVED from the code, not hand-listed. A test-time static
//     scan (go/parser over the engine/effects/ and engine/rules/ non-test sources)
//     collects every `.Params["Key"]` access and attributes it to the
//     primitive whose implementation reads it. Attribution roots are derived
//     where the code states them (effects.Register call sites,
//     triggerMatches' Mode$ dispatch switch, activeStatics' literal mode
//     arguments); the few roots the code does not state in a
//     machine-readable position (adjustedCost's apply closure,
//     staticEffects' Continuous filter, the trigger-queue drain,
//     mustAttackRequired's direct scan) are declared in handRoots below --
//     those are ATTRIBUTION (which function to read), never read lists.
//   - the scan is data-flow shaped, not shape-matched: an access counts
//     wherever the Params map is reached -- `x.Params["k"]`, a LOCAL ALIAS
//     (`p := x.Params; p["k"]`), a HELPER-PASSED map (a function whose
//     parameter is a map[string]string, attributed through its call sites'
//     arguments), or a range. An aliased or helper-passed read the scanner
//     cannot attribute fails the rot guard, so a consumer cannot hide by
//     renaming the map.
//   - an unregistered read FAILS the ratchet (the rot guard): any
//     `.Params[...]` access the scanner cannot resolve -- a new dynamic key,
//     a new base variable, a read in a function no root reaches -- breaks
//     TestParamCensusScanIsComplete until it is classified, so the read sets
//     cannot silently rot.
//   - the rules-side generic machinery (cast/activation/legality/targeting)
//     applies to whatever primitive runs, so its SA reads join every api's
//     read set -- but the API-SPECIALISED rules paths (the mana-ability
//     offer/payment/resolution chain, the Charm mode ask/resume, the
//     unless-pay resume for Counter/CopySpellAbility) run only for their own
//     APIs, and apiSpecificRulesSA attributes their reads accordingly: the
//     mana path's `Amount$` read no longer masks api:Sacrifice's unread
//     `Amount$`.
//   - rules.ParseCost reports every token it does not model in Cost.Unknown
//     (engine/rules/mana.go) instead of degrading it silently; the census turns
//     those into `cost:<Token>` labels alongside `param:<Primitive>.<Key>`
//     ones.
//   - knownUnsupportedParams is the seeded baseline over the current repo
//     decks, checked in both directions exactly like knownUnsupported: a
//     card the engine newly cannot support parameter-wise is a regression; a
//     table entry the build now reads is stale and must be deleted. It only
//     ever shrinks, and only when a real read (or a real parse) is added.
//
// Scope: the census walks what cards.Face.Primitives walks (the
// Abilities/Triggers/Statics/Repls plus the SubAbility chains link.go
// resolved) AND every SVar body in each face's own SVar table, and censuses
// only REGISTERED primitives -- an unimplemented primitive is the first
// ratchet's business, and when one registers it automatically comes under
// this census. Keyword heads (kw:...) carry no parameter maps; their
// expansions are censused through the expanded abilities' APIs. The SVar
// walk is load-bearing, not decoration: ResolveSVar's production callers
// execute bodies the Link pass never attached -- Charm's `Choices$` entries
// (engine/effects/misc.go effCharm), Repeat/RepeatEach's `RepeatSubAbility$`
// (engine/effects/choose_control.go), Branch's True/FalseSubAbility$
// (engine/rules/resolution.go) and the delayed trigger's Execute$
// (engine/rules/trigger_match.go) -- so a body an execution-bearing parameter
// names must be censused like a linked sub-ability. The walk is the
// conservative superset: EVERY face SVar is parsed, not only the ones a
// parameter reference can be traced through, so a new execution-bearing
// parameter cannot silently open a blind spot. Ability-less bodies
// (`SVar:X:Count$...` expressions behind ConditionCheckSVar$/SVarCompare$)
// fail parseSA and drop out; cycle protection is ResolveSVar's depth cap
// plus one visit per SVar name.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/testkit/testutil"
)

// ---------------------------------------------------------------------------
// 1. The static scan
// ---------------------------------------------------------------------------

// bucket classes a `.Params[...]` access by which card-side structure it
// reads: an SA (the api: primitives' parameter maps, plus the generic
// cast/activation machinery in rules), a trigger, a static, or a
// replacement.
type bucket int

const (
	bSA bucket = iota
	bTrig
	bStat
	bRepl
)

func (b bucket) String() string {
	switch b {
	case bSA:
		return "sa"
	case bTrig:
		return "trig"
	case bStat:
		return "stat"
	default:
		return "repl"
	}
}

// baseBuckets maps the base expression text of a `.Params` selector to its
// bucket for the rules package. In effects every Params map belongs to a
// *cards.SA (the only Params-bearing type any effects function sees), so
// everything there is bSA. Each rules entry below is hand-verified against
// the base's declared type; a name not listed here is UNCLASSIFIED and fails
// the census (the rot guard) rather than being guessed at:
//
//	t, tr  cards.Trigger (trigger-match/queue parameters and face trigger walks)
//	sib     cards.Trigger (a paired sibling trigger: secondaryYields' scan)
//	s,st,sv cards.Static / staticView (static and restriction machinery)
//	r, repl cards.Repl; m.repl the replMatch pair (replacement machinery)
//	sa, ab  *cards.SA parameters; sub the SubAbility$ chain successor;
//	cp, copy, targetSA, SA, Ability, With, head, ma *cards.SA locals;
//	pt.SA   the pendingTrigger's effect SA.
var baseBuckets = map[string]bucket{
	"":   bSA, // f.SpellAbility() in SpellEffectiveCost is a *cards.SA; its Params are spell-ability parameters.
	"t":  bTrig,
	"tr": bTrig, // face trigger in the Adamant cast-spend reader; cards.Trigger Params.
	// sib is the paired sibling trigger secondaryYields (checkFaceTriggers'
	// Secondary$ walk) scans the same face for: a cards.Trigger like t.
	"sib": bTrig,
	// rt is resolveTop's ability branch's findTriggerForAbility result (the
	// trigger the resolving ability was fired from): a cards.Trigger like t,
	// read for OptionalDecider$ (the resolution-time optional gate) and
	// ResolvedLimit$ (the per-turn resolution cap's increment eligibility).
	"rt": bTrig,
	// pt.Trigger is the pendingTrigger's own line -- a granted (AddTrigger$)
	// or gained trigger carries its cards.Trigger on the queue entry -- read
	// by staticTriggerLine for Static$ True: the same parameter map t/tr
	// cover.
	"pt.Trigger": bTrig,
	"s":          bStat, "st": bStat, "sv": bStat,
	// ce is a *state.ContinuousEffect; only its RestrictParams (an
	// Effect-delivered static's S: parameters) reaches the census.
	"ce": bStat,
	// carrier is offBattlefieldGrantedWalk's element of
	// actionStaticSource.addAbilityContinuous(): a staticView like s/st/sv,
	// whose Params (Condition$/Affected$/AddAbility$) the offer walk reads.
	"carrier": bStat,
	// pst.Static is manaConversionParts' PileStaticAt element (state.PileStatic
	// -- the merged-under-card static walk): its Static is a cards.Static whose
	// Params (EffectZone$) is the same static parameter map every bStat entry
	// covers.
	"pst.Static": bStat,
	// outer and inner are grantedMaxHandSizeInner's pair for a GRANTED
	// SetMaxHandSize$ (AddStaticAbility$ naming an SVar): outer is the
	// granting Continuous staticView (like sv, Affected$/gate read), inner
	// the cards.Static line cards.ParseStaticLines parsed from that SVar
	// (SetMaxHandSize$/Affected$) -- both the same static parameter map
	// every bStat entry covers.
	"outer": bStat, "inner": bStat,
	"r": bRepl, "repl": bRepl, "m.repl": bRepl, "c.repl": bRepl,
	"sa": bSA, "ab": bSA, "sub": bSA, "cp": bSA, "copy": bSA,
	// a is faceWantsConvoked's compiled-ability walk (the face's Abilities
	// slice): each element is a *cards.SA whose Defined$ parameter the
	// Convoked provenance gate reads -- the same cards.SA parameter map
	// every bSA entry covers.
	"a": bSA, "targetSA": bSA, "SA": bSA, "Ability": bSA, "With": bSA,
	"head": bSA, "ma": bSA, "mana": bSA, "original": bSA, "pt.SA": bSA, "pa.SA": bSA,
	// alt.ma is payment-plan's one concrete mana-ability alternative.  It is
	// a *cards.SA just like ma; the qualified name makes that type explicit
	// to the census rather than allowing this planner read to evade it.
	"alt.Ma": bSA,
	// source.original is the attack window's choice-shaped mana source's
	// compiled pile ability (attackManaSource.original, a *cards.SA like the
	// bare "original" entry): the targeted-equip window probe (cast.go
	// castWindowUnits) re-prices its Produced$ against the chosen
	// colour, reading the same SA parameter map every bSA entry covers.
	"source.original": bSA,
	// spell.Ability is the stack object's resolved *cards.SA, checked before
	// falling back to its printed face in TargetableObjects.
	"spell.Ability": bSA,
	// rsub is runPreventionShieldRider's rewritten copy of the
	// PreventionSubAbility$ rider (a shallow copy of a fresh ResolveSVar
	// parse, whose NumDmg$/Defined$ the shield application binds): a
	// *cards.SA value like the sub it copies.
	"rsub": bSA,
	// m.ability is manaUnlessActivation's resolved *cards.SA — the ability
	// whose activation cost/UnlessCost$ the off-stack mana-activation
	// window reads (resolveManaEffect / askManaUnless / the settle path).
	"m.ability": bSA,
	// ma.ability is manaColorActivation's resolved *cards.SA — the paid
	// mana ability whose Cost$ (its T part) answerNestedManaColor re-binds
	// as manaFromTap when a routed SubAbility$ colour answer re-enters.
	"ma.ability": bSA,
	// rider is payment_plan.go's resolved SubAbility$ rider (the
	// paymentPlanDamageRider / paymentPlanRiderHasTarget /
	// paymentPlanParadiseRider classifier helpers resolve it with
	// cards.ResolveSVar and inspect its
	// shape): a *cards.SA like the ma it was reached from, read for the
	// DealDamage$ You / Pump$ Self rider shapes the tier classifier
	// recognises and for the ValidTgts$/target keys that defer the source.
	"rider": bSA,
	// selector bases: r.With and m.repl.With are cards.Repl's resolved
	// With *cards.SA (the ReplaceWith$ body: a real SA parameter map, read
	// as generic machinery), rp.sa the resume plan's SA, o.Ability the
	// stack object's resolved SA, and d.ResumeSA the pending decision's
	// resume SA (validateSearch's ShareLandType$ read — the same
	// cards.SA the "search" ask names). "body" is the same
	// resolved ReplaceWith$ body under its local name in the CreateToken
	// replacement dispatcher (continueCreateTokenReplacements /
	// applyTokenReplacementToPlan read its Type$/Amount$/TokenScript$).
	"r.With": bSA, "m.repl.With": bSA, "with": bSA, "rp.sa": bSA, "o.Ability": bSA, "d.ResumeSA": bSA, "body": bSA,
	// repl.With is the attached-replacement dispatcher's local *cards.Repl
	// (the `r` it captured from replacementFace's scan), whose resolved With
	// *cards.SA it reads for ChooseName's ValidCards$ pool -- the same
	// cards.SA parameter map r.With covers.
	"repl.With": bSA,
	// offeredSA is resolveTop's ability-branch marker derivation: the SA
	// whose ValidTgts$ the placement ask actually covered -- o.Ability for a
	// non-modal trigger, the first target-bearing chosen mode's sub for a
	// modal one. The same cards.SA parameter map, so the same bucket as
	// o.Ability.
	"offeredSA": bSA,
	// root is the modal spell's root SpellAbility -- cast.go's
	// f.SpellAbility() local and askCharmModeTargets' `root *cards.SA`
	// parameter -- whose Choices$ the distinct-mode Charm target ask reads.
	// A *cards.SA parameter map exactly like every other bSA entry.
	"root": bSA,
	// hsa is engine/rules/split.go's fusedHalfTargets' per-half root spell ability
	// (the loop local for halves[i].SpellAbility(), read for the half's
	// ValidTgts$ spec and targetZones): a *cards.SA parameter map exactly
	// like the sa it mirrors.
	"hsa": bSA,
	// so.Ability is handleModes' placement branch's stack object (the local
	// name for the same stack object o.Ability reads): the trigger Charm's
	// resolved SA, whose full Choices$ list classifies the cross-mode
	// TargetUnique family (effects.CharmCrossModeShape).
	"so.Ability": bSA,
	// index bases: candidates/rc.cands/matches are all []replMatch (the
	// phase-replacement pipeline, its parked-choice resume, and the
	// damage/counter/effect-created replacement match lists), so element
	// .repl is the same cards.Repl pair the named bases read.
	"candidates[i].repl": bRepl, "rc.cands[i].repl": bRepl, "matches[i].repl": bRepl,
}

// callSite records one package-local call with its string-literal arguments
// (for `.Params[paramIdent]` resolution) -- args[i] is "" when argument i is
// not a string literal.
type callSite struct {
	callee string
	args   []string
	// exprs renders each argument expression's text ("c.SVars",
	// "sa.Params", a plain identifier) for map[string]string-parameter
	// attribution: args[i] is the rendered text, "" when not renderable.
	exprs []string
}

// fnInfo is one function's scanned shape. name is package-qualified
// ("rules:Engine.triggerMatches", "effects:effDealDamage"); methods keep
// their receiver type ("Engine.triggerMatches").
type fnInfo struct {
	pkg       string
	name      string
	reads     map[bucket]map[string]bool
	keyRds    map[bucket]map[string]bool
	calls     map[string]bool
	callSites []callSite
	sig       []string
	strParams map[string]int
	// pkParams records parameters typed cards.ParamKey: a compiled-ParamSet
	// read `x.Param(key)` on one is attributed at the call sites, where the
	// argument is a cards.PK<Key> constant (the string-key path's twin).
	pkParams map[string]int
	// pkRanges maps a `for _, k := range [...]cards.ParamKey{cards.PK...}`
	// loop variable to the literal keys it iterates, so `x.Param(k)` inside
	// the loop reads every one of them.
	pkRanges map[string][]string
	// mapParams records parameters whose declared type is map[string]string
	// (the Params maps' type): an index read on one is a potential Params
	// read attributed through the call sites' arguments, never silently
	// dropped.
	mapParams map[string]int
	// mapIdxRds records literal keys indexed on a mapParams parameter
	// ("" marks a dynamic key, which cannot be attributed and fails).
	mapIdxRds map[string]map[string]bool
	// effectStaticRds records the literal keys this function reads from a
	// parseStaticLine-built body the api:Effect registration path consumes,
	// keyed by the static mode the reader applies to (see
	// effectStaticLineReaders). Only readers named there populate it.
	effectStaticRds map[string]map[string]bool
	// stringMapResults holds this function's result POSITIONS typed
	// map[string]string, so a local assigned from a call can be tracked.
	stringMapResults []int
	// aliases maps a local name to the base text of the Params map it was
	// assigned (`params := sa.Params` -> "sa", chains resolved).
	aliases map[string]string
}

type scan struct {
	fns     map[string]*fnInfo
	apiImpl map[string]string // api -> effects function name (from Register)
	// statRoots[mode] = functions whose code calls activeStatics("mode") or
	// assignmentStatics("mode") -- the two literal-mode stat collectors.
	statRoots map[string]map[string]bool
	// modeFns[trigMode] = the dispatch function triggerMatches calls for it;
	// dispatchFns is the set of all dispatch callees (excluded from the
	// SHARED trigger read set so each mode only inherits its own branch).
	modeFns      map[string]string
	dispatchFns  map[string]bool
	unclassified []string
	// guardErrs carries rotGuard's findings; failGuard turns them into test
	// failures, and the probes inspect the list directly.
	guardErrs []string
	// mapAttributed records which map[string]string parameters had at least
	// one attributed call site ("pkg:fn:param"), set by propagateKeyReads.
	mapAttributed map[string]bool
	// mapArgFailures collects map[string]string-parameter call sites whose
	// argument could not be attributed to a Params map, resolved during
	// propagateKeyReads and surfaced by rotGuard.
	mapArgFailures []string
	// ambiguousStat records activeStatics calls whose mode is not a literal,
	// for rotGuard to reconcile against handRoots.stat.
	ambiguousStat map[string][]string
	// complete marks a scan over the REAL packages (scanPackages): the
	// apiSpecificRulesSA staleness check only makes sense there -- a probe's
	// synthetic scan deliberately contains none of the real functions.
	complete bool
	// filePkg is the package clause of the file being scanned. The rules
	// tree includes its layered subpackages (sourceFilesUnder walks "."
	// recursively), which are attributed in the rules namespace; filePkg
	// tells a engine/rules/combat or engine/rules/chars file apart so its Board calls
	// resolve to rules' combatBoard / charsBoard adapter (see scanCall).
	filePkg string
	// fileKeySets are the current file's package-level string vocabularies
	// (`var x = state.NewNameSet("A", ...)` and `var x =
	// state.NewStrCodes(state.StrEntry[T]{Key: "A", ...}, ...)`), by var
	// name: a range whitelist written as `xs.Has(k)` or `switch
	// xCodes.Code(k)` reads exactly those keys, as a literal case list
	// would.
	fileKeySets map[string][]string
}

// newScan builds an empty scan; scanPackages and the synthetic-source probes
// both start here.
func newScan() *scan {
	return &scan{
		fns:         map[string]*fnInfo{},
		apiImpl:     map[string]string{},
		statRoots:   map[string]map[string]bool{},
		modeFns:     map[string]string{},
		dispatchFns: map[string]bool{},
	}
}

// scanPackages parses the non-test sources of the rules package (dir ".",
// where a rules test binary runs) and the effects package ("../effects").
func scanPackages(t *testing.T) *scan {
	t.Helper()
	s := newScan()
	for _, spec := range []struct{ dir, pkg string }{
		{dir: ".", pkg: "rules"},
		{dir: "../effects", pkg: "effects"},
	} {
		files := sourceFilesUnder(t, spec.dir, nil)
		if len(files) == 0 {
			t.Fatalf("paramcensus: no sources under %s", spec.dir)
		}
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatalf("paramcensus: read %s: %v", f, err)
			}
			s.scanSource(t, f, spec.pkg, string(src))
		}
	}
	s.propagateKeyReads()
	s.complete = true
	return s
}

// scanSource scans one compilation unit from its bytes -- the real packages'
// files and the probes' synthetic sources all come through here. Pass one
// declares every function's signature shape (string params, map[string]string
// params, map[string]string result positions) so pass two can classify
// aliases, helper-passed maps and call-returned maps without declaration-order
// dependence; pass two collects reads, calls and attribution roots.
func (s *scan) scanSource(t *testing.T, path, pkg, src string) {
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatalf("paramcensus: parse %s: %v", path, err)
	}
	s.filePkg = af.Name.Name
	s.fileKeySets = fileKeySets(af)
	for _, decl := range af.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fi := s.fnOf(pkg, s.funcName(fd))
		position := 0
		for _, p := range fd.Type.Params.List {
			for _, pn := range p.Names {
				fi.sig = append(fi.sig, pn.Name)
				if pt, ok := p.Type.(*ast.Ident); ok && pt.Name == "string" {
					fi.strParams[pn.Name] = position
				}
				if isParamKeyType(p.Type) {
					fi.pkParams[pn.Name] = position
				}
				if isStringMap(p.Type) {
					fi.mapParams[pn.Name] = position
				}
				position++
			}
			if len(p.Names) == 0 {
				position++
			}
		}
		if fd.Type.Results != nil {
			rpos := 0
			for _, r := range fd.Type.Results.List {
				if isStringMap(r.Type) {
					for range max(1, len(r.Names)) {
						fi.stringMapResults = append(fi.stringMapResults, rpos)
						rpos++
					}
				}
				rpos += max(1, len(r.Names))
			}
		}
	}
	for _, decl := range af.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		s.scanFuncBody(t, fset, fd, pkg)
	}
}

// funcName renders a declaration's name the way fnInfo keys it: methods keep
// their receiver type ("Engine.triggerMatches").
func (s *scan) funcName(fd *ast.FuncDecl) string {
	name := fd.Name.Name
	if fd.Recv != nil && len(fd.Recv.List) > 0 {
		if star, ok := fd.Recv.List[0].Type.(*ast.StarExpr); ok {
			if id, ok := star.X.(*ast.Ident); ok {
				name = id.Name + "." + name
			}
		}
	}
	return name
}

// isStringMap reports whether the type expression is exactly
// map[string]string -- the type of every cards Params map.
func isStringMap(e ast.Expr) bool {
	mt, ok := e.(*ast.MapType)
	if !ok {
		return false
	}
	k, kok := mt.Key.(*ast.Ident)
	v, vok := mt.Value.(*ast.Ident)
	return kok && vok && k.Name == "string" && v.Name == "string"
}

// noteParamKeyRange records the loop variable of a range over a composite
// literal whose elements are all cards.PK<Key> constants (playLandForbidden's
// Player/ValidPlayer pair, plotZoneAllowed's known keys).
func noteParamKeyRange(fi *fnInfo, rs *ast.RangeStmt) {
	val, ok := rs.Value.(*ast.Ident)
	lit, isLit := rs.X.(*ast.CompositeLit)
	if !ok || !isLit || len(lit.Elts) == 0 {
		return
	}
	var keys []string
	for _, e := range lit.Elts {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return
		}
		pk, isPkg := sel.X.(*ast.Ident)
		if !isPkg || pk.Name != "cards" || !strings.HasPrefix(sel.Sel.Name, "PK") {
			return
		}
		keys = append(keys, strings.TrimPrefix(sel.Sel.Name, "PK"))
	}
	fi.pkRanges[val.Name] = keys
}

// isParamKeyType reports whether e is the type expression cards.ParamKey.
func isParamKeyType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pk, ok := sel.X.(*ast.Ident)
	return ok && pk.Name == "cards" && sel.Sel.Name == "ParamKey"
}

func (s *scan) failf(t *testing.T, pos token.Position, format string, args ...any) {
	s.unclassified = append(s.unclassified, fmt.Sprintf("%s: %s", pos, fmt.Sprintf(format, args...)))
}

func (s *scan) fnOf(pkg, name string) *fnInfo {
	key := pkg + ":" + name
	if fi, ok := s.fns[key]; ok {
		return fi
	}
	fi := &fnInfo{
		pkg: pkg, name: name,
		reads:           map[bucket]map[string]bool{},
		keyRds:          map[bucket]map[string]bool{},
		calls:           map[string]bool{},
		strParams:       map[string]int{},
		pkParams:        map[string]int{},
		pkRanges:        map[string][]string{},
		mapParams:       map[string]int{},
		aliases:         map[string]string{},
		effectStaticRds: map[string]map[string]bool{},
	}
	s.fns[key] = fi
	return fi
}

func (s *scan) addRead(fi *fnInfo, b bucket, key string) {
	if fi.reads[b] == nil {
		fi.reads[b] = map[string]bool{}
	}
	fi.reads[b][key] = true
}

func (s *scan) addKeyRead(fi *fnInfo, b bucket, param string) {
	if fi.keyRds[b] == nil {
		fi.keyRds[b] = map[string]bool{}
	}
	fi.keyRds[b][param] = true
}

// exprText renders the base expression of a .Params selector for bucket
// lookup: plain identifiers and selector/index chains of any depth
// (m.repl, pt.SA, m.repl.With, rc.cands[i].repl). An index expression
// renders with a fixed "[i]" placeholder: the bucket depends on the ELEMENT
// type (which slice it indexes), never on which element, so one table entry
// covers every index. A chain whose head is not renderable (a call result,
// a composite) renders "" and fails the rot guard.
func exprText(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		if x := exprText(v.X); x != "" {
			return x + "." + v.Sel.Name
		}
	case *ast.IndexExpr:
		if x := exprText(v.X); x != "" {
			return x + "[i]"
		}
	}
	return ""
}

// scanFile parses one source file: signatures, direct reads, calls, call-site
// literals, Register/activeStatics/dispatch-switch attribution, and the
// range-over-Params whitelist pattern (see scanRangeWhitelist).
// scanFuncBody is pass two for one function: writes, the Params-alias
// pre-pass, then reads/calls/roots. Aliases and helper-passed maps are
// classified here so a Params read cannot hide behind a renamed map.
func (s *scan) scanFuncBody(t *testing.T, fset *token.FileSet, fd *ast.FuncDecl, pkg string) {
	name := s.funcName(fd)
	fi := s.fnOf(pkg, name)
	// Assignment LHS index expressions are writes (`copy.Params["Produced"] = c`),
	// never reads.
	writes := map[ast.Node]bool{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range as.Lhs {
			if _, ok := lhs.(*ast.IndexExpr); ok {
				writes[lhs] = true
			}
		}
		return true
	})
	// Alias pre-pass: every local assigned a `.Params` selector (directly or
	// through another alias) becomes an alias; locals assigned another
	// selector's map, a map[string]string composite/make, or a call whose
	// result at that position is a map[string]string are tracked so an index
	// READ on them is classified rather than silently dropped.
	otherAliases := map[string]bool{}
	localStringMaps := map[string]bool{}
	s.collectAliases(fd.Body, fi, otherAliases, localStringMaps)
	s.scanDispatchSwitch(t, fset, fd, pkg)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.IndexExpr:
			if writes[v] {
				return true
			}
			switch xb := v.X.(type) {
			case *ast.SelectorExpr:
				if xb.Sel.Name != "Params" {
					return true // .SVars and every other map field: not a param read
				}
				s.recordParamsRead(t, fset, fi, name, v, exprText(xb.X), pkg)
			case *ast.Ident:
				if base, aliased := fi.aliases[xb.Name]; aliased {
					s.recordParamsRead(t, fset, fi, name, v, base, pkg)
					return true
				}
				if _, isMapParam := fi.mapParams[xb.Name]; isMapParam {
					s.recordMapParamRead(t, fset, fi, name, v, xb.Name)
					return true
				}
				if localStringMaps[xb.Name] {
					s.failf(t, fset.Position(v.Pos()),
						"%s: index read on local map[string]string %q that is not a tracked Params alias -- classify it", name, xb.Name)
					return true
				}
				if otherAliases[xb.Name] {
					return true // an alias of a non-Params map field: not a param read
				}
				// Anything else indexed under a plain identifier is a slice,
				// array or non-string map -- never a Params map (whose only
				// shapes are the selector, alias, helper-param and local
				// forms classified above).
				return true
			default:
				// A call result (or composite) indexed directly is a slice or a
				// non-Params map -- never a Params read (a call returning an SA
				// reaches the map only through a `.Params` selector, which the
				// case above classifies). One exception fails loudly: a call
				// whose position-0 result is itself a map[string]string must
				// not be indexed without classification.
				if ce, ok := v.X.(*ast.CallExpr); ok {
					if id, ok := ce.Fun.(*ast.Ident); ok {
						if target := s.fns[fi.pkg+":"+id.Name]; target != nil && slices.Contains(target.stringMapResults, 0) {
							s.failf(t, fset.Position(v.Pos()),
								"%s: indexes the map[string]string result of %s directly -- assign it to a tracked local or classify it", name, id.Name)
						}
					}
				}
				return true
			}
			return true
		case *ast.CallExpr:
			s.scanCompiledParamRead(t, fset, fi, name, v, pkg)
			s.scanCall(t, fset, fi, name, v, pkg)
			return true
		case *ast.RangeStmt:
			noteParamKeyRange(fi, v)
			s.scanRangeWhitelist(t, fset, fi, name, v, pkg, writes)
			return true
		}
		return true
	})
}

// compiledParamReaders are the cards node methods that read one parameter
// through its compiled ParamSet (engine/cards/params.go): `x.Param(cards.PK<Key>)`,
// `x.ParamStr(cards.PK<Key>)`, `x.HasParam(cards.PK<Key>)` and
// `x.ParamCode(cards.PK<Key>)` (the value's code stored at load) are reads of
// <Key> on base x, exactly like `x.Params["<Key>"]`.
var compiledParamReaders = map[string]bool{"Param": true, "ParamStr": true, "HasParam": true, "ParamCode": true}

// scanCompiledParamRead records a compiled-ParamSet read (see
// compiledParamReaders). The key argument must be a cards.PK<Key> constant;
// anything else fails the rot guard, so a read cannot hide behind a
// computed ParamKey.
func (s *scan) scanCompiledParamRead(t *testing.T, fset *token.FileSet, fi *fnInfo, name string, ce *ast.CallExpr, pkg string) {
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || !compiledParamReaders[sel.Sel.Name] || len(ce.Args) != 1 {
		return
	}
	if lit, isLit := ce.Args[0].(*ast.BasicLit); isLit && lit.Kind == token.STRING {
		return // not a ParamKey argument shape: some other Param method
	}
	arg, isSel := ce.Args[0].(*ast.SelectorExpr)
	if isSel {
		if pk, ok := arg.X.(*ast.Ident); !ok || pk.Name != "cards" || !strings.HasPrefix(arg.Sel.Name, "PK") {
			return
		}
	}
	base := exprText(sel.X)
	b, ok := s.bucketOf(t, fset, ce.Pos(), base, pkg)
	if !ok {
		return
	}
	if isSel {
		s.addRead(fi, b, strings.TrimPrefix(arg.Sel.Name, "PK"))
		return
	}
	if id, ok := ce.Args[0].(*ast.Ident); ok {
		if _, isParam := fi.pkParams[id.Name]; isParam {
			s.addKeyRead(fi, b, id.Name)
			return
		}
		if keys, isRange := fi.pkRanges[id.Name]; isRange {
			for _, k := range keys {
				s.addRead(fi, b, k)
			}
			return
		}
	}
	s.failf(t, fset.Position(ce.Pos()),
		"%s: computed ParamKey %s in %s.%s -- pass a cards.PK<Key> constant or forward a cards.ParamKey parameter",
		fi.name, argText(ce.Args[0]), base, sel.Sel.Name)
}

// recordParamsRead records one `.Params[...]` (or alias) access on the given
// base text -- the shared read logic for selector and aliased forms.
func (s *scan) recordParamsRead(t *testing.T, fset *token.FileSet, fi *fnInfo, name string, v *ast.IndexExpr, base, pkg string) {
	b, ok := s.bucketOf(t, fset, v.Pos(), base, pkg)
	if !ok {
		return
	}
	switch idx := v.Index.(type) {
	case *ast.BasicLit:
		if idx.Kind != token.STRING {
			s.failf(t, fset.Position(v.Pos()), "%s: non-string literal Params key %s", name, idx.Value)
			return
		}
		key, err := strconv.Unquote(idx.Value)
		if err != nil {
			s.failf(t, fset.Position(v.Pos()), "%s: unparseable Params key %s", name, idx.Value)
			return
		}
		s.addRead(fi, b, key)
	case *ast.Ident:
		if _, isParam := fi.strParams[idx.Name]; isParam {
			s.addKeyRead(fi, b, idx.Name)
			return
		}
		s.failf(t, fset.Position(v.Pos()),
			"%s: dynamic Params key %q that is not a function parameter -- resolve it via a parameter or classify it", name, idx.Name)
	default:
		s.failf(t, fset.Position(v.Pos()), "%s: unclassifiable Params key expression %T", name, v.Index)
	}
}

// recordMapParamRead records an index on a map[string]string parameter (the
// helper-passed-map form). Literal keys are attributed through the call
// sites' arguments in propagateKeyReads; a dynamic key cannot be attributed
// and fails. Whitelisted non-card maps (parseStaticLine's SVar table, ...) skip
// attribution entirely. A reader named in effectStaticLineReaders records its
// literal keys as Effect-delivered static reads instead (a dynamic key there
// is the reader's fail-closed gate loop, not a consumption).
func (s *scan) recordMapParamRead(t *testing.T, fset *token.FileSet, fi *fnInfo, name string, v *ast.IndexExpr, param string) {
	if mode, delivered := effectStaticLineReaders[fi.pkg+":"+fi.name+":"+param]; delivered {
		if lit, ok := v.Index.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if key, err := strconv.Unquote(lit.Value); err == nil && key != "" {
				if fi.effectStaticRds[mode] == nil {
					fi.effectStaticRds[mode] = map[string]bool{}
				}
				fi.effectStaticRds[mode][key] = true
			}
		}
		return
	}
	if _, skipped := stringMapParams[fi.pkg+":"+fi.name+":"+param]; skipped {
		return
	}
	var key string
	switch idx := v.Index.(type) {
	case *ast.BasicLit:
		if idx.Kind == token.STRING {
			if k, err := strconv.Unquote(idx.Value); err == nil {
				key = k
			}
		}
		if key == "" {
			s.failf(t, fset.Position(v.Pos()), "%s: non-string literal key on map[string]string parameter %q", name, param)
			return
		}
	case *ast.Ident:
		if _, isStr := fi.strParams[idx.Name]; isStr {
			// A dynamic key taken from a string parameter: the read is real
			// but its key is only known at the call sites, where BOTH the
			// key argument and the map argument must be attributed.
			key = ""
		} else {
			s.failf(t, fset.Position(v.Pos()),
				"%s: dynamic key %q on map[string]string parameter %q is not a function parameter -- classify it", name, idx.Name, param)
			return
		}
	default:
		s.failf(t, fset.Position(v.Pos()), "%s: unclassifiable key expression on map[string]string parameter %q", name, param)
		return
	}
	if fi.mapIdxRds == nil {
		fi.mapIdxRds = map[string]map[string]bool{}
	}
	if fi.mapIdxRds[param] == nil {
		fi.mapIdxRds[param] = map[string]bool{}
	}
	fi.mapIdxRds[param][key] = true
}

// collectAliases finds the Params-alias and local-string-map locals of one
// function body: single assignments (`x := y.Params`, `x := y.SVars`,
// `x := otherAlias`, `x := make(map[string]string...)`,
// `x := map[string]string{...}`, `x := f(...)` with a map[string]string
// result at that position) and var declarations of the same shapes.
func (s *scan) collectAliases(body *ast.BlockStmt, fi *fnInfo, otherAliases, localStringMaps map[string]bool) {
	track := func(lhs *ast.Ident, rhs ast.Expr) {
		rhs = ast.Unparen(rhs)
		switch r := rhs.(type) {
		case *ast.SelectorExpr:
			if r.Sel.Name == "Params" {
				fi.aliases[lhs.Name] = exprText(r.X)
			} else {
				otherAliases[lhs.Name] = true
			}
		case *ast.Ident:
			if base, ok := fi.aliases[r.Name]; ok {
				fi.aliases[lhs.Name] = base
			} else if otherAliases[r.Name] {
				otherAliases[lhs.Name] = true
			}
		case *ast.CompositeLit:
			if isStringMap(r.Type) {
				localStringMaps[lhs.Name] = true
			}
		case *ast.CallExpr:
			if callee, ok := r.Fun.(*ast.Ident); ok {
				if target := s.fns[fi.pkg+":"+callee.Name]; target != nil {
					for _, pos := range target.stringMapResults {
						if pos == 0 {
							localStringMaps[lhs.Name] = true
						}
					}
				}
			}
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.AssignStmt:
			if len(v.Rhs) == 1 && len(v.Lhs) == 1 {
				if id, ok := v.Lhs[0].(*ast.Ident); ok && (v.Tok == token.DEFINE || v.Tok == token.ASSIGN) {
					track(id, v.Rhs[0])
				}
			} else if len(v.Rhs) == 1 && len(v.Lhs) > 1 && v.Tok == token.DEFINE {
				// Multi-assign from one call: a map[string]string result at
				// position i makes LHS i a tracked local string map.
				if ce, ok := ast.Unparen(v.Rhs[0]).(*ast.CallExpr); ok {
					if callee, ok := ce.Fun.(*ast.Ident); ok {
						if target := s.fns[fi.pkg+":"+callee.Name]; target != nil {
							for _, pos := range target.stringMapResults {
								if pos < len(v.Lhs) {
									if id, ok := v.Lhs[pos].(*ast.Ident); ok {
										localStringMaps[id.Name] = true
									}
								}
							}
						}
					}
				}
			}
		case *ast.GenDecl:
			for _, spec := range v.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Values) != len(vs.Names) {
					continue
				}
				for i, val := range vs.Values {
					if id := vs.Names[i]; id != nil {
						track(id, val)
					}
				}
			}
		}
		return true
	})
}

// scanDispatchSwitch derives the trigger Mode$ dispatch from the
// registerTrigMatcher calls the per-mode files of engine/rules/trigmatch make: mode
// literal -> the matcher registered for it. (sourceFilesUnder walks engine/rules/
// recursively, so engine/rules/trigmatch's files are scanned as package "rules".) It used to read Engine.
// triggerMatches' switch; that switch became a table when the modes were split
// into their own files, so the same fact is now read from the registration.
// Hand-listing the mode functions here would be exactly the hand list this
// census must not keep.
//
// Three registration shapes carry a callee:
//
//	registerTrigMatcher(zoneChangeMatches, "ChangesZone", ...)
//	registerTrigMatcher((*Engine).zoneChangeMatches, "ChangesZone", ...)
//	registerTrigMatcher(func(e Board, ...) bool { return attacksMatches(e, ...) }, "Attacks")
//
// A func literal that calls nothing (Mode$ Always returns true inline) reads
// only the shared set, exactly as its switch arm did.
func (s *scan) scanDispatchSwitch(t *testing.T, fset *token.FileSet, fd *ast.FuncDecl, pkg string) {
	if pkg != "rules" {
		return
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		ce, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, ok := ce.Fun.(*ast.Ident)
		if !ok || id.Name != "registerTrigMatcher" || len(ce.Args) < 2 {
			return true
		}
		var modes []string
		for _, a := range ce.Args[1:] {
			if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, err := strconv.Unquote(lit.Value); err == nil {
					modes = append(modes, v)
				}
			}
		}
		if len(modes) == 0 {
			s.failf(t, fset.Position(ce.Pos()), "registerTrigMatcher call names no mode literal")
			return false
		}
		callee := trigMatcherCallee(ce.Args[0])
		if callee == "" {
			if len(modes) == 1 && modes[0] == "Always" {
				// Always' matcher returns true inline; its reads are the
				// shared set, as its switch arm's were.
				return false
			}
			s.failf(t, fset.Position(ce.Pos()), "registerTrigMatcher for %v names no local function", modes)
			return false
		}
		for _, m := range modes {
			if m != "Always" {
				s.modeFns[m] = callee
			}
			s.dispatchFns[callee] = true
		}
		return false
	})
}

// trigMatcherCallee names the matcher a registerTrigMatcher first argument
// installs: a plain function (engine/rules/trigmatch's matchers), the method of a
// method expression, or the first function or Engine method a func literal
// calls.
func trigMatcherCallee(arg ast.Expr) string {
	// zoneChangeMatches
	if id, ok := arg.(*ast.Ident); ok {
		return id.Name
	}
	// (*Engine).zoneChangeMatches
	if sel, ok := arg.(*ast.SelectorExpr); ok {
		if _, isParen := sel.X.(*ast.ParenExpr); isParen {
			return "Engine." + sel.Sel.Name
		}
	}
	fl, ok := arg.(*ast.FuncLit)
	if !ok {
		return ""
	}
	var callee string
	ast.Inspect(fl.Body, func(m ast.Node) bool {
		if callee != "" {
			return false
		}
		ce, ok := m.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := ce.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "e" {
				callee = "Engine." + sel.Sel.Name
				return false
			}
		}
		if id, ok := ce.Fun.(*ast.Ident); ok {
			callee = id.Name
			return false
		}
		return true
	})
	return callee
}

// scanCall records package-local calls (with literal args for key
// propagation) and the attribution roots the code states: effects.Register
// and rules' activeStatics/assignmentStatics. FuncLit bodies are attributed
// to the enclosing function by the caller's Inspect, so closures like
// adjustedCost's apply participate here.
func (s *scan) scanCall(t *testing.T, fset *token.FileSet, fi *fnInfo, fname string, ce *ast.CallExpr, pkg string) {
	var callee string
	switch fun := ce.Fun.(type) {
	case *ast.Ident:
		callee = fun.Name
	case *ast.SelectorExpr:
		if inner, ok := fun.X.(*ast.CallExpr); ok && pkg == "rules" && s.filePkg == "pay" {
			// engine/rules/pay reaches the engine's role interfaces as e.Eval().M
			// and e.Chars().M (layering design §9.2): an edge to rules' adapter
			// method (payEval / charsReader, engine/rules/pay_eval.go and
			// engine/rules/chars_reader.go), which forwards to the Engine reader the
			// code called before it moved.
			if is, ok := inner.Fun.(*ast.SelectorExpr); ok {
				if id, ok := is.X.(*ast.Ident); ok && id.Name == "e" && len(inner.Args) == 0 {
					switch is.Sel.Name {
					case "Eval":
						callee = "payEval." + fun.Sel.Name
					case "Chars":
						callee = "charsReader." + fun.Sel.Name
					}
				}
			}
			if callee == "" {
				return
			}
			break
		}
		if id, ok := fun.X.(*ast.Ident); ok {
			if id.Name == "e" && pkg == "rules" {
				callee = "Engine." + fun.Sel.Name
			} else if id.Name == "trigmatch" && pkg == "rules" {
				// rules -> engine/rules/trigmatch: the subpackage's files are
				// scanned as package "rules" (sourceFilesUnder is
				// recursive), so its exported matcher is a local callee.
				callee = fun.Sel.Name
			} else if id.Name == "b" && pkg == "rules" && s.filePkg == "combat" {
				// engine/rules/combat's predicates read the game through their
				// combat.Board parameter b, which rules implements as
				// combatBoard (engine/rules/combat_board.go): the call is an edge
				// to that adapter method, which forwards to the Engine
				// reader the predicate called before it moved.
				callee = "combatBoard." + fun.Sel.Name
			} else if id.Name == "b" && pkg == "rules" && s.filePkg == "chars" {
				// engine/rules/chars' layer walk reads the game through its
				// chars.Board parameter b, which rules implements as
				// charsBoard (engine/rules/chars_board.go): the same adapter edge.
				callee = "charsBoard." + fun.Sel.Name
			} else if id.Name == "pay" && pkg == "rules" && s.filePkg == "rules" {
				// rules -> engine/rules/pay: the payment layer's files are
				// scanned into the rules namespace under their own function
				// names, so a moved planner probe or cost-part walk stays an
				// attribution edge from the rules path that calls it.
				callee = fun.Sel.Name
			} else if (id.Name == "combat" || id.Name == "chars") && pkg == "rules" && s.filePkg == "rules" {
				// rules' calls into engine/rules/combat and engine/rules/chars, whose files
				// are scanned into the rules namespace under their own
				// function names.
				callee = fun.Sel.Name
			} else if id.Name == "scriptfacts" && pkg == "rules" && s.filePkg == "rules" {
				// rules -> engine/rules/scriptfacts (the 2026-10-06 rules-split): the
				// card-fact leaf's files are scanned into the rules namespace
				// under their own function names, so a rules bridge forwarder's
				// call stays an attribution edge from the rules path that calls
				// it -- the same shape as the trigmatch/pay/combat/chars cases.
				callee = fun.Sel.Name
			} else if id.Name == "params" && (pkg == "effects" || pkg == "rules") {
				// engine/effects/params, the leaf compiled-parameter package: its files
				// are scanned into the effects namespace
				// (sourceFilesUnder walks ../effects recursively), so an
				// effects call into it is a local callee. A rules-side
				// (engine/rules/pay) call is cross-package, like effects.X.
				if pkg == "rules" {
					return
				}
				callee = fun.Sel.Name
			} else if strings.HasPrefix(fname, id.Name+".") {
				// a method calling another method on the same receiver
				callee = id.Name + "." + fun.Sel.Name
			} else {
				return // cross-package (effects.X) or unrelated selector: not local
			}
		} else {
			return
		}
	default:
		return
	}
	if (callee == "Engine.activeStatics" || callee == "Engine.assignmentStatics" || callee == "combatBoard.Statics") && pkg == "rules" {
		if len(ce.Args) > 0 {
			if lit, ok := ce.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if mode, err := strconv.Unquote(lit.Value); err == nil {
					if s.statRoots[mode] == nil {
						s.statRoots[mode] = map[string]bool{}
					}
					s.statRoots[mode][fname] = true
					// assignmentStatics is a collector LIKE activeStatics, so
					// its own stat-param reads (the EffectZone$ gate) are
					// attributed through this call edge into the caller's mode
					// bucket (activeStatics is a handRoots.stat entry instead).
					if callee == "Engine.assignmentStatics" {
						fi.calls[callee] = true
					}
					return
				}
			}
		}
		if s.ambiguousStat == nil {
			s.ambiguousStat = map[string][]string{}
		}
		s.ambiguousStat[fname] = append(s.ambiguousStat[fname], fset.Position(ce.Pos()).String())
		return
	}
	fi.calls[callee] = true
	if callee == "Register" && pkg == "effects" && len(ce.Args) == 2 {
		if lit, ok := ce.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if api, err := strconv.Unquote(lit.Value); err == nil {
				if id, ok := ce.Args[1].(*ast.Ident); ok {
					s.apiImpl[api] = id.Name
				}
			}
		}
	}
	if len(ce.Args) == 0 {
		return
	}
	args := make([]string, len(ce.Args))
	exprs := make([]string, len(ce.Args))
	for i, a := range ce.Args {
		exprs[i] = argText(a)
		if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if v, err := strconv.Unquote(lit.Value); err == nil {
				args[i] = v
			}
		}
		// A cards.PK<Key> constant argument attributes a ParamKey key
		// parameter exactly like a string literal does a string one.
		if sel, ok := a.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "PK") {
			if pk, ok := sel.X.(*ast.Ident); ok && pk.Name == "cards" {
				args[i] = strings.TrimPrefix(sel.Sel.Name, "PK")
			}
		}
	}
	fi.callSites = append(fi.callSites, callSite{callee: callee, args: args, exprs: exprs})
}

// argText renders an argument expression for map[string]string-parameter
// attribution: plain identifiers, one-level selector chains and parenthesised
// forms of those; anything else renders "" (unattributable, and the rot
// guard says so when it is a map argument).
func argText(e ast.Expr) string {
	switch v := ast.Unparen(e).(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		if x, ok := v.X.(*ast.Ident); ok {
			return x.Name + "." + v.Sel.Name
		}
	}
	return ""
}

// scanRangeWhitelist handles `for k := range X.Params` shapes (X a selector
// base or a tracked alias): a range over a Params map whose body switches on
// the range variable is a READ of the keys named in the case clauses (the
// whitelist). DigUntil's two withheld-parameter prefix scans are classified
// separately: recognition followed only by a Note is not a semantic read.
// Any other range shape is a rot-guard failure.
func (s *scan) scanRangeWhitelist(t *testing.T, fset *token.FileSet, fi *fnInfo, fname string, rs *ast.RangeStmt, pkg string, writes map[ast.Node]bool) {
	var base string
	switch x := rs.X.(type) {
	case *ast.SelectorExpr:
		if x.Sel.Name != "Params" {
			return
		}
		base = exprText(x.X)
	case *ast.Ident:
		if b, ok := fi.aliases[x.Name]; ok {
			base = b
		} else {
			return // range over some other map: not a Params read
		}
	default:
		return
	}
	b, ok := s.bucketOf(t, fset, rs.X.Pos(), base, pkg)
	if !ok {
		return
	}
	keyIdent, ok := rs.Key.(*ast.Ident)
	if !ok {
		s.failf(t, fset.Position(rs.X.Pos()), "%s: range over Params without an index variable", fname)
		return
	}
	var keys []string
	switched := false
	ast.Inspect(rs.Body, func(n ast.Node) bool {
		if set, ok := s.keySetCall(n, keyIdent.Name, "Has"); ok {
			switched = true
			keys = append(keys, set...)
			return true
		}
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if set, ok := s.keySetCall(sw.Tag, keyIdent.Name, "Code"); ok {
			switched = true
			keys = append(keys, set...)
			return true
		}
		tag, ok := sw.Tag.(*ast.Ident)
		if !ok || tag.Name != keyIdent.Name {
			return true
		}
		switched = true
		for _, c := range sw.Body.List {
			cc, ok := c.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, e := range cc.List {
				if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, err := strconv.Unquote(lit.Value); err == nil {
						keys = append(keys, v)
					}
				}
			}
		}
		return false
	})
	if !switched {
		// saMentionsGoaded recognizes IsGoaded in any inline filter value so
		// effects can install the matching filter resolver. Recognition only;
		// it does not consume any SA parameter.
		if pkg == "effects" && fname == "saMentionsGoaded" {
			return
		}
		// saMentionsColors is the same recognition for a colour word in any
		// inline filter value, so effects can ask rules for the layer-5
		// derived-colour table. Recognition only; it consumes no SA
		// parameter.
		if pkg == "effects" && fname == "saMentionsColors" {
			return
		}
		// saMentionsKeywords is the same recognition for a keyword predicate
		// (with<X>/without<X>/hasKeyword<X>) along the Sub chain, so effects
		// can ask rules for the layer-derived keyword table. Recognition
		// only; it consumes no SA parameter.
		if pkg == "effects" && fname == "saMentionsKeywords" {
			return
		}
		// saMentionsPT is the same recognition for a P/T-reading filter
		// (SpecReadsPT) along the Sub chain, so effects can ask rules for the
		// characteristic-defining P/T table. Recognition only; it consumes
		// no SA parameter.
		if pkg == "effects" && fname == "saMentionsPT" {
			return
		}
		// abilityReferencesX (engine/effects/flipcoin.go) recognizes the standalone
		// token "X" in any parameter value along an ability's Sub chain, so a
		// NoCall$ True coin-flip outcome branch fires once with the total
		// (Ral Zarek, Guest Lecturer's NumTurns$ X) instead of once per
		// matching flip. Recognition only; it reads no key and consumes no SA
		// parameter.
		if pkg == "effects" && fname == "abilityReferencesX" {
			return
		}
		// faceAbilitiesNameExiledWithSource (engine/effects/context.go) recognizes
		// the ExiledWithSource word in any param value of the source face's
		// A: lines, so an exile it performs records its provenance
		// (Mimeoplasm, Revered One). Recognition only; it reads no key and
		// consumes no SA parameter.
		if pkg == "effects" && fname == "faceAbilitiesNameExiledWithSource" {
			return
		}
		// disableTriggersUnread dynamically validates every parameter name
		// against the DisableTriggers grammar. This is a structural key scan,
		// not a card-parameter consumer to attribute to a primitive bucket.
		if pkg == "rules" && fname == "disableTriggersUnread" {
			return
		}
		// unreadKeys (engine/effects/changezoneall_params.go) is the typed parameter
		// compilers' unread report: a structural key scan against a known-key
		// table, not a card-parameter consumer.
		if pkg == "effects" && fname == "unreadKeys" {
			return
		}
		// plainManaParams (engine/effects/mana_params.go) is the same kind of
		// structural scan: a subset test of the ability's keys against the
		// plain-production table (Produced$/Amount$, which compileMana reads
		// by key, plus Cost$ and presentation/AI keys). Recognition only.
		if pkg == "effects" && fname == "plainManaParams" {
			return
		}
		// unmodelledConditionKey (engine/effects/condition_census.go) is the
		// Condition* shape classifier's key scan: a structural pass over the
		// ability's raw Params map testing membership in conditionEvaluatedKeys,
		// not a card-parameter consumer to attribute to a primitive (its job is
		// the census ratchet and the fail-closed Note, not to consume the key).
		if pkg == "effects" && fname == "unmodelledConditionKey" {
			return
		}
		// A copy loop (`for k, v := range src.Params { dst.Params[k] = v }`)
		// is not a read: every use of the key sits in a write-position index.
		if rangeKeyIsWriteOnly(rs, keyIdent.Name, writes) {
			return
		}
		// A FILTERED copy (`for k, v := range src.Params { if k != "X" { dst.Params[k] = v } }`)
		// is likewise not a read: it deliberately omits one already-resolved
		// key (DamageSource, resolved once by the caller) and copies every
		// other key into a new SA. Matched by shape, not by function name, so
		// extracting or renaming the helper cannot silently turn the copy into
		// an unclassified read.
		if filteredParamsCopy(rs, keyIdent.Name, writes) {
			return
		}
		s.failf(t, fset.Position(rs.X.Pos()),
			"%s: range over Params is neither the case-whitelist nor a copy shape -- classify it", fname)
		return
	}
	for _, k := range keys {
		s.addRead(fi, b, k)
	}
}

// keySetCall reports whether n is `<set>.<method>(key)` on one of the
// current file's key-set vars, and returns that set's keys.
func (s *scan) keySetCall(n ast.Node, key, method string) ([]string, bool) {
	ce, ok := n.(*ast.CallExpr)
	if !ok || len(ce.Args) != 1 {
		return nil, false
	}
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return nil, false
	}
	recv, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil, false
	}
	if arg, ok := ce.Args[0].(*ast.Ident); !ok || arg.Name != key {
		return nil, false
	}
	set, ok := s.fileKeySets[recv.Name]
	return set, ok
}

// fileKeySets collects a file's package-level NewNameSet / NewStrCodes vars
// whose keys are all string literals.
func fileKeySets(af *ast.File) map[string][]string {
	out := map[string][]string{}
	for _, decl := range af.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, sp := range gd.Specs {
			vs, ok := sp.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
				continue
			}
			ce, ok := vs.Values[0].(*ast.CallExpr)
			if !ok {
				continue
			}
			fn := ce.Fun
			if ix, ok := fn.(*ast.IndexExpr); ok {
				fn = ix.X
			}
			sel, ok := fn.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			var keys []string
			all := true
			lit := func(e ast.Expr) {
				if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
					if v, err := strconv.Unquote(bl.Value); err == nil {
						keys = append(keys, v)
						return
					}
				}
				all = false
			}
			switch sel.Sel.Name {
			case "NewNameSet":
				for _, a := range ce.Args {
					lit(a)
				}
			case "NewStrCodes":
				for _, a := range ce.Args {
					cl, ok := a.(*ast.CompositeLit)
					if !ok {
						all = false
						continue
					}
					for _, el := range cl.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok {
							if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Key" {
								lit(kv.Value)
							}
						}
					}
				}
			default:
				continue
			}
			if all && len(keys) > 0 {
				out[vs.Names[0].Name] = keys
			}
		}
	}
	return out
}

// filteredParamsCopy accepts a Params copy loop that deliberately omits one
// or more already-resolved keys and copies every other key/value into a new
// SA map. Two body shapes are accepted (the code has carried both across
// refactors):
//
//	for k, v := range src.Params { if k != "X" { dst.Params[k] = v } }
//	for k, v := range src.Params { if k == "X" { continue }; dst.Params[k] = v }
//
// Recognition is by SHAPE, not by function name: the key must appear only in
// (a) comparison guards against a constant string, and (b) write-position
// index expressions `dst.Params[k]` that are assignments. Every such
// assignment must copy the range value straight through. The copy consumes no
// parameter, so it contributes no read; any other use of the key falls through
// to the rot guard.
func filteredParamsCopy(rs *ast.RangeStmt, key string, writes map[ast.Node]bool) bool {
	if key != "k" {
		return false
	}
	wrote := false
	for _, stmt := range rs.Body.List {
		switch v := stmt.(type) {
		case *ast.IfStmt:
			// A guard that compares the key against a constant string and
			// either copies inside or `continue`s. Anything else rejects.
			if v.Else != nil || !keyConstCompare(v.Cond, key) {
				return false
			}
			if len(v.Body.List) != 1 {
				return false
			}
			if br, ok := v.Body.List[0].(*ast.BranchStmt); ok {
				if br.Tok != token.CONTINUE {
					return false
				}
				continue // `if k == "X" { continue }` filter
			}
			if !keyCopyAssign(v.Body.List[0], key, writes) {
				return false
			}
			wrote = true
		case *ast.AssignStmt:
			if !keyCopyAssign(v, key, writes) {
				return false
			}
			wrote = true
		default:
			return false
		}
	}
	return wrote
}

// keyCopyAssign reports whether stmt is `dst.Params[k] = v` (the key in
// write-position index, the range value copied straight through).
func keyCopyAssign(stmt ast.Stmt, key string, writes map[ast.Node]bool) bool {
	as, ok := stmt.(*ast.AssignStmt)
	if !ok || as.Tok != token.ASSIGN || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
		return false
	}
	ix, ok := as.Lhs[0].(*ast.IndexExpr)
	if !ok || !writes[ix] {
		return false
	}
	id, ok := ix.Index.(*ast.Ident)
	if !ok || id.Name != key {
		return false
	}
	val, ok := as.Rhs[0].(*ast.Ident)
	return ok && val.Name == "v"
}

// keyConstCompare reports whether cond is a `key == "X"` / `key != "X"`
// comparison of the range key against a constant string, with no other use of
// the key.
func keyConstCompare(cond ast.Expr, key string) bool {
	be, ok := cond.(*ast.BinaryExpr)
	if !ok || (be.Op != token.EQL && be.Op != token.NEQ) {
		return false
	}
	id, ok := be.X.(*ast.Ident)
	if !ok || id.Name != key {
		return false
	}
	lit, ok := be.Y.(*ast.BasicLit)
	return ok && lit.Kind == token.STRING
}

// rangeKeyIsWriteOnly reports whether the range body is a pure Params copy
// loop: every statement is `dst.Params[key] = v` (a collected write-position
// index) and the key never appears on any right-hand side.
func rangeKeyIsWriteOnly(rs *ast.RangeStmt, key string, writes map[ast.Node]bool) bool {
	usesKey := func(e ast.Expr) bool {
		found := false
		ast.Inspect(e, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == key {
				found = true
			}
			return !found
		})
		return found
	}
	for _, stmt := range rs.Body.List {
		as, ok := stmt.(*ast.AssignStmt)
		if !ok || as.Tok != token.ASSIGN || len(as.Lhs) != 1 {
			return false
		}
		ix, ok := as.Lhs[0].(*ast.IndexExpr)
		if !ok || !writes[ix] {
			return false
		}
		id, ok := ix.Index.(*ast.Ident)
		if !ok || id.Name != key {
			return false
		}
		for _, rhs := range as.Rhs {
			if usesKey(rhs) {
				return false
			}
		}
	}
	return true
}

func cloneKeySet(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src))
	for k := range src {
		out[k] = true
	}
	return out
}

// bucketOf classes a Params base. effects: everything is an SA map. rules:
// the verified baseBuckets table; anything else is a rot-guard failure.
func (s *scan) bucketOf(t *testing.T, fset *token.FileSet, pos token.Pos, base, pkg string) (bucket, bool) {
	if pkg == "effects" {
		return bSA, true
	}
	if b, ok := baseBuckets[base]; ok {
		return b, true
	}
	s.failf(t, fset.Position(pos),
		"unclassified Params base %q -- add it to baseBuckets with a type justification", base)
	return 0, false
}

// effectStaticLineReaders names the effects helpers that read a
// parseStaticLine-built body an api:Effect's StaticAbilities$ list names, and
// the static mode the read applies to. Such a body is never a printed S: line,
// so rules' printed-static read set (d.stat) has no branch for a key only the
// Effect registration path consumes; the raw-Effect-child census check credits
// these literal keys alongside it. AddHiddenKeyword$ is the corpus's case:
// hiddenKeywordGrantFromLine is the can't-block grant arm (Falter, Sundering
// Eruption) and untapDenialGrantFromLine the untap sentence arm. A dynamic-key
// loop in either helper is its fail-closed whitelist scan, never a
// consumption, so only literal indexes are collected. An entry must name a
// real function that still reads a literal key, or the rot guard fails.
var effectStaticLineReaders = map[string]string{
	"effects:hiddenKeywordGrantFromLine:params": "Continuous",
	"effects:untapDenialGrantFromLine:params":   "Continuous",
}

// stringMapParams whitelists the map[string]string-typed parameters whose
// maps are NOT card Params maps, so their index reads are not attributed:
// each entry is "pkg:func:param" with its justification. Anything not listed
// here AND not called with a `.Params`/alias argument fails the rot guard.
var stringMapParams = map[string]string{
	// engine/rules/pay/manacostsubcounter.go ManaAbilityWithSubX: svars is the
	// activation's face SVar table, read by the NAME an Amount$ spells (Kyren
	// Toy's Amount$ Y -> SVar$X/Plus.1 -> Count$xPaid) -- an SVar-body lookup,
	// not a card Params map.
	"rules:manaAmountFromPaidX:svars":  "SVars table lookup by an Amount$ name, not a card Params map",
	"rules:manaChainWithAmountX:svars": "SVars table lookup by an Amount$ name, not a card Params map",
	"rules:svarReadsXPaid:svars":       "SVars table lookup along an Amount$ SVar$ chain, not a card Params map",
	// engine/rules/raise_cost_extra.go resolveRaiseCostText / raiseAnnounceName:
	// svars is the RaiseCost static's source-face SVar table, read by the
	// NAME a Cost$ token's count field spells (Sac<X/...>'s X, the March
	// cycle's Y -> SVar$Exiled chain) -- an SVar-body lookup, not a card
	// Params map.
	"rules:resolveRaiseCostText:svars": "SVars table lookup by a RaiseCost Cost$ count name, not a card Params map",
	"rules:raiseAnnounceName:svars":    "SVars table lookup along a RaiseCost count's SVar$ chain, not a card Params map",
	// ETB choice option builders receive the source ability's selector map;
	// the map is forwarded to type-choice enumeration, not consumed as card
	// Params by the census.
	"rules:Engine.typeChoiceOptions:params": "ETB type-choice selector map, not a card Params map",
	// engine/effects/misc.go parseStaticLine: svars is the face's SVars table (a
	// cards.SA's SVar: bodies), read by NAME to fetch a static line -- not a
	// card Params map.
	"effects:parseStaticLine:svars": "SVars table lookup by static-line name, not a card Params map",
	// engine/effects/effect.go GrantedStaticModes: svars is the face's SVar table
	// (ctx.SVars / abFace.SVars), read by NAME -- the StaticAbilities$ list
	// from the SA's own Params -- to fetch each granted static line's Mode$
	// value; not a card Params map.
	"effects:GrantedStaticModes:svars":       "SVars table lookup by StaticAbilities$ name, not a card Params map",
	"effects:CloneStaticGrantReadable:svars": "SVars table lookup by named Clone static, not a card Params map",
	// engine/effects/clone.go CloneNamedGrantsReadable: the face SVar table read by
	// the AddSVars$/AddTriggers$ grant names, not card Params.
	"effects:CloneNamedGrantsReadable:svars": "SVars table lookup by named Clone AddSVars$/AddTriggers$ grant, not a card Params map",
	// engine/effects/clone_etb_selector.go CloneETBSpendSelector reads the source
	// face's SVar table by the fixed spend variable name, not card Params.
	"effects:CloneETBSpendSelector:svars": "source-face SVars lookup for the ETB cast-spend selector, not a card Params map",
	// engine/effects/clone_etb_selector.go cloneETBSVarBody: svars is the face's
	// SVar table (a cards.SA's SVar: bodies), read by the NAME an own-P/T
	// SetPower$/SetToughness$ setter spells (Hulking Metamorph's X/Y) -- an
	// SVar-body lookup, not a card Params map.
	"effects:cloneETBSVarBody:svars": "SVars table lookup by a Clone own-P/T setter name, not a card Params map",
	// Goad-static helpers inspect map arguments copied from parsed SVar
	// statics, not card SA Params; their callers classify the actual source.
	"effects:goadStaticGrantReadable:params": "parsed Goad static-line Params map, not a card SA Params map",
	// engine/effects/staticline.go adjustLandPlaysGrantFromLine: params is a
	// parseStaticLine-built static line (an SVar body) passed from effEffect,
	// not a card SA Params map. Its AdjustLandPlays$ value is also read by
	// rules' printed-static walk, so the generic stat read set already
	// attributes it. (The AddHiddenKeyword$ readers in the same file are in
	// effectStaticLineReaders instead -- rules has no printed read for them.)
	"effects:adjustLandPlaysGrantFromLine:params": "parseStaticLine-built static line (an SVar body), not a card Params map",
	"effects:adjustLandPlaysGrantFromLine:svars":  "SVars table lookup by an AdjustLandPlays$ value naming a Count$ChosenNumber SVar, not a card Params map",
	// engine/effects/effect_gaincontrol.go gainControlStaticKeysReadable and
	// effectGainControlGrant: params is the same parseStaticLine-built static
	// line (an SVar body) the other Effect-delivered grant readers take, its
	// GainControl$/CheckSVar$/SVarCompare$/Affected$ values read here; the
	// api:Effect's own parameters are the compiled EffectParams accessors.
	"effects:gainControlStaticKeysReadable:params": "parseStaticLine-built static line (an SVar body), not a card Params map",
	"effects:effectGainControlGrant:params":        "parseStaticLine-built static line (an SVar body), not a card Params map",
	"effects:animateSelfMayPlayGrant:params":       "parseStaticLine-built static line (an SVar body) from Animate staticAbilities$, not a card Params map",
	// engine/effects/staticline.go addTriggerGrantFromLine: params is the same
	// parseStaticLine-built static line (AddTrigger$ is read by rules' printed
	// static walk too); svars is the effect's SVar table, read by the
	// AddTrigger$ trigger name.
	"effects:addTriggerGrantFromLine:params": "parseStaticLine-built static line (an SVar body), not a card Params map",
	"effects:addTriggerGrantFromLine:svars":  "SVars table lookup by AddTrigger$ trigger name, not a card Params map",
	// engine/effects/restrictions.go replacementRedirectsToExile: params is one
	// ReplaceWith$ line parseReplacementLine built from the face's SVar
	// table (the Fizzle$ rider the exile-redirect admission reads), not a
	// card Params map.
	"effects:replacementRedirectsToExile:params": "parseReplacementLine-built ReplaceWith$ line map, not a card Params map",
	// engine/effects/misc.go compoundRememberedSpec: params is the map parseStaticLine
	// built from one SVar static line -- its ValidCard$/ValidTarget$ keys are
	// consumed here, but the map originates in an SVar body, not a card's
	// Params map.
	"effects:compoundRememberedSpec:params": "keys of a parseStaticLine-built static line (an SVar body), not a card Params map",
	// engine/effects/restrictions.go CantPlayLandParamsReadable: the Origin$ value read is
	// a parseStaticLine-built SVar static-line map (its keys are the whitelist
	// CantPlayLandParamsReadable reports on), and it is passed the raw map from
	// both effects' effEffect registration arm and rules' play_land_restriction,
	// which read the SAME keys through the compiled accessors (sv.ParamStr,
	// ce.RestrictParam) that the census attributes -- so this whitelist does not
	// hide a card-parameter read.
	"effects:CantPlayLandParamsReadable:params": "Origin$ value of a parseStaticLine-built static line (an SVar body); the card Params reads are the rules-side compiled accessors",
	// engine/rules/cast.go bodyReadsAllTargeted: svars is the source face's (or
	// merged pile's) SVar table, walked by SVar NAME to decide whether a
	// cost head reaches the AllTargeted$ count ref (the alltargeted1 scope
	// gate) -- an SVar-body lookup, not a card Params map.
	"rules:bodyReadsAllTargeted:svars": "SVars table lookup by SVar name for the AllTargeted$ cost-head scan, not a card Params map",
	// engine/rules/cast.go bodyReadsRef: the shared transitive SVar walk behind
	// bodyReadsAllTargeted and bodyReadsRootTarget (the root-target arm of
	// the equip-reduce window probe). svars is the source face's (or merged
	// pile's) SVar table, walked by SVar NAME -- an SVar-body lookup, not a
	// card Params map. Whitelisting the callee also silences the caller
	// attribution of every site that forwards its own svars into it.
	"rules:bodyReadsRef:svars": "SVars table lookup by SVar name for the transitive AllTargeted$/Targeted$ ref scan, not a card Params map",
	// engine/rules/mayplay.go mayPlayGateRejected: params IS a card Params map, but
	// every key the function indexes is indexed ONLY to fail the MayPlay
	// static closed (mayPlayUnreadGates + MayPlayPlayer$) -- a fail-closed
	// gate is a RECOGNITION, not a consumption: the static is withheld whole
	// and the key is never honoured. CheckSVar$/SVarCompare$ are NOT in that
	// set any more: they are genuinely consumed, via effects.CheckSVarHolds
	// (Engine.mayPlayConditionGateHolds on the may-play family and
	// continuousGateHolds on the generic Continuous bucket), so they
	// correctly read. Whitelisting this function keeps its residual
	// recognitions out of the read sets; without it the keys would propagate
	// into mayPlayStatic's reads (propagateKeyReads attributes a callee's
	// indexed keys to the caller that passes the map) and mask the
	// genuinely unread gate keys of every MayPlay static. A NEW fail-closed
	// gate reader must be whitelisted here too, or its recognition reads mask
	// real gaps.
	"rules:mayPlayGateRejected:params": "fail-closed MayPlay gate recognition (mayPlayUnreadGates + MayPlayPlayer$) -- a rejection, never a consumption",
	// engine/rules/mayplay.go mayPlayGateRejectedOther: the same fail-closed MayPlay
	// gate recognition as mayPlayGateRejected above -- the helper only
	// carries the family of keys the mutate-token carve-out left behind
	// (ValidSA$ is indexed by the CALLER now, and only to admit the exact
	// Spell.Mutate token mayPlayKinds classifies), so this whitelist keeps
	// its residual recognitions out of the read sets like the parent entry
	// does.
	"rules:mayPlayGateRejectedOther:params": "fail-closed MayPlay gate recognition split out of mayPlayGateRejected (mayPlayUnreadGates + MayPlayPlayer$) -- a rejection, never a consumption",
	// engine/rules/mayplay.go mayPlayConditionGateHolds: params is a card Params map,
	// but the helper only forwards it to Engine.checkSVarHolds, whose
	// CheckSVar$/SVarCompare$ reads are already attributed through the generic
	// Continuous bucket (continuousGateHolds -> checkSVarHolds) -- the
	// whitelist keeps this forwarding call from being mistaken for an
	// unclassified third argument. The MayPlay family's read set gains the
	// keys via that same generic union, so this masks nothing.
	"rules:Engine.mayPlayConditionGateHolds:params": "card Params map forwarded to checkSVarHolds; CheckSVar$/SVarCompare$ are read on the generic Continuous bucket",
	// engine/rules/class_level.go Engine.classBandGateHolds: params IS a card Params
	// map, but the only key it indexes is ClassBand$ -- a compile-time band the
	// cards keyword expansion injects onto a kw:Class granted body, never a key
	// a raw corpus face carries. Attributing the read would add no gap (the
	// census measures raw corpus faces), and the call sites forward a Params
	// map that the surrounding gate functions already own, so the whitelist
	// keeps this lookup from being mistaken for an unclassified third map.
	"rules:Engine.classBandGateHolds:params": "reads only the compile-time ClassBand$ key the kw:Class expansion injects, never a raw corpus Params key",
	// engine/effects/misc.go MayPlayStaticParams: params is a map parseStaticLine
	// built from one SVar static line (or the S: line's own Params map passed
	// by engine/rules/layers.go's mayPlayGrant) -- the MayPlay-family keys it
	// whitelists are static-line keys, not a card Params map.
	"effects:MayPlayStaticParams:params": "keys of a static may-play line (S: or parseStaticLine-built), not a card Params map",
	// engine/effects/misc.go mayPlayGrantFromLine: params is the map parseStaticLine
	// built from one SVar static line -- the same SVar-body shape
	// compoundRememberedSpec reads.
	"effects:mayPlayGrantFromLine:params": "keys of a parseStaticLine-built static line (an SVar body), not a card Params map",
	// engine/effects/misc.go mayPlayFreeGrantFromLine: the same parseStaticLine-built
	// SVar static line, the FREE-cast MayPlay grant arm's whitelist (the
	// MayPlayWithoutManaCost$ True shape).
	"effects:mayPlayFreeGrantFromLine:params": "keys of a parseStaticLine-built static line (an SVar body), not a card Params map",
	// engine/effects/misc.go MayPlayFreeStaticParams: the same static-line map -- the
	// free-cast shape's own whitelist, shared grammar with MayPlayStaticParams.
	"effects:MayPlayFreeStaticParams:params": "keys of a static may-play line (S: or parseStaticLine-built), not a card Params map",
	// engine/effects/misc.go mayPlayParamsScan: the ONE key-scan every MayPlay
	// whitelist delegates to (the key-range loop plus the rider reads). Its
	// reads are also made -- and genuinely attributed -- by engine/rules/mayplay.go's
	// mayPlayStatic on the static family, so skipping the effects-side
	// attribution masks nothing.
	"effects:mayPlayParamsScan:params": "shared key-scan of a static may-play line (S: or parseStaticLine-built), not a card Params map",
	// engine/effects/misc.go mayPlayEffectParams: the Effect-delivery sibling of
	// MayPlayStaticParams -- the same static-line map, widened by the
	// ValidAfterStack$ qualifier the effect registration path carries.
	"effects:mayPlayEffectParams:params": "keys of a static may-play line (S: or parseStaticLine-built), not a card Params map",
	// engine/effects/misc.go mayPlayEffectFreeParams: the free-cast Effect-delivery
	// sibling, the same static-line map.
	"effects:mayPlayEffectFreeParams:params": "keys of a static may-play line (S: or parseStaticLine-built), not a card Params map",
	// engine/effects/misc.go cascadeKeywordGrantFromLine: params is the same
	// parseStaticLine-built SVar static line (the AddKeyword$ Cascade grant
	// arm's whitelist); its dynamic gate-key loop (Condition/CheckSVar/...) is
	// a fail-closed recognition, never a consumption.
	"effects:cascadeKeywordGrantFromLine:params": "keys of a parseStaticLine-built static line (an SVar body), not a card Params map",
	// engine/effects/misc.go setMaxHandSizeGrantFromLine: params is the same
	// parseStaticLine-built SVar static line (the SetMaxHandSize$ grant arm's
	// whitelist); its dynamic gate-key loop (Condition/CheckSVar/...) is a
	// fail-closed recognition, never a consumption.
	"effects:setMaxHandSizeGrantFromLine:params": "keys of a parseStaticLine-built static line (an SVar body), not a card Params map",
	// engine/effects/staticeffect.go parseStaticEffectGrant: params is the map
	// parseStaticLine built from one SVar static line -- the StaticEffect$
	// rider's Continuous body (AddType$/AddColor$/AddKeyword$/...), whose keys
	// are static-line keys, not a card Params map.
	"effects:parseStaticEffectGrant:params": "keys of a parseStaticLine-built SVar static line (the StaticEffect$ rider body), not a card Params map",
	// engine/effects/misc.go parseReplacementLine: svars is the face's SVars table
	// (an Effect's ReplacementEffects$ body lives behind an SVar name),
	// mirroring parseStaticLine's svars -- not a card Params map.
	"effects:parseReplacementLine:svars": "SVars table lookup by replacement-line name, not a card Params map",
	// engine/effects/misc.go replacementLineWith: params is the map
	// parseReplacementLine built from one SVar replacement line -- its
	// ReplaceWith$ key is consumed here, but the map originates in an SVar
	// body, not a card's Params map.
	"effects:replacementLineWith:params": "keys of a parseReplacementLine-built static line (an SVar body), not a card Params map",
	// engine/effects/misc.go replacementLineCantHappen: params is the map
	// parseReplacementLine built from one SVar replacement body -- the
	// Layer$ CantHappen recognition of the bodyless form (Mistrise Village's
	// AntiMagic) reads the same SVar body shape, not a card Params map.
	"effects:replacementLineCantHappen:params": "keys of a parseReplacementLine-built replacement line (an SVar body), not a card Params map",
	// engine/effects/misc.go replacementLinePrevents: params is the map
	// parseReplacementLine built from one SVar replacement body -- the
	// bodyless Prevent$ True DamageDone recognition (Selfless Squire's
	// RPrevent) reads the same SVar body shape, not a card
	// Params map.
	"effects:replacementLinePrevents:params": "keys of a parseReplacementLine-built replacement line (an SVar body), not a card Params map",
	// engine/effects/misc.go redirectExileBody / selfExileIdiom: body and sub
	// are replacementBodyParams-built maps of an
	// Effect's ReplaceWith$ SVar body and its SubAbility$ line, svars the
	// face's SVar table the SubAbility$ name is looked up in -- recognitions
	// of the Effect-created "exile it instead" redirect, not card Params maps.
	"effects:redirectExileBody:body":        "keys of a replacementBodyParams-built ReplaceWith$ SVar body, not a card Params map",
	"effects:redirectExileBody:svars":       "SVars table lookup by SubAbility$ name, not a card Params map",
	"effects:redirectSubName:body":          "keys of a replacementBodyParams-built SubAbility$ SVar body, not a card Params map",
	"effects:redirectRiderChain:svars":      "SVars table lookup by SubAbility$ name, not a card Params map",
	"effects:redirectLineRemembered:params": "parseReplacementLine-built ReplaceWith$ line map, not a card Params map",
	// engine/effects/restrictions.go replacementMovedBodyLiveKind / redirectTapBody
	// the same parseReplacementLine-built line map, now also read for
	// the ReplacementResult$/ValidCause$ riders, and the DB$ Tap | ETB$ True
	// body's replacementBodyParams-built map.
	"effects:replacementMovedBodyLiveKind:params":                "parseReplacementLine-built ReplaceWith$ line map (ReplacementResult$/ValidCause$ riders), not a card Params map",
	"effects:effectDrawBodyLive:params":                          "parseReplacementLine-built Event$ Draw line map (matcher keys only), not a card Params map",
	"effects:effectDrawBodyExilesRememberedPlayerTopcard:params": "parseReplacementLine-built Event$ Draw line map (one-shot gate + SVar body keys), not a card Params map",
	"effects:effectBodyEndsInSelfExile:svars":                    "SVars table lookup by SubAbility$ name along a Draw replacement body, not a card Params map",
	"effects:redirectTapBody:body":                               "keys of a replacementBodyParams-built ReplaceWith$ SVar body, not a card Params map",
	"effects:redirectTapBody:svars":                              "SVars table lookup by SubAbility$ name, not a card Params map"}

// propagateKeyReads resolves two indirect read shapes:
//
//   - `.Params[paramIdent]` reads: every caller of a function that reads one
//     of its own string parameters as a key gains the literal keys passed at
//     those positions (hasStat / statList / actorMatches /
//     effects/count's Num-body).
//   - map[string]string-parameter reads (the helper-passed-map form): a
//     literal key indexed on such a parameter is attributed to the caller
//     with the BUCKET of the argument expression -- which must be a `.Params`
//     selector or a tracked Params alias; anything else is a
//     mapArgFailure the rot guard surfaces. parseStaticLine and
//     compoundRememberedSpec are whitelisted (stringMapParams): their maps
//     are SVar tables and parsed static lines, not card Params.
func (s *scan) propagateKeyReads() {
	s.mapAttributed = map[string]bool{}
	// Key indirection is transitive (effScry passes "ScryNum" into
	// effLookAndArrange's numKey, which forwards it into Num's key), so the
	// walk runs to a fixpoint: each round attributes literals through the
	// key-parameters recorded in earlier rounds. keyRds grows monotonically,
	// so the rounds converge (32 is far above the longest call chain in
	// engine/effects/ or engine/rules/).
	for round := 0; round < 32; round++ {
		if !s.propagateKeyReadsOnce() {
			break
		}
	}
}

// propagateKeyReadsOnce runs one full pass over every call site, attributing
// literal keys and recording key-indirection; it reports whether the pass
// added anything (so the fixpoint loop above knows when to stop).
func (s *scan) propagateKeyReadsOnce() bool {
	added := false
	count := func(fi *fnInfo, b bucket, set map[string]bool, k string) bool {
		if set == nil {
			return true
		}
		return !set[k]
	}
	for _, fi := range s.fns {
		for _, cs := range fi.callSites {
			target := s.fns[fi.pkg+":"+cs.callee]
			if target == nil {
				continue
			}
			for b, params := range target.keyRds {
				for param := range params {
					idx, ok := target.strParams[param]
					callerKeyParams := fi.strParams
					if !ok {
						idx, ok = target.pkParams[param]
						callerKeyParams = fi.pkParams
					}
					if !ok || idx >= len(cs.args) {
						continue
					}
					if cs.args[idx] != "" {
						if count(fi, b, fi.reads[b], cs.args[idx]) {
							added = true
						}
						s.addRead(fi, b, cs.args[idx])
						continue
					}
					// Key indirection: the caller forwards one of its OWN
					// string parameters as the callee's key parameter (the
					// effLookAndArrange(h,c,sa,numKey,..) -> Num(,,key,..)
					// chain behind Scry's ScryNum$ and Surveil's Amount$).
					// Record the read against the caller's parameter so a
					// still-outer caller passing a literal attributes through
					// it; a non-identifier argument cannot be followed and
					// stays unattributed, exactly as before.
					if pname := cs.exprs[idx]; pname != "" {
						if _, isParam := callerKeyParams[pname]; isParam {
							if count(fi, b, fi.keyRds[b], pname) {
								added = true
							}
							s.addKeyRead(fi, b, pname)
							continue
						}
					}
				}
			}
			for param, keys := range target.mapIdxRds {
				idx, ok := target.mapParams[param]
				if !ok || idx >= len(cs.exprs) {
					continue
				}
				s.mapAttributed[target.pkg+":"+target.name+":"+param] = true
				arg := cs.exprs[idx]
				var base string
				switch {
				case strings.HasSuffix(arg, ".Params"):
					base = strings.TrimSuffix(arg, ".Params")
				case strings.HasSuffix(arg, ".RestrictParams"):
					// state.ContinuousEffect.RestrictParams
					// (engine/state/continuous.go:321) is an Effect-delivered
					// static's own S: parameters -- the same map a printed
					// sv.Params is; its base buckets as a static.
					base = strings.TrimSuffix(arg, ".RestrictParams")
				default:
					if b, isAlias := fi.aliases[arg]; isAlias {
						base = b
						break
					}
					s.mapArgFailures = append(s.mapArgFailures, fmt.Sprintf(
						"%s calls %s passing %q for map[string]string parameter %q -- not a Params map; classify it in stringMapParams or fix the argument",
						fi.name, target.name, arg, param))
					continue
				}
				b, ok := s.bucketOf(nil, token.NewFileSet(), token.NoPos, base, fi.pkg)
				if !ok {
					continue // already recorded as unclassified by bucketOf
				}
				for key := range keys {
					if key == "" {
						s.mapArgFailures = append(s.mapArgFailures, fmt.Sprintf(
							"%s: map[string]string parameter %q of %s is indexed with a dynamic key -- classify it",
							target.name, param, fi.name))
						continue
					}
					if fi.reads[b] == nil || !fi.reads[b][key] {
						added = true
					}
					s.addRead(fi, b, key)
				}
			}
		}
	}
	return added
}

// closureReads unions fn's own reads with everything reachable through its
// package-local calls. exclude skips dispatch callees (the shared trigger set
// must not inherit every mode's reads). visited memoises; out accumulates.
func (s *scan) closureReads(fi *fnInfo, exclude map[string]bool, visited map[string]bool, out map[bucket]map[string]bool) {
	if visited[fi.name] {
		return
	}
	visited[fi.name] = true
	// NOTE: fi.keyRds deliberately does NOT join here -- a `.Params[param]`
	// read only counts once propagateKeyReads resolved it to literal keys at
	// call sites (which land in fi.reads of the callers). Unresolved key
	// parameters are not reads.
	for b, keys := range fi.reads {
		if out[b] == nil {
			out[b] = map[string]bool{}
		}
		for k := range keys {
			out[b][k] = true
		}
	}
	for callee := range fi.calls {
		if exclude[callee] {
			continue
		}
		if target := s.fns[fi.pkg+":"+callee]; target != nil {
			s.closureReads(target, exclude, visited, out)
		}
	}
}

// ---------------------------------------------------------------------------
// 2. Attribution roots the code does not state in a machine-readable position
// ---------------------------------------------------------------------------

// foreignAbilityReaders names the effects functions inside an API's
// implementation closure that read OTHER abilities' parameters through
// another API's typed compiler: their closures are cut from the implementing
// API's read set, since what they read is never the resolving ability's own
// parameter. producibleSymbols (engine/effects/mana_reflected.go) reads each
// reflected permanent's own mana abilities' Produced$ through effects.ManaOf;
// followed, compileMana's reads (the AddsCounters$/PersistentMana$/... riders)
// would join api:ManaReflected's read set and mask a reflected ability's own
// unread rider. The set is cut from both an API implementation's closure and
// effects.Resolve's generic closure (the filter matcher can also inspect a
// foreign permanent's mana abilities). The rot guard fails on an entry naming
// no effects function.
var foreignAbilityReaders = map[string]bool{
	"producibleSymbols": true,
	// engine/effects/effect.go: effChangeZone's CR 610.3b guard
	// (exileUntilOpponentMonarchMet) reads its SubAbility$ Effect's
	// Triggers$ through effects.EffectOf (Palace Jailer's DBEffect), never a
	// ChangeZone parameter.
	"effectNamesBecomeMonarchTrigger": true,
}

// handEffectsRoots are effects functions registered by function value rather
// than through effects.Register. Their Params reads remain live through that
// separate registry even though the call-graph scan cannot see the map edge.
var handEffectsRoots = []string{
	// engine/effects/condition_manaspent.go: rules' trigger-time condition
	// check (trigger_condition.go) and kgen call it directly on a self-enters
	// trigger to read its intervening-if mana-spent gate (CR 603.4).
	"SelfETBInterveningManaSpent",
	// predicates in engine/effects/filter.go registers this predicate as a function
	// value; its Cost$ reads inspect a candidate card's printed spell cost.
	"noAbilitiesPermanent",
	// engine/rules/cast_etbchoice.go calls this directly to admit an as-enters Clone
	// body's SubAbility$ rider chain; it scans the rider links' own keys to
	// fail closed on any key outside the implemented shape.
	"CloneETBSubChainOK",
	// engine/effects/castcombat.go: the bots (bots/botpolicy/combat.go,
	// board_inc.go) and the card view (engine/view/card.go) call this
	// advisory predicate directly; its NumAtt$/NumDef$ reads (through
	// literalPumpAmount) are a heuristic over a printed Pump, not a
	// resolution consumer, so they join no API's read set.
	"CastCombatTrick",
	// engine/effects/castpump.go: reached from the exported cast-pump
	// predicates the rules cast path calls directly, outside any
	// Register'd implementation.
	"readPump",
	// engine/effects/land_return.go: the rules' landWontStay and dirac's adapter call
	// it directly on a land's own enters trigger, for a play_land option's
	// LandWontStay; its reads inspect that trigger's return shape.
	"EntryLandReturn",
	// engine/rules/cast_etbchoice.go calls this directly on an as-enters
	// ChooseNumber body to decide whether the entry asks or draws from the
	// engine rng (Haktos the Unscarred's Random$ True). It reads only that
	// rider, so it joins no API's read set.
	"ChooseNumberAtRandom",
	// engine/effects/castselfmill.go: the bots' self-mill guard
	// (bots/botpolicy combat.go, board_inc.go) and the card view call these
	// advisory classifiers directly on a printed face; their Dig/DigUntil/
	// Repeat/WinsGame reads are a heuristic over the printed chain, not a
	// resolution consumer, so they join no API's read set.
	"CastNameKeyedSelfMill",
	"EmptyLibraryWin",
	// engine/effects/castpayorlose.go: the same advisory shape for the Pact
	// cycle's pay-next-upkeep-or-lose cost; the DelayedTrigger and LosesGame
	// reads join no API's read set.
	"CastPayOrLoseCost",
}

// apiSpecificRulesSA names the rules functions whose SA (bSA) reads execute
// only inside the listed APIs' code paths -- NOT for every cast/activation/
// targeting of any primitive. Their direct SA reads are REMOVED from the
// generic rules union and attributed to exactly the named APIs, so the mana
// path's `Amount$`/`Produced$` reads no longer mask e.g. api:Sacrifice's
// genuinely unread `Amount$`, and an unless-pay `UnlessCost$` read
// no longer masks api:Sacrifice's unread `UnlessCost$`. Each entry was
// verified by reading its callers: every call site sits on a path only that
// API reaches (the mana-ability offer/payment/resolution chain, the Charm
// mode ask, the modal-trigger placement ask, resumeResolution's surviving
// body re-entry). The rot guard fails on a stale entry (renamed function, or
// one that no longer reads SA params); a NEW api-specialised path must be
// added here or its reads over-suppress every other API's real gaps.
var apiSpecificRulesSA = map[string][]string{
	// The mana-ability chain. A mana ability's production
	// parameters (Produced$, Amount$, RestrictValid$, the riders) are read
	// once, by effects.compileMana, reached through effMana; the entries below
	// are the remaining mana-only rules functions that still read the
	// activation tier's own keys (Cost$, UnlessCost$, ActivationLimit$,
	// IsPresent$, ...) on a mana ability, so those reads must not join the
	// generic union. Each runs on mana abilities (api:Mana) only: the
	// wheel's cost prefix, the potential-play planner's relaxed census proof
	// (it returns at once for any other API), the plain-Mana activation gate
	// (Shrine of the Forsaken Gods' IsPresent$/PresentCompare$, Urza's
	// Workshop's Activation$ Metalcraft), the triggered-mana recognition and
	// the resolution chain. An ability's Cost$ is read once, by
	// pay.AbilityCompiledCost through the ability's cost slot, for every API.
	"ManaAbilityCostPrefix":                 {"Mana"},
	"Engine.paymentPlanRelaxedAlternatives": {"Mana"},
	"ManaActivationGateHolds":               {"Mana"},
	"Engine.resolveManaAbilityRefOriginal":  {"Mana"},
	"Engine.resolveManaEffect":              {"Mana"},
	// The Charm mode paths (modeTargetsAvailable, modalTargetSA) read the
	// MODE bodies' targeting through effects.TargetsOf's compiled
	// TargetParams, so they carry no read of their own. The Charm's own
	// Choices$/CharmNum$ reads are effects.compileCharm's, reached through
	// effCharm.
	// The activation offer's self-harm fact (decision.Option.SelfSkipTurns,
	// botpolicy A6): abilitySelfSkipTurns reads Defined$/NumTurns$ only on
	// the api:SkipTurn links of an offered ability's Sub chain.
	"abilitySelfSkipTurns": {"SkipTurn"},
	// resumeResolution, the surviving body re-entry (effect_paid, optional,
	// copy_targets). The attribution dates from when it also settled the
	// now-removed unless-pay answer (effCounter/effCopySpellAbility's
	// UnlessCost$) and the "play" answer (Play's own riders
	// WithoutManaCost$/PlayCost$/ReplaceGraveyard$/ImprintPlayed$/
	// ShowCards$). Left in the generic union, those reads were never
	// attributable to api:Play. Play's genuinely unread RememberPlayed$
	// stays unmasked (nothing here reads it).
	"Engine.resumeResolution": {"Counter", "CopySpellAbility", "Play"},
	// The ward payment path: only the Ward keyword's expanded trigger
	// reaches these, so their UnlessCost$ reads belong to api:Ward alone --
	// left in the generic union they would mask every other API's unread UnlessCost$
	// (measured: api:Tap on Blood Crypt/Hallowed Fountain; api:Sacrifice's
	// UnlessCost$ read moved to the registered effSacrifice gate (vexdev),
	// so no generic read masks any api:Sacrifice gap).
	"Engine.beginWardPayment":  {"Ward"},
	"Engine.settleWardPayment": {"Ward"},
	// The triggered-cost repeat-count bound: AnnounceMax$ is carried only by
	// the AB$ ImmediateTrigger lines that pay a Mana<...\NumTimes> cost
	// (measured over the corpus at the current pin: every Announce$ NumTimes
	// carrier is api:ImmediateTrigger), so its read belongs to that API alone.
	// Left in the generic union it would mark AnnounceMax$ read for every
	// primitive, masking any future non-ImmediateTrigger carrier's gap.
	"announceMaxBound": {"ImmediateTrigger"},
	// The opening-hand pregame actions: applyOpeningEffect, its delayed-
	// trigger registration and the answer handler run ONLY on the expanded
	// opening-action SVar of a MayEffectFromOpeningHand keyword (Chancellor
	// of the Tangle, Gemstone Caverns, Impatient Iguana), so their
	// Origin$/Destination$/BecomeStartingPlayer$/Triggers$/SubAbility$
	// reads belong to the APIs such an action carries (ChangeZone for the
	// put-onto-battlefield shape, PutCounter for the counter rider, Effect
	// for the delayed-trigger shape) -- left in the generic union they
	// would mask every other API's unread Destination$ (measured:
	// api:Counter on Force of Will and Remand). applyOpeningEffect's own
	// reads (the counter rider's CounterNum$/CounterType$) live on
	// effects.PutCounterOf's compiled struct.
	"Engine.registerOpeningEffectTriggers": {"ChangeZone", "PutCounter", "Effect"},
	"Engine.handleOpening":                 {"ChangeZone", "PutCounter", "Effect"},
	// The token-creation replacement dispatch: these read the ReplaceWith$
	// body of an R:Event$ CreateToken replacement line ONLY -- the body is
	// by definition a DB$ ReplaceToken SA, so the Type$/Amount$/TokenScript$/
	// ValidChoices$ reads belong to api:ReplaceToken alone -- left in the
	// generic union they would mask every other API's unread Amount$
	// (measured: api:ChangeZone). The dispatcher's SA-param reads live in
	// driveTokenReplacements and poseChosenTokenReplacement since the
	// chosen-copy election (Esix/Moonlit/Mirrormind) moved them out of
	// continueCreateTokenReplacements.
	"Engine.driveTokenReplacements":      {"ReplaceToken"},
	"Engine.poseChosenTokenReplacement":  {"ReplaceToken"},
	"Engine.applyTokenReplacementToPlan": {"ReplaceToken"},
	// The CR 616.1 AddCounter order machinery reads the ReplaceWith$ body of
	// an R:Event$ CounterChange replacement line ONLY -- the body is by
	// definition a DB$ ReplaceCounter SA, so its Amount$ read belongs to
	// api:ReplaceCounter alone (the same shape the token dispatch above
	// scopes); left in the generic union it would mark Amount$ read for
	// every other API (measured: api:ChangeZone). Only counterReplaceOp
	// reads the body parameters now; the two application functions consume
	// its priced result.
	"Engine.counterReplaceOp":  {"ReplaceCounter"},
	"tokenReplacementsCommute": {"ReplaceToken"},
	"tokenReplApplies":         {"ReplaceToken"},
	// The body-defined entry-counter fold (engine/rules/entry_counters.go,
	// entryBodyAbsorbable) carries no read of its own: its
	// ETB$/CounterNum$/CounterType$ and withheld-modifier reads live on
	// effects.PutCounterOf's compiled struct, and its Defined$ Self read on
	// effects.DefinedOf's compiled Ref (the generic
	// Defined-reference tier every API reads).

	// The DB$ ReplaceSplitDamage redirect body (engine/rules/replacement_splitdamage.go)
	// is applied inline for that body only, so its DamageTarget$/VarName$
	// reads belong to api:ReplaceSplitDamage alone -- left in the generic
	// union they would mark both keys read for every other API.
	"Engine.splitDamageRecipient":        {"ReplaceSplitDamage"},
	"Engine.applyReplaceSplitDamageBody": {"ReplaceSplitDamage"},

	// plainManaShape (engine/rules/mana_plain.go) returns at once unless the
	// ability is api:Mana, so its Produced$/Amount$/Cost$ reads belong to
	// api:Mana alone.
}

// apiSpecificRulesStat is the stat-bucket twin of apiSpecificRulesSA: it
// names the rules functions whose static (bStat) reads execute only for a
// synthetic FAMILY of a static mode -- NOT for every static of that mode.
// Their reads are removed from the generic mode union and attributed to the
// synthetic mode named in the value ("Continuous.MayPlay": statics whose
// Mode$ is Continuous AND that carry a MayPlay$ value -- the only mode the
// corpus pairs MayPlay$ with, measured 656/656 MayPlay$ lines are Mode$
// Continuous at the corpus pin). The synthetic mode's read set is the base
// mode's union PLUS the family closures -- a MayPlay static is still a
// Continuous static and every generic Continuous consumer still reads it.
//
// Left in the generic union these reads would mask every other Continuous
// static's genuinely unread gate keys: mayPlayStatic evaluates IsPresent$ /
// MayPlayLimit$ live, but only for MayPlay$ statics -- Angelic Overseer's
// IsPresent$ and Master of Etherium's CharacteristicDefining$ were all
// masked exactly this way. The family
// split restores them. Condition$ and CheckSVar$/SVarCompare$ later joined
// the generic Continuous bucket legitimately: the statics wave's generic
// restriction/cost gates read them on every Continuous static.
// The rot guard fails on a stale entry (renamed function, or one that no
// longer reads static params); a NEW mode-scoped reader must be added here
// or its reads over-suppress every other static's real gaps.
// mayPlayStaticParams attributes these genuine effects/mayPlayParams map reads
// to the synthetic MayPlay static family; the forwarded map parameter itself
// is intentionally stringMapParams-whitelisted.
var mayPlayStaticParamReads = map[string]bool{
	"MayPlayIgnoreColor": true,
	"MayPlayIgnoreType":  true,
}

var apiSpecificRulesStat = map[string]string{
	// The MayPlay grant path: mayPlayGrantScoped (mayPlayGrant's body, the
	// offer walk's per-card evaluation, over the card's own face statics and
	// activeStatics "Continuous") carries the family's propagated reads (propagateKeyReads
	// attributes mayPlayStatic's map indexes to it), and
	// warpGraveyardAllowed scans Continuous MayPlay statics directly over
	// the face's Statics slice (Timeline Culler's explicit graveyard-Warp
	// permission) -- it was previously a generic Continuous root
	// (handRoots.stat), which masked ValidSA$/EffectZone$ for every plain
	// Continuous static.
	"Engine.mayPlayGrantScoped": "Continuous.MayPlay",
	// The permission enumerator (engine/rules/mayplay.go's mayPlayPermissions,
	// called from legal.go's mayPlaySpellIds to list each still-unused
	// MayPlayText$-typed permission) reads MayPlay statics directly through
	// mayPlayStatic, so it is a family root exactly like the grant path --
	// left generic it would mask a plain Continuous static's real unread
	// keys.
	"Engine.mayPlayPermissions": "Continuous.MayPlay",
	"warpGraveyardAllowed":      "Continuous.MayPlay",
	// The raise walk (engine/rules/mayplay.go's mayPlayRaiseCost, called from
	// legal.go's may-play spell word and land walks and cast.go's "mayplay"
	// cost case): it carries mayPlayStatic's propagated reads (RaiseCost$
	// among them, the genuine consumption that replaced the old fail-closed
	// recognition), so it is family-attributed exactly like the grant path --
	// left generic it would mask a plain Continuous static's real unread
	// keys.
	"Engine.mayPlayRaiseCost": "Continuous.MayPlay",
	// The alt-cost delivery path (engine/rules/mayplay.go's mayPlayAltCosts, called
	// from alternativeCosts): it reads MayPlay statics' MayPlayAltManaCost$
	// live -- Darksteel Monolith's "pay {0} rather than the mana cost" --
	// so its read is family-attributed like the grant path's, never in the
	// generic Continuous union.
	"Engine.mayPlayAltCosts": "Continuous.MayPlay",
	// The printed-cost permission read (engine/rules/mayplay.go's
	// mayPlayPlainGrant, called from the may-play spell walk and beginCast):
	// it runs mayPlayStatic over the same two static sources and reads
	// MayPlayAltManaCost$ to tell a permission that prices its own cast
	// (Valgavoth, Terror Eater) from a printed-cost one, so its reads are
	// family-attributed exactly like the grant path's.
	"Engine.mayPlayPlainGrant": "Continuous.MayPlay",
	// The ValidSA$ classifier (engine/rules/mayplay.go's mayPlayKinds, called from
	// legal.go's may-play spell walk): it reads MayPlay statics' ValidSA$
	// live -- Brokkos, Apex of Forever's `ValidSA$ Spell.Mutate` permits
	// ONLY the mutate cast from the graveyard, which the split into the
	// plain and mutate halves encodes -- so its read is family-attributed
	// exactly like the grant path's, never in the generic Continuous union.
	"Engine.mayPlayKinds": "Continuous.MayPlay",
	// The MayPlaySource host read (engine/rules/mayplay.go's mayPlayGrantedBy, the
	// cost chain's ValidSpell$ Spell.MayPlaySource / CastSa
	// Spell.MayPlaySource answer): it walks the same MayPlay statics the
	// grant path does, keeping the permissions a given host granted, so its
	// read is family-attributed exactly like the grant path's.
	"Engine.mayPlayGrantedBy": "Continuous.MayPlay",
	// The grant's ReplaceGraveyard$ Exile rider read (engine/rules/mayplay.go's
	// mayPlayReplacesGraveyard, called from beginCast's "mayplay" case): it
	// walks the same MayPlay statics under mayPlayStaticBenefits and
	// mayPlayGrantedBy and reads that rider key, so its read is
	// family-attributed exactly like the grant path's -- left generic it
	// would mask a plain Continuous static's real unread keys.
	"Engine.mayPlayReplacesGraveyard": "Continuous.MayPlay",
	// The MayPlayWithFlash$ timing rider (engine/rules/mayplay_riders.go): it
	// reads MayPlay statics' MayPlayWithFlash$ live and runs mayPlayStatic over
	// the same sources, so it is family-attributed like the grant path.
	"mayPlayFlashGranted": "Continuous.MayPlay",
	// The MayPlayIgnoreColor$/MayPlayIgnoreType$ payment rider of a printed
	// static with a MayPlayPlayer$ beneficiary (engine/rules/mayplay_riders.go,
	// Ian Malcolm): it reads those MayPlay statics' rider keys live and asks
	// mayPlayGrantedBy for the grant, so it is family-attributed too.
	"mayPlayStaticRider": "Continuous.MayPlay",
	// quietStaticMayPlay (engine/rules/quiet_facts.go), the quiet-seat proof's
	// per-face may-play scan: quietCastOpen and quietSelfReducePipFloor call
	// it over a face's own Statics slice to detect any may-play cost key
	// (MayPlay$/MayPlayAltManaCost$/MayPlayWithoutManaCost$) that could
	// substitute or remove the cast's mana cost -- the same family keys
	// mayPlayKinds and mayPlayAltCosts read, so its reads are
	// family-attributed like theirs and never join the generic Continuous
	// union.
	"quietStaticMayPlay": "Continuous.MayPlay",
}

// statFamilyInternal names the rules functions whose static reads are family
// reads but which are NOT attribution roots -- their map-indexed keys
// propagate to their CALLERS (propagateKeyReads attributes a callee's
// indexed keys to the caller that passes the map), so every caller must be
// an apiSpecificRulesStat root; a generic caller would carry the family's
// reads in its own read set and re-mask the mode's genuinely unread keys.
// The rot guard enforces exactly that caller discipline.
var statFamilyInternal = []string{
	// mayPlayStatic, the per-static gate reader: mayPlayGrant is its only
	// legitimate caller.
	"Engine.mayPlayStatic",
}

// genericSAExcludes is the third attribution class: rules functions whose SA
// reads genuinely run for every activated ability EXCEPT the named APIs --
// the generic ability-offer loop (engine/rules/legal.go legalActions) skips
// cards.IsManaAbilityAPI abilities, so its abilityPresentHolds gate never executes
// for Mana/ManaReflected and must not mark those APIs' IsPresent$/
// PresentCompare$ read (the Verge/Temple-of-the-False-God Mana.IsPresent set
// is a separate, still-open gap). Each entry's keys are removed from the
// generic rules union and attributed to every api EXCEPT the named ones --
// the mirror image of apiSpecificRulesSA. The rot guard fails on a stale
// entry (renamed function, or one that no longer reads SA params).
var genericSAExcludes = map[string][]string{
	"Engine.abilityPresentHolds": {"Mana", "ManaReflected"},
}

// statPassThrough names the collectors that forward a CALLER's literal mode to
// activeStatics: their own non-literal activeStatics call is not a root, the
// literal-mode call sites of the collector are (scanCall records those like
// activeStatics literals). Each entry carries its justification.
var statPassThrough = map[string]string{
	"combatBoard.Statics": "engine/rules/combat's Board.Statics (engine/rules/combat_board.go) re-views activeStatics(mode) " +
		"as combat.Static values; every engine/rules/combat caller passes a literal mode, recorded as that mode's root",
}

// handRoots declares ATTRIBUTION (which function to read for a primitive) for
// the few roots the code does not state via Register / the dispatch switch /
// activeStatics literals. The reads still come from the scanned bodies.
var handRoots = struct {
	stat map[string][]string
	trig []string
	repl []string
}{
	stat: map[string][]string{
		// adjustedCost's local `apply` closure and costModifiers' range over
		// []string{"RaiseCost", "ReduceCost"} both call activeStatics with a
		// variable; the literals sit at their callers. Declared instead of
		// refactored so the scan stays read-only over production code.
		"RaiseCost": {"Engine.costModifiersWithTargets", "Engine.costModifiersWithTargetsX", "Engine.paymentPlanHasTargetDependentModifier",
			"costStaticMayReachManaAbility"},
		// quietSelfReducePipFloor (engine/rules/quiet_facts.go) prices the
		// quiet-seat proof's §2.5 self-ReduceCost refinement: it scans the
		// face's own Statics slice for self-scoped generic-only ReduceCost
		// lines and reads the same ValidCard$/Color$ the pricing side reads
		// (statics_costmods.go:431, statics_costapply.go:45), with no
		// activeStatics call -- the same direct-scan shape
		// mustAttackRequired has. Its may-play key reads live in
		// quietStaticMayPlay and are family-attributed below.
		"ReduceCost": {"Engine.costModifiersWithTargets", "Engine.costModifiersWithTargetsX", "Engine.paymentPlanHasTargetDependentModifier",
			"quietSelfReducePipFloor", "costStaticMayReachManaAbility",
			// planTargetCostFloor (potential_plan.go) prices the
			// consumption-only arm's one-target cost floor: it scans the
			// collected ReduceCost statics' ValidCard$/ValidTarget$/Amount$
			// and their gate directly, the same reads the pricing side
			// (costModifiersWithTargets) makes -- the same direct-scan shape
			// quietSelfReducePipFloor has.
			"Engine.planTargetCostFloor"},
		"SetCost": {"Engine.paymentPlanHasTargetDependentModifier", "costStaticMayReachManaAbility",
			// the floor's SetCost walk refuses any target-priced set (the
			// same ValidTarget$/target-reading check
			// paymentPlanHasTargetDependentModifier makes).
			"Engine.planTargetCostFloor"},
		"OptionalCost": {"Engine.optionalCostViews", "Engine.reduceColorOptionalViews"},
		// paymentPlanManaConvertName (payment_plan_interference.go) names the
		// restricting ManaConvert static behind a global auto-pay decline: it
		// walks manaConvPrintedSources and the active ManaConvert statics
		// directly, reading ValidPlayer$ and ManaConversion$ like
		// manaConversionParts does.
		"ManaConvert": {"Engine.manaConversionParts", "Engine.paymentPlanManaConvertName"},
		// staticEffects filters on st.Mode != "Continuous" before reading.
		// activeStatics (the battlefield-only restriction collector) and
		// collectActionStatics (the AddAbility$ mana-grant membership walk)
		// now read the same statics' EffectZone$ through effectZoneOK -- the
		// Continuous EffectZone$ gate shared with staticEffects and
		// collectCostStatics -- so their reads are attributed here like the
		// other direct-scan roots.
		"Continuous": {"Engine.staticEffects", "Engine.activeStatics", "Engine.collectActionStatics",
			"warpGraveyardAllowed", "Engine.maxSpeedAbilities",
			// The may-play grant walks read the Continuous static's Params
			// through mayPlayGrant over the face's Statics slice -- the same
			// direct-scan shape warpGraveyardAllowed has (mayPlaySpellIds also
			// scans the exiled card's own EffectZone$ Exile self-grant).
			"Engine.mayPlaySpellIds", "Engine.mayPlayLandIds",
			// The mana walk's AddAbility$ pre-filter reads the same
			// Continuous statics' AddAbility$ once per offer walk, over the
			// collectActionStatics snapshot, instead of once per object.
			"actionStaticSource.addAbilityContinuous",
			// offBattlefieldGrantedWalk reads the same Continuous AddAbility$
			// carriers' Condition$/Affected$/AddAbility$ over that same
			// actionStaticSource snapshot (the off-battlefield MaxSpeed
			// grant offer) -- the direct-scan shape actionStaticSource's
			// pre-filter has.
			"offBattlefieldGrantedWalk"},
		// maxSpeedAbilities scans Continuous AddAbility$/Condition$MaxSpeed
		// statics directly over the face's Statics slice (CR 702.179e's
		// max-speed grant), with no activeStatics call -- the same
		// direct-scan shape.
		// mustAttackRequired scans MustAttack statics directly, with no
		// activeStatics call; its Params reads are the whitelist switch.
		"MustAttack": {"Engine.mustAttackRequired"},
		// panharmoniconStatics (engine/rules/statics_echo.go) holds the
		// activeStatics("Panharmonicon") literal, but every Params read
		// (ValidMode$/ValidCause$/.../ValidCard$) lives in its CALLER
		// panharmoniconEchoes, which the root's callee closure never
		// reaches. Declared so the mode's read set is the echoes walk's.
		"Panharmonicon": {"Engine.panharmoniconEchoes"},
		// untapOtherStaticsMatch scans UntapOtherPlayer statics directly over
		// the face's Statics slice (Endbringer's foreign-untap shape), with
		// no activeStatics call -- the same direct-scan shape
		// mustAttackRequired has. staticPresentHolds (its IsPresent$/
		// PresentCompare$ gate) is reached through it.
		"UntapOtherPlayer": {"Engine.untapOtherStaticsMatch"},
		// SpellCopyAllowed scans CantBeCopied statics directly over the
		// pile's Statics slice (the stack-copy enforcement walk in
		// statics.go), with no activeStatics call -- the same direct-scan
		// shape mustAttackRequired has. Its reads are the shared
		// EffectZone$/ValidCard$ static gate.
		"CantBeCopied": {"Engine.SpellCopyAllowed"},
		// castLimitBinds calls staticView.numLimitEachTurn through sv, a
		// selector edge the scanner does not infer. Both callers are
		// CantBeCast paths (offer and CR 601.2e recheck), so its
		// NumLimitEachTurn$ read belongs to that mode alone.
		"CantBeCast": {"numLimitEachTurn"},
		// tapPowerValue is the caller of the TapPowerValue literal root
		// tapPowerValueStatics (activeStatics("TapPowerValue")): it reads the
		// matched static's own ValidSA$/ValidCard$/Value$ from one shared
		// helper, so a caller of the collector root is not reachable FROM
		// that root and must be declared here -- the AttackRestrict shape.
		"TapPowerValue": {"Engine.tapPowerValue"},
		// countersRemainApplies calls activeStatics with the countersRemainMode
		// constant (the single home of the CountersRemain word) rather than a
		// literal, and its off-battlefield arm reads the card's own printed
		// CountersRemain static. Both are the mode's reads; declare the root
		// so the scan attributes them.
		"CountersRemain": {"Engine.countersRemainApplies"},
	},
	// The trigger-queue drain and the stack-resolution paths read trigger
	// params (OptionalDecider$, TriggerDescription$, Static$, ValidCard$)
	// outside triggerMatches' dispatch: the drain (pushTrigger and the labels
	// it renders), the resolve-time optional ask (resolveTop), the triggered
	// mana-ability gate (isTriggeredManaAbility), the referent bindings
	// (triggerReferents) and the stack-optional query (StackOptional). All are
	// mode-SHARED machinery; each mode still adds its own dispatch branch on
	// top.
	trig: []string{
		// PaymentPlanFoldableManaAdded (engine/rules/pay/planshape.go) is the
		// planner's closed-world shape test of a matched Mode$ ManaAdded
		// line: it reads the line's own keys through Trigger.Param's
		// membership list and the gates (Static$/Produced$/Player$) through
		// the cards.Trigshape helpers, matched already through the real
		// matcher (Engine.triggerMatches) by manaAddedFold.observe -- a call
		// through that struct's func fields, which the closure walk cannot
		// trace, so the reads are attributed here like the other
		// dedicated-hook roots above.
		"PaymentPlanFoldableManaAdded",
		"EntryLandReturn", "Engine.pushTrigger", "Engine.triggerLabel", "Engine.abilityLabel",
		"Engine.resolveTop", "Engine.isTriggeredManaAbility", "Engine.triggerReferents",
		"Engine.StackOptional", "Engine.optionalDecider",
		// putTriggersOnStack is the queue drain's root: its
		// groupOrderDuplicates step reads the OrderDuplicates$ trigger
		// parameter (through orderDuplicatesGroup / triggerOrdersDuplicates)
		// to keep duplicate instances of a flagged line adjacent. The drain
		// has no machine-readable mode root, so it is declared here like the
		// other queue-drain reads above.
		"Engine.putTriggersOnStack",
		// checkAttackerUnblockedOnceTriggers is a dedicated hook queued from
		// engine/rules/turn.go's declare-blockers round-complete branch, NOT from
		// checkTriggers (unlike checkAttackerBlockedTriggers / checkBlocksTriggers
		// / checkChapterTriggers, which checkTriggers calls and so reach through
		// Engine.triggerMatches). It reads its own mode's ValidDefenders$ /
		// ValidAttackingPlayer$ directly, so the scan needs the explicit root to
		// attribute those reads.
		"Engine.checkAttackerUnblockedOnceTriggers",
		// AttackerUnblocked has the same round-complete dedicated hook, but
		// queues one instance per matching attacker and reads ValidCard$ /
		// ValidDefender$ against the attacker and its actual defender.
		"Engine.checkAttackerUnblockedTriggers",
		// The static-grant's trigger walk (AddTrigger$): mode-SHARED machinery
		// like the drain above -- a granted trigger whose mode has a
		// trigMatchers entry matches through triggerMatches' own dispatch. The
		// dedicated-hook modes (AttackerBlocked/AttackerBlockedByCreature,
		// AttackerUnblocked/AttackerUnblockedOnce, Blocks, Chapter, Attached,
		// …) have no trigMatchers entry and are dispatched by their own
		// granted walks instead, so a granted instance of one of those matches
		// elsewhere -- not here.
		"Engine.checkGrantedStaticTriggers",
		// The live trigger walk's zone-skip classifier (trigger_zoneskip.go)
		// re-reads zoneGate's TriggerZones$/ActiveZones$ and the Phase$
		// diagnostic's spec as pure syntax, mode-shared, to decide which
		// hidden zones the walk may pass over; the reads that give those
		// params meaning stay in zoneGate/phaseGate under triggerMatches.
		"Engine.faceTriggerZones",
		// triggerOnlyFromBattlefield (engine/rules/source_char_lki.go) answers
		// SourceLeftBattlefieldSince from a stored trigger's own text: whether
		// it can only have triggered from the battlefield, read as syntax
		// (TriggerZones$, its ActiveZones$ spelling, or a Battlefield Origin$)
		// by the same spelling zoneGate gives those params meaning under
		// triggerMatches. It runs from an effects hook on the resolving
		// ability, outside the dispatch walk.
		"triggerOnlyFromBattlefield",
		// The event-matched delayed registrations (Chancellor of the Annex's
		// opening-hand Mode$ SpellCast shape): the registration re-parses the
		// stored trigger body, and the firing walker re-evaluates its
		// ValidCard$/ValidActivatingPlayer$/PlayerTurn$ clauses at fire time,
		// outside triggerMatches' dispatch walk.
		"Engine.registerOpeningEffectTriggers", "Engine.checkEventDelayedTriggers",
		// The generated-scenario runner (oracle_run.go) drops the
		// enters-the-battlefield triggers its setup placements queued -- XMage's
		// addCard never fires them -- by reading Mode$ and Destination$ of each
		// pending trigger, mode-shared, outside the dispatch walk. The read
		// lives in placeSetupCard, which oracleRun.build calls; the scanner
		// does not infer that method edge, so name the reader itself.
		"oracleRun.placeSetupCard"},
	// applyReplacements is the replacement pipeline's root beside
	// replacementMatches, whose `r.Event != "Moved"` early return scopes every
	// r.Params read in it to repl:Moved. handleReplacement is the
	// parked-repl-choice decision handler (it resumes the parked phase
	// machinery and reads the parked repl's Optional$ directly), reached
	// through the decision resume path rather than the pipeline. The optional
	// phase resume callback is passed as a function value, so the scanner cannot
	// infer this edge from handleReplacement; declare its read root explicitly.
	repl: []string{"Engine.applyReplacements", "Engine.handleReplacement", "Engine.resumeParkedPhase",
		// applyNonMoveReplacements is the shared "apply the matched bodies"
		// tail of several dispatch arms; the Damage arm (the free function
		// applyDamageClassReplacements, extracted from the dispatcher for
		// codeshape) reaches it through the damageClassHost interface, whose
		// edge the static scan cannot follow, so it is attributed directly.
		"Engine.applyNonMoveReplacements",
		// The entry-counter body scan (entryBodyCounterGrants, from
		// foldEntryMove) reads the as-enters clone repl's Keyword$ directly --
		// the same direct-scan shape mustAttackRequired has for statics: the
		// ETB clone rider's counters are derived from the repl at the entry
		// fold, outside the replacement pipeline (the copy basis face is
		// applied after the move folds). Its reads are gated on
		// Event$ Moved, so the bucket stays repl:Moved.
		"Engine.entryBodyCounterGrants",
		// ETBChoiceAsks is the static as-enters-choice refusal probe (a
		// scenario loader's, outside the pipeline): the same direct-scan shape
		// entryBodyCounterGrants has. It reads the ETBReplacement bodies'
		// Keyword$ and PayLife cost off the compiled card alone; both keys are
		// already in the repl:Moved set.
		"ETBChoiceAsks",
		// R:Event$ CopySpell (Twinning Staff) is read at copy time through the
		// effects host seam Engine.CopySpellExtra, outside the pipeline.
		"copySpellExtra"},
}

// derivedReads is the per-primitive read set the scan attributes.
type derivedReads struct {
	api  map[string]map[string]bool
	trig map[string]map[string]bool
	stat map[string]map[string]bool
	repl map[string]map[string]bool
	// effectStat is the Effect-delivery static read set, per static mode:
	// keys an api:Effect StaticAbilities$ body's registration path consumes
	// but rules' printed-static walk does not (effectStaticLineReaders).
	effectStat map[string]map[string]bool
}

func (s *scan) derived() *derivedReads {
	d := &derivedReads{
		api:        map[string]map[string]bool{},
		trig:       map[string]map[string]bool{},
		stat:       map[string]map[string]bool{},
		repl:       map[string]map[string]bool{},
		effectStat: map[string]map[string]bool{},
	}
	for _, fi := range s.fns {
		for mode, keys := range fi.effectStaticRds {
			if d.effectStat[mode] == nil {
				d.effectStat[mode] = map[string]bool{}
			}
			for k := range keys {
				d.effectStat[mode][k] = true
			}
		}
	}
	// api: the effects implementation's closure, UNION the generic cast/
	// activation/legality machinery: every rules-side SA read applies to
	// whatever primitive is being cast, activated or targeted. The
	// API-SPECIALISED rules paths (apiSpecificRulesSA) are excluded from the
	// union and attributed to their own APIs only -- the mana path's
	// Amount$/Produced$ reads must not mark Amount$ read for api:Sacrifice.
	rulesAllSA := map[string]bool{}
	specialised := map[string]map[string]bool{} // api -> direct SA reads
	excludedSA := map[string]bool{}
	for fn, apis := range apiSpecificRulesSA {
		excludedSA[fn] = true
		fi := s.fns["rules:"+fn]
		if fi == nil {
			continue // rotGuard already failed on the stale entry
		}
		for k := range fi.reads[bSA] {
			for _, api := range apis {
				if specialised[api] == nil {
					specialised[api] = map[string]bool{}
				}
				specialised[api][k] = true
			}
		}
	}
	// genericSAExcludes: keys these functions read are removed from the
	// generic union and attributed per api minus the excluded ones (the
	// mirror image of the specialised split above).
	genericKeys := map[string]map[string]bool{}     // fn -> read keys
	genericExcluded := map[string]map[string]bool{} // api -> excluded keys
	for fn, apis := range genericSAExcludes {
		fi := s.fns["rules:"+fn]
		if fi == nil {
			continue // rotGuard already failed on the stale entry
		}
		keys := map[string]bool{}
		for k := range fi.reads[bSA] {
			keys[k] = true
		}
		if len(keys) == 0 {
			continue
		}
		genericKeys[fn] = keys
		for _, api := range apis {
			if genericExcluded[api] == nil {
				genericExcluded[api] = map[string]bool{}
			}
			for k := range keys {
				genericExcluded[api][k] = true
			}
		}
	}
	for key, fi := range s.fns {
		if !strings.HasPrefix(key, "rules:") || excludedSA[fi.name] || genericKeys[fi.name] != nil {
			continue
		}
		for k := range fi.reads[bSA] {
			rulesAllSA[k] = true
		}
	}
	// effects-generic: effects.Resolve runs the Condition* gate (conditionMet)
	// on EVERY SA chain regardless of api, so its closure joins the union the
	// same way the rules machinery does.
	effectsGeneric := map[bucket]map[string]bool{}
	if fi := s.fns["effects:Resolve"]; fi != nil {
		// Resolve's closure now reaches the generic filter matcher, and a
		// filter predicate can inspect another permanent's mana abilities
		// (Mana Web's canProduceSameManaTypeWith -> producibleSymbols). Those
		// are foreign-ability reads exactly like the API-closure case below:
		// cut them here too, or compileMana's rider keys join every API's
		// read set and mask each primitive's genuinely unread riders.
		s.closureReads(fi, foreignAbilityReaders, map[string]bool{}, effectsGeneric)
	}
	for api, fn := range s.apiImpl {
		out := map[bucket]map[string]bool{}
		if fi := s.fns["effects:"+fn]; fi != nil {
			s.closureReads(fi, foreignAbilityReaders, map[string]bool{}, out)
		}
		keys := map[string]bool{}
		for k := range out[bSA] {
			keys[k] = true
		}
		for k := range rulesAllSA {
			keys[k] = true
		}
		for k := range effectsGeneric[bSA] {
			keys[k] = true
		}
		for k := range specialised[api] {
			keys[k] = true
		}
		// The genericSAExcludes keys: every generic function's read except the
		// apis the read genuinely never runs for.
		for _, ks := range genericKeys {
			for k := range ks {
				if !genericExcluded[api][k] {
					keys[k] = true
				}
			}
		}
		d.api[api] = keys
	}
	// trig: shared = triggerMatches minus the dispatch callees, plus the
	// drain root; each mode adds its dispatch function's closure.
	shared := map[bucket]map[string]bool{}
	if fi := s.fns["rules:Engine.triggerMatches"]; fi != nil {
		s.closureReads(fi, s.dispatchFns, map[string]bool{}, shared)
	}
	for _, root := range handRoots.trig {
		if fi := s.fns["rules:"+root]; fi != nil {
			s.closureReads(fi, nil, map[string]bool{}, shared)
		}
	}
	d.trig["Always"] = cloneKeySet(shared[bTrig]) // no dispatch branch of its own
	for mode, fn := range s.modeFns {
		keys := map[string]bool{}
		for k := range shared[bTrig] {
			keys[k] = true
		}
		out := map[bucket]map[string]bool{}
		if fi := s.fns["rules:"+fn]; fi != nil {
			s.closureReads(fi, nil, map[string]bool{}, out)
		}
		for k := range out[bTrig] {
			keys[k] = true
		}
		d.trig[mode] = keys
	}
	// stat: per mode, every activeStatics literal call site plus the
	// hand-declared roots. The apiSpecificRulesStat family roots' closures
	// are EXCLUDED from the generic union -- their reads execute only for
	// the family's synthetic mode, built below, and left here they would
	// mask every other static of the mode's genuinely unread keys.
	statFamRoots := map[string]bool{}
	for fn := range apiSpecificRulesStat {
		statFamRoots[fn] = true
	}
	for mode, roots := range s.statRoots {
		keys := map[string]bool{}
		for root := range roots {
			if statFamRoots[root] {
				continue // family root: attributed to the synthetic mode below
			}
			out := map[bucket]map[string]bool{}
			if fi := s.fns["rules:"+root]; fi != nil {
				// (the exclusion set also stops any OTHER root's closure
				// from descending into a family root)
				s.closureReads(fi, statFamRoots, map[string]bool{}, out)
			}
			for k := range out[bStat] {
				keys[k] = true
			}
		}
		d.stat[mode] = keys
	}
	for mode, roots := range handRoots.stat {
		keys := d.stat[mode]
		if keys == nil {
			keys = map[string]bool{}
		}
		for _, root := range roots {
			if statFamRoots[root] {
				continue // family root: attributed to the synthetic mode below
			}
			out := map[bucket]map[string]bool{}
			if fi := s.fns["rules:"+root]; fi != nil {
				s.closureReads(fi, statFamRoots, map[string]bool{}, out)
			}
			for k := range out[bStat] {
				keys[k] = true
			}
		}
		d.stat[mode] = keys
	}
	// synthetic family modes: the base mode's union PLUS each family root's
	// closure -- a family static is still a mode static and every generic
	// consumer of the mode still reads it. (The recognition helper's keys
	// never reach any read set: its map is stringMapParams-whitelisted.)
	// Accumulate across roots BEFORE assigning: several roots can share one
	// family (mayPlayGrant and warpGraveyardAllowed both feed
	// Continuous.MayPlay) and overwriting would make the family's set depend
	// on map iteration order.
	famReads := map[string]map[string]bool{}
	for fn, fam := range apiSpecificRulesStat {
		fi := s.fns["rules:"+fn]
		if fi == nil {
			continue // rotGuard already failed on the stale entry
		}
		out := map[bucket]map[string]bool{}
		s.closureReads(fi, nil, map[string]bool{}, out)
		if famReads[fam] == nil {
			famReads[fam] = map[string]bool{}
		}
		for k := range out[bStat] {
			famReads[fam][k] = true
		}
	}
	for fam, extra := range famReads {
		base := fam
		if i := strings.Index(fam, "."); i >= 0 {
			base = fam[:i]
		}
		keys := map[string]bool{}
		for k := range d.stat[base] {
			keys[k] = true
		}
		for k := range extra {
			keys[k] = true
		}
		if fam == "Continuous.MayPlay" {
			for k := range mayPlayStaticParamReads {
				keys[k] = true
			}
		}
		d.stat[fam] = keys
	}
	// repl: replacementMatches + the pipeline root. Every r.Params read in
	// them is scoped to repl:Moved by replacementMatches' early return.
	keys := map[string]bool{}
	for _, root := range append([]string{"Engine.replacementMatches"}, handRoots.repl...) {
		out := map[bucket]map[string]bool{}
		if fi := s.fns["rules:"+root]; fi != nil {
			s.closureReads(fi, nil, map[string]bool{}, out)
		}
		for k := range out[bRepl] {
			keys[k] = true
		}
	}
	d.repl["Moved"] = keys
	return d
}

// ---------------------------------------------------------------------------
// 3. The rot guard
// ---------------------------------------------------------------------------

// rotGuard collects every way a read could have escaped the census into
// s.guardErrs:
//
//   - any unclassified access collected during the scan;
//   - an effects function reading Params but unreachable from every
//     Register'd implementation (a primitive implemented but never
//     registered, or a helper only dead code reaches);
//   - a rules function reading trigger/static/replacement params outside
//     every attribution root for that bucket;
//   - a map[string]string parameter indexed but never attributed through a
//     `.Params`/alias call-site argument, or an unattributable argument;
//   - a stale apiSpecificRulesSA entry (the function is gone or no longer
//     reads SA params).
//
// A new read therefore cannot join the codebase without either being
// attributed or failing the guard; failGuard turns the findings into test
// failures and the probes inspect the list directly.
func (s *scan) rotGuard(t *testing.T) {
	t.Helper()
	// Every non-literal activeStatics call site must be covered by a
	// handRoots.stat declaration naming its function.
	for fname, sites := range s.ambiguousStat {
		if statPassThrough[fname] != "" {
			continue
		}
		covered := false
		for _, fns := range handRoots.stat {
			for _, f := range fns {
				if f == fname {
					covered = true
				}
			}
		}
		if !covered {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: activeStatics non-literal mode call in %s (%s) has no handRoots.stat attribution",
				fname, strings.Join(sites, ", ")))
		}
	}
	if len(s.unclassified) > 0 {
		sort.Strings(s.unclassified)
		s.guardErrs = append(s.guardErrs, fmt.Sprintf("paramcensus: %d unclassified Params reads (the census cannot rot):\n%s",
			len(s.unclassified), strings.Join(s.unclassified, "\n")))
	}
	for fn := range foreignAbilityReaders {
		if s.fns["effects:"+fn] == nil {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: foreignAbilityReaders entry %q names no effects function -- delete the stale entry", fn))
		}
	}
	// effects reachability.
	visited := map[string]bool{}
	for _, fn := range s.apiImpl {
		if fi := s.fns["effects:"+fn]; fi != nil {
			s.closureReads(fi, nil, visited, map[bucket]map[string]bool{})
		}
	}
	for _, fn := range handEffectsRoots {
		fi := s.fns["effects:"+fn]
		if fi == nil {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: handEffectsRoots entry %q names no effects function -- delete the stale entry", fn))
			continue
		}
		s.closureReads(fi, nil, visited, map[bucket]map[string]bool{})
	}
	for key, fi := range s.fns {
		if !strings.HasPrefix(key, "effects:") {
			continue
		}
		total := 0
		for b := range fi.reads {
			total += len(fi.reads[b])
		}
		if total > 0 && !visited[fi.name] {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: effects function %s reads Params but is unreachable from every Register'd implementation", fi.name))
		}
	}
	// rules bucket reachability.
	for key, fi := range s.fns {
		if !strings.HasPrefix(key, "rules:") {
			continue
		}
		for _, b := range []bucket{bTrig, bStat, bRepl} {
			if len(fi.reads[b]) == 0 {
				continue
			}
			if !s.reachFromRoots(b, fi.name) {
				s.guardErrs = append(s.guardErrs, fmt.Sprintf(
					"paramcensus: rules function %s reads %s params outside every attribution root for that bucket", fi.name, b))
			}
		}
	}
	// Helper-passed maps: every indexed map[string]string parameter must have
	// been attributed through a call site (whitelisted non-card maps never
	// enter mapIdxRds at all).
	for key, fi := range s.fns {
		for param := range fi.mapIdxRds {
			if !s.mapAttributed[key+":"+param] {
				s.guardErrs = append(s.guardErrs, fmt.Sprintf(
					"paramcensus: %s indexes map[string]string parameter %q but no call site passes a Params map -- the helper is unreachable or mis-fed", fi.name, param))
			}
		}
	}
	sort.Strings(s.mapArgFailures)
	s.guardErrs = append(s.guardErrs, s.mapArgFailures...)
	// effectStaticLineReaders must name real effects functions that still
	// read a literal key from the static-line parameter: a renamed or
	// refactored reader must not silently leave the raw-Effect-child check
	// crediting nothing (or the wrong mode).
	if s.complete {
		for key, mode := range effectStaticLineReaders {
			i := strings.LastIndexByte(key, ':')
			if i < 0 {
				s.guardErrs = append(s.guardErrs, fmt.Sprintf(
					"paramcensus: effectStaticLineReaders key %q is not pkg:func:param -- classify it", key))
				continue
			}
			fi, ok := s.fns[key[:i]]
			if !ok {
				s.guardErrs = append(s.guardErrs, fmt.Sprintf(
					"paramcensus: effectStaticLineReaders names %q, which no longer exists -- rename the entry", key))
				continue
			}
			if len(fi.effectStaticRds[mode]) == 0 {
				s.guardErrs = append(s.guardErrs, fmt.Sprintf(
					"paramcensus: effectStaticLineReaders entry %q no longer reads a literal %s static-line key -- delete the stale entry", key, mode))
			}
		}
	}
	// apiSpecificRulesStat must name real rules functions that still read
	// static params -- the stat-bucket twin of the apiSpecificRulesSA stale
	// check: a renamed or refactored function must not leave a silent stale
	// entry behind.
	for fn := range apiSpecificRulesStat {
		fi, ok := s.fns["rules:"+fn]
		if !ok {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: apiSpecificRulesStat names rules function %q, which no longer exists -- rename the entry", fn))
			continue
		}
		if len(fi.reads[bStat]) == 0 {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: apiSpecificRulesStat entry %q no longer reads static params -- delete the stale entry", fn))
		}
	}
	// statFamilyInternal caller discipline: every caller of a family-internal
	// reader must itself be an apiSpecificRulesStat root -- propagateKeyReads
	// lands the reader's map-indexed keys on the caller, so a generic caller
	// would carry the family's reads in its own read set and re-mask the
	// mode's genuinely unread keys (the exact defect this scoping fixed).
	for _, callee := range statFamilyInternal {
		for key, fi := range s.fns {
			if !strings.HasPrefix(key, "rules:") || !fi.calls[callee] {
				continue
			}
			if _, isRoot := apiSpecificRulesStat[fi.name]; !isRoot {
				s.guardErrs = append(s.guardErrs, fmt.Sprintf(
					"paramcensus: rules function %s calls the stat-family reader %s but is not an apiSpecificRulesStat root -- add it to apiSpecificRulesStat or move the call inside the family",
					fi.name, callee))
			}
		}
	}
	if !s.complete {
		return
	}
	// apiSpecificRulesSA must name real rules functions that still read SA
	// params -- a renamed or refactored function must not leave a silent
	// stale entry behind.
	for fn := range apiSpecificRulesSA {
		fi, ok := s.fns["rules:"+fn]
		if !ok {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: apiSpecificRulesSA names rules function %q, which no longer exists -- rename the entry", fn))
			continue
		}
		if len(fi.reads[bSA]) == 0 {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: apiSpecificRulesSA entry %q no longer reads SA params -- delete the stale entry", fn))
		}
	}
	// genericSAExcludes is the stale-entry twin (mirrors the apiSpecificRulesSA
	// check above).
	for fn := range genericSAExcludes {
		fi, ok := s.fns["rules:"+fn]
		if !ok {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: genericSAExcludes names rules function %q, which no longer exists -- rename the entry", fn))
			continue
		}
		if len(fi.reads[bSA]) == 0 {
			s.guardErrs = append(s.guardErrs, fmt.Sprintf(
				"paramcensus: genericSAExcludes entry %q no longer reads SA params -- delete the stale entry", fn))
		}
	}
}

// failGuard fails the test if rotGuard collected any findings.
func (s *scan) failGuard(t *testing.T) {
	t.Helper()
	if len(s.guardErrs) > 0 {
		sort.Strings(s.guardErrs)
		t.Fatalf("paramcensus rot guard: %d findings:\n%s", len(s.guardErrs), strings.Join(s.guardErrs, "\n"))
	}
}

// reachFromRoots reports whether fn is reachable from the roots declared for
// bucket b (no exclusions: reachability, not read attribution).
func (s *scan) reachFromRoots(b bucket, fn string) bool {
	var roots []string
	switch b {
	case bTrig:
		roots = append([]string{"Engine.triggerMatches"}, handRoots.trig...)
		for _, f := range s.modeFns {
			roots = append(roots, f)
		}
	case bStat:
		for mode := range s.statRoots {
			for root := range s.statRoots[mode] {
				roots = append(roots, root)
			}
		}
		for _, list := range handRoots.stat {
			roots = append(roots, list...)
		}
		// the apiSpecificRulesStat family roots are stat readers in their
		// own right (warpGraveyardAllowed has no activeStatics call at all);
		// they stay reachable-check roots even though their reads are
		// attributed to the synthetic family modes.
		for fn := range apiSpecificRulesStat {
			roots = append(roots, fn)
		}
	case bRepl:
		roots = append([]string{"Engine.replacementMatches"}, handRoots.repl...)
	default:
		return true
	}
	visited := map[string]bool{}
	var dfs func(fi *fnInfo)
	dfs = func(fi *fnInfo) {
		if visited[fi.name] {
			return
		}
		visited[fi.name] = true
		for c := range fi.calls {
			if target := s.fns[fi.pkg+":"+c]; target != nil {
				dfs(target)
			}
		}
	}
	for _, root := range roots {
		if fi := s.fns["rules:"+root]; fi != nil {
			dfs(fi)
		}
	}
	return visited[fn]
}

// ---------------------------------------------------------------------------
// 4. Structural keys, the ignore list, and the card-side census
// ---------------------------------------------------------------------------

// structuralKeys are the keys the cards IR itself consumes (engine/cards/parse.go,
// engine/cards/link.go, engine/cards/keywords.go) rather than any effects/rules
// implementation: the line heads, the chain pointers, and the keyword-
// expansion tags. They are never `.Params[...]` read in Go because the parser
// turned them into structure (Trigger.Mode, Repl.With, sa.Sub...) before any
// primitive ran.
//
// Keyword and KeywordLine are generated by engine/cards/keywords.go's
// expandKeywords, not read from any Forge script (measured at the corpus
// pin: ZERO raw cardsfolder lines carry `| Keyword$ ` or `KeywordLine$` --
// re-measure that claim before trusting this classification for a new
// corpus): every expanded ability/trigger/replacement is tagged
// Params["Keyword"] (head) and Params["KeywordLine"] (the full line) so
// nothing downstream needs to re-derive the difference. Both tags are
// consumed structurally: the KeywordLine tag IS the idempotence check in
// engine/cards/keywords.go's `has` closure (the T:/R:/A: lookups at the top of
// expandKeywords), and engine/rules/cast.go's entryETBChoice reads the Keyword tag
// ("ETBReplacement") to find an ETB replacement's target options. They
// are therefore never a per-primitive script parameter and are never
// measured.
var structuralKeys = func() map[string]map[string]bool {
	m := map[string]map[string]bool{
		// LockInText is consumed by Face.WithTextChanges
		// (engine/cards/textchange.go), which leaves such an ability, SVar
		// body or static verbatim: Forge's
		// AbilityUtils.applyAbilityTextChangeEffects returns the text
		// unchanged for an ability with hasParam("LockInText")
		// (forge-game/src/main/java/forge/game/ability/AbilityUtils.java:3081).
		"sa":   {"SubAbility": true, "LockInText": true},
		"trig": {"Mode": true, "Execute": true},
		"stat": {"Mode": true},
		"repl": {"Event": true, "ReplaceWith": true},
	}
	for _, keys := range m {
		keys["Keyword"] = true
		keys["KeywordLine"] = true
	}
	return m
}()

// ignoredParamKeys are keys the census deliberately does NOT report, each
// with the Forge behaviour that makes it presentation/AI-only. Verified
// against a Forge checkout (grep the key to see every consumer).
var ignoredParamKeys = map[string]string{
	// Forge citations below are relative to a Forge checkout. These keys
	// affect Forge AI or rendered text only, never its game rules.
	"AILogic":            "AI heuristic; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java",
	"AITgts":             "AI target hint; forge-game/src/main/java/forge/game/card/CardState.java",
	"AILifeThreshold":    "AI life threshold; forge-ai/src/main/java/forge/ai/AiController.java",
	"AINoRecursiveCheck": "AI recursion guard; forge-ai/src/main/java/forge/ai/ability/DelayedTriggerAi.java",
	"AIPhyrexianPayment": "AI payment preference; forge-ai/src/main/java/forge/ai/ComputerUtilMana.java",
	// Not presentation: Forge reassigns the ability to whoever the key names, and
	// CR 603.3a and CR 603.7d decide its controller here instead.
	"TriggerController": "controller override against the rules; forge-game/src/main/java/forge/game/trigger/TriggerHandler.java:494",
	// SpellDescription is deliberately NOT ignored: legalActions renders it.
	"StackDescription":      "stack caption; forge-game/src/main/java/forge/game/card/CardFactory.java",
	"TriggerDescription":    "trigger caption; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java",
	"ChangeTypeDesc":        "search UI text; forge-game/src/main/java/forge/game/ability/effects/ChangeZoneEffect.java",
	"ChangeValidDesc":       "Dig search UI text; forge-game/src/main/java/forge/game/ability/effects/DigEffect.java:85",
	"DefinedDesc":           "Play/Animate UI description; forge-game/src/main/java/forge/game/ability/effects/PlayEffect.java:68-69, AnimateEffect.java:236",
	"IfDesc":                "Play conditional UI description; forge-game/src/main/java/forge/game/ability/effects/PlayEffect.java:76-77",
	"NoPutDesc":             "DigUntil UI text; forge-game/src/main/java/forge/game/ability/effects/DigUntilEffect.java:69",
	"PrimaryPrompt":         "Dig primary pick prompt; forge-game/src/main/java/forge/game/ability/effects/DigEffect.java:321-322",
	"ValidDescription":      "valid-card UI text; forge-game/src/main/java/forge/game/card/Card.java",
	"ValidCardsDesc":        "valid-card UI text; forge-game/src/main/java/forge/game/card/Card.java",
	"CostDesc":              "alternate-cost UI text; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java",
	"ConditionDescription":  "condition display text; forge-game/src/main/java/forge/game/ability/SpellAbilityEffect.java",
	"PrecostDesc":           "cost-prompt prefix; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java",
	"TgtPrompt":             "target-prompt UI text; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java",
	"ChoiceTitle":           "choice-dialog title; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java",
	"GiftDescription":       "gift noun for the keyword/stack text; forge-game/src/main/java/forge/game/card/CardFactoryUtil.java:1142, forge-game/src/main/java/forge/game/ability/SpellAbilityEffect.java:117",
	"AdditionalDescription": "extra UI rules-text fragment; forge-game/src/main/java/forge/game/ability/effects/CharmEffect.java",
	// AdditionalDesc is the same class of UI fragment one ability at a time:
	// Forge reads it for the ability's rendered description only (the
	// reminder text after a cost, e.g. Dargo's "This spell costs {2} less to
	// cast for each permanent sacrificed this way"), never for its rules.
	"AdditionalDesc": "ability UI description; forge-game/src/main/java/forge/game/spellability/SpellAbility.java (SaParam.AdditionalDesc)",
	"VoteMessage":    "vote-dialog message; forge-game/src/main/java/forge/game/ability/effects/VoteEffect.java",
	"IsCurse":        "AI curse marker; forge-game/src/main/java/forge/game/spellability/SpellAbility.java",
	"Description":    "UI/dialog description; forge-game/src/main/java/forge/game/card/CardFactory.java",
	"SelectPrompt":   "search prompt message; forge-game/src/main/java/forge/game/ability/effects/ChangeZoneEffect.java",
	"Image":          "effect-token image key; forge-game/src/main/java/forge/game/card/CardFactory.java",
	// Ultimate$ marks a planeswalker's ultimate for the AI's ability ranking
	// and the achievement tracker; it gates nothing rules-side (the CR 606.3
	// loyalty gating is the loyalty COST and the permanent's once-per-turn
	// limit, both already enforced).
	"Ultimate": "AI ranking + achievement marker; forge-ai/src/main/java/forge/ai/ComputerUtilAbility.java, forge-ai/src/main/java/forge/ai/ComputerUtilCard.java, forge-game/src/main/java/forge/game/player/AchievementTracker.java",
	// UnlessAI is Forge's AI-side copy hint on a CopySpellAbility (Chain of
	// Vapor's UnlessAI$ ChainOfVapor): CopySpellAbilityAi.java reads it (the
	// aiLogic local) to rank WHEN the AI would pay the copy's unless cost. It
	// gates no rules-side behaviour — the pay-or-decline ask the shared
	// unless gate poses is the rules — so the census ignores it.
	"UnlessAI": "AI copy-eligibility hint; forge-ai/src/main/java/forge/ai/ability/CopySpellAbilityAi.java",
	// Stack-description, dialog-title and AI-hint keys. Every Forge
	// reader is text or AI only; TestIgnoredDescAndAIHintKeysAreUnreadInGorge
	// fails if a gorge primitive ever reads one.
	"ChoiceDesc":        "ChooseCard stack-description noun; forge-game/src/main/java/forge/game/ability/effects/ChooseCardEffect.java:41",
	"FromDesc":          "ChooseCard stack-description \" from ...\" suffix; forge-game/src/main/java/forge/game/ability/effects/ChooseCardEffect.java:46-47",
	"ChoiceTitleAppend": "ChooseCard choice-dialog title suffix; forge-game/src/main/java/forge/game/ability/effects/ChooseCardEffect.java:231-240",
	"ChangeNumDesc":     "ChangeZone hidden-origin stack-description count; forge-game/src/main/java/forge/game/ability/effects/ChangeZoneEffect.java:289-293",
	"AIMinTgts":         "AI minimum-target hint; forge-ai/src/main/java/forge/ai/ability/ChangeZoneAi.java:1236-1237",
	"AITgtOwnCards":     "AI own-cards target hint; forge-ai/src/main/java/forge/ai/ability/ChangeZoneAi.java:1111",
	"AIXMax":            "AI X-cap hint; forge-ai/src/main/java/forge/ai/ComputerUtilCost.java:686-688, forge-ai/src/main/java/forge/ai/ComputerUtilMana.java:1626",
}

// ignoredStatParams scopes a presentation key to individual stat modes.
// ignoredAbilityParams scopes an inert key to one api primitive. PumpZone is
// inert on api:Effect (Forge EffectEffect does not read it), but is read by
// api:Pump and api:PumpAll, so it cannot be key-global.
// ignoredParamKeys is consulted with the BARE key in every bucket, so a key
// some primitives genuinely read can never go in it. Secondary$ is that
// key: on a static it is Forge's card-text dedup marker --
// CardTraitBase.isSecondary()
// (forge-game/src/main/java/forge/game/CardTraitBase.java:179) reads the
// key, but every forge-game caller is Card.java's getText-family renderer
// (forge-game/src/main/java/forge/game/card/Card.java lines
// 2926/2958/2977/2993/3087/3096/3155/3291/3297/3303) and no
// staticability/cost/spellability execution path gates on it. Gorge however
// DOES read Secondary$ rules-side on every trigger
// (engine/rules/trigger_match.go secondaryYields -- the merged "one card text is
// not two triggers" behaviour, pinned by engine/rules/param_combat_triggers_test.go
// and engine/rules/magecraft_trigger_test.go). So the bare key stays out of
// ignoredParamKeys -- the trigger read must stay measurable
// (TestParamCensusDetectsADeletedConsumer's class) -- and the presentation
// modes are ignored scoped, here.
//
// RaiseCost/ReduceCost are listed too: costStaticApplies used to SKIP a
// Secondary$ cost static (the costgate fix removed that -- Forge applies it
// like any other), so on a cost modifier the key is now exactly the text
// marker it is in Forge. The Continuous.MayPlay family is listed for the
// same reason: CardTraitBase.isSecondary()
// (forge-game/src/main/java/forge/game/CardTraitBase.java:179) is read only
// by Card.java's getText-family renderers
// (forge-game/src/main/java/forge/game/card/Card.java:2946,2978,2997,3013)
// and LandAbility.java; no static-ability execution path reads it, and
// XMage's RadhaHeartOfKeld grants its top-of-library land play
// unconditionally. So both of gorge's may-play routes carry it and never
// read it (engine/effects/staticline.go mayPlayParamsScan).
// The modes below are the REGISTERED stat modes the corpus carries
// Secondary$ on (measured over the full corpus at the current pin); an
// unregistered mode's params are the primitive ratchet's business.
var statPresentationSecondary = []string{
	"Continuous", "Continuous.MayPlay", "CantBlockBy", "MustAttack", "CantBlock", "MinMaxBlocker",
	"CantBeActivated", "CantSacrifice", "CantBeCast", "CantAttack",
	"CastWithFlash", "CantGainLife", "CantTarget", "Panharmonicon",
	"RaiseCost", "ReduceCost", "DisableTriggers",
	"CantBeSuspected", "CantPutCounter", "CombatDamageToughness", "CantBeBeamedUp",
}

// abilityPresentationSecondary lists the REGISTERED api primitives the corpus
// carries `Secondary$ True` on (measured over the full corpus at the current
// pin; every AB$/SP$/DB$ line with the key, uniq'd by api). Meld is
// deliberately absent: api:Meld's `Secondary` is the partner card's NAME
// (forge-game MeldEffect.java:26, mirrored by engine/effects/meld_api.go
// MeldOf) -- a genuine rules read that must stay measurable, so it can never
// join a text-dedup list.
var abilityPresentationSecondary = []string{
	"ChangeZone", "CopySpellAbility", "DealDamage", "Draw", "ImmediateTrigger",
	"DelayedTrigger", "Mana", "Pump", "PumpAll", "PutCounter", "Regenerate",
	"Token",
}

// unlessNamesFaceSVar reports a Cost$-family parameter whose WHOLE trimmed
// value is a key of the face's own SVar table. An UnlessCost$ that names an
// SVar is priced at resolution: effects.UnlessCostResolved
// (engine/effects/unless.go) folds the whole value through EvalCountOK and
// charges it as that much generic mana, and an SVar body the evaluator
// cannot read is already a count:<head> gap through cards.Registry
// .Unsupported (Face.referencedNames tokenises every parameter value,
// UnlessCost$ included). So ParseCost("Y").Unknown is a false positive, and
// the census must not label it as an unmodelled cost token. Cost$ is never
// exempt (a literal printed cost is genuinely parsed), and neither is a
// token inside a compound value (Foo<1/X>): only a whole-value
// SVar NAME is folded, never a name nested in a larger expression.
func unlessNamesFaceSVar(f *cards.Face, k, v string) bool {
	if k != "UnlessCost" || f == nil {
		return false
	}
	_, ok := f.SVars[strings.TrimSpace(v)]
	return ok
}

// pawprintModeAPIs are the mode-body APIs the corpus carries Pawprint$ on
// inside a budgeted Charm's Choices$ (measured over the full corpus at the
// current pin). The price is a property of the mode choice (CR 700.2i,
// CR 601.2b), read once by the parent Charm's modePawprint; the mode body's
// own compiler must therefore treat the key as known rather than loud-degrade
// it, and the census must not attribute a gap to the body.
var pawprintModeAPIs = []string{
	"ChangeZone", "ChangeZoneAll", "Dig", "Draw", "Effect", "LoseLife",
	"PutCounter", "Sacrifice", "Token",
}

var ignoredAbilityParams = func() map[string]string {
	const cite = "SA text-dedup marker; forge-game/src/main/java/forge/game/CardTraitBase.java:179, forge-game/src/main/java/forge/game/card/Card.java:3013 (text renderer only)"
	const pawprintCite = "mode price read by the parent Charm: engine/effects/charm_modes.go:41 (modePawprint); forge-game/src/main/java/forge/game/ability/effects/CharmEffect.java:183"
	m := map[string]string{
		"ChangeZone.AlreadyRevealed":        "only suppresses the whole-hand reveal to a non-owner decider; gorge's hidden-hand mover never makes that reveal (engine/effects/zone_hand.go:336, handMoveOwnersWalk); forge-game/src/main/java/forge/game/ability/effects/ChangeZoneEffect.java:1044",
		"ChangeZone.ETB":                    "read only by the generic Count$xPaid replacement branch, which reads the entering card's paid X -- the value gorge already gives it; forge-game/src/main/java/forge/game/ability/AbilityUtils.java:1686",
		"ChangeZone.NumCards":               "inert on api:ChangeZone (ChangeZoneEffect.java reads no NumCards; ChangeNum$ defaults to 1, and only Draw/Discard/Mill/Reveal/RearrangeTopOfLibrary read NumCards); forge-game/src/main/java/forge/game/ability/effects/ChangeZoneEffect.java",
		"ChangeZoneAll.DefinedPlayer":       "only orders a 2+ card move into a library; gorge orders every library move by scan order with no ask; forge-game/src/main/java/forge/game/ability/effects/ChangeZoneAllEffect.java:104",
		"ChooseType.ETB":                    "inert on api:ChooseType (ChooseTypeEffect.java reads no ETB; the generic read at AbilityUtils.java:1686 is the Count$xPaid replacement branch); forge-game/src/main/java/forge/game/ability/effects/ChooseTypeEffect.java",
		"DealDamage.CounterNum":             "inert on api:DealDamage (DamageDealEffect.java reads no CounterNum; read only by the Counters*Effect family); forge-game/src/main/java/forge/game/ability/effects/DamageDealEffect.java",
		"DestroyAll.Hidden":                 "inert on api:DestroyAll (DestroyAllEffect.java reads no Hidden; SpellAbility.isHidden's only callers are ChangeZoneEffect.java:52,454); forge-game/src/main/java/forge/game/spellability/SpellAbility.java:2637",
		"Effect.ExileOnLost":                "exiles the effect when its controller leaves the game; after CR 800.4a the departed player controls nothing (engine/rules/sba.go:998, ceaseDepartedObjects), so the effect matches nothing either way; forge-game/src/main/java/forge/game/ability/effects/EffectEffect.java:257",
		"Effect.PumpZone":                   "inert on api:Effect (EffectEffect.java reads no PumpZone; only PumpEffect.java:439 does)",
		"GenericChoice.ShowChoice":          "UI notify of the chosen value; forge-game/src/main/java/forge/game/ability/effects/ChooseGenericEffect.java:113 (notifyOfValue); gorge's ModeChosen is public (engine/view/describe.go:715)",
		"ImmediateTrigger.AfterReplacement": "defers the immediate trigger until the replacement finishes -- the order gorge already resolves; forge-game/src/main/java/forge/game/trigger/TriggerImmediate.java:37",
		"PeekAndReveal.NoPeek":              "skips the private look before a public reveal; forge-game/src/main/java/forge/game/ability/effects/PeekAndRevealEffect.java:55,78",
		"Play.ShowCardToActivator":          "reveals the card to the activator, who already sees it; forge-game/src/main/java/forge/game/ability/effects/PlayEffect.java:255",
		"Pump.Origin":                       "inert on api:Pump (PumpEffect.java reads no Origin; Origin is read only by ChangeZone/ChangeZoneAll target adjustment, AbilityFactory.java:370-379 from ChangeZoneEffect.java:47 and ChangeZoneAllEffect.java:34)",
		"PutCounter.SpecifyCounter":         "prompt title suffix only; forge-game/src/main/java/forge/game/ability/effects/CountersPutEffect.java:224",
		"ReplaceEffect.VarType":             "picks how VarValue$ is parsed, not a rules read; gorge infers the referent kind from the code (engine/rules/replacement_replace.go:95-130, replaceEventRefCodes); forge-game/src/main/java/forge/game/ability/effects/ReplaceEffect.java:25-41",
		"Sacrifice.ChangeNum":               "inert on api:Sacrifice at 1: SacrificeEffect reads only Amount$ (default 1) and never ChangeNum$; any other value is refused as unsupported api:Sacrifice.ChangeNum (engine/cards/primitive.go); forge-game/src/main/java/forge/game/ability/effects/SacrificeEffect.java",
		"Sacrifice.Mode":                    "Discard-family spelling SacrificeEffect never reads; forge-game/src/main/java/forge/game/ability/effects/SacrificeEffect.java (no Mode read)",
		"Sacrifice.OrString":                "UnlessCost prompt text only (PlaySpellAbility.getOrStringFromCost); SacrificeEffect.java reads no OrString; forge-game/src/main/java/forge/game/player/PlaySpellAbility.java:423",
		"Token.LockTokenScript":             "opts out of source text-change on the token prototype, which gorge never applies; forge-game/src/main/java/forge/game/card/token/TokenInfo.java:249",
	}
	for _, api := range abilityPresentationSecondary {
		m[api+".Secondary"] = cite
	}
	for _, api := range pawprintModeAPIs {
		m[api+".Pawprint"] = pawprintCite
	}
	return m
}()

var ignoredStatParams = func() map[string]string {
	const cite = "static text-dedup marker; forge-game/src/main/java/forge/game/CardTraitBase.java:179 (Card.java getText callers only)"
	// ValidSA$ on the CantAttack/CantBlock halves of a compound
	// `Mode$ CantAttack,CantBlock,CantBeActivated | ValidSA$ Activated.!ManaAbility`
	// line (Realmbreaker's Grasp, Intercessor's Arrest): Forge's
	// StaticAbilityCantAttackBlock never reads ValidSA$ (its params are
	// UnlessDefender/DefenderNotNearestToYouInChosenDirection/ValidBlocker/
	// Cost/Trigger/Min/Max), and the value belongs to the sibling
	// CantBeActivated mode, which the parse-time split shares the Params map
	// with. engine/effects/restrictions.go's CantAttack face whitelist admits
	// the key INERT, and the printed CantBlock path (combat.BlockRestricted)
	// reads no parameter whitelist at all -- neither evaluates it as a gate.
	const cantAttackBlockValidSA = "inert sibling CantBeActivated param, never a CantAttack/CantBlock gate; forge-game/src/main/java/forge/game/staticability/StaticAbilityCantAttackBlock.java (never reads ValidSA)"
	m := make(map[string]string, len(statPresentationSecondary)+2)
	for _, mode := range statPresentationSecondary {
		m[mode+".Secondary"] = cite
	}
	m["CantAttack.ValidSA"] = cantAttackBlockValidSA
	m["CantBlock.ValidSA"] = cantAttackBlockValidSA
	// Compound CantAttack/CantBlock/CantBeActivated lines (Intercessor's
	// Arrest, Realmbreaker's Grasp) put ValidSA$ on the line for the
	// CantBeActivated mode, which reads it.
	const compound = "compound-line key read by CantBeActivated; forge-game/src/main/java/forge/game/staticability/StaticAbilityCantAttackBlock.java reads no ValidSA"
	m["CantAttack.ValidSA"] = compound
	m["CantBlock.ValidSA"] = compound
	m["CantCrew.ValidSA"] = "compound-line key read by CantBeActivated; forge-game/src/main/java/forge/game/staticability/StaticAbilityCantCrew.java reads ValidCard only"
	return m
}()

// ignoredParam is the census's single classification point for a parameter
// key: the key-global table, then api- and stat-scoped overlays. Scoped
// entries cannot suppress reads by sibling primitives or other buckets.
func ignoredParam(prim, key string) bool {
	if ignoredParamKeys[key] != "" {
		return true
	}
	if api, ok := strings.CutPrefix(prim, "api:"); ok && ignoredAbilityParams[api+"."+key] != "" {
		return true
	}
	if mode, ok := strings.CutPrefix(prim, "stat:"); ok {
		return ignoredStatParams[mode+"."+key] != ""
	}
	return false
}

// censusResult is one census run: per-card labels plus aggregate sets.
type censusResult struct {
	labels      map[string][]string // card (first-face name) -> sorted labels
	paramLabels []string            // distinct param: labels across the decks
	costLabels  []string            // distinct cost: labels across the decks
}

// measureParamCensus walks the repo decks' compiled cards and reports, per
// card, every parameter key a REGISTERED primitive's implementation does not
// read and every cost token ParseCost does not model. drop simulates a
// deleted consumer (primitive label, e.g. "api:Sacrifice" -> set of keys to
// treat as unread) so the plumbing is testable without editing production
// code. The zero-drop result is memoised: every ratchet run in one test
// binary shares it.
var (
	censusOnce  sync.Once
	censusBase  censusResult
	censusReads *derivedReads
	// censusGuardErrs carries the rot-guard findings out of the memoised
	// Once (nil when the guard passed). No t.Fatal-family call may run
	// inside censusOnce.Do: a Fatalf never returns, but go1.24+'s
	// `defer o.done.Store(true)` marks the once done on the Goexit anyway,
	// so censusReads would stay nil and every later census test in the
	// binary would nil-deref -- the SIGSEGV in
	// TestParamCensusAttributesSpecialisedRulesPaths that this gate round's
	// rot finding produced (failGuard Fatalfs inside the Once). The corpus
	// Skip is hoisted out the same way (a missing .cards/ CorpusRegistry
	// inside the Once would poison the memo identically), and the Fatalf
	// runs here, after Do returns normally, so every census test fails with
	// the real findings instead of a panic in an unrelated one.
	censusGuardErrs []string
)

func measureParamCensus(t *testing.T, drop map[string]map[string]bool) (censusResult, *derivedReads) {
	t.Helper()
	if drop == nil {
		// Per-test corpus decision FIRST: a missing .cards/ skips THIS test
		// here, before the Once, instead of skipping from inside it.
		testutil.CorpusRegistry(t)
		censusOnce.Do(func() {
			s := scanPackages(t)
			s.rotGuard(t)
			censusGuardErrs = s.guardErrs
			censusReads = s.derived()
			censusBase = walkRepoDeckCensus(t, censusReads, nil)
		})
		if len(censusGuardErrs) > 0 {
			// Sort a copy: the memo is shared by every census test, which may
			// run in parallel.
			errs := append([]string(nil), censusGuardErrs...)
			sort.Strings(errs)
			t.Fatalf("paramcensus rot guard: %d findings:\n%s",
				len(errs), strings.Join(errs, "\n"))
		}
		return censusBase, censusReads
	}
	s := scanPackages(t)
	s.rotGuard(t)
	s.failGuard(t)
	d := s.derived()
	return walkRepoDeckCensus(t, d, drop), d
}

// faceUnknownCostLabels returns every unmodelled cost token from every
// face-owned value production passes to ParseCost: the printed ManaCost and
// the four parameterised casting keywords. SA/static Cost$ and UnlessCost$
// values are walked beside their owning primitive below. Keeping the
// face-owned sources together is deliberate: a new printed or keyword cost
// cannot silently evade the ratchet merely because it is not a Params entry.
func faceUnknownCostLabels(f *cards.Face) []string {
	inputs := []string{f.ManaCost}
	// The and/or two-part Kicker (Forge's colon-separated Kicker:<a>:<b>,
	// Wastescape Battlemage's "Kicker {G} and/or {1}{U}"): its parts are
	// parsed SEPARATELY by rules' cast-time option family (twoPartKickerCosts
	// offers one cast per payable part), so the census walks the same two
	// parses -- a clean two-part form labels nothing, and a colon form whose
	// parts do not parse falls back to the raw string so the unknown stays
	// labelled. A colon-free param is the single-cost Kicker and parses raw.
	if _, _, two := twoPartKickerCosts(f); two {
		// both parts parsed clean inside twoPartKickerCosts; nothing to label
	} else if cost, ok := f.KeywordParam("Kicker"); ok {
		inputs = append(inputs, cost)
	}
	for _, keyword := range [...]string{"Surge", "Flashback", "Miracle"} {
		if cost, ok := f.KeywordParam(keyword); ok {
			inputs = append(inputs, cost)
		}
	}
	seen := map[string]bool{}
	for _, input := range inputs {
		for _, token := range ParseCost(input).Unknown {
			seen["cost:"+token] = true
		}
	}
	out := make([]string, 0, len(seen))
	for label := range seen {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

// statCensusMode is the census's read-set key for one static: the plain
// Mode$, except for the apiSpecificRulesStat families -- a Mode$ Continuous
// static carrying a MayPlay$ value is read by the MayPlay grant path
// (mayPlayGrant/mayPlayStatic/warpGraveyardAllowed), whose keys the census
// attributes to the synthetic "Continuous.MayPlay" mode instead of the
// generic Continuous union. Measured at the corpus pin, ONLY Mode$
// Continuous lines carry MayPlay$ (656 of 656 MayPlay$ lines), so any other
// mode stays on its plain read set -- a latent hole named here: if a future
// corpus adds MayPlay$ to another mode, extend this function and
// apiSpecificRulesStat together.
func statCensusMode(mode string, params map[string]string) string {
	if mode == "Continuous" && strings.TrimSpace(params["MayPlay"]) != "" {
		return "Continuous.MayPlay"
	}
	return mode
}

// cardCensusLabels is the card-side census walk shared by the repo-deck
// ratchet and focused fixtures. Params are labelled only for REGISTERED
// primitives (an unimplemented primitive's unread params are noise -- the
// first ratchet owns the card); cost tokens are labelled regardless, because
// an unmodelled token in a cost string is a real silent substitution even
// when the primitive around it is already unsupported.
//
// The walk also parses EVERY SVar in each face's own SVar table through
// cards.ResolveSVar and censuses the resulting bodies like linked
// sub-abilities. This is the conservative superset of walking only the
// execution-bearing SVar-reference parameters -- `Choices$` (effCharm),
// `RepeatSubAbility$`/`RepeatEach` (effRepeat/effRepeatEach), Branch's
// True/FalseSubAbility$ (resumeResolution) and the delayed trigger's
// `Execute$` (checkDelayedTriggers) -- so the next execution-bearing
// parameter is covered without touching this walk (see the file-head scope
// note). One visit per name; ResolveSVar's depth cap bounds any body's own
// SubAbility$ chain.
func cardCensusLabels(c *cards.Card, d *derivedReads, drop map[string]map[string]bool) []string {
	labels := map[string]bool{}
	addLabel := func(l string) { labels[l] = true }
	labelFor := func(prim, key string) string { return "param:" + prim + "." + key }
	for _, f := range c.Faces {
		for _, label := range faceUnknownCostLabels(f) {
			addLabel(label)
		}
		var walk func(sa *cards.SA)
		walk = func(sa *cards.SA) {
			if sa == nil {
				return
			}
			prim := "api:" + sa.API
			readSet := d.api[sa.API]
			for k, v := range sa.Params {
				if k == "Cost" || k == "UnlessCost" {
					if unlessNamesFaceSVar(f, k, v) {
						continue
					}
					for _, tok := range censusCostUnknown(f, prim, k, v) {
						addLabel("cost:" + tok)
					}
				}
				if readSet == nil {
					continue // unregistered primitive: ratchet 1 owns it
				}
				if structuralKeys["sa"][k] || ignoredParam(prim, k) {
					continue
				}
				if !readSet[k] || drop != nil && drop[prim][k] {
					addLabel(labelFor(prim, k))
				}
			}
			walk(sa.Sub)
		}
		for _, a := range f.Abilities {
			walk(a)
		}
		for _, tr := range f.Triggers {
			prim := "trig:" + tr.Mode
			readSet := d.trig[tr.Mode]
			if readSet != nil {
				for k := range tr.Params {
					if structuralKeys["trig"][k] || ignoredParam(prim, k) {
						continue
					}
					if !readSet[k] || drop != nil && drop[prim][k] {
						addLabel(labelFor(prim, k))
					}
				}
			}
			walk(tr.Effect)
		}
		for _, st := range f.Statics {
			mode := statCensusMode(st.Mode, st.Params)
			prim := "stat:" + mode
			readSet := d.stat[mode]
			for k, v := range st.Params {
				if k == "Cost" || k == "UnlessCost" {
					if unlessNamesFaceSVar(f, k, v) {
						continue
					}
					for _, tok := range censusCostUnknown(f, prim, k, v) {
						addLabel("cost:" + tok)
					}
				}
				if readSet == nil {
					continue // unregistered static mode: ratchet 1 owns it
				}
				if structuralKeys["stat"][k] || ignoredParam(prim, k) {
					continue
				}
				if !readSet[k] || drop != nil && drop[prim][k] {
					addLabel(labelFor(prim, k))
				}
			}
		}
		for _, r := range f.Repls {
			prim := "repl:" + r.Event
			readSet := d.repl[r.Event]
			if readSet != nil {
				for k := range r.Params {
					if structuralKeys["repl"][k] || ignoredParam(prim, k) {
						continue
					}
					if !readSet[k] || drop != nil && drop[prim][k] {
						addLabel(labelFor(prim, k))
					}
				}
			}
			walk(r.With)
		}
		// SVar bodies the Link pass did not attach (see the comment above):
		// one visit per name through the shared reachability rule, so this
		// census and Face.Primitives cannot disagree about which SVar bodies
		// are reachable. A body that is not an ability (Count$ expressions
		// behind ConditionCheckSVar$/SVarCompare$) fails parseSA and yields
		// nil, so EachSVarAbility never calls walk for it.
		f.EachSVarAbility(func(sa *cards.SA) { walk(sa) })
		// Raw Effect children have no SP$/AB$ head, so Link cannot attach
		// them. Use the cards-owned typed traversal, and apply the same
		// trigger/static/replacement read sets as printed lines.
		f.EachRawEffectChild(func(child cards.EffectChild) {
			if child.Trigger != nil {
				tr := child.Trigger
				prim, readSet := "trig:"+tr.Mode, d.trig[tr.Mode]
				if readSet == nil {
					return
				}
				for k := range tr.Params {
					if structuralKeys["trig"][k] || ignoredParam(prim, k) {
						continue
					}
					if !readSet[k] || drop != nil && drop[prim][k] {
						addLabel(labelFor(prim, k))
					}
				}
				return
			}
			if child.Static != nil {
				st := child.Static
				mode := statCensusMode(st.Mode, st.Params)
				prim, readSet := "stat:"+mode, d.stat[mode]
				// A raw StaticAbilities$ body is delivered by the Effect's own
				// registration path, not by rules' printed-static walk, so the
				// keys only that path reads (AddHiddenKeyword$) are credited
				// from the effects implementation's literals too.
				effectReads := d.effectStat[mode]
				for k, v := range st.Params {
					if k == "Cost" || k == "UnlessCost" {
						if unlessNamesFaceSVar(f, k, v) {
							continue
						}
						for _, tok := range censusCostUnknown(f, prim, k, v) {
							addLabel("cost:" + tok)
						}
					}
					if readSet == nil && effectReads == nil {
						continue
					}
					if structuralKeys["stat"][k] || ignoredParam(prim, k) {
						continue
					}
					if !(readSet[k] || effectReads[k]) || drop != nil && drop[prim][k] {
						addLabel(labelFor(prim, k))
					}
				}
				return
			}
			r := child.Repl
			prim, readSet := "repl:"+r.Event, d.repl[r.Event]
			if readSet == nil {
				return
			}
			for k := range r.Params {
				if structuralKeys["repl"][k] || ignoredParam(prim, k) {
					continue
				}
				if !readSet[k] || drop != nil && drop[prim][k] {
					addLabel(labelFor(prim, k))
				}
			}
		})
	}
	out := make([]string, 0, len(labels))
	for label := range labels {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

// walkRepoDeckCensus applies the card-side walk to each distinct repo-deck
// card and records its per-card plus aggregate labels.
func walkRepoDeckCensus(t *testing.T, d *derivedReads, drop map[string]map[string]bool) censusResult {
	t.Helper()
	reg := testutil.CorpusRegistry(t)
	res := censusResult{labels: map[string][]string{}}
	paramSeen := map[string]bool{}
	costSeen := map[string]bool{}
	cardSeen := map[string]bool{}
	for _, name := range testutil.RepoDeckNames() {
		for _, c := range testutil.RepoDeck(t, reg, name) {
			cardName := c.Faces[0].Name
			if cardSeen[cardName] {
				continue
			}
			cardSeen[cardName] = true
			labels := cardCensusLabels(c, d, drop)
			if len(labels) == 0 {
				continue
			}
			res.labels[cardName] = labels
			for _, label := range labels {
				if strings.HasPrefix(label, "param:") {
					paramSeen[label] = true
				} else {
					costSeen[label] = true
				}
			}
		}
	}
	for label := range paramSeen {
		res.paramLabels = append(res.paramLabels, label)
	}
	for label := range costSeen {
		res.costLabels = append(res.costLabels, label)
	}
	sort.Strings(res.paramLabels)
	sort.Strings(res.costLabels)
	return res
}

// ---------------------------------------------------------------------------
// 5. The ratchet and its probes
// ---------------------------------------------------------------------------

// knownUnsupportedParams is the PARAMETER ratchet, checked in both directions by
// TestEveryRepoDeckParamsAreRead exactly like knownUnsupported. It lives one
// file per card, testdata/paramcensus/<slug>.json, {"card": "<Card>",
// "labels": [...]}: a
// shared table would make every change that retires a label conflict with every
// other. Why a label left goes in the commit message, never a file. Label
// grammar:
//
//	param:<Primitive>.<Key>  a key the card's script carries on a registered
//	                         primitive whose implementation never reads it
//	                         (e.g. param:api:ChangeZone.GainControl);
//	cost:<Token>             a cost token ParseCost silently substitutes
//	                         generic mana for (e.g. cost:PayEnergy).
//
// Presentation/AI keys are never measured (ignoredParamKeys above, each with
// its Forge citation; stat-mode-scoped ones through ignoredStatParams). A
// newly unread key is a regression; a stale file means the key is now read
// and must be deleted -- so the set only ever shrinks, and only when a real
// read or a real ParseCost model is added. It needs no corpus, so
// TestParamCensusFilesWellFormed holds the files to their shape anywhere.
func knownUnsupportedParams(t *testing.T) map[string][]string {
	t.Helper()
	return loadPerCardLabels(t, filepath.Join("testdata", "paramcensus"))
}

// loadPerCardLabels reads a per-card ratchet directory: one
// {"card": "<Card>", "labels": [...]} file per card, named cardFileSlug(card)
// + ".json", with a non-empty sorted label list.
func loadPerCardLabels(t *testing.T, dir string) map[string][]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string][]string, len(paths))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var f struct {
			Card   string   `json:"card"`
			Labels []string `json:"labels"`
		}
		if err := dec.Decode(&f); err != nil {
			t.Fatalf("%s: want {\"card\": \"<Card>\", \"labels\": [...]}: %v", p, err)
		}
		if want := cardFileSlug(f.Card) + ".json"; f.Card == "" || filepath.Base(p) != want {
			t.Errorf("%s: card %q belongs in %s", p, f.Card, want)
			continue
		}
		if len(f.Labels) == 0 || !sort.StringsAreSorted(f.Labels) {
			t.Errorf("%s: labels must be a non-empty sorted list, got %v", p, f.Labels)
		}
		out[f.Card] = f.Labels
	}
	return out
}

// cardFileSlug is a card's per-card ratchet file name (without extension):
// lower case, apostrophes dropped, every other run of non-alphanumerics one
// hyphen.
func cardFileSlug(card string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(card) {
		switch {
		case r == '\'' || r == '’':
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			hyphen = false
			b.WriteRune(r)
		default:
			hyphen = true
		}
	}
	return b.String()
}

// TestParamCensusFilesWellFormed holds testdata/paramcensus to its schema
// without a corpus.
func TestParamCensusFilesWellFormed(t *testing.T) {
	t.Parallel()
	knownUnsupportedParams(t)
}

// TestEveryRepoDeckParamsAreRead is the parameter ratchet: every card across
// the repo decks carries only the unread parameters and unmodelled cost
// tokens knownUnsupportedParams lists, and every entry in the table is still
// measured. Same failure style as the primitive ratchet.
func TestEveryRepoDeckParamsAreRead(t *testing.T) {
	t.Parallel()
	res, _ := measureParamCensus(t, nil)
	knownUnsupportedParams := knownUnsupportedParams(t)
	t.Logf("param census: %d of %d distinct repo-deck cards carry at least one unread param or unmodelled cost token; %d distinct param labels, %d distinct cost labels",
		len(res.labels), distinctRepoDeckCards(t), len(res.paramLabels), len(res.costLabels))
	for card, got := range res.labels {
		want, ok := knownUnsupportedParams[card]
		if !ok {
			t.Errorf("%s carries unread params %v, which is not in knownUnsupportedParams -- new gap, add it to the table", card, got)
			continue
		}
		if !sameSet(want, got) {
			t.Errorf("%s: knownUnsupportedParams says %v, measured %v -- update the table to match", card, want, got)
		}
	}
	for card, want := range knownUnsupportedParams {
		if _, still := res.labels[card]; !still {
			t.Errorf("%s now reads everything knownUnsupportedParams listed (%v) -- delete the stale entry", card, want)
		}
	}
}

// TestParamCensusScanIsComplete is the rot guard on its own: the scan must
// classify every Params read in effects and rules, and every read must sit
// inside an attribution root. Called from measureParamCensus too; this
// standalone form keeps the failure visible without a corpus present.
func TestParamCensusScanIsComplete(t *testing.T) {
	t.Parallel()
	s := scanPackages(t)
	s.rotGuard(t)
	s.failGuard(t)
}

// TestParamCensusDetectsADeletedConsumer is the done-means probe: pretend the
// SacValid$ read in effects' Sacrifice implementation was deleted (the scan
// drops that key from that primitive's read set) and assert the census then
// reports param:api:Sacrifice.SacValid for exactly the repo-deck cards whose
// Sacrifice abilities carry SacValid$ -- while the real baseline reports none.
func TestParamCensusDetectsADeletedConsumer(t *testing.T) {
	t.Parallel()
	base, d := measureParamCensus(t, nil)
	if !d.api["Sacrifice"]["SacValid"] {
		t.Fatalf("scan no longer derives the SacValid$ read for api:Sacrifice -- the consumer was deleted for real; fix the census or re-seed")
	}
	for _, labels := range base.labels {
		for _, l := range labels {
			if l == "param:api:Sacrifice.SacValid" {
				t.Fatalf("baseline already reports param:api:Sacrifice.SacValid -- SacValid$ is unread on main; this probe is stale")
			}
		}
	}
	// The cards the probe must move: every deck card carrying SacValid$ on an
	// api:Sacrifice ability, computed by the same walk the census uses.
	carriers := map[string]bool{}
	reg := testutil.CorpusRegistry(t)
	for _, name := range testutil.RepoDeckNames() {
		for _, c := range testutil.RepoDeck(t, reg, name) {
			cn := c.Faces[0].Name
			for _, f := range c.Faces {
				var w func(sa *cards.SA)
				w = func(sa *cards.SA) {
					if sa == nil {
						return
					}
					if sa.API == "Sacrifice" {
						if _, ok := sa.Params["SacValid"]; ok {
							carriers[cn] = true
						}
					}
					w(sa.Sub)
				}
				for _, a := range f.Abilities {
					w(a)
				}
				for _, tr := range f.Triggers {
					w(tr.Effect)
				}
				for _, r := range f.Repls {
					w(r.With)
				}
				// The census walk also reads SVar bodies (cardCensusLabels's
				// EachSVarAbility pass), so the carrier set must too: a
				// SacValid$ behind a linked SVar (Dromoka's Command's
				// `DBSacrifice: DB$ Sacrifice | SacValid$`) labels the card
				// even though no printed ability carries it.
				f.EachSVarAbility(w)
			}
		}
	}
	if len(carriers) == 0 {
		t.Fatalf("no repo-deck card carries SacValid$ on an api:Sacrifice ability -- probe measures nothing")
	}
	res, _ := measureParamCensus(t, map[string]map[string]bool{"api:Sacrifice": {"SacValid": true}})
	for card := range carriers {
		labels := res.labels[card]
		hit := false
		for _, l := range labels {
			if l == "param:api:Sacrifice.SacValid" {
				hit = true
				break
			}
		}
		if !hit {
			t.Errorf("%s: dropped SacValid$ read but census did not report it (labels %v)", card, labels)
			continue
		}
		t.Logf("deleted-consumer probe: %s reports param:api:Sacrifice.SacValid", card)
	}
	if t.Failed() {
		return
	}
	affected := 0
	for card, labels := range res.labels {
		hit := false
		for _, l := range labels {
			if l == "param:api:Sacrifice.SacValid" {
				hit = true
				break
			}
		}
		if hit {
			affected++
			if !carriers[card] {
				t.Errorf("%s reported param:api:Sacrifice.SacValid but carries no SacValid$ on a Sacrifice ability", card)
			}
		}
	}
	if affected != len(carriers) {
		t.Errorf("probe reported %d affected cards, %d carriers measured", affected, len(carriers))
	}
}

// TestParamCensusScopesSecondaryByPrimitive pins the Secondary$ scoping:
// on a stat the key is Forge's text-dedup marker, ignored mode-scoped via
// ignoredStatParams (so a synthetic Secondary$ Continuous static labels
// nothing even when the scan is told its read was deleted), and on a
// registered api primitive ignored api-scoped via ignoredAbilityParams
// (abilityPresentationSecondary). Meanwhile the trigger read
// (engine/rules/trigger_match.go secondaryYields) stays measurable --
// dropping that read makes a synthetic Secondary$ trigger label -- and so
// does api:Meld's Secondary read (the partner card's NAME, MeldEffect.java:26)
// and the Continuous.MayPlay family's fail-closed Secondary recognition
// (layers.go mayPlayGrant). A bare ignoredParamKeys["Secondary"] entry would
// have suppressed every one of these; this probe fails if any side regresses.
func TestParamCensusScopesSecondaryByPrimitive(t *testing.T) {
	t.Parallel()
	_, d := measureParamCensus(t, nil)
	if d.stat["Continuous"]["Secondary"] {
		t.Fatalf("stat:Continuous now derives a Secondary$ read -- the ignoredStatParams classification is stale, delete the mode")
	}
	if !d.trig["Phase"]["Secondary"] {
		t.Fatalf("trig:Phase no longer derives a Secondary$ read -- secondaryYields was deleted for real; fix the census or re-classify")
	}
	staticCard, diags := cards.ParseBytes("census-probe-static.txt", []byte(
		"Name: Census Probe Static\nTypes: Creature\nS:Mode$ Continuous | Affected$ Card.Self | AddPower$ 1 | Secondary$ True\n"))
	if len(diags) != 0 {
		t.Fatalf("static probe card failed to parse: %v", diags)
	}
	trigCard, diags := cards.ParseBytes("census-probe-trig.txt", []byte(
		"Name: Census Probe Trigger\nTypes: Creature\nT:Mode$ Phase | Phase$ End of Turn | TriggerDescription$ probe | Secondary$ True\n"))
	if len(diags) != 0 {
		t.Fatalf("trigger probe card failed to parse: %v", diags)
	}
	dropped := map[string]map[string]bool{
		"stat:Continuous": {"Secondary": true},
		"trig:Phase":      {"Secondary": true},
	}
	for _, l := range cardCensusLabels(staticCard, d, dropped) {
		if l == "param:stat:Continuous.Secondary" {
			t.Errorf("static Secondary$ labelled despite the mode-scoped ignore -- the classification is not consulted")
		}
	}
	hit := false
	for _, l := range cardCensusLabels(trigCard, d, dropped) {
		if l == "param:trig:Phase.Secondary" {
			hit = true
		}
	}
	if !hit {
		t.Errorf("dropped trigger Secondary read did not label param:trig:Phase.Secondary -- trigger Secondary$ measurability is broken")
	}
	// (a) api-side scoping: a Secondary$ True on a registered ability
	// primitive is Forge's SA text-dedup marker, suppressed by the
	// abilityPresentationSecondary entry even when the read is dropped.
	if d.api["Draw"] == nil {
		t.Fatalf("api:Draw is no longer a registered primitive -- the api-side Secondary scoping probe cannot fail")
	}
	drawCard, diags := cards.ParseBytes("census-probe-draw.txt", []byte(
		"Name: Census Probe Draw\nTypes: Creature\nA:AB$ Draw | Cost$ T | Defined$ Self | Secondary$ True\n"))
	if len(diags) != 0 {
		t.Fatalf("draw probe card failed to parse: %v", diags)
	}
	for _, l := range cardCensusLabels(drawCard, d, map[string]map[string]bool{
		"api:Draw": {"Secondary": true},
	}) {
		if l == "param:api:Draw.Secondary" {
			t.Errorf("api:Draw Secondary$ labelled despite the api-scoped ignore -- the classification is not consulted")
		}
	}
	// (b) Meld's Secondary read is the partner card's NAME (MeldEffect.java:26
	// / engine/effects/meld_api.go MeldOf), a genuine rules read: it must
	// stay measurable, and Meld must never join abilityPresentationSecondary.
	if !d.api["Meld"]["Secondary"] {
		t.Fatalf("api:Meld no longer derives a Secondary$ read -- the MeldOf partner-name read is gone for real; re-classify or fix the census")
	}
	if ignoredParam("api:Meld", "Secondary") {
		t.Errorf("api:Meld Secondary is classified ignored -- the Meld partner-name read is no longer measurable")
	}
	// (c) the Continuous.MayPlay family also carries Secondary$ only as
	// Forge's text marker: CardTraitBase.isSecondary() is read by Card.java's
	// getText renderers and LandAbility.java, never by a static-ability
	// execution path, so both may-play routes accept and ignore it
	// (engine/effects/staticline.go mayPlayParamsScan). The scoped ignore must
	// therefore suppress the family's label.
	mayPlayCard, diags := cards.ParseBytes("census-probe-mayplay.txt", []byte(
		"Name: Census Probe MayPlay\nTypes: Creature\nS:Mode$ Continuous | MayPlay$ True | Affected$ Card.Self | AffectedZone$ Exile | Secondary$ True\n"))
	if len(diags) != 0 {
		t.Fatalf("mayplay probe card failed to parse: %v", diags)
	}
	if statCensusMode(mayPlayCard.Faces[0].Statics[0].Mode, mayPlayCard.Faces[0].Statics[0].Params) != "Continuous.MayPlay" {
		t.Fatal("mayplay probe static did not map to Continuous.MayPlay -- the probe measures nothing")
	}
	if !ignoredParam("stat:Continuous.MayPlay", "Secondary") {
		t.Fatalf("stat:Continuous.MayPlay.Secondary is no longer classified as presentation-only -- the census will report a false positive")
	}
	for _, l := range cardCensusLabels(mayPlayCard, d, nil) {
		if l == "param:stat:Continuous.MayPlay.Secondary" {
			t.Errorf("MayPlay Secondary$ carrier still labels param:stat:Continuous.MayPlay.Secondary despite the scoped ignore")
		}
	}
}

// TestParamCensusIgnoresValidCardsDesc pins the ValidCardsDesc$
// classification. ValidCardsDesc$
// is the UI description of a ValidCards$ spec -- Forge reads it only to
// render text (forge-game/src/main/java/forge/game/card/Card.java), the same
// consumer as the already-ignored ValidDescription -- so it is a key-global
// presentation key, not an engine gap. The test drives the real measured
// carrier (Indulgent Aristocrat's api:PutCounterAll) through
// cardCensusLabels: it first asserts the precondition that the card DOES
// carry the key, then that the classification suppresses the label. Removing
// ignoredParamKeys["ValidCardsDesc"] makes it fail with the label reported.
func TestParamCensusIgnoresValidCardsDesc(t *testing.T) {
	t.Parallel()
	_, d := measureParamCensus(t, nil)
	if !ignoredParam("api:PutCounterAll", "ValidCardsDesc") {
		t.Fatalf("ignoredParamKeys no longer classifies ValidCardsDesc as presentation-only -- the census will report a false positive")
	}
	reg := testutil.CorpusRegistry(t)
	c, ok := reg.Lookup("Indulgent Aristocrat")
	if !ok {
		t.Fatalf("corpus is missing Indulgent Aristocrat -- the measured ValidCardsDesc$ carrier")
	}
	carries := false
	for _, f := range c.Faces {
		for _, a := range f.Abilities {
			if a.API == "PutCounterAll" && a.Params["ValidCardsDesc"] != "" {
				carries = true
			}
		}
	}
	if !carries {
		t.Fatalf("Indulgent Aristocrat no longer carries ValidCardsDesc$ on a PutCounterAll ability -- the pin measures nothing")
	}
	if d.api["PutCounterAll"] == nil {
		t.Fatalf("api:PutCounterAll is no longer a registered primitive -- the census skips its params and this pin cannot fail")
	}
	for _, l := range cardCensusLabels(c, d, nil) {
		if l == "param:api:PutCounterAll.ValidCardsDesc" {
			t.Errorf("census reported %s despite the presentation-only classification", l)
		}
	}
}

// TestParamCensusPinsTheImportReviewExamples pins the import-review
// examples: Daze's Return<1/Island> alternative cost (ParseCost
// silently substituting generic mana), Chandra's SubCounter<X/LOYALTY>,
// Relic of Progenitus's bare Exile<1/Card.YouOwn> and Vexing Devil's
// DamageYou<1> -- all unmodelled heads when the pin was written. The cost
// token family work (announced PayLife<X>, bare Exile<N/Spec>, the Draw
// bucket, SubCounter<X/Kind>, DamageYou<N> in ParseCost) now models every
// one, so the pin asserts they are GONE -- cost: labels only ever shrink
// when a real ParseCost model lands. Force of Will's
// ExileFromHand<1/Card.Blue+Other> and Whirler Rogue's tapXType<2/Artifact>
// retired earlier with the alternative-cost work (the
// ExileFromHand/ExileFromGrave/Reveal/Behold/tapXType/Blight/Forage heads).
// (Another example, Reanimate's GainControl$ on api:ChangeZone, is
// not in any repo deck; the same label appears in the baseline on Meathook
// Massacre II and retires the moment the read is implemented.)
func TestParamCensusPinsTheImportReviewExamples(t *testing.T) {
	t.Parallel()
	res, _ := measureParamCensus(t, nil)
	// Every cost example this pin once demanded PRESENT has retired with a
	// real ParseCost model; they joined the gone-side assertions below. The
	// original pin's Daze/Force of Will/Whirler Rogue notes remain the
	// comment above.
	for card, label := range map[string]string{
		"Force of Will": "cost:ExileFromHand",
		"Whirler Rogue": "cost:tapXType",
		// Daze's Return<1/Island> alternative cost retired with the
		// Rakdos-params work: ParseCost models Return<N/Spec> (the source or a
		// matching battlefield permanent returned to its owner's hand), so the
		// silent one-generic substitution is gone.
		"Daze": "cost:Return",
		// The cost token family work (announced PayLife<X>, bare
		// Exile<N/Spec>, the Draw bucket, SubCounter<X/Kind>, DamageYou<N>).
		"Relic of Progenitus":       "cost:Exile",
		"Chandra, Awakened Inferno": "cost:SubCounter",
		"Vexing Devil":              "cost:DamageYou",
	} {
		for _, l := range res.labels[card] {
			if l == label {
				t.Errorf("%s: %s is back in the census -- ParseCost stopped modelling the token", card, label)
			}
		}
	}
}

// TestParseCostReportsUnmodelledCostTokens pins the reporting half: tokens
// ParseCost does not model land in Cost.Unknown; modelled ones never do.
// TestParamCensusCatchesAliasedParamsReads pins the alias finding: a
// consumer that reads the Params map through a local alias (`p := sa.Params;
// p["SacValid"]`) must be DERIVED by the scan -- the old selector-shape-only
// scan silently skipped it, and an unreachable aliased consumer passed
// TestParamCensusScanIsComplete. Both halves are pinned: the read is
// attributed, and the unreachable consumer fails the rot guard by name.
func TestParamCensusCatchesAliasedParamsReads(t *testing.T) {
	t.Parallel()
	s := newScan()
	s.scanSource(t, "probe_alias.go", "effects", `package effects

import "github.com/adams-shaun/gorge/engine/cards"

func censusProbeAlias(sa *cards.SA) string {
	params := sa.Params
	chained := params
	return chained["SacValid"]
}
`)
	if fi := s.fns["effects:censusProbeAlias"]; fi == nil || !fi.reads[bSA]["SacValid"] {
		t.Fatalf("aliased (and chained-alias) Params read not derived -- the scan is still shape-matched: %+v", fi)
	}
	s.rotGuard(t)
	flagged := false
	for _, err := range s.guardErrs {
		if strings.Contains(err, "censusProbeAlias") && strings.Contains(err, "unreachable") {
			flagged = true
		}
	}
	if !flagged {
		t.Fatalf("rot guard did not flag the unreachable aliased consumer; findings: %v", s.guardErrs)
	}
}

// TestParamCensusReadsTableWhitelists pins the table forms of a range
// whitelist: `set.Has(k)` over a file-level NameSet and `switch
// codes.Code(k)` over a file-level StrCodes read exactly the table's keys,
// as the literal case list they replaced did.
func TestParamCensusReadsTableWhitelists(t *testing.T) {
	t.Parallel()
	s := newScan()
	s.scanSource(t, "probe_tables.go", "effects", `package effects

import (
	"github.com/adams-shaun/gorge/engine/cards"
	"github.com/adams-shaun/gorge/engine/state"
)

func censusProbeSet(sa *cards.SA) bool {
	for k := range sa.Params {
		if !probeKeys.Has(k) {
			return false
		}
	}
	return true
}

func censusProbeCodes(sa *cards.SA) bool {
	for k := range sa.Params {
		switch probeCodes.Code(k) {
		case probeA:
		default:
			return false
		}
	}
	return true
}

var probeKeys = state.NewNameSet("SetKeyA", "SetKeyB")

type probeCode uint16

const probeA probeCode = 1

var probeCodes = state.NewStrCodes(
	state.StrEntry[probeCode]{Key: "CodeKeyA", Val: probeA},
)
`)
	for fn, keys := range map[string][]string{"censusProbeSet": {"SetKeyA", "SetKeyB"}, "censusProbeCodes": {"CodeKeyA"}} {
		fi := s.fns["effects:"+fn]
		for _, k := range keys {
			if fi == nil || !fi.reads[bSA][k] {
				t.Fatalf("%s: table whitelist key %s not read: %+v", fn, k, fi)
			}
		}
	}
}

// TestParamCensusCatchesHelperPassedMaps pins the helper-passed-map finding:
// a function whose parameter is a map[string]string gets its index reads
// attributed through the call sites' arguments (so the CALLER carries the
// read with the argument's bucket), and a call passing a non-Params map --
// or no call at all -- fails the rot guard.
func TestParamCensusCatchesHelperPassedMaps(t *testing.T) {
	t.Parallel()
	s := newScan()
	s.scanSource(t, "probe_helper.go", "effects", `package effects

import "github.com/adams-shaun/gorge/engine/cards"

func censusProbeHelper(m map[string]string) string {
	return m["SacValid"]
}

func censusProbeCaller(sa *cards.SA) string {
	return censusProbeHelper(sa.Params)
}
`)
	s.propagateKeyReads()
	if fi := s.fns["effects:censusProbeCaller"]; fi == nil || !fi.reads[bSA]["SacValid"] {
		t.Fatalf("helper-passed Params read not attributed to the caller: %+v", fi)
	}
	s.rotGuard(t)
	// (The caller's own unreachability finding is inherent to synthetic code;
	// what must hold is the helper attribution: no non-Params / unattributed
	// finding for the helper or its call site.)
	for _, err := range s.guardErrs {
		if strings.Contains(err, "not a Params map") || strings.Contains(err, "no call site passes") {
			t.Fatalf("helper attribution failed: %s", err)
		}
	}

	// The same helper fed a non-Params map[string]string (here an alias of
	// the face's SVars table) must fail the guard instead of passing.
	s2 := newScan()
	s2.scanSource(t, "probe_helper2.go", "effects", `package effects

import "github.com/adams-shaun/gorge/engine/cards"

func censusProbeHelper2(m map[string]string) string {
	return m["SacValid"]
}

func censusProbeCaller2(sa *cards.SA) string {
	svars := sa.SVars
	return censusProbeHelper2(svars)
}
`)
	s2.propagateKeyReads()
	s2.rotGuard(t)
	flagged := false
	for _, err := range s2.guardErrs {
		if strings.Contains(err, "censusProbeCaller2") && strings.Contains(err, "not a Params map") {
			flagged = true
		}
	}
	if !flagged {
		t.Fatalf("rot guard did not flag the non-Params map argument; findings: %v", s2.guardErrs)
	}
}

// TestParamCensusAttributesSpecialisedRulesPaths pins the api-specific
// attribution: the mana path's Amount$/Produced$ reads belong to api:Mana
// alone, the unless-pay resume's UnlessCost$ to Counter/CopySpellAbility, the
// Charm mode paths' Choices$/CharmNum$ to api:Charm -- so a generic rules
// path never masks another API's genuinely unread parameter.
//
// api:Sacrifice.Amount is not in the "should stay unread" set:
// effSacrifice (engine/effects/zone.go) reads Amount$ for
// Dralnu, Dread Lord of the Accursed's DB$
// ReplaceDamage-driven "sacrifice that many permanents" redirect, gated on
// Ctx.ReplacementAmount > 0. That is effSacrifice's OWN registered read, not
// generic machinery bleeding across APIs (the class apiSpecificRulesSA
// guards against), so the census correctly attributes it to api:Sacrifice
// wherever the key is read at all -- the five repo-deck carriers below use
// Amount$ for an unrelated, still-unimplemented shape (a literal sacrifice
// count, never a damage-replacement redirect), and their knownUnsupportedParams
// entries were retired to match (the primitive is measured as read, exactly
// like knownUnsupported retires once a primitive registers even though a
// given card's shape is narrower than full coverage).
func TestParamCensusAttributesSpecialisedRulesPaths(t *testing.T) {
	t.Parallel()
	_, d := measureParamCensus(t, nil)
	want := map[string]map[string]bool{
		"Mana":             {"Amount": true, "Produced": true},
		"Counter":          {"UnlessCost": true},
		"CopySpellAbility": {"UnlessCost": true},
		"Charm":            {"CharmNum": true, "Choices": true, "CanRepeatModes": true},
		"Sacrifice":        {"Amount": true},
	}
	for api, keys := range want {
		for key := range keys {
			if !d.api[api][key] {
				t.Errorf("d.api[%q][%q] = false -- the specialised attribution lost a real read", api, key)
			}
		}
	}
	for _, wrong := range []struct{ api, key string }{
		{"Sacrifice", "Produced"},
		{"DealDamage", "CharmNum"}, {"DealDamage", "Produced"}, {"ChangeZone", "Amount"},
	} {
		if d.api[wrong.api][wrong.key] {
			t.Errorf("d.api[%q][%q] = true -- a specialised rules path still over-suppresses this API's gap", wrong.api, wrong.key)
		}
	}
}

// TestParamCensusScopesTheMayPlayStaticFamily pins the stat-bucket family
// split (apiSpecificRulesStat): mayPlayStatic/mayPlayGrant/warpGraveyardAllowed
// read only MayPlay$ Continuous statics, so their keys must NOT sit in the
// generic Continuous union -- Mogis/Purphoros's CheckSVar$/SVarCompare$ and
// Master of Etherium's CharacteristicDefining$ were all masked by that
// misattribution (Angelic Overseer's
// IsPresent$ was too, until the continuous-gate wave genuinely read it on
// the generic bucket -- engine/rules/layers.go's continuousGateHolds). Inside the
// family the genuinely evaluated gates (Condition$ PlayerTurn, IsPresent$,
// MayPlayLimit$) must read, while the fail-closed recognitions
// (mayPlayGateRejected's mayPlayUnreadGates family plus CheckSVar$/
// MayPlayPlayer$, stringMapParams-whitelisted) must stay unread: a
// withheld-whole MayPlay static's recognition key is a RECOGNITION, never a
// consumption, and no census label misreads it as a live gap the offer path
// would honour.
func TestParamCensusMayPlayRiderFixture(t *testing.T) {
	t.Parallel()
	_, d := measureParamCensus(t, nil)
	params := map[string]string{"MayPlay": "True", "Affected": "Card", "AffectedZone": "Graveyard", "MayPlayIgnoreColor": "True", "MayPlayIgnoreType": "True"}
	if params["MayPlay"] == "" || params["MayPlayIgnoreColor"] == "" || params["MayPlayIgnoreType"] == "" {
		t.Fatal("fixture must identify the MayPlay family and distinct rider values")
	}
	c := &cards.Card{Faces: []*cards.Face{{Name: "fixture", Statics: []cards.Static{{Mode: "Continuous", Params: params}}}}}
	if statCensusMode(c.Faces[0].Statics[0].Mode, params) != "Continuous.MayPlay" {
		t.Fatal("fixture static did not map to Continuous.MayPlay")
	}
	for _, label := range cardCensusLabels(c, d, nil) {
		if label == "param:stat:Continuous.MayPlay.MayPlayIgnoreColor" || label == "param:stat:Continuous.MayPlay.MayPlayIgnoreType" {
			t.Errorf("effects/mayPlayParams reads should be attributed; got %s", label)
		}
	}
}

func TestParamCensusScopesTheMayPlayStaticFamily(t *testing.T) {
	t.Parallel()
	res, d := measureParamCensus(t, nil)
	// The MayPlay family's read set: the generic Continuous union PLUS the
	// genuinely evaluated MayPlay gates. MayPlayAltManaCost$ joined with the
	// alt-cost delivery (mayPlayAltCosts genuinely offers the priced
	// alternative -- Darksteel Monolith's "pay {0}") after having been a
	// fail-closed recognition.
	for _, key := range []string{"Condition", "IsPresent", "MayPlay", "Affected", "AffectedZone", "MayPlayLimit", "MayPlayAltManaCost", "RaiseCost", "MayPlayIgnoreColor", "MayPlayIgnoreType"} {
		if !d.stat["Continuous.MayPlay"][key] {
			t.Errorf("d.stat[Continuous.MayPlay][%q] = false -- the family attribution lost a real MayPlay-gate read", key)
		}
	}
	// ... and the fail-closed recognitions must never read, on the family or
	// the generic union. CheckSVar$/SVarCompare$ are NOT in that list since
	// the statics merge: engine/rules/statics.go's own restriction/cost gates
	// genuinely evaluate them (checkSVarHolds, fail closed), so both buckets
	// legitimately carry those reads -- and since the continuous-gate wave
	// IsPresent$ is in the same position: engine/rules/layers.go's
	// continuousGateHolds genuinely evaluates it on every generic Continuous
	// static (Angelic Overseer's Human check, Static Orb's untapped state).
	// CharacteristicDefining$ left the list with the static-PT wave:
	// engine/rules/layers.go's staticEffects reads it to place a Set static in the
	// CR 613.4a CDA sublayer (Tarmogoyf, Krovikan Mist now derive their
	// announced P/T), so the read is genuine on the generic bucket.
	// ValidAfterStack$ is consumed by mayPlayStatic as a derived spell filter.
	// MayPlayPlayer$ is consumed for Exiler and CardOwner only.
	if !d.stat["Continuous.MayPlay"]["ValidAfterStack"] {
		t.Error(`d.stat["Continuous.MayPlay"]["ValidAfterStack"] = false -- MayPlay characteristic gate lost its read`)
	}
	// MayPlayPlayer$ Exiler and CardOwner are now consumed (Shared Fate:
	// mayPlayStatic's ExiledBy gate, the look half in layers.go; Soul
	// Partition: the owner gate); every other value is still rejected by
	// mayPlayGateRejectedOther, so the key is a genuine read.
	for _, key := range []string{"MayPlayPlayer"} {
		for _, mode := range []string{"Continuous", "Continuous.MayPlay"} {
			if !d.stat[mode][key] {
				t.Errorf("d.stat[%q][%q] = false -- the Exiler consumption lost its read", mode, key)
			}
		}
	}
	// MayPlayAltManaCost$ is read on the FAMILY (mayPlayAltCosts) but must
	// stay out of the generic Continuous union: a plain Continuous static's
	// unread key must not be masked by a MayPlay-only reader.
	if d.stat["Continuous"]["MayPlayAltManaCost"] {
		t.Errorf("d.stat[Continuous][MayPlayAltManaCost] = true -- the alt-cost reader over-suppresses the generic Continuous bucket")
	}
	// ... and the family-scoped reads must be OUT of the generic union.
	// Condition$ joined the generic bucket with the statics merge: the
	// generic restriction/cost gates (restrictionGateHolds,
	// costConditionHolds) genuinely read it on every Continuous static, and
	// since the continuous-gate wave IsPresent$ reads there too
	// (continuousGateHolds) -- MayPlayLimit$ is the one read that must stay
	// family-only. CharacteristicDefining$ joined the generic bucket with
	// the static-PT wave (staticEffects' CDA sublayer placement), so the
	// former generic-bucket evidence (Master of Etherium) retired.
	for _, key := range []string{"Condition", "IsPresent", "CharacteristicDefining"} {
		if !d.stat["Continuous"][key] {
			t.Errorf("d.stat[Continuous][%q] = false -- the generic Continuous reader lost a real gate read", key)
		}
	}
	for _, key := range []string{"MayPlayLimit", "MayPlayIgnoreColor", "MayPlayIgnoreType"} {
		if d.stat["Continuous"][key] {
			t.Errorf("d.stat[Continuous][%q] = true -- the MayPlay family reader still over-suppresses the generic Continuous bucket", key)
		}
	}
	// The census-level effect on the real repo decks, both directions: a
	// plain Continuous static's unread gate is labelled, a MayPlay static's
	// genuinely evaluated gate is not, and the withheld-whole MayPlay
	// static's recognition key is labelled under the family. Angelic
	// Overseer/Static Orb/Auriok Steelshaper's IsPresent$ labels are absent;
	// Master of Etherium's CharacteristicDefining$ retired with the static-PT
	// wave's genuine CDA read; and Mogis/Purphoros's RemoveType$ retired when
	// engine/rules/layers.go's type-static emission read it (the devotion
	// gods' "isn't a creature" gate, pinned end to end in
	// engine/rules/remove_type_static_test.go).
	for _, card := range []string{"Angelic Overseer", "Auriok Steelshaper", "Static Orb", "Master of Etherium", "Mogis, God of Slaughter", "Purphoros, God of the Forge"} {
		for _, l := range res.labels[card] {
			t.Errorf("%s: census labels %s but that gate/read is genuinely evaluated now -- the shrink regressed", card, l)
		}
	}
	for card, banned := range map[string]string{
		"Gravecrawler":       "param:stat:Continuous.MayPlay.IsPresent",          // genuinely evaluated, real card test
		"Evendo Brushrazer":  "param:stat:Continuous.MayPlay.Condition",          // Condition$ PlayerTurn is read
		"Darksteel Monolith": "param:stat:Continuous.MayPlay.MayPlayAltManaCost", // genuinely priced by mayPlayAltCosts
	} {
		for _, l := range res.labels[card] {
			if l == banned {
				t.Errorf("%s: census labels %s but the gate is genuinely evaluated -- the family attribution regressed", card, l)
			}
		}
	}
}

// TestParamCensusCatchesFaceOwnedCosts pins the cost sources that are not
// Params maps: the normal printed cost plus Kicker, Surge, Flashback and
// Miracle. It drives a two-face card through cardCensusLabels, the same
// card-side walk walkRepoDeckCensus uses, so removing faceUnknownCostLabels'
// production call makes this test fail even though no current repo-deck card
// carries one of these unknown face-owned cost tokens.
func TestParamCensusCatchesFaceOwnedCosts(t *testing.T) {
	t.Parallel()
	// Precondition: the ManaCost fixture token is genuinely unmodelled, so its
	// cost:Mana label can only come from the face-owned walk. If a future
	// change models Mana<...>, re-point the fixture (Waterbend<X> held this
	// slot until ParseCost learned the Waterbend head) rather than
	// deleting the label.
	if got := ParseCost("Mana<1>").Unknown; !sameSet(got, []string{"Mana"}) {
		t.Fatalf("fixture token Mana<1> now parses to Unknown %v -- re-point this fixture at a genuinely unmodelled cost token", got)
	}
	c := &cards.Card{Faces: []*cards.Face{
		{
			ManaCost: "Mana<1>",
			Keywords: []string{
				"Kicker:ChooseCard<1/CARDNAME>",
				"Surge:PaySurge<1>",
			},
		},
		{Keywords: []string{
			"Flashback:ExileFromGrave<1/Card>",
			"Miracle:PayMiracle<1>",
		}},
	}}
	want := []string{
		"cost:Mana", "cost:ChooseCard", "cost:PaySurge",
		"cost:PayMiracle",
	}
	d := &derivedReads{api: map[string]map[string]bool{}, trig: map[string]map[string]bool{}, stat: map[string]map[string]bool{}, repl: map[string]map[string]bool{}}
	if got := cardCensusLabels(c, d, nil); !sameSet(got, want) {
		t.Errorf("card-side face-owned costs = %v, want %v", got, want)
	}
}

// TestParamCensusCatchesSVarBodyGaps pins the SVar-body walk: a body named
// by an execution-bearing SVar-reference parameter -- Charm's `Choices$`
// entries (effCharm resolves and runs each) or Repeat's `RepeatSubAbility$`
// (effRepeat resolves and runs it) -- must be censused like a linked
// sub-ability. Before that walk existed the outer primitives' own params
// (Choices$, RepeatSubAbility$) were all read, the bodies were never
// attached by Link, and a repo-deck card could carry an unread parameter or
// an unmodelled cost token inside a selected/repeated body that no ratchet
// saw. The fixture runs the real derived read sets (measureParamCensus),
// and each expected label is reachable ONLY through the SVar body: remove
// the face-SVar walk from cardCensusLabels and both labels disappear.
func TestParamCensusCatchesSVarBodyGaps(t *testing.T) {
	t.Parallel()
	_, d := measureParamCensus(t, nil)
	// Preconditions: the outer primitives' parameters the fixture carries are
	// genuinely read (so the labels can only come from the bodies), and the
	// body keys are genuinely unread (so the fixture measures a real gap).
	// LoseLife's UnlessCost$ WAS the fixture's unread body key until the
	// shared unless gate made every API's UnlessCost$ a read (the
	// unlessProceed dispatch reads the parameter before any primitive
	// dispatch); it then moved to RememberObjects$ until the Effect
	// root's pre-captured ChangeZone target read (prefetchRemembered-
	// ChangeZoneTarget, which runs before any primitive dispatch) made that
	// parameter read for every API too. RememberTargets$ is now read by the
	// shared Resolve recorder for every API, so this fixture uses
	// TokenPower$, which remains genuinely unread by LoseLife. (It was
	// TargetingPlayer$ before all of these, until the shared target-ask read
	// made that parameter read for every API; the SVar-body-gap fixture is
	// only meaningful while its key stays unread. Pawprint$ held this slot
	// read as the parent Charm's, scoped to the mode APIs.)
	// PayEnergy<X> WAS the fixture's unmodelled
	// cost token until ParseCost gained a real Energy field, and Waterbend<X>
	// followed it when ParseCost learned the Waterbend head; the body cost below is now Mana<1>, a corpus-attested
	// ability-cost head (`Cost$ Mana<2 R\NumTimes>`, bloodthirsty_adversary and
	// 8 more) ParseCost still does not model.
	if !d.api["Charm"]["Choices"] || !d.api["Repeat"]["RepeatSubAbility"] {
		t.Fatalf("outer Choices$/RepeatSubAbility$ reads lost -- fixture premise broken")
	}
	if d.api["LoseLife"]["TokenPower"] {
		t.Fatalf("api:LoseLife now reads TokenPower$ -- re-point the fixture at a genuinely unread key")
	}
	// The body's cost token is genuinely unmodelled (CR 701.67a's Waterbend<X>
	// held this slot until ParseCost learned the Waterbend head); re-point it
	// if a future change models Mana<...>.
	if got := ParseCost("Mana<1>").Unknown; !sameSet(got, []string{"Mana"}) {
		t.Fatalf("fixture token Mana<1> now parses to Unknown %v -- re-point this fixture at a genuinely unmodelled cost token", got)
	}
	c := &cards.Card{Faces: []*cards.Face{{
		// A modal spell whose one mode loses life and carries TokenPower$, a
		// key no LoseLife reader touches, and a repeat whose body carries a
		// cost token ParseCost does not model (Mana<1>, reached through
		// RepeatSubAbility$).
		Abilities: []*cards.SA{
			{Kind: "SP", API: "Charm", Params: map[string]string{"Choices": "DBMode,DBMoney", "CharmNum": "1"}},
			{Kind: "SP", API: "Repeat", Params: map[string]string{"RepeatNum": "2", "RepeatSubAbility": "DBMoney"}},
		},
		SVars: map[string]string{
			"DBMode":  "DB$ LoseLife | TokenPower$ True | Defined$ Remembered",
			"DBMoney": "DB$ LoseLife | Cost$ Mana<1>",
		},
	}}}
	want := []string{"param:api:LoseLife.TokenPower", "cost:Mana"}
	if got := cardCensusLabels(c, d, nil); !sameSet(got, want) {
		t.Errorf("SVar-body census = %v, want %v -- an unread key or unmodelled token inside a Choices$/RepeatSubAbility$ body is not being reported", got, want)
	}
	// The drop plumbing reaches the bodies too: pretending the LoseLife
	// TokenPower$ read existed (it does not) must not un-report the body's
	// gap through some other path.
	if got := cardCensusLabels(c, d, map[string]map[string]bool{"api:LoseLife": {"TokenPower": true}}); !sameSet(got, want) {
		t.Errorf("drop-simulated census = %v, want %v", got, want)
	}
}

func TestParseCostReportsUnmodelledCostTokens(t *testing.T) {
	t.Parallel()
	cases := []struct {
		cost string
		want []string
	}{
		// The Chthonian Nightmare shape is now MODELLED (PayEnergy<X> is the
		// announced X bound by the payer's energy total; Return<1/CARDNAME> is
		// the source returned to its owner's hand), so nothing is degraded.
		{"PayEnergy<X> Sac<1/Creature> Return<1/CARDNAME>", nil},
		// A head ParseCost still does not model keeps reporting (the census
		// fixture's own token: Mana<1>, the `Cost$ Mana<2 R\NumTimes>` ability
		// head bloodthirsty_adversary and 8 more carry -- Waterbend<X> was
		// this case until ParseCost learned the Waterbend head).
		{"Mana<1>", []string{"Mana"}},
		{"PayLife<5>", nil},
		// The announced PayLife<X> form is now MODELLED (the cast announces X,
		// bounded by the payer's life; the settle pays it), so nothing is
		// degraded. The malformed instance still reports the known head.
		{"PayLife<X>", nil},
		// The other cost-token-family heads, in their exact repo-deck shapes:
		// bare Exile (battlefield), the Draw bucket (previously mis-modelled
		// as a SubCounter removal), the announced SubCounter and DamageYou.
		{"1 Exile<1/CARDNAME>", nil},
		{"Draw<1/You>", nil},
		// The dynamic-amount Draw<X/Spec> form (Champion of Wits, Titan of
		// Littjara and 7 more: Cost$ Draw<X/You> with a card-level SVar:X
		// body) is now MODELLED too -- ParseCost records it as a Draw part
		// with Dyn naming the source SVar, resolved at payment, so no
		// generic mana is substituted and no cost:Draw label is reported.
		{"Draw<X/You>", nil},
		{"SubCounter<X/LOYALTY>", nil},
		{"DamageYou<4>", nil},
		// The PutCardToLibFrom<Zone> family (the printed activation costs of
		// Timestream Navigator, Leashling, Battlefield Scrounger, Ardent
		// Dustspeaker, Penance and friends): modelled for Hand, Grave and
		// Battlefield. The first field is the count, the second the library
		// position (-1 bottom / 0 top) and the third the filter spec.
		{"2 U U T PutCardToLibFromBattlefield<1/-1/CARDNAME>", nil},
		{"PutCardToLibFromGrave<3/-1/Card>", nil},
		{"PutCardToLibFromGrave<1/-1/Sorcery;Instant>", nil},
		{"PutCardToLibFromHand<1/0/Card>", nil},
		// A recognised head whose INSTANCE this build cannot place (an
		// out-of-range position) is still reported, and an unnamed zone head
		// is not modelled.
		{"PutCardToLibFromGrave<1/7/Card>", []string{"PutCardToLibFromGrave"}},
		{"PutCardToLibFromExile<1/-1/Card>", []string{"PutCardToLibFromExile"}},
		// Recognised heads whose INSTANCE is malformed or out of range: the
		// head is known, the instance is not modelled -- reported too.
		{"PayLife<99999999999999999999>", []string{"PayLife"}},
		{"Sac<99999999999999999999/Creature>", []string{"Sac"}},
		{"AddCounter<99999999999999999999/LOYALTY>", []string{"AddCounter"}},
		{"PayLife<abc>", []string{"PayLife"}},
		{"Sac</Creature>", []string{"Sac"}},
		{"2 U U Sac<1/Creature>", nil},
		// A source-anchored AddCounter<N/KIND> is modelled (Wall of Roots);
		// a chooser-anchored M1M1/Creature.YouCtrl one is a blight payment
		// (Lethal Sting); any other chooser-anchored one is still reported.
		{"AddCounter<1/M1M1>", nil},
		{"AddCounter<1/M1M1/Creature.YouCtrl/a creature you control>", nil},
		{"AddCounter<1/P1P1/Creature.OppCtrl/x>", []string{"AddCounter"}},
		// The ExiledMoveToGrave family (the Eldrazi processor costs and
		// Shelob, Dread Weaver's {2}{B} ability) is now MODELLED -- cards
		// matching Spec move from exile to their owner's graveyard, with no
		// phantom generic pip and no Unknown entry. The exact corpus
		// spellings, including Forge's trailing description, plus the
		// malformed-instance report of the recognised head.
		{"2 B ExiledMoveToGrave<1/Creature.ExiledWithSource>", nil},
		{"ExiledMoveToGrave<1/Card.OppOwn/card an opponent owns>", nil},
		{"ExiledMoveToGrave<2/Card.OppOwn>", nil},
		{"ExiledMoveToGrave<99999999999999999999/Creature>", []string{"ExiledMoveToGrave"}},
		// XMin<N> is the announced-X LOWER BOUND, "X can't
		// be 0": modelled as Cost.XMin with no phantom generic pip and no
		// Unknown entry, for both corpus values (XMin1 and XMin4).
		{"XMin1 X", nil},
		{"XMin4", nil},
		{"", nil},
	}
	for _, tc := range cases {
		got := ParseCost(tc.cost).Unknown
		if !sameSet(orEmpty(got), orEmpty(tc.want)) {
			t.Errorf("ParseCost(%q).Unknown = %v, want %v", tc.cost, got, tc.want)
		}
	}
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// distinctRepoDeckCards counts the distinct cards the census walked (for the
// report line).
func distinctRepoDeckCards(t *testing.T) int {
	t.Helper()
	reg := testutil.CorpusRegistry(t)
	seen := map[string]bool{}
	for _, name := range testutil.RepoDeckNames() {
		for _, c := range testutil.RepoDeck(t, reg, name) {
			seen[c.Faces[0].Name] = true
		}
	}
	return len(seen)
}
