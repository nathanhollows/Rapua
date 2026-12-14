package repositories_test

import (
	"context"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type trashRig struct {
	dbc     *bun.DB
	questID string
	blockID string
	upload  string
}

func newTrashRig(t *testing.T) (*trashRig, repositories.UploadsRepository) {
	t.Helper()
	dbc, cleanup := setupDB(t)
	t.Cleanup(cleanup)
	ctx := context.Background()

	_, err := dbc.NewInsert().Model(&models.User{ID: "u", Email: "u@example.com"}).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.Quest{ID: "q", Name: "Quest", UserID: "u"}).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.Run{ID: "r", Code: "ABCDEF", Name: "Team", QuestID: "q"}).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.Block{
		ID: "b", OwnerID: "q", Type: "text", Context: "start", Data: []byte(`{}`),
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.RunBlockState{
		RunCode: "ABCDEF", BlockID: "b", QuestID: "q", IsComplete: true, PointsAwarded: 3,
	}).Exec(ctx)
	require.NoError(t, err)
	uploads := repositories.NewUploadRepository(dbc)
	upload := &models.Upload{OriginalURL: "/static/uploads/a.jpg", BlockID: "b", Storage: "local"}
	require.NoError(t, uploads.Create(ctx, upload))

	return &trashRig{dbc: dbc, questID: "q", blockID: "b", upload: upload.ID}, uploads
}

func (r *trashRig) deleteBlock(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	tx, err := r.dbc.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repositories.NewTrashedStateRepository().StashRunStateTx(ctx, &tx, nil, []string{r.blockID}))
	_, err = tx.NewDelete().Model((*models.Block)(nil)).Where("id = ?", r.blockID).Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
}

func (r *trashRig) trashed(t *testing.T) int {
	t.Helper()
	n, err := r.dbc.NewSelect().Model((*models.TrashedState)(nil)).Count(context.Background())
	require.NoError(t, err)
	return n
}

func TestTrashedState_ADeletedBlocksProgressAndUploadsAreSetAside(t *testing.T) {
	rig, _ := newTrashRig(t)

	rig.deleteBlock(t)

	states, err := rig.dbc.NewSelect().Model((*models.RunBlockState)(nil)).Count(context.Background())
	require.NoError(t, err)
	assert.Zero(t, states, "the delete cascades the live row away")
	assert.Equal(t, 2, rig.trashed(t), "the answer and the upload's link")
}

func TestTrashedState_RestoringGivesBackTheAnswerAndTheUploadsLink(t *testing.T) {
	rig, _ := newTrashRig(t)
	ctx := context.Background()
	rig.deleteBlock(t)
	_, err := rig.dbc.NewInsert().Model(&models.Block{
		ID: "b", OwnerID: "q", Type: "text", Context: "start", Data: []byte(`{}`),
	}).Exec(ctx)
	require.NoError(t, err)

	tx, err := rig.dbc.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repositories.NewTrashedStateRepository().RestoreRunStateTx(ctx, &tx, nil, []string{"b"}))
	require.NoError(t, tx.Commit())

	var state models.RunBlockState
	require.NoError(t, rig.dbc.NewSelect().Model(&state).Where("block_id = ?", "b").Scan(ctx))
	assert.Equal(t, 3, state.PointsAwarded)
	var upload models.Upload
	require.NoError(t, rig.dbc.NewSelect().Model(&upload).Where("id = ?", rig.upload).Scan(ctx))
	assert.Equal(t, "b", upload.BlockID)
	assert.Zero(t, rig.trashed(t))
}

// A newer answer must not be overwritten by the stashed one.
func TestTrashedState_RestoringDoesNotOverwriteWhatTheTeamDidSince(t *testing.T) {
	rig, _ := newTrashRig(t)
	ctx := context.Background()
	rig.deleteBlock(t)
	_, err := rig.dbc.NewInsert().Model(&models.Block{
		ID: "b", OwnerID: "q", Type: "text", Context: "start", Data: []byte(`{}`),
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = rig.dbc.NewInsert().Model(&models.RunBlockState{
		RunCode: "ABCDEF", BlockID: "b", QuestID: "q", PointsAwarded: 9,
	}).Exec(ctx)
	require.NoError(t, err)

	tx, err := rig.dbc.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repositories.NewTrashedStateRepository().RestoreRunStateTx(ctx, &tx, nil, []string{"b"}))
	require.NoError(t, tx.Commit())

	var state models.RunBlockState
	require.NoError(t, rig.dbc.NewSelect().Model(&state).Where("block_id = ?", "b").Scan(ctx))
	assert.Equal(t, 9, state.PointsAwarded)
}

func TestTrashedState_ADeletedTeamTakesItsSetAsideAnswersWithIt(t *testing.T) {
	rig, _ := newTrashRig(t)
	rig.deleteBlock(t)

	_, err := rig.dbc.NewDelete().Model((*models.Run)(nil)).Where("code = ?", "ABCDEF").Exec(context.Background())
	require.NoError(t, err)

	assert.Equal(t, 1, rig.trashed(t), "only the upload's link, which belongs to no team")
}

// The orphan cleanup must not take an upload an undo could still bring back,
// however long ago its block was deleted.
func TestTrashedState_ASetAsideUploadIsNotAnOrphan(t *testing.T) {
	rig, uploads := newTrashRig(t)
	rig.deleteBlock(t)
	_, err := rig.dbc.NewUpdate().Model((*models.TrashedState)(nil)).
		Set("trashed_at = ?", time.Now().AddDate(-2, 0, 0)).
		Where("1 = 1").Exec(context.Background())
	require.NoError(t, err)

	orphans, err := uploads.GetOrphanedUploads(context.Background())

	require.NoError(t, err)
	assert.Empty(t, orphans)
	assert.Equal(t, 2, rig.trashed(t), "the team's answer and the upload's link are both kept")
}

func TestTrashedState_ADeletedQuestTakesItsSetAsideUploadLinksWithIt(t *testing.T) {
	rig, _ := newTrashRig(t)
	rig.deleteBlock(t)

	_, err := rig.dbc.NewDelete().Model((*models.Quest)(nil)).Where("id = ?", rig.questID).
		Exec(context.Background())
	require.NoError(t, err)

	assert.Zero(t, rig.trashed(t))
}
