package services //nolint:testpackage // judge is unexported.

import (
	"fmt"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var rowsStart = time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)

func row(id int64, minutes int, changes ...game.Change) HistoryEntry {
	return HistoryEntry{
		ID: id, IDs: []int64{id}, Merged: 1, At: rowsStart.Add(time.Duration(minutes) * time.Minute),
		net: changes, Summary: fmt.Sprintf("edit %d", id),
	}
}

func undoOf(entry HistoryEntry, target int64) HistoryEntry {
	entry.Undoes = &target
	return entry
}

func setField(unit, field string) game.Change {
	return game.Change{Kind: game.ChangeField, Unit: unit, UnitTitle: unit, Field: field}
}

// judged takes rows oldest first and reverses them for judge.
func judged(rows ...HistoryEntry) []HistoryEntry {
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	judge(rows)
	return rows
}

func byID(rows []HistoryEntry, id int64) HistoryEntry {
	for i := range rows {
		if rows[i].ID == id {
			return rows[i]
		}
	}
	return HistoryEntry{}
}

func TestJudge_AnUntouchedEditCanBeUndone(t *testing.T) {
	rows := judged(row(1, 0, setField("bird", "title")))

	assert.Empty(t, rows[0].Blocked)
	assert.False(t, rows[0].Undone)
}

func TestJudge_AnEditToTheSameThingLaterBlocksIt(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		row(2, 5, setField("bird", "title")),
	)

	first := byID(rows, 1)
	assert.Equal(t, ReasonChangedAgain, first.Blocked)
	assert.Equal(t, rowsStart.Add(5*time.Minute), first.BlockedAt)
	assert.Empty(t, byID(rows, 2).Blocked, "the later one is in the clear")
}

func TestJudge_TheNamedLaterEditIsTheNearestOne(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		row(2, 5, setField("bird", "title")),
		row(3, 9, setField("bird", "title")),
	)

	assert.Equal(t, rowsStart.Add(5*time.Minute), byID(rows, 1).BlockedAt)
	assert.Equal(t, rowsStart.Add(9*time.Minute), byID(rows, 2).BlockedAt)
}

func TestJudge_AnEditToSomethingElseDoesNotBlock(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		row(2, 5, setField("bird", "description")),
		row(3, 6, setField("fish", "title")),
	)

	assert.Empty(t, byID(rows, 1).Blocked)
}

func TestJudge_AnUndoneEditIsSaidToBeAndItsUndoCanBeRedone(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
	)

	original, undo := byID(rows, 1), byID(rows, 2)
	assert.True(t, original.Undone)
	assert.Equal(t, reasonUndone, original.Blocked)
	assert.Empty(t, undo.Blocked, "undoing the undo is a redo")
	assert.Equal(t, "Undid: edit 1", undo.Summary)
}

// An undo and its target cancel, so they block nothing earlier.
func TestJudge_AnUndoneEditAndItsUndoDoNotBlockWhatCameBefore(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		row(2, 5, setField("bird", "title")),
		undoOf(row(3, 9, setField("bird", "title")), 2),
	)

	assert.Empty(t, byID(rows, 1).Blocked)
}

func TestJudge_ARedoPutsTheOriginalBackInForce(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
		undoOf(row(3, 9, setField("bird", "title")), 2),
	)

	original, undo, redo := byID(rows, 1), byID(rows, 2), byID(rows, 3)
	assert.False(t, original.Undone, "in force again")
	assert.Empty(t, original.Blocked, "and not blocked by the pair above it")
	assert.True(t, undo.Undone)
	assert.Empty(t, redo.Blocked)
	assert.Equal(t, "Redid: edit 1", redo.Summary)
}

func TestJudge_UndoingTheRedoIsAnUndoAgain(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
		undoOf(row(3, 9, setField("bird", "title")), 2),
		undoOf(row(4, 12, setField("bird", "title")), 3),
	)

	assert.Equal(t, "Undid: edit 1", byID(rows, 4).Summary)
	assert.True(t, byID(rows, 3).Undone)
	assert.False(t, byID(rows, 2).Undone, "its redo was itself undone")
	assert.True(t, byID(rows, 1).Undone, "so the original is undone again")
}

func TestJudge_AnUndoOfSomethingNoLongerListedStillReads(t *testing.T) {
	rows := judged(undoOf(row(5, 0, setField("bird", "title")), 1))

	assert.Equal(t, "Undid an earlier change", rows[0].Summary)
}

