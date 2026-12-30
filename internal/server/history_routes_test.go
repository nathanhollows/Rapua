package server //nolint:testpackage // The router is assembled by an unexported function.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/admin"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/migrations"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/internal/sessions"
	"github.com/nathanhollows/Rapua/v8/internal/testdb"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"
)

type signedIn struct{ user models.User }

func (s signedIn) GetAuthenticatedUser(*http.Request) (*models.User, error) {
	user := s.user
	return &user, nil
}

type historyRig struct {
	uploadsDir         string
	t                  *testing.T
	dbc                *bun.DB
	router             http.Handler
	history            *history.Service
	userID             string
	questID            string
	otherID            string
	strangerQuestID    string
	strangerTemplateID string
}

func newHistoryRig(t *testing.T) *historyRig {
	t.Helper()
	t.Setenv("DB_CONNECTION", "file::memory:?cache=shared")
	t.Setenv("DB_TYPE", "sqlite3")
	t.Setenv("SESSION_KEY", "a-session-key-for-tests-only-0123456789")
	logger := slog.New(slog.DiscardHandler)
	dbc := db.MustOpen(logger)
	t.Cleanup(func() {
		testdb.WipeData(t, dbc)
		dbc.Close()
	})

	ctx := context.Background()
	migrator := migrate.NewMigrator(dbc, migrations.Migrations)
	require.NoError(t, migrator.Init(ctx))
	require.NoError(t, migrator.Lock(ctx))
	_, err := migrator.Migrate(ctx)
	require.NoError(t, err)
	require.NoError(t, migrator.Unlock(ctx))
	sessions.Start()

	transactor := db.NewTransactor(dbc)
	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	instanceRepo := repositories.NewQuestRepository(dbc)
	settingsRepo := repositories.NewQuestSettingsRepository(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	teamRepo := repositories.NewRunRepository(dbc, nil)
	uploadRepo := repositories.NewUploadRepository(dbc)
	runEventRepo := repositories.NewRunEventRepository(dbc)

	exportService := services.NewExportService(instanceRepo, settingsRepo, objectiveRepo, blockRepo)
	trashedRepo := repositories.NewTrashedStateRepository()
	importService := services.NewImportService(
		logger, transactor, instanceRepo, settingsRepo, objectiveRepo, blockRepo, trashedRepo,
		repositories.NewPublishedQuestRepository(dbc),
	)
	historyService := history.NewService(
		repositories.NewQuestEditRepository(dbc), exportService, importService, transactor, logger,
	)

	user := models.User{ID: "author", Name: "Author", Email: "author@example.com", EmailVerified: true}
	_, err = dbc.NewInsert().Model(&user).Exec(ctx)
	require.NoError(t, err)

	first, err := importService.ImportCreate(ctx, user.ID, routeFixture("The zoo trip"))
	require.NoError(t, err)
	second, err := importService.ImportCreate(ctx, user.ID, routeFixture("The aquarium trip"))
	require.NoError(t, err)

	stranger := models.User{ID: "stranger", Name: "Stranger", Email: "stranger@example.com", EmailVerified: true}
	_, err = dbc.NewInsert().Model(&stranger).Exec(ctx)
	require.NoError(t, err)
	strangerQuest, err := importService.ImportCreate(ctx, stranger.ID, routeFixture("The stranger's trip"))
	require.NoError(t, err)
	strangerTemplate, err := importService.ImportCreate(ctx, stranger.ID, routeFixture("The stranger's template"))
	require.NoError(t, err)
	_, err = dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("is_template = ?", true).Where("id = ?", strangerTemplate.QuestID).Exec(ctx)
	require.NoError(t, err)

	duplicationService := services.NewDuplicationService(
		logger, transactor, instanceRepo, settingsRepo, objectiveRepo, blockRepo,
		repositories.NewPublishedQuestRepository(dbc), repositories.NewCopyOriginRepository(dbc),
	)
	templateService := services.NewTemplateService(
		duplicationService, instanceRepo, settingsRepo, repositories.NewShareLinkRepository(dbc),
	)

	runService := services.NewRunService(
		transactor, teamRepo,
		services.NewCreditService(transactor, repositories.NewCreditRepository(dbc),
			repositories.NewRunStartLogRepository(dbc), nil),
		blockStateRepo, objectiveRepo,
		repositories.NewObjectiveContextCompletionRepository(dbc),
		repositories.NewSectionFinishRepository(dbc), blockRepo,
		runEventRepo, repositories.NewRunVariableRepository(dbc),
	)
	uploadsDir := t.TempDir()
	dataExportService := services.NewDataExportService(
		logger, teamRepo, runService, runEventRepo, objectiveRepo, &uploadRepo, exportService,
		repositories.NewQuestEditRepository(dbc),
		repositories.NewPublishedQuestRepository(dbc), repositories.NewCopyOriginRepository(dbc), uploadsDir,
	)

	publishService := services.NewPublishService(
		repositories.NewPublishedQuestRepository(dbc), instanceRepo, exportService,
		transactor, historyService.Lock, logger,
	)
	historyService.SplitAt(publishService.ReleaseTimes)

	handler := admin.NewAdminHandler(
		logger,
		services.NewAccessService(blockRepo, instanceRepo, objectiveRepo),
		services.NewAssetGenerator(),
		signedIn{user: user},
		services.NewBlockService(blockRepo, blockStateRepo),
		services.NewLintService(instanceRepo, settingsRepo, objectiveRepo, blockRepo, game.BlockRegistry(nil)),
		services.NewVariableService(objectiveRepo, blockRepo),
		nil,
		nil,
		services.NewDeleteService(
			transactor, instanceRepo, teamRepo, uploadRepo, objectiveRepo, runEventRepo, trashedRepo,
			dbc, t.TempDir(), logger,
		),
		nil,
		exportService,
		importService,
		historyService,
		publishService,
		nil,
		services.NewGameScheduleService(instanceRepo, publishService),
		instanceRepo,
		services.NewQuestService(
			transactor,
			instanceRepo,
			settingsRepo,
			blockRepo,
			objectiveRepo,
			repositories.NewPublishedQuestRepository(dbc),
		),
		services.NewQuestSettingsService(settingsRepo),
		services.NewObjectiveService(transactor, objectiveRepo),
		nil,
		runService,
		templateService,
		nil,
		nil,
		nil,
		nil,
		nil,
		dataExportService,
		services.NewFindingsService(runEventRepo, repositories.NewPublishedQuestRepository(dbc), objectiveRepo),
	)
	router := chi.NewRouter()
	setupAdminRoutes(router, logger, handler)

	return &historyRig{
		t: t, dbc: dbc, router: router, uploadsDir: uploadsDir, history: historyService,
		userID: user.ID, questID: first.QuestID, otherID: second.QuestID,
		strangerQuestID: strangerQuest.QuestID, strangerTemplateID: strangerTemplate.QuestID,
	}
}

func routeFixture(name string) *game.GameDoc {
	return &game.GameDoc{
		Rapua:    "v8",
		Name:     name,
		Settings: game.SettingsDoc{EnablePoints: true},
		Start:    []game.BlockDoc{},
		Finish:   []game.BlockDoc{},
		Structure: game.ObjectiveDoc{
			Slug: "root", Title: name, Routing: game.RouteStrategyOrdered,
			Children: []game.ObjectiveDoc{{
				Slug: "pick-a-bird", Title: "Pick a bird",
				Proof: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{
					{"type": "free_text", "prompt": "What is the answer?"},
				}},
				Reveal: game.ObjectiveContextDoc{Blocks: []game.BlockDoc{
					{"type": "text", "content": "You found it!"},
				}},
			}},
		},
	}
}

