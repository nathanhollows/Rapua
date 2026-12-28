package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// Each table mirrors the editor's, with the same ids, so teams' progress applies
// to either. published_blocks also names its quest, so that deleting one takes
// its blocks, whoever owns them.
var m20261230000000_statements = []string{
	`CREATE TABLE published_objectives (
		id VARCHAR(36) NOT NULL PRIMARY KEY,
		created_at DATETIME NOT NULL DEFAULT current_timestamp,
		updated_at DATETIME NOT NULL DEFAULT current_timestamp,
		quest_id VARCHAR(36) NOT NULL REFERENCES quests(id) ON DELETE CASCADE,
		slug VARCHAR(255),
		title VARCHAR(255),
		description TEXT NOT NULL DEFAULT '',
		parent_id VARCHAR(36),
		position INT NOT NULL DEFAULT 0,
		routing VARCHAR(32),
		children_min INT,
		children_max INT,
		max_next INT NOT NULL DEFAULT 0,
		finish_label VARCHAR(255),
		draft BOOLEAN NOT NULL DEFAULT FALSE,
		pass_through BOOLEAN NOT NULL DEFAULT FALSE,
		secret BOOLEAN NOT NULL DEFAULT FALSE,
		depends TEXT
	)`,
	`CREATE INDEX idx_published_objectives_quest_id ON published_objectives (quest_id)`,
	`CREATE INDEX idx_published_objectives_parent_id ON published_objectives (parent_id)`,
	`CREATE TABLE published_blocks (
		id VARCHAR(36) NOT NULL PRIMARY KEY,
		quest_id VARCHAR(36) NOT NULL REFERENCES quests(id) ON DELETE CASCADE,
		owner_id VARCHAR(36) NOT NULL,
		type VARCHAR(50),
		context VARCHAR(50),
		data JSONB,
		ordering INT,
		points INT,
		validation_required BOOL
	)`,
	`CREATE INDEX idx_published_blocks_owner_id ON published_blocks (owner_id)`,
	`CREATE INDEX idx_published_blocks_quest_id ON published_blocks (quest_id)`,
	`CREATE TABLE published_settings (
		quest_id VARCHAR(36) NOT NULL PRIMARY KEY REFERENCES quests(id) ON DELETE CASCADE,
		name VARCHAR(255),
		created_at DATETIME NOT NULL DEFAULT current_timestamp,
		updated_at DATETIME NOT NULL DEFAULT current_timestamp,
		enable_points BOOL,
		show_leaderboard BOOL,
		progress_feedback VARCHAR(16) NOT NULL DEFAULT 'fraction'
	)`,
	`CREATE TABLE quest_publications (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		quest_id VARCHAR(36) NOT NULL REFERENCES quests(id) ON DELETE CASCADE,
		user_id VARCHAR(36) NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		open BOOLEAN NOT NULL DEFAULT FALSE,
		changed TEXT NOT NULL DEFAULT '[]',
		doc BLOB NOT NULL
	)`,
	`CREATE INDEX idx_quest_publications_quest_id ON quest_publications (quest_id, id)`,

	// Every quest starts with its players seeing what they saw before.
	`INSERT INTO published_objectives (id, created_at, updated_at, quest_id, slug, title, description,
		parent_id, position, routing, children_min, children_max, max_next, finish_label, draft,
		pass_through, secret, depends)
	SELECT id, created_at, updated_at, quest_id, slug, title, description,
		parent_id, position, routing, children_min, children_max, max_next, finish_label, draft,
		pass_through, secret, depends
	FROM objectives WHERE quest_id IN (SELECT id FROM quests)`,
	`INSERT INTO published_blocks (id, quest_id, owner_id, type, context, data, ordering, points, validation_required)
	SELECT b.id, q.id, b.owner_id, b.type, b.context, b.data, b.ordering, b.points, b.validation_required
	FROM blocks b
	LEFT JOIN objectives o ON o.id = b.owner_id
	JOIN quests q ON q.id = COALESCE(o.quest_id, b.owner_id)`,
	`INSERT INTO published_settings (quest_id, name, created_at, updated_at, enable_points,
		show_leaderboard, progress_feedback)
	SELECT s.quest_id, q.name, s.created_at, s.updated_at, s.enable_points,
		s.show_leaderboard, s.progress_feedback
	FROM quest_settings s JOIN quests q ON q.id = s.quest_id`,
}

func m20261230000000_up(ctx context.Context, db *bun.DB) error {
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, statement := range m20261230000000_statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("creating the published copy: %w", err)
			}
		}
		return nil
	})
}

func m20261230000000_down(ctx context.Context, db *bun.DB) error {
	for _, table := range []string{
		"quest_publications", "published_settings", "published_blocks", "published_objectives",
	} {
		if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			return fmt.Errorf("dropping %s: %w", table, err)
		}
	}
	return nil
}

func init() {
	Migrations.MustRegister(m20261230000000_up, m20261230000000_down)
}
