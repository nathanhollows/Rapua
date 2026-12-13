package services //nolint:testpackage // The describer is unexported.

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
)

func blockNames(blockType string) string {
	return map[string]string{"choice": "Choice", "image": "Image", "alert": "Alert"}[blockType]
}

func field(unit, title, name string, before, after any) game.Change {
	return game.Change{
		Kind: game.ChangeField, Unit: unit, UnitTitle: title, Field: name, Before: before, After: after,
	}
}

func TestDescribe_OneObjectiveNamesItOnceAndTheSentenceLeavesItOut(t *testing.T) {
	got := describeChanges([]game.Change{
		field("bird", "Pick a bird", game.FieldRouting, "", "ordered"),
	}, blockNames)

	assert.Equal(t, "Pick a bird", got.Name)
	assert.Equal(t, "Changed the routing", got.Summary)
	assert.Equal(t, []string{"bird"}, got.Units)
}

func TestDescribe_ManyChangesListTwoAndCountTheRest(t *testing.T) {
	got := describeChanges([]game.Change{
		field("bird", "Pick a bird", game.FieldRouting, "", "ordered"),
		field("bird", "Pick a bird", game.FieldDescription, "Find a bird.", "Find one bird."),
		field("bird", "Pick a bird", game.FieldDraft, false, true),
		field("bird", "Pick a bird", game.FieldMaxNext, 0, 3),
	}, blockNames)

	assert.Equal(t, "Changed the routing, rewrote the description and 2 more", got.Summary)
}

func TestDescribe_ThreeChangesAreAllListed(t *testing.T) {
	got := describeChanges([]game.Change{
		field("bird", "Pick a bird", game.FieldRouting, "", "ordered"),
		field("bird", "Pick a bird", game.FieldDraft, false, true),
		field("bird", "Pick a bird", game.FieldMaxNext, 0, 3),
	}, blockNames)

	assert.Equal(t, "Changed the routing, parked it and changed how many are offered at once", got.Summary)
}

func TestDescribe_TheDescriptionIsSetRewrittenOrCleared(t *testing.T) {
	phrase := func(before, after string) string {
		return describeChanges([]game.Change{
			field("bird", "Pick a bird", game.FieldDescription, before, after),
		}, blockNames).Summary
	}

	assert.Equal(t, "Set the description", phrase("", "Find a bird."))
	assert.Equal(t, "Rewrote the description", phrase("Find a bird.", "Find one bird."))
	assert.Equal(t, "Cleared the description", phrase("Find a bird.", ""))
}

// The slug change is implied by the rename.
func TestDescribe_ARenameDoesNotAlsoAnnounceTheAddress(t *testing.T) {
	got := describeChanges([]game.Change{
		field("bird", "Pick a parrot", game.FieldTitle, "Pick a bird", "Pick a parrot"),
		field("bird", "Pick a parrot", game.FieldSlug, "pick-a-bird", "pick-a-parrot"),
	}, blockNames)

	assert.Equal(t, "Renamed it to “Pick a parrot”", got.Summary)
	assert.Equal(t, "Pick a parrot", got.Name)
}

func TestDescribe_BothEndsOfTheBandAreOnePhrase(t *testing.T) {
	got := describeChanges([]game.Change{
		field("fish", "Pick a fish", game.FieldChildrenMin, nil, 1),
		field("fish", "Pick a fish", game.FieldChildrenMax, nil, 2),
	}, blockNames)

	assert.Equal(t, "Changed how many are needed to finish", got.Summary)
}

func TestDescribe_SeveralObjectivesNameWhichEachPhraseIsAbout(t *testing.T) {
	got := describeChanges([]game.Change{
		field("bird", "Pick a bird", game.FieldRouting, "", "ordered"),
		field("fish", "Pick a fish", game.FieldDraft, false, true),
	}, blockNames)

	assert.Equal(t, "Pick a bird and 1 more", got.Name)
	assert.Equal(t, "Changed the routing of “Pick a bird” and parked “Pick a fish”", got.Summary)
	assert.Equal(t, []string{"bird", "fish"}, got.Units)
}

func TestDescribe_TheQuestIsCalledTheGame(t *testing.T) {
	got := describeChanges([]game.Change{
		{Kind: game.ChangeSetting, Field: game.SettingName, Before: "Zoo", After: "Aquarium"},
		{Kind: game.ChangeSetting, Field: game.SettingEnablePoints, Before: true, After: false},
		{Kind: game.ChangeSetting, Field: game.SettingShowLeaderboard, Before: false, After: true},
	}, blockNames)

	assert.Equal(t, "The game", got.Name)
	assert.Equal(t, "Renamed the game to “Aquarium”, turned points off and turned the leaderboard on", got.Summary)
}

