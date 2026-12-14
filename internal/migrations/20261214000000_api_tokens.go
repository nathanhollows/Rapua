package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(m20261214000000_up, m20261214000000_down)
}

// m20261214000000_up creates the tokens an admin gives an agent.
//
// Only a token's digest is kept, so a leaked database does not leak working
// tokens. scopes is a JSON list so a new permission needs no new column.
func m20261214000000_up(ctx context.Context, db *bun.DB) error {
	statements := []struct{ step, sql string }{
		{"creating api_tokens", `CREATE TABLE IF NOT EXISTS "api_tokens" (
			"id" VARCHAR(36) PRIMARY KEY,
			"user_id" VARCHAR(36) NOT NULL REFERENCES "users"("id") ON DELETE CASCADE,
			"name" VARCHAR(100) NOT NULL,
			"prefix" VARCHAR(16) NOT NULL,
			"hash" VARCHAR(64) NOT NULL UNIQUE,
			"scopes" TEXT NOT NULL DEFAULT '[]',
			"all_quests" BOOLEAN NOT NULL DEFAULT TRUE,
			"created_at" DATETIME NOT NULL DEFAULT current_timestamp,
			"last_used_at" DATETIME,
			"revoked_at" DATETIME
		)`},
		{"indexing api_tokens.user_id",
			`CREATE INDEX IF NOT EXISTS "idx_api_tokens_user_id" ON "api_tokens" ("user_id")`},
		{"creating api_token_quests", `CREATE TABLE IF NOT EXISTS "api_token_quests" (
			"token_id" VARCHAR(36) NOT NULL REFERENCES "api_tokens"("id") ON DELETE CASCADE,
			"quest_id" VARCHAR(36) NOT NULL REFERENCES "quests"("id") ON DELETE CASCADE,
			PRIMARY KEY ("token_id", "quest_id")
		)`},
	}
	for _, s := range statements {
		if _, err := db.ExecContext(ctx, s.sql); err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
	}
	return nil
}

// Irreversible for users: tokens cannot be rebuilt from their digests.
func m20261214000000_down(ctx context.Context, db *bun.DB) error {
	statements := []struct{ step, sql string }{
		{"dropping api_token_quests", `DROP TABLE IF EXISTS "api_token_quests"`},
		{"dropping api_tokens index", `DROP INDEX IF EXISTS "idx_api_tokens_user_id"`},
		{"dropping api_tokens", `DROP TABLE IF EXISTS "api_tokens"`},
	}
	for _, s := range statements {
		if _, err := db.ExecContext(ctx, s.sql); err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
	}
	return nil
}
