package game_test

import (
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bytesOf normalises empty and absent values, since a revert states what an
// export omits.
func bytesOf(t *testing.T, doc *game.GameDoc) string {
	t.Helper()
	same := clone(t, doc)
	var walk func(node *game.ObjectiveDoc)
	walk = func(node *game.ObjectiveDoc) {
		if node.Description != nil && *node.Description == "" {
			node.Description = nil
		}
		draft, through, secret := node.IsDraft(), node.IsPassThrough(), node.IsSecret()
		node.Draft, node.PassThrough, node.Secret = &draft, &through, &secret
		for i := range node.Children {
			walk(&node.Children[i])
		}
	}
	walk(&same.Structure)
	raw, err := json.Marshal(same)
	require.NoError(t, err)
	return string(raw)
}

func randomMove(rng *rand.Rand, doc *game.GameDoc) {
	targets := []string{"fish", "bird", "mammal"}
	eel := detachEel(doc)
	target := objective(doc, targets[rng.Intn(len(targets))])
	at := rng.Intn(len(target.Children) + 1)
	target.Children = append(target.Children[:at], append([]game.ObjectiveDoc{eel}, target.Children[at:]...)...)
}

func TestRevert_PutsBackExactlyWhatWasThereBefore(t *testing.T) {
	for seed := int64(1); seed <= 400; seed++ {
		rng := rand.New(rand.NewSource(seed))
		before := diffFixture()
		for step := range 1 + rng.Intn(6) {
			after := clone(t, before)
			if rng.Intn(4) == 0 {
				randomMove(rng, after)
			} else {
				randomEdit(rng, step, after)
			}
			changes := game.Diff(before, after)

			require.True(t, game.Undoable(changes), "seed %d step %d: %+v", seed, step, changes)
			require.True(t, game.Applies(after, changes), "seed %d step %d: the result should hold", seed, step)
			reverted, err := game.Revert(after, changes)
			require.NoError(t, err, "seed %d step %d", seed, step)
			require.Equal(t, bytesOf(t, before), bytesOf(t, reverted), "seed %d step %d: %+v", seed, step, changes)

			before = after
		}
	}
}

func TestRevert_AComposedRunPutsBackToBeforeItsFirstEdit(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		docs := []*game.GameDoc{diffFixture()}
		var entries [][]game.Change
		for step := range 2 + rng.Intn(8) {
			next := clone(t, docs[len(docs)-1])
			randomEdit(rng, step, next)
			entries = append(entries, game.Diff(docs[len(docs)-1], next))
			docs = append(docs, next)
		}
		from := rng.Intn(len(entries))
		run := game.ComposeChanges(entries[from:]...)
		current := docs[len(docs)-1]

		require.True(t, game.Applies(current, run), "seed %d", seed)
		reverted, err := game.Revert(current, run)

		require.NoError(t, err, "seed %d", seed)
		require.Equal(t, bytesOf(t, docs[from]), bytesOf(t, reverted), "seed %d from %d", seed, from)
	}
}

func TestRevert_DoesNotTouchTheDocumentItWasGiven(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	objective(after, "bird").Title = "Pick a parrot"
	snapshot := bytesOf(t, after)

	_, err := game.Revert(after, game.Diff(before, after))

	require.NoError(t, err)
	assert.Equal(t, snapshot, bytesOf(t, after))
}

// The import reads an omitted description as "keep what is stored".
func TestRevert_AnEmptyDescriptionIsStatedNotLeftOut(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	described := "Find one bird."
	objective(after, "bird").Description = &described

	reverted, err := game.Revert(after, game.Diff(before, after))

	require.NoError(t, err)
	got := objective(reverted, "bird").Description
	require.NotNil(t, got, "left out, an import would keep the description it was meant to clear")
	assert.Empty(t, *got)
}

func TestRevert_ParkingAndPublishingAreStatedBothWays(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	parked := true
	objective(after, "fish").Draft = &parked

	reverted, err := game.Revert(after, game.Diff(before, after))

	require.NoError(t, err)
	draft := objective(reverted, "fish").Draft
	require.NotNil(t, draft, "stated, so an import cannot read it as no opinion")
	assert.False(t, *draft)
}