func TestDescribe_AddedAndDeletedSectionsSayWhatWentWithThem(t *testing.T) {
	added := describeChanges([]game.Change{{
		Kind: game.ChangeObjectiveAdded, Unit: "reptile", UnitTitle: "Pick a reptile",
		ToParent: "fish", ToParentTitle: "Pick a fish", Inside: 4,
	}}, blockNames)
	deleted := describeChanges([]game.Change{{
		Kind: game.ChangeObjectiveRemoved, Unit: "reptile", UnitTitle: "Pick a reptile", Inside: 4,
	}}, blockNames)
	leaf := describeChanges([]game.Change{{
		Kind: game.ChangeObjectiveRemoved, Unit: "owl", UnitTitle: "Owl",
	}}, blockNames)
	top := describeChanges([]game.Change{{
		Kind: game.ChangeObjectiveAdded, Unit: "owl", UnitTitle: "Owl",
	}}, blockNames)

	assert.Equal(t, "Pick a reptile", added.Name)
	assert.Equal(t, "Added inside “Pick a fish”, with 4 inside", added.Summary)
	assert.Equal(t, "Deleted, with 4 inside", deleted.Summary)
	assert.Equal(t, "Deleted", leaf.Summary)
	assert.Equal(t, "Added", top.Summary)
}

func TestDescribe_Moves(t *testing.T) {
	into := describeChanges([]game.Change{{
		Kind: game.ChangeObjectiveMoved, Unit: "owl", UnitTitle: "Owl",
		FromParent: "fish", FromParentTitle: "Pick a fish", ToParent: "bird", ToParentTitle: "Pick a bird",
	}}, blockNames)
	out := describeChanges([]game.Change{{
		Kind: game.ChangeObjectiveMoved, Unit: "owl", UnitTitle: "Owl",
		FromParent: "bird", FromParentTitle: "Pick a bird",
	}}, blockNames)

	assert.Equal(t, "Moved into “Pick a bird”", into.Summary)
	assert.Equal(t, "Moved to the top level", out.Summary)
	assert.Equal(t, "Owl", into.Name)
}

func TestDescribe_Reordering(t *testing.T) {
	top := describeChanges([]game.Change{{Kind: game.ChangeSiblingsReordered}}, blockNames)
	inside := describeChanges([]game.Change{{
		Kind: game.ChangeSiblingsReordered, Unit: "fish", UnitTitle: "Pick a fish",
	}}, blockNames)

	assert.Equal(t, "Reordered the top level", top.Summary)
	assert.Equal(t, "Reordered what is inside “Pick a fish”", inside.Summary)
	assert.Equal(t, "Pick a fish", inside.Name)
}

func TestDescribe_Blocks(t *testing.T) {
	edit := describeChanges([]game.Change{{
		Kind: game.ChangeBlockField, Unit: "bird", UnitTitle: "Pick a bird",
		Context: game.ContextObjectiveProof, BlockID: "q", BlockType: "choice", Field: "question",
	}}, blockNames)
	add := describeChanges([]game.Change{{
		Kind: game.ChangeBlockAdded, Unit: "bird", UnitTitle: "Pick a bird",
		Context: game.ContextObjectiveReveal, BlockID: "i", BlockType: "image",
	}}, blockNames)
	removed := describeChanges([]game.Change{{
		Kind: game.ChangeBlockRemoved, Context: game.ContextFinish, BlockID: "a", BlockType: "alert",
	}}, blockNames)

	assert.Equal(t, "Edited a Choice block", edit.Summary)
	assert.Equal(t, "Added an Image block", add.Summary, "an, not a, before a vowel")
	assert.Equal(t, "Removed an Alert block from the finish page", removed.Summary)
	assert.Equal(t, "The game", removed.Name)
}

func TestDescribe_SeveralFieldsOfOneBlockAreOnePhrase(t *testing.T) {
	changes := []game.Change{}
	for _, name := range []string{"question", "answer", "hint"} {
		changes = append(changes, game.Change{
			Kind: game.ChangeBlockField, Unit: "bird", UnitTitle: "Pick a bird",
			Context: game.ContextObjectiveProof, BlockID: "q", BlockType: "choice", Field: name,
		})
	}

	assert.Equal(t, "Edited a Choice block", describeChanges(changes, blockNames).Summary)
}

func TestDescribe_ABlockOnTheStartPageSaysSo(t *testing.T) {
	got := describeChanges([]game.Change{{
		Kind: game.ChangeBlockField, Context: game.ContextStart, BlockID: "s", BlockType: "choice",
	}}, blockNames)

	assert.Equal(t, "Edited a Choice block on the start page", got.Summary)
}

func TestDescribe_ABlockOfAnUnknownTypeIsStillABlock(t *testing.T) {
	got := describeChanges([]game.Change{{
		Kind: game.ChangeBlockAdded, Unit: "bird", UnitTitle: "Pick a bird",
		Context: game.ContextObjectiveProof, BlockID: "x", BlockType: "retired",
	}}, blockNames)

	assert.Equal(t, "Added a block", got.Summary)
}

func TestDescribe_NothingToSay(t *testing.T) {
	got := describeChanges(nil, blockNames)

	assert.Empty(t, got.Summary)
	assert.Equal(t, "The game", got.Name)
	assert.Empty(t, got.Units)
}
