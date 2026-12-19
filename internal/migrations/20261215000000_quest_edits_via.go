package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261215000000_up, m20261215000000_down)
}

// via names the API token behind a bulk change, so the history can say whose
// change it was and keep it whole.
func m20261215000000_up(ctx context.Context, db *bun.DB) error {
	if columnExists(ctx, db, "quest_edits", "via") {
		return nil
	}
	const add = `ALTER TABLE "quest_edits" ADD COLUMN "via" VARCHAR(100) NOT NULL DEFAULT ''`
	if _, err := db.ExecContext(ctx, add); err != nil {
		return fmt.Errorf("adding quest_edits.via: %w", err)
	}
	return nil
}

func m20261215000000_down(ctx context.Context, db *bun.DB) error {
	if !columnExists(ctx, db, "quest_edits", "via") {
		return nil
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE "quest_edits" DROP COLUMN "via"`); err != nil {
		return fmt.Errorf("dropping quest_edits.via: %w", err)
	}
	return nil
}
