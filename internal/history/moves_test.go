package history //nolint:testpackage // The wording is unexported.

import (
	"encoding/json"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// walk is a game with two stops. The first has a quiz and two alerts to move.
func walk() *game.GameDoc {
	alert := func(id string) game.BlockDoc {
		return game.BlockDoc{"id": id, "type": "alert", "content": "Mind the step"}
	}
	return &game.GameDoc{
		Name: "Walk",
		Structure: game.ObjectiveDoc{ID: "root", Slug: "root", Children: []game.ObjectiveDoc{
			{
				ID:    "pier",
				Slug:  "pier",
				Title: "Pier",
				Proof: game.ObjectiveContextDoc{
					Blocks: []game.BlockDoc{{"id": "q", "type": "choice", "prompt": "Old"}},
				},
				Reveal: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{alert("a"), alert("b")}},
			},
			{ID: "dock", Slug: "dock", Title: "Dock"},
		}},
	}
}

func TestDescribe_BlocksMovedAreNotRemovedAndAdded(t *testing.T) {
	for name, tc := range map[string]struct {
		edits   []game.Edit
		summary string
		changes []string
		undo    []string
	}{
		"to the other list": {
			[]game.Edit{{Op: game.EditMove, Target: "q", Into: "pier", List: "reveal"}},
			"1 block moved",
			[]string{"Moved a Choice block from the proof to the reveal on “Pier”"},
			[]string{"The Choice block moves back to the proof"},
		},
		"several, to another stop": {
			[]game.Edit{
				{Op: game.EditMove, Target: "a", Into: "dock", List: "reveal"},
				{Op: game.EditMove, Target: "b", Into: "dock", List: "reveal"},
			},
			"2 blocks moved",
			[]string{"Moved 2 Alert blocks from “Pier” to “Dock”"},
			[]string{"2 Alert blocks move back to “Pier”"},
		},
		"changed on the way": {
			[]game.Edit{
				{Op: game.EditMove, Target: "q", Into: "dock", List: "proof"},
				{Op: game.EditSet, Target: "q", Fields: map[string]any{"prompt": "New"}},
			},
			"1 block moved, 1 block edited",
			[]string{"Moved and edited a Choice block from “Pier” to “Dock”"},
			[]string{"The Choice block moves back to “Pier”, as it was before"},
		},
		"into a stop made in the same change": {
			[]game.Edit{
				{Op: game.EditAdd, After: "dock", Objective: map[string]any{"slug": "new", "title": "New"}},
				{Op: game.EditMove, Target: "q", Into: "new", List: "proof"},
			},
			"1 objective added, 1 block moved",
			[]string{"Added “New”", "Moved a Choice block from “Pier” to “New”"},
			[]string{"“New” is removed", "The Choice block moves back to “Pier”"},
		},
		"out of a stop that goes": {
			[]game.Edit{
				{Op: game.EditMove, Target: "q", Into: "dock", List: "proof"},
				{Op: game.EditRemove, Target: "pier"},
			},
			"1 objective removed, 1 block moved",
			[]string{"Deleted “Pier”", "Moved a Choice block from “Pier” to “Dock”"},
			[]string{"“Pier” comes back at the top level", "The Choice block moves back to “Pier”"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			after := walk()
			require.NoError(t, game.ApplyEdits(after, tc.edits))
			// A new objective has no id until it is stored.
			for i := range after.Structure.Children {
				if after.Structure.Children[i].ID == "" {
					after.Structure.Children[i].ID = "made"
				}
			}
			changes := stored(t, game.Diff(walk(), after)...)

			summary, lines := (&Service{}).Describe(changes)
			assert.Equal(t, tc.summary, summary)
			assert.ElementsMatch(t, tc.changes, lines)
			assert.ElementsMatch(t, tc.undo, previewOf(changes, blockNames).Lines)
		})
	}
}

func TestDescribe_BlocksAlikeAreCounted(t *testing.T) {
	var changes []game.Change
	for _, id := range []string{"a", "b", "c", "d"} {
		changes = append(changes, game.Change{
			Kind: game.ChangeBlockAdded, Unit: "pier", UnitTitle: "Pier", BlockID: id, BlockType: "alert",
			Context: game.ContextObjectiveReveal,
		})
	}
	for _, field := range []string{"prompt", "points"} {
		changes = append(changes, game.Change{
			Kind: game.ChangeBlockField, Unit: "pier", UnitTitle: "Pier", BlockID: "q", BlockType: "choice",
			Field: field, Context: game.ContextObjectiveProof,
		})
	}
	_, lines := (&Service{}).Describe(changes)
	assert.Equal(t, []string{"Added 4 Alert blocks to “Pier”", "Edited a Choice block on “Pier”"}, lines,
		"two fields of one block are one block")
}

// Each stop's own page shows half of the move, and should still call it one.
func TestDescribe_HalfAMoveIsStillAMove(t *testing.T) {
	after := walk()
	require.NoError(
		t,
		game.ApplyEdits(after, []game.Edit{{Op: game.EditMove, Target: "q", Into: "dock", List: "proof"}}),
	)
	changes := game.Diff(walk(), after)
	for _, stop := range []string{"pier", "dock"} {
		got := describePart(changesOf(changes, stop), changes, blockNames)
		assert.Equal(t, "Moved a Choice block from “Pier” to “Dock”", got.Summary, stop)
	}
}

// Repeated moves of one block share a row, which has to say where it ended up.
func TestDescribe_AStackOfMovesIsItsNetMove(t *testing.T) {
	steps := func(lists ...string) []game.Change {
		var runs [][]game.Change
		doc := walk()
		for _, list := range lists {
			next := walk()
			raw, err := json.Marshal(doc)
			require.NoError(t, err)
			*next = game.GameDoc{}
			require.NoError(t, json.Unmarshal(raw, next))
			require.NoError(t, game.ApplyEdits(next, []game.Edit{
				{Op: game.EditMove, Target: "q", Into: "pier", List: list},
			}))
			runs = append(runs, game.Diff(doc, next))
			doc = next
		}
		return game.ComposeChanges(runs...)
	}

	back := steps("reveal", "proof")
	assert.Equal(t, "Moved a Choice block away and back, on “Pier”", describeChanges(back, blockNames).Sentence)
	assert.Equal(t, []string{"The Choice block stays in the proof"}, previewOf(back, blockNames).Lines)

	on := steps("reveal", "proof", "reveal")
	assert.Equal(t, "Moved a Choice block from the proof to the reveal on “Pier”",
		describeChanges(on, blockNames).Sentence)
	assert.Equal(t, []string{"The Choice block moves back to the proof"}, previewOf(on, blockNames).Lines)
}
