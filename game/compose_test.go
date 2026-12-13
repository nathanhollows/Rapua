package game_test

import (
	"fmt"
	"math/rand"
	"sort"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func titleEdit(from, to string) []game.Change {
	return []game.Change{{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: to, Field: game.FieldTitle, Before: from, After: to,
	}}
}

func TestCompose_TypingIsTheFirstBeforeAndTheLastAfter(t *testing.T) {
	got := game.ComposeChanges(
		titleEdit("Pick a bird", "Pick a b"),
		titleEdit("Pick a b", "Pick a bi"),
		titleEdit("Pick a bi", "Pick a bird, please"),
	)

	require.Len(t, got, 1)
	assert.Equal(t, "Pick a bird", got[0].Before)
	assert.Equal(t, "Pick a bird, please", got[0].After)
	assert.Equal(t, "Pick a bird, please", got[0].UnitTitle, "the latest name")
}

func TestCompose_WhatEndedWhereItBeganIsDropped(t *testing.T) {
	got := game.ComposeChanges(
		titleEdit("Pick a bird", "Pick a parrot"),
		titleEdit("Pick a parrot", "Pick a bird"),
	)

	assert.Empty(t, got)
}

func TestCompose_DifferentFieldsAreKeptApart(t *testing.T) {
	got := game.ComposeChanges(
		titleEdit("a", "b"),
		[]game.Change{{Kind: game.ChangeField, Unit: "bird", Field: game.FieldDescription, Before: "", After: "x"}},
		titleEdit("b", "c"),
	)

	require.Len(t, got, 2)
	assert.Equal(t, game.FieldTitle, got[0].Field, "in the order each was first touched")
	assert.Equal(t, game.FieldDescription, got[1].Field)
}

func TestCompose_AMovedRowEndsWhereItWasLastDropped(t *testing.T) {
	at := func(n int) *int { return &n }
	move := func(from string, fromAt int, to string, toAt int) []game.Change {
		return []game.Change{{
			Kind: game.ChangeObjectiveMoved, Unit: "owl",
			FromParent: from, FromParentTitle: from, FromIndex: at(fromAt),
			ToParent: to, ToParentTitle: to, ToIndex: at(toAt),
		}}
	}

	there := game.ComposeChanges(move("fish", 0, "bird", 0), move("bird", 0, "heron", 0))
	back := game.ComposeChanges(move("fish", 0, "bird", 0), move("bird", 0, "fish", 0))
	elsewhere := game.ComposeChanges(move("fish", 0, "bird", 0), move("bird", 0, "fish", 2))

	require.Len(t, there, 1)
	assert.Equal(t, "fish", there[0].FromParent)
	assert.Equal(t, "heron", there[0].ToParent)
	assert.Empty(t, back)
	assert.Len(t, elsewhere, 1, "back in the same parent but at another position is still a move")
}

func TestCompose_AddsAndRemovesAreNeverFolded(t *testing.T) {
	added := game.Change{Kind: game.ChangeObjectiveAdded, Unit: "owl"}
	removed := game.Change{Kind: game.ChangeObjectiveRemoved, Unit: "owl"}

	got := game.ComposeChanges([]game.Change{added}, []game.Change{removed})

	assert.Equal(t, []game.Change{added, removed}, got)
}

func TestCompose_NothingIsNothing(t *testing.T) {
	assert.Empty(t, game.ComposeChanges())
	assert.Empty(t, game.ComposeChanges(nil, nil))
}

func TestCompose_DoesNotChangeWhatItWasGiven(t *testing.T) {
	first := titleEdit("a", "b")
	second := titleEdit("b", "c")

	game.ComposeChanges(first, second)

	assert.Equal(t, "b", first[0].After)
}

// canonical sorts because Diff and ComposeChanges list changes in different orders.
func canonical(changes []game.Change) []game.Change {
	out := append([]game.Change{}, changes...)
	sort.Slice(out, func(i, j int) bool {
		return sortKey(&out[i]) < sortKey(&out[j])
	})
	return out
}

func sortKey(change *game.Change) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s", change.Kind, change.Unit, change.Field, change.BlockID, change.Context)
}

