package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

type HistoryService interface {
	middlewares.QuestEditRecorder

	QuestPage(ctx context.Context, questID string) ([]history.Entry, error)
	ObjectivePage(ctx context.Context, questID, objectiveID string) ([]history.Entry, error)
	RecordCreated(ctx context.Context, questID, userID, note string) error
	Undo(ctx context.Context, questID, userID string, rowID int64) (*history.UndoResult, error)
	OfferUndo(ctx context.Context, questID, userID string) (int64, bool)
	Restore(
		ctx context.Context, questID, userID string, load func(context.Context) (*game.GameDoc, error),
	) (bool, error)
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

	var entries []history.Entry
	var err error
	if objectiveID == "" {
		entries, err = h.historyService.QuestPage(r.Context(), user.CurrentQuestID)
	} else {
		entries, err = h.historyService.ObjectivePage(r.Context(), user.CurrentQuestID, objectiveID)
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "History: listing", "quest_id", user.CurrentQuestID, "error", err)
		http.Error(w, "The history could not be loaded.", http.StatusInternalServerError)
		return
	}

	rows := make([]templates.HistoryRow, 0, len(entries))
	for i := range entries {
		rows = append(rows, historyRow(&entries[i], objectiveID != ""))
	}
	// The whole quest is what gets published, so an objective's page says nothing of it.
	if objectiveID == "" {
		rows = h.withReleases(r.Context(), user.CurrentQuestID, rows)
		waiting, waitErr := h.publishService.Waiting(r.Context(), user.CurrentQuestID)
		if waitErr != nil {
			h.logger.ErrorContext(r.Context(), "History: finding what is waiting", "error", waitErr)
		} else if err := templates.HistoryWaiting(waiting.Count).Render(r.Context(), w); err != nil {
			h.logger.ErrorContext(r.Context(), "History: rendering", "error", err)
		}
	}
	if err := templates.HistoryList(rows, objectiveID != "").Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "History: rendering", "error", err)
	}
}

// maxListedEdits stops a long burst becoming hundreds of lines.
const maxListedEdits = 5

func historyRow(entry *history.Entry, objective bool) templates.HistoryRow {
	row := templates.HistoryRow{
		Name:      entry.Name,
		Summary:   entry.Summary,
		Text:      entry.Sentence,
		Origin:    entry.Origin,
		At:        entry.At,
		Label:     entry.Summary,
		Entry:     entry.ActID,
		Verb:      "Undo",
		BlockedAt: entry.BlockedAt,
	}
	if row.Entry == 0 {
		row.Entry = entry.ID
	}
	// An objective's own page knows which objective, so it can say "it".
	if objective || row.Text == "" {
		row.Text = entry.Summary
	}
	row.Tone, row.Icon = historyMark(entry.Lead())
	if entry.Via == history.ViaPublished {
		row.Tone, row.Icon = toneEdit, "undo-2"
	} else if entry.Via != "" {
		row.Tone, row.Icon = toneEdit, "layers"
		row.Via, row.Note = entry.Via, entry.Note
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
	row.BlockedNote = blockedNote(entry.Blocked)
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

// toneEdit is the colour of a change made in place.
const toneEdit = "edit"

// historyMark picks a row's colour and icon. The colours are the page's
// preview marks: amber changes in place, blue moves, red removes, green adds.
func historyMark(kind game.ChangeKind, field string) (string, string) {
	switch kind {
	case game.ChangeObjectiveMoved:
		return "move", "corner-down-right"
	case game.ChangeSiblingsReordered, game.ChangeBlocksReordered:
		return "move", "arrow-down-up"
	case game.ChangeObjectiveRemoved:
		return "remove", "trash-2"
	case game.ChangeBlockRemoved:
		return "remove", "minus"
	case game.ChangeObjectiveAdded, game.ChangeBlockAdded:
		return "add", "plus"
	case game.ChangeSetting:
		return toneEdit, "settings-2"
	case game.ChangeField:
		switch field {
		case game.FieldTitle:
			return toneEdit, "type"
		case game.FieldDescription:
			return toneEdit, "text"
		}
		return toneEdit, "pencil"
	case game.ChangeBlockField:
		return toneEdit, "pencil"
	}
	return toneEdit, "circle-help"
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
	var refused *history.UndoRefusedError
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
	w.Header().Set("Hx-Trigger", asciiJSON(event))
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
			w.Header().Set("Hx-Trigger", asciiJSON(event))
		}
	}
	h.redirect(w, r, path)
}

// maxBMP is the last rune JSON can write as a single \u escape.
const maxBMP = 0xFFFF

// asciiJSON escapes everything past ASCII, because browsers read header bytes
// as Latin-1 and would garble the curly quotes around names.
func asciiJSON(encoded []byte) string {
	var out strings.Builder
	for _, r := range string(encoded) {
		switch {
		case r < utf8.RuneSelf:
			out.WriteRune(r)
		case r > maxBMP:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// blockedNote is the row's one line. The full reason, with what to do about it,
// shows when the row is opened and in a refused undo.
func blockedNote(reason string) string {
	switch reason {
	case history.ReasonChangedAgain:
		return "Blocked by a later change ({time})."
	case history.ReasonChangedInside:
		return "Blocked by a change inside an objective ({time})."
	case history.ReasonChangedOnQuest:
		return "Blocked by a change on the quest page ({time})."
	default:
		return reason
	}
}
