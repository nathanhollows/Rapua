package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261025000000_up, m20261025000000_down)
}

func m20261025000000_up(ctx context.Context, db *bun.DB) error {
	if columnExists(ctx, db, "quest_edits", "merged") {
		return nil
	}
	if _, err := db.ExecContext(ctx,
		`ALTER TABLE "quest_edits" ADD COLUMN "merged" INTEGER NOT NULL DEFAULT 1`); err != nil {
		return fmt.Errorf("adding quest_edits.merged: %w", err)
	}
	return nil
}

func m20261025000000_down(ctx context.Context, db *bun.DB) error {
	if !columnExists(ctx, db, "quest_edits", "merged") {
		return nil
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE "quest_edits" DROP COLUMN "merged"`); err != nil {
		return fmt.Errorf("dropping quest_edits.merged: %w", err)
	}
	return nil
}
