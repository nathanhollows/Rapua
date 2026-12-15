package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
)

const (
	// Lets a token pasted into the wrong place be recognised.
	apiTokenScheme = "rapua_"
	apiTokenBytes  = 32
	// Enough to tell tokens apart, too little to help guess one.
	apiTokenShown = len(apiTokenScheme) + 4
	// apiTokenNameMax matches the column.
	apiTokenNameMax = 100
	// apiTokenTouchGap stops every request from writing to the token's row.
	apiTokenTouchGap = time.Minute
)

var (
	// ErrAPITokenInvalid covers a token that is unknown, malformed or revoked,
	// so a caller learns nothing about which.
	ErrAPITokenInvalid = errors.New("invalid api token")
	// ErrAPITokenName is a name that is empty or too long.
	ErrAPITokenName = fmt.Errorf("give the token a name of %d characters or fewer", apiTokenNameMax)
	// ErrAPITokenNoScopes is a token that could do nothing.
	ErrAPITokenNoScopes = errors.New("choose at least one thing the token can do")
	// ErrAPITokenNoGames is a token limited to selected games with none selected.
	ErrAPITokenNoGames = errors.New("choose at least one game, or give the token every game")
	// ErrAPITokenGame is a selected game the user does not have.
	ErrAPITokenGame = errors.New("one of the chosen games is not yours")
	// ErrAPITokenScope is a permission Rapua does not have.
	ErrAPITokenScope = errors.New("one of the chosen permissions does not exist")
)

// NewAPIToken is what an admin chooses when making a token.
type NewAPIToken struct {
	Name      string
	Scopes    []string
	AllQuests bool
	QuestIDs  []string
}

type APITokenUserLoader interface {
	GetByID(ctx context.Context, userID string) (*models.User, error)
}

type APITokenQuestLister interface {
	FindByUserID(ctx context.Context, userID string) ([]models.Quest, error)
}

// APITokenService makes, checks and withdraws API tokens.
type APITokenService struct {
	logger     *slog.Logger
	transactor db.Transactor
	repo       repositories.APITokenRepository
	users      APITokenUserLoader
	quests     APITokenQuestLister
	now        func() time.Time
}

func NewAPITokenService(
	logger *slog.Logger,
	transactor db.Transactor,
	repo repositories.APITokenRepository,
	users APITokenUserLoader,
	quests APITokenQuestLister,
) *APITokenService {
	return &APITokenService{
		logger: logger, transactor: transactor, repo: repo, users: users, quests: quests, now: time.Now,
	}
}

// Create makes a token and returns it with the one copy of its secret that
// will ever exist.
func (s *APITokenService) Create(
	ctx context.Context,
	userID string,
	spec NewAPIToken,
) (*models.APIToken, string, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" || utf8.RuneCountInString(name) > apiTokenNameMax {
		return nil, "", ErrAPITokenName
	}

	scopes, err := knownScopes(spec.Scopes)
	if err != nil {
		return nil, "", err
	}

	var questIDs []string
	if !spec.AllQuests {
		if questIDs, err = s.ownedQuests(ctx, userID, spec.QuestIDs); err != nil {
			return nil, "", err
		}
	}

	raw, err := newAPITokenSecret()
	if err != nil {
		return nil, "", err
	}
	token := &models.APIToken{
		ID:        uuid.New().String(),
		UserID:    userID,
		Name:      name,
		Prefix:    raw[:apiTokenShown],
		Hash:      hashAPIToken(raw),
		Scopes:    scopes,
		AllQuests: spec.AllQuests,
		CreatedAt: s.now().UTC(),
		QuestIDs:  questIDs,
	}

	tx, err := s.transactor.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return nil, "", fmt.Errorf("creating api token: begin: %w", err)
	}
	if err := s.repo.CreateTx(ctx, tx, token, questIDs); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, "", fmt.Errorf("creating api token: %w; rollback failed: %w", err, rbErr)
		}
		return nil, "", fmt.Errorf("creating api token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, "", fmt.Errorf("creating api token: commit: %w", err)
	}
	return token, raw, nil
}

