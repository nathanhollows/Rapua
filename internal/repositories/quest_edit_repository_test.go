package repositories_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func questEdit(questID, userID, hash string) *models.QuestEdit {
	return &models.QuestEdit{
		QuestID:   questID,
		UserID:    userID,
		CreatedAt: time.Now().UTC(),
		Hash:      hash,
		Changes:   json.RawMessage(`[]`),
	}
}

func state(questID string, editID int64, hash, doc string) *models.QuestEditState {
	return &models.QuestEditState{QuestID: questID, EditID: editID, Hash: hash, Doc: []byte(doc)}
}

func saveState(t *testing.T, dbc *bun.DB, repo repositories.QuestEditRepository, state *models.QuestEditState) {
	t.Helper()
	tx, err := db.NewTransactor(dbc).BeginTx(context.Background(), nil)
	require.NoError(t, err)
	require.NoError(t, repo.SaveStateTx(context.Background(), tx, state))
	require.NoError(t, tx.Commit())
}

// Every quest begins without state, so its absence is not an error.
func TestQuestEditRepository_AQuestBeginsWithNoState(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	parents := createTestParents(t, dbc)

	recorded, err := repo.State(context.Background(), parents.QuestID)

	require.NoError(t, err)
	assert.Nil(t, recorded)
}

func TestQuestEditRepository_TheStateIsReplacedNotAccumulated(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	parents := createTestParents(t, dbc)

	saveState(t, dbc, repo, state(parents.QuestID, 1, "first", "one"))
	saveState(t, dbc, repo, state(parents.QuestID, 2, "second", "two"))

	recorded, err := repo.State(ctx, parents.QuestID)
	require.NoError(t, err)
	require.NotNil(t, recorded)
	assert.Equal(t, int64(2), recorded.EditID)
	assert.Equal(t, "second", recorded.Hash)
	assert.Equal(t, []byte("two"), recorded.Doc)
	var rows int
	require.NoError(t, dbc.NewRaw(`SELECT count(*) FROM quest_edit_state`).Scan(ctx, &rows))
	assert.Equal(t, 1, rows)
}

func TestQuestEditRepository_OneQuestsStateIsNotAnothers(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	mine := createTestParents(t, dbc)
	theirs := createTestParents(t, dbc)

	saveState(t, dbc, repo, state(mine.QuestID, 1, "mine", "m"))
	saveState(t, dbc, repo, state(theirs.QuestID, 1, "theirs", "t"))

	recorded, err := repo.State(ctx, mine.QuestID)
	require.NoError(t, err)
	assert.Equal(t, "mine", recorded.Hash)
}

// A half write would compare the next edit with a document that contradicts the log.
func TestQuestEditRepository_AnEntryAndItsStateStandOrFallTogether(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	parents := createTestParents(t, dbc)

	tx, err := db.NewTransactor(dbc).BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repo.CreateTx(ctx, tx, questEdit(parents.QuestID, parents.UserID, "a")))
	require.NoError(t, repo.SaveStateTx(ctx, tx, state(parents.QuestID, 1, "a", "x")))
	require.NoError(t, tx.Commit())

	edits, err := repo.List(ctx, parents.QuestID, 0)
	require.NoError(t, err)
	assert.Len(t, edits, 1)
	recorded, err := repo.State(ctx, parents.QuestID)
	require.NoError(t, err)
	assert.NotNil(t, recorded)
}

// Two entries in one clock tick still need an order.
func TestQuestEditRepository_ListIsNewestFirst(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	parents := createTestParents(t, dbc)

	same := time.Now().UTC()
	for _, hash := range []string{"a", "b", "c"} {
		edit := questEdit(parents.QuestID, parents.UserID, hash)
		edit.CreatedAt = same
		require.NoError(t, repo.Create(ctx, edit))
	}

	edits, err := repo.List(ctx, parents.QuestID, 0)

	require.NoError(t, err)
	require.Len(t, edits, 3)
	assert.Equal(t, []string{"c", "b", "a"}, []string{edits[0].Hash, edits[1].Hash, edits[2].Hash})

	limited, err := repo.List(ctx, parents.QuestID, 2)
	require.NoError(t, err)
	assert.Len(t, limited, 2)
}

