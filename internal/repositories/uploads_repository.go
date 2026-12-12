package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

type UploadsRepository struct {
	db *bun.DB
}

func NewUploadRepository(db *bun.DB) UploadsRepository {
	return UploadsRepository{db: db}
}

func (r *UploadsRepository) Create(ctx context.Context, upload *models.Upload) error {
	return createUpload(ctx, r.db, upload)
}

// CreateWithTx saves an upload's metadata inside a caller's transaction, so the
// row and the event recording it commit together.
func (r *UploadsRepository) CreateWithTx(ctx context.Context, tx *bun.Tx, upload *models.Upload) error {
	return createUpload(ctx, tx, upload)
}

func createUpload(ctx context.Context, db bun.IDB, upload *models.Upload) error {
	if upload == nil {
		return errors.New("upload is nil")
	}
	if upload.ID == "" {
		upload.ID = uuid.New().String()
	}
	_, err := db.NewInsert().Model(upload).Exec(ctx)
	return err
}

func (r *UploadsRepository) SearchByCriteria(
	ctx context.Context,
	criteria map[string]string,
) ([]*models.Upload, error) {
	var uploads []*models.Upload
	query := r.db.NewSelect().Model(&uploads)

	if len(criteria) == 0 {
		return nil, errors.New("search criteria cannot be empty")
	}

	for key, value := range criteria {
		switch key {
		case "id", "quest_id", "run_code", "block_id", "storage", "type":
			if value == "NULL" {
				query = query.Where("? IS NULL", bun.Ident(key))
			} else {
				query = query.Where("? = ?", bun.Ident(key), value)
			}
		default:
			return nil, errors.New("invalid search field: " + key)
		}
	}

	err := query.Scan(ctx)
	return uploads, err
}

// GetByBlockID retrieves all uploads associated with a specific block.
func (r *UploadsRepository) GetByBlockID(ctx context.Context, blockID string) ([]*models.Upload, error) {
	var uploads []*models.Upload
	err := r.db.NewSelect().
		Model(&uploads).
		Where("block_id = ?", blockID).
		Scan(ctx)
	return uploads, err
}

// Delete removes an upload record by ID.
func (r *UploadsRepository) Delete(ctx context.Context, uploadID string) error {
	_, err := r.db.NewDelete().
		Model((*models.Upload)(nil)).
		Where("id = ?", uploadID).
		Exec(ctx)
	return err
}

// DeleteByBlockID removes all upload records associated with a specific block.
func (r *UploadsRepository) DeleteByBlockID(ctx context.Context, blockID string) error {
	_, err := r.db.NewDelete().
		Model((*models.Upload)(nil)).
		Where("block_id = ?", blockID).
		Exec(ctx)
	return err
}

// GetOrphanedUploads retrieves all uploads that reference non-existent blocks.
// This includes uploads where block_id is not null but the block doesn't exist.
func (r *UploadsRepository) GetOrphanedUploads(ctx context.Context) ([]*models.Upload, error) {
	var uploads []*models.Upload
	err := r.db.NewSelect().
		Model(&uploads).
		Where("block_id IS NOT NULL").
		Where("block_id NOT IN (SELECT id FROM blocks)").
		Scan(ctx)
	return uploads, err
}

// FindForQuestContent returns the images on the quests' blocks, whether the
// block is still there or was deleted and is awaiting expiry. Such an upload
// carries no quest id: it is tied to its block only.
func (r *UploadsRepository) FindForQuestContent(ctx context.Context, questIDs []string) ([]*models.Upload, error) {
	if len(questIDs) == 0 {
		return nil, nil
	}
	var live []*models.Upload
	if err := r.db.NewSelect().Model(&live).
		Where(`block_id IN (SELECT id FROM blocks WHERE owner_id IN (?)
			OR owner_id IN (SELECT id FROM objectives WHERE quest_id IN (?)))`,
			bun.In(questIDs), bun.In(questIDs)).
		Scan(ctx); err != nil {
		return nil, err
	}

	var links []models.TrashedState
	if err := r.db.NewSelect().Model(&links).
		Where("quest_id IN (?)", bun.In(questIDs)).
		Where("kind = ?", models.TrashedUploadLink).
		Scan(ctx); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(links))
	for i := range links {
		var link struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(links[i].Data, &link); err != nil {
			return nil, err
		}
		ids = append(ids, link.ID)
	}
	if len(ids) == 0 {
		return live, nil
	}
	var trashed []*models.Upload
	if err := r.db.NewSelect().Model(&trashed).Where("id IN (?)", bun.In(ids)).Scan(ctx); err != nil {
		return nil, err
	}
	return append(live, trashed...), nil
}

// ExpireTrashedState returns uploads whose block deletion is now final. The
// caller must delete their files and rows.
func (r *UploadsRepository) ExpireTrashedState(ctx context.Context, before time.Time) ([]*models.Upload, error) {
	var uploads []*models.Upload
	err := r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var links []models.TrashedState
		if err := tx.NewSelect().Model(&links).
			Where("trashed_at < ?", before).
			Where("kind = ?", models.TrashedUploadLink).
			Scan(ctx); err != nil {
			return err
		}
		ids := make([]string, 0, len(links))
		for i := range links {
			var link struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(links[i].Data, &link); err != nil {
				return err
			}
			ids = append(ids, link.ID)
		}
		if len(ids) > 0 {
			if err := tx.NewSelect().Model(&uploads).
				Where("id IN (?)", bun.In(ids)).
				Where("block_id IS NULL").
				Scan(ctx); err != nil {
				return err
			}
		}
		_, err := tx.NewDelete().Model((*models.TrashedState)(nil)).Where("trashed_at < ?", before).Exec(ctx)
		return err
	})
	return uploads, err
}
