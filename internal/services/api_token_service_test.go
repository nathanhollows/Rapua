package services_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type apiTokenFixture struct {
	svc    *services.APITokenService
	games  *services.GameAPIService
	dbc    *bun.DB
	userID string
	quests []string
}

func setupAPITokens(t *testing.T) apiTokenFixture {
	t.Helper()
	dbc, cleanup := setupDB(t)
	t.Cleanup(cleanup)

	userRepo := repositories.NewUserRepository(dbc)
	questRepo := repositories.NewQuestRepository(dbc)
	svc := services.NewAPITokenService(
		slog.Default(), db.NewTransactor(dbc), repositories.NewAPITokenRepository(dbc), userRepo, questRepo,
	)

	user := &models.User{ID: gofakeit.UUID(), Name: "Author", Email: gofakeit.Email(), EmailVerified: true}
	_, err := dbc.NewInsert().Model(user).Exec(context.Background())
	require.NoError(t, err)

	games := newGameAPIService(dbc, svc)

	f := apiTokenFixture{svc: svc, games: games, dbc: dbc, userID: user.ID}
	for _, name := range []string{"Museum trail", "Garden hunt"} {
		quest := &models.Quest{ID: gofakeit.UUID(), UserID: user.ID, Name: name}
		_, err := dbc.NewInsert().Model(quest).Exec(context.Background())
		require.NoError(t, err)
		f.quests = append(f.quests, quest.ID)
	}
	return f
}

// newGameAPIService builds the real service, history included, so plans and
// applies run as they do in the app.
func newGameAPIService(dbc *bun.DB, tokens *services.APITokenService) *services.GameAPIService {
	return newGameAPIServiceWith(dbc, tokens, func(*services.GameAPIDeps) {})
}

