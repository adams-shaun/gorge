package kgen

import "testing"

// TestGainControlToOwnerShapes: GainControlVariant's ChangeController$
// CardOwner over an AllValid$ filter lowers to OpGainControl with Obj
// RefNone, the filter and the GcToOwner rider (lower_gaincontrolvariant.go);
// Herald of Leshrac keeps only its cumulative-upkeep refusal, and every other
// ChangeController$ value still refuses by name.
func TestGainControlToOwnerShapes(t *testing.T) {
	checkForms(t, []formCase{
		{card: "Homeward Path", form: "AB$ AllValid$ Creature", lir: "owner|dur=Permanent"},
		{card: "Trostani Discordant", form: "end-step trigger, AllValid$ Creature", lir: "owner|dur=Permanent"},
		{card: "Alicia Masters, Skilled Sculptor", form: "end-step trigger, AllValid$ Creature", lir: "owner|dur=Permanent"},
		{card: "Brooding Saurian", form: "AllValid$ Permanent.!token", lir: "owner|dur=Permanent"},
		{card: "Herald of Leshrac", form: "leaves trigger AllValid$ Land.YouCtrl; cumulative upkeep GainControl cost", refused: "cumulative upkeep cost"},
		{card: "Scrambleverse", form: "ChangeController$ Random", refused: `GainControlVariant ChangeController$ "Random"`},
		{card: "Inniaz, the Gale Force", form: "ChangeController$ ChooseFromPlayerToTheirRight", refused: `GainControlVariant ChangeController$ "ChooseFromPlayerToTheirRight"`},
	})
}
