package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

// Activity displays the activity tracker page.
func (h *Handler) Activity(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	summaries, err := h.runService.GetQuestRunSummaries(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.handleError(
			w,
			r,
			"Activity: building run summaries",
			"Error loading team relations",
			"Could not load data",
			err,
		)
		return
	}

	quest := h.playedQuest(r.Context(), user.CurrentQuest)
	c := templates.ActivityTracker(quest, summaries, user.FreeCredits+user.PaidCredits)
	err = templates.Layout(c, *user, "Activity", "Activity").Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Activity: rendering template", "error", err)
	}
}

// playedQuest is the quest with the settings its teams have, for views that
// report on them. The settings are the editor's if the others cannot be read.
func (h *Handler) playedQuest(ctx context.Context, quest models.Quest) models.Quest {
	settings, err := h.runService.PlayedSettings(ctx, quest.ID)
	if err != nil {
		h.logger.ErrorContext(ctx, "loading published settings", "quest_id", quest.ID, "error", err)
		return quest
	}
	quest.Settings = settings
	return quest
}

// ActivityRunsOverview displays the activity tracker page.
func (h *Handler) ActivityRunsOverview(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	teams := filterTeamsStarted(user.CurrentQuest.Runs)

	// Get query parameters for sorting with defaults
	sortField := r.URL.Query().Get("sort")
	sortOrder := r.URL.Query().Get("order")
	rankingScheme := r.URL.Query().Get("ranking")

	// Set defaults if not provided
	if sortField == "" {
		sortField = "rank"
	}
	if sortOrder == "" {
		sortOrder = "asc"
	}

	summaries, err := h.runService.GetQuestRunSummaries(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.handleError(
			w,
			r,
			"ActivityRunsOverview: building run summaries",
			"Error getting leaderboard data",
			"Could not load data",
			err,
		)
		return
	}

	// The summaries carry when each run was last seen, so it is not asked for again.
	lastSeen := services.LastSeenFrom(summaries)

	// Get leaderboard data using the new service
	leaderboardData, err := h.leaderBoardService.GetLeaderBoardData(
		r.Context(),
		teams,
		lastSeen,
		summaries,
		rankingScheme,
		sortField,
		sortOrder,
	)
	if err != nil {
		h.handleError(
			w,
			r,
			"ActivityRunsOverview: getting leaderboard data",
			"Error getting leaderboard data",
			"Could not load data",
			err,
		)
		return
	}

	objectives, err := h.runService.PlayedObjectives(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.handleError(w, r, "ActivityRunsOverview: loading objectives",
			"Error getting leaderboard data", "Could not load data", err)
		return
	}

	unusedCodes := len(user.CurrentQuest.Runs) - len(teams)
	err = templates.ActivityTeamsTable(h.playedQuest(r.Context(), user.CurrentQuest).Settings, len(objectives), leaderboardData, unusedCodes, sortField, sortOrder).
		Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityRunsOverview: rendering template", "error", err)
	}
}

func filterTeamsStarted(teams []models.Run) []models.Run {
	var filtered []models.Run
	for _, team := range teams {
		if team.HasStarted {
			filtered = append(filtered, team)
		}
	}
	return filtered
}

func subtractObjectivesByID(all, exclude []models.Objective) []models.Objective {
	excludeIDs := make(map[string]bool, len(exclude))
	for _, o := range exclude {
		excludeIDs[o.ID] = true
	}
	remaining := make([]models.Objective, 0, len(all))
	for _, o := range all {
		if !excludeIDs[o.ID] {
			remaining = append(remaining, o)
		}
	}
	return remaining
}

// ActivityStats returns just the stats component for HTMX updates.
func (h *Handler) ActivityStats(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	summaries, err := h.runService.GetQuestRunSummaries(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityStats: building run summaries", "error", err)
		return
	}

	err = templates.ActivityStats(h.playedQuest(r.Context(), user.CurrentQuest), summaries).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityStats: rendering template", "error", err)
		return
	}

	// A closed quest's card has no line to replace.
	if user.CurrentQuest.GetStatus() == models.Closed {
		return
	}
	line := templates.GameLine(user.CurrentQuest, user.FreeCredits+user.PaidCredits, true)
	if err := line.Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityStats: rendering game line", "error", err)
	}
}

// A feed older than a session stops being news.
const (
	recentWindow = 3 * time.Hour
	recentLimit  = 8
)

func (h *Handler) ActivityRecent(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	if user.CurrentQuest.GetStatus() != models.Active {
		return
	}

	entries, err := h.runService.RecentActivity(r.Context(), &user.CurrentQuest, recentWindow, recentLimit)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityRecent: loading recent activity", "error", err)
		return
	}

	points := h.playedQuest(r.Context(), user.CurrentQuest).Settings.EnablePoints
	err = templates.RecentActivity(entries, points).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityRecent: rendering template", "error", err)
	}
}

func (h *Handler) ActivityFindings(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	open := user.CurrentQuest.GetStatus() == models.Active
	found, err := h.findingsService.For(r.Context(), user.CurrentQuestID, open)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityFindings: working out findings", "error", err)
		return
	}

	if err := templates.WorthALook(found).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "ActivityFindings: rendering template", "error", err)
	}
}

// RunActivity displays the activity tracker page.
// It accepts HTMX requests to update the team activity.
func (h *Handler) RunActivity(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	runCode := chi.URLParam(r, "runCode")

	team, err := h.runService.GetRunByCode(r.Context(), runCode)
	if err != nil || team.QuestID != user.CurrentQuestID {
		h.handleError(w, r, "RunActivity: getting team", "Error getting team", "Could not load data", err)
		return
	}

	err = h.runService.LoadRelations(r.Context(), team)
	if err != nil {
		h.handleError(w, r, "RunActivity: loading scans", "Error loading data", "Could not load data", err)
		return
	}

	incompleteObjectives, err := h.runService.GetIncompleteObjectives(r.Context(), user.CurrentQuestID, team.Code)
	if err != nil {
		h.handleError(
			w,
			r,
			"RunActivity: getting incomplete objectives",
			"Error getting incomplete objectives",
			"Could not load data",
			err,
		)
		return
	}

	notifications, err := h.notificationService.GetNotifications(r.Context(), team.Code)
	if err != nil {
		h.handleError(
			w,
			r,
			"RunActivity: getting notifications",
			"Error getting notifications",
			"Could not load data",
			err,
		)
		return
	}

	objectives, err := h.runService.PlayedObjectives(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.handleError(w, r, "RunActivity: loading objectives",
			"Error getting objectives", "Could not load data", err)
		return
	}

	completedObjectives := subtractObjectivesByID(objectives, incompleteObjectives)

	err = templates.RunActivity(
		team.Quest.Settings, *team, notifications, incompleteObjectives, completedObjectives,
	).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "RunActivity: rendering template", "error", err)
	}
}