func (h *historyRig) request(method, target string, form url.Values) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.requestWith(method, target, form, nil)
}

func (h *historyRig) requestWith(
	method, target string, form url.Values, headers map[string]string,
) *httptest.ResponseRecorder {
	h.t.Helper()
	body := strings.NewReader(form.Encode())
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Hx-Request", "true")
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	// The open game lives in the session cookie.
	session, err := sessions.Get(req, "admin")
	require.NoError(h.t, err)
	session.Values["current_instance"] = h.questID
	cookies := httptest.NewRecorder()
	require.NoError(h.t, session.Save(req, cookies))
	for _, cookie := range cookies.Result().Cookies() {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	return rec
}

func (h *historyRig) log(questID string) []history.Entry {
	h.t.Helper()
	entries, err := h.history.List(context.Background(), questID, "")
	require.NoError(h.t, err)
	return entries
}

func summaries(entries []history.Entry) []string {
	out := make([]string, 0, len(entries))
	for i := range entries {
		out = append(out, entries[i].Summary)
	}
	return out
}

func (h *historyRig) birdSlug() string { return "pick-a-bird" }

func TestHistoryRoutes_AddingAnObjectiveIsRecorded(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodPost, "/admin/objective/new", nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	got := summaries(h.log(h.questID))
	require.Len(t, got, 2, "where the history starts, and the objective")
	assert.Equal(t, "Added", got[0])
	assert.Equal(t, history.NoteStarts, got[1])
}

func TestHistoryRoutes_EditingAnObjectiveIsRecorded(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})

	got := summaries(h.log(h.questID))
	require.Len(t, got, 2)
	assert.Equal(t, "Renamed it to “Pick a parrot”", got[0])
}

