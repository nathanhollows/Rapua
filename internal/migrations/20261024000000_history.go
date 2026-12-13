package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261024000000_up, m20261024000000_down)
}

// m20261024000000_up creates the edit history and the run progress set aside
// when something is deleted, so an undo can bring both back.
//
// quest_edits.user_id has no constraint as the log dies with its quest, and
// undoes has none so merging away an old entry is not blocked by a pointer.
// first_at and abandoned keep what merging would otherwise lose: when a run of
// edits began, and that a run which came to nothing happened at all.
//
// quest_edit_state holds one document per quest, as only the latest is read.
//
// trashed_state.ref_id has no constraint as its target is already deleted.
// run_code cascades so a deleted team leaves no answers behind.
func m20261024000000_up(ctx context.Context, db *bun.DB) error {
	statements := []struct{ step, sql string }{
		{"creating quest_edits", `CREATE TABLE IF NOT EXISTS "quest_edits" (
			"id" INTEGER PRIMARY KEY AUTOINCREMENT,
			"quest_id" VARCHAR(36) NOT NULL REFERENCES "quests"("id") ON DELETE CASCADE,
			"user_id" VARCHAR(36) NOT NULL,
			"created_at" DATETIME NOT NULL,
			"hash" VARCHAR(64) NOT NULL,
			"changes" TEXT NOT NULL DEFAULT '[]',
			"undoes" INTEGER,
			"merged" INTEGER NOT NULL DEFAULT 1,
			"first_at" DATETIME,
			"abandoned" BOOLEAN NOT NULL DEFAULT FALSE,
			"note" VARCHAR(255) NOT NULL DEFAULT ''
		)`},
		{"indexing quest_edits.quest_id",
			`CREATE INDEX IF NOT EXISTS "idx_quest_edits_quest_id_id" ON "quest_edits" ("quest_id", "id")`},
		{"creating quest_edit_state", `CREATE TABLE IF NOT EXISTS "quest_edit_state" (
			"quest_id" VARCHAR(36) PRIMARY KEY REFERENCES "quests"("id") ON DELETE CASCADE,
			"edit_id" INTEGER NOT NULL,
			"hash" VARCHAR(64) NOT NULL,
			"doc" BLOB NOT NULL
		)`},
		{"creating trashed_state", `CREATE TABLE IF NOT EXISTS "trashed_state" (
			"id" INTEGER PRIMARY KEY AUTOINCREMENT,
			"quest_id" VARCHAR(36) NOT NULL REFERENCES "quests"("id") ON DELETE CASCADE,
			"run_code" VARCHAR REFERENCES "runs"("code") ON DELETE CASCADE,
			"kind" VARCHAR(32) NOT NULL,
			"ref_id" VARCHAR(36) NOT NULL,
			"data" TEXT NOT NULL,
			"trashed_at" DATETIME NOT NULL DEFAULT current_timestamp
		)`},
		{"indexing trashed_state.ref_id",
			`CREATE INDEX IF NOT EXISTS "idx_trashed_state_ref_id" ON "trashed_state" ("ref_id")`},
	}
	for _, s := range statements {
		if _, err := db.ExecContext(ctx, s.sql); err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
	}
	return nil
}

// A down loses history and set-aside progress that cannot be rebuilt.
func m20261024000000_down(ctx context.Context, db *bun.DB) error {
	statements := []struct{ step, sql string }{
		{"dropping trashed_state", `DROP TABLE IF EXISTS "trashed_state"`},
		{"dropping quest_edit_state", `DROP TABLE IF EXISTS "quest_edit_state"`},
		{"dropping quest_edits index", `DROP INDEX IF EXISTS "idx_quest_edits_quest_id_id"`},
		{"dropping quest_edits", `DROP TABLE IF EXISTS "quest_edits"`},
	}
	for _, s := range statements {
		if _, err := db.ExecContext(ctx, s.sql); err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
	}
	return nil
}
