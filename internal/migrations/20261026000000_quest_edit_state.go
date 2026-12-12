package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261026000000_up, m20261026000000_down)
}

// One document per quest rather than per entry: only the latest is ever read.
// Dropping the column also compacts the table.
func m20261026000000_up(ctx context.Context, db *bun.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "quest_edit_state" (
		"quest_id" VARCHAR(36) PRIMARY KEY REFERENCES "quests"("id") ON DELETE CASCADE,
		"edit_id" INTEGER NOT NULL,
		"hash" VARCHAR(64) NOT NULL,
		"doc" BLOB NOT NULL
	)`); err != nil {
		return fmt.Errorf("creating quest_edit_state: %w", err)
	}

	if !columnExists(ctx, db, "quest_edits", "doc") {
		return nil
	}
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO "quest_edit_state" ("quest_id", "edit_id", "hash", "doc")
		SELECT "quest_id", "id", "hash", "doc" FROM "quest_edits"
		WHERE "id" IN (SELECT max("id") FROM "quest_edits" GROUP BY "quest_id") AND length("doc") > 0`); err != nil {
		return fmt.Errorf("keeping each quest's latest document: %w", err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE "quest_edits" DROP COLUMN "doc"`); err != nil {
		return fmt.Errorf("dropping quest_edits.doc: %w", err)
	}
	return nil
}

// Only each quest's newest entry gets a document back.
func m20261026000000_down(ctx context.Context, db *bun.DB) error {
	if !columnExists(ctx, db, "quest_edits", "doc") {
		if _, err := db.ExecContext(ctx,
			`ALTER TABLE "quest_edits" ADD COLUMN "doc" BLOB NOT NULL DEFAULT x''`); err != nil {
			return fmt.Errorf("adding quest_edits.doc: %w", err)
		}
	}
	if tableExists(ctx, db, "quest_edit_state") {
		if _, err := db.ExecContext(ctx, `UPDATE "quest_edits" SET "doc" =
			(SELECT "doc" FROM "quest_edit_state" WHERE "quest_edit_state"."edit_id" = "quest_edits"."id")
			WHERE "id" IN (SELECT "edit_id" FROM "quest_edit_state")`); err != nil {
			return fmt.Errorf("restoring each quest's latest document: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS "quest_edit_state"`); err != nil {
		return fmt.Errorf("dropping quest_edit_state: %w", err)
	}
	return nil
}
