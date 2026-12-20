package game_test

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
)

// In an ordered section the first block cannot wait on what a later
// objective sets: the later one opens only once the first is done.
func TestUnusableDepends_LaterInOrder(t *testing.T) {
	doc := varDoc()
	doc.Structure.Routing = game.RouteStrategyOrdered
	door(doc).Depends = nil
	gate(doc).Proof.Blocks = append(gate(doc).Proof.Blocks, game.BlockDoc{"type": "quiz", "sets": "early"})
	door(doc).Proof.Blocks = []game.BlockDoc{{"type": "quiz", "sets": "late"}}
	gate(doc).ID, door(doc).ID = "gate", "door"
	names := []string{"key", "early", "late"}

	assert.Equal(t, map[string]string{
		"key": game.UnusableNeverSet, "early": game.UnusableNeverSet, "late": game.UnusableNeverSet,
	}, game.UnusableDepends(doc, newTestRegistry(), "gate", names), "the first waits on nothing it or a later one sets")
	assert.Empty(t, game.UnusableDepends(doc, newTestRegistry(), "door", []string{"key", "early"}),
		"the second can wait on what the first sets")
	assert.Equal(t, []string(nil), []string(gate(doc).Depends), "the document is left as it was")
}

// A block's lock is judged the same way, and a name already on the lock that
// would hide the block for good is reported so it can be unticked.
func TestUnusableDepends_BlockLock(t *testing.T) {
	doc := varDoc()
	doc.Structure.Routing = game.RouteStrategyOrdered
	gate(doc).Proof.Blocks = append(
		gate(doc).Proof.Blocks,
		game.BlockDoc{"id": "note", "type": "text", "depends": []any{"late"}},
	)
	door(doc).Depends = nil
	door(doc).Proof.Blocks = []game.BlockDoc{{"type": "quiz", "sets": "late"}}

	got := game.UnusableDepends(doc, newTestRegistry(), "note", []string{"key", "late"})
	assert.Empty(t, got["key"], "set beside it, so it can show once the quiz is done")
	assert.Equal(t, game.UnusableSetLater, got["late"], "set only after players leave this objective")
	assert.Equal(t, []any{"late"}, gate(doc).Proof.Blocks[1]["depends"])
}

// Two options of one choice cannot both be waited on.
func TestUnusableDepends_OtherOptionOfAChoice(t *testing.T) {
	doc := varDoc()
	gate(doc).Proof.Blocks = []game.BlockDoc{choice(false, "left", "right")}
	door(doc).ID = "door"
	door(doc).Depends = game.DependsField{"left"}

	got := game.UnusableDepends(doc, newTestRegistry(), "door", []string{"left", "right"})
	assert.Equal(t, map[string]string{"right": game.UnusableExclusive}, got)
}

func TestUnusableDepends_UnknownOwner(t *testing.T) {
	assert.Nil(t, game.UnusableDepends(varDoc(), newTestRegistry(), "nowhere", []string{"key"}))
}

// A secret takes no turn in an ordered section, so what one sets after this
// objective can still be waited on: it can be scanned at any time.
func TestUnusableDepends_SecretSetterTakesNoTurn(t *testing.T) {
	doc := varDoc()
	doc.Structure.Routing = game.RouteStrategyOrdered
	door(doc).Depends = nil
	secret := true
	door(doc).Secret = &secret
	door(doc).Proof.Blocks = []game.BlockDoc{{"type": "scan", "codes": []any{"x"}, "sets": "found"}}
	gate(doc).Reveal.Blocks = []game.BlockDoc{{"id": "note", "type": "text", "depends": []any{}}}

	assert.Empty(t, game.UnusableDepends(doc, newTestRegistry(), "note", []string{"found"})["found"])
}

// A slug quoted in the unsatisfiable error is never taken for the variable.
func TestUnusableDepends_SlugIsNotAVariable(t *testing.T) {
	doc := varDoc()
	doc.Structure.Routing = game.RouteStrategyOrdered
	door(doc).Depends = nil
	door(doc).ID = "door"
	door(doc).Slug = "early"
	gate(doc).Proof.Blocks = []game.BlockDoc{{"type": "quiz", "sets": "early"}}
	door(doc).Proof.Blocks = []game.BlockDoc{{"type": "quiz", "sets": "late"}}
	door(doc).Depends = game.DependsField{"late"}

	got := game.UnusableDepends(doc, newTestRegistry(), "door", []string{"early", "late"})
	assert.Empty(t, got["early"], "set by the objective before it")
	assert.Equal(t, game.UnusableNeverSet, got["late"])
}
