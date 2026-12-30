package services_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// Test fixture base time for deterministic timestamps.
const baseTime = "2024-01-15T10:00:00Z"

func setupRunsService(t *testing.T) (services.RunService, *bun.DB, func()) {
	t.Helper()
	dbc, cleanup := setupDB(t)
	transactor := db.NewTransactor(dbc)

	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	teamRepo := repositories.NewRunRepository(dbc, nil)
	creditRepo := repositories.NewCreditRepository(dbc)
	runStartLogRepo := repositories.NewRunStartLogRepository(dbc)
	creditService := services.NewCreditService(transactor, creditRepo, runStartLogRepo, nil)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	objectiveContextCompletionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)
	runService := services.NewRunService(
		transactor,
		teamRepo,
		creditService,
		blockStateRepo,
		objectiveRepo,
		objectiveContextCompletionRepo,
		repositories.NewSectionFinishRepository(dbc),
		repositories.NewBlockRepository(dbc, blockStateRepo),
		repositories.NewRunEventRepository(dbc),
		repositories.NewRunVariableRepository(dbc),
	)

	return *runService, dbc, cleanup
}

// getBaseTime returns a fixed time for deterministic testing.
func getBaseTime() time.Time {
	t, _ := time.Parse(time.RFC3339, baseTime)
	return t
}

// New codes are six capitals from the alphabet without look-alike letters.
func TestRunService_NewCodesAreSixUnconfusingLetters(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()

	p := createTestParents(t, dbc)
	teams, err := runService.AddTeams(context.Background(), p.QuestID, 50)
	require.NoError(t, err)

	for _, team := range teams {
		assert.Regexp(t, `^[ABCDEFGHJKLMNPRSTUVWXYZ]{6}$`, team.Code)
	}
}

// A code is found however it was written, and a run made when codes had four
// letters still answers to its own.
func TestRunService_FindsACodeHoweverItIsWritten(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()
	ctx := context.Background()

	p := createTestParents(t, dbc)
	teams, err := runService.AddTeams(ctx, p.QuestID, 1)
	require.NoError(t, err)
	code := teams[0].Code
	shown := code[:3] + "-" + code[3:]

	for name, typed := range map[string]string{
		"as stored":   code,
		"with break":  shown,
		"lower case":  strings.ToLower(shown),
		"with spaces": " " + code[:3] + " " + code[3:] + " ",
	} {
		found, findErr := runService.GetRunByCode(ctx, typed)
		require.NoError(t, findErr, name)
		assert.Equal(t, code, found.Code, name)
	}

	_, err = dbc.NewUpdate().Model((*models.Run)(nil)).Set("code = ?", "WXYZ").Where("code = ?", code).Exec(ctx)
	require.NoError(t, err)
	old, err := runService.GetRunByCode(ctx, "wxyz")
	require.NoError(t, err)
	assert.Equal(t, "WXYZ", old.Code, "a four-letter code from before still works")
}

func TestRunService_AddTeams(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()

	// Create FK-valid instances for each test case
	mkInstance := func() string {
		p := createTestParents(t, dbc)
		return p.QuestID
	}

	tests := []struct {
		name      string
		questID   string
		count     int
		wantCount int
		wantErr   bool
	}{
		{
			name:      "add teams successfully",
			questID:   mkInstance(),
			count:     3,
			wantCount: 3,
			wantErr:   false,
		},
		{
			name:      "add single team",
			questID:   mkInstance(),
			count:     1,
			wantCount: 1,
			wantErr:   false,
		},
		{
			name:      "add many teams",
			questID:   mkInstance(),
			count:     10,
			wantCount: 10,
			wantErr:   false,
		},
		{
			name:      "zero count should create no teams",
			questID:   mkInstance(),
			count:     0,
			wantCount: 0,
			wantErr:   false,
		},
		{
			name:      "negative count should create no teams",
			questID:   mkInstance(),
			count:     -1,
			wantCount: 0,
			wantErr:   false,
		},
		{
			name:      "empty instance ID fails with FK constraint",
			questID:   "",
			count:     3,
			wantCount: 0,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := runService.AddTeams(context.Background(), tt.questID, tt.count)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Len(t, result, tt.wantCount)

			// Verify each team has proper values
			for _, team := range result {
				assert.NotEmpty(t, team.Code, "team code should not be empty")
				assert.Equal(t, tt.questID, team.QuestID, "instance ID should match")
			}
		})
	}
}