func TestQuestEditRepository_OneQuestsLogIsNotAnothers(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	mine := createTestParents(t, dbc)
	theirs := createTestParents(t, dbc)

	require.NoError(t, repo.Create(ctx, questEdit(mine.QuestID, mine.UserID, "mine")))
	require.NoError(t, repo.Create(ctx, questEdit(theirs.QuestID, theirs.UserID, "theirs")))

	edits, err := repo.List(ctx, mine.QuestID, 0)
	require.NoError(t, err)
	require.Len(t, edits, 1)
	assert.Equal(t, "mine", edits[0].Hash)
}

func TestQuestEditRepository_AnEntryStandsForOneEditUntilMerged(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	parents := createTestParents(t, dbc)
	require.NoError(t, repo.Create(ctx, questEdit(parents.QuestID, parents.UserID, "a")))

	edits, err := repo.List(ctx, parents.QuestID, 0)

	require.NoError(t, err)
	assert.Equal(t, 1, edits[0].Merged)
}

func TestQuestEditRepository_ConsolidationRewritesAndDeletes(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	parents := createTestParents(t, dbc)
	for _, hash := range []string{"a", "b", "c", "d"} {
		require.NoError(t, repo.Create(ctx, questEdit(parents.QuestID, parents.UserID, hash)))
	}
	before, err := repo.List(ctx, parents.QuestID, 0)
	require.NoError(t, err)
	require.Len(t, before, 4)

	tx, err := db.NewTransactor(dbc).BeginTx(ctx, nil)
	require.NoError(t, err)
	firstAt := before[0].CreatedAt.Add(-time.Hour).Truncate(time.Second)
	merged := before[0]
	merged.Changes = json.RawMessage(`[{"kind":"field"}]`)
	merged.Merged = 7
	merged.FirstAt = firstAt
	merged.Abandoned = true
	merged.Hash = "ignored"
	require.NoError(t, repo.UpdateMergedTx(ctx, tx, &merged))
	require.NoError(t, repo.DeleteTx(ctx, tx, []int64{before[2].ID}))
	require.NoError(t, tx.Commit())

	after, err := repo.List(ctx, parents.QuestID, 0)
	require.NoError(t, err)
	require.Len(t, after, 3)
	assert.Equal(t, 7, after[0].Merged)
	assert.JSONEq(t, `[{"kind":"field"}]`, string(after[0].Changes))
	assert.True(t, firstAt.Equal(after[0].FirstAt), "first_at: got %v", after[0].FirstAt)
	assert.True(t, after[0].Abandoned)
	assert.Equal(t, before[0].Hash, after[0].Hash, "only the merge's own columns are written")
	for _, edit := range after {
		assert.NotEqual(t, before[2].ID, edit.ID)
	}
}

func TestQuestEditRepository_QuestsWithOldEdits(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()
	old := createTestParents(t, dbc)
	fresh := createTestParents(t, dbc)

	aged := questEdit(old.QuestID, old.UserID, "old")
	aged.CreatedAt = time.Now().UTC().Add(-72 * time.Hour)
	require.NoError(t, repo.Create(ctx, aged))
	require.NoError(t, repo.Create(ctx, questEdit(old.QuestID, old.UserID, "new")))
	require.NoError(t, repo.Create(ctx, questEdit(fresh.QuestID, fresh.UserID, "new")))

	ids, err := repo.QuestIDsWithEditsBefore(ctx, time.Now().UTC().Add(-48*time.Hour))

	require.NoError(t, err)
	assert.Equal(t, []string{old.QuestID}, ids, "once, and only the quest with something old")
}

func TestQuestEditRepository_DeletingNothingIsFine(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	repo := repositories.NewQuestEditRepository(dbc)
	ctx := context.Background()

	tx, err := db.NewTransactor(dbc).BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repo.DeleteTx(ctx, tx, nil))
	require.NoError(t, tx.Commit())
}
