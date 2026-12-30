package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// PublishedQuest is what players see of a quest.
type PublishedQuest struct {
	Name       string
	Settings   models.QuestSettings
	Objectives []models.Objective
	Blocks     []models.Block
}

// PublishedQuestRepository keeps each quest's published copy and its log.
type PublishedQuestRepository struct {
	db *bun.DB
}

// NewPublishedQuestRepository creates a new PublishedQuestRepository.
func NewPublishedQuestRepository(db *bun.DB) *PublishedQuestRepository {
	return &PublishedQuestRepository{db: db}
}

// columns reads the model so that a new column cannot be silently left out of
// the copy.
func columns(db bun.IDB, model any) string {
	table := db.Dialect().Tables().Get(reflect.TypeOf(model))
	names := make([]string, len(table.Fields))
	for i, field := range table.Fields {
		names[i] = string(field.SQLName)
	}
	return strings.Join(names, ", ")
}

// CopyTx replaces a quest's published copy with the quest as it is.
func (r *PublishedQuestRepository) CopyTx(ctx context.Context, tx *bun.Tx, questID string) error {
	objective := columns(tx, models.Objective{})
	block := columns(tx, models.Block{})
	settings := columns(tx, models.QuestSettings{})
	owned := "owner_id = ? OR owner_id IN (SELECT id FROM objectives WHERE quest_id = ?)"

	statements := []struct {
		query string
		args  []any
	}{
		{"DELETE FROM published_objectives WHERE quest_id = ?", []any{questID}},
		{"DELETE FROM published_blocks WHERE quest_id = ?", []any{questID}},
		{"DELETE FROM published_settings WHERE quest_id = ?", []any{questID}},
		{
			"INSERT INTO published_objectives (" + objective + ") SELECT " + objective +
				" FROM objectives WHERE quest_id = ?",
			[]any{questID},
		},
		{
			"INSERT INTO published_blocks (quest_id, " + block + ") SELECT ?, " + block +
				" FROM blocks WHERE " + owned,
			[]any{questID, questID, questID},
		},
		{
			"INSERT INTO published_settings (name, " + settings + ") " +
				"SELECT (SELECT name FROM quests WHERE id = ?), " + settings +
				" FROM quest_settings WHERE quest_id = ?",
			[]any{questID, questID},
		},
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
			return fmt.Errorf("publishing quest %s: %w", questID, err)
		}
	}
	return nil
}

// Get returns the published copy, or nil for a quest that has none.
func (r *PublishedQuestRepository) Get(ctx context.Context, questID string) (*PublishedQuest, error) {
	published := &PublishedQuest{}
	err := r.db.NewSelect().
		Model(&published.Settings).ModelTableExpr("published_settings AS quest_settings").
		Where("quest_id = ?", questID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // never published is not an error
	}
	if err != nil {
		return nil, fmt.Errorf("reading published settings: %w", err)
	}
	if err := r.db.NewSelect().TableExpr("published_settings").Column("name").
		Where("quest_id = ?", questID).Scan(ctx, &published.Name); err != nil {
		return nil, fmt.Errorf("reading the published name: %w", err)
	}

	var objectives []models.Objective
	if err := r.db.NewSelect().
		Model(&objectives).ModelTableExpr("published_objectives AS objective").
		Where("quest_id = ?", questID).Order("position ASC", "id ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("reading published objectives: %w", err)
	}
	published.Objectives = sortTreeOrder(objectives)

	if err := r.db.NewSelect().
		Model(&published.Blocks).ModelTableExpr("published_blocks AS block").
		Where("quest_id = ?", questID).Scan(ctx); err != nil {
		return nil, fmt.Errorf("reading published blocks: %w", err)
	}
	return published, nil
}

// Latest returns the newest log entry, or nil if there is none.
func (r *PublishedQuestRepository) Latest(ctx context.Context, questID string) (*models.QuestPublication, error) {
	entry := &models.QuestPublication{}
	err := r.db.NewSelect().Model(entry).Where("quest_id = ?", questID).Order("id DESC").Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // an empty log is not an error
	}
	if err != nil {
		return nil, fmt.Errorf("reading the publication log: %w", err)
	}
	return entry, nil
}

// Releases lists the publishes made while teams could play, or with a reason
// given, newest first. The documents are left out.
func (r *PublishedQuestRepository) Releases(
	ctx context.Context, questID string,
) ([]models.QuestPublication, error) {
	var entries []models.QuestPublication
	err := r.db.NewSelect().Model(&entries).ExcludeColumn("doc").
		Where("quest_id = ?", questID).
		Where("(open = ? OR reason != '')", true).
		Order("id DESC").Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing releases: %w", err)
	}
	return entries, nil
}

// Changes leaves out the documents, which are large and not needed here.
func (r *PublishedQuestRepository) Changes(
	ctx context.Context, questID string,
) ([]models.QuestPublication, error) {
	var entries []models.QuestPublication
	err := r.db.NewSelect().Model(&entries).ExcludeColumn("doc").
		Where("quest_id = ?", questID).Order("id ASC").Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing what was published: %w", err)
	}
	return entries, nil
}

// All lists oldest first, as a publication's position is its version number.
func (r *PublishedQuestRepository) All(
	ctx context.Context, questID string,
) ([]models.QuestPublication, error) {
	var entries []models.QuestPublication
	err := r.db.NewSelect().Model(&entries).Where("quest_id = ?", questID).Order("id ASC").Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing publications: %w", err)
	}
	return entries, nil
}

// PlayedSince reports whether any team did anything after a log entry was made.
func (r *PublishedQuestRepository) PlayedSince(
	ctx context.Context, entry *models.QuestPublication,
) (bool, error) {
	played, err := r.db.NewSelect().Model((*models.RunEvent)(nil)).
		Where("quest_id = ?", entry.QuestID).
		Where("created_at >= ?", entry.CreatedAt).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("checking for play: %w", err)
	}
	return played, nil
}

// SaveTx inserts a log entry, or rewrites it if it already has an id.
func (r *PublishedQuestRepository) SaveTx(
	ctx context.Context, tx *bun.Tx, entry *models.QuestPublication,
) error {
	var err error
	if entry.ID == 0 {
		_, err = tx.NewInsert().Model(entry).Exec(ctx)
	} else {
		_, err = tx.NewUpdate().Model(entry).WherePK().Exec(ctx)
	}
	if err != nil {
		return fmt.Errorf("saving the publication log: %w", err)
	}
	return nil
}
