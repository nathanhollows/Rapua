package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

var historyTables = []string{"quest_edits", "quest_edit_state", "trashed_state"}

func historyQuest(t *testing.T, dbc *bun.DB) {
	t.Helper()
	ctx := context.Background()
	_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES ('u', 'u@example.com')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "quests" ("id", "name", "user_id") VALUES ('q', 'Quest', 'u')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx,
		`INSERT INTO "runs" ("id", "code", "name", "quest_id") VALUES ('r', 'ABCDEF', 'Run', 'q')`)
	require.NoError(t, err)
}

func count(t *testing.T, dbc *bun.DB, table string) int {
	t.Helper()
	var n int
	require.NoError(t, dbc.NewRaw(`SELECT count(*) FROM `+table).Scan(context.Background(), &n))
	return n
}

func TestHistoryMigration_CreatesEveryTable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()

	for _, table := range historyTables {
		assert.True(t, tableExists(ctx, dbc, table), table)
	}
	assert.False(t, columnExists(ctx, dbc, "quest_edits", "doc"), "documents live in quest_edit_state")
}

func TestHistoryMigration_AnEntryStandsForOneKeptEditUntilMerged(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()
	historyQuest(t, dbc)
	_, err := dbc.ExecContext(ctx,
		`INSERT INTO "quest_edits" ("quest_id", "user_id", "created_at", "hash") VALUES ('q', 'u', current_timestamp, 'h')`)
	require.NoError(t, err)

	var row struct {
		Merged    int     `bun:"merged"`
		FirstAt   *string `bun:"first_at"`
		Abandoned bool    `bun:"abandoned"`
	}
	require.NoError(t, dbc.NewRaw(`SELECT "merged", "first_at", "abandoned" FROM "quest_edits"`).Scan(ctx, &row))
	assert.Equal(t, 1, row.Merged)
	assert.Nil(t, row.FirstAt)
	assert.False(t, row.Abandoned)
}

func TestHistoryMigration_EverythingGoesWithTheQuest(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()
	historyQuest(t, dbc)
	for _, insert := range []string{
		`INSERT INTO "quest_edits" ("quest_id", "user_id", "created_at", "hash") VALUES ('q', 'u', current_timestamp, 'h')`,
		`INSERT INTO "quest_edit_state" ("quest_id", "edit_id", "hash", "doc") VALUES ('q', 1, 'h', x'00')`,
		`INSERT INTO "trashed_state" ("quest_id", "run_code", "kind", "ref_id", "data")
			VALUES ('q', NULL, 'upload_link', 'b', '{}')`,
	} {
		_, err := dbc.ExecContext(ctx, insert)
		require.NoError(t, err)
	}

	_, err := dbc.ExecContext(ctx, `DELETE FROM "quests" WHERE "id" = 'q'`)
	require.NoError(t, err)

	for _, table := range historyTables {
		assert.Zero(t, count(t, dbc, table), table)
	}
}

// Otherwise an undo could restore answers for a team that no longer exists.
func TestHistoryMigration_ADeletedRunTakesItsSetAsideStateWithIt(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()
	historyQuest(t, dbc)
	_, err := dbc.ExecContext(ctx, `INSERT INTO "trashed_state" ("quest_id", "run_code", "kind", "ref_id", "data")
		VALUES ('q', 'ABCDEF', 'block_state', 'b', '{}'), ('q', NULL, 'upload_link', 'b', '{}')`)
	require.NoError(t, err)

	_, err = dbc.ExecContext(ctx, `DELETE FROM "runs" WHERE "code" = 'ABCDEF'`)
	require.NoError(t, err)

	var kinds []string
	require.NoError(t, dbc.NewRaw(`SELECT kind FROM trashed_state`).Scan(ctx, &kinds))
	assert.Equal(t, []string{"upload_link"}, kinds)
}

func TestHistoryMigration_DownDropsEveryTable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()

	require.NoError(t, m20261024000000_down(ctx, dbc))

	for _, table := range historyTables {
		assert.False(t, tableExists(ctx, dbc, table), table)
	}
}

// A retry after a partial failure must not error.
func TestHistoryMigration_IsRepeatable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()

	require.NoError(t, m20261024000000_up(ctx, dbc))
	require.NoError(t, m20261024000000_down(ctx, dbc))
	require.NoError(t, m20261024000000_down(ctx, dbc))
	require.NoError(t, m20261024000000_up(ctx, dbc))
	for _, table := range historyTables {
		assert.True(t, tableExists(ctx, dbc, table), table)
	}
}