func TestHistoryRoutes_DeletingAnObjectiveIsRecorded(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)

	got := summaries(h.log(h.questID))
	require.Len(t, got, 2)
	assert.Equal(t, "Deleted", got[0])
}

func TestHistoryRoutes_ChangingTheScoringIsRecorded(t *testing.T) {
	h := newHistoryRig(t)

	// An unticked form turns points off.
	h.request(http.MethodPost, "/admin/quest/settings", url.Values{})

	got := summaries(h.log(h.questID))
	require.Len(t, got, 2)
	assert.Equal(t, "Turned points off", got[0])
}

func TestHistoryRoutes_AddingABlockIsRecorded(t *testing.T) {
	h := newHistoryRig(t)
	objectives, err := repositories.NewObjectiveRepository(h.dbc).FindByQuestID(context.Background(), h.questID)
	require.NoError(t, err)
	var birdID string
	for _, objective := range objectives {
		if objective.Slug == h.birdSlug() {
			birdID = objective.ID
		}
	}
	require.NotEmpty(t, birdID)

	h.request(http.MethodPost, "/admin/blocks/", url.Values{
		"owner": {birdID}, "context": {"objective_proof"}, "type": {"free_text"},
	})

	got := summaries(h.log(h.questID))
	require.Len(t, got, 2)
	assert.Contains(t, got[0], "Added a Free Text block")
}

func TestHistoryRoutes_RenamingAnotherGameRecordsOnThatGame(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodPost, "/admin/quests/"+h.otherID+"/edit/name", url.Values{"name": {"The reef trip"}})

	other := summaries(h.log(h.otherID))
	require.Len(t, other, 2)
	assert.Equal(t, "Renamed the game to “The reef trip”", other[0])
	assert.Empty(t, h.log(h.questID), "the open game was not touched")
}

func TestHistoryRoutes_ASaveThatChangedNothingRecordsNothing(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodPost, "/admin/quest/settings", url.Values{"enablePoints": {"on"}})

	got := summaries(h.log(h.questID))
	assert.Equal(t, []string{history.NoteStarts}, got)
}

func TestHistoryRoutes_TheListIsServedForTheOpenGame(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})

	rec := h.request(http.MethodGet, "/admin/history", nil)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Renamed <b>Pick a bird</b> to <b>Pick a parrot</b>",
		"one sentence naming both, with no heading above it")
	assert.Contains(t, rec.Body.String(), "data-history-start")
}

func TestHistoryRoutes_AnObjectivesListIsOnlyItsOwn(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})
	h.request(http.MethodPost, "/admin/quest/settings", url.Values{})
	objectives, err := repositories.NewObjectiveRepository(h.dbc).FindByQuestID(context.Background(), h.questID)
	require.NoError(t, err)
	var birdID string
	for _, objective := range objectives {
		if objective.ParentID != "" {
			birdID = objective.ID
		}
	}

	rec := h.request(http.MethodGet, "/admin/history?objective="+url.QueryEscape(birdID), nil)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Renamed it to “Pick a parrot”")
	assert.NotContains(t, rec.Body.String(), "Turned points off", "that was the game's, not the objective's")
}

func (h *historyRig) nameOf(questID string) string {
	h.t.Helper()
	quest, err := repositories.NewQuestRepository(h.dbc).GetByID(context.Background(), questID)
	require.NoError(h.t, err)
	return quest.Name
}

func TestQuestRoutes_AnotherAuthorsGameCannotBeRenamed(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodPost, "/admin/quests/"+h.strangerQuestID+"/edit/name", url.Values{"name": {"Mine now"}})
	h.request(http.MethodPost, "/admin/quests/"+h.otherID+"/edit/name", url.Values{
		"name": {"Mine now"}, "id": {h.strangerQuestID},
	})

	assert.Equal(t, "The stranger's trip", h.nameOf(h.strangerQuestID))
	assert.Empty(t, h.log(h.strangerQuestID))
}

