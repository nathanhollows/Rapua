//go:generate npm run build

package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/nathanhollows/Rapua/v8/blocks"

	"github.com/joho/godotenv"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	admin "github.com/nathanhollows/Rapua/v8/internal/handlers/admin"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/api"
	players "github.com/nathanhollows/Rapua/v8/internal/handlers/players"
	public "github.com/nathanhollows/Rapua/v8/internal/handlers/public"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/mcpserver"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/internal/migrations"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/scheduler"
	"github.com/nathanhollows/Rapua/v8/internal/server"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/internal/sessions"
	"github.com/nathanhollows/Rapua/v8/internal/storage"
	console "github.com/phsym/console-slog"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"
	"github.com/urfave/cli/v2"
)

const (
	version    = "v8.7.0"
	uploadsDir = "static/uploads/"
)

func main() {
	logger := slog.New(
		console.NewHandler(os.Stdout, &console.HandlerOptions{
			Level:     slog.LevelDebug,
			AddSource: true,
		}),
	)
	slog.SetDefault(logger)

	logger.Info("starting application", "version", version)

	if err := godotenv.Load(".env"); err != nil {
		logger.Warn("could not load .env file", "error", err)
	}

	dbc := db.MustOpen(logger)

	// WithMarkAppliedOnSuccess: default bun behaviour marks a migration applied
	// before running Up, so a failed Up still gets skipped on retry. Some of
	// our migrations (20260827000000, notably) rely on failing loudly and
	// being retried after the operator fixes the underlying data.
	migrator := migrate.NewMigrator(dbc, migrations.Migrations, migrate.WithMarkAppliedOnSuccess(true))

	app := &cli.App{
		Name:        "Rapua",
		Usage:       "rapua [global options] command [command options] [arguments...]",
		Description: `An open-source platform for location-based games.`,
		Version:     version,
		Commands: []*cli.Command{
			newDBCommand(dbc, migrator, logger),
			newCreditsCommand(dbc, logger),
			newGenerateLoginCommand(dbc, logger),
			newSeedCommand(dbc, migrator, logger),
			newGenSpecCommand(),
		},
		Action: func(_ *cli.Context) error {
			runApp(logger, dbc)
			return nil
		},
	}

	err := app.Run(os.Args)
	_ = dbc.Close()
	if err != nil {
		logger.Error("application error", "error", err)
		os.Exit(1)
	}
}

