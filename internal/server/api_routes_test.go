package server //nolint:testpackage // The API routes are assembled by an unexported function.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/api"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/public"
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
	export := services.NewExportService(
		questRepo, repositories.NewQuestSettingsRepository(dbc), repositories.NewObjectiveRepository(dbc),
		repositories.NewBlockRepository(dbc, repositories.NewBlockStateRepository(dbc)),
	)
	agentAPI := &AgentAPI{
		Handler: api.NewHandler(logger, services.NewGameAPIService(tokens, questRepo, export)),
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

func errorCodeOf(body map[string]any) any {
	detail, _ := body["error"].(map[string]any)
	return detail["code"]
}

func TestAPIRoutes_MeSaysWhatTheTokenMayDo(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name: "Claude", Scopes: []string{models.ScopeGamesCreate}, AllQuests: true,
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
	secret := rig.token(t, services.NewAPIToken{Name: "Claude", AllQuests: true})
	tokens, err := rig.tokens.List(context.Background(), rig.userID)
	require.NoError(t, err)
	require.NoError(t, rig.tokens.Revoke(context.Background(), rig.userID, tokens[0].ID))

	rec, _ := rig.get(t, "/api/v8/me", secret)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAPIRoutes_GamesFollowTheTokensScope(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{Name: "One", QuestIDs: []string{rig.questID}})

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
