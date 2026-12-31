package players_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/players"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// setupObjectivesHandlerServices wires real NavigationService/RunService against
// an in-memory DB, matching this package's established "real services, no mocks" style.
func setupObjectivesHandlerServices(t *testing.T) (
	*services.NavigationService, *services.RunService, repositories.QuestRepository, *bun.DB, func(),
) {
	t.Helper()
	dbc, cleanup := setupDB(t)

	transactor := db.NewTransactor(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	objectiveContextCompletionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)
	teamRepo := repositories.NewRunRepository(dbc, nil)
	instanceRepo := repositories.NewQuestRepository(dbc)
	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	creditRepo := repositories.NewCreditRepository(dbc)
	runStartLogRepo := repositories.NewRunStartLogRepository(dbc)

	sectionFinishRepo := repositories.NewSectionFinishRepository(dbc)
	creditService := services.NewCreditService(transactor, creditRepo, runStartLogRepo, nil)

	navigationService := services.NewNavigationService(
		transactor,
		objectiveRepo,
		objectiveContextCompletionRepo,
		sectionFinishRepo,
		blockRepo,
		teamRepo,
		repositories.NewRunEventRepository(dbc),
		repositories.NewRunVariableRepository(dbc),
		newTLogger(t),
	)

	runService := services.NewRunService(
		transactor, teamRepo, creditService, blockStateRepo,
		objectiveRepo, objectiveContextCompletionRepo,
		repositories.NewSectionFinishRepository(dbc),
		repositories.NewBlockRepository(dbc, blockStateRepo),
		repositories.NewRunEventRepository(dbc),
		repositories.NewRunVariableRepository(dbc),
	)

	return navigationService, runService, instanceRepo, dbc, cleanup
}

func createTestObjectiveQuest(t *testing.T, dbc *bun.DB, instanceRepo repositories.QuestRepository) (
	*models.Quest, *models.Objective, *models.Run,
) {
	t.Helper()
	ctx := context.Background()

	userID := gofakeit.UUID()
	_, err := dbc.NewInsert().Model(&models.User{ID: userID, Name: gofakeit.Name(), Email: gofakeit.Email()}).Exec(ctx)
	require.NoError(t, err)

	instance := &models.Quest{
		ID:     gofakeit.UUID(),
		Name:   "Test Game",
		UserID: userID,
	}
	err = instanceRepo.Create(ctx, instance)
	require.NoError(t, err)

	settingsRepo := repositories.NewQuestSettingsRepository(dbc)
	err = settingsRepo.Create(ctx, &models.QuestSettings{QuestID: instance.ID})
	require.NoError(t, err)

	root := &models.Objective{
		ID: gofakeit.UUID(), QuestID: instance.ID,
		Title: "Test Game", Slug: "root", Routing: models.RouteStrategyFreeRoam,
	}
	_, err = dbc.NewInsert().Model(root).Exec(ctx)
	require.NoError(t, err)

	objective := &models.Objective{
		ID:       gofakeit.UUID(),
		QuestID:  instance.ID,
		ParentID: root.ID,
		Title:    "Find the key",
		Slug:     "find-the-key",
	}
	_, err = dbc.NewInsert().Model(objective).Exec(ctx)
	require.NoError(t, err)

	team := models.Run{
		ID:      gofakeit.UUID(),
		Code:    strings.ToUpper(gofakeit.Password(false, true, false, false, false, 4)),
		Name:    "Test Team",
		QuestID: instance.ID,
	}
	teamRepo := repositories.NewRunRepository(dbc, nil)
	err = teamRepo.InsertBatch(ctx, []models.Run{team})
	require.NoError(t, err)

	// GetByCode (not the raw struct above) populates team.Quest.ID via its Quest
	// relation, required by LoadQuest's WherePK() the handlers call internally.
	loaded, err := teamRepo.GetByCode(ctx, team.Code)
	require.NoError(t, err)

	return instance, objective, loaded
}

func requestWithRun(target string, team *models.Run) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	ctx := context.WithValue(req.Context(), contextkeys.RunKey, team)
	return req.WithContext(ctx)
}

