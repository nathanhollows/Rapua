package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrashedStateMigration_CreatesTheTable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261027000000")

	assert.True(t, tableExists(context.Background(), dbc, "trashed_state"))
}

// Otherwise an undo could restore answers for a team that no longer exists.
func TestTrashedStateMigration_ADeletedRunTakesItsStateWithIt(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261027000000")
	ctx := context.Background()
	_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES ('u', 'u@example.com')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "quests" ("id", "name", "user_id") VALUES ('q', 'Quest', 'u')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx,
		`INSERT INTO "runs" ("id", "code", "name", "quest_id") VALUES ('r', 'ABCDEF', 'Run', 'q')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "trashed_state" ("quest_id", "run_code", "kind", "ref_id", "data")
		VALUES ('q', 'ABCDEF', 'block_state', 'b', '{}'), ('q', NULL, 'upload_link', 'b', '{}')`)
	require.NoError(t, err)

	_, err = dbc.ExecContext(ctx, `DELETE FROM "runs" WHERE "code" = 'ABCDEF'`)
	require.NoError(t, err)

	var kinds []string
	require.NoError(t, dbc.NewRaw(`SELECT kind FROM trashed_state`).Scan(ctx, &kinds))
	assert.Equal(t, []string{"upload_link"}, kinds)
}
