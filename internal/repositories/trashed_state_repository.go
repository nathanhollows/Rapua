package repositories

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// TrashedStateRepository sets run progress aside when objectives or blocks are
// deleted, so undoing the delete can bring it back.
type TrashedStateRepository interface {
	// StashRunStateTx must run before the delete, which cascades the rows away.
	StashRunStateTx(ctx context.Context, tx *bun.Tx, objectiveIDs, blockIDs []string) error
	// RestoreRunStateTx must run after the blocks and objectives are recreated.
	// Existing rows win, so newer answers are not overwritten.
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

func (trashedStateRepository) StashRunStateTx(
	ctx context.Context, tx *bun.Tx, objectiveIDs, blockIDs []string,
) error {
	if len(objectiveIDs) == 0 && len(blockIDs) == 0 {
		return nil
	}
	// Rows stashed by an earlier delete of these ids are stale.
	if _, err := tx.NewDelete().Model((*models.TrashedState)(nil)).
		Where("ref_id IN (?)", bun.In(append(append([]string{}, objectiveIDs...), blockIDs...))).
		Exec(ctx); err != nil {
		return fmt.Errorf("clearing earlier trashed state: %w", err)
	}

	quests, err := questsOf(ctx, tx, objectiveIDs, blockIDs)
	if err != nil {
		return err
	}
	var rows []models.TrashedState
	for _, collect := range []func() ([]models.TrashedState, error){
		func() ([]models.TrashedState, error) { return blockStateRows(ctx, tx, blockIDs) },
		func() ([]models.TrashedState, error) { return uploadLinkRows(ctx, tx, blockIDs) },
		func() ([]models.TrashedState, error) { return completionRows(ctx, tx, objectiveIDs) },
		func() ([]models.TrashedState, error) { return finishRows(ctx, tx, objectiveIDs) },
	} {
		got, err := collect()
		if err != nil {
			return err
		}
		rows = append(rows, got...)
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
		return fmt.Errorf("setting run state aside: %w", err)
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

func blockStateRows(ctx context.Context, tx *bun.Tx, blockIDs []string) ([]models.TrashedState, error) {
	if len(blockIDs) == 0 {
		return nil, nil
	}
	var states []models.RunBlockState
	if err := tx.NewSelect().Model(&states).Where("block_id IN (?)", bun.In(blockIDs)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("reading block states: %w", err)
	}
	rows := make([]models.TrashedState, 0, len(states))
	for i := range states {
		row, err := trashed(states[i].RunCode, models.TrashedBlockState, states[i].BlockID, states[i])
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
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

func completionRows(ctx context.Context, tx *bun.Tx, objectiveIDs []string) ([]models.TrashedState, error) {
	if len(objectiveIDs) == 0 {
		return nil, nil
	}
	var completions []models.ObjectiveContextCompletion
	if err := tx.NewSelect().Model(&completions).
		Where("objective_id IN (?)", bun.In(objectiveIDs)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("reading context completions: %w", err)
	}
	rows := make([]models.TrashedState, 0, len(completions))
	for i := range completions {
		row, err := trashed(
			completions[i].RunCode, models.TrashedContextCompletion, completions[i].ObjectiveID, completions[i],
		)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func finishRows(ctx context.Context, tx *bun.Tx, objectiveIDs []string) ([]models.TrashedState, error) {
	if len(objectiveIDs) == 0 {
		return nil, nil
	}
	var finishes []models.SectionFinish
	if err := tx.NewSelect().Model(&finishes).
		Where("objective_id IN (?)", bun.In(objectiveIDs)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("reading section finishes: %w", err)
	}
	rows := make([]models.TrashedState, 0, len(finishes))
	for i := range finishes {
		row, err := trashed(finishes[i].RunCode, models.TrashedSectionFinish, finishes[i].ObjectiveID, finishes[i])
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
func questsOf(ctx context.Context, tx *bun.Tx, objectiveIDs, blockIDs []string) (map[string]string, error) {
	type pair struct {
		ID      string `bun:"id"`
		QuestID string `bun:"quest_id"`
	}
	quests := map[string]string{}
	if len(objectiveIDs) > 0 {
		var pairs []pair
		if err := tx.NewSelect().Model((*models.Objective)(nil)).Column("id", "quest_id").
			Where("id IN (?)", bun.In(objectiveIDs)).Scan(ctx, &pairs); err != nil {
			return nil, fmt.Errorf("finding the quest of objectives: %w", err)
		}
		for _, p := range pairs {
			quests[p.ID] = p.QuestID
		}
	}
	if len(blockIDs) > 0 {
		var pairs []pair
		if err := tx.NewRaw(`SELECT b.id AS id, COALESCE(o.quest_id, b.owner_id) AS quest_id
			FROM blocks b LEFT JOIN objectives o ON o.id = b.owner_id WHERE b.id IN (?)`,
			bun.In(blockIDs)).Scan(ctx, &pairs); err != nil {
			return nil, fmt.Errorf("finding the quest of blocks: %w", err)
		}
		for _, p := range pairs {
			quests[p.ID] = p.QuestID
		}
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
