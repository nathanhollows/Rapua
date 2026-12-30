package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type publishRig struct {
	dbc       *bun.DB
	svc       *services.PublishService
	schedule  *services.GameScheduleService
	quests    repositories.QuestRepository
	published *repositories.PublishedQuestRepository
	questID   string
	publish   func(ctx context.Context, questID, userID, reason string) error
}

// Publish stands between the schedule and the publisher, so a test can break it.
func (r *publishRig) Publish(ctx context.Context, questID, userID, reason string) error {
	return r.publish(ctx, questID, userID, reason)
}

func newPublishRig(t *testing.T) *publishRig {
	t.Helper()
	importer, quests, settings, objectives, blockRepo, dbc, cleanup := setupImportService(t)
	t.Cleanup(cleanup)
	ctx := context.Background()

	_, err := dbc.NewInsert().Model(&models.User{ID: "owner", Email: "o@example.com"}).Exec(ctx)
	require.NoError(t, err)
	doc := minimalValidDoc("Harbour")
	doc.Start = []game.BlockDoc{{"type": "text", "content": "Welcome"}}
	doc.Structure.Children = []game.ObjectiveDoc{{
		Slug: "pier", Title: "Find the pier", Routing: game.RouteStrategyOrdered,
	}}
	created, err := importer.ImportCreate(ctx, "owner", doc)
	require.NoError(t, err)

	rig := &publishRig{
		dbc: dbc, quests: quests, questID: created.QuestID,
		published: repositories.NewPublishedQuestRepository(dbc),
	}
	rig.svc = services.NewPublishService(
		rig.published, quests,
		services.NewExportService(quests, settings, objectives, blockRepo),
		db.NewTransactor(dbc), func(string) func() { return func() {} }, slog.Default(),
	)
	rig.publish = rig.svc.Publish
	rig.schedule = services.NewGameScheduleService(quests, rig)
	return rig
}

func (r *publishRig) quest(t *testing.T) *models.Quest {
	t.Helper()
	quest, err := r.quests.GetByID(context.Background(), r.questID)
	require.NoError(t, err)
	return quest
}

func (r *publishRig) rename(t *testing.T, name string) {
	t.Helper()
	_, err := r.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("name = ?", name).Where("id = ?", r.questID).Exec(context.Background())
	require.NoError(t, err)
}

func (r *publishRig) publishedName(t *testing.T) string {
	t.Helper()
	published, err := r.published.Get(context.Background(), r.questID)
	require.NoError(t, err)
	require.NotNil(t, published)
	return published.Name
}

func (r *publishRig) entries(t *testing.T) []models.QuestPublication {
	t.Helper()
	var entries []models.QuestPublication
	require.NoError(t, r.dbc.NewSelect().Model(&entries).Order("id").Scan(context.Background()))
	return entries
}

func (r *publishRig) teamPlays(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	_, err := r.dbc.NewInsert().Model(&models.Run{ID: "run", Code: "ABCDEF", QuestID: r.questID}).Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, repositories.NewRunEventRepository(r.dbc).Record(ctx, &models.RunEvent{
		QuestID: r.questID, RunCode: "ABCDEF", Type: models.EventRunJoined, CreatedAt: time.Now().UTC(),
	}))
}

func TestPublish_ACreatedQuestAlreadyHasACopy(t *testing.T) {
	rig := newPublishRig(t)

	published, err := rig.published.Get(context.Background(), rig.questID)

	require.NoError(t, err)
	require.NotNil(t, published)
	assert.Equal(t, "Harbour", published.Name)
	assert.NotEmpty(t, published.Objectives)
	assert.Len(t, published.Blocks, 1)
	pending, err := rig.svc.Pending(context.Background(), rig.questID)
	require.NoError(t, err)
	assert.Empty(t, pending, "the copy matches the quest")
}

func TestPublish_AnOpenQuestWaitsToBePublished(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	require.NoError(t, rig.schedule.Start(ctx, rig.quest(t)))
	rig.rename(t, "Harbour at night")

	rig.svc.AfterEdit(ctx, rig.questID, "owner")

	assert.Equal(t, "Harbour", rig.publishedName(t))
	pending, err := rig.svc.Pending(ctx, rig.questID)
	require.NoError(t, err)
	assert.Len(t, pending, 1)

	require.NoError(t, rig.svc.Publish(ctx, rig.questID, "owner", "Renamed for the evening"))

	assert.Equal(t, "Harbour at night", rig.publishedName(t))
	entries := rig.entries(t)
	require.Len(t, entries, 2)
	assert.Equal(t, "Renamed for the evening", entries[1].Reason)
	assert.True(t, entries[1].Open)
}

func TestPublish_OpeningAQuestPublishesWhatWasWaiting(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	rig.rename(t, "Changed while closed")

	require.NoError(t, rig.schedule.Start(ctx, rig.quest(t)))

	assert.Equal(t, "Changed while closed", rig.publishedName(t))
}

