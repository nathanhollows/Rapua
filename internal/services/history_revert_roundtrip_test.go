package services_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// leaf has two blocks per context so they can be reordered.
func leaf(slug, title string) game.ObjectiveDoc {
	return game.ObjectiveDoc{
		Slug: slug, Title: title,
		Proof: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{
			{"type": "free_text", "prompt": "First question for " + title},
			{"type": "free_text", "prompt": "Second question for " + title},
		}},
		Reveal: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{
			{"type": "text", "content": "First thing to read in " + title},
			{"type": "text", "content": "Second thing to read in " + title},
		}},
	}
}

func roundTripStructure() game.ObjectiveDoc {
	return game.ObjectiveDoc{
		Slug: "root", Title: "The zoo trip", Routing: game.RouteStrategyOrdered,
		Children: []game.ObjectiveDoc{
			{
				Slug: "birds", Title: "Birds", Routing: game.RouteStrategyOrdered,
				Children: []game.ObjectiveDoc{leaf("owl", "Owl"), leaf("heron", "Heron"), leaf("emu", "Emu")},
			},
			{
				Slug: "fish", Title: "Fish", Routing: game.RouteStrategyFreeRoam,
				Children: []game.ObjectiveDoc{leaf("trout", "Trout"), leaf("eel", "Eel")},
			},
			leaf("gift-shop", "Gift shop"),
		},
	}
}

func exportBytes(t *testing.T, h *historyHarness) (*game.GameDoc, string) {
	t.Helper()
	doc, _, err := h.export.ExportInstance(context.Background(), h.questID)
	require.NoError(t, err)
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return doc, string(raw)
}

