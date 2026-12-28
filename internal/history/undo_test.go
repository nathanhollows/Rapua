package history_test

import (
	"context"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func birdTitle(t *testing.T, h *historyHarness) string {
	t.Helper()
	doc, _ := exportBytes(t, h)
	node := findNode(doc, "pick-a-bird")
	require.NotNil(t, node)
	return node.Title
}

func newestRow(t *testing.T, h *historyHarness) history.Entry {
	t.Helper()
	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	return entries[0]
}

func titleEditTo(title string) func(*game.GameDoc) {
	return func(doc *game.GameDoc) { findNode(doc, "pick-a-bird").Title = title }
}

func TestUndoing_PutsBackWhatTheEditChanged(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))

	result, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)

	require.NoError(t, err)
	assert.Equal(t, "Pick a bird", birdTitle(t, h))
	assert.False(t, result.Redo)
	assert.Equal(t, "Undid: Renamed “Pick a bird” to “Pick a parrot”", result.Summary)
}

func TestUndoing_IsRecordedAsAnEntryThatNamesWhatItUndid(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	edit := newestRow(t, h)

	result, err := h.history.Undo(ctx, h.questID, h.userID, edit.ID)
	require.NoError(t, err)

	logged, err := h.edits.List(ctx, h.questID, 0)
	require.NoError(t, err)
	require.Len(t, logged, 3, "the undo, the edit and where the log begins")
	assert.Equal(t, result.EntryID, logged[0].ID)
	require.NotNil(t, logged[0].Undoes)
	assert.Equal(t, edit.ID, *logged[0].Undoes)

	rows, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	require.Len(t, rows, 2, "the change, with what was done to it, and where the log begins")
	assert.Equal(t, edit.ID, rows[0].ID)
	assert.Equal(t, "undone", rows[0].State)
	assert.True(t, rows[0].Undone)
	assert.Equal(t, result.EntryID, rows[0].ActID, "acting on it is the redo")
	assert.Empty(t, rows[0].Blocked, "and the redo can be done")
}

func TestUndoing_TheUndoIsTheRedo(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	undo, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)
	require.NoError(t, err)

	redo, err := h.history.Undo(ctx, h.questID, h.userID, undo.EntryID)

	require.NoError(t, err)
	assert.True(t, redo.Redo)
	assert.Equal(t, "Pick a parrot", birdTitle(t, h))
	assert.Equal(t, "Redid: Renamed “Pick a bird” to “Pick a parrot”", redo.Summary)

	rows, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	edit := rows[0]
	assert.False(t, edit.Undone, "in force again")
	assert.Equal(t, "redone", edit.State)
	assert.Equal(t, redo.EntryID, edit.ActID, "acting on it undoes the redo")
	assert.Empty(t, edit.Blocked, "and undoable once more")
}

func TestUndoing_UndoingARedoIsAnUndo(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	undo, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)
	require.NoError(t, err)
	redo, err := h.history.Undo(ctx, h.questID, h.userID, undo.EntryID)
	require.NoError(t, err)

	again, err := h.history.Undo(ctx, h.questID, h.userID, redo.EntryID)

	require.NoError(t, err)
	assert.False(t, again.Redo, "it reverses an undo, but what it does is undo the rename")
	assert.Equal(t, "Pick a bird", birdTitle(t, h))
}

func TestUndoing_ABurstGoesBackToBeforeItsFirstEdit(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	for _, title := range []string{"P", "Pi", "Pig", "Pigeon"} {
		h.request(h.userID, titleEditTo(title))
	}
	row := newestRow(t, h)
	require.Equal(t, 4, row.Count())

	_, err := h.history.Undo(ctx, h.questID, h.userID, row.ID)

	require.NoError(t, err)
	assert.Equal(t, "Pick a bird", birdTitle(t, h))
}

func TestUndoing_ChangesNothingElse(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, func(doc *game.GameDoc) { doc.Name = "The aquarium trip" })
	h.request("another", titleEditTo("Pick a parrot"))
	nameEdit := entryNamed(t, h, "Renamed the game to “The aquarium trip”")

	_, err := h.history.Undo(ctx, h.questID, h.userID, nameEdit.ID)

	require.NoError(t, err)
	doc, _ := exportBytes(t, h)
	assert.NotEqual(t, "The aquarium trip", doc.Name, "the name went back")
	assert.Equal(t, "Pick a parrot", findNode(doc, "pick-a-bird").Title, "the later rename was left alone")
}

