package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPITokens_CreatesTheTables(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261214000000")
	ctx := context.Background()

	assert.True(t, tableExists(ctx, dbc, "api_tokens"))
	assert.True(t, tableExists(ctx, dbc, "api_token_quests"))
}

func TestAPITokens_DeletingAUserOrGameCascades(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261214000000")
	ctx := context.Background()

	for _, stmt := range []string{
		`INSERT INTO users (id, email, name) VALUES ('u1', 'a@example.com', 'A')`,
		`INSERT INTO quests (id, user_id, name) VALUES ('q1', 'u1', 'Q')`,
		`INSERT INTO api_tokens (id, user_id, name, prefix, hash) VALUES ('t1', 'u1', 'T', 'rapua_abcd', 'h1')`,
		`INSERT INTO api_token_quests (token_id, quest_id) VALUES ('t1', 'q1')`,
	} {
		_, err := dbc.ExecContext(ctx, stmt)
		require.NoError(t, err, stmt)
	}

	_, err := dbc.ExecContext(ctx, `DELETE FROM quests WHERE id = 'q1'`)
	require.NoError(t, err)
	var listed int
	require.NoError(t, dbc.NewRaw(`SELECT COUNT(*) FROM api_token_quests`).Scan(ctx, &listed))
	assert.Zero(t, listed)

	_, err = dbc.ExecContext(ctx, `DELETE FROM users WHERE id = 'u1'`)
	require.NoError(t, err)
	var tokens int
	require.NoError(t, dbc.NewRaw(`SELECT COUNT(*) FROM api_tokens`).Scan(ctx, &tokens))
	assert.Zero(t, tokens)
}

func TestAPITokens_IsRepeatable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261214000000")
	ctx := context.Background()

	require.NoError(t, m20261214000000_up(ctx, dbc))
	require.NoError(t, m20261214000000_down(ctx, dbc))
	require.NoError(t, m20261214000000_down(ctx, dbc))
	assert.False(t, tableExists(ctx, dbc, "api_tokens"))
	require.NoError(t, m20261214000000_up(ctx, dbc))
	assert.True(t, tableExists(ctx, dbc, "api_tokens"))
}