func TestQuestRoutes_TheAddressNamesTheGameNotTheForm(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodPost, "/admin/quests/"+h.otherID+"/edit/name", url.Values{
		"name": {"The reef trip"}, "id": {h.questID},
	})

	assert.Equal(t, "The reef trip", h.nameOf(h.otherID))
	assert.Equal(t, "The zoo trip", h.nameOf(h.questID))
	assert.Len(t, h.log(h.otherID), 2)
	assert.Empty(t, h.log(h.questID))
}

func TestQuestRoutes_AnotherAuthorsGameNameIsNotRevealed(t *testing.T) {
	h := newHistoryRig(t)

	for _, path := range []string{"/name", "/edit/name"} {
		body := h.request(http.MethodGet, "/admin/quests/"+h.strangerQuestID+path, nil).Body.String()
		assert.NotContains(t, body, "The stranger's trip", path)
	}
}

func TestTemplateRoutes_AnotherAuthorsTemplateCannotBeRenamedOrRead(t *testing.T) {
	h := newHistoryRig(t)

	h.request(http.MethodPost, "/admin/templates/"+h.strangerTemplateID+"/edit/name", url.Values{"name": {"Mine now"}})

	assert.Equal(t, "The stranger's template", h.nameOf(h.strangerTemplateID))
	for _, path := range []string{"/name", "/edit/name", "/share"} {
		body := h.request(http.MethodGet, "/admin/templates/"+h.strangerTemplateID+path, nil).Body.String()
		assert.NotContains(t, body, "The stranger's template", path)
	}
}

func TestHistoryRoutes_QuickEditsToOneFieldAreOneRow(t *testing.T) {
	h := newHistoryRig(t)
	for _, text := range []string{"A", "AB"} {
		h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
			"title": {"Pick a bird"}, "published": {"true"}, "description": {text},
		})
	}

	objectives, err := repositories.NewObjectiveRepository(h.dbc).FindByQuestID(context.Background(), h.questID)
	require.NoError(t, err)
	var birdID string
	for _, objective := range objectives {
		if objective.ParentID != "" {
			birdID = objective.ID
		}
	}

	body := h.request(http.MethodGet, "/admin/history?objective="+url.QueryEscape(birdID), nil).Body.String()

	assert.Contains(t, body, ">2 edits<")
	assert.Contains(t, body, "“AB”")
	assert.Contains(t, body, "“A”")
	assert.Equal(t, 1, strings.Count(body, "data-history-row"), "the burst is one row")

	quest := h.request(http.MethodGet, "/admin/history", nil).Body.String()
	assert.NotContains(t, quest, "“AB”", "the quest page does not list text it does not show")
	assert.Equal(t, 0, strings.Count(quest, "data-history-row"))
	assert.Equal(t, 1, strings.Count(quest, "data-history-start"), "only where the log begins")
}

func TestHistoryRoutes_ARenameComesBackWithItsPreview(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})

	body := h.request(http.MethodGet, "/admin/history", nil).Body.String()

	assert.Contains(t, body, "data-preview=")
	assert.Contains(t, body, "“Pick a parrot” goes back to “Pick a bird”")
	assert.Equal(t, 1, strings.Count(body, "data-preview="), "where the log begins has nothing to undo")
}

func TestHistoryRoutes_ADeletionComesBackWithAPreview(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)

	body := h.request(http.MethodGet, "/admin/history", nil).Body.String()

	assert.Contains(t, body, "Deleted")
	assert.Contains(t, body, "data-preview=")
	assert.Contains(t, body, "comes back")
	assert.NotContains(t, body, "not available")
}

// birdRun gives a delete some run progress to leave behind.
type birdRun struct {
	objectiveID string
	blockIDs    []string
	runCode     string
}