func TestRunService_FindAll(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()

	// Create FK-valid instances for each test case
	mkInstance := func() string {
		p := createTestParents(t, dbc)
		return p.QuestID
	}

	tests := []struct {
		name      string
		setupRuns int
		questID   string
		wantCount int
		wantErr   bool
	}{
		{
			name:      "find all teams for instance",
			setupRuns: 5,
			questID:   mkInstance(),
			wantCount: 5,
			wantErr:   false,
		},
		{
			name:      "find no teams for empty instance",
			setupRuns: 0,
			questID:   mkInstance(),
			wantCount: 0,
			wantErr:   false,
		},
		{
			name:      "find teams with special characters in instance ID",
			setupRuns: 3,
			questID:   mkInstance(),
			wantCount: 3,
			wantErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Setup: Create teams for this instance
			if tt.setupRuns > 0 {
				teams, err := runService.AddTeams(context.Background(), tt.questID, tt.setupRuns)
				require.NoError(t, err)
				require.Len(t, teams, tt.setupRuns, "setup should create expected number of teams")
			}

			// Test: Find all teams
			result, err := runService.FindAll(context.Background(), tt.questID)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Len(t, result, tt.wantCount)

			// Verify all teams belong to correct instance
			for _, team := range result {
				assert.Equal(t, tt.questID, team.QuestID)
			}
		})
	}
}

func TestRunService_FindTeamByCode(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()

	t.Run("find existing team by code", func(t *testing.T) {
		p := createTestParents(t, dbc)
		questID := p.QuestID
		teams, err := runService.AddTeams(context.Background(), questID, 1)
		require.NoError(t, err)
		require.Len(t, teams, 1)

		team, err := runService.GetRunByCode(context.Background(), teams[0].Code)
		require.NoError(t, err)
		assert.Equal(t, teams[0].Code, team.Code)
		assert.Equal(t, questID, team.QuestID)
	})

	t.Run("return error for non-existent code", func(t *testing.T) {
		nonExistentCode := gofakeit.LetterN(6)

		team, err := runService.GetRunByCode(context.Background(), nonExistentCode)
		require.Error(t, err, "should return error for non-existent code")
		assert.Nil(t, team, "team should be nil when not found")
	})

	t.Run("return error for empty code", func(t *testing.T) {
		team, err := runService.GetRunByCode(context.Background(), "")
		require.Error(t, err, "should return error for empty code")
		assert.Nil(t, team, "team should be nil for empty code")
	})

	t.Run("find correct team among multiple teams", func(t *testing.T) {
		p := createTestParents(t, dbc)
		questID := p.QuestID
		teams, err := runService.AddTeams(context.Background(), questID, 5)
		require.NoError(t, err)
		require.Len(t, teams, 5)

		// Test finding each team
		for _, expectedTeam := range teams {
			foundRun, err := runService.GetRunByCode(context.Background(), expectedTeam.Code)
			require.NoError(t, err)
			assert.Equal(t, expectedTeam.Code, foundRun.Code)
			assert.Equal(t, expectedTeam.QuestID, foundRun.QuestID)
		}
	})
}