func TestRevert_ANewBlockFieldGoesBackToAbsent(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	objective(after, "bird").Proof.Blocks[1]["hint"] = "Look up"

	reverted, err := game.Revert(after, game.Diff(before, after))

	require.NoError(t, err)
	assert.NotContains(t, objective(reverted, "bird").Proof.Blocks[1], "hint")
}

func TestRevert_AMovedObjectGoesBackToItsPlace(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	eel := detachEel(after)
	bird := objective(after, "bird")
	bird.Children = append(bird.Children, eel)

	reverted, err := game.Revert(after, game.Diff(before, after))

	require.NoError(t, err)
	assert.Equal(t, bytesOf(t, before), bytesOf(t, reverted))
}

func TestApplies_IsFalseOnceTheSameThingIsChangedAgain(t *testing.T) {
	before := diffFixture()
	first := clone(t, before)
	objective(first, "bird").Title = "Pick a parrot"
	changes := game.Diff(before, first)
	second := clone(t, first)
	objective(second, "bird").Title = "Pick a heron"

	assert.True(t, game.Applies(first, changes))
	assert.False(t, game.Applies(second, changes), "reversing would throw the later title away")
}

func TestApplies_IsStillTrueWhenSomethingElseChanged(t *testing.T) {
	before := diffFixture()
	first := clone(t, before)
	objective(first, "bird").Title = "Pick a parrot"
	changes := game.Diff(before, first)
	second := clone(t, first)
	description := "Find one."
	objective(second, "bird").Description = &description
	second.Name = "A different name"

	assert.True(t, game.Applies(second, changes))
}

func TestApplies_AMoveNeedsTheRowToBeWhereItWasPut(t *testing.T) {
	before := diffFixture()
	moved := clone(t, before)
	eel := detachEel(moved)
	objective(moved, "bird").Children = append(objective(moved, "bird").Children, eel)
	changes := game.Diff(before, moved)
	movedAgain := clone(t, moved)
	again := detachEel(movedAgain)
	objective(movedAgain, "mammal").Children = append(objective(movedAgain, "mammal").Children, again)

	assert.True(t, game.Applies(moved, changes))
	assert.False(t, game.Applies(movedAgain, changes))
}

func TestApplies_AReorderNeedsTheOrderItLeft(t *testing.T) {
	before := diffFixture()
	reordered := clone(t, before)
	kids := reordered.Structure.Children
	kids[0], kids[1] = kids[1], kids[0]
	changes := game.Diff(before, reordered)
	reorderedAgain := clone(t, reordered)
	kids = reorderedAgain.Structure.Children
	kids[1], kids[2] = kids[2], kids[1]

	assert.True(t, game.Applies(reordered, changes))
	assert.False(t, game.Applies(reorderedAgain, changes))
}

func TestApplies_NamingSomethingThatIsGoneIsNoLongerTrue(t *testing.T) {
	before := diffFixture()
	renamed := clone(t, before)
	objective(renamed, "mammal").Title = "Pick a monkey"
	changes := game.Diff(before, renamed)
	gone := clone(t, renamed)
	gone.Structure.Children = gone.Structure.Children[:2]

	assert.False(t, game.Applies(gone, changes))
	_, err := game.Revert(gone, changes)
	assert.ErrorIs(t, err, game.ErrNothingToRevert)
}

func TestUndoable_AddingAndDeletingAreOffered(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = after.Structure.Children[:2]
	changes := game.Diff(before, after)

	assert.True(t, game.Undoable(changes))
	reverted, err := game.Revert(after, changes)
	require.NoError(t, err)
	assert.Equal(t, bytesOf(t, before), bytesOf(t, reverted))
}

func TestUndoable_ADeletionWithoutASnapshotIsNotOffered(t *testing.T) {
	assert.False(t, game.Undoable([]game.Change{{Kind: game.ChangeObjectiveRemoved, Unit: "owl"}}))
	assert.False(t, game.Undoable([]game.Change{{Kind: game.ChangeBlockRemoved, BlockID: "quiz"}}))
	assert.True(t, game.Undoable([]game.Change{{
		Kind: game.ChangeObjectiveRemoved, Unit: "owl", Snapshot: []byte(`{"id":"owl"}`),
	}}))
}

