package migrations //nolint:testpackage // testing unexported migration helpers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuestEditStateMigration_NewDatabasesHaveTheTableAndNoDocumentColumn(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261026000000")
	ctx := context.Background()

	assert.True(t, tableExists(ctx, dbc, "quest_edit_state"))
	assert.False(t, columnExists(ctx, dbc, "quest_edits", "doc"))
}

// The next edit of an existing log is compared with its newest document.
func TestQuestEditStateMigration_KeepsEachQuestsNewestDocumentAndNoOther(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261025000000")
	ctx := context.Background()
	for _, q := range []string{"q1", "q2"} {
		_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES (?, ?)`, "u-"+q, q+"@example.com")
		require.NoError(t, err)
		_, err = dbc.ExecContext(ctx,
			`INSERT INTO "quests" ("id", "name", "user_id") VALUES (?, 'Quest', ?)`, q, "u-"+q)
		require.NoError(t, err)
	}
	insert := func(quest, hash, doc string) {
		_, err := dbc.ExecContext(ctx, `INSERT INTO "quest_edits" ("quest_id", "user_id", "created_at", "doc", "hash")
			VALUES (?, 'u', current_timestamp, ?, ?)`, quest, []byte(doc), hash)
		require.NoError(t, err)
	}
	insert("q1", "old", "q1 old document")
	insert("q1", "new", "q1 new document")
	insert("q2", "only", "q2 document")

	require.NoError(t, m20261026000000_up(ctx, dbc))

	type state struct {
		QuestID string `bun:"quest_id"`
		Hash    string `bun:"hash"`
		Doc     string `bun:"doc"`
	}
	var states []state
	require.NoError(t, dbc.NewRaw(
		`SELECT quest_id, hash, CAST(doc AS TEXT) AS doc FROM quest_edit_state ORDER BY quest_id`,
	).Scan(ctx, &states))
	assert.Equal(t, []state{
		{QuestID: "q1", Hash: "new", Doc: "q1 new document"},
		{QuestID: "q2", Hash: "only", Doc: "q2 document"},
	}, states)
	assert.False(t, columnExists(ctx, dbc, "quest_edits", "doc"))
	var entries int
	require.NoError(t, dbc.NewRaw(`SELECT count(*) FROM quest_edits`).Scan(ctx, &entries))
	assert.Equal(t, 3, entries, "no entry was lost")
}

func TestQuestEditStateMigration_DownPutsTheDocumentBackOnTheNewestEntry(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261025000000")
	ctx := context.Background()
	_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES ('u', 'u@example.com')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "quests" ("id", "name", "user_id") VALUES ('q', 'Quest', 'u')`)
	require.NoError(t, err)
	for _, doc := range []string{"first", "second"} {
		_, err = dbc.ExecContext(ctx, `INSERT INTO "quest_edits" ("quest_id", "user_id", "created_at", "doc", "hash")
			VALUES ('q', 'u', current_timestamp, ?, ?)`, []byte(doc), doc)
		require.NoError(t, err)
	}
	require.NoError(t, m20261026000000_up(ctx, dbc))

	require.NoError(t, m20261026000000_down(ctx, dbc))

	assert.False(t, tableExists(ctx, dbc, "quest_edit_state"))
	var docs []string
	require.NoError(t, dbc.NewRaw(`SELECT CAST(doc AS TEXT) FROM quest_edits ORDER BY id`).Scan(ctx, &docs))
	assert.Equal(t, []string{"", "second"}, docs)
}

func TestQuestEditStateMigration_IsRepeatable(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261026000000")
	ctx := context.Background()

	require.NoError(t, m20261026000000_up(ctx, dbc))
	require.NoError(t, m20261026000000_down(ctx, dbc))
	require.NoError(t, m20261026000000_down(ctx, dbc))
	require.NoError(t, m20261026000000_up(ctx, dbc))
	assert.True(t, tableExists(ctx, dbc, "quest_edit_state"))
	assert.False(t, columnExists(ctx, dbc, "quest_edits", "doc"))
}

func TestQuestEditStateMigration_CascadesWithTheQuest(t *testing.T) {
	dbc := m20260827_setupDBThrough(t, "20261026000000")
	ctx := context.Background()
	_, err := dbc.ExecContext(ctx, `INSERT INTO "users" ("id", "email") VALUES ('u', 'u@example.com')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx, `INSERT INTO "quests" ("id", "name", "user_id") VALUES ('q', 'Quest', 'u')`)
	require.NoError(t, err)
	_, err = dbc.ExecContext(ctx,
		`INSERT INTO "quest_edit_state" ("quest_id", "edit_id", "hash", "doc") VALUES ('q', 1, 'h', x'00')`)
	require.NoError(t, err)

	_, err = dbc.ExecContext(ctx, `DELETE FROM "quests" WHERE "id" = 'q'`)
	require.NoError(t, err)

	var left int
	require.NoError(t, dbc.NewRaw(`SELECT count(*) FROM quest_edit_state`).Scan(ctx, &left))
	assert.Zero(t, left)
}
