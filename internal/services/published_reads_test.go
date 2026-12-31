package services_test

import (
	"context"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublishedReads_TeamsSeeNothingUntilPublished(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	preview := context.WithValue(ctx, contextkeys.PreviewKey, true)
	states := repositories.NewBlockStateRepository(rig.dbc)
	blockRepo := repositories.NewPublishedBlockRepository(rig.dbc, states, contextkeys.IsPreview)
	objectiveRepo := repositories.NewPublishedObjectiveRepository(rig.dbc, contextkeys.IsPreview)
	runs := repositories.NewRunRepository(rig.dbc, contextkeys.IsPreview)
	require.NoError(t, rig.schedule.Start(ctx, rig.quest(t)))
	rig.teamPlays(t)
	before, err := rig.published.Get(ctx, rig.questID)
	require.NoError(t, err)
	points := before.Settings.EnablePoints

	welcome, err := blockRepo.FindByOwnerID(ctx, rig.questID)
	require.NoError(t, err)
	require.Len(t, welcome, 1)
	blockID := welcome[0].GetID()

	rig.rename(t, "Harbour at night")
	_, err = rig.dbc.NewDelete().Model((*models.Block)(nil)).Where("id = ?", blockID).Exec(ctx)
	require.NoError(t, err)
	_, err = rig.dbc.NewUpdate().Model((*models.Objective)(nil)).
		Set("title = ?", "Reworded").Where("slug = ?", "pier").Exec(ctx)
	require.NoError(t, err)
	_, err = rig.dbc.NewUpdate().Model((*models.QuestSettings)(nil)).
		Set("enable_points = NOT enable_points").Where("quest_id = ?", rig.questID).Exec(ctx)
	require.NoError(t, err)

	team := func(ctx context.Context) *models.Run {
		run, runErr := runs.GetByCode(ctx, "ABCDEF")
		require.NoError(t, runErr)
		require.NoError(t, runs.LoadQuest(ctx, run))
		return run
	}

	played := team(ctx)
	assert.Equal(t, "Harbour", played.Quest.Name)
	assert.Equal(t, points, played.Quest.Settings.EnablePoints)
	pier, err := objectiveRepo.GetByQuestIDAndSlug(ctx, rig.questID, "pier")
	require.NoError(t, err)
	assert.Equal(t, "Find the pier", pier.Title)
	_, _, err = blockRepo.GetBlockAndStateByBlockIDAndRunCode(ctx, blockID, "ABCDEF", rig.questID)
	require.NoError(t, err, "a team can still answer a block the editor has deleted")
	blocksLeft, _, err := blockRepo.FindBlocksAndStatesByOwnerIDAndRunCode(ctx, rig.questID, "ABCDEF")
	require.NoError(t, err)
	assert.Len(t, blocksLeft, 1)

	admin := services.NewRunService(nil, runs, nil, nil, nil, nil, nil, nil, nil, nil)
	settings, err := admin.PlayedSettings(ctx, rig.questID)
	require.NoError(t, err)
	assert.Equal(t, points, settings.EnablePoints)

	trial := team(preview)
	assert.Equal(t, "Harbour at night", trial.Quest.Name)
	assert.Equal(t, !points, trial.Quest.Settings.EnablePoints)
	pier, err = objectiveRepo.GetByQuestIDAndSlug(preview, rig.questID, "pier")
	require.NoError(t, err)
	assert.Equal(t, "Reworded", pier.Title)
	edited, err := blockRepo.FindByOwnerID(preview, rig.questID)
	require.NoError(t, err)
	assert.Empty(t, edited)
}

// Each read names its table by hand, so each is run once against the copy.
func TestPublishedReads_EveryQueryRunsAgainstTheCopy(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	states := repositories.NewBlockStateRepository(rig.dbc)
	blockRepo := repositories.NewPublishedBlockRepository(rig.dbc, states, contextkeys.IsPreview)
	objectiveRepo := repositories.NewPublishedObjectiveRepository(rig.dbc, contextkeys.IsPreview)

	tree, err := objectiveRepo.FindTreeByQuestID(ctx, rig.questID)
	require.NoError(t, err)
	require.Len(t, tree, 2)
	root, pier := tree[0], tree[1]
	_, err = objectiveRepo.GetByID(ctx, pier.ID)
	require.NoError(t, err)
	_, err = objectiveRepo.FindByIDs(ctx, rig.questID, []string{pier.ID})
	require.NoError(t, err)
	_, err = objectiveRepo.FindByQuestID(ctx, rig.questID)
	require.NoError(t, err)
	_, err = objectiveRepo.FindChildren(ctx, rig.questID, root.ID)
	require.NoError(t, err)
	_, err = objectiveRepo.FindPublishedChildrenCount(ctx, root.ID)
	require.NoError(t, err)

	owners := []string{rig.questID}
	welcome, err := blockRepo.FindByOwnerID(ctx, rig.questID)
	require.NoError(t, err)
	require.Len(t, welcome, 1)
	id, where := welcome[0].GetID(), game.ContextStart
	_, err = blockRepo.GetByID(ctx, id)
	require.NoError(t, err)
	_, err = blockRepo.GetContext(ctx, id)
	require.NoError(t, err)
	_, err = blockRepo.FindModelsByOwnerIDs(ctx, owners)
	require.NoError(t, err)
	_, err = blockRepo.FindByOwnerIDAndContext(ctx, rig.questID, where)
	require.NoError(t, err)
	_, err = blockRepo.FindOwnerIDsWithContext(ctx, owners, where)
	require.NoError(t, err)
	_, err = blockRepo.FindOwnerIDsWithCompletedBlock(ctx, owners, "ABCDEF", where, []string{"text"})
	require.NoError(t, err)
	_, err = blockRepo.AnyOfType(ctx, owners, where, []string{"text"})
	require.NoError(t, err)
	found, _, err := blockRepo.FindBlocksAndStatesByOwnerIDAndRunCodeWithContext(ctx, rig.questID, "ABCDEF", where)
	require.NoError(t, err)
	assert.Len(t, found, 1)
}