// randomEdit never adds or removes, as bursts that do are not composed.
func randomEdit(rng *rand.Rand, step int, doc *game.GameDoc) {
	bird := objective(doc, "bird")
	switch rng.Intn(7) {
	case 0:
		bird.Title = fmt.Sprintf("Title %d", rng.Intn(3))
	case 1:
		description := fmt.Sprintf("Description %d", rng.Intn(3))
		bird.Description = &description
	case 2:
		bird.Proof.Blocks[0]["question"] = fmt.Sprintf("Question %d", rng.Intn(3))
	case 3:
		bird.Proof.Blocks[0]["points"] = float64(rng.Intn(3))
	case 4:
		draft := rng.Intn(2) == 0
		objective(doc, "fish").Draft = &draft
	case 5:
		kids := doc.Structure.Children
		a, b := rng.Intn(len(kids)), rng.Intn(len(kids))
		kids[a], kids[b] = kids[b], kids[a]
	case 6:
		blocks := bird.Proof.Blocks
		blocks[0], blocks[1] = blocks[1], blocks[0]
	}
	_ = step
}

// Merging old entries must not change what the log says happened.
func TestCompose_EqualsDiffingTheEndsOfTheRun(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		docs := []*game.GameDoc{diffFixture()}
		var entries [][]game.Change
		for step := range 2 + rng.Intn(12) {
			next := clone(t, docs[len(docs)-1])
			randomEdit(rng, step, next)
			entries = append(entries, game.Diff(docs[len(docs)-1], next))
			docs = append(docs, next)
		}

		from := rng.Intn(len(entries))
		to := from + rng.Intn(len(entries)-from)
		want := canonical(game.Diff(docs[from], docs[to+1]))
		got := canonical(game.ComposeChanges(entries[from : to+1]...))

		require.Equal(t, want, got, "seed %d, entries %d to %d", seed, from, to)
	}
}

func TestCompose_EqualsDiffingTheEndsOfARowDraggedAbout(t *testing.T) {
	parents := []string{"fish", "bird", "mammal"}
	for seed := int64(1); seed <= 100; seed++ {
		rng := rand.New(rand.NewSource(seed))
		docs := []*game.GameDoc{diffFixture()}
		var entries [][]game.Change
		for range 2 + rng.Intn(8) {
			next := clone(t, docs[len(docs)-1])
			eel := detachEel(next)
			target := objective(next, parents[rng.Intn(len(parents))])
			target.Children = append(target.Children, eel)
			entries = append(entries, game.Diff(docs[len(docs)-1], next))
			docs = append(docs, next)
		}

		got := canonical(game.ComposeChanges(entries...))
		want := canonical(game.Diff(docs[0], docs[len(docs)-1]))

		require.Equal(t, want, got, "seed %d", seed)
	}
}

func detachEel(doc *game.GameDoc) game.ObjectiveDoc {
	const id = "eel"
	var take func(node *game.ObjectiveDoc) (game.ObjectiveDoc, bool)
	take = func(node *game.ObjectiveDoc) (game.ObjectiveDoc, bool) {
		for i := range node.Children {
			if node.Children[i].ID == id {
				found := node.Children[i]
				node.Children = append(node.Children[:i], node.Children[i+1:]...)
				return found, true
			}
			if found, ok := take(&node.Children[i]); ok {
				return found, true
			}
		}
		return game.ObjectiveDoc{}, false
	}
	found, _ := take(&doc.Structure)
	return found
}

func TestACompletedRoundTrip_IsDroppedOnlyWhenTheRowLandedWhereItStarted(t *testing.T) {
	start := tree(node("s", node("x"), node("y")), node("o"))
	away := tree(node("s", node("y")), node("o", node("x")))
	same := tree(node("s", node("x"), node("y")), node("o"))
	other := tree(node("s", node("y"), node("x")), node("o"))

	assert.Empty(t, game.ComposeChanges(game.Diff(start, away), game.Diff(away, same)))
	assert.Len(t, game.ComposeChanges(game.Diff(start, away), game.Diff(away, other)), 1)
}