func runApp(logger *slog.Logger, dbc *bun.DB) { //nolint:funlen // Main setup function
	initialiseFolders(logger)

	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	creditRepo := repositories.NewCreditRepository(dbc)
	creditPurchaseRepo := repositories.NewCreditPurchaseRepository(dbc)
	facilitatorRepo := repositories.NewFacilitatorTokenRepo(dbc)
	instanceRepo := repositories.NewQuestRepository(dbc)
	instanceSettingsRepo := repositories.NewQuestSettingsRepository(dbc)
	notificationRepo := repositories.NewNotificationRepository(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	// Separate from the editor's repos so that waiting edits stay hidden from teams.
	playedObjectiveRepo := repositories.NewPublishedObjectiveRepository(dbc, contextkeys.IsPreview)
	playedBlockRepo := repositories.NewPublishedBlockRepository(dbc, blockStateRepo, contextkeys.IsPreview)
	objectiveContextCompletionRepo := repositories.NewObjectiveContextCompletionRepository(dbc)
	questEditRepo := repositories.NewQuestEditRepository(dbc)
	runEventRepo := repositories.NewRunEventRepository(dbc)
	runVariableRepo := repositories.NewRunVariableRepository(dbc)

	shareLinkRepo := repositories.NewShareLinkRepository(dbc)
	teamRepo := repositories.NewRunRepository(dbc, contextkeys.IsPreview)
	runStartLogRepo := repositories.NewRunStartLogRepository(dbc)
	userRepo := repositories.NewUserRepository(dbc)
	uploadRepo := repositories.NewUploadRepository(dbc)
	trashedStateRepo := repositories.NewTrashedStateRepository()

	transactor := db.NewTransactor(dbc)
	localStorage := storage.NewLocalStorage("static/uploads/")

	publishedQuestRepo := repositories.NewPublishedQuestRepository(dbc)
	copyOriginRepo := repositories.NewCopyOriginRepository(dbc)

	accessService := services.NewAccessService(blockRepo, instanceRepo, objectiveRepo)
	uploadService := services.NewUploadService(transactor, uploadRepo, runEventRepo, localStorage)
	deleteService := services.NewDeleteService(
		transactor, instanceRepo,
		teamRepo, uploadRepo, objectiveRepo, runEventRepo, trashedStateRepo, dbc, uploadsDir, logger,
	)
	duplicationService := services.NewDuplicationService(
		logger, transactor, instanceRepo, instanceSettingsRepo, objectiveRepo, blockRepo,
		publishedQuestRepo, copyOriginRepo,
	)
	facilitatorService := services.NewFacilitatorService(facilitatorRepo)
	assetGenerator := services.NewAssetGenerator()
	identityService := services.NewAuthService(userRepo)
	blockService := services.NewBlockService(blockRepo, blockStateRepo)
	playedBlockService := services.NewBlockReadService(playedBlockRepo, blockStateRepo)
	emailService := services.NewEmailService()
	instanceSettingsService := services.NewQuestSettingsService(instanceSettingsRepo)
	objectiveService := services.NewObjectiveService(transactor, objectiveRepo)

	sectionFinishRepo := repositories.NewSectionFinishRepository(dbc)
	navigationService := services.NewNavigationService(
		transactor,
		playedObjectiveRepo,
		objectiveContextCompletionRepo,
		sectionFinishRepo,
		playedBlockRepo,
		teamRepo,
		runEventRepo,
		runVariableRepo,
		logger,
	)
	checkInService := services.NewCheckInService(
		transactor,
		teamRepo, playedBlockService,
		playedObjectiveRepo, objectiveContextCompletionRepo,
		sectionFinishRepo, playedBlockRepo,
		runEventRepo, runVariableRepo,
	)
	notificationService := services.NewNotificationService(transactor, notificationRepo, teamRepo, runEventRepo)
	userService := services.NewUserService(userRepo, instanceRepo)
	monthlyCreditTopupJob := services.NewMonthlyCreditTopupService(transactor, creditRepo, logger)
	staleCreditCleanupService := services.NewStalePurchaseCleanupService(transactor, logger)
	orphanedUploadsCleanupService := services.NewOrphanedUploadsCleanupService(uploadRepo, logger, uploadsDir)
	creditService := services.NewCreditService(transactor, creditRepo, runStartLogRepo, userRepo)
	stripeService := services.NewStripeService(transactor, creditService, creditPurchaseRepo, userRepo, logger)
	runService := services.NewRunService(
		transactor, teamRepo, creditService, blockStateRepo,
		playedObjectiveRepo, objectiveContextCompletionRepo,
		sectionFinishRepo, playedBlockRepo,
		runEventRepo, runVariableRepo,
	)
	leaderBoardService := services.NewLeaderBoardService()
	questService := services.NewQuestService(
		transactor,
		instanceRepo,
		instanceSettingsRepo,
		blockRepo,
		objectiveRepo,
		publishedQuestRepo,
	)
	templateService := services.NewTemplateService(
		duplicationService, instanceRepo, instanceSettingsRepo, shareLinkRepo,
	)
	lintService := services.NewLintService(
		instanceRepo, instanceSettingsRepo, objectiveRepo, blockRepo, blocks.Registry(),
	)
	exportService := services.NewExportService(instanceRepo, instanceSettingsRepo, objectiveRepo, blockRepo)
	importService := services.NewImportService(
		logger, transactor, instanceRepo, instanceSettingsRepo, objectiveRepo, blockRepo, trashedStateRepo,
		publishedQuestRepo,
	)
	historyService := history.NewService(questEditRepo, exportService, importService, transactor, logger)
	publishService := services.NewPublishService(
		publishedQuestRepo, instanceRepo, exportService,
		transactor, historyService.Lock, logger,
	)
	historyService.OnRecorded(publishService.AfterEdit)
	historyService.SplitAt(publishService.ReleaseTimes)
	gameScheduleService := services.NewGameScheduleService(instanceRepo, publishService)

	historyConsolidationService := history.NewConsolidationService(
		questEditRepo, runEventRepo, transactor, historyService, logger,
	)

	sessions.Start()

	jobs := scheduler.NewScheduler(logger)
	jobs.AddJob("Monthly Credit Top-Up", monthlyCreditTopupJob.TopUpCredits, scheduler.NextFirstOfMonth)
	jobs.AddJob("Stale Credit Purchase Cleanup", staleCreditCleanupService.CleanupStalePurchases, scheduler.NextDaily)
	jobs.AddJob(
		"Orphaned Uploads Cleanup",
		func(ctx context.Context) error {
			if err := orphanedUploadsCleanupService.CleanupOrphanedUploads(ctx); err != nil {
				return err
			}
			return orphanedUploadsCleanupService.CleanupEmptyDirectories(ctx)
		},
		scheduler.NextDaily,
	)

	jobs.AddJob("Quest History Consolidation", historyConsolidationService.Run, scheduler.NextDaily)

	sessionKey := os.Getenv("SESSION_KEY")
	if sessionKey == "" {
		logger.Warn("SESSION_KEY not set - magic login links and API changes to games will not work")
		sessionKey = "default-key-for-development-only"
	}
	magicTokenService := services.NewMagicTokenService([]byte(sessionKey))

	publicHandler := public.NewHandler(
		logger, identityService, deleteService, emailService,
		&templateService, userService, magicTokenService,
	)
	playerHandler := players.NewPlayerHandler(
		logger, playedBlockService, checkInService, questService, leaderBoardService,
		navigationService, notificationService, runService, uploadService,
	)
	variableService := services.NewVariableService(objectiveRepo, blockRepo)
	apiTokenService := services.NewAPITokenService(
		logger, transactor, repositories.NewAPITokenRepository(dbc), userRepo, instanceRepo,
	)
	dataExportService := services.NewDataExportService(
		logger, teamRepo, runService, runEventRepo, objectiveRepo, &uploadRepo, exportService, questEditRepo,
		publishedQuestRepo, copyOriginRepo, uploadsDir,
	)
	findingsService := services.NewFindingsService(
		runEventRepo, publishedQuestRepo, objectiveRepo,
	)
	adminHandler := admin.NewAdminHandler(
		logger, accessService, assetGenerator, identityService, blockService, lintService,
		variableService, creditService, creditPurchaseRepo, deleteService, duplicationService,
		exportService, importService, historyService, publishService, facilitatorService, gameScheduleService,
		instanceRepo, questService, instanceSettingsService,
		objectiveService, notificationService,
		runService, templateService, uploadService, userService,
		leaderBoardService, stripeService, apiTokenService, dataExportService, findingsService,
	)

	gameAPIService := services.NewGameAPIService(services.GameAPIDeps{
		Logger: logger,
		Tokens: apiTokenService, Quests: instanceRepo, Export: exportService, History: historyService,
		Importer: importService, Runs: teamRepo, BlockStates: blockStateRepo, Templates: &templateService,
		Copier: duplicationService, Publisher: publishService,
		// Not sessionKey: its development fallback is public, and a plan signed
		// with it could be forged.
		Plans: services.NewPlanTokenService([]byte(os.Getenv("SESSION_KEY"))),
	})
	agentAPI := &server.AgentAPI{
		Handler: api.NewHandler(logger, gameAPIService),
		MCP:     mcpserver.New(logger, gameAPIService),
		Auth:    middlewares.APITokenAuth(logger, apiTokenService, services.ErrAPITokenInvalid),
	}

	server.Start(logger, publicHandler, playerHandler, adminHandler, agentAPI, jobs)
}

func initialiseFolders(logger *slog.Logger) {
	folders := []string{
		"assets/",
	}
	for _, folder := range folders {
		if _, err := os.Stat(folder); err != nil {
			if err = os.MkdirAll(folder, 0o750); err != nil {
				logger.Error("could not create directory", "folder", folder, "error", err)
				os.Exit(1)
			}
		}
	}
}
