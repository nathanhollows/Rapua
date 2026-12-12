package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

type HistoryService interface {
	middlewares.QuestEditRecorder

	List(ctx context.Context, questID, objectiveID string) ([]services.HistoryEntry, error)
	RecordCreated(ctx context.Context, questID, userID, note string) error
	Undo(ctx context.Context, questID, userID string, rowID int64) (*services.UndoResult, error)
	OfferUndo(ctx context.Context, questID, userID string) (int64, bool)
}

func (h *Handler) GetHistoryService() middlewares.QuestEditRecorder {
	return h.historyService
}

// QuestInURL returns nothing for a quest the user cannot edit, so nothing is
// recorded against somebody else's.
func (h *Handler) QuestInURL(r *http.Request, user *models.User) string {
	questID := chi.URLParam(r, "id")
	if questID == "" {
		return ""
	}
	ok, err := h.accessService.CanAdminAccessQuest(r.Context(), user.ID, questID)
	if err != nil || !ok {
		return ""
	}
	return questID
}

func (h *Handler) History(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	objectiveID := r.URL.Query().Get("objective")

	entries, err := h.historyService.List(r.Context(), user.CurrentQuestID, objectiveID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "History: listing", "quest_id", user.CurrentQuestID, "error", err)
		http.Error(w, "The history could not be loaded.", http.StatusInternalServerError)
		return
	}

	rows := make([]templates.HistoryRow, 0, len(entries))
	for i := range entries {
		rows = append(rows, historyRow(&entries[i], objectiveID != ""))
	}
	if err := templates.HistoryList(rows, objectiveID != "").Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "History: rendering", "error", err)
	}
}

// maxListedEdits stops a long burst becoming hundreds of lines.
const maxListedEdits = 5

func historyRow(entry *services.HistoryEntry, objective bool) templates.HistoryRow {
	row := templates.HistoryRow{
		Name:      entry.Name,
		Summary:   entry.Summary,
		At:        entry.At,
		Label:     entry.Summary,
		Entry:     entry.ActID,
		Verb:      "Undo",
		BlockedAt: entry.BlockedAt,
	}
	if row.Entry == 0 {
		row.Entry = entry.ID
	}
	switch entry.State {
	case "undone":
		row.Status, row.StatusAt, row.Verb = "Undone", entry.StateAt, "Redo"
	case "redone":
		row.Status, row.StatusAt = "Redone", entry.StateAt
	}
	if count := entry.Count(); count > 1 {
		row.EditCount = count
		row.Label = fmt.Sprintf("%s (%d edits)", entry.Summary, count)
		// Consolidated bursts keep a count but not their edits.
		for i := 0; i < len(entry.Edits) && i < maxListedEdits && entry.Listable(); i++ {
			row.Edits = append(row.Edits, templates.HistoryEdit{At: entry.Edits[i].At, Text: entry.Edits[i].Text})
		}
	}
	if !objective {
		row.Label = fmt.Sprintf("%s: %s", entry.Name, row.Label)
	}
	row.Blocked = entry.Blocked
	if entry.Undone {
		row.Undone = true
	}
	// An orphaned undo is labelled by its original, and undoing it is a redo.
	if entry.IsUndo() {
		verb, original, _ := strings.Cut(entry.Summary, ": ")
		row.Label = original
		if verb == "Undid" {
			row.Verb = "Redo"
		}
	}
	if !entry.Preview.IsEmpty() {
		if encoded, err := json.Marshal(entry.Preview); err == nil {
			row.Preview = string(encoded)
		}
	}
	return row
}

// recordCreated only logs failure because the quest already exists.
func (h *Handler) recordCreated(ctx context.Context, questID, userID, note string) {
	if err := h.historyService.RecordCreated(ctx, questID, userID, note); err != nil {
		h.logger.ErrorContext(ctx, "history: recording creation", "quest_id", questID, "error", err)
	}
}

func (h *Handler) copiedFrom(ctx context.Context, verb, sourceID, fallback string) string {
	source, err := h.questService.GetByID(ctx, sourceID)
	if err != nil || strings.TrimSpace(source.Name) == "" {
		return fallback
	}
	return fmt.Sprintf("%s “%s”", verb, source.Name)
}

func (h *Handler) HistoryUndo(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "HistoryUndo: parsing form", "Could not undo that change", "error", err)
		return
	}
	rowID, err := strconv.ParseInt(r.FormValue("entry"), 10, 64)
	if err != nil {
		h.handleError(w, r, "HistoryUndo: reading the entry", "Could not undo that change", "error", err)
		return
	}

	result, err := h.historyService.Undo(r.Context(), user.CurrentQuestID, user.ID, rowID)
	var refused *services.UndoRefusedError
	if errors.As(err, &refused) {
		h.logger.WarnContext(r.Context(), "HistoryUndo: refused",
			"quest_id", user.CurrentQuestID, "entry_id", rowID, "reason", refused.Reason)
		if renderErr := templates.Toast(*flash.NewError(refused.Reason)).Render(r.Context(), w); renderErr != nil {
			h.logger.ErrorContext(r.Context(), "HistoryUndo: rendering the refusal", "error", renderErr)
		}
		return
	}
	if err != nil {
		h.handleError(w, r, "HistoryUndo: undoing", "Could not undo that change", "error", err,
			"quest_id", user.CurrentQuestID, "entry_id", rowID)
		return
	}

	// The drawer must reopen after the reload; a toast's undo must not open it.
	fromDrawer := r.Header.Get("Hx-Trigger") == "history-undo"
	event, err := json.Marshal(map[string]any{
		"history-undone": map[string]any{
			"entry": result.EntryID, "redo": result.Redo, "summary": result.Summary, "drawer": fromDrawer,
		},
	})
	if err != nil {
		h.handleError(w, r, "HistoryUndo: encoding the result", "Could not undo that change", "error", err)
		return
	}
	w.Header().Set("Hx-Trigger", string(event))
	w.WriteHeader(http.StatusNoContent)
}

// handleUndoable is not for autosaves, where an undo button per toast is noise.
// The route must hold the quest's lock.
func (h *Handler) handleUndoable(w http.ResponseWriter, r *http.Request, flashMsg string) {
	user := h.UserFromContext(r.Context())
	message := flash.NewSuccess(flashMsg)
	if entry, ok := h.historyService.OfferUndo(r.Context(), user.CurrentQuestID, user.ID); ok {
		message.UndoEntry = entry
	}
	if err := templates.Toast(*message).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "rendering success template", "error", err)
	}
}

// redirectUndoable sends the offer as an event because a toast would not
// survive the redirect.
func (h *Handler) redirectUndoable(w http.ResponseWriter, r *http.Request, path, message string) {
	user := h.UserFromContext(r.Context())
	if entry, ok := h.historyService.OfferUndo(r.Context(), user.CurrentQuestID, user.ID); ok {
		event, err := json.Marshal(map[string]any{
			"history-deleted": map[string]any{"entry": entry, "message": message},
		})
		if err != nil {
			h.logger.ErrorContext(r.Context(), "redirectUndoable: encoding the offer", "error", err)
		} else {
			w.Header().Set("Hx-Trigger", string(event))
		}
	}
	h.redirect(w, r, path)
}
