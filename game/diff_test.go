package game_test

import (
	"encoding/json"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func diffFixture() *game.GameDoc {
	return &game.GameDoc{
		Rapua:    "v8",
		ID:       "quest",
		Name:     "The zoo trip",
		Settings: game.SettingsDoc{EnablePoints: true},
		Start:    []game.BlockDoc{{"id": "start-1", "type": "markdown", "content": "Welcome"}},
		Finish:   []game.BlockDoc{{"id": "finish-1", "type": "markdown", "content": "Well done"}},
		Structure: game.ObjectiveDoc{
			ID: "root", Slug: "root", Title: "Quest",
			Children: []game.ObjectiveDoc{
				{
					ID: "bird", Slug: "pick-a-bird", Title: "Pick a bird",
					Proof: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{
						{"id": "quiz", "type": "choice", "question": "Which bird cannot fly?", "points": 5.0},
						{"id": "clue", "type": "markdown", "content": "Look up"},
					}},
					Reveal: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{
						{"id": "well-done", "type": "markdown", "content": "Well done."},
					}},
				},
				{
					ID: "fish", Slug: "pick-a-fish", Title: "Pick a fish",
					Children: []game.ObjectiveDoc{
						{ID: "trout", Slug: "trout", Title: "Trout"},
						{ID: "eel", Slug: "eel", Title: "Eel"},
					},
				},
				{ID: "mammal", Slug: "pick-a-mammal", Title: "Pick a mammal"},
			},
		},
	}
}

func clone(t *testing.T, doc *game.GameDoc) *game.GameDoc {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	out := &game.GameDoc{}
	require.NoError(t, json.Unmarshal(raw, out))
	return out
}

func objective(doc *game.GameDoc, id string) *game.ObjectiveDoc {
	var find func(node *game.ObjectiveDoc) *game.ObjectiveDoc
	find = func(node *game.ObjectiveDoc) *game.ObjectiveDoc {
		if node.ID == id {
			return node
		}
		for i := range node.Children {
			if found := find(&node.Children[i]); found != nil {
				return found
			}
		}
		return nil
	}
	return find(&doc.Structure)
}

func only(t *testing.T, changes []game.Change) game.Change {
	t.Helper()
	require.Len(t, changes, 1, "%+v", changes)
	return changes[0]
}

func TestDiff_NothingChangedIsNothing(t *testing.T) {
	before := diffFixture()

	assert.Empty(t, game.Diff(before, clone(t, before)))
}

func TestDiff_NoDocumentToCompareAgainstReportsNothing(t *testing.T) {
	assert.Empty(t, game.Diff(nil, diffFixture()))
	assert.Empty(t, game.Diff(diffFixture(), nil))
}

// Otherwise every request would look like an edit.
func TestDiff_SurvivesAStorageRoundTrip(t *testing.T) {
	before := diffFixture()
	stored := clone(t, before)

	assert.Empty(t, game.Diff(stored, clone(t, stored)))
	assert.Empty(t, game.Diff(before, stored))
}

func TestDiff_SameDocumentsGiveTheSameAnswerEveryTime(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	objective(after, "bird").Title = "Pick a parrot"
	objective(after, "fish").Title = "Pick a carp"
	objective(after, "mammal").Title = "Pick a mouse"
	after.Name = "Renamed"

	first := game.Diff(before, after)
	for range 20 {
		assert.Equal(t, first, game.Diff(before, after))
	}
}

func TestDiff_QuestNameAndSettings(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Name = "The aquarium trip"
	after.Settings.EnablePoints = false
	after.Settings.ShowLeaderboard = true

	changes := game.Diff(before, after)

	require.Len(t, changes, 3)
	assert.Equal(t, game.Change{
		Kind: game.ChangeSetting, Field: game.SettingName, Before: "The zoo trip", After: "The aquarium trip",
	}, changes[0])
	assert.Equal(t, game.SettingEnablePoints, changes[1].Field)
	assert.Equal(t, game.SettingShowLeaderboard, changes[2].Field)
	for _, change := range changes {
		assert.Empty(t, change.Unit, "a setting belongs to the quest")
	}
}

func TestDiff_RenameIsNotADeleteAndAnAdd(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	objective(after, "bird").Title = "Pick a parrot"

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeField, change.Kind)
	assert.Equal(t, "bird", change.Unit)
	assert.Equal(t, "Pick a parrot", change.UnitTitle)
	assert.Equal(t, game.FieldTitle, change.Field)
	assert.Equal(t, "Pick a bird", change.Before)
	assert.Equal(t, "Pick a parrot", change.After)
}

