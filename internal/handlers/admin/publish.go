package admin

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
)

// PublishService holds back a quest's edits until the owner releases them.
type PublishService interface {
	Waiting(ctx context.Context, questID string) (services.Waiting, error)
	PublishSeen(ctx context.Context, questID, userID, reason, seen string) error
}

// maxReason keeps a note a note.
const maxReason = 300

// PublishButton renders the nav's button, or nothing if players are up to date.
func (h *Handler) PublishButton(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	if user.CurrentQuestID == "" {
		return
	}
	waiting, err := h.publishService.Waiting(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "PublishButton: finding what is waiting",
			"quest_id", user.CurrentQuestID, "error", err)
		return
	}
	if err := templates.PublishButton(waiting.Count).Render(r.Context(), w); err != nil {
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
		h.handleError(w, r, "PublishReview: finding what is waiting", "Could not load your changes",
			"error", err, "quest_id", user.CurrentQuestID)
		return
	}
	playing, err := h.runService.PlayingNow(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.handleError(w, r, "PublishReview: counting teams", "Could not load your changes",
			"error", err, "quest_id", user.CurrentQuestID)
		return
	}
	data := templates.PublishReviewData{Waiting: waiting, Playing: playing, Reason: reason, Notice: notice}
	if err := templates.PublishReview(data).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "PublishReview: rendering", "error", err)
	}
}

// Publish gives players what the owner has just read.
func (h *Handler) Publish(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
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
		h.handleError(w, r, "Publish: publishing", "Could not publish. Players still have the old version.",
			"error", err, "quest_id", user.CurrentQuestID)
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