// Unknown scopes are refused, not dropped, so a token never gets less than was asked.
func knownScopes(chosen []string) (models.StrArray, error) {
	var scopes models.StrArray
	for _, scope := range chosen {
		if !slices.Contains(models.APITokenScopes(), scope) {
			return nil, ErrAPITokenScope
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	if len(scopes) == 0 {
		return nil, ErrAPITokenNoScopes
	}
	return scopes, nil
}

// Refuses the whole list, so a token never silently reaches fewer games than chosen.
func (s *APITokenService) ownedQuests(ctx context.Context, userID string, chosen []string) ([]string, error) {
	var questIDs []string
	for _, id := range chosen {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(questIDs, id) {
			questIDs = append(questIDs, id)
		}
	}
	if len(questIDs) == 0 {
		return nil, ErrAPITokenNoGames
	}

	owned, err := s.quests.FindByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("creating api token: listing games: %w", err)
	}
	for _, id := range questIDs {
		if !slices.ContainsFunc(owned, func(q models.Quest) bool { return q.ID == id }) {
			return nil, ErrAPITokenGame
		}
	}
	return questIDs, nil
}

func newAPITokenSecret() (string, error) {
	secret := make([]byte, apiTokenBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("creating api token: reading random bytes: %w", err)
	}
	return apiTokenScheme + base64.RawURLEncoding.EncodeToString(secret), nil
}

// A plain digest is enough: the secret is 32 random bytes, so there is nothing
// for a slow hash to protect against guessing.
func hashAPIToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Verify returns the token and the user it acts as.
func (s *APITokenService) Verify(ctx context.Context, raw string) (*models.APIToken, *models.User, error) {
	if !strings.HasPrefix(raw, apiTokenScheme) {
		return nil, nil, ErrAPITokenInvalid
	}
	token, err := s.repo.GetByHash(ctx, hashAPIToken(raw))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrAPITokenInvalid
	}
	if err != nil {
		return nil, nil, fmt.Errorf("verifying api token: %w", err)
	}
	if token.Revoked() {
		return nil, nil, ErrAPITokenInvalid
	}
	user, err := s.users.GetByID(ctx, token.UserID)
	if err != nil {
		return nil, nil, fmt.Errorf("verifying api token: loading user: %w", err)
	}
	return token, user, nil
}

// Touch records that a token was used. A failure is logged, not returned: the
// request it belongs to has done nothing wrong.
func (s *APITokenService) Touch(ctx context.Context, token *models.APIToken) {
	now := s.now().UTC()
	if token.LastUsedAt.Time.After(now.Add(-apiTokenTouchGap)) {
		return
	}
	if err := s.repo.TouchLastUsed(ctx, token.ID, now, now.Add(-apiTokenTouchGap)); err != nil {
		s.logger.WarnContext(ctx, "api token: recording use", "token_id", token.ID, "error", err)
	}
}

// List returns a user's tokens, newest first. It leaves out revoked tokens that
// were never used: nothing in history can name them, so they are only clutter.
func (s *APITokenService) List(ctx context.Context, userID string) ([]models.APIToken, error) {
	tokens, err := s.repo.ListByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tokens, func(token models.APIToken) bool {
		return token.Revoked() && token.LastUsedAt.Time.IsZero()
	}), nil
}

// Revoke withdraws a token at once. Its row stays so history can still name it.
func (s *APITokenService) Revoke(ctx context.Context, userID, tokenID string) error {
	return s.repo.Revoke(ctx, userID, tokenID, s.now().UTC())
}

// Allows reports whether a token reaches a game. It does not check that the
// game is the user's: callers check ownership first.
func (s *APITokenService) Allows(ctx context.Context, token *models.APIToken, questID string) (bool, error) {
	if token.AllQuests {
		return true, nil
	}
	return s.repo.HasQuest(ctx, token.ID, questID)
}

// Grant adds a game made through a token to the token's games. A token given
// every game already reaches it.
func (s *APITokenService) Grant(ctx context.Context, token *models.APIToken, questID string) error {
	if token.AllQuests {
		return nil
	}
	return s.repo.AddQuest(ctx, token.ID, questID)
}