// The new times close the quest to teams, and nothing runs when it reopens.
func TestPublish_MovingAnOpenQuestToLaterPublishesWhatWasWaiting(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	require.NoError(t, rig.schedule.Start(ctx, rig.quest(t)))
	rig.rename(t, "Harbour at night")

	require.NoError(t, rig.schedule.ScheduleGame(ctx, rig.quest(t), time.Now().Add(time.Hour), time.Time{}))

	assert.Equal(t, "Harbour at night", rig.publishedName(t))
}

func TestPublish_AFailedPublishLeavesTheQuestShut(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	rig.publish = func(context.Context, string, string, string) error {
		return errors.New("disk full")
	}

	require.Error(t, rig.schedule.Start(ctx, rig.quest(t)))
	require.Error(t, rig.schedule.ScheduleGame(ctx, rig.quest(t), time.Now().Add(time.Hour), time.Time{}))

	assert.True(t, rig.quest(t).StartTime.IsZero())
}

// The list an owner read is the only thing their click may publish.
func TestPublish_RefusesEditsTheOwnerHasNotRead(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	require.NoError(t, rig.schedule.Start(ctx, rig.quest(t)))
	rig.rename(t, "Seen")
	waiting, err := rig.svc.Waiting(ctx, rig.questID)
	require.NoError(t, err)
	require.Equal(t, 1, waiting.Count)
	rig.rename(t, "Not seen")

	err = rig.svc.PublishSeen(ctx, rig.questID, "owner", "", waiting.Seen)

	require.ErrorIs(t, err, services.ErrChangedSince)
	assert.Equal(t, "Harbour", rig.publishedName(t))

	waiting, err = rig.svc.Waiting(ctx, rig.questID)
	require.NoError(t, err)
	require.NoError(t, rig.svc.PublishSeen(ctx, rig.questID, "owner", "", waiting.Seen))
	assert.Equal(t, "Not seen", rig.publishedName(t))
}

// An entry says what teams saw, so later edits must not rewrite it.
func TestPublish_EditsFoldTogetherUntilATeamPlays(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	for _, name := range []string{"One", "Two"} {
		rig.rename(t, name)
		rig.svc.AfterEdit(ctx, rig.questID, "owner")
	}
	require.Len(t, rig.entries(t), 1)

	rig.teamPlays(t)
	rig.rename(t, "Three")
	rig.svc.AfterEdit(ctx, rig.questID, "owner")

	assert.Len(t, rig.entries(t), 2)
	assert.Equal(t, "Three", rig.publishedName(t))
}

func TestPublish_RecordsWhichObjectivesChanged(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	var objective models.Objective
	require.NoError(t, rig.dbc.NewSelect().Model(&objective).
		Where("quest_id = ? AND slug = ?", rig.questID, "pier").Scan(ctx))
	rig.svc.AfterEdit(ctx, rig.questID, "owner")
	rig.teamPlays(t)
	_, err := rig.dbc.NewUpdate().Model((*models.Objective)(nil)).
		Set("title = ?", "Reworded").Where("id = ?", objective.ID).Exec(ctx)
	require.NoError(t, err)

	rig.svc.AfterEdit(ctx, rig.questID, "owner")

	entries := rig.entries(t)
	var changed []string
	require.NoError(t, json.Unmarshal(entries[len(entries)-1].Changed, &changed))
	assert.Equal(t, []string{objective.ID}, changed)
}

// The published tables are copied column by column, so a migration that changes
// one of a pair and not the other would break publishing.
func TestPublish_PublishedTablesHaveTheEditorsColumns(t *testing.T) {
	rig := newPublishRig(t)
	names := func(table string) []string {
		var got []string
		require.NoError(t, rig.dbc.NewRaw("SELECT name FROM pragma_table_info(?)", table).
			Scan(context.Background(), &got))
		return got
	}
	assert.ElementsMatch(t, names("objectives"), names("published_objectives"))
	assert.ElementsMatch(t, append(names("blocks"), "quest_id"), names("published_blocks"))
	assert.ElementsMatch(t, append(names("quest_settings"), "name"), names("published_settings"))
}

func TestPublish_DeletingAQuestTakesItsCopy(t *testing.T) {
	rig := newPublishRig(t)
	ctx := context.Background()
	rig.svc.AfterEdit(ctx, rig.questID, "owner")

	_, err := rig.dbc.NewDelete().Model((*models.Quest)(nil)).Where("id = ?", rig.questID).Exec(ctx)

	require.NoError(t, err)
	for _, table := range []string{
		"published_objectives", "published_blocks", "published_settings", "quest_publications",
	} {
		n, err := rig.dbc.NewSelect().Table(table).Count(ctx)
		require.NoError(t, err)
		assert.Zero(t, n, table)
	}
}
