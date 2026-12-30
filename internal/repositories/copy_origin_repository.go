package repositories

import (
	"context"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

type CopyOriginRepository struct {
	db *bun.DB
}

func NewCopyOriginRepository(db *bun.DB) *CopyOriginRepository {
	return &CopyOriginRepository{db: db}
}

// ByQuest includes rows for content since deleted.
func (r *CopyOriginRepository) ByQuest(ctx context.Context, questID string) ([]models.CopyOrigin, error) {
	var origins []models.CopyOrigin
	err := r.db.NewSelect().Model(&origins).Where("quest_id = ?", questID).Order("kind", "id").Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing copy origins: %w", err)
	}
	return origins, nil
}

// RecordTx takes copies keyed by new id, with the source id as value.
func (r *CopyOriginRepository) RecordTx(
	ctx context.Context,
	tx *bun.Tx,
	questID, kind string,
	copies map[string]string,
) error {
	for id, from := range copies {
		origin := from
		if kind != models.CopyOfQuest {
			err := tx.NewRaw(
				"SELECT COALESCE((SELECT origin_id FROM copy_origins WHERE id = ?), ?)", from, from,
			).Scan(ctx, &origin)
			if err != nil {
				return fmt.Errorf("finding the original of %s: %w", from, err)
			}
		}
		entry := &models.CopyOrigin{ID: id, QuestID: questID, Kind: kind, OriginID: origin}
		if _, err := tx.NewInsert().Model(entry).Exec(ctx); err != nil {
			return fmt.Errorf("recording a copy: %w", err)
		}
	}
	return nil
}
