package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

var (
	// ErrAPIScope is something the token was not given permission to do.
	ErrAPIScope = errors.New("this token does not have permission to do that")
	// ErrAPIGameScope is a game of the user's that the token was not given.
	ErrAPIGameScope = errors.New("this token has not been given this game")
	// ErrAPIGameNotFound is a game that does not exist or is someone else's.
	// The two are one error so a token cannot probe for other people's ids.
	ErrAPIGameNotFound = errors.New("no game with that id")
)

// Principal is who an API request acts as: the admin, through one of their tokens.
type Principal struct {
	User  *models.User
	Token *models.APIToken
}

// GameSummary is one game as a listing shows it.
type GameSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Template bool   `json:"template"`
}

type GameAPITokens interface {
	Allows(ctx context.Context, token *models.APIToken, questID string) (bool, error)
}

type GameAPIQuests interface {
	GetByID(ctx context.Context, id string) (*models.Quest, error)
	FindByUserID(ctx context.Context, userID string) ([]models.Quest, error)
	FindTemplates(ctx context.Context, userID string) ([]models.Quest, error)
}

type GameAPIExporter interface {
	ExportInstance(ctx context.Context, questID string) (*game.GameDoc, []string, error)
}

// GameAPIService is everything an agent can do to games. The HTTP API and the
// MCP tools both call it, so they cannot drift apart in what they allow.
type GameAPIService struct {
	tokens GameAPITokens
	quests GameAPIQuests
	export GameAPIExporter
}

func NewGameAPIService(tokens GameAPITokens, quests GameAPIQuests, export GameAPIExporter) *GameAPIService {
	return &GameAPIService{tokens: tokens, quests: quests, export: export}
}

// ListGames lists the games the token reaches.
func (s *GameAPIService) ListGames(ctx context.Context, p Principal) ([]GameSummary, error) {
	quests, err := s.quests.FindByUserID(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing games: %w", err)
	}
	games := make([]GameSummary, 0, len(quests))
	for i := range quests {
		ok, allowErr := s.tokens.Allows(ctx, p.Token, quests[i].ID)
		if allowErr != nil {
			return nil, fmt.Errorf("listing games: %w", allowErr)
		}
		if !ok {
			continue
		}
		games = append(games, GameSummary{
			ID:     quests[i].ID,
			Name:   quests[i].Name,
			Status: quests[i].GetStatus().String(),
		})
	}

	if !p.Token.Can(models.ScopeTemplatesRead) {
		return games, nil
	}
	templates, err := s.quests.FindTemplates(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing templates: %w", err)
	}
	for i := range templates {
		games = append(games, GameSummary{ID: templates[i].ID, Name: templates[i].Name, Template: true})
	}
	return games, nil
}

// GetGame returns a game as the document an agent edits and sends back.
func (s *GameAPIService) GetGame(ctx context.Context, p Principal, questID string) (*game.GameDoc, error) {
	if _, err := s.reach(ctx, p, questID); err != nil {
		return nil, err
	}
	doc, _, err := s.export.ExportInstance(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("reading game: %w", err)
	}
	return doc, nil
}

// LintGame lints the game as it is stored. It lints the exported document, so
// every path names a place in what GetGame returns.
func (s *GameAPIService) LintGame(ctx context.Context, p Principal, questID string) (game.LintResult, error) {
	doc, err := s.GetGame(ctx, p, questID)
	if err != nil {
		return game.LintResult{}, err
	}
	return game.Lint(doc, blocks.Registry()), nil
}

// reach loads a game the principal may read. Ownership comes before the
// token's scope so that someone else's game reads as missing, not forbidden.
// Templates sit outside the token's game selection: templates:read covers all
// of them.
func (s *GameAPIService) reach(ctx context.Context, p Principal, questID string) (*models.Quest, error) {
	quest, err := s.quests.GetByID(ctx, questID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAPIGameNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading game: %w", err)
	}
	if quest.UserID != p.User.ID {
		return nil, ErrAPIGameNotFound
	}
	if quest.IsTemplate {
		if !p.Token.Can(models.ScopeTemplatesRead) {
			return nil, ErrAPIScope
		}
		return quest, nil
	}
	ok, err := s.tokens.Allows(ctx, p.Token, questID)
	if err != nil {
		return nil, fmt.Errorf("checking token games: %w", err)
	}
	if !ok {
		return nil, ErrAPIGameScope
	}
	return quest, nil
}
