package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuestEditsVia_IsRepeatable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261215000000")
	ctx := context.Background()

	assert.True(t, columnExists(ctx, dbc, "quest_edits", "via"))
	require.NoError(t, m20261215000000_up(ctx, dbc))
	require.NoError(t, m20261215000000_down(ctx, dbc))
	require.NoError(t, m20261215000000_down(ctx, dbc))
	assert.False(t, columnExists(ctx, dbc, "quest_edits", "via"))
	require.NoError(t, m20261215000000_up(ctx, dbc))
	assert.True(t, columnExists(ctx, dbc, "quest_edits", "via"))
}
