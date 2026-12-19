package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

type QuestEditRepository interface {
	Create(ctx context.Context, edit *models.QuestEdit) error
	CreateTx(ctx context.Context, tx *bun.Tx, edit *models.QuestEdit) error
	// State returns nil without error when nothing has been recorded.
	State(ctx context.Context, questID string) (*models.QuestEditState, error)
	SaveStateTx(ctx context.Context, tx *bun.Tx, state *models.QuestEditState) error
	// List is newest first. A limit of zero or less means no limit.
	List(ctx context.Context, questID string, limit int) ([]models.QuestEdit, error)

	// LastEdited is when each quest's newest entry was made. A quest with no
	// history is not in the result.
	LastEdited(ctx context.Context, questIDs []string) (map[string]time.Time, error)
	QuestIDsWithEditsBefore(ctx context.Context, before time.Time) ([]string, error)
	// UpdateMergedTx writes Changes, Merged, FirstAt and Abandoned onto the entry with edit.ID.
	UpdateMergedTx(ctx context.Context, tx *bun.Tx, edit *models.QuestEdit) error
	DeleteTx(ctx context.Context, tx *bun.Tx, ids []int64) error
}

type questEditRepository struct {
	db *bun.DB
}

func NewQuestEditRepository(db *bun.DB) QuestEditRepository {
	return &questEditRepository{db: db}
}

func (r *questEditRepository) Create(ctx context.Context, edit *models.QuestEdit) error {
	_, err := r.db.NewInsert().Model(edit).Exec(ctx)
	return err
}

func (r *questEditRepository) CreateTx(ctx context.Context, tx *bun.Tx, edit *models.QuestEdit) error {
	_, err := tx.NewInsert().Model(edit).Exec(ctx)
	return err
}

func (r *questEditRepository) State(ctx context.Context, questID string) (*models.QuestEditState, error) {
	state := &models.QuestEditState{}
	err := r.db.NewSelect().Model(state).Where("quest_id = ?", questID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // Every quest begins without state.
	}
	if err != nil {
		return nil, err
	}
	return state, nil
}

func (r *questEditRepository) SaveStateTx(ctx context.Context, tx *bun.Tx, state *models.QuestEditState) error {
	_, err := tx.NewInsert().
		Model(state).
		On("CONFLICT (quest_id) DO UPDATE").
		Set("edit_id = EXCLUDED.edit_id").
		Set("hash = EXCLUDED.hash").
		Set("doc = EXCLUDED.doc").
		Exec(ctx)
	return err
}

func (r *questEditRepository) List(ctx context.Context, questID string, limit int) ([]models.QuestEdit, error) {
	var edits []models.QuestEdit
	query := r.db.NewSelect().
		Model(&edits).
		Where("quest_id = ?", questID).
		Order("id DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Scan(ctx); err != nil {
		return nil, err
	}
	return edits, nil
}

func (r *questEditRepository) LastEdited(
	ctx context.Context, questIDs []string,
) (map[string]time.Time, error) {
	edited := make(map[string]time.Time, len(questIDs))
	if len(questIDs) == 0 {
		return edited, nil
	}
	newest := r.db.NewSelect().
		Model((*models.QuestEdit)(nil)).
		ColumnExpr("MAX(id)").
		Where("quest_id IN (?)", bun.In(questIDs)).
		Group("quest_id")
	var edits []models.QuestEdit
	err := r.db.NewSelect().Model(&edits).Column("quest_id", "created_at").Where("id IN (?)", newest).Scan(ctx)
	if err != nil {
		return nil, err
	}
	for i := range edits {
		edited[edits[i].QuestID] = edits[i].CreatedAt
	}
	return edited, nil
}

func (r *questEditRepository) QuestIDsWithEditsBefore(ctx context.Context, before time.Time) ([]string, error) {
	var ids []string
	err := r.db.NewSelect().
		Model((*models.QuestEdit)(nil)).
		ColumnExpr("DISTINCT quest_id").
		Where("created_at < ?", before).
		Order("quest_id").
		Scan(ctx, &ids)
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *questEditRepository) UpdateMergedTx(ctx context.Context, tx *bun.Tx, edit *models.QuestEdit) error {
	_, err := tx.NewUpdate().
		Model(edit).
		Column("changes", "merged", "first_at", "abandoned").
		WherePK().
		Exec(ctx)
	return err
}

func (r *questEditRepository) DeleteTx(ctx context.Context, tx *bun.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.NewDelete().
		Model((*models.QuestEdit)(nil)).
		Where("id IN (?)", bun.In(ids)).
		Exec(ctx)
	return err
}
