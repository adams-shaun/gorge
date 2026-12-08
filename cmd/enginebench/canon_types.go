package main

import (
	"github.com/adams-shaun/gorge/engine/decision"
	"github.com/adams-shaun/gorge/internal/xcanon"
)

// creatureTypeList is the contract's creature-type list (CR 205.3m;
// tools/xengine/parity/golden/creature_types.tsv, docs/hld/26-policies.md#canonical-decisions
// "Creature types"): the names in byte order, from the one line of that file. A chosen creature type is the
// MODE whose ordinal is its place in this list, whichever order gorge lists
// the vocabulary in. A word gorge knows beyond the list is not offered to the
// policy (the leader's program names none of them).
var creatureTypeList = []string{
	"Advisor", "Aenar", "Aetherborn", "Alien", "Ally", "Andorian", "Android", "Angel",
	"Antelope", "Ape", "Archer", "Archon", "Armadillo", "Army", "Artificer", "Assassin",
	"Assembly-Worker", "Astartes", "Atog", "Aurochs", "Avatar", "Azra", "Badger", "Bajoran",
	"Balloon", "Barbarian", "Bard", "Basilisk", "Bat", "Bear", "Beast", "Beaver",
	"Beeble", "Beholder", "Berserker", "Betazoid", "Bird", "Bison", "Blinkmoth", "Boar",
	"Bolian", "Borg", "Brikar", "Bringer", "Brushwagg", "C'tan", "Caitian", "Camarid",
	"Camel", "Capybara", "Cardassian", "Caribou", "Carrier", "Cat", "Centaur", "Child",
	"Chimera", "Citizen", "Cleric", "Clown", "Cockatrice", "Construct", "Coward", "Coyote",
	"Crab", "Crocodile", "Custodes", "Cyberman", "Cyclops", "Dalek", "Dauthi", "Demigod",
	"Demon", "Denobulan", "Deserter", "Detective", "Devil", "Dinosaur", "Djinn", "Doctor",
	"Dog", "Dragon", "Drake", "Dreadnought", "Drix", "Drone", "Druid", "Dryad",
	"Dwarf", "Echidna", "Edosian", "Efreet", "Egg", "El-Aurian", "Elder", "Eldrazi",
	"Elemental", "Elephant", "Elf", "Elk", "Employee", "Eternal", "Excalbian", "Eye",
	"Faerie", "Ferengi", "Ferret", "Fish", "Flagbearer", "Fox", "Fractal", "Frog",
	"Fungus", "Gamer", "Gamma", "Gargoyle", "Germ", "Giant", "Giraffe", "Gith",
	"Glimmer", "Gnoll", "Gnome", "Goat", "Goblin", "God", "Golem", "Gorgon",
	"Gorn", "Graveborn", "Gremlin", "Griffin", "Guest", "Hag", "Halfling", "Hamster",
	"Harpy", "Hedgehog", "Hellion", "Hero", "Hippo", "Hippogriff", "Hirogen", "Homarid",
	"Homunculus", "Horror", "Horse", "Human", "Hydra", "Hyena", "Illusion", "Illyrian",
	"Imp", "Incarnation", "Inhuman", "Inkling", "Inquisitor", "Insect", "Jackal", "Jellyfish",
	"Jem'Hadar", "Juggernaut", "Kangaroo", "Kavu", "Kelpien", "Kirin", "Kithkin", "Klingon",
	"Knight", "Kobold", "Kor", "Kraken", "Kree", "Kwejian", "Lamia", "Lammasu",
	"Lanthanite", "Leech", "Lemur", "Leviathan", "Lhurgoyf", "Licid", "Lizard", "Llama",
	"Lobster", "Manticore", "Masticore", "Medusan", "Melkotian", "Mercenary", "Merfolk", "Metathran",
	"Minion", "Minotaur", "Mite", "Mole", "Monger", "Mongoose", "Monk", "Monkey",
	"Moogle", "Moonfolk", "Mount", "Mouse", "Mutant", "Myr", "Mystic", "Na'kuhl",
	"Nautilus", "Necron", "Nephilim", "Nightmare", "Nightstalker", "Ninja", "Noble", "Noggle",
	"Nomad", "Nymph", "Ocampa", "Octopus", "Officer", "Ogre", "Ooze", "Orb",
	"Orc", "Orgg", "Orion", "Otter", "Ouphe", "Ox", "Oyster", "Pangolin",
	"Peasant", "Pegasus", "Pentavite", "Performer", "Pest", "Phelddagrif", "Phoenix", "Phyrexian",
	"Pilot", "Pincher", "Pirate", "Plant", "Platypus", "Porcupine", "Possum", "Praetor",
	"Primarch", "Prism", "Processor", "Q", "Qu", "Rabbit", "Raccoon", "Ranger",
	"Rat", "Rebel", "Reflection", "Rhino", "Rigger", "Robot", "Rogue", "Romulan",
	"Sable", "Salamander", "Samurai", "Sand", "Saproling", "Satyr", "Scarecrow", "Scientist",
	"Scion", "Scorpion", "Scout", "Sculpture", "Seal", "Serf", "Serpent", "Servo",
	"Shade", "Shaman", "Shapeshifter", "Shark", "Sheep", "Shi'ar", "Siren", "Skeleton",
	"Skrull", "Skunk", "Slith", "Sliver", "Sloth", "Slug", "Snail", "Snake",
	"Soldier", "Soltari", "Sorcerer", "Spawn", "Specter", "Spellshaper", "Sphinx", "Spider",
	"Spike", "Spirit", "Splinter", "Sponge", "Spy", "Squid", "Squirrel", "Starfish",
	"Surrakar", "Survivor", "Symbiote", "Synth", "Talaxian", "Talosian", "Tamarian", "Tellarite",
	"Tentacle", "Tetravite", "Thalakos", "Tholian", "Thopter", "Thrull", "Tiefling", "Time Lord",
	"Tosk", "Toy", "Treefolk", "Tribble", "Trill", "Trilobite", "Triskelavite", "Troll",
	"Turtle", "Tyranid", "Unicorn", "Utrom", "Vampire", "Varmint", "Vau-N'Akat", "Vedalken",
	"Villain", "Volver", "Vorta", "Vulcan", "Wall", "Walrus", "Warlock", "Warrior",
	"Weasel", "Weird", "Werewolf", "Whale", "Wizard", "Wolf", "Wolverine", "Wombat",
	"Worm", "Wraith", "Wurm", "Xindi", "Yeti", "Zombie", "Zubera",
}

// creatureTypeRank maps a list word to its ordinal in creatureTypeList.
var creatureTypeRank = func() map[string]uint16 {
	m := make(map[string]uint16, len(creatureTypeList))
	for i, n := range creatureTypeList {
		m[n] = uint16(i)
	}
	return m
}()

// chooseType poses gorge's "type" ask as MODE over the contract's creature-type
// list: every option whose label is on the list, in canonical order.
func (c *canonGame) chooseType(d *decision.Decision) {
	var cands []cand
	for i := range d.Options {
		o := &d.Options[i]
		if o.Kind != "type" {
			c.unencodable("type decision with an option of kind %q", o.Kind)
			return
		}
		if r, ok := creatureTypeRank[o.Label]; ok {
			cands = append(cands, cand{code: xcanon.Pack(xcanon.ActMode, 0, 0, r, 0), idx: i})
		}
	}
	if len(cands) == 0 {
		c.unencodable("type decision with no listed creature type")
		return
	}
	if ch, ok := c.pose(d, xcanon.KindChoose, c.purpose(d), cands); ok {
		c.choose(d, ch.idx)
	}
}