func TestJudge_ReasonsARowCannotBeUndone(t *testing.T) {
	origin := row(1, 0)
	origin.Origin = true
	opaque := row(2, 1)
	opaque.Opaque = true
	nothing := row(3, 2)
	deletedEarlier := row(4, 3, game.Change{Kind: game.ChangeObjectiveRemoved, Unit: "owl"})

	rows := judged(origin, opaque, nothing, deletedEarlier)

	assert.Equal(t, reasonOrigin, byID(rows, 1).Blocked)
	assert.Equal(t, reasonOpaque, byID(rows, 2).Blocked)
	assert.Equal(t, reasonNothing, byID(rows, 3).Blocked, "a burst that came to nothing")
	assert.Equal(t, reasonNoSnapshot, byID(rows, 4).Blocked, "recorded before deletions were kept")
}

func TestJudge_AnythingAddedToAListBlocksUndoingItsReorder(t *testing.T) {
	rows := judged(
		row(1, 0, game.Change{Kind: game.ChangeSiblingsReordered, Unit: "fish"}),
		row(2, 5, game.Change{Kind: game.ChangeObjectiveAdded, Unit: "owl", ToParent: "fish"}),
	)

	assert.Equal(t, ReasonChangedAgain, byID(rows, 1).Blocked)
}

func TestJudge_ARenameIsNotBlockedByAnEditToAnotherFieldOfTheSameObjective(t *testing.T) {
	rows := judged(
		row(1, 0, setField("bird", "title")),
		row(2, 5, game.Change{Kind: game.ChangeBlockField, Unit: "bird", BlockID: "quiz", Field: "question"}),
	)

	require.Empty(t, byID(rows, 1).Blocked)
}

func TestVoidPairs_OnlyCancelsWhatIsStillThere(t *testing.T) {
	rows := []HistoryEntry{undoOf(row(9, 0), 1)}
	index := map[int64]*HistoryEntry{9: &rows[0]}

	voided := voidPairs(rows, index)

	assert.True(t, voided[9])
	assert.True(t, voided[1], "even when the original has scrolled out of the list")
}

// folded takes rows oldest first.
func folded(rows ...HistoryEntry) []HistoryEntry {
	return fold(judged(rows...))
}

func TestFold_ALogWithNoUndosIsUntouched(t *testing.T) {
	rows := folded(row(1, 0, setField("bird", "title")), row(2, 5, setField("fish", "title")))

	require.Len(t, rows, 2)
	for _, r := range rows {
		assert.Empty(t, r.State)
		assert.Equal(t, r.ID, r.ActID, "a change acts on itself")
	}
}

func TestFold_AnUndoIsTheStateOfTheChangeNotARow(t *testing.T) {
	rows := folded(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
	)

	require.Len(t, rows, 1)
	assert.Equal(t, int64(1), rows[0].ID)
	assert.Equal(t, stateUndone, rows[0].State)
	assert.True(t, rows[0].Undone)
	assert.Equal(t, rowsStart.Add(5*time.Minute), rows[0].StateAt, "when it was undone")
	assert.Equal(t, int64(2), rows[0].ActID, "acting on it is the redo")
	assert.Equal(t, "edit 1", rows[0].Summary, "and it still says what the change was")
	assert.Empty(t, rows[0].Blocked, "the redo can be done")
}

func TestFold_ARedoPutsTheChangeBackInForceAndOffersTheUndo(t *testing.T) {
	rows := folded(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
		undoOf(row(3, 9, setField("bird", "title")), 2),
	)

	require.Len(t, rows, 1)
	assert.Equal(t, stateRedone, rows[0].State)
	assert.False(t, rows[0].Undone)
	assert.Equal(t, rowsStart.Add(9*time.Minute), rows[0].StateAt, "when it was redone")
	assert.Equal(t, int64(3), rows[0].ActID, "acting on it undoes the redo")
}

func TestFold_TheStateFollowsTheLatestThingDone(t *testing.T) {
	rows := folded(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
		undoOf(row(3, 9, setField("bird", "title")), 2),
		undoOf(row(4, 12, setField("bird", "title")), 3),
	)

	require.Len(t, rows, 1)
	assert.Equal(t, stateUndone, rows[0].State, "undone, redone, undone again")
	assert.Equal(t, int64(4), rows[0].ActID)
}