func TestDiff_AbsentAndEmptyDescriptionAreTheSame(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	empty := ""
	objective(after, "bird").Description = &empty

	assert.Empty(t, game.Diff(before, after))
}

func TestDiff_ObjectiveFields(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	description := "Find one bird."
	draft := true
	two := 2
	bird := objective(after, "bird")
	bird.Description = &description
	bird.Draft = &draft
	bird.Depends = game.DependsField{"met_guide"}
	bird.Routing = game.RouteStrategyOrdered
	bird.ChildrenMin = &two
	bird.MaxNext = 3
	bird.FinishLabel = "Done"

	changes := game.Diff(before, after)

	got := map[string]game.Change{}
	for _, change := range changes {
		assert.Equal(t, game.ChangeField, change.Kind)
		assert.Equal(t, "bird", change.Unit)
		got[change.Field] = change
	}
	assert.Len(t, got, 7)
	assert.Empty(t, got[game.FieldDescription].Before)
	assert.Equal(t, "Find one bird.", got[game.FieldDescription].After)
	assert.Equal(t, true, got[game.FieldDraft].After)
	assert.Equal(t, []string{"met_guide"}, got[game.FieldDepends].After)
	assert.Equal(t, "ordered", got[game.FieldRouting].After)
	assert.Nil(t, got[game.FieldChildrenMin].Before, "no bound written before")
	assert.Equal(t, 2, got[game.FieldChildrenMin].After)
	assert.Equal(t, 3, got[game.FieldMaxNext].After)
	assert.Equal(t, "Done", got[game.FieldFinishLabel].After)
}

func TestDiff_RootFieldsBelongToTheQuest(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Routing = game.RouteStrategyOrdered

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeField, change.Kind)
	assert.Empty(t, change.Unit)
	assert.Equal(t, game.FieldRouting, change.Field)
}

func TestDiff_MovingBetweenParentsIsOneMove(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	eel := *objective(after, "eel")
	fish := objective(after, "fish")
	fish.Children = fish.Children[:1]
	bird := objective(after, "bird")
	bird.Children = append(bird.Children, eel)

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeObjectiveMoved, change.Kind)
	assert.Equal(t, "eel", change.Unit)
	assert.Equal(t, "fish", change.FromParent)
	assert.Equal(t, "Pick a fish", change.FromParentTitle)
	assert.Equal(t, "bird", change.ToParent)
	assert.Equal(t, "Pick a bird", change.ToParentTitle)
}

func TestDiff_MovingToTheTopLevelHasNoParent(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	eel := *objective(after, "eel")
	fish := objective(after, "fish")
	fish.Children = fish.Children[:1]
	after.Structure.Children = append(after.Structure.Children, eel)

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeObjectiveMoved, change.Kind)
	assert.Empty(t, change.ToParent)
	assert.Empty(t, change.ToParentTitle)
}

func TestDiff_ReorderingSiblings(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	kids := after.Structure.Children
	kids[0], kids[2] = kids[2], kids[0]

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeSiblingsReordered, change.Kind)
	assert.Empty(t, change.Unit, "the quest's own top level")
	assert.Equal(t, []string{"bird", "fish", "mammal"}, change.Before)
	assert.Equal(t, []string{"mammal", "fish", "bird"}, change.After)
}

func TestDiff_RemovingAChildIsNotAlsoAReorder(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = []game.ObjectiveDoc{after.Structure.Children[0], after.Structure.Children[2]}

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeObjectiveRemoved, change.Kind)
	assert.Equal(t, "fish", change.Unit)
	assert.Equal(t, 2, change.Inside, "its two children went with it")
}

func TestDiff_AddingASubtreeReportsOnlyItsTop(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = append(after.Structure.Children, game.ObjectiveDoc{
		ID: "reptile", Slug: "reptile", Title: "Pick a reptile",
		Children: []game.ObjectiveDoc{
			{ID: "snake", Slug: "snake", Title: "Snake", Proof: game.ObjectiveContextDoc{
				Blocks: []game.BlockDoc{{"id": "snake-clue", "type": "markdown", "content": "Hiss"}},
			}},
			{ID: "gecko", Slug: "gecko", Title: "Gecko"},
		},
	})

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeObjectiveAdded, change.Kind)
	assert.Equal(t, "reptile", change.Unit)
	assert.Equal(t, 2, change.Inside)
}

func TestDiff_RemovingALeafHasNothingInside(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = after.Structure.Children[:2]

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeObjectiveRemoved, change.Kind)
	assert.Equal(t, "mammal", change.Unit)
	assert.Zero(t, change.Inside)
}

