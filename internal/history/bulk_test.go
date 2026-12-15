package history //nolint:testpackage // bulkSummary and questLevel are unexported.

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
)

func TestBulkSummary_CountsWhatChanged(t *testing.T) {
	changes := []game.Change{
		{Kind: game.ChangeObjectiveAdded, Unit: "new-1"},
		{Kind: game.ChangeObjectiveAdded, Unit: "new-2"},
		// A field of an added objective is part of adding it, not an edit.
		{Kind: game.ChangeField, Unit: "new-1", Field: game.FieldTitle},
		{Kind: game.ChangeObjectiveRemoved, Unit: "gone"},
		{Kind: game.ChangeField, Unit: "bird", Field: game.FieldTitle},
		{Kind: game.ChangeField, Unit: "bird", Field: game.FieldDescription},
		{Kind: game.ChangeBlockAdded, Unit: "bird", BlockID: "b1"},
		{Kind: game.ChangeBlockField, Unit: "bird", BlockID: "b1", Field: "content"},
		{Kind: game.ChangeBlockField, Unit: "bird", BlockID: "b2", Field: "content"},
		{Kind: game.ChangeBlockField, Unit: "fish", BlockID: "b3", Field: "content"},
		{Kind: game.ChangeBlocksReordered, Unit: "fish"},
		{Kind: game.ChangeSetting, Field: game.SettingName},
	}

	assert.Equal(t,
		"2 objectives added, 1 objective removed, 1 objective edited, 1 block added, 2 blocks edited, "+
			"blocks reordered, game settings changed",
		bulkSummary(changes))
}

func TestQuestLevel_KeepsWhatNoObjectivePageCanUndo(t *testing.T) {
	block := func(unit string) game.Change {
		return game.Change{Kind: game.ChangeBlockField, Unit: unit, UnitTitle: unit, BlockID: unit + "-block"}
	}
	bulk := row(3, 3, block("a"))
	bulk.Via, bulk.Units = "Claude", []string{"a"}
	spread := row(2, 2, block("a"), block("b"))
	spread.Units = []string{"a", "b"}
	inside := row(1, 1, block("a"))
	inside.Units = []string{"a"}

	kept := questLevel([]Entry{bulk, spread, inside})

	ids := make([]int64, 0, len(kept))
	for i := range kept {
		ids = append(ids, kept[i].ID)
	}
	assert.Equal(t, []int64{3, 2}, ids,
		"a bulk change and a change across objectives stay; one objective's own block edit goes")
}