// JSON changes value types, which must not change what a revert does.
func TestRevert_WorksOnChangesReadBackFromStorage(t *testing.T) {
	for seed := int64(1); seed <= 100; seed++ {
		rng := rand.New(rand.NewSource(seed))
		before := diffFixture()
		after := clone(t, before)
		randomEdit(rng, 0, after)
		randomEdit(rng, 1, after)
		changes := game.Diff(before, after)
		raw, err := json.Marshal(changes)
		require.NoError(t, err)
		var stored []game.Change
		require.NoError(t, json.Unmarshal(raw, &stored))

		require.True(t, game.Applies(after, stored), "seed %d", seed)
		reverted, err := game.Revert(after, stored)

		require.NoError(t, err, "seed %d", seed)
		require.Equal(t, bytesOf(t, before), bytesOf(t, reverted), "seed %d", seed)
	}
}

func TestConflict_ALaterEditToTheSameThingBlocksAnEarlierOne(t *testing.T) {
	title := []game.Change{{Kind: game.ChangeField, Unit: "bird", Field: game.FieldTitle}}
	retitle := []game.Change{{Kind: game.ChangeField, Unit: "bird", Field: game.FieldTitle}}
	describe := []game.Change{{Kind: game.ChangeField, Unit: "bird", Field: game.FieldDescription}}
	other := []game.Change{{Kind: game.ChangeField, Unit: "fish", Field: game.FieldTitle}}

	assert.True(t, game.Conflict(game.Claims(title), game.Touches(retitle)))
	assert.False(t, game.Conflict(game.Claims(title), game.Touches(describe)), "a different field is no reason")
	assert.False(t, game.Conflict(game.Claims(title), game.Touches(other)), "nor is a different objective")
}

func TestConflict_AnythingThatChangesAListBlocksUndoingAReorderOfIt(t *testing.T) {
	reorder := []game.Change{{Kind: game.ChangeSiblingsReordered, Unit: "fish"}}
	moveIn := []game.Change{{Kind: game.ChangeObjectiveMoved, Unit: "owl", FromParent: "bird", ToParent: "fish"}}
	add := []game.Change{{Kind: game.ChangeObjectiveAdded, Unit: "owl", ToParent: "fish"}}
	elsewhere := []game.Change{{Kind: game.ChangeObjectiveAdded, Unit: "owl", ToParent: "bird"}}

	assert.True(t, game.Conflict(game.Claims(reorder), game.Touches(moveIn)))
	assert.True(t, game.Conflict(game.Claims(reorder), game.Touches(add)))
	assert.False(t, game.Conflict(game.Claims(reorder), game.Touches(elsewhere)))
}

func TestConflict_EditingInsideAnAddedObjectiveBlocksUndoingTheAdd(t *testing.T) {
	added := []game.Change{{Kind: game.ChangeObjectiveAdded, Unit: "owl", ToParent: "fish"}}
	rename := []game.Change{{Kind: game.ChangeField, Unit: "owl", Field: game.FieldTitle}}
	block := []game.Change{{Kind: game.ChangeBlockField, Unit: "owl", BlockID: "b", Field: "x"}}
	unrelated := []game.Change{{Kind: game.ChangeField, Unit: "bird", Field: game.FieldTitle}}

	assert.True(t, game.Conflict(game.Claims(added), game.Touches(rename)))
	assert.True(t, game.Conflict(game.Claims(added), game.Touches(block)))
	assert.False(t, game.Conflict(game.Claims(added), game.Touches(unrelated)))
}

func TestConflict_ASettingIsItsOwnThing(t *testing.T) {
	name := []game.Change{{Kind: game.ChangeSetting, Field: game.SettingName}}
	points := []game.Change{{Kind: game.ChangeSetting, Field: game.SettingEnablePoints}}

	assert.True(t, game.Conflict(game.Claims(name), game.Touches(name)))
	assert.False(t, game.Conflict(game.Claims(name), game.Touches(points)))
}