func TestDiff_EditingABlockFilesItUnderItsObjective(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	objective(after, "bird").Proof.Blocks[0]["question"] = "Which bird cannot fly at all?"

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeBlockField, change.Kind)
	assert.Equal(t, "bird", change.Unit)
	assert.Equal(t, "Pick a bird", change.UnitTitle)
	assert.Equal(t, game.ContextObjectiveProof, change.Context)
	assert.Equal(t, "quiz", change.BlockID)
	assert.Equal(t, "choice", change.BlockType)
	assert.Equal(t, "question", change.Field)
	assert.Equal(t, "Which bird cannot fly?", change.Before)
	assert.Equal(t, "Which bird cannot fly at all?", change.After)
}

func TestDiff_AddingAndRemovingBlocks(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	bird := objective(after, "bird")
	bird.Proof.Blocks = []game.BlockDoc{
		bird.Proof.Blocks[0],
		{"id": "photo", "type": "image", "url": "bird.jpg"},
	}

	changes := game.Diff(before, after)

	require.Len(t, changes, 2)
	assert.Equal(t, game.ChangeBlockAdded, changes[0].Kind)
	assert.Equal(t, "photo", changes[0].BlockID)
	assert.Equal(t, "image", changes[0].BlockType)
	assert.Equal(t, game.ChangeBlockRemoved, changes[1].Kind)
	assert.Equal(t, "clue", changes[1].BlockID)
	for _, change := range changes {
		assert.Equal(t, "bird", change.Unit)
	}
}

func TestDiff_ReorderingBlocks(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	blocks := objective(after, "bird").Proof.Blocks
	blocks[0], blocks[1] = blocks[1], blocks[0]

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeBlocksReordered, change.Kind)
	assert.Equal(t, "bird", change.Unit)
	assert.Equal(t, game.ContextObjectiveProof, change.Context)
	assert.Equal(t, []string{"quiz", "clue"}, change.Before)
	assert.Equal(t, []string{"clue", "quiz"}, change.After)
}

func TestDiff_StartAndFinishPagesBelongToTheQuest(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Start[0]["content"] = "Welcome, everyone"
	after.Finish = nil

	changes := game.Diff(before, after)

	require.Len(t, changes, 2)
	assert.Equal(t, game.ChangeBlockField, changes[0].Kind)
	assert.Equal(t, game.ContextStart, changes[0].Context)
	assert.Equal(t, game.ChangeBlockRemoved, changes[1].Kind)
	assert.Equal(t, game.ContextFinish, changes[1].Context)
	for _, change := range changes {
		assert.Empty(t, change.Unit)
	}
}

func TestDiff_BlocksOfARemovedObjectiveAreNotReportedSeparately(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = after.Structure.Children[1:]

	change := only(t, game.Diff(before, after))

	assert.Equal(t, game.ChangeObjectiveRemoved, change.Kind)
	assert.Equal(t, "bird", change.Unit)
}

func TestChange_SurvivesJSON(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	objective(after, "bird").Title = "Pick a parrot"
	objective(after, "bird").Proof.Blocks[0]["question"] = "Changed?"
	original := game.Diff(before, after)

	raw, err := json.Marshal(original)
	require.NoError(t, err)
	var decoded []game.Change
	require.NoError(t, json.Unmarshal(raw, &decoded))

	require.Len(t, decoded, len(original))
	for i := range original {
		assert.Equal(t, original[i], decoded[i])
	}
}

func TestDiff_MovedAndRemovedObjectivesSayWhereTheyStood(t *testing.T) {
	before := diffFixture()

	moved := clone(t, before)
	eel := *objective(moved, "eel")
	objective(moved, "fish").Children = objective(moved, "fish").Children[:1]
	moved.Structure.Children = append(moved.Structure.Children, eel)
	movedChange := only(t, game.Diff(before, moved))
	require.NotNil(t, movedChange.FromIndex)
	assert.Equal(t, 1, *movedChange.FromIndex, "second of the fish's two")

	removed := clone(t, before)
	removed.Structure.Children = []game.ObjectiveDoc{removed.Structure.Children[0], removed.Structure.Children[2]}
	removedChange := only(t, game.Diff(before, removed))
	require.NotNil(t, removedChange.FromIndex)
	assert.Equal(t, 1, *removedChange.FromIndex, "second of the top level's three")

	first := clone(t, before)
	first.Structure.Children = first.Structure.Children[1:]
	firstChange := only(t, game.Diff(before, first))
	require.NotNil(t, firstChange.FromIndex, "the first place is a place, not an absence")
	assert.Zero(t, *firstChange.FromIndex)
}