func (h *historyRig) seedBirdRun() birdRun {
	h.t.Helper()
	ctx := context.Background()
	objectives, err := repositories.NewObjectiveRepository(h.dbc).FindByQuestID(ctx, h.questID)
	require.NoError(h.t, err)
	var bird birdRun
	for _, objective := range objectives {
		if objective.Slug == h.birdSlug() {
			bird.objectiveID = objective.ID
		}
	}
	require.NotEmpty(h.t, bird.objectiveID)
	require.NoError(h.t, h.dbc.NewSelect().Model((*models.Block)(nil)).Column("id").
		Where("owner_id = ?", bird.objectiveID).Order("context", "ordering").Scan(ctx, &bird.blockIDs))
	require.Len(h.t, bird.blockIDs, 2)

	bird.runCode = "TEAMAB"
	_, err = h.dbc.NewInsert().Model(&models.Run{
		ID: "run-1", Code: bird.runCode, Name: "Team A", QuestID: h.questID,
	}).Exec(ctx)
	require.NoError(h.t, err)
	for _, blockID := range bird.blockIDs {
		_, err = h.dbc.NewInsert().Model(&models.RunBlockState{
			RunCode: bird.runCode, BlockID: blockID, QuestID: h.questID,
			IsComplete: true, PointsAwarded: 7, PlayerData: []byte(`{"answer":"parrot"}`),
		}).Exec(ctx)
		require.NoError(h.t, err)
	}
	_, err = h.dbc.NewInsert().Model(&models.ObjectiveContextCompletion{
		RunCode: bird.runCode, ObjectiveID: bird.objectiveID, Context: game.ContextObjectiveProof,
	}).Exec(ctx)
	require.NoError(h.t, err)
	_, err = h.dbc.NewInsert().Model(&models.SectionFinish{
		RunCode: bird.runCode, ObjectiveID: bird.objectiveID,
	}).Exec(ctx)
	require.NoError(h.t, err)
	return bird
}

type held struct{ states, completions, finishes int }

func (h *historyRig) progress(bird birdRun) held {
	h.t.Helper()
	ctx := context.Background()
	var got held
	var err error
	got.states, err = h.dbc.NewSelect().Model((*models.RunBlockState)(nil)).
		Where("block_id IN (?)", bun.In(bird.blockIDs)).Count(ctx)
	require.NoError(h.t, err)
	got.completions, err = h.dbc.NewSelect().Model((*models.ObjectiveContextCompletion)(nil)).
		Where("objective_id = ?", bird.objectiveID).Count(ctx)
	require.NoError(h.t, err)
	got.finishes, err = h.dbc.NewSelect().Model((*models.SectionFinish)(nil)).
		Where("objective_id = ?", bird.objectiveID).Count(ctx)
	require.NoError(h.t, err)
	return got
}

func (h *historyRig) blockIDsOf(objectiveID string) []string {
	h.t.Helper()
	var ids []string
	require.NoError(h.t, h.dbc.NewSelect().Model((*models.Block)(nil)).Column("id").
		Where("owner_id = ?", objectiveID).Order("context", "ordering").Scan(context.Background(), &ids))
	return ids
}

func TestHistoryRoutes_UndoingADeletionRestoresIdsAndTheTeamsProgress(t *testing.T) {
	h := newHistoryRig(t)
	bird := h.seedBirdRun()
	h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)
	assert.Equal(t, held{states: 2, completions: 1, finishes: 1}, h.progress(bird), "the team keeps what it did")

	rec := h.undo(h.newestRow())

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, bird.blockIDs, h.blockIDsOf(bird.objectiveID), "the blocks are back under their ids")
	assert.Equal(t, held{states: 2, completions: 1, finishes: 1}, h.progress(bird))
	var kept models.RunBlockState
	require.NoError(t, h.dbc.NewSelect().Model(&kept).
		Where("block_id = ?", bird.blockIDs[0]).Scan(context.Background()))
	assert.Equal(t, 7, kept.PointsAwarded)
	assert.JSONEq(t, `{"answer":"parrot"}`, string(kept.PlayerData))
	left, err := h.dbc.NewSelect().Model((*models.TrashedState)(nil)).Count(context.Background())
	require.NoError(t, err)
	assert.Zero(t, left, "nothing is left set aside")
}

func TestHistoryRoutes_ADeletionCanBeUndoneAndRedoneRepeatedly(t *testing.T) {
	h := newHistoryRig(t)
	bird := h.seedBirdRun()
	h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)

	for range 3 {
		require.Equal(t, http.StatusNoContent, h.undo(h.newestAct()).Code)
		require.Equal(t, 2, h.progress(bird).states, "undone")
		require.Equal(t, http.StatusNoContent, h.undo(h.newestAct()).Code)
		require.Equal(t, 2, h.progress(bird).states, "redone")
	}
}

