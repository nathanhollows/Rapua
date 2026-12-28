package migrations

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261229000000_up, m20261229000000_down)
}

type m20261229000000_table struct {
	name    string
	create  string
	columns []string
	indexes []string
}

// Keys to runs and quests stay so that deleting either still takes the rows.
func m20261229000000_tables() []m20261229000000_table {
	return []m20261229000000_table{
		{
			name: "run_block_states",
			create: `CREATE TABLE "run_block_states_new" (
				"created_at" DATETIME NOT NULL DEFAULT current_timestamp,
				"updated_at" DATETIME NOT NULL DEFAULT current_timestamp,
				"run_code" VARCHAR NOT NULL REFERENCES "runs"("code") ON DELETE CASCADE,
				"block_id" VARCHAR(36) NOT NULL,
				"is_complete" BOOL,
				"points_awarded" INT,
				"player_data" JSONB,
				"quest_id" VARCHAR(36) NOT NULL DEFAULT '',
				PRIMARY KEY ("run_code", "block_id")
			)`,
			columns: []string{
				"created_at", "updated_at", "run_code", "block_id",
				"is_complete", "points_awarded", "player_data", "quest_id",
			},
		},
		{
			name: "objective_context_completions",
			create: `CREATE TABLE "objective_context_completions_new" (
				"run_code" VARCHAR(36) NOT NULL REFERENCES "runs"("code") ON DELETE CASCADE,
				"objective_id" VARCHAR(36) NOT NULL,
				"context" VARCHAR(32) NOT NULL,
				"completed_at" DATETIME NOT NULL DEFAULT current_timestamp,
				PRIMARY KEY ("run_code", "objective_id", "context")
			)`,
			columns: []string{"run_code", "objective_id", "context", "completed_at"},
			indexes: []string{
				`CREATE INDEX "idx_objective_context_completions_run_code"` +
					` ON "objective_context_completions" ("run_code")`,
			},
		},
		{
			name: "section_finishes",
			create: `CREATE TABLE "section_finishes_new" (
				"run_code" VARCHAR(36) NOT NULL REFERENCES "runs"("code") ON DELETE CASCADE,
				"objective_id" VARCHAR(36) NOT NULL,
				"finished_at" DATETIME NOT NULL DEFAULT current_timestamp,
				PRIMARY KEY ("run_code", "objective_id")
			)`,
			columns: []string{"run_code", "objective_id", "finished_at"},
		},
		{
			name: "uploads",
			create: `CREATE TABLE "uploads_new" (
				"id" VARCHAR(36) NOT NULL PRIMARY KEY,
				"original_url" VARCHAR NOT NULL,
				"timestamp" DATETIME,
				"quest_id" VARCHAR(36) REFERENCES "quests"("id") ON DELETE CASCADE,
				"run_code" VARCHAR REFERENCES "runs"("code") ON DELETE CASCADE,
				"block_id" VARCHAR(36),
				"storage" VARCHAR NOT NULL,
				"delete_data" VARCHAR,
				"type" VARCHAR
			)`,
			columns: []string{
				"id", "original_url", "timestamp", "quest_id", "run_code",
				"block_id", "storage", "delete_data", "type",
			},
			indexes: []string{
				`CREATE INDEX "idx_uploads_instance_id" ON "uploads" ("quest_id")`,
				`CREATE INDEX "idx_uploads_team_code" ON "uploads" ("run_code")`,
				`CREATE INDEX "idx_uploads_block_id" ON "uploads" ("block_id")`,
			},
		},
	}
}

// m20261229000000_up stops a quest edit from erasing what a playing team has done.
//
// SQLite cannot drop a constraint, so each table is rebuilt. The pragma is
// per connection and ignored inside a transaction, hence the pinned connection.
func m20261229000000_up(ctx context.Context, db *bun.DB) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("taking a connection: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()

	// Off so that an already orphaned row cannot fail the upgrade.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return fmt.Errorf("disabling foreign keys: %w", err)
	}
	defer func() {
		//nolint:errcheck,gosec // deferred cleanup, error intentionally ignored
		conn.ExecContext(ctx, "PRAGMA foreign_keys=ON")
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	//nolint:errcheck // a rollback after commit reports only that it is done
	defer tx.Rollback()

	for _, table := range m20261229000000_tables() {
		columns := `"` + strings.Join(table.columns, `", "`) + `"`
		statements := append([]string{
			table.create,
			fmt.Sprintf(`INSERT INTO "%s_new" (%s) SELECT %s FROM "%s"`, table.name, columns, columns, table.name),
			fmt.Sprintf(`DROP TABLE "%s"`, table.name),
			fmt.Sprintf(`ALTER TABLE "%s_new" RENAME TO "%s"`, table.name, table.name),
		}, table.indexes...)
		for _, statement := range statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("rebuilding %s: %w", table.name, err)
			}
		}
	}

	return tx.Commit()
}

// The constraints stay off: restoring them would destroy kept progress, and
// older code runs without them.
func m20261229000000_down(_ context.Context, _ *bun.DB) error {
	return nil
}