func TestRunService_GetIncompleteObjectives(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()
	ctx := context.Background()

	parents := createTestParents(t, dbc)

	transactor := db.NewTransactor(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	objectiveService := services.NewObjectiveService(transactor, objectiveRepo)
	completionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)

	obj1, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Find the key")
	require.NoError(t, err)
	obj2, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Open the door")
	require.NoError(t, err)

	teams, err := runService.AddTeams(ctx, parents.QuestID, 1)
	require.NoError(t, err)
	require.Len(t, teams, 1)
	runCode := teams[0].Code

	t.Run("no completions yet: all objectives incomplete", func(t *testing.T) {
		incomplete, err := runService.GetIncompleteObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)
		assert.Len(t, incomplete, 2)
	})

	t.Run("one objective completed: only the other remains", func(t *testing.T) {
		_, err := completionRepo.Insert(ctx, runCode, obj1.ID, game.ContextObjectiveProof)
		require.NoError(t, err)

		incomplete, err := runService.GetIncompleteObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)
		require.Len(t, incomplete, 1)
		assert.Equal(t, obj2.ID, incomplete[0].ID)
	})

	t.Run("a cleared proof is what marks an objective complete", func(t *testing.T) {
		// Its own objective, not obj1/obj2: this subtest must hold on its own,
		// independent of whether the earlier subtests ran or what they left behind.
		obj3, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Escape the room")
		require.NoError(t, err)

		_, err = completionRepo.Insert(ctx, runCode, obj3.ID, game.ContextObjectiveProof)
		require.NoError(t, err)

		incomplete, err := runService.GetIncompleteObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)

		ids := make([]string, len(incomplete))
		for i, o := range incomplete {
			ids[i] = o.ID
		}
		assert.NotContains(t, ids, obj3.ID,
			"the proof is the gate, and clearing it is what the frontier counts too")
	})
}

func TestRunService_GetCompletedObjectives(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()
	ctx := context.Background()

	parents := createTestParents(t, dbc)

	transactor := db.NewTransactor(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	objectiveService := services.NewObjectiveService(transactor, objectiveRepo)
	completionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)

	obj1, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Find the key")
	require.NoError(t, err)
	obj2, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Open the door")
	require.NoError(t, err)

	teams, err := runService.AddTeams(ctx, parents.QuestID, 1)
	require.NoError(t, err)
	require.Len(t, teams, 1)
	runCode := teams[0].Code

	t.Run("no completions yet: nothing completed", func(t *testing.T) {
		completed, err := runService.GetCompletedObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)
		assert.Empty(t, completed)
	})

	t.Run("one objective completed: only it is returned", func(t *testing.T) {
		_, err := completionRepo.Insert(ctx, runCode, obj1.ID, game.ContextObjectiveProof)
		require.NoError(t, err)

		completed, err := runService.GetCompletedObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)
		require.Len(t, completed, 1)
		assert.Equal(t, obj1.ID, completed[0].ID)
	})

	t.Run("a cleared proof counts as completed", func(t *testing.T) {
		obj3, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Escape the room")
		require.NoError(t, err)

		_, err = completionRepo.Insert(ctx, runCode, obj3.ID, game.ContextObjectiveProof)
		require.NoError(t, err)

		completed, err := runService.GetCompletedObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)

		ids := make([]string, len(completed))
		for i, o := range completed {
			ids[i] = o.ID
		}
		assert.Contains(t, ids, obj3.ID,
			"the journal records what a team cleared, which is the proof")
	})

	t.Run("second objective completed: all cleared ones are returned", func(t *testing.T) {
		_, err := completionRepo.Insert(ctx, runCode, obj2.ID, game.ContextObjectiveProof)
		require.NoError(t, err)

		completed, err := runService.GetCompletedObjectives(ctx, parents.QuestID, runCode)
		require.NoError(t, err)

		ids := make([]string, len(completed))
		for i, o := range completed {
			ids[i] = o.ID
		}
		assert.Subset(t, ids, []string{obj1.ID, obj2.ID})
	})
}

