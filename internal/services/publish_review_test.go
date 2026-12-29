package services_test

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReviewChanges_GroupsByWhereTheOwnerWouldEdit(t *testing.T) {
	groups := services.ReviewChanges([]game.Change{
		{Kind: game.ChangeSetting, Field: game.SettingEnablePoints, Before: false, After: true},
		{Kind: game.ChangeBlockField, Unit: "a", UnitTitle: "Pier", BlockID: "1", BlockType: "text",
			Field: "content", Before: "Old words", After: "New words"},
		{Kind: game.ChangeField, Unit: "a", UnitTitle: "Pier", Field: game.FieldDraft, After: true},
		{Kind: game.ChangeObjectiveRemoved, Unit: "b", UnitTitle: "Shed"},
		{Kind: game.ChangeBlockRemoved, BlockID: "2", BlockType: "text", Context: game.ContextStart},
		{Kind: game.ChangeBlockAdded, BlockID: "2", BlockType: "text", Context: game.ContextFinish},
	})

	require.Len(t, groups, 4)
	assert.Equal(t, "Settings", groups[0].Title)
	assert.Equal(t, services.ReviewItem{Label: "Points", Was: "Off", Now: "On", Compared: true}, groups[0].Items[0])
	assert.Equal(t, "Pier", groups[1].Title)
	require.Len(t, groups[1].Items, 2)
	assert.Equal(t, "Old words", groups[1].Items[0].Was)
	assert.Equal(t, "Hidden from players", groups[1].Items[1].Label)
	assert.Equal(t, "Removed", groups[2].Tag)
	assert.Equal(t, "Finish page", groups[3].Title)
	require.Len(t, groups[3].Items, 1, "a move is one change, not a removal and an arrival")
	assert.Contains(t, groups[3].Items[0].Label, "moved here")
}