func TestFold_TheChangeIsBlockedWhenWhatItWouldDoIsNot(t *testing.T) {
	rows := folded(
		row(1, 0, setField("bird", "title")),
		undoOf(row(2, 5, setField("bird", "title")), 1),
		row(3, 9, setField("bird", "title")),
	)

	require.Len(t, rows, 2)
	undone := rows[1]
	assert.Equal(t, stateUndone, undone.State)
	assert.Equal(t, ReasonChangedAgain, undone.Blocked, "the redo would throw the later title away")
	assert.Equal(t, rowsStart.Add(9*time.Minute), undone.BlockedAt)
}

func TestFold_PreviewsWhatClickingWouldDo(t *testing.T) {
	undo := undoOf(row(2, 5, setField("bird", "title")), 1)
	undo.Preview = Preview{Lines: []string{"the redo"}}
	original := row(1, 0, setField("bird", "title"))
	original.Preview = Preview{Lines: []string{"the undo"}}

	rows := folded(original, undo)

	assert.Equal(t, []string{"the redo"}, rows[0].Preview.Lines)
}

func TestFold_AnUndoWhoseOriginalIsGoneStaysARow(t *testing.T) {
	rows := folded(undoOf(row(9, 0, setField("bird", "title")), 1))

	require.Len(t, rows, 1)
	assert.Equal(t, int64(9), rows[0].ID)
	assert.Equal(t, "Undid an earlier change", rows[0].Summary)
}

func TestFold_KeepsEveryOtherRowAndItsOrder(t *testing.T) {
	rows := folded(
		row(1, 0, setField("bird", "title")),
		row(2, 5, setField("fish", "title")),
		undoOf(row(3, 9, setField("bird", "title")), 1),
		row(4, 12, setField("mammal", "title")),
	)

	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	assert.Equal(t, []int64{4, 2, 1}, ids, "newest first, with the undo gone from among them")
}

func TestQuestLevel_LeavesOutWhatOnlyChangesInsideAnObjective(t *testing.T) {
	block := game.Change{Kind: game.ChangeBlockField, Unit: "a", UnitTitle: "a"}
	moved := game.Change{Kind: game.ChangeObjectiveMoved, Unit: "a", UnitTitle: "a"}
	rows := []HistoryEntry{
		row(4, 4, setField("a", game.FieldTitle)),
		row(3, 3, setField("a", game.FieldDescription)),
		row(2, 2, block, moved),
		row(1, 1, block),
		{ID: 0, Origin: true},
	}

	kept := questLevel(rows)

	ids := make([]int64, 0, len(kept))
	for i := range kept {
		ids = append(ids, kept[i].ID)
	}
	assert.Equal(t, []int64{4, 2, 0}, ids, "a title and a mixed change stay, the description and the block edit go")
}

func TestQuestLevel_SaysWhereToLookWhenAHiddenEditHoldsARowUp(t *testing.T) {
	rows := judged(
		row(1, 1, setField("a", game.FieldDescription), setField("a", game.FieldTitle)),
		row(2, 2, setField("a", game.FieldDescription)),
	)

	kept := questLevel(rows)

	for i := range kept {
		if kept[i].ID == 1 {
			assert.Equal(t, ReasonChangedInside, kept[i].Blocked)
		}
	}
}

func TestObjectiveLevel_LeavesOutReorderingWhatIsInsideIt(t *testing.T) {
	reorder := game.Change{Kind: game.ChangeSiblingsReordered, Unit: "a", UnitTitle: "a"}
	rows := []HistoryEntry{
		row(4, 4, setField("a", game.FieldTitle)),
		row(3, 3, reorder),
		row(2, 2, reorder, setField("a", game.FieldDescription)),
		{ID: 0, Origin: true},
	}

	kept := objectiveLevel(rows, "a")

	ids := make([]int64, 0, len(kept))
	for i := range kept {
		ids = append(ids, kept[i].ID)
	}
	assert.Equal(t, []int64{4, 2, 0}, ids, "only the quest page shows the order, so a bare reorder goes")
}

func TestObjectiveLevel_SaysWhereToLookWhenAHiddenReorderHoldsARowUp(t *testing.T) {
	reorder := game.Change{Kind: game.ChangeSiblingsReordered, Unit: "a", UnitTitle: "a"}
	rows := judged(
		row(1, 1, reorder, setField("a", game.FieldTitle)),
		row(2, 2, reorder),
	)

	kept := objectiveLevel(rows, "a")

	require.Len(t, kept, 1)
	assert.Equal(t, ReasonChangedOnQuest, kept[0].Blocked)
}
