package services_test

import (
	"context"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubEvents struct {
	repositories.RunEventRepository

	events []models.RunEvent
}

func (s stubEvents) ListByQuestSince(context.Context, string, time.Time) ([]models.RunEvent, error) {
	return s.events, nil
}

type stubPlayedQuest struct{}

func (stubPlayedQuest) Get(context.Context, string) (*repositories.PublishedQuest, error) {
	return &repositories.PublishedQuest{}, nil
}

func (stubPlayedQuest) Changes(context.Context, string) ([]models.QuestPublication, error) {
	return nil, nil
}

type stubEditor []models.Objective

func (s stubEditor) FindByQuestID(context.Context, string) ([]models.Objective, error) { return s, nil }

func TestFindingsService_PointsAtWhereAnObjectiveIsNow(t *testing.T) {
	svc := services.NewFindingsService(
		stubEvents{}, stubPlayedQuest{}, stubEditor{{ID: "a", Slug: "moved-pier"}},
	)

	got, err := svc.For(context.Background(), "quest", true)

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"a": "moved-pier"}, got.EditorSlugs)
}
