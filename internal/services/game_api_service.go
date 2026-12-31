package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

var (
	// ErrAPIScope is something the token was not given permission to do.
	ErrAPIScope = errors.New("this token does not have permission to do that")
	// ErrAPILiveScope is a running game, with a token limited to the others.
	ErrAPILiveScope = errors.New("this game is running, and this token cannot change running games")
	// ErrAPIOnlyLiveScope is a game that is not running, with a token limited
	// to those that are.
	ErrAPIOnlyLiveScope = errors.New("this game is not running, and this token can only change running games")
	// ErrAPIGameScope is a game of the user's that the token was not given.
	ErrAPIGameScope = errors.New("this token has not been given this game")
	// ErrAPIGameNotFound is a game that does not exist or is someone else's.
	// The two are one error so a token cannot probe for other people's ids.
	ErrAPIGameNotFound = errors.New("no game with that id")
	// ErrAPITemplate is a change asked of a template, which the API only reads.
	ErrAPITemplate = errors.New("templates cannot be changed through the API")
	// ErrPlanStale is a game whose content changed after it was planned.
	ErrPlanStale = errors.New("the game has changed since this plan; plan the change again")
	// ErrAPIUnpublished is a running game holding edits an allow_live change
	// would publish along with its own.
	ErrAPIUnpublished = errors.New(
		"other edits are waiting to be published; ask the person to publish them, or plan without allow_live")
	// ErrAPIObjectiveNotFound is an objective the game does not have.
	ErrAPIObjectiveNotFound = errors.New("this game has no objective with that id or slug")
	// ErrAPIOneChange is a change sent as neither edits nor a document, or both.
	ErrAPIOneChange = errors.New("send the change as either edits or a whole document")
	// ErrAPINoteTooLong is a note that would not fit a History row.
	ErrAPINoteTooLong = fmt.Errorf("keep the note to %d characters", MaxPlanNote)
	// ErrAPINameRequired is a template asked for with no name.
	ErrAPINameRequired = errors.New("give the template a name")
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
	// LastEdited and Runs tell apart games of the same name.
	LastEdited *time.Time       `json:"last_edited,omitempty"`
	Runs       *models.RunTally `json:"runs,omitempty"`
}

// playingWithin is how recently a team has to have done something to count as
// playing now: long enough to walk between two stops.
const playingWithin = time.Hour

type GameAPITokens interface {
	Allows(ctx context.Context, token *models.APIToken, questID string) (bool, error)
	Grant(ctx context.Context, token *models.APIToken, questID string) error
}

type GameAPIQuests interface {
	GetByID(ctx context.Context, id string) (*models.Quest, error)
	FindByUserID(ctx context.Context, userID string) ([]models.Quest, error)
	FindTemplates(ctx context.Context, userID string) ([]models.Quest, error)
}

type GameAPIExporter interface {
	ExportInstance(ctx context.Context, questID string) (*game.GameDoc, []string, error)
}

// GameAPIHistory is the history service, declared here as the history package
// imports this one.
type GameAPIHistory interface {
	Lock(questID string) func()
	Record(ctx context.Context, questID, userID string) (bool, error)
	RecordAs(ctx context.Context, questID, userID, via, note string) (*models.QuestEdit, error)
	RecordCreated(ctx context.Context, questID, userID, note string) error
	Snapshot(ctx context.Context, questID string) (*game.GameDoc, string, error)
	LatestID(ctx context.Context, questID string) (int64, error)
	LastEdited(ctx context.Context, questIDs []string) (map[string]time.Time, error)
	Describe(changes []game.Change) (string, []string)
}

type GameAPIImporter interface {
	ImportCreate(ctx context.Context, userID string, doc *game.GameDoc) (*ImportResult, error)
	ImportUpdate(ctx context.Context, userID, questID string, doc *game.GameDoc) (*ImportResult, error)
}

type GameAPIRuns interface {
	Tally(ctx context.Context, questIDs []string, activeSince time.Time) (map[string]models.RunTally, error)
}

type GameAPIBlockStates interface {
	CountRunsWithProgress(ctx context.Context, questID string, blockIDs []string) (int, error)
}

type GameAPITemplates interface {
	CreateFromInstance(ctx context.Context, userID, questID, name string) (*models.Quest, error)
}

type GameAPICopier interface {
	DuplicateQuest(ctx context.Context, user *models.User, questID, name string) (*models.Quest, error)
	CreateQuestFromTemplate(ctx context.Context, user *models.User, templateID, name string) (*models.Quest, error)
}

// GameAPIDeps is a struct because the service needs most of the app.
type GameAPIDeps struct {
	Logger      *slog.Logger
	Tokens      GameAPITokens
	Quests      GameAPIQuests
	Export      GameAPIExporter
	History     GameAPIHistory
	Importer    GameAPIImporter
	Runs        GameAPIRuns
	BlockStates GameAPIBlockStates
	Templates   GameAPITemplates
	Copier      GameAPICopier
	Publisher   GameAPIPublisher
	Plans       *PlanTokenService
}

// GameAPIService is everything an agent can do to games. The HTTP API and the
// MCP tools both call it, so they cannot drift apart in what they allow.
type GameAPIService struct {
	logger      *slog.Logger
	tokens      GameAPITokens
	quests      GameAPIQuests
	export      GameAPIExporter
	history     GameAPIHistory
	importer    GameAPIImporter
	runs        GameAPIRuns
	blockStates GameAPIBlockStates
	templates   GameAPITemplates
	copier      GameAPICopier
	publisher   GameAPIPublisher
	plans       *PlanTokenService
}

