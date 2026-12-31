package middlewares

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/models"
)

type QuestEditRecorder interface {
	Lock(questID string) func()
	EnsureBaseline(ctx context.Context, questID, userID string) error
	Record(ctx context.Context, questID, userID string) (bool, error)
}

// QuestOf returns the empty string when there is nothing to record against.
type QuestOf func(r *http.Request, user *models.User) string

func CurrentQuest(_ *http.Request, user *models.User) string {
	return user.CurrentQuestID
}

// RecordQuestEdits holds the quest's lock for the whole request, else
// concurrent requests could be credited with each other's edits.
//
// Recording failures never fail the request: the edit has already been made.
func RecordQuestEdits(
	logger *slog.Logger, recorder QuestEditRecorder, questOf QuestOf, next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isReadOnlyMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}

		user, ok := r.Context().Value(contextkeys.UserKey).(*models.User)
		if !ok || user == nil {
			next.ServeHTTP(w, r)
			return
		}
		questID := questOf(r, user)
		if questID == "" {
			next.ServeHTTP(w, r)
			return
		}

		unlock := recorder.Lock(questID)
		defer unlock()

		// A client that gives up must not leave its edit out of the log.
		ctx := context.WithoutCancel(r.Context())

		// Refusing the edit instead would lock the author out of any quest that
		// cannot be exported, so a failure only costs this edit its undo.
		if err := recorder.EnsureBaseline(ctx, questID, user.ID); err != nil {
			logger.ErrorContext(ctx, "history: beginning the log; this edit cannot be undone",
				"quest_id", questID, "error", err)
		}
		next.ServeHTTP(w, r)
		if _, err := recorder.Record(ctx, questID, user.ID); err != nil {
			logger.ErrorContext(ctx, "history: recording the edit", "quest_id", questID, "error", err)
		}
	})
}

func isReadOnlyMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}
