package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi"
	"github.com/go-chi/chi/middleware"
	"github.com/gorilla/csrf"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/filesystem"
	admin "github.com/nathanhollows/Rapua/v8/internal/handlers/admin"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/api"
	players "github.com/nathanhollows/Rapua/v8/internal/handlers/players"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/public"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/static"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
)

const (
	compressLevel = 5
	csrfKeyLength = 32
)

// downloadTimeout covers a quest's photos over a slow connection, which the
// server's ordinary write timeout would cut off.
const downloadTimeout = 30 * time.Minute

func allowSlowDownloads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/runs/download" {
			// Failing leaves the ordinary timeout, which small downloads fit within.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadTimeout))
		}
		next.ServeHTTP(w, r)
	})
}

func setupRouter(
	logger *slog.Logger,
	publicHandler *public.Handler,
	playerHandler *players.PlayerHandler,
	adminHandler *admin.Handler,
	agentAPI *AgentAPI,
) *chi.Mux {
	// Get CSRF key from environment
	csrfKey := os.Getenv("CSRF_KEY")
	if csrfKey == "" {
		logger.Warn("CSRF_KEY not set, using default key - CHANGE IN PRODUCTION")
		csrfKey = "temp-32-byte-long-auth-key-here"
	}
	if len(csrfKey) != csrfKeyLength {
		logger.Warn("CSRF_KEY should be exactly 32 bytes", "length", len(csrfKey))
	}

	// CSRF protection middleware
	// gorilla/csrf v1.7.3 defaults to HTTPS. In production behind a reverse
	// proxy the Host header may differ from the browser's Origin, so we add
	// the public domain from SITE_URL as a trusted origin.
	csrfOpts := []csrf.Option{
		csrf.Secure(os.Getenv("IS_PROD") == "1"),
		csrf.CookieName("csrf"),
		csrf.FieldName("csrf"),
		csrf.Path("/"),
	}
	if siteURL := os.Getenv("SITE_URL"); siteURL != "" {
		if u, err := url.Parse(siteURL); err == nil && u.Host != "" {
			csrfOpts = append(csrfOpts, csrf.TrustedOrigins([]string{u.Host}))
		}
	}
	CSRF := csrf.Protect([]byte(csrfKey), csrfOpts...) //nolint:gocritic // CSRF

	router := chi.NewRouter()

	// Before compression, whose writer hides the connection's deadline.
	router.Use(allowSlowDownloads)
	router.Use(middleware.Compress(compressLevel))
	router.Use(middleware.CleanPath)
	router.Use(middleware.StripSlashes)
	router.Use(middleware.RedirectSlashes)

	// gorilla/csrf v1.7.3 assumes HTTPS by default. Mark requests as
	// plaintext HTTP in dev so the origin/referer check is skipped.
	if os.Getenv("IS_PROD") != "1" {
		router.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r = csrf.PlaintextHTTPRequest(r)
				next.ServeHTTP(w, r)
			})
		})
	}

	// Routes that bypass CSRF protection
	setupWebhookRoutes(router, adminHandler)
	setupAPIRoutes(router, publicHandler, agentAPI)

	// All other routes with CSRF protection
	router.Group(func(r chi.Router) {
		r.Use(CSRF)
		setupPublicRoutes(r, logger, publicHandler, playerHandler.GetRunService())
		setupPlayerRoutes(r, logger, publicHandler, playerHandler, adminHandler)
		setupAdminRoutes(r, logger, adminHandler)
		setupFacilitatorRoutes(r, logger, adminHandler)
	})

	// Static files
	workDir, _ := os.Getwd()
	filesDir := filesystem.Myfs{Dir: http.Dir(filepath.Join(workDir, "static"))}

	// Image resizing handler for uploads (must come before general static handler)
	router.Get("/static/uploads/*", static.ServeResizedImage(workDir))

	filesystem.FileServer(router, "/static", filesDir)

	return router
}

const (
	// maxCodeGuesses is how many run-code lookups a client gets per window
	// before further ones are refused.
	maxCodeGuesses  = 10
	codeGuessWindow = time.Minute
	// maxScans is higher than maxCodeGuesses: a team scans constantly, and a
	// scan is limited to codes in a quest it has already joined.
	maxScans = 30
)