func NewGameAPIService(deps GameAPIDeps) *GameAPIService {
	return &GameAPIService{
		logger: deps.Logger, tokens: deps.Tokens, quests: deps.Quests, export: deps.Export, history: deps.History,
		importer: deps.Importer, runs: deps.Runs, blockStates: deps.BlockStates, templates: deps.Templates,
		copier:    deps.Copier,
		publisher: deps.Publisher, plans: deps.Plans,
	}
}

// ListGames lists the games and templates the token may read.
func (s *GameAPIService) ListGames(ctx context.Context, p Principal) ([]GameSummary, error) {
	readsGames, readsTemplates := p.Token.Can(models.ScopeGamesRead), p.Token.Can(models.ScopeTemplatesRead)
	if !readsGames && !readsTemplates {
		return nil, ErrAPIScope
	}
	list := []GameSummary{}
	if readsGames {
		games, err := s.listGames(ctx, p)
		if err != nil {
			return nil, err
		}
		list = append(list, games...)
	}
	if readsTemplates {
		templates, err := s.quests.FindTemplates(ctx, p.User.ID)
		if err != nil {
			return nil, fmt.Errorf("listing templates: %w", err)
		}
		for i := range templates {
			list = append(list, GameSummary{ID: templates[i].ID, Name: templates[i].Name, Template: true})
		}
	}
	return list, nil
}

func (s *GameAPIService) listGames(ctx context.Context, p Principal) ([]GameSummary, error) {
	quests, err := s.quests.FindByUserID(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing games: %w", err)
	}
	ids := make([]string, len(quests))
	for i := range quests {
		ids[i] = quests[i].ID
	}
	edited, err := s.history.LastEdited(ctx, ids)
	if err != nil {
		return nil, err
	}
	tallies, err := s.runs.Tally(ctx, ids, time.Now().Add(-playingWithin))
	if err != nil {
		return nil, fmt.Errorf("counting runs: %w", err)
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
		last, recorded := edited[quests[i].ID]
		if !recorded {
			last = quests[i].UpdatedAt
		}
		tally := tallies[quests[i].ID]
		games = append(games, GameSummary{
			ID:         quests[i].ID,
			Name:       quests[i].Name,
			Status:     quests[i].GetStatus().String(),
			LastEdited: &last,
			Runs:       &tally,
		})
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

// GetOutline returns a game's structure and settings without its objectives'
// blocks, which are most of a large game.
func (s *GameAPIService) GetOutline(ctx context.Context, p Principal, questID string) (*game.Outline, error) {
	doc, err := s.GetGame(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	return game.NewOutline(doc), nil
}

// GetObjective returns one objective in full, found by id or slug.
func (s *GameAPIService) GetObjective(
	ctx context.Context, p Principal, questID, ref string,
) (*game.ObjectiveView, error) {
	doc, err := s.GetGame(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	view := game.ViewObjective(doc, ref)
	if view == nil {
		return nil, ErrAPIObjectiveNotFound
	}
	return view, nil
}

// LintGame lints the game as it is stored. It lints the exported document, so
// every path names a place in what GetGame returns.
func (s *GameAPIService) LintGame(ctx context.Context, p Principal, questID string) (game.LintResult, error) {
	doc, err := s.GetGame(ctx, p, questID)
	if err != nil {
		return game.LintResult{}, err
	}
	return listed(game.Lint(doc, blocks.Registry())), nil
}

// LintDocument lints a raw document without saving it.
func LintDocument(raw []byte) game.LintResult {
	return listed(game.LintJSON(raw, blocks.Registry()))
}

// listed makes "none" an empty list, as a null reads like a missing answer.
func listed(result game.LintResult) game.LintResult {
	if result.Errors == nil {
		result.Errors = []game.LintDiag{}
	}
	if result.Warnings == nil {
		result.Warnings = []game.LintDiag{}
	}
	return result
}

func (s *GameAPIService) owned(ctx context.Context, p Principal, questID string) (*models.Quest, error) {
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
	return quest, nil
}

// reach loads a game the principal may read. Ownership comes before the
// token's scope so that someone else's game reads as missing, not forbidden.
// Templates sit outside the token's game selection: templates:read covers all
// of them.
func (s *GameAPIService) reach(ctx context.Context, p Principal, questID string) (*models.Quest, error) {
	quest, err := s.owned(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	if quest.IsTemplate {
		if !p.Token.Can(models.ScopeTemplatesRead) {
			return nil, ErrAPIScope
		}
		return quest, nil
	}
	if !p.Token.Can(models.ScopeGamesRead) {
		return nil, ErrAPIScope
	}
	if err := s.selected(ctx, p, questID); err != nil {
		return nil, err
	}
	return quest, nil
}

// selected refuses a game outside the ones the token was given.
func (s *GameAPIService) selected(ctx context.Context, p Principal, questID string) error {
	ok, err := s.tokens.Allows(ctx, p.Token, questID)
	if err != nil {
		return fmt.Errorf("checking token games: %w", err)
	}
	if !ok {
		return ErrAPIGameScope
	}
	return nil
}
