package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261027000000_up, m20261027000000_down)
}

// ref_id has no constraint as its target is already deleted. run_code cascades
// so a deleted team leaves no answers behind.
func m20261027000000_up(ctx context.Context, db *bun.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "trashed_state" (
		"id" INTEGER PRIMARY KEY AUTOINCREMENT,
		"quest_id" VARCHAR(36) NOT NULL REFERENCES "quests"("id") ON DELETE CASCADE,
		"run_code" VARCHAR REFERENCES "runs"("code") ON DELETE CASCADE,
		"kind" VARCHAR(32) NOT NULL,
		"ref_id" VARCHAR(36) NOT NULL,
		"data" TEXT NOT NULL,
		"trashed_at" DATETIME NOT NULL DEFAULT current_timestamp
	)`); err != nil {
		return fmt.Errorf("creating trashed_state: %w", err)
	}
	if _, err := db.ExecContext(
		ctx, `CREATE INDEX IF NOT EXISTS "idx_trashed_state_ref_id" ON "trashed_state" ("ref_id")`,
	); err != nil {
		return fmt.Errorf("indexing trashed_state.ref_id: %w", err)
	}
	if _, err := db.ExecContext(
		ctx, `CREATE INDEX IF NOT EXISTS "idx_trashed_state_trashed_at" ON "trashed_state" ("trashed_at")`,
	); err != nil {
		return fmt.Errorf("indexing trashed_state.trashed_at: %w", err)
	}
	return nil
}

func m20261027000000_down(ctx context.Context, db *bun.DB) error {
	if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS "trashed_state"`); err != nil {
		return fmt.Errorf("dropping trashed_state: %w", err)
	}
	return nil
}