func TestHistoryRoutes_AnUndoDoesNotRaiseATeamThatWasRemoved(t *testing.T) {
	h := newHistoryRig(t)
	bird := h.seedBirdRun()
	h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)
	_, err := h.dbc.NewDelete().Model((*models.Run)(nil)).Where("code = ?", bird.runCode).
		Exec(context.Background())
	require.NoError(t, err)

	rec := h.undo(h.newestRow())

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, bird.blockIDs, h.blockIDsOf(bird.objectiveID))
	assert.Equal(t, held{}, h.progress(bird))
}

func TestHistoryRoutes_UndoingABlockDeletionRestoresItsIdAndAnswers(t *testing.T) {
	h := newHistoryRig(t)
	bird := h.seedBirdRun()
	h.request(http.MethodDelete, "/admin/blocks/"+bird.blockIDs[0], nil)
	require.Len(t, h.blockIDsOf(bird.objectiveID), 1)

	rec := h.undo(h.newestRow())

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, bird.blockIDs, h.blockIDsOf(bird.objectiveID))
	assert.Equal(t, 2, h.progress(bird).states)
}

func TestHistoryRoutes_DeletingAnObjectiveOffersToUndoItOnTheNextPage(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)

	assert.Equal(t, "/admin/quest", rec.Header().Get("Hx-Redirect"))
	trigger := rec.Header().Get("Hx-Trigger")
	assert.Contains(t, trigger, "history-deleted")
	assert.Contains(t, trigger, `"entry":`+strconv.FormatInt(h.newestRow(), 10))
}

func TestHistoryRoutes_DeletingABlockOffersToUndoItInItsToast(t *testing.T) {
	h := newHistoryRig(t)
	bird := h.seedBirdRun()

	rec := h.request(http.MethodDelete, "/admin/blocks/"+bird.blockIDs[0], nil)

	assert.Contains(t, rec.Body.String(), "Block deleted")
	assert.Contains(t, rec.Body.String(), `id="toast-undo"`)
}

func TestHistoryRoutes_AnAdditionCanBeUndoneAndRedone(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/new", nil)
	count := func() int {
		n, err := h.dbc.NewSelect().Model((*models.Objective)(nil)).
			Where("quest_id = ?", h.questID).Count(context.Background())
		require.NoError(t, err)
		return n
	}
	require.Equal(t, 3, count(), "the root, the bird and the new objective")

	require.Equal(t, http.StatusNoContent, h.undo(h.newestAct()).Code)
	assert.Equal(t, 2, count())
	require.Equal(t, http.StatusNoContent, h.undo(h.newestAct()).Code)
	assert.Equal(t, 3, count())
}

func (h *historyRig) undo(entry int64) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.undoFrom(entry, "history-undo")
}

func (h *historyRig) undoFrom(entry int64, element string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.requestWith(http.MethodPost, "/admin/history/undo",
		url.Values{"entry": {strconv.FormatInt(entry, 10)}}, map[string]string{"Hx-Trigger": element})
}

func (h *historyRig) newestRow() int64 {
	h.t.Helper()
	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(h.t, err)
	require.NotEmpty(h.t, entries)
	return entries[0].ID
}

// newestAct differs from newestRow once the row has been undone.
func (h *historyRig) newestAct() int64 {
	h.t.Helper()
	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(h.t, err)
	require.NotEmpty(h.t, entries)
	return entries[0].ActID
}

func (h *historyRig) birdTitle() string {
	h.t.Helper()
	objectives, err := repositories.NewObjectiveRepository(h.dbc).FindByQuestID(context.Background(), h.questID)
	require.NoError(h.t, err)
	for _, objective := range objectives {
		if objective.ParentID != "" {
			return objective.Title
		}
	}
	return ""
}

func TestHistoryRoutes_UndoPutsTheEditBackAndTellsThePage(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})
	require.Equal(t, "Pick a parrot", h.birdTitle())

	rec := h.undo(h.newestRow())

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, "Pick a bird", h.birdTitle())
	trigger := rec.Header().Get("Hx-Trigger")
	assert.Contains(t, trigger, "history-undone")
	var event struct {
		Undone struct {
			Summary string `json:"summary"`
		} `json:"history-undone"`
	}
	require.NoError(t, json.Unmarshal([]byte(trigger), &event))
	assert.Equal(t, "Undid: Renamed “Pick a bird” to “Pick a parrot”", event.Undone.Summary,
		"the drawer's note names what it undid")
	assert.NotContains(t, trigger, "“", "header bytes are read as Latin-1, so names travel escaped")

	list := h.request(http.MethodGet, "/admin/history", nil).Body.String()
	assert.Contains(t, list, "Undone", "said on the change itself")
	assert.NotContains(t, list, "Undid:", "and not as a row of its own")
	assert.Equal(t, 1, strings.Count(list, "data-history-row"), "the change")
	assert.Contains(t, list, "data-history-start", "and where the log begins")
	assert.Contains(t, list, `data-verb="Redo"`, "acting on it is a redo")
}

