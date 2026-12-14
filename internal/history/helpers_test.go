package history_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/migrations"
	"github.com/nathanhollows/Rapua/v8/internal/testdb"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"
)

func setupDB(t *testing.T) (*bun.DB, func()) {
	t.Helper()
	t.Setenv("DB_CONNECTION", "file::memory:?cache=shared")
	t.Setenv("DB_TYPE", "sqlite3")
	dbc := db.MustOpen(slog.New(slog.DiscardHandler))
	ctx := context.Background()

	migrator := migrate.NewMigrator(dbc, migrations.Migrations)
	if err := migrator.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrator.Lock(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := migrator.Unlock(ctx); err != nil {
			t.Fatal(err)
		}
	}()
	if _, err := migrator.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	return dbc, func() {
		testdb.WipeData(t, dbc)
		dbc.Close()
	}
}

func insertTestUser(t *testing.T, dbc *bun.DB, userID string) {
	t.Helper()
	user := &models.User{ID: userID, Name: gofakeit.Name(), Email: gofakeit.Email()}
	_, err := dbc.NewInsert().Model(user).
		On("CONFLICT (\"id\") DO NOTHING").
		Exec(context.Background())
	if err != nil {
		t.Fatalf("insertTestUser: %v", err)
	}
}

// docWithObjective has one objective with an interactive proof block and a
// reveal, which is the least a game needs to pass lint.
func docWithObjective(slug, title string) *game.GameDoc {
	return &game.GameDoc{
		Rapua:    "v8",
		Name:     "Hunt",
		Settings: game.SettingsDoc{EnablePoints: true},
		Start:    []game.BlockDoc{},
		Finish:   []game.BlockDoc{},
		Structure: game.ObjectiveDoc{
			Slug:    "root",
			Title:   "Hunt",
			Routing: game.RouteStrategyOrdered,
			Children: []game.ObjectiveDoc{{
				Slug:  slug,
				Title: title,
				Proof: game.ObjectiveContextDoc{
					Blocks: []game.BlockDoc{{"type": "free_text", "prompt": "What is the answer?"}},
				},
				Reveal: game.ObjectiveContextDoc{
					Blocks: []game.BlockDoc{{"type": "text", "content": "You found it!"}},
				},
			}},
		},
	}
}
