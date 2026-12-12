package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuestEditsMigration_CreatesTable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")

	assert.True(t, tableExists(context.Background(), dbc, "quest_edits"))
}

func TestQuestEditsMigration_DownDropsTable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()

	require.NoError(t, m20261024000000_down(ctx, dbc))

	assert.False(t, tableExists(ctx, dbc, "quest_edits"))
}

// A retry after a partial failure must not error.
func TestQuestEditsMigration_IsRepeatable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()

	require.NoError(t, m20261024000000_up(ctx, dbc))
	require.NoError(t, m20261024000000_down(ctx, dbc))
	require.NoError(t, m20261024000000_down(ctx, dbc))
	require.NoError(t, m20261024000000_up(ctx, dbc))
	assert.True(t, tableExists(ctx, dbc, "quest_edits"))
}

func TestQuestEditsMigration_CascadesWithTheQuest(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261024000000")
	ctx := context.Background()

	_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES ('u', 'u@example.com')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "quests" ("id", "name", "user_id") VALUES ('q', 'Quest', 'u')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx,
		`INSERT INTO "quest_edits" ("quest_id", "user_id", "created_at", "doc", "hash") `+
			`VALUES ('q', 'u', current_timestamp, x'00', 'h')`)
	require.NoError(t, err)

	_, err = dbc.ExecContext(ctx, `DELETE FROM "quests" WHERE "id" = 'q'`)
	require.NoError(t, err)

	var left int
	require.NoError(t, dbc.NewRaw(`SELECT count(*) FROM "quest_edits"`).Scan(ctx, &left))
	assert.Zero(t, left)
}
