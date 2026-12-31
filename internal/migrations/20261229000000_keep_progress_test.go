package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

var progressTables = []string{"run_block_states", "objective_context_completions", "section_finishes", "uploads"}

type shape struct{ columns, parents, indexes []string }

func tableShape(t *testing.T, dbc *bun.DB, table string) shape {
	t.Helper()
	ctx := context.Background()
	var got shape
	require.NoError(t, dbc.NewRaw(`SELECT name FROM pragma_table_info(?) ORDER BY name`, table).Scan(ctx, &got.columns))
	require.NoError(t, dbc.NewRaw(
		`SELECT "table" FROM pragma_foreign_key_list(?) ORDER BY "table"`, table).Scan(ctx, &got.parents))
	require.NoError(t, dbc.NewRaw(
		`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = ? AND sql IS NOT NULL ORDER BY name`,
		table).Scan(ctx, &got.indexes))
	return got
}

func TestKeepProgressMigration_DropsOnlyTheKeysToContent(t *testing.T) {
	ctx := context.Background()
	dbc := m20260827_setupDBThrough(t, "20261215000000")
	historyQuest(t, dbc)

	before := map[string]shape{}
	for _, table := range progressTables {
		before[table] = tableShape(t, dbc, table)
	}

	for _, insert := range []string{
		`INSERT INTO "objectives" ("id", "quest_id", "slug", "title") VALUES ('o', 'q', 'o', 'O')`,
		`INSERT INTO "blocks" ("id", "owner_id", "type") VALUES ('b', 'o', 'text')`,
		`INSERT INTO "run_block_states" ("run_code", "block_id", "points_awarded") VALUES ('ABCDEF', 'b', 3)`,
		`INSERT INTO "objective_context_completions" ("run_code", "objective_id", "context") VALUES ('ABCDEF', 'o', 'proof')`,
		`INSERT INTO "section_finishes" ("run_code", "objective_id") VALUES ('ABCDEF', 'o')`,
		`INSERT INTO "uploads" ("id", "original_url", "run_code", "block_id", "storage")
			VALUES ('u', '/static/uploads/a.jpg', 'ABCDEF', 'b', 'local')`,
	} {
		_, err := dbc.ExecContext(ctx, insert)
		require.NoError(t, err, insert)
	}

	require.NoError(t, m20261229000000_up(ctx, dbc))

	for _, table := range progressTables {
		after := tableShape(t, dbc, table)
		assert.Equal(t, before[table].columns, after.columns, table)
		assert.Equal(t, before[table].indexes, after.indexes, table)
		assert.NotContains(t, after.parents, "blocks", table)
		assert.NotContains(t, after.parents, "objectives", table)
		assert.Contains(t, after.parents, "runs", table)
		assert.Equal(t, 1, count(t, dbc, table), table)
	}

	_, err := dbc.ExecContext(ctx, `DELETE FROM "blocks"`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `DELETE FROM "objectives"`)
	require.NoError(t, err)
	for _, table := range progressTables {
		assert.Equal(t, 1, count(t, dbc, table), "%s outlives its content", table)
	}

	_, err = dbc.ExecContext(ctx, `DELETE FROM "runs"`)
	require.NoError(t, err)
	for _, table := range progressTables {
		assert.Zero(t, count(t, dbc, table), "%s still goes with its run", table)
	}
}
