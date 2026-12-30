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

type stubRuns []models.Run

func (s stubRuns) FindAll(context.Context, string) ([]models.Run, error) { return s, nil }

type stubPlayedQuest struct{}

func (stubPlayedQuest) Get(context.Context, string) (*repositories.PublishedQuest, error) {
	return &repositories.PublishedQuest{}, nil
}

func (stubPlayedQuest) Changes(context.Context, string) ([]models.QuestPublication, error) {
	return nil, nil
}

func TestFindingsService_LeavesOutDeletedRuns(t *testing.T) {
	svc := services.NewFindingsService(
		stubEvents{events: []models.RunEvent{viewed("kept", "a", 0), viewed("deleted", "a", 0)}},
		stubRuns{{Code: "kept"}},
		stubPlayedQuest{},
	)

	got, err := svc.For(context.Background(), "quest", true)

	require.NoError(t, err)
	assert.Equal(t, 1, got.Started)
}
