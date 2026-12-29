package admin

import (
	"context"
	"log/slog"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/internal/sessions"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

// htmxHeaderTrue is the string value "true" used in HTMX header comparisons.
const htmxHeaderTrue = "true"

type AccessService interface {
	CanAdminAccessBlock(ctx context.Context, userID, blockID string) (bool, error)
	CanAdminAccessQuest(ctx context.Context, userID, instanceID string) (bool, error)
	CanAdminAccessBlockOwner(
		ctx context.Context,
		userID, ownerID string,
		blockContext blocks.BlockContext,
	) (bool, error)
}

// LintService reports what is wrong with a quest as it currently stands, so the
// builder can say so while it is being built rather than only at import.
type LintService interface {
	LintQuest(ctx context.Context, questID string) (services.QuestLint, error)
	UnusableDepends(ctx context.Context, questID, owner string, names []string) (map[string]string, error)
}

type BlockService interface {
	// NewBlockWithOwnerAndContext creates a new content block for the given owner and context
	NewBlockWithOwnerAndContext(
		ctx context.Context,
		ownerID string,
		blockContext blocks.BlockContext,
		blockType string,
	) (blocks.Block, error)
	// NewBlockState creates a new player state for the given block and team
	NewBlockState(ctx context.Context, blockID, runCode, questID string) (blocks.PlayerState, error)
	// NewMockBlockState creates a mock player state (for testing/demo scenarios)
	NewMockBlockState(ctx context.Context, blockID, runCode, questID string) (blocks.PlayerState, error)

	// GetByBlockID fetches a content block by its ID
	GetByBlockID(ctx context.Context, blockID string) (blocks.Block, error)
	// GetBlockWithStateByBlockIDAndRunCode fetches a block + its state
	// for the given block ID and team
	GetBlockWithStateByBlockIDAndRunCode(
		ctx context.Context,
		blockID, runCode, questID string,
	) (blocks.Block, blocks.PlayerState, error)
	// FindByOwnerIDAndContext fetches all content blocks for an owner with specific context
	FindByOwnerIDAndContext(
		ctx context.Context,
		ownerID string,
		blockContext blocks.BlockContext,
	) (blocks.Blocks, error)
	// FindByOwnerID fetches all content blocks for an owner
	FindByOwnerID(ctx context.Context, ownerID string) (blocks.Blocks, error)
	// FindPointsByOwnerIDs sums each owner's block points in one query, to
	// avoid an N+1 fetch per row when badging many objectives at once.
	FindPointsByOwnerIDs(ctx context.Context, ownerIDs []string) (map[string]int, error)
	// FindByOwnerIDAndRunCodeWithState fetches all blocks and their states
	// for the given owner and team
	FindByOwnerIDAndRunCodeWithState(
		ctx context.Context,
		ownerID, runCode, questID string,
	) ([]blocks.Block, map[string]blocks.PlayerState, error)
	// FindByOwnerIDAndRunCodeWithStateAndContext fetches all blocks and their states
	// for the given owner, team, and context
	FindByOwnerIDAndRunCodeWithStateAndContext(
		ctx context.Context,
		ownerID, runCode, questID string,
		blockContext blocks.BlockContext,
	) ([]blocks.Block, map[string]blocks.PlayerState, error)

	// UpdateBlock updates the data for the given block
	UpdateBlock(ctx context.Context, block blocks.Block, data map[string][]string) (blocks.Block, error)
	// UpdateBlockVars replaces what a block sets and waits on; nil leaves a
	// field alone.
	UpdateBlockVars(ctx context.Context, block blocks.Block, sets *string, depends *[]string) (blocks.Block, error)
	// ReorderBlocks changes the display/order of blocks at a location
	ReorderBlocks(ctx context.Context, blockIDs []string) error
	// MoveBlock puts a block in the other half of its objective and orders the list it joins
	MoveBlock(ctx context.Context, blockID string, to blocks.BlockContext, order []string) error
	// CreatePageKit fills the start or finish page from a template.
	CreatePageKit(
		ctx context.Context, questID string, blockContext blocks.BlockContext, kit services.BlockKit, questName string,
	) ([]blocks.Block, error)
	// CreateKit adds a section template's blocks to the end of a list, all or none
	CreateKit(
		ctx context.Context, ownerID string, blockContext blocks.BlockContext, kit services.BlockKit, points int,
	) ([]blocks.Block, error)
}

// VariableService answers what a quest's blocks set and wait on.
type VariableService interface {
	QuestVariables(ctx context.Context, questID string) ([]string, error)
	UsageByOwner(ctx context.Context, questID string) (map[string]services.VarUsage, error)
}

type CreditService interface {
	GetCreditAdjustments(
		ctx context.Context,
		filter services.CreditAdjustmentFilter,
	) ([]models.CreditAdjustments, error)
	GetRunStartLogsSummary(
		ctx context.Context,
		filter services.RunStartLogFilter,
	) ([]services.RunStartSummary, error)
}

type DeleteService interface {
	DeleteBlock(ctx context.Context, blockID string) error
	DeleteQuest(ctx context.Context, userID, instanceID string) error
	DeleteObjective(ctx context.Context, objectiveID string) error
	DeleteTeams(ctx context.Context, instanceID string, teamIDs []string) error
	DeleteUser(ctx context.Context, userID string) error
}

type DuplicationService interface {
	DuplicateQuest(
		ctx context.Context,
		user *models.User,
		sourceInstanceID string,
		name string,
	) (*models.Quest, error)
	CreateTemplateFromQuest(
		ctx context.Context,
		user *models.User,
		sourceInstanceID string,
		name string,
	) (*models.Quest, error)
	CreateQuestFromTemplate(
		ctx context.Context,
		user *models.User,
		templateID string,
		name string,
	) (*models.Quest, error)
	CreateQuestFromSharedTemplate(
		ctx context.Context,
		user *models.User,
		templateID string,
		name string,
	) (*models.Quest, error)
}

type FacilitatorService interface {
	CreateFacilitatorToken(
		ctx context.Context,
		instanceID string,
		objectives []string,
		duration time.Duration,
	) (string, error)
	ValidateToken(ctx context.Context, token string) (*models.FacilitatorToken, error)
	CleanupExpiredTokens(ctx context.Context) error
}

type GameScheduleService interface {
	Start(ctx context.Context, instance *models.Quest) error
	Stop(ctx context.Context, instance *models.Quest) error
	SetStartTime(ctx context.Context, instance *models.Quest, start time.Time) error
	SetEndTime(ctx context.Context, instance *models.Quest, end time.Time) error
	ScheduleGame(ctx context.Context, instance *models.Quest, start, end time.Time) error
}

type QuestService interface {
	// CreateQuest creates a new quest for the given user
	CreateQuest(ctx context.Context, name string, user *models.User) (*models.Quest, error)

	// FindByUserID returns all instances for the given user
	FindByUserID(ctx context.Context, userID string) ([]models.Quest, error)
	// FindQuestIDsForUser returns the IDs of all quests for the given user
	FindQuestIDsForUser(ctx context.Context, userID string) ([]string, error)

	// GetByID finds an instance by ID
	GetByID(ctx context.Context, id string) (*models.Quest, error)
	// Update updates an instance
	Update(ctx context.Context, instance *models.Quest) error
}

type IdentityService interface {
	GetAuthenticatedUser(r *http.Request) (*models.User, error)
}

// QuestLoader loads a quest with all relations needed for the admin panel.
type QuestLoader interface {
	GetByIDWithRelations(ctx context.Context, id string) (*models.Quest, error)
}

type QuestSettingsService interface {
	SaveSettings(ctx context.Context, settings *models.QuestSettings) error
	GetQuestSettings(ctx context.Context, instanceID string) (*models.QuestSettings, error)
}

type NotificationService interface {
	SendNotification(ctx context.Context, runCode string, content string) (models.Notification, error)
	SendNotificationToAllTeams(ctx context.Context, instanceID string, content string) error
	GetNotifications(ctx context.Context, runCode string) ([]models.Notification, error)
}

type RunService interface {
	// AddTeams adds teams to the database
	AddTeams(ctx context.Context, instanceID string, count int) ([]models.Run, error)

	// FindAll returns all teams for an instance
	FindAll(ctx context.Context, instanceID string) ([]models.Run, error)
	// GetRunByCode returns a run by code
	GetRunByCode(ctx context.Context, code string) (*models.Run, error)

	// LoadRelations loads all relations for a team
	LoadRelations(ctx context.Context, team *models.Run) error

	GetIncompleteObjectives(ctx context.Context, questID, runCode string) ([]models.Objective, error)
	GetRunLog(ctx context.Context, quest *models.Quest, team *models.Run) (services.RunLog, error)
	PlayedObjectives(ctx context.Context, questID string) ([]models.Objective, error)
	PlayedSettings(ctx context.Context, questID string) (models.QuestSettings, error)
	RecentActivity(ctx context.Context, quest *models.Quest, within time.Duration, limit int) ([]services.ActivityEntry, error)
	GetRunProgress(ctx context.Context, questID, runCode string) (services.RunProgress, error)
	GetQuestRunSummaries(ctx context.Context, questID string) (map[string]services.RunSummary, error)
	// CachedStations reads every station of a quest for a facilitator's page, which
	// anyone with a link can load, so the read is shared for a few seconds.
	CachedStations(ctx context.Context, questID string) (services.StationReport, error)
}

type UploadService interface {
	UploadFile(
		ctx context.Context,
		file multipart.File,
		fileHeader *multipart.FileHeader,
		data services.UploadMetadata,
	) (*models.Upload, error)
	Search(ctx context.Context, filters map[string]string) ([]*models.Upload, error)
}

type UserService interface {
	// CreateUser creates a new user
	CreateUser(ctx context.Context, user *models.User, passwordConfirm string) error
	// UpdateUser updates a user
	UpdateUser(ctx context.Context, user *models.User) error
	// UpdateUserProfile updates a user's profile with form data
	UpdateUserProfile(ctx context.Context, user *models.User, profile map[string]string) error
	// ChangePassword changes a user's password
	ChangePassword(ctx context.Context, user *models.User, oldPassword, newPassword, confirmPassword string) error
	// SwitchQuest switches the user's current quest
	SwitchQuest(ctx context.Context, user *models.User, instanceID string) error
}

type LeaderBoardService interface {
	// GetLeaderBoardData returns sorted and ranked leaderboard data
	GetLeaderBoardData(
		ctx context.Context,
		teams []models.Run,
		lastSeen map[string]time.Time,
		summaries map[string]services.RunSummary,
		rankingScheme string,
		sortField string,
		sortOrder string,
	) ([]services.LeaderBoardTeamData, error)
}

// APITokenService manages the tokens an admin gives to agents and scripts.
type APITokenService interface {
	Create(ctx context.Context, userID string, spec services.NewAPIToken) (*models.APIToken, string, error)
	List(ctx context.Context, userID string) ([]models.APIToken, error)
	Revoke(ctx context.Context, userID, tokenID string) error
}

// Handler provides admin functionality for managing game instances.
type Handler struct {
	logger                  *slog.Logger
	accessService           AccessService
	assetGenerator          services.AssetGenerator
	identityService         IdentityService
	blockService            BlockService
	lintService             LintService
	variableService         VariableService
	creditService           CreditService
	creditPurchaseRepo      CreditPurchaseRepository
	deleteService           DeleteService
	duplicationService      DuplicationService
	exportService           *services.ExportService
	importService           *services.ImportService
	historyService          HistoryService
	facilitatorService      FacilitatorService
	gameScheduleService     GameScheduleService
	questLoader             QuestLoader
	questService            QuestService
	instanceSettingsService QuestSettingsService
	objectiveService        services.ObjectiveService
	notificationService     NotificationService
	runService              RunService
	templateService         services.TemplateService
	uploadService           UploadService
	userService             UserService
	leaderBoardService      LeaderBoardService
	stripeService           StripeService
	apiTokenService         APITokenService
	dataExportService       *services.DataExportService
}

func NewAdminHandler(
	logger *slog.Logger,
	accessService AccessService,
	assetGenerator services.AssetGenerator,
	identityService IdentityService,
	blockService BlockService,
	lintService LintService,
	variableService VariableService,
	creditService CreditService,
	creditPurchaseRepo CreditPurchaseRepository,
	deleteService DeleteService,
	duplicationService DuplicationService,
	exportService *services.ExportService,
	importService *services.ImportService,
	historyService HistoryService,
	facilitatorService FacilitatorService,
	gameScheduleService GameScheduleService,
	questLoader QuestLoader,
	questService QuestService,
	instanceSettingsService QuestSettingsService,
	objectiveService services.ObjectiveService,
	notificationService NotificationService,
	runService RunService,
	templateService services.TemplateService,
	uploadService UploadService,
	userService UserService,
	leaderBoardService LeaderBoardService,
	stripeService StripeService,
	apiTokenService APITokenService,
	dataExportService *services.DataExportService,
) *Handler {
	return &Handler{
		logger:                  logger,
		accessService:           accessService,
		assetGenerator:          assetGenerator,
		identityService:         identityService,
		blockService:            blockService,
		lintService:             lintService,
		variableService:         variableService,
		creditService:           creditService,
		creditPurchaseRepo:      creditPurchaseRepo,
		deleteService:           deleteService,
		duplicationService:      duplicationService,
		exportService:           exportService,
		importService:           importService,
		historyService:          historyService,
		facilitatorService:      facilitatorService,
		gameScheduleService:     gameScheduleService,
		questLoader:             questLoader,
		questService:            questService,
		instanceSettingsService: instanceSettingsService,
		objectiveService:        objectiveService,
		notificationService:     notificationService,
		runService:              runService,
		templateService:         templateService,
		uploadService:           uploadService,
		userService:             userService,
		leaderBoardService:      leaderBoardService,
		stripeService:           stripeService,
		apiTokenService:         apiTokenService,
		dataExportService:       dataExportService,
	}
}

// GetIdentityService returns the IdentityService used by the handler.
func (h *Handler) GetIdentityService() IdentityService {
	return h.identityService
}

// GetQuestLoader returns the QuestLoader used by the handler.
func (h *Handler) GetQuestLoader() QuestLoader {
	return h.questLoader
}

// UserFromContext retrieves the user from the context.
// User will always be in the context because of the middleware.
func (h *Handler) UserFromContext(ctx context.Context) *models.User {
	user, ok := ctx.Value(contextkeys.UserKey).(*models.User)
	if !ok {
		return nil
	}
	return user
}

func (h *Handler) handleError(
	w http.ResponseWriter,
	r *http.Request,
	logMsg string,
	flashMsg string,
	params ...any,
) {
	h.logger.ErrorContext(r.Context(), logMsg, params...)
	err := templates.Toast(*flash.NewError(flashMsg)).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), logMsg+" - rendering template", "error", err)
	}
}