func TestPlayerHandler_Objectives_RendersNextObjectives(t *testing.T) {
	navigationService, runService, instanceRepo, dbc, cleanup := setupObjectivesHandlerServices(t)
	defer cleanup()

	_, _, team := createTestObjectiveQuest(t, dbc, instanceRepo)

	handler := players.NewTestPlayerHandler(
		players.WithNavigationService(navigationService),
		players.WithRunService(runService),
	)

	w := httptest.NewRecorder()
	handler.Objectives(w, requestWithRun("/objectives", team))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Find the key")
}

// A finished run is shown the finish page where it asked, not redirected to it.
func TestPlayerHandler_Objectives_DrawsTheFinishPageInPlaceWhenAllVisited(t *testing.T) {
	navigationService, runService, instanceRepo, dbc, cleanup := setupObjectivesHandlerServices(t)
	defer cleanup()
	ctx := context.Background()

	_, objective, team := createTestObjectiveQuest(t, dbc, instanceRepo)

	completionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)
	_, err := completionRepo.Insert(ctx, team.Code, objective.ID, game.ContextObjectiveProof)
	require.NoError(t, err)

	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockService := services.NewBlockService(repositories.NewBlockRepository(dbc, blockStateRepo), blockStateRepo)
	handler := players.NewTestPlayerHandler(
		players.WithNavigationService(navigationService),
		players.WithRunService(runService),
		players.WithBlockService(blockService),
	)

	req := requestWithRun("/objectives", team)
	req.Header.Set("Hx-Request", "true")
	w := httptest.NewRecorder()
	handler.Objectives(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Header().Get("Hx-Redirect"), "no full page load")
	assert.Empty(t, w.Header().Get("Location"))
	assert.Equal(t, "/complete", w.Header().Get("Hx-Replace-Url"), "the address still says where they are")
	assert.Contains(t, w.Body.String(), `href="/journal"`, "it is the finish page")
}

// The diary reads the event stream, so a find renders only when the stream
// recorded it, not merely the completion row.
func TestPlayerHandler_Journal_RendersFindsFromTheStream(t *testing.T) {
	navigationService, runService, instanceRepo, dbc, cleanup := setupObjectivesHandlerServices(t)
	defer cleanup()
	ctx := context.Background()

	_, objective, team := createTestObjectiveQuest(t, dbc, instanceRepo)

	completionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)
	_, err := completionRepo.Insert(ctx, team.Code, objective.ID, game.ContextObjectiveProof)
	require.NoError(t, err)

	events := repositories.NewRunEventRepository(dbc)
	require.NoError(t, events.Record(ctx, &models.RunEvent{
		RunCode: team.Code, QuestID: team.QuestID, Type: models.EventRunStarted,
	}))
	completion := &models.RunEvent{
		RunCode: team.Code, QuestID: team.QuestID,
		Type: models.EventObjectiveContextCompleted, ObjectiveID: objective.ID,
	}
	completion.Data, _ = json.Marshal(models.ObjectiveContextCompletedData{
		Context: game.ContextObjectiveProof, Points: 10,
	})
	require.NoError(t, events.Record(ctx, completion))

	handler := players.NewTestPlayerHandler(
		players.WithNavigationService(navigationService),
		players.WithRunService(runService),
	)

	w := httptest.NewRecorder()
	handler.Journal(w, requestWithRun("/journal", team))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Find the key")
	assert.Contains(t, w.Body.String(), "/objective/find-the-key",
		"the find reopens its own page, where the reveal survives")
}

func TestPlayerHandler_Journal_EmptyWhenNothingCompleted(t *testing.T) {
	navigationService, runService, instanceRepo, dbc, cleanup := setupObjectivesHandlerServices(t)
	defer cleanup()

	_, _, team := createTestObjectiveQuest(t, dbc, instanceRepo)

	handler := players.NewTestPlayerHandler(
		players.WithNavigationService(navigationService),
		players.WithRunService(runService),
	)

	w := httptest.NewRecorder()
	handler.Journal(w, requestWithRun("/journal", team))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "Find the key")
	// What the empty state has to do, rather than the words it does it in: say
	// there is nothing, and offer the way to the thing that fills it.
	assert.Contains(t, w.Body.String(), "Nothing here yet")
	assert.Contains(t, w.Body.String(), `href="/objectives"`)
}