func newGameAPIServiceWith(
	dbc *bun.DB, tokens *services.APITokenService, swap func(*services.GameAPIDeps),
) *services.GameAPIService {
	logger := slog.New(slog.DiscardHandler)
	transactor := db.NewTransactor(dbc)
	questRepo := repositories.NewQuestRepository(dbc)
	settingsRepo := repositories.NewQuestSettingsRepository(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	export := services.NewExportService(questRepo, settingsRepo, objectiveRepo, blockRepo)
	importer := services.NewImportService(
		logger, transactor, questRepo, settingsRepo, objectiveRepo, blockRepo,
		repositories.NewTrashedStateRepository(),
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
	deps := services.GameAPIDeps{
		Logger: logger,
		Tokens: tokens, Quests: questRepo, Export: export, Importer: importer, Templates: &templates,
		Copier:      duplication,
		History:     historyService,
		Publisher:   publishing,
		Runs:        repositories.NewRunRepository(dbc, nil),
		BlockStates: blockStateRepo,
		Plans:       services.NewPlanTokenService([]byte("test-secret")),
	}
	swap(&deps)
	return services.NewGameAPIService(deps)
}

func TestAPIToken_CreateKeepsOnlyADigest(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	token, secret, err := f.svc.Create(
		ctx,
		f.userID,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(secret, "rapua_"))
	assert.True(t, strings.HasPrefix(secret, token.Prefix))
	assert.NotContains(t, token.Hash, secret)

	var stored models.APIToken
	require.NoError(t, f.dbc.NewSelect().Model(&stored).Where("id = ?", token.ID).Scan(ctx))
	assert.NotEqual(t, secret, stored.Hash)
	assert.NotContains(t, stored.Prefix, secret[len(token.Prefix):])
}

func TestAPIToken_VerifyAcceptsTheSecretAndNothingElse(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	token, secret, err := f.svc.Create(
		ctx,
		f.userID,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)

	got, user, err := f.svc.Verify(ctx, secret)
	require.NoError(t, err)
	assert.Equal(t, token.ID, got.ID)
	assert.Equal(t, f.userID, user.ID)

	for _, wrong := range []string{"", "rapua_", secret + "x", strings.TrimPrefix(secret, "rapua_"), token.Hash} {
		_, _, err := f.svc.Verify(ctx, wrong)
		require.ErrorIs(t, err, services.ErrAPITokenInvalid, "accepted %q", wrong)
	}
}

func TestAPIToken_RevokedTokenStopsWorking(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	token, secret, err := f.svc.Create(
		ctx,
		f.userID,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)

	require.NoError(t, f.svc.Revoke(ctx, f.userID, token.ID))

	_, _, err = f.svc.Verify(ctx, secret)
	require.ErrorIs(t, err, services.ErrAPITokenInvalid)
	require.ErrorIs(t, f.svc.Revoke(ctx, f.userID, token.ID), repositories.ErrAPITokenNotFound)

	tokens, err := f.svc.List(ctx, f.userID)
	require.NoError(t, err)
	assert.Empty(t, tokens, "a revoked token that was never used is not listed")

	used, _, err := f.svc.Create(
		ctx,
		f.userID,
		services.NewAPIToken{Name: "Used", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)
	f.svc.Touch(ctx, used)
	require.NoError(t, f.svc.Revoke(ctx, f.userID, used.ID))

	tokens, err = f.svc.List(ctx, f.userID)
	require.NoError(t, err)
	require.Len(t, tokens, 1, "a revoked token that was used stays, as history can name it")
	assert.True(t, tokens[0].Revoked())
}

func TestAPIToken_OnlyTheOwnerCanRevoke(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	token, secret, err := f.svc.Create(
		ctx,
		f.userID,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)

	require.ErrorIs(t, f.svc.Revoke(ctx, gofakeit.UUID(), token.ID), repositories.ErrAPITokenNotFound)
	_, _, err = f.svc.Verify(ctx, secret)
	require.NoError(t, err)
}

func TestAPIToken_HasOnlyTheScopesChosen(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	editor, secret, err := f.svc.Create(ctx, f.userID, services.NewAPIToken{
		Name:      "Editor",
		Scopes:    []string{models.ScopeGamesUpdate, models.ScopeGamesUpdate},
		AllQuests: true,
	})
	require.NoError(t, err)
	assert.Equal(t, models.StrArray{models.ScopeGamesUpdate}, editor.Scopes)

	stored, _, err := f.svc.Verify(ctx, secret)
	require.NoError(t, err)
	for _, scope := range models.APITokenScopes() {
		assert.Equal(t, scope == models.ScopeGamesUpdate, stored.Can(scope), scope)
	}
}

func TestAPIToken_CreateRefuses(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	stranger := &models.Quest{ID: gofakeit.UUID(), UserID: gofakeit.UUID(), Name: "Someone else's"}
	strangerUser := &models.User{ID: stranger.UserID, Name: "Other", Email: gofakeit.Email()}
	_, err := f.dbc.NewInsert().Model(strangerUser).Exec(ctx)
	require.NoError(t, err)
	_, err = f.dbc.NewInsert().Model(stranger).Exec(ctx)
	require.NoError(t, err)

	tests := []struct {
		name string
		spec services.NewAPIToken
		want error
	}{
		{
			"no name",
			services.NewAPIToken{Name: "  ", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
			services.ErrAPITokenName,
		},
		{"long name", services.NewAPIToken{Name: strings.Repeat("a", 101), AllQuests: true}, services.ErrAPITokenName},
		{
			"selected but none chosen",
			services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}},
			services.ErrAPITokenNoGames,
		},
		{"no permission", services.NewAPIToken{Name: "Claude", AllQuests: true}, services.ErrAPITokenNoScopes},
		{"unknown permission", services.NewAPIToken{
			Name: "Claude", Scopes: []string{"games:delete"}, AllQuests: true,
		}, services.ErrAPITokenScope},
		{"someone else's game", services.NewAPIToken{
			Name: "Claude", Scopes: []string{models.ScopeGamesRead}, QuestIDs: []string{f.quests[0], stranger.ID},
		}, services.ErrAPITokenGame},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := f.svc.Create(ctx, f.userID, tt.spec)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestAPIToken_SelectedGamesAndGrant(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	token, _, err := f.svc.Create(ctx, f.userID, services.NewAPIToken{
		Name: "Claude", Scopes: []string{models.ScopeGamesRead}, QuestIDs: []string{f.quests[0], f.quests[0]},
	})
	require.NoError(t, err)

	ok, err := f.svc.Allows(ctx, token, f.quests[0])
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = f.svc.Allows(ctx, token, f.quests[1])
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, f.svc.Grant(ctx, token, f.quests[1]))
	require.NoError(t, f.svc.Grant(ctx, token, f.quests[1]), "granting twice is not an error")
	ok, err = f.svc.Allows(ctx, token, f.quests[1])
	require.NoError(t, err)
	assert.True(t, ok)

	tokens, err := f.svc.List(ctx, f.userID)
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	assert.ElementsMatch(t, f.quests, tokens[0].QuestIDs)
}

func TestAPIToken_AllGamesReachesGamesMadeLater(t *testing.T) {
	f := setupAPITokens(t)
	token, _, err := f.svc.Create(
		context.Background(),
		f.userID,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)

	ok, err := f.svc.Allows(context.Background(), token, gofakeit.UUID())
	require.NoError(t, err)
	assert.True(t, ok)
}

func (f apiTokenFixture) principal(t *testing.T, spec services.NewAPIToken) services.Principal {
	t.Helper()
	ctx := context.Background()
	_, secret, err := f.svc.Create(ctx, f.userID, spec)
	require.NoError(t, err)
	token, user, err := f.svc.Verify(ctx, secret)
	require.NoError(t, err)
	return services.Principal{User: user, Token: token}
}

func TestGameAPI_ListGamesFollowsTheTokensGames(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	all, err := f.games.ListGames(
		ctx,
		f.principal(t, services.NewAPIToken{Name: "All", Scopes: []string{models.ScopeGamesRead}, AllQuests: true}),
	)
	require.NoError(t, err)
	assert.Len(t, all, 2)

	some, err := f.games.ListGames(ctx, f.principal(t, services.NewAPIToken{
		Name: "One", Scopes: []string{models.ScopeGamesRead}, QuestIDs: []string{f.quests[1]},
	}))
	require.NoError(t, err)
	require.Len(t, some, 1)
	assert.Equal(t, f.quests[1], some[0].ID)
	assert.Equal(t, "Garden hunt", some[0].Name)
	assert.Equal(t, models.Closed.String(), some[0].Status)
}

func TestGameAPI_GetGameRefuses(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	other := &models.User{ID: gofakeit.UUID(), Name: "Other", Email: gofakeit.Email()}
	_, err := f.dbc.NewInsert().Model(other).Exec(ctx)
	require.NoError(t, err)
	theirs := &models.Quest{ID: gofakeit.UUID(), UserID: other.ID, Name: "Theirs"}
	_, err = f.dbc.NewInsert().Model(theirs).Exec(ctx)
	require.NoError(t, err)

	p := f.principal(
		t,
		services.NewAPIToken{Name: "One", Scopes: []string{models.ScopeGamesRead}, QuestIDs: []string{f.quests[0]}},
	)

	_, err = f.games.GetGame(ctx, p, theirs.ID)
	require.ErrorIs(t, err, services.ErrAPIGameNotFound, "someone else's game reads as missing")
	_, err = f.games.GetGame(ctx, p, gofakeit.UUID())
	require.ErrorIs(t, err, services.ErrAPIGameNotFound)
	_, err = f.games.GetGame(ctx, p, f.quests[1])
	require.ErrorIs(t, err, services.ErrAPIGameScope)

	template := &models.Quest{ID: gofakeit.UUID(), UserID: f.userID, Name: "Template", IsTemplate: true}
	_, err = f.dbc.NewInsert().Model(template).Exec(ctx)
	require.NoError(t, err)
	everything := f.principal(
		t,
		services.NewAPIToken{Name: "All", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	_, err = f.games.GetGame(ctx, everything, template.ID)
	require.ErrorIs(t, err, services.ErrAPIScope, "templates need their own permission")
}

func TestGameAPI_TemplatesNeedTheirOwnPermission(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()

	templateID := f.importGame(t, "Template")
	_, err := f.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("is_template = ?", true).Where("id = ?", templateID).Exec(ctx)
	require.NoError(t, err)

	without := f.principal(
		t,
		services.NewAPIToken{Name: "Games", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	games, err := f.games.ListGames(ctx, without)
	require.NoError(t, err)
	assert.Len(t, games, 2, "no templates without the permission")

	// Templates sit outside the game selection, so a narrow token still reads them.
	with := f.principal(t, services.NewAPIToken{
		Name: "Templates", Scopes: []string{models.ScopeGamesRead, models.ScopeTemplatesRead},
		QuestIDs: []string{f.quests[0]},
	})
	games, err = f.games.ListGames(ctx, with)
	require.NoError(t, err)
	require.Len(t, games, 2)
	assert.Equal(t, f.quests[0], games[0].ID)
	assert.Equal(t, templateID, games[1].ID)
	assert.True(t, games[1].Template)

	_, err = f.games.GetGame(ctx, with, templateID)
	require.NoError(t, err)
}

// importGame makes a complete game, since an export needs a root objective and settings.
func (f apiTokenFixture) importGame(t *testing.T, name string) string {
	t.Helper()
	return f.importDoc(t, minimalValidDoc(name))
}

func (f apiTokenFixture) importDoc(t *testing.T, doc *game.GameDoc) string {
	t.Helper()
	importer := services.NewImportService(
		slog.Default(), db.NewTransactor(f.dbc), repositories.NewQuestRepository(f.dbc),
		repositories.NewQuestSettingsRepository(f.dbc), repositories.NewObjectiveRepository(f.dbc),
		repositories.NewBlockRepository(f.dbc, repositories.NewBlockStateRepository(f.dbc)),
		repositories.NewTrashedStateRepository(),
		repositories.NewPublishedQuestRepository(f.dbc),
	)
	created, err := importer.ImportCreate(context.Background(), f.userID, doc)
	require.NoError(t, err)
	return created.QuestID
}

func TestGameAPI_GetAndLintAGame(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	questID := f.importGame(t, "Harbour walk")

	p := f.principal(t, services.NewAPIToken{Name: "All", Scopes: []string{models.ScopeGamesRead}, AllQuests: true})
	doc, err := f.games.GetGame(ctx, p, questID)
	require.NoError(t, err)
	assert.Equal(t, questID, doc.ID)
	assert.Equal(t, "Harbour walk", doc.Name)

	result, err := f.games.LintGame(ctx, p, questID)
	require.NoError(t, err)
	assert.True(t, result.IsValid())
}

func TestAPIToken_TouchRecordsUse(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	_, secret, err := f.svc.Create(
		ctx,
		f.userID,
		services.NewAPIToken{Name: "Claude", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	require.NoError(t, err)

	token, _, err := f.svc.Verify(ctx, secret)
	require.NoError(t, err)
	require.True(t, token.LastUsedAt.Time.IsZero())

	f.svc.Touch(ctx, token)

	token, _, err = f.svc.Verify(ctx, secret)
	require.NoError(t, err)
	assert.False(t, token.LastUsedAt.Time.IsZero())
}