func entryNamed(t *testing.T, h *historyHarness, summary string) history.Entry {
	t.Helper()
	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.Summary == summary {
			return entry
		}
	}
	require.FailNow(t, "no row says "+summary)
	return history.Entry{}
}

// Undoing would throw the later change away.
func TestUndoing_IsRefusedWhenTheSameThingChangedAgainLater(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	first := newestRow(t, h)
	h.request("another", titleEditTo("Pick a heron"))

	_, err := h.history.Undo(ctx, h.questID, h.userID, first.ID)

	var refused *history.UndoRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "Changed again later. Undo that first.", refused.Reason)
	assert.Equal(t, "Pick a heron", birdTitle(t, h), "nothing was changed")
}

func TestUndoing_TheLaterEditFirstClearsTheWayForTheEarlierOne(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	first := newestRow(t, h)
	h.request("another", titleEditTo("Pick a heron"))

	_, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)
	require.NoError(t, err)
	_, err = h.history.Undo(ctx, h.questID, h.userID, first.ID)

	require.NoError(t, err)
	assert.Equal(t, "Pick a bird", birdTitle(t, h))
}

func TestUndoing_ARowThatIsAlreadyUndoneIsRefused(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	edit := newestRow(t, h)
	_, err := h.history.Undo(ctx, h.questID, h.userID, edit.ID)
	require.NoError(t, err)

	_, err = h.history.Undo(ctx, h.questID, h.userID, edit.ID)

	var refused *history.UndoRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "Already undone.", refused.Reason)
}

func TestUndoing_AnAdditionTakesItAway(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, func(doc *game.GameDoc) {
		doc.Structure.Children = append(doc.Structure.Children, leaf("owl", "Owl"))
	})

	_, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)

	require.NoError(t, err)
	doc, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	for _, child := range doc.Structure.Children {
		assert.NotEqual(t, "owl", child.Slug)
	}
}

// The import deletes by a separate path from the delete button, so it must keep
// progress too.
func TestUndoing_ADeletionMadeByASaveGivesBackTheTeamsProgress(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	doc, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	birdID := findNode(doc, "pick-a-bird").ID
	var blockID string
	require.NoError(t, h.dbc.NewSelect().Model((*models.Block)(nil)).Column("id").
		Where("owner_id = ?", birdID).Limit(1).Scan(ctx, &blockID))
	_, err = h.dbc.NewInsert().Model(&models.Run{
		ID: "run-1", Code: "TEAMAB", Name: "Team A", QuestID: h.questID,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = h.dbc.NewInsert().Model(&models.RunBlockState{
		RunCode: "TEAMAB", BlockID: blockID, QuestID: h.questID, IsComplete: true, PointsAwarded: 5,
	}).Exec(ctx)
	require.NoError(t, err)
	h.request(h.userID, func(doc *game.GameDoc) { doc.Structure.Children = nil })
	kept, err := h.dbc.NewSelect().Model((*models.RunBlockState)(nil)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, kept, "removing content leaves what a team did")

	_, err = h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)

	require.NoError(t, err)
	var state models.RunBlockState
	require.NoError(t, h.dbc.NewSelect().Model(&state).Where("block_id = ?", blockID).Scan(ctx))
	assert.Equal(t, 5, state.PointsAwarded)
}

func TestUndoing_AnyOneOfSeveralDeletedBlocksComesBack(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	proof := func(doc *game.GameDoc) []game.BlockDoc {
		return findNode(doc, "pick-a-bird").Proof.Blocks
	}
	h.request(h.userID, func(doc *game.GameDoc) {
		findNode(doc, "pick-a-bird").Proof.Blocks = []game.BlockDoc{
			{"type": "free_text", "prompt": "One"},
			{"type": "free_text", "prompt": "Two"},
			{"type": "free_text", "prompt": "Three"},
		}
	})
	for range 3 {
		h.request(h.userID, func(doc *game.GameDoc) {
			findNode(doc, "pick-a-bird").Proof.Blocks = proof(doc)[1:]
		})
	}
	rows, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(rows), 3)
	for _, row := range rows[:3] {
		assert.Empty(t, row.Blocked, "each deletion stands on its own")
	}

	_, err = h.history.Undo(ctx, h.questID, h.userID, rows[1].ID)

	require.NoError(t, err)
	doc, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	require.Len(t, proof(doc), 1)
	assert.Equal(t, "Two", proof(doc)[0]["prompt"])

	after, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	assert.Empty(t, after[0].Blocked, "the other deletions can still be undone")
	assert.Empty(t, after[2].Blocked)
}

