package repositories

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// ErrAPITokenNotFound is a token that does not exist for the user asking.
var ErrAPITokenNotFound = errors.New("api token not found")

type APITokenRepository interface {
	CreateTx(ctx context.Context, tx *bun.Tx, token *models.APIToken, questIDs []string) error
	// GetByHash finds a token by its digest, revoked or not.
	GetByHash(ctx context.Context, hash string) (*models.APIToken, error)
	// ListByUserID lists a user's tokens, newest first, with the games each reaches.
	ListByUserID(ctx context.Context, userID string) ([]models.APIToken, error)
	HasQuest(ctx context.Context, tokenID, questID string) (bool, error)
	// AddQuest adds a game to a token's list. Adding one already listed is not an error.
	AddQuest(ctx context.Context, tokenID, questID string) error
	Revoke(ctx context.Context, userID, tokenID string, at time.Time) error
	// TouchLastUsed records a use, unless one was recorded since notBefore.
	TouchLastUsed(ctx context.Context, tokenID string, at, notBefore time.Time) error
}

type apiTokenRepository struct {
	db *bun.DB
}

func NewAPITokenRepository(db *bun.DB) APITokenRepository {
	return &apiTokenRepository{db: db}
}

func (r *apiTokenRepository) CreateTx(
	ctx context.Context, tx *bun.Tx, token *models.APIToken, questIDs []string,
) error {
	if _, err := tx.NewInsert().Model(token).Exec(ctx); err != nil {
		return fmt.Errorf("inserting api token: %w", err)
	}
	if len(questIDs) == 0 {
		return nil
	}
	rows := make([]models.APITokenQuest, len(questIDs))
	for i, questID := range questIDs {
		rows[i] = models.APITokenQuest{TokenID: token.ID, QuestID: questID}
	}
	if _, err := tx.NewInsert().Model(&rows).Exec(ctx); err != nil {
		return fmt.Errorf("inserting api token games: %w", err)
	}
	return nil
}

func (r *apiTokenRepository) GetByHash(ctx context.Context, hash string) (*models.APIToken, error) {
	token := new(models.APIToken)
	if err := r.db.NewSelect().Model(token).Where("hash = ?", hash).Scan(ctx); err != nil {
		return nil, err
	}
	return token, nil
}

func (r *apiTokenRepository) ListByUserID(ctx context.Context, userID string) ([]models.APIToken, error) {
	var tokens []models.APIToken
	err := r.db.NewSelect().Model(&tokens).
		Where("user_id = ?", userID).
		OrderExpr("created_at DESC, id").
		Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing api tokens: %w", err)
	}
	if len(tokens) == 0 {
		return tokens, nil
	}

	ids := make([]string, len(tokens))
	for i := range tokens {
		ids[i] = tokens[i].ID
	}
	var listed []models.APITokenQuest
	err = r.db.NewSelect().Model(&listed).
		Where("token_id IN (?)", bun.In(ids)).
		OrderExpr("token_id, quest_id").
		Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing api token games: %w", err)
	}
	byToken := make(map[string][]string, len(tokens))
	for _, row := range listed {
		byToken[row.TokenID] = append(byToken[row.TokenID], row.QuestID)
	}
	for i := range tokens {
		tokens[i].QuestIDs = byToken[tokens[i].ID]
	}
	return tokens, nil
}

func (r *apiTokenRepository) HasQuest(ctx context.Context, tokenID, questID string) (bool, error) {
	exists, err := r.db.NewSelect().Model((*models.APITokenQuest)(nil)).
		Where("token_id = ? AND quest_id = ?", tokenID, questID).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("checking api token game: %w", err)
	}
	return exists, nil
}

func (r *apiTokenRepository) AddQuest(ctx context.Context, tokenID, questID string) error {
	row := &models.APITokenQuest{TokenID: tokenID, QuestID: questID}
	if _, err := r.db.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
		return fmt.Errorf("adding api token game: %w", err)
	}
	return nil
}

func (r *apiTokenRepository) Revoke(ctx context.Context, userID, tokenID string, at time.Time) error {
	res, err := r.db.NewUpdate().Model((*models.APIToken)(nil)).
		Set("revoked_at = ?", at).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", tokenID, userID).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("revoking api token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAPITokenNotFound
	}
	return nil
}

func (r *apiTokenRepository) TouchLastUsed(ctx context.Context, tokenID string, at, notBefore time.Time) error {
	_, err := r.db.NewUpdate().Model((*models.APIToken)(nil)).
		Set("last_used_at = ?", at).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", tokenID, notBefore).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("recording api token use: %w", err)
	}
	return nil
}