func findNode(doc *game.GameDoc, slug string) *game.ObjectiveDoc {
	var find func(node *game.ObjectiveDoc) *game.ObjectiveDoc
	find = func(node *game.ObjectiveDoc) *game.ObjectiveDoc {
		if node.Slug == slug {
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

// editsToTry draws from rng so a failing seed reproduces.
func editsToTry(rng *rand.Rand) func(doc *game.GameDoc) {
	leaves := []string{"owl", "heron", "emu", "trout", "eel", "gift-shop"}
	leafSlug := leaves[rng.Intn(len(leaves))]
	n := rng.Intn(1000)

	switch rng.Intn(10) {
	case 0:
		return func(doc *game.GameDoc) { findNode(doc, leafSlug).Title = fmt.Sprintf("Renamed %d", n) }
	case 1:
		return func(doc *game.GameDoc) {
			text := fmt.Sprintf("Described %d", n)
			findNode(doc, leafSlug).Description = &text
		}
	case 2:
		return func(doc *game.GameDoc) {
			empty := ""
			findNode(doc, leafSlug).Description = &empty
		}
	case 3:
		return func(doc *game.GameDoc) {
			node := findNode(doc, leafSlug)
			parked := !node.IsDraft()
			node.Draft = &parked
		}
	case 4:
		return func(doc *game.GameDoc) {
			node := findNode(doc, "birds")
			if node.Routing == game.RouteStrategyOrdered {
				node.Routing = game.RouteStrategyFreeRoam
			} else {
				node.Routing = game.RouteStrategyOrdered
			}
		}
	case 5:
		return func(doc *game.GameDoc) {
			kids := findNode(doc, "birds").Children
			a, b := rng.Intn(len(kids)), rng.Intn(len(kids))
			kids[a], kids[b] = kids[b], kids[a]
		}
	case 6:
		return func(doc *game.GameDoc) {
			from, to := findNode(doc, "birds"), findNode(doc, "fish")
			if len(from.Children) < 2 {
				from, to = to, from
			}
			moved := from.Children[len(from.Children)-1]
			from.Children = from.Children[:len(from.Children)-1]
			to.Children = append(to.Children, moved)
		}
	case 7:
		return func(doc *game.GameDoc) {
			findNode(doc, leafSlug).Proof.Blocks[rng.Intn(2)]["prompt"] = fmt.Sprintf("Question %d", n)
		}
	case 8:
		return func(doc *game.GameDoc) {
			blocks := findNode(doc, leafSlug).Reveal.Blocks
			blocks[0], blocks[1] = blocks[1], blocks[0]
		}
	default:
		return func(doc *game.GameDoc) { doc.Settings.ShowLeaderboard = !doc.Settings.ShowLeaderboard }
	}
}

func TestUndo_RoundTripsThroughTheRealImport(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.edit(func(doc *game.GameDoc) { doc.Structure = roundTripStructure() })

	undone, refused := 0, 0
	for seed := int64(1); seed <= 60; seed++ {
		rng := rand.New(rand.NewSource(seed))
		before, beforeBytes := exportBytes(t, h)

		doc, _, err := h.export.ExportInstance(ctx, h.questID)
		require.NoError(t, err)
		editsToTry(rng)(doc)
		if _, importErr := h.imports.ImportUpdate(ctx, h.userID, h.questID, doc); importErr != nil {
			// A random edit can be invalid, leaving nothing to undo.
			refused++
			continue
		}
		after, afterBytes := exportBytes(t, h)
		changes := game.Diff(before, after)
		if len(changes) == 0 {
			continue
		}

		require.True(t, game.Undoable(changes), "seed %d: %+v", seed, changes)
		require.True(t, game.Applies(after, changes), "seed %d", seed)
		reverted, err := game.Revert(after, changes)
		require.NoError(t, err, "seed %d", seed)
		_, err = h.imports.ImportUpdate(ctx, h.userID, h.questID, reverted)
		require.NoError(t, err, "seed %d: undoing %+v", seed, changes)

		_, restored := exportBytes(t, h)
		require.Equal(t, beforeBytes, restored, "seed %d: %+v", seed, changes)
		undone++
		_ = afterBytes
	}

	assert.Greater(t, undone, 30, "the edits were made, not all refused (refused %d)", refused)
}

// Redo is implemented as undoing the undo.
func TestUndo_UndoingTheUndoBringsTheEditBack(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.edit(func(doc *game.GameDoc) { doc.Structure = roundTripStructure() })

	before, _ := exportBytes(t, h)
	h.edit(func(doc *game.GameDoc) {
		text := "A description"
		findNode(doc, "owl").Description = &text
		findNode(doc, "owl").Title = "The great owl"
	})
	after, afterBytes := exportBytes(t, h)

	undo := game.Diff(before, after)
	reverted, err := game.Revert(after, undo)
	require.NoError(t, err)
	_, err = h.imports.ImportUpdate(ctx, h.userID, h.questID, reverted)
	require.NoError(t, err)
	undone, _ := exportBytes(t, h)

	redo := game.Diff(after, undone)
	require.True(t, game.Applies(undone, redo))
	restored, err := game.Revert(undone, redo)
	require.NoError(t, err)
	_, err = h.imports.ImportUpdate(ctx, h.userID, h.questID, restored)
	require.NoError(t, err)

	_, redone := exportBytes(t, h)
	assert.Equal(t, afterBytes, redone)
}

// The import keeps a description it is not told to clear.
func TestUndo_AddingADescriptionIsUndoneByClearingIt(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.edit(func(doc *game.GameDoc) { doc.Structure = roundTripStructure() })
	before, _ := exportBytes(t, h)
	h.edit(func(doc *game.GameDoc) {
		text := "Second bed on the left."
		findNode(doc, "owl").Description = &text
	})
	after, _ := exportBytes(t, h)

	reverted, err := game.Revert(after, game.Diff(before, after))
	require.NoError(t, err)
	_, err = h.imports.ImportUpdate(ctx, h.userID, h.questID, reverted)
	require.NoError(t, err)

	restored, _ := exportBytes(t, h)
	assert.Nil(t, findNode(restored, "owl").Description, "cleared, and so exported as nothing")
}

// Undo relies on the import's lint to refuse a quest that cannot run.
func TestUndo_AnUndoThatBreaksTheQuestIsRefusedAndChangesNothing(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.edit(func(doc *game.GameDoc) { doc.Structure = roundTripStructure() })
	_, original := exportBytes(t, h)

	doc, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	// A stale change could restore blank routing.
	doc.Structure.Children[0].Routing = ""

	_, err = h.imports.ImportUpdate(ctx, h.userID, h.questID, doc)

	require.Error(t, err)
	_, after := exportBytes(t, h)
	assert.Equal(t, original, after)
}