func TestUndoing_ARowThatIsNotThereIsRefused(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()

	_, err := h.history.Undo(context.Background(), h.questID, h.userID, 987654)

	var refused *history.UndoRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "no longer in the history")
}

// An old value can be invalid once its surroundings have changed.
func TestUndoing_ThatWouldLeaveTheGameUnableToRunIsRefusedAndChangesNothing(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.edit(func(doc *game.GameDoc) {
		doc.Structure = roundTripStructure()
		two := 2
		findNode(doc, "birds").ChildrenMin = &two
	})
	h.request(h.userID, func(doc *game.GameDoc) { findNode(doc, "birds").ChildrenMin = nil })
	clearedMin := newestRow(t, h)
	// Parking two birds is only valid while there is no minimum.
	h.request("another", func(doc *game.GameDoc) {
		parked := true
		findNode(doc, "heron").Draft = &parked
		findNode(doc, "emu").Draft = &parked
	})
	_, beforeBytes := exportBytes(t, h)
	entriesBefore, err := h.edits.List(ctx, h.questID, 0)
	require.NoError(t, err)

	_, err = h.history.Undo(ctx, h.questID, h.userID, clearedMin.ID)

	var refused *history.UndoRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "unable to run")
	_, afterBytes := exportBytes(t, h)
	assert.Equal(t, beforeBytes, afterBytes, "the quest is as it was")
	entriesAfter, err := h.edits.List(ctx, h.questID, 0)
	require.NoError(t, err)
	assert.Len(t, entriesAfter, len(entriesBefore), "and no entry was made")
}

func TestUndoing_RecordsWhatWasNotYetInTheLogFirst(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	edit := newestRow(t, h)
	h.edit(func(doc *game.GameDoc) { doc.Name = "Changed outside the log" })

	_, err := h.history.Undo(ctx, h.questID, h.userID, edit.ID)

	require.NoError(t, err)
	entries, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	summaries := make([]string, 0, len(entries))
	for _, entry := range entries {
		summaries = append(summaries, entry.Summary)
	}
	assert.Contains(t, summaries, "Renamed the game to “Changed outside the log”")
}

func TestUndoing_TheNextEditStillComparesAgainstTheUndoneQuest(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	_, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)
	require.NoError(t, err)

	h.request(h.userID, func(doc *game.GameDoc) { doc.Name = "A new name" })

	row := newestRow(t, h)
	assert.Equal(t, "Renamed the game to “A new name”", row.Summary, "only what this edit did")
	assert.Equal(t, 1, row.Count())
}

func TestOfferUndo_NamesTheRowTheEditJustMade(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	unlock := h.history.Lock(h.questID)
	defer unlock()
	require.NoError(t, h.history.EnsureBaseline(ctx, h.questID, h.userID))
	h.edit(titleEditTo("Pick a parrot"))

	entry, ok := h.history.OfferUndo(ctx, h.questID, h.userID)

	require.True(t, ok)
	row := newestRow(t, h)
	assert.Equal(t, row.ID, entry)
	assert.Equal(t, "Renamed it to “Pick a parrot”", row.Summary)
}

func TestOfferUndo_IsNotMadeWhenTheRequestChangedNothing(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	unlock := h.history.Lock(h.questID)
	defer unlock()

	_, ok := h.history.OfferUndo(ctx, h.questID, h.userID)

	assert.False(t, ok)
}

