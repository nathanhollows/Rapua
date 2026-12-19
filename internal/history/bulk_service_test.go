package history_test

import (
	"context"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// apply mirrors what an API apply does: record what a human left unrecorded,
// then make the change and record it as a bulk change.
func (h *historyHarness) apply(change func(doc *game.GameDoc)) *models.QuestEdit {
	h.t.Helper()
	ctx := context.Background()
	unlock := h.history.Lock(h.questID)
	defer unlock()
	_, err := h.history.Record(ctx, h.questID, h.userID)
	require.NoError(h.t, err)
	h.edit(change)
	edit, err := h.history.RecordAs(ctx, h.questID, h.userID, "Claude", "Birds are easier to find")
	require.NoError(h.t, err)
	return edit
}

func describeBird(text string) func(*game.GameDoc) {
	return func(doc *game.GameDoc) { doc.Structure.Children[0].Description = &text }
}

func TestBulk_AnUnrecordedHumanEditIsNotSweptIn(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	require.True(t, h.request(h.userID, renameBird()))
	h.edit(renameBirdTo("Pick a heron"))

	edit := h.apply(describeBird("Look up"))

	require.NotNil(t, edit)
	assert.Equal(t, "Claude", edit.Via)
	rows, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	require.Len(t, rows, 3, "origin, the stacked renames and the bulk change")
	assert.Equal(t, "Bulk change via Claude", rows[0].Name)
	assert.Equal(t, "1 objective edited", rows[0].Summary)
	assert.Equal(t, "Bulk change via “Claude”: 1 objective edited", rows[0].Sentence)
	assert.Equal(t, "Birds are easier to find", rows[0].Note)
	assert.Empty(t, rows[1].Note)
	assert.False(t, rows[0].Origin, "only a note without changes marks where the log begins")
	assert.Equal(t, "Renamed it to “Pick a heron”", rows[1].Summary, "the human's edit has its own row")
	assert.Len(t, rows[0].Edits, 1, "nothing of the human's is in the bulk change")
}

func TestBulk_ApplyingNothingRecordsNothing(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	require.True(t, h.request(h.userID, renameBird()))

	assert.Nil(t, h.apply(func(*game.GameDoc) {}))
}

func TestBulk_NeverStacksWithTheSameAuthorsEdits(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	require.True(t, h.request(h.userID, describeBird("a")))
	h.apply(describeBird("b"))
	require.True(t, h.request(h.userID, describeBird("c")))

	rows, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	require.Len(t, rows, 4, "three edits to one field within seconds, one of them bulk, stay apart")
	for i := range rows {
		assert.Equal(t, 1, rows[i].Count())
	}
}

func TestBulk_AnObjectivesPageSendsYouToTheGamesHistory(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	require.True(t, h.request(h.userID, renameBird()))
	h.apply(describeBird("Look up"))
	birdID := h.objectiveID("pick-a-bird")

	own, err := h.history.ObjectivePage(context.Background(), h.questID, birdID)
	require.NoError(t, err)
	require.NotEmpty(t, own)
	assert.Equal(t, "Part of a bulk change via Claude. Undo it from the game's history.", own[0].Blocked)

	quest, err := h.history.QuestPage(context.Background(), h.questID)
	require.NoError(t, err)
	require.NotEmpty(t, quest)
	assert.Equal(t, "Bulk change via Claude", quest[0].Name, "a description edit is listed on the quest page when bulk")
	assert.Empty(t, quest[0].Blocked)
}

func TestBulk_UndoesWhole(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	require.True(t, h.request(h.userID, renameBird()))
	edit := h.apply(func(doc *game.GameDoc) {
		doc.Structure.Children[0].Title = "Pick a heron"
		text := "Look up"
		doc.Structure.Children[0].Description = &text
	})

	_, err := h.history.Undo(context.Background(), h.questID, h.userID, edit.ID)
	require.NoError(t, err)

	doc, _, err := h.export.ExportInstance(context.Background(), h.questID)
	require.NoError(t, err)
	assert.Equal(t, "Pick a parrot", doc.Structure.Children[0].Title)
	assert.Empty(t, deref(doc.Structure.Children[0].Description))
}

func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func (h *historyHarness) objectiveID(slug string) string {
	h.t.Helper()
	doc, _, err := h.export.ExportInstance(context.Background(), h.questID)
	require.NoError(h.t, err)
	for i := range doc.Structure.Children {
		if doc.Structure.Children[i].Slug == slug {
			return doc.Structure.Children[i].ID
		}
	}
	h.t.Fatalf("no objective %q", slug)
	return ""
}