func TestConflict_EachDeletionCanBeUndoneOnItsOwn(t *testing.T) {
	block := func(id string) []game.Change {
		return []game.Change{{
			Kind: game.ChangeBlockRemoved, Unit: "bird", Context: game.ContextObjectiveProof, BlockID: id,
		}}
	}
	row := func(id string) []game.Change {
		return []game.Change{{Kind: game.ChangeObjectiveRemoved, Unit: id, FromParent: "fish"}}
	}

	assert.False(t, game.Conflict(game.Claims(block("a")), game.Touches(block("b"))))
	assert.False(t, game.Conflict(game.Claims(row("trout")), game.Touches(row("eel"))))
}

func TestConflict_ADeletionNeedsSomewhereToComeBackTo(t *testing.T) {
	block := []game.Change{{
		Kind: game.ChangeBlockRemoved, Unit: "bird", Context: game.ContextObjectiveProof, BlockID: "a",
	}}
	child := []game.Change{{Kind: game.ChangeObjectiveRemoved, Unit: "trout", FromParent: "fish"}}
	owner := []game.Change{{Kind: game.ChangeObjectiveRemoved, Unit: "bird"}}
	parent := []game.Change{{Kind: game.ChangeObjectiveRemoved, Unit: "fish"}}

	assert.True(t, game.Conflict(game.Claims(block), game.Touches(owner)))
	assert.True(t, game.Conflict(game.Claims(child), game.Touches(parent)))
}

func tree(children ...game.ObjectiveDoc) *game.GameDoc {
	return &game.GameDoc{Structure: game.ObjectiveDoc{ID: "root", Children: children}}
}

func node(id string, children ...game.ObjectiveDoc) game.ObjectiveDoc {
	return game.ObjectiveDoc{ID: id, Slug: id, Title: id, Children: children}
}

func TestUndoingASection_IsBlockedByRowsPutInsideItSince(t *testing.T) {
	before := tree(node("c"))
	added := tree(node("c"), node("a"))
	add := game.Diff(before, added)

	moved := game.Diff(added, tree(node("a", node("c"))))
	assert.True(t, game.Conflict(game.Claims(add), game.Touches(moved)), "a row dragged in")

	created := game.Diff(added, tree(node("c"), node("a", node("new"))))
	assert.True(t, game.Conflict(game.Claims(add), game.Touches(created)), "a row created in")

	elsewhere := game.Diff(added, tree(node("c", node("new")), node("a")))
	assert.False(t, game.Conflict(game.Claims(add), game.Touches(elsewhere)), "a row created somewhere else")
}

func TestRevertingASection_RefusesToDeleteRowsItHoldsNow(t *testing.T) {
	before := tree(node("c"))
	added := tree(node("c"), node("a"))
	add := game.Diff(before, added)

	_, err := game.Revert(tree(node("a", node("c"))), add)
	require.ErrorIs(t, err, game.ErrNothingToRevert)

	// Rows moved in by the same edit leave first, so that edit stays undoable.
	together := game.Diff(before, tree(node("a", node("c"))))
	reverted, err := game.Revert(tree(node("a", node("c"))), together)
	require.NoError(t, err)
	require.Len(t, reverted.Structure.Children, 1)
	assert.Equal(t, "c", reverted.Structure.Children[0].ID)
}

func TestUndoing_ABlockMovedBetweenProofAndRevealCanBePutBack(t *testing.T) {
	block := game.BlockDoc{"id": "x", "type": "markdown"}
	inProof, inReveal := node("a"), node("a")
	inProof.Proof.Blocks = []game.BlockDoc{block}
	inReveal.Reveal.Blocks = []game.BlockDoc{block}

	changes := game.Diff(tree(inProof), tree(inReveal))
	require.True(t, game.Applies(tree(inReveal), changes))

	reverted, err := game.Revert(tree(inReveal), changes)
	require.NoError(t, err)
	assert.Len(t, reverted.Structure.Children[0].Proof.Blocks, 1)
	assert.Empty(t, reverted.Structure.Children[0].Reveal.Blocks)
}
