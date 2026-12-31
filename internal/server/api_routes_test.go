package server //nolint:testpackage // The API routes are assembled by an unexported function.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/api"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/public"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/mcpserver"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/internal/migrations"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/internal/testdb"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun/migrate"
)

type apiRig struct {
	router  http.Handler
	tokens  *services.APITokenService
	userID  string
	questID string
	otherID string
}

// newAPIRig drives the real API routes, token middleware and services.
func newAPIRig(t *testing.T) *apiRig {
	t.Helper()
	t.Setenv("DB_CONNECTION", "file::memory:?cache=shared")
	t.Setenv("DB_TYPE", "sqlite3")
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

	questRepo := repositories.NewQuestRepository(dbc)
	tokens := services.NewAPITokenService(
		logger, db.NewTransactor(dbc), repositories.NewAPITokenRepository(dbc),
		repositories.NewUserRepository(dbc), questRepo,
	)
	transactor := db.NewTransactor(dbc)
	settingsRepo := repositories.NewQuestSettingsRepository(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	export := services.NewExportService(questRepo, settingsRepo, objectiveRepo, blockRepo)
	importer := services.NewImportService(
		logger, transactor, questRepo, settingsRepo, objectiveRepo, blockRepo, repositories.NewTrashedStateRepository(),
		repositories.NewPublishedQuestRepository(dbc),
	)
	duplication := services.NewDuplicationService(
		logger,
		transactor,
		questRepo,
		settingsRepo,
		objectiveRepo,
		blockRepo,
		repositories.NewPublishedQuestRepository(dbc),
		repositories.NewCopyOriginRepository(dbc),
	)
	templates := services.NewTemplateService(
		duplication,
		questRepo,
		settingsRepo,
		repositories.NewShareLinkRepository(dbc),
	)
	historyService := history.NewService(repositories.NewQuestEditRepository(dbc), export, importer, transactor, logger)
	publishing := services.NewPublishService(
		repositories.NewPublishedQuestRepository(dbc), questRepo, export, transactor, historyService.Lock, logger,
	)
	historyService.OnRecorded(publishing.AfterEdit)
	games := services.NewGameAPIService(services.GameAPIDeps{
		Logger: logger,
		Tokens: tokens, Quests: questRepo, Export: export, Importer: importer, Templates: &templates,
		Copier:      duplication,
		History:     historyService,
		Publisher:   publishing,
		Runs:        repositories.NewRunRepository(dbc, nil),
		BlockStates: blockStateRepo,
		Plans:       services.NewPlanTokenService([]byte("test-secret")),
	})
	agentAPI := &AgentAPI{
		Handler: api.NewHandler(logger, games),
		MCP:     mcpserver.New(logger, games),
		Auth:    middlewares.APITokenAuth(logger, tokens, services.ErrAPITokenInvalid),
	}
	router := chi.NewRouter()
	setupAPIRoutes(router, &public.Handler{}, agentAPI)

	user := &models.User{ID: gofakeit.UUID(), Name: "Author", Email: gofakeit.Email(), EmailVerified: true}
	_, err = dbc.NewInsert().Model(user).Exec(ctx)
	require.NoError(t, err)
	rig := &apiRig{router: router, tokens: tokens, userID: user.ID}
	for _, id := range []*string{&rig.questID, &rig.otherID} {
		quest := &models.Quest{ID: gofakeit.UUID(), UserID: user.ID, Name: gofakeit.Word()}
		_, err = dbc.NewInsert().Model(quest).Exec(ctx)
		require.NoError(t, err)
		*id = quest.ID
	}
	return rig
}

func (rig *apiRig) token(t *testing.T, spec services.NewAPIToken) string {
	t.Helper()
	_, secret, err := rig.tokens.Create(context.Background(), rig.userID, spec)
	require.NoError(t, err)
	return secret
}

func (rig *apiRig) get(t *testing.T, path, secret string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return rec, body
}

func (rig *apiRig) post(t *testing.T, path, secret string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	raw, ok := body.(string)
	if !ok {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		raw = string(encoded)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return rec, out
}

func errorCodeOf(body map[string]any) any {
	detail, _ := body["error"].(map[string]any)
	return detail["code"]
}

func TestAPIRoutes_MeSaysWhatTheTokenMayDo(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name: "Claude", Scopes: []string{models.ScopeGamesRead, models.ScopeGamesCreate}, AllQuests: true,
	})

	rec, body := rig.get(t, "/api/v8/me", secret)
	require.Equal(t, http.StatusOK, rec.Code)
	token, _ := body["token"].(map[string]any)
	assert.Equal(t, "Claude", token["name"])
	assert.Equal(t, []any{models.ScopeGamesRead, models.ScopeGamesCreate}, token["scopes"])
	assert.Equal(t, true, token["all_games"])
}

