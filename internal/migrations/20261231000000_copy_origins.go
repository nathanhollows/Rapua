package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// A separate table, so deleting and restoring a row cannot lose its origin.
var m20261231000000_statements = []string{
	`CREATE TABLE copy_origins (
		id VARCHAR(36) NOT NULL PRIMARY KEY,
		quest_id VARCHAR(36) NOT NULL REFERENCES quests(id) ON DELETE CASCADE,
		kind VARCHAR(16) NOT NULL,
		origin_id VARCHAR(36) NOT NULL
	)`,
	`CREATE INDEX idx_copy_origins_quest_id ON copy_origins (quest_id)`,
	`CREATE INDEX idx_copy_origins_origin_id ON copy_origins (origin_id)`,
}

func m20261231000000_up(ctx context.Context, db *bun.DB) error {
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, statement := range m20261231000000_statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("creating the record of copies: %w", err)
			}
		}
		return nil
	})
}

func m20261231000000_down(ctx context.Context, db *bun.DB) error {
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS copy_origins"); err != nil {
		return fmt.Errorf("dropping copy_origins: %w", err)
	}
	return nil
}

func init() {
	Migrations.MustRegister(m20261231000000_up, m20261231000000_down)
}