func TestHistoryRoutes_ARefusedUndoSaysWhyAndChangesNothing(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})
	edit := h.newestRow()
	h.undo(edit)

	rec := h.undo(edit)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Already undone.")
	assert.Empty(t, rec.Header().Get("Hx-Trigger"))
}

func TestHistoryRoutes_UndoNeedsARealEntry(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodPost, "/admin/history/undo", url.Values{"entry": {"not a number"}})

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Header().Get("Hx-Trigger"))
}

// Edits to an open quest wait to be published: they are not refused, players do
// not get them early, and publishing is what releases them.
func TestPublishRoutes_AnOpenQuestHoldsEditsUntilPublished(t *testing.T) {
	h := newHistoryRig(t)
	_, err := h.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("start_time = ?", time.Now().UTC().Add(-time.Hour)).
		Where("id = ?", h.questID).Exec(context.Background())
	require.NoError(t, err)
	require.Empty(t, h.request(http.MethodGet, "/admin/publish/button", nil).Body.String())
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})

	assert.Contains(t, h.request(http.MethodGet, "/admin/publish/button", nil).Body.String(), "Publish 1 change")
	review := h.request(http.MethodGet, "/admin/publish", nil).Body.String()
	assert.Contains(t, review, "<del>Pick a bird</del>")
	assert.Contains(t, review, "<ins>Pick a parrot</ins>")
	_, seen, found := strings.Cut(review, `name="seen" value="`)
	require.True(t, found)
	seen, _, _ = strings.Cut(seen, `"`)

	rec := h.request(http.MethodPost, "/admin/publish", url.Values{"seen": {seen}, "reason": {"Wrong bird"}})

	assert.Equal(t, "quest-published", rec.Header().Get("Hx-Trigger"))
	assert.Empty(t, h.request(http.MethodGet, "/admin/publish/button", nil).Body.String())
	assert.Contains(t, h.request(http.MethodGet, "/admin/history", nil).Body.String(), "Wrong bird")
}

func TestPublishRoutes_AFailedPublishKeepsTheListAndReason(t *testing.T) {
	h := newHistoryRig(t)
	_, err := h.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("start_time = ?", time.Now().UTC().Add(-time.Hour)).
		Where("id = ?", h.questID).Exec(context.Background())
	require.NoError(t, err)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})
	review := h.request(http.MethodGet, "/admin/publish", nil).Body.String()
	_, seen, found := strings.Cut(review, `name="seen" value="`)
	require.True(t, found)
	seen, _, _ = strings.Cut(seen, `"`)
	_, err = h.dbc.ExecContext(context.Background(), "DROP TABLE quest_publications")
	require.NoError(t, err)

	body := h.request(http.MethodPost, "/admin/publish",
		url.Values{"seen": {seen}, "reason": {"Wrong bird"}}).Body.String()

	assert.Contains(t, body, "Could not publish")
	assert.Contains(t, body, "<ins>Pick a parrot</ins>")
	assert.Contains(t, body, "Wrong bird")
}

// Starting publishes what was waiting from a GET, which the page cannot see.
func TestPublishRoutes_StartAsksTheButtonToCheckAgain(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodGet, "/admin/schedule/start", nil)

	assert.Equal(t, "publish-check", rec.Header().Get("Hx-Trigger"))
}