func TestAPIRoutes_NeedAToken(t *testing.T) {
	rig := newAPIRig(t)
	for _, path := range []string{"/api/v8/me", "/api/v8/games", "/api/v8/games/" + rig.questID} {
		rec, body := rig.get(t, path, "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code, path)
		assert.Equal(t, "unauthorized", errorCodeOf(body), path)
	}
}

func TestAPIRoutes_RevokedTokenIsRefused(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(
		t,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	tokens, err := rig.tokens.List(context.Background(), rig.userID)
	require.NoError(t, err)
	require.NoError(t, rig.tokens.Revoke(context.Background(), rig.userID, tokens[0].ID))

	rec, _ := rig.get(t, "/api/v8/me", secret)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAPIRoutes_GamesFollowTheTokensScope(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(
		t,
		services.NewAPIToken{Name: "One", Scopes: []string{models.ScopeGamesRead}, QuestIDs: []string{rig.questID}},
	)

	rec, body := rig.get(t, "/api/v8/games", secret)
	require.Equal(t, http.StatusOK, rec.Code)
	games, _ := body["games"].([]any)
	require.Len(t, games, 1)
	assert.Equal(t, rig.questID, games[0].(map[string]any)["id"])

	rec, body = rig.get(t, "/api/v8/games/"+rig.otherID, secret)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden_game", errorCodeOf(body))

	rec, body = rig.get(t, "/api/v8/games/"+gofakeit.UUID()+"/lint", secret)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", errorCodeOf(body))
}

// gameJSON is the least a game needs to pass lint: one objective with an
// interactive proof block and a start button.
const gameJSON = `{
	"rapua": "v8", "name": "Harbour walk", "settings": {"enable_points": true},
	"start": [{"type": "start_button"}], "finish": [],
	"structure": {"slug": "root", "title": "Harbour walk", "routing": "ordered", "children": [{
		"slug": "pier", "title": "Find the pier",
		"proof": {"blocks": [{"type": "free_text", "prompt": "What colour is the boat?"}]},
		"reveal": {"blocks": [{"type": "text", "content": "Well spotted."}]}
	}]}
}`

func TestAPIRoutes_CreatePlanAndApply(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name:      "Claude",
		Scopes:    []string{models.ScopeGamesRead, models.ScopeGamesCreate, models.ScopeGamesUpdate},
		AllQuests: true,
	})

	rec, created := rig.post(t, "/api/v8/games", secret, gameJSON)
	require.Equal(t, http.StatusCreated, rec.Code, created)
	id, _ := created["id"].(string)

	rec, doc := rig.get(t, "/api/v8/games/"+id, secret)
	require.Equal(t, http.StatusOK, rec.Code)
	structure, _ := doc["structure"].(map[string]any)
	children, _ := structure["children"].([]any)
	require.Len(t, children, 1)
	children[0].(map[string]any)["title"] = "Find the old pier"

	rec, plan := rig.post(t, "/api/v8/games/"+id+"/plan", secret, map[string]any{"document": doc})
	require.Equal(t, http.StatusOK, rec.Code, plan)
	assert.Equal(t, "1 objective edited", plan["summary"])
	token, _ := plan["plan_token"].(string)
	require.NotEmpty(t, token, plan["blockers"])

	rec, applied := rig.post(t, "/api/v8/games/"+id+"/apply", secret,
		map[string]any{"document": doc, "plan_token": token})
	require.Equal(t, http.StatusOK, rec.Code, applied)
	assert.NotZero(t, applied["history_entry_id"])

	rec, again := rig.post(t, "/api/v8/games/"+id+"/apply", secret,
		map[string]any{"document": doc, "plan_token": token})
	assert.Equal(t, http.StatusConflict, rec.Code, "a plan applies once: the game it was made for is gone")
	assert.Equal(t, "plan_stale", errorCodeOf(again))
}

func TestAPIRoutes_SayWhatIsWrongWithARequest(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name:      "Claude",
		Scopes:    []string{models.ScopeGamesRead, models.ScopeGamesCreate, models.ScopeGamesUpdate},
		AllQuests: true,
	})

	rec, body := rig.post(t, "/api/v8/games", secret, "{not json")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_json", errorCodeOf(body))

	rec, body = rig.post(t, "/api/v8/games", secret, `{"rapua": "v8", "name": ""}`)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, "invalid_document", errorCodeOf(body))
	detail, _ := body["error"].(map[string]any)
	assert.NotEmpty(t, detail["details"], "each lint error is listed")

	rec, body = rig.post(t, "/api/v8/games/"+rig.questID+"/plan", secret, `{}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_request", errorCodeOf(body))

	rec, body = rig.post(t, "/api/v8/games/"+rig.questID+"/apply", secret,
		map[string]any{"document": map[string]any{"rapua": "v8"}, "plan_token": "forged"})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "plan_invalid", errorCodeOf(body))
}

func TestAPIRoutes_EditPartOfAGame(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name:      "Script",
		Scopes:    []string{models.ScopeGamesRead, models.ScopeGamesCreate, models.ScopeGamesUpdate},
		AllQuests: true,
	})
	rec, created := rig.post(t, "/api/v8/games", secret, gameJSON)
	require.Equal(t, http.StatusCreated, rec.Code, created)
	id, _ := created["id"].(string)

	edits := []map[string]any{{"op": "set", "target": "pier", "fields": map[string]any{"title": "Old pier"}}}
	rec, body := rig.post(t, "/api/v8/games/"+id+"/plan", secret,
		map[string]any{"edits": edits, "note": strings.Repeat("a", services.MaxPlanNote+1)})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_request", errorCodeOf(body))
	rec, plan := rig.post(t, "/api/v8/games/"+id+"/plan", secret,
		map[string]any{"edits": edits, "note": "The pier was renamed"})
	require.Equal(t, http.StatusOK, rec.Code, plan)
	rec, applied := rig.post(t, "/api/v8/games/"+id+"/apply", secret,
		map[string]any{"edits": edits, "plan_token": plan["plan_token"]})
	require.Equal(t, http.StatusOK, rec.Code, applied)

	rec, view := rig.get(t, "/api/v8/games/"+id+"/objectives/pier", secret)
	require.Equal(t, http.StatusOK, rec.Code)
	objective, _ := view["objective"].(map[string]any)
	assert.Equal(t, "Old pier", objective["title"])
	rec, _ = rig.get(t, "/api/v8/games/"+id+"/outline", secret)
	assert.Equal(t, http.StatusOK, rec.Code)
	rec, body = rig.get(t, "/api/v8/games/"+id+"/objectives/jetty", secret)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", errorCodeOf(body))

	rec, body = rig.post(t, "/api/v8/games/"+id+"/plan", secret, `{"edits": [{"op": "set", "feilds": {}}]}`)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, "invalid_document", errorCodeOf(body))
}