// tooManyCodeGuesses answers /play/check in the JSON its caller expects and
// everything else in plain text.
func tooManyCodeGuesses(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", strconv.Itoa(int(codeGuessWindow.Seconds())))
	if strings.HasSuffix(r.URL.Path, "/check") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"found":false,"limited":true}`))
		return
	}
	http.Error(w, "Too many attempts. Please wait a minute and try again.", http.StatusTooManyRequests)
}

// Setup the player routes.
func setupPlayerRoutes(
	router chi.Router,
	logger *slog.Logger,
	publicHandler *public.Handler,
	playerHandler *players.PlayerHandler,
	adminHandler *admin.Handler,
) {
	// Home route
	// Takes a GET request to show the home page
	// Takes a POST request to submit the home page form
	// Joining and checking both reveal whether a run code exists, so they draw
	// on one budget per client.
	codeGuesses := middlewares.RateLimitByClient(maxCodeGuesses, codeGuessWindow, tooManyCodeGuesses)

	router.Route("/play", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.RunMiddleware(logger, playerHandler.GetRunService(), next)
		})

		r.Get("/", playerHandler.Play)
		r.With(codeGuesses).Post("/", playerHandler.PlayPost)
		r.With(codeGuesses).Post("/check", playerHandler.PlayCheck)
		r.Get("/{code}", playerHandler.PlayWithCode)
	})

	// End a section the player has done enough of.
	router.Route("/objective/{slug}/finish", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.RunMiddleware(
				logger,
				playerHandler.GetRunService(),
				middlewares.StartMiddleware(playerHandler.GetRunService(), next),
			)
		})
		r.Post("/", playerHandler.FinishSection)
	})

	router.Route("/blocks", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Post("/validate", playerHandler.ValidateBlock)
		r.Get("/{id}/team-name-block", playerHandler.GetTeamNameBlock)
		r.Get("/{id}/game-status-alert", playerHandler.GetGameStatusAlertBlock)
		r.Get("/{id}/start-game-button", playerHandler.GetStartGameButtonBlock)
	})

	// Upload route for player media
	router.Route("/upload", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
				middlewares.StartMiddleware(playerHandler.GetRunService(), next))
		})
		r.Post("/image", playerHandler.UploadImage)
	})

	// Show the start page
	router.Route("/start", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Get("/", playerHandler.Start)
		r.Post("/", playerHandler.StartGame)
		r.Get("/team-name-value", playerHandler.GetTeamNameValue)
		r.Get("/team-name-form", playerHandler.GetTeamNameForm)
		r.Post("/team-name", playerHandler.SetTeamName)
	})

	// Ending the game
	router.Route("/complete", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(), next),
			)
		})
		r.Get("/", playerHandler.Complete)
	})

	router.Route("/objective", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Get("/{slug:[a-z0-9-]+}", playerHandler.ObjectiveView)
		// Sub-routers get their own default NotFoundHandler unless set explicitly
		// (chi does not fall back to the parent router's), which otherwise
		// surfaces chi's bare, unstyled 404 instead of the site's own.
		r.NotFound(publicHandler.NotFound)
	})

	// Scanning from anywhere: the only way to find a secret, and the address v7
	// printed on its posters.
	scans := middlewares.RateLimitByClient(maxScans, codeGuessWindow, tooManyCodeGuesses)
	router.Route("/s", func(r chi.Router) {
		// First, so a refused request costs no run lookup.
		r.Use(scans)
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Post("/", playerHandler.ScanPost)
		r.Get("/{code}", playerHandler.ScanLink)
		r.NotFound(publicHandler.NotFound)
	})

	router.Route("/objectives", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Get("/", playerHandler.Objectives)
		r.Post("/", playerHandler.Objectives)
		// Sub-routers get their own default NotFoundHandler unless set explicitly
		// (chi does not fall back to the parent router's), which otherwise
		// surfaces chi's bare, unstyled 404 instead of the site's own.
		r.NotFound(publicHandler.NotFound)
	})

	router.Route("/journal", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Get("/", playerHandler.Journal)
		r.NotFound(publicHandler.NotFound)
	})

	// Runs that saved or have open the old /team address still land on the page.
	router.Get("/team", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/you", http.StatusFound)
	})
	// 307 keeps the method, so a rename posted from an old page still arrives as POST.
	renameMoved := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/you/name", http.StatusTemporaryRedirect)
	}
	router.Get("/team/name", renameMoved)
	router.Post("/team/name", renameMoved)

	router.Route("/you", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.PreviewMiddleware(
				logger,
				playerHandler.GetRunService(),
				playerHandler.GetQuestService(),
				adminHandler.GetIdentityService(),
				middlewares.RunMiddleware(logger, playerHandler.GetRunService(),
					middlewares.StartMiddleware(playerHandler.GetRunService(), next)),
			)
		})
		r.Get("/", playerHandler.You)
		r.Get("/name", playerHandler.TeamNameForm)
		r.Post("/name", playerHandler.TeamNamePost)
		r.NotFound(publicHandler.NotFound)
	})

	router.Post("/dismiss/{ID}", playerHandler.DismissNotificationPost)
}

func setupPublicRoutes(
	router chi.Router,
	logger *slog.Logger,
	publicHandler *public.Handler,
	runService players.RunService,
) {
	router.Use(func(next http.Handler) http.Handler {
		return middlewares.AuthStatusMiddleware(publicHandler.GetIdentityService(), next)
	})

	// CSRF token refresh endpoint
	router.Get("/csrf-token", func(w http.ResponseWriter, r *http.Request) {
		// Verify user has valid session
		status := contextkeys.GetUserStatus(r.Context())
		if !status.IsAdminLoggedIn {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		token := csrf.Token(r)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if err := json.NewEncoder(w).Encode(map[string]string{"token": token}); err != nil {
			http.Error(w, "Failed to encode token", http.StatusInternalServerError)
			return
		}
	})

	// Lets the homepage offer a returning player their game back.
	router.With(func(next http.Handler) http.Handler {
		return middlewares.RunMiddleware(logger, runService, next)
	}).Get("/", publicHandler.Index)
	router.Get("/pricing", publicHandler.Pricing)
	router.Get("/creators", publicHandler.Creators)
	router.Get("/about", publicHandler.About)
	router.Get("/contact", publicHandler.Contact)
	router.Post("/contact", publicHandler.ContactPost)
	router.Get("/privacy", publicHandler.Privacy)
	router.Get("/terms", publicHandler.Terms)

	router.Route("/login", func(r chi.Router) {
		r.Get("/", publicHandler.Login)
		r.Post("/", publicHandler.LoginPost)
	})
	router.Get("/logout", publicHandler.Logout)
	router.Route("/register", func(r chi.Router) {
		r.Get("/", publicHandler.Register)
		r.Post("/", publicHandler.RegisterPost)
	})
	router.Get("/forgot", publicHandler.ForgotPassword)
	router.Post("/forgot", publicHandler.ForgotPasswordPost)
	router.Get("/reset/success", publicHandler.ResetPasswordSuccess)
	router.Get("/reset/{token}", publicHandler.ResetPassword)
	router.Post("/reset/{token}", publicHandler.ResetPasswordPost)

	router.Route("/auth", func(r chi.Router) {
		r.Get("/{provider}", publicHandler.Auth)
		r.Get("/{provider}/callback", publicHandler.AuthCallback)
	})

	router.Route("/verify-email", func(r chi.Router) {
		r.Get("/", publicHandler.VerifyEmail)
		r.Get("/{token}", publicHandler.VerifyEmailWithToken)
		r.Get("/status", publicHandler.VerifyEmailStatus)
		r.Post("/resend", publicHandler.ResendEmailVerification)
	})

	// Magic login link (CLI-generated)
	router.Get("/login/magic/{token}", publicHandler.MagicLogin)

	router.Route("/docs", func(r chi.Router) {
		r.Get("/*", publicHandler.Docs)
	})

	router.Route("/templates", func(r chi.Router) {
		r.Get("/{id}", publicHandler.TemplatesPreview)
	})

	router.NotFound(publicHandler.NotFound)
}

// editRecording is a type, not a closure, so its wrap has one code pointer on
// every route and a test can find which routes record their edits.
type editRecording struct {
	logger  *slog.Logger
	history middlewares.QuestEditRecorder
	questOf middlewares.QuestOf
}

func (e editRecording) wrap(next http.Handler) http.Handler {
	return middlewares.RecordQuestEdits(e.logger, e.history, e.questOf, next)
}

func setupAdminRoutes(router chi.Router, logger *slog.Logger, adminHandler *admin.Handler) {
	recordOpenQuest := editRecording{logger, adminHandler.GetHistoryService(), middlewares.CurrentQuest}.wrap
	recordNamedQuest := editRecording{logger, adminHandler.GetHistoryService(), adminHandler.QuestInURL}.wrap

	router.Route("/admin", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return middlewares.AdminAuthMiddleware(
				logger,
				adminHandler.GetIdentityService(),
				adminHandler.GetQuestLoader(),
				next,
			)
		})
		r.Use(middlewares.AdminCheckInstanceMiddleware)

		r.Get("/", adminHandler.Activity)
		r.Get("/history", adminHandler.History)
		// Not wrapped in editRecording: undo records itself and takes the same lock.
		r.Group(func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return middlewares.QuestEditableMiddleware(logger, adminHandler.QuestRunningToast, next)
			})
			r.Post("/history/undo", adminHandler.HistoryUndo)
		})
		r.Route("/activity", func(r chi.Router) {
			r.Get("/", adminHandler.Activity)
			r.Get("/runs", adminHandler.ActivityRunsOverview)
			r.Get("/run/{runCode}", adminHandler.RunActivity)
			r.Get("/stats", adminHandler.ActivityStats)
			r.Get("/recent", adminHandler.ActivityRecent)
		})

		// Wildcard rather than {code}.{ext} so a code carrying a dot or a slash
		// still resolves; the extension is split off the end here.
		r.Get("/qr/*", adminHandler.CodeQRCode)

		r.Route("/quest", func(r chi.Router) {
			r.Get("/", adminHandler.Locations)

			r.Get("/start", adminHandler.StartPageEdit)
			r.Get("/complete", adminHandler.CompletePageEdit)

			r.Group(func(r chi.Router) {
				r.Use(func(next http.Handler) http.Handler {
					return middlewares.QuestEditableMiddleware(logger, adminHandler.QuestRunningToast, next)
				})
				r.Use(recordOpenQuest)
				r.Post("/settings", adminHandler.QuestSettingsPost)
			})
		})

		// Structure and content are what a running game is made of, so these
		// are the routes a stopped-game rule has to cover.
		r.Route("/objective", func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return middlewares.QuestEditableMiddleware(logger, adminHandler.QuestRunningToast, next)
			})
			r.Use(recordOpenQuest)
			r.Post("/new", adminHandler.ObjectiveNew)
			r.Post("/reposition", adminHandler.ObjectiveReposition)
			r.Get("/{slug:[a-z0-9-]+}", adminHandler.ObjectiveEdit)
			r.Post("/{slug:[a-z0-9-]+}", adminHandler.ObjectiveEditPost)
			r.Post("/{slug:[a-z0-9-]+}/settings", adminHandler.ObjectiveSettingsPost)
			r.Post("/{slug:[a-z0-9-]+}/draft", adminHandler.ObjectiveDraftTogglePost)
			r.Post("/{slug:[a-z0-9-]+}/pass-through", adminHandler.ObjectivePassThroughTogglePost)
			r.Post("/{slug:[a-z0-9-]+}/secret", adminHandler.ObjectiveSecretTogglePost)
			r.Get("/{slug:[a-z0-9-]+}/depends", adminHandler.ObjectiveDependsEdit)
			r.Post("/{slug:[a-z0-9-]+}/depends", adminHandler.ObjectiveDependsPost)
			r.Delete("/{slug:[a-z0-9-]+}", adminHandler.ObjectiveDelete)
		})

		// RESTful blocks API
		r.Route("/blocks", func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return middlewares.QuestEditableMiddleware(logger, adminHandler.QuestRunningToast, next)
			})
			r.Use(recordOpenQuest)
			// Primary RESTful endpoints
			r.Post("/", adminHandler.BlockCreate)             // POST /admin/blocks?owner=uuid&context=ctx&type=type
			r.Get("/", adminHandler.BlockList)                // GET /admin/blocks?owner=uuid&context=ctx
			r.Get("/{id}", adminHandler.BlockGet)             // GET /admin/blocks/{id}
			r.Put("/{id}", adminHandler.BlockUpdate)          // PUT /admin/blocks/{id}
			r.Delete("/{id}", adminHandler.BlockDelete)       // DELETE /admin/blocks/{id}
			r.Get("/{id}/vars", adminHandler.BlockVarsEdit)   // GET /admin/blocks/{id}/vars
			r.Put("/{id}/vars", adminHandler.BlockVarsUpdate) // PUT /admin/blocks/{id}/vars
			r.Post("/reorder", adminHandler.BlockReorder)     // POST /admin/blocks/reorder
			r.Post("/kit", adminHandler.BlockKit)             // POST /admin/blocks/kit
			r.Post("/{id}/move", adminHandler.BlockMove)      // POST /admin/blocks/{id}/move
		})
		r.Route("/runs", func(r chi.Router) {
			r.Get("/", adminHandler.Runs)
			r.Post("/add", adminHandler.RunsAdd)
			r.Get("/download", adminHandler.DataDownload)
			r.Get("/{runCode}", adminHandler.RunOverview)
			r.Delete("/{runCode}", adminHandler.RunDelete)
		})

		r.Route("/quests", func(r chi.Router) {
			r.Get("/", adminHandler.Quests)
			r.Post("/new", adminHandler.QuestsCreate)
			r.Post("/import", adminHandler.ImportInstanceCreate)
			r.Post("/import/check", adminHandler.ImportCheck)
			r.Get("/{id}", adminHandler.Quests)
			r.Post("/{id}", adminHandler.Quests)
			r.Get("/{id}/switch", adminHandler.QuestSwitch)
			r.Get("/{id}/name", adminHandler.QuestsName)
			r.Get("/{id}/edit/name", adminHandler.QuestsNameEdit)
			r.With(recordNamedQuest).Post("/{id}/edit/name", adminHandler.QuestsNameEditPost)
			r.Get("/{id}/export", adminHandler.ExportQuest)
			r.With(recordNamedQuest).Post("/{id}/import", adminHandler.ImportInstanceUpdate)
			r.Post("/delete", adminHandler.QuestDelete)
			r.Post("/duplicate", adminHandler.QuestDuplicate)
		})

		r.Route("/markdown", func(r chi.Router) {
			r.Post("/preview", adminHandler.PreviewMarkdown)
		})

		r.Route("/schedule", func(r chi.Router) {
			r.Get("/start", adminHandler.StartGame)
			r.Get("/stop", adminHandler.StopGame)
			r.Post("/", adminHandler.ScheduleGame)
		})

		r.Route("/notify", func(r chi.Router) {
			r.Post("/all", adminHandler.NotifyAllPost)
			r.Post("/team", adminHandler.NotifyTeamPost)
		})

		r.Route("/facilitator", func(r chi.Router) {
			r.Get("/create-link", adminHandler.FacilitatorShowModal)
			r.Post("/create-link", adminHandler.FacilitatorCreateTokenLink)
		})

		r.Route("/templates", func(r chi.Router) {
			r.Post("/create", adminHandler.TemplatesCreate)
			r.Delete("/", adminHandler.TemplatesDelete)
			// Launch
			r.Post("/launch", adminHandler.TemplatesLaunch)
			r.Post("/launch-from-link", adminHandler.TemplatesLaunchFromLink)
			// Edit
			r.Get("/{id}/name", adminHandler.TemplatesName)
			r.Get("/{id}/edit/name", adminHandler.TemplatesNameEdit)
			r.With(recordNamedQuest).Post("/{id}/edit/name", adminHandler.TemplatesNameEditPost)
			// Share
			r.Get("/{id}/share", adminHandler.TemplatesShare)
			r.Post("/{id}/share", adminHandler.TemplatesSharePost)
		})

		r.Route("/media", func(r chi.Router) {
			r.Post("/upload", adminHandler.UploadMedia)
		})

		r.Route("/settings", func(r chi.Router) {
			r.Get("/", adminHandler.Settings)
			r.Get("/profile", adminHandler.SettingsProfile)
			r.Post("/profile", adminHandler.SettingsProfilePost)
			r.Get("/appearance", adminHandler.SettingsAppearance)
			r.Route("/credits", func(r chi.Router) {
				r.Get("/chart", adminHandler.SettingsCreditUsageChart)
				r.Get("/", adminHandler.SettingsCreditUsage)
			})
			r.Get("/security", adminHandler.SettingsSecurity)
			r.Post("/security", adminHandler.SettingsSecurityPost)
			r.Get("/api", adminHandler.SettingsAPI)
			r.Get("/api/new", adminHandler.SettingsAPINew)
			r.Post("/api", adminHandler.SettingsAPICreate)
			r.Get("/api/{id}/revoke", adminHandler.SettingsAPIRevokeModal)
			r.Post("/api/{id}/revoke", adminHandler.SettingsAPIRevoke)
			r.Delete("/delete-account", adminHandler.DeleteAccount)
		})

		// Credit purchase endpoints
		r.Route("/credits", func(r chi.Router) {
			r.Post("/purchase/create-session", adminHandler.CreateCheckoutSession)
			r.Get("/success", adminHandler.CreditPurchaseSuccess)
			r.Get("/cancel", adminHandler.CreditPurchaseCancel)
		})

		r.NotFound(adminHandler.NotFound)
	})
}

func setupFacilitatorRoutes(router chi.Router, _ *slog.Logger, adminHandler *admin.Handler) {
	router.Route("/facilitator", func(r chi.Router) {
		r.Get("/login/{token}", adminHandler.FacilitatorLogin)
		r.Get("/dashboard", adminHandler.FacilitatorDashboard)
	})
}

// setupWebhookRoutes sets up webhook routes that bypass CSRF protection.
func setupWebhookRoutes(router chi.Router, adminHandler *admin.Handler) {
	// Webhook routes are registered before CSRF middleware, so they bypass it
	router.Post("/webhooks/stripe", adminHandler.StripeWebhook)
}

// AgentAPI is the token-authenticated half of /api/v8. Auth is
// middlewares.APITokenAuth, built in main where the token service is.
type AgentAPI struct {
	Handler *api.Handler
	// MCP serves the same operations as tools at /mcp.
	MCP  http.Handler
	Auth func(http.Handler) http.Handler
}

const (
	// apiRequestsPerToken is generous for an agent working through a game and
	// still stops a runaway loop within a minute.
	apiRequestsPerToken = 120
	apiRequestWindow    = time.Minute
)

// setupAPIRoutes sets up the API routes, which bypass CSRF protection. That is
// safe only because the authenticated ones accept a bearer token and never a
// session cookie.
func setupAPIRoutes(router chi.Router, publicHandler *public.Handler, agentAPI *AgentAPI) {
	// One limiter for both, or a token could double its allowance by using each.
	limit := middlewares.RateLimitByAPIToken(apiRequestsPerToken, apiRequestWindow)

	router.Route("/api/v8", func(r chi.Router) {
		r.Get("/spec", publicHandler.SpecJSON)
		r.Post("/lint", publicHandler.LintDoc)

		if agentAPI == nil {
			return
		}
		r.Group(func(r chi.Router) {
			r.Use(agentAPI.Auth)
			r.Use(limit)
			agentAPI.Handler.Register(r)
		})
	})
	if agentAPI != nil && agentAPI.MCP != nil {
		router.Group(func(r chi.Router) {
			r.Use(agentAPI.Auth)
			r.Use(limit)
			r.Handle("/mcp", agentAPI.MCP)
		})
	}
}