func TestRunService_GetCompletedObjectives_OrderedByCompletionTimeDesc(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()
	ctx := context.Background()

	parents := createTestParents(t, dbc)

	transactor := db.NewTransactor(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	objectiveService := services.NewObjectiveService(transactor, objectiveRepo)

	obj1, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Completed first")
	require.NoError(t, err)
	obj2, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Completed second")
	require.NoError(t, err)
	obj3, err := objectiveService.CreateObjective(ctx, parents.QuestID, "", "Completed third")
	require.NoError(t, err)

	teams, err := runService.AddTeams(ctx, parents.QuestID, 1)
	require.NoError(t, err)
	require.Len(t, teams, 1)
	runCode := teams[0].Code

	// Explicit, out-of-order-of-creation timestamps: quest-insertion order
	// (obj1, obj2, obj3) must not be mistaken for completion order.
	base := getBaseTime()
	rows := []models.ObjectiveContextCompletion{
		{RunCode: runCode, ObjectiveID: obj2.ID, Context: game.ContextObjectiveProof, CompletedAt: base},
		{
			RunCode:     runCode,
			ObjectiveID: obj1.ID,
			Context:     game.ContextObjectiveProof,
			CompletedAt: base.Add(time.Minute),
		},
		{
			RunCode:     runCode,
			ObjectiveID: obj3.ID,
			Context:     game.ContextObjectiveProof,
			CompletedAt: base.Add(2 * time.Minute),
		},
	}
	_, err = dbc.NewInsert().Model(&rows).Exec(ctx)
	require.NoError(t, err)

	completed, err := runService.GetCompletedObjectives(ctx, parents.QuestID, runCode)
	require.NoError(t, err)
	require.Len(t, completed, 3)

	ids := make([]string, len(completed))
	for i, o := range completed {
		ids[i] = o.ID
	}
	assert.Equal(t, []string{obj3.ID, obj1.ID, obj2.ID}, ids, "most recently completed first")
}

// Completing an objective is clearing its proof: that is what opens the gates
// below it and what the frontier counts. The reveal is the payoff afterwards,
// and it can sit unfinished (an interactive block in the reveal, a player who
// navigated away) while the objective is done. Reporting has to agree with the
// engine, or a team is told it has outstanding work it has already cleared.
func TestRunService_CompletionCountsProofNotReveal(t *testing.T) {
	runService, dbc, cleanup := setupRunsService(t)
	defer cleanup()
	ctx := context.Background()

	p := createTestParents(t, dbc)
	teams, err := runService.AddTeams(ctx, p.QuestID, 1)
	require.NoError(t, err)
	runCode := teams[0].Code

	root := &models.Objective{ID: gofakeit.UUID(), QuestID: p.QuestID, Slug: "root", Title: "Root"}
	_, err = dbc.NewInsert().Model(root).Exec(ctx)
	require.NoError(t, err)
	objective := &models.Objective{
		ID: gofakeit.UUID(), QuestID: p.QuestID, ParentID: root.ID,
		Slug: "cleared", Title: "Cleared", Position: 0,
	}
	_, err = dbc.NewInsert().Model(objective).Exec(ctx)
	require.NoError(t, err)

	// The proof is cleared; the reveal never is.
	_, err = dbc.NewInsert().Model(&models.ObjectiveContextCompletion{
		RunCode: runCode, ObjectiveID: objective.ID, Context: game.ContextObjectiveProof,
	}).Exec(ctx)
	require.NoError(t, err)

	incomplete, err := runService.GetIncompleteObjectives(ctx, p.QuestID, runCode)
	require.NoError(t, err)
	assert.Empty(t, incomplete, "the objective is cleared, so nothing is outstanding")

	completed, err := runService.GetCompletedObjectives(ctx, p.QuestID, runCode)
	require.NoError(t, err)
	require.Len(t, completed, 1)
	assert.Equal(t, "cleared", completed[0].Slug)
}