func TestOfferUndo_IsMadeForAnAddition(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	unlock := h.history.Lock(h.questID)
	defer unlock()
	require.NoError(t, h.history.EnsureBaseline(ctx, h.questID, h.userID))
	h.edit(func(doc *game.GameDoc) {
		doc.Structure.Children = append(doc.Structure.Children, leaf("owl", "Owl"))
	})

	_, ok := h.history.OfferUndo(ctx, h.questID, h.userID)

	assert.True(t, ok)
}

func TestOfferUndo_TheOfferedRowUndoesThatEditAndNothingElse(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, func(doc *game.GameDoc) { doc.Name = "The aquarium trip" })
	unlock := h.history.Lock(h.questID)
	require.NoError(t, h.history.EnsureBaseline(ctx, h.questID, h.userID))
	h.edit(titleEditTo("Pick a parrot"))
	entry, ok := h.history.OfferUndo(ctx, h.questID, h.userID)
	unlock()
	require.True(t, ok)

	_, err := h.history.Undo(ctx, h.questID, h.userID, entry)

	require.NoError(t, err)
	doc, _ := exportBytes(t, h)
	assert.Equal(t, "Pick a bird", findNode(doc, "pick-a-bird").Title)
	assert.Equal(t, "The aquarium trip", doc.Name, "the earlier edit stands")
}

func TestUndoing_ABlockMovedBetweenProofAndRevealIsNotLost(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, func(doc *game.GameDoc) {
		node := findNode(doc, "pick-a-bird")
		node.Proof.Blocks = []game.BlockDoc{{"type": "free_text", "prompt": "Mine"}}
		node.Reveal.Blocks = []game.BlockDoc{{"type": "free_text", "prompt": "Theirs"}}
	})
	idIn := func(blocks []game.BlockDoc, key, want string) string {
		for _, block := range blocks {
			if block[key] == want {
				id, _ := block["id"].(string)
				return id
			}
		}
		return ""
	}
	doc, _ := exportBytes(t, h)
	mineID := idIn(findNode(doc, "pick-a-bird").Proof.Blocks, "prompt", "Mine")
	theirsID := idIn(findNode(doc, "pick-a-bird").Reveal.Blocks, "prompt", "Theirs")
	require.NotEmpty(t, mineID)
	require.NotEmpty(t, theirsID)

	// One block each way: whichever list is walked first, the other still has its block.
	h.request(h.userID, func(doc *game.GameDoc) {
		node := findNode(doc, "pick-a-bird")
		proof, reveal := node.Proof.Blocks, node.Reveal.Blocks
		node.Proof.Blocks, node.Reveal.Blocks = reveal, proof
	})
	// Block edits are not on the quest page's list, only on the objective's.
	own, err := h.history.List(ctx, h.questID, findNode(doc, "pick-a-bird").ID)
	require.NoError(t, err)
	require.NotEmpty(t, own)
	_, err = h.history.Undo(ctx, h.questID, h.userID, own[0].ID)

	require.NoError(t, err)
	after, _ := exportBytes(t, h)
	node := findNode(after, "pick-a-bird")
	assert.Equal(t, mineID, idIn(node.Proof.Blocks, "prompt", "Mine"), "back in proof with its own id")
	assert.Equal(t, theirsID, idIn(node.Reveal.Blocks, "prompt", "Theirs"), "back in reveal with its own id")
}

func TestUndoing_ABlockMovedOutOfADeletedObjectiveGoesBack(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	before, _ := exportBytes(t, h)
	h.request(h.userID, func(doc *game.GameDoc) {
		bird := *findNode(doc, "pick-a-bird")
		doc.Structure.Children = []game.ObjectiveDoc{{Slug: "fern", Title: "Find a fern", Proof: bird.Proof}}
	})
	moved, _ := exportBytes(t, h)
	require.Equal(t, findNode(before, "pick-a-bird").Proof, findNode(moved, "fern").Proof, "same block, same id")

	undo, err := h.history.Undo(ctx, h.questID, h.userID, newestRow(t, h).ID)

	require.NoError(t, err)
	after, _ := exportBytes(t, h)
	assert.Equal(t, before, after)

	_, err = h.history.Undo(ctx, h.questID, h.userID, undo.EntryID)

	require.NoError(t, err)
	redone, _ := exportBytes(t, h)
	assert.Equal(t, moved, redone)
}