// handleErrorWithStatus is handleError with the status the failure deserves, so
// a script can tell a refused request from one that worked.
func (h *Handler) handleErrorWithStatus(
	w http.ResponseWriter, r *http.Request, status int, logMsg, flashMsg string, params ...any,
) {
	w.WriteHeader(status)
	h.handleError(w, r, logMsg, flashMsg, params...)
}

// QuestRunningToast reports an edit refused because the game is running, in the
// same out-of-band toast every other refusal uses. Exported because the
// middleware that makes the decision sits below the templates.
func (h *Handler) QuestRunningToast(w http.ResponseWriter, r *http.Request) error {
	return templates.Toast(*flash.NewError(middlewares.QuestRunningMessage)).Render(r.Context(), w)
}

func (h *Handler) handleSuccess(w http.ResponseWriter, r *http.Request, flashMsg string) {
	err := templates.Toast(*flash.NewSuccess(flashMsg)).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "rendering success template", "error", err)
	}
}

// setCurrentQuest stores the current quest ID in the admin session.
func (h *Handler) setCurrentQuest(w http.ResponseWriter, r *http.Request, instanceID string) {
	session, err := sessions.Get(r, "admin")
	if err != nil {
		h.logger.ErrorContext(r.Context(), "setCurrentQuest: getting session", "error", err)
		return
	}
	session.Values["current_instance"] = instanceID
	if err := session.Save(r, w); err != nil {
		h.logger.ErrorContext(r.Context(), "setCurrentQuest: saving session", "error", err)
	}
}

// redirect is a helper function to redirect the user to a new page.
// It accounts for htmx requests and redirects the user to the referer.
func (h *Handler) redirect(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("Hx-Request") == htmxHeaderTrue {
		w.Header().Set("Hx-Redirect", path)
		return
	}
	http.Redirect(w, r, path, http.StatusFound)
}
