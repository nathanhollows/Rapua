package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuestEditsMergedMigration_AddsColumnDefaultingToOne(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261025000000")
	ctx := context.Background()
	assert.True(t, columnExists(ctx, dbc, "quest_edits", "merged"))

	_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES ('u', 'u@example.com')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "quests" ("id", "name", "user_id") VALUES ('q', 'Quest', 'u')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx,
		`INSERT INTO "quest_edits" ("quest_id", "user_id", "created_at", "doc", "hash") `+
			`VALUES ('q', 'u', current_timestamp, x'00', 'h')`)
	require.NoError(t, err)

	var merged int
	require.NoError(t, dbc.NewRaw(`SELECT "merged" FROM "quest_edits"`).Scan(ctx, &merged))
	assert.Equal(t, 1, merged, "an entry never merged stands for itself")
}

func TestQuestEditsMergedMigration_DownDropsColumn(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261025000000")
	ctx := context.Background()

	require.NoError(t, m20261025000000_down(ctx, dbc))

	assert.False(t, columnExists(ctx, dbc, "quest_edits", "merged"))
}

// A retry after a partial failure must not error.
func TestQuestEditsMergedMigration_IsRepeatable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261025000000")
	ctx := context.Background()

	require.NoError(t, m20261025000000_up(ctx, dbc))
	require.NoError(t, m20261025000000_down(ctx, dbc))
	require.NoError(t, m20261025000000_down(ctx, dbc))
	require.NoError(t, m20261025000000_up(ctx, dbc))
	assert.True(t, columnExists(ctx, dbc, "quest_edits", "merged"))
}
