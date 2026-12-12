package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261024000000_up, m20261024000000_down)
}

// user_id has no constraint as the log dies with its quest. undoes has none so
// pruning an old entry is not blocked by a pointer.
func m20261024000000_up(ctx context.Context, db *bun.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "quest_edits" (
		"id" INTEGER PRIMARY KEY AUTOINCREMENT,
		"quest_id" VARCHAR(36) NOT NULL REFERENCES "quests"("id") ON DELETE CASCADE,
		"user_id" VARCHAR(36) NOT NULL,
		"created_at" DATETIME NOT NULL,
		"doc" BLOB NOT NULL,
		"hash" VARCHAR(64) NOT NULL,
		"changes" TEXT NOT NULL DEFAULT '[]',
		"undoes" INTEGER,
		"note" VARCHAR(255) NOT NULL DEFAULT ''
	)`); err != nil {
		return fmt.Errorf("creating quest_edits: %w", err)
	}

	if _, err := db.ExecContext(
		ctx,
		`CREATE INDEX IF NOT EXISTS "idx_quest_edits_quest_id_id" ON "quest_edits" ("quest_id", "id")`,
	); err != nil {
		return fmt.Errorf("indexing quest_edits.quest_id: %w", err)
	}
	return nil
}

// A down loses history that cannot be rebuilt.
func m20261024000000_down(ctx context.Context, db *bun.DB) error {
	if _, err := db.ExecContext(ctx, `DROP INDEX IF EXISTS "idx_quest_edits_quest_id_id"`); err != nil {
		return fmt.Errorf("dropping quest_edits index: %w", err)
	}
	if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS "quest_edits"`); err != nil {
		return fmt.Errorf("dropping quest_edits: %w", err)
	}
	return nil
}
