package repositories

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// TrashedStateRepository holds what an undo of a delete needs and the live
// tables do not keep.
type TrashedStateRepository interface {
	// StashUploadLinksTx marks the blocks' uploads so that the orphan cleanup spares
	// them. It must run before the delete, while their quest can still be found.
	StashUploadLinksTx(ctx context.Context, tx *bun.Tx, blockIDs []string) error
	// RestoreRunStateTx must run after the blocks and objectives are recreated.
	// Older releases stashed progress too, so that is reinserted: existing rows
	// win, so newer answers are not overwritten.
	RestoreRunStateTx(ctx context.Context, tx *bun.Tx, objectiveIDs, blockIDs []string) error
}

// trashedStateRepository holds no connection: both writes belong to the
// caller's delete or import transaction.
type trashedStateRepository struct{}

// NewTrashedStateRepository creates a TrashedStateRepository.
func NewTrashedStateRepository() TrashedStateRepository {
	return trashedStateRepository{}
}

type uploadLink struct {
	ID string `json:"id"`
}

func (trashedStateRepository) StashUploadLinksTx(
	ctx context.Context, tx *bun.Tx, blockIDs []string,
) error {
	if len(blockIDs) == 0 {
		return nil
	}
	// Links from an earlier delete of these ids are stale. Progress an older
	// release set aside under them is still owed to an undo.
	if _, err := tx.NewDelete().Model((*models.TrashedState)(nil)).
		Where("ref_id IN (?)", bun.In(blockIDs)).
		Where("kind = ?", models.TrashedUploadLink).
		Exec(ctx); err != nil {
		return fmt.Errorf("clearing earlier upload links: %w", err)
	}

	quests, err := questsOf(ctx, tx, blockIDs)
	if err != nil {
		return err
	}
	rows, err := uploadLinkRows(ctx, tx, blockIDs)
	if err != nil {
		return err
	}

	// Nothing can be restored into a deleted quest.
	kept := rows[:0]
	for i := range rows {
		rows[i].QuestID = quests[rows[i].RefID]
		if rows[i].QuestID != "" {
			kept = append(kept, rows[i])
		}
	}
	if len(kept) == 0 {
		return nil
	}
	if _, err := tx.NewInsert().Model(&kept).Exec(ctx); err != nil {
		return fmt.Errorf("setting upload links aside: %w", err)
	}
	return nil
}

func trashed(runCode, kind, refID string, row any) (models.TrashedState, error) {
	data, err := json.Marshal(row)
	if err != nil {
		return models.TrashedState{}, fmt.Errorf("encoding trashed %s: %w", kind, err)
	}
	return models.TrashedState{RunCode: runCode, Kind: kind, RefID: refID, Data: data}, nil
}

func uploadLinkRows(ctx context.Context, tx *bun.Tx, blockIDs []string) ([]models.TrashedState, error) {
	if len(blockIDs) == 0 {
		return nil, nil
	}
	var uploads []models.Upload
	if err := tx.NewSelect().Model(&uploads).Column("id", "block_id").
		Where("block_id IN (?)", bun.In(blockIDs)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("reading uploads: %w", err)
	}
	rows := make([]models.TrashedState, 0, len(uploads))
	for i := range uploads {
		row, err := trashed("", models.TrashedUploadLink, uploads[i].BlockID, uploadLink{ID: uploads[i].ID})
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (trashedStateRepository) RestoreRunStateTx(
	ctx context.Context, tx *bun.Tx, objectiveIDs, blockIDs []string,
) error {
	refs := append(append([]string{}, objectiveIDs...), blockIDs...)
	if len(refs) == 0 {
		return nil
	}
	var rows []models.TrashedState
	if err := tx.NewSelect().Model(&rows).Where("ref_id IN (?)", bun.In(refs)).Scan(ctx); err != nil {
		return fmt.Errorf("reading trashed state: %w", err)
	}
	for i := range rows {
		if err := restoreRow(ctx, tx, &rows[i]); err != nil {
			return err
		}
	}
	if len(rows) == 0 {
		return nil
	}
	if _, err := tx.NewDelete().Model((*models.TrashedState)(nil)).
		Where("ref_id IN (?)", bun.In(refs)).Exec(ctx); err != nil {
		return fmt.Errorf("forgetting restored state: %w", err)
	}
	return nil
}

// questsOf coalesces because start and finish blocks are owned by the quest itself.
func questsOf(ctx context.Context, tx *bun.Tx, blockIDs []string) (map[string]string, error) {
	var pairs []struct {
		ID      string `bun:"id"`
		QuestID string `bun:"quest_id"`
	}
	if err := tx.NewRaw(`SELECT b.id AS id, COALESCE(o.quest_id, b.owner_id) AS quest_id
		FROM blocks b LEFT JOIN objectives o ON o.id = b.owner_id WHERE b.id IN (?)`,
		bun.In(blockIDs)).Scan(ctx, &pairs); err != nil {
		return nil, fmt.Errorf("finding the quest of blocks: %w", err)
	}
	quests := make(map[string]string, len(pairs))
	for _, p := range pairs {
		quests[p.ID] = p.QuestID
	}
	return quests, nil
}

func restoreRow(ctx context.Context, tx *bun.Tx, row *models.TrashedState) error {
	switch row.Kind {
	case models.TrashedBlockState:
		var state models.RunBlockState
		if err := json.Unmarshal(row.Data, &state); err != nil { //nolint:musttag // Written by this package.
			return fmt.Errorf("decoding trashed block state: %w", err)
		}
		_, err := tx.NewInsert().Model(&state).Ignore().Exec(ctx)
		return err
	case models.TrashedContextCompletion:
		var completion models.ObjectiveContextCompletion
		if err := json.Unmarshal(row.Data, &completion); err != nil { //nolint:musttag // Written by this package.
			return fmt.Errorf("decoding trashed completion: %w", err)
		}
		_, err := tx.NewInsert().Model(&completion).Ignore().Exec(ctx)
		return err
	case models.TrashedSectionFinish:
		var finish models.SectionFinish
		if err := json.Unmarshal(row.Data, &finish); err != nil { //nolint:musttag // Written by this package.
			return fmt.Errorf("decoding trashed finish: %w", err)
		}
		_, err := tx.NewInsert().Model(&finish).Ignore().Exec(ctx)
		return err
	case models.TrashedUploadLink:
		var link uploadLink
		if err := json.Unmarshal(row.Data, &link); err != nil {
			return fmt.Errorf("decoding trashed upload link: %w", err)
		}
		_, err := tx.NewUpdate().Model((*models.Upload)(nil)).
			Set("block_id = ?", row.RefID).
			Where("id = ?", link.ID).
			Where("block_id IS NULL").
			Exec(ctx)
		return err
	}
	return nil
}