// A new objective can take a deleted one's slug. Reverting must bring back the
// old row, or teams' progress stops counting towards it.
func TestPublishRoutes_RevertingRestoresTheObjectiveNotItsReplacement(t *testing.T) {
	h := newHistoryRig(t)
	ctx := context.Background()
	_, err := h.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("start_time = ?", time.Now().UTC().Add(-time.Hour)).
		Where("id = ?", h.questID).Exec(ctx)
	require.NoError(t, err)
	bird := func() models.Objective {
		objectives, findErr := repositories.NewObjectiveRepository(h.dbc).FindByQuestID(ctx, h.questID)
		require.NoError(t, findErr)
		for _, objective := range objectives {
			if objective.Slug == h.birdSlug() {
				return objective
			}
		}
		return models.Objective{}
	}
	original := bird()
	h.request(http.MethodDelete, "/admin/objective/"+h.birdSlug(), nil)
	require.Empty(t, bird().ID)
	replacement := original
	replacement.ID = "replacement"
	_, err = h.dbc.NewInsert().Model(&replacement).Exec(ctx)
	require.NoError(t, err)

	h.request(http.MethodPost, "/admin/history/restore", nil)

	assert.Equal(t, original.ID, bird().ID)
}

// Going back takes the quest to what players have, and is itself undoable.
func TestPublishRoutes_GoingBackIsOneUndoableEntry(t *testing.T) {
	h := newHistoryRig(t)
	_, err := h.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("start_time = ?", time.Now().UTC().Add(-time.Hour)).
		Where("id = ?", h.questID).Exec(context.Background())
	require.NoError(t, err)
	for _, title := range []string{"Pick a parrot", "Pick a penguin"} {
		h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
			"title": {title}, "published": {"true"},
		})
	}
	h.request(http.MethodPost, "/admin/quest/settings", url.Values{"enablePoints": {"on"}})
	drawer := h.request(http.MethodGet, "/admin/history", nil).Body.String()
	assert.Contains(t, drawer, "Revert changes")
	assert.Contains(t, drawer, `hx-get="/admin/publish"`)

	rec := h.request(http.MethodPost, "/admin/history/restore", nil)

	assert.Equal(t, "true", rec.Header().Get("Hx-Refresh"))
	assert.Equal(t, "Pick a bird", h.birdTitle())
	assert.Empty(t, h.request(http.MethodGet, "/admin/publish/button", nil).Body.String())
	assert.Contains(t, h.log(h.questID)[0].Sentence, "Reverted unpublished changes")

	h.undo(h.newestRow())

	assert.Equal(t, "Pick a penguin", h.birdTitle())
}

func TestHistoryRoutes_AnUndoIsRecordedOnce(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})
	count := func() int {
		entries, err := repositories.NewQuestEditRepository(h.dbc).List(context.Background(), h.questID, 0)
		require.NoError(t, err)
		return len(entries)
	}
	before := count()

	h.undo(h.newestRow())

	assert.Equal(t, before+1, count())
}

func TestHistoryRoutes_AToggleOffersToUndoItInItsToast(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodPost, "/admin/quest/settings", url.Values{})

	body := rec.Body.String()
	assert.Contains(t, body, "Settings updated")
	assert.Contains(t, body, `id="toast-undo"`)
	assert.Contains(t, body, "entry&#34;: "+strconv.FormatInt(h.newestRow(), 10))
}

func TestHistoryRoutes_ASaveThatChangedNothingOffersNoUndo(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/quest/settings", url.Values{})

	rec := h.request(http.MethodPost, "/admin/quest/settings", url.Values{})

	assert.Contains(t, rec.Body.String(), "Settings updated")
	assert.NotContains(t, rec.Body.String(), "toast-undo")
}

func TestHistoryRoutes_ClickingTheToastsUndoTakesTheToggleBack(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/quest/settings", url.Values{})
	entry := h.newestRow()

	rec := h.undoFrom(entry, "toast-undo")

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	settings, err := repositories.NewQuestSettingsRepository(h.dbc).GetByQuestID(context.Background(), h.questID)
	require.NoError(t, err)
	assert.True(t, settings.EnablePoints, "points are back on")
	assert.Contains(t, rec.Header().Get("Hx-Trigger"), `"drawer":false`, "there is no drawer to say so in")
}

func TestHistoryRoutes_TheDrawersUndoSaysItCameFromTheDrawer(t *testing.T) {
	h := newHistoryRig(t)
	h.request(http.MethodPost, "/admin/quest/settings", url.Values{})

	rec := h.undo(h.newestRow())

	assert.Contains(t, rec.Header().Get("Hx-Trigger"), `"drawer":true`)
}

func TestHistoryRoutes_AutosavingATitleOffersNoUndo(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodPost, "/admin/objective/"+h.birdSlug(), url.Values{
		"title": {"Pick a parrot"}, "published": {"true"},
	})

	assert.NotContains(t, rec.Body.String(), "toast-undo")
}
