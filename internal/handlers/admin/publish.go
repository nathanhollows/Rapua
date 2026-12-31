package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

// PublishService holds back a quest's edits until the owner releases them.
type PublishService interface {
	Waiting(ctx context.Context, questID string) (services.Waiting, error)
	PublishSeen(ctx context.Context, questID, userID, reason, seen string) error
	Releases(ctx context.Context, questID string) ([]models.QuestPublication, error)
	PublishedDocument(ctx context.Context, questID string) (*game.GameDoc, error)
}

// maxReason keeps a note a note.
const maxReason = 300

// OfferPublishing lets the nav draw the publish button with the page.
func (h *Handler) OfferPublishing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := templates.WithWaitingCount(r.Context(), h.waitingCount)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// waitingCount is zero when it cannot be worked out: the nav should still draw.
func (h *Handler) waitingCount(ctx context.Context) int {
	user := h.UserFromContext(ctx)
	if user == nil || user.CurrentQuestID == "" {
		return 0
	}
	waiting, err := h.publishService.Waiting(ctx, user.CurrentQuestID)
	if err != nil {
		h.logger.ErrorContext(ctx, "finding what is waiting", "quest_id", user.CurrentQuestID, "error", err)
		return 0
	}
	return waiting.Count
}

// PublishButton redraws the nav's button after an edit.
func (h *Handler) PublishButton(w http.ResponseWriter, r *http.Request) {
	if err := templates.PublishButton(h.waitingCount(r.Context())).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "PublishButton: rendering", "error", err)
	}
}

// PublishReview renders what the dialog asks the owner to confirm.
func (h *Handler) PublishReview(w http.ResponseWriter, r *http.Request) {
	h.renderReview(w, r, "", "")
}

func (h *Handler) renderReview(w http.ResponseWriter, r *http.Request, reason, notice string) {
	user := h.UserFromContext(r.Context())
	waiting, err := h.publishService.Waiting(r.Context(), user.CurrentQuestID)
	if err != nil {
		keepDialog(w, r)
		h.handleError(w, r, "PublishReview: finding what is waiting", "Could not load your changes",
			"error", err, "quest_id", user.CurrentQuestID)
		return
	}
	playing, err := h.runService.PlayingNow(r.Context(), user.CurrentQuestID)
	if err != nil {
		keepDialog(w, r)
		h.handleError(w, r, "PublishReview: counting teams", "Could not load your changes",
			"error", err, "quest_id", user.CurrentQuestID)
		return
	}
	data := templates.PublishReviewData{Waiting: waiting, Playing: playing, Reason: reason, Notice: notice}
	if err := templates.PublishReview(data).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "PublishReview: rendering", "error", err)
	}
}

// keepDialog stops a failed publish replacing the list and reason with an error.
func keepDialog(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		w.Header().Set("Hx-Reswap", "none")
	}
}

// Publish gives players what the owner has just read.
func (h *Handler) Publish(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		keepDialog(w, r)
		h.handleError(w, r, "Publish: parsing form", "Could not publish", "error", err)
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	if runes := []rune(reason); len(runes) > maxReason {
		reason = string(runes[:maxReason])
	}

	err := h.publishService.PublishSeen(r.Context(), user.CurrentQuestID, user.ID, reason, r.FormValue("seen"))
	if errors.Is(err, services.ErrChangedSince) {
		h.renderReview(w, r, reason, "Something changed while this was open. Check the list again.")
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Publish: publishing", "error", err, "quest_id", user.CurrentQuestID)
		// Said in the dialog, because a toast would sit behind it.
		h.renderReview(w, r, reason, "Could not publish. Players still have the old version.")
		return
	}
	// The dialog closes on this, and the button asks again.
	w.Header().Set("Hx-Trigger", "quest-published")
	w.Header().Set("Hx-Reswap", "none")
	if err := templates.Toast(*flash.NewSuccess("Published. Players have your changes.")).
		Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "Publish: rendering toast", "error", err)
	}
}

// withReleases marks where players were given a version.
func (h *Handler) withReleases(
	ctx context.Context, quest *models.Quest, rows []templates.HistoryRow,
) []templates.HistoryRow {
	releases, err := h.publishService.Releases(ctx, quest.ID)
	if err != nil {
		h.logger.ErrorContext(ctx, "History: listing releases", "quest_id", quest.ID, "error", err)
		return rows
	}
	markers := make([]templates.HistoryRow, 0, len(releases)+1)
	for _, release := range releases {
		markers = append(markers, templates.HistoryRow{Release: true, At: release.CreatedAt, Note: release.Reason})
	}
	if opened, ok := services.OpenedAt(quest); ok {
		markers = append(markers, templates.HistoryRow{Release: true, Opened: true, At: opened})
	}
	slices.SortStableFunc(markers, func(a, b templates.HistoryRow) int { return b.At.Compare(a.At) })

	for _, marker := range markers {
		at := slices.IndexFunc(rows, func(row templates.HistoryRow) bool {
			return !row.At.After(marker.At)
		})
		// Older than everything listed, as are the rest.
		if at < 0 {
			break
		}
		rows = slices.Insert(rows, at, marker)
	}
	return rows
}

// HistoryRestore takes the quest back to what players have.
func (h *Handler) HistoryRestore(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	questID := user.CurrentQuestID
	changed, err := h.historyService.Restore(r.Context(), questID, user.ID,
		func(ctx context.Context) (*game.GameDoc, error) {
			return h.publishService.PublishedDocument(ctx, questID)
		})
	var refused *history.UndoRefusedError
	if errors.As(err, &refused) {
		if renderErr := templates.Toast(*flash.NewError(refused.Reason)).Render(r.Context(), w); renderErr != nil {
			h.logger.ErrorContext(r.Context(), "HistoryRestore: rendering the refusal", "error", renderErr)
		}
		return
	}
	if err != nil {
		h.handleError(w, r, "HistoryRestore: restoring", "Could not go back. Nothing was changed.",
			"error", err, "quest_id", questID)
		return
	}
	if !changed {
		h.handleSuccess(w, r, "There are no unpublished changes")
		return
	}
	// The page shows the old content, so all of it is loaded again.
	w.Header().Set("Hx-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
}
