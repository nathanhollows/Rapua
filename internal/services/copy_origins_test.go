package services_test

import (
	"context"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDuplication_RecordsWhereACopyCameFrom(t *testing.T) {
	svc, _, quests, settings, objectives, _, dbc, cleanup := setupDuplicationService(t)
	defer cleanup()
	ctx := context.Background()
	origins := repositories.NewCopyOriginRepository(dbc)

	user := &models.User{ID: "owner"}
	insertTestUser(t, dbc, user.ID)
	first := &models.Quest{Name: "Trail", UserID: user.ID}
	require.NoError(t, quests.Create(ctx, first))
	require.NoError(t, settings.Create(ctx, &models.QuestSettings{QuestID: first.ID}))
	root := &models.Objective{ID: "root", QuestID: first.ID, Title: "Root", Slug: "root"}
	_, err := dbc.NewInsert().Model(root).Exec(ctx)
	require.NoError(t, err)
	for _, owner := range []string{root.ID, first.ID} {
		block := &models.Block{ID: "block-" + owner, OwnerID: owner, Type: "text", Context: game.ContextStart}
		_, err = dbc.NewInsert().Model(block).Exec(ctx)
		require.NoError(t, err)
	}

	second, err := svc.DuplicateQuest(ctx, user, first.ID, "Second")
	require.NoError(t, err)
	third, err := svc.DuplicateQuest(ctx, user, second.ID, "Third")
	require.NoError(t, err)

	byKind := func(questID string) map[string][]string {
		rows, listErr := origins.ByQuest(ctx, questID)
		require.NoError(t, listErr)
		found := map[string][]string{}
		for _, row := range rows {
			found[row.Kind] = append(found[row.Kind], row.OriginID)
		}
		return found
	}

	got := byKind(third.ID)
	assert.Equal(t, []string{second.ID}, got[models.CopyOfQuest], "a quest points at its source")
	assert.Equal(t, []string{root.ID}, got[models.CopyOfObjective], "content points at the first original")
	assert.ElementsMatch(t, []string{"block-root", "block-" + first.ID}, got[models.CopyOfBlock])

	copied, err := objectives.FindTreeByQuestID(ctx, third.ID)
	require.NoError(t, err)
	rows, err := origins.ByQuest(ctx, third.ID)
	require.NoError(t, err)
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	assert.Contains(t, ids, copied[0].ID)
	assert.Empty(t, byKind(first.ID), "an original has no record")
}
