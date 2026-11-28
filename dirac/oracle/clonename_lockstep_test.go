package oracle

import (
	"testing"

	"github.com/adams-shaun/gorge/dirac"
	"github.com/adams-shaun/gorge/dirac/cardset"
)

// DB$ Clone with the copy exception NewName$ (CR 707.9b, 707.2; dirac/kgen
// lower_clonename.go, kernel copy_excname.go): Irma, Part-Time Mutant
// becomes a copy of another creature of hers each combat and keeps her name,
// so the renamed copy is named Irma to every reader (the view, the legend
// rule beside a printed Irma once she copies Isamaru, Hound of Konda), and a
// Clone that copies her takes the name with the copiable values. Every
// decision must agree with gorge's, and none may stop on something the kernel
// does not model.
func clonenameDecks() [2][]cardset.Entry {
	return [2][]cardset.Entry{
		{
			{Name: "Irma, Part-Time Mutant", Count: 6}, {Name: "Clone", Count: 4},
			{Name: "Isamaru, Hound of Konda", Count: 3}, {Name: "Coral Merfolk", Count: 4},
			{Name: "Wind Drake", Count: 3}, {Name: "Island", Count: 14}, {Name: "Plains", Count: 6},
		},
		{
			{Name: "Irma, Part-Time Mutant", Count: 4}, {Name: "Clone", Count: 3},
			{Name: "Grizzly Bears", Count: 6}, {Name: "Doom Blade", Count: 3}, {Name: "Wind Drake", Count: 4},
			{Name: "Island", Count: 10}, {Name: "Forest", Count: 5}, {Name: "Swamp", Count: 5},
		},
	}
}

func TestCloneNameLockstep(t *testing.T) {
	var st dirac.CopyExcNameStats
	dirac.DebugCopyExcNameStats = &st
	defer func() { dirac.DebugCopyExcNameStats = nil }()
	lockstepRunPolicy(t, "clonename", clonenameDecks(), 64, true, nil, nil, castFirstPolicy)
	if st.Named == 0 || st.Inherited == 0 {
		t.Fatalf("no named copy, or no copy of one, was made in the games; the lockstep proves nothing: %+v", st)
	}
	t.Logf("named copies: %+v", st)
}

// TestCloneNameMutation: with the name exception ignored (the copy keeps the
// copied card's name), some seed diverges.
func TestCloneNameMutation(t *testing.T) {
	dirac.DebugCopyExcNameOff = true
	defer func() { dirac.DebugCopyExcNameOff = false }()
	if lockstepRunPolicy(t, "clonename", clonenameDecks(), 64, false, nil, nil, castFirstPolicy) == 0 {
		t.Fatal("no seed diverged with the copy's name exception ignored")
	}
}
