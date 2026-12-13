package admin

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

// ExportQuest exports a quest as a v8 JSON document download.
//
//	GET /admin/quests/{id}/export
func (h *Handler) ExportQuest(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	questID := chi.URLParam(r, "id")

	ok, err := h.accessService.CanAdminAccessQuest(r.Context(), user.ID, questID)
	if err != nil || !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	doc, warnings, err := h.exportService.ExportInstance(r.Context(), questID)
	if err != nil {
		h.handleError(
			w,
			r,
			"ExportInstance: export",
			"Error exporting instance",
			"error",
			err,
			"quest_id",
			questID,
		)
		return
	}
	for _, warning := range warnings {
		h.logger.WarnContext(r.Context(), "ExportQuest: "+warning, "quest_id", questID)
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		h.handleError(
			w,
			r,
			"ExportInstance: marshal",
			"Error serialising document",
			"error",
			err,
			"quest_id",
			questID,
		)
		return
	}

	filename := fmt.Sprintf("rapua-instance-%s.json", questID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ImportCheck validates an uploaded JSON file and returns an HTML fragment.
// If the document ID matches an instance owned by the logged-in user, the
// fragment offers an "overwrite" button alongside "create new".
//
//	POST /admin/quests/import/check
func (h *Handler) ImportCheck(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	doc, err := parseUploadedDoc(w, r)
	if err != nil {
		_ = templates.ImportErrorResult(fmt.Sprintf("Could not read file: %v", err)).Render(r.Context(), w)
		return
	}

	lintResult := game.Lint(doc, blocks.Registry())

	// Only check ownership when the doc is otherwise valid.
	var matched *models.Quest
	if lintResult.IsValid() && doc.ID != "" {
		inst, err := h.questService.GetByID(r.Context(), doc.ID)
		if err == nil && inst.UserID == user.ID {
			matched = inst
		}
	}

	_ = templates.ImportCheckResult(lintResult, matched, doc.Name).Render(r.Context(), w)
}

// ImportInstanceCreate creates a new instance from an uploaded v8 JSON document.
//
//	POST /admin/quests/import
func (h *Handler) ImportInstanceCreate(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	doc, err := parseUploadedDoc(w, r)
	if err != nil {
		_ = templates.ImportErrorResult(fmt.Sprintf("Could not read file: %v", err)).Render(r.Context(), w)
		return
	}

	result, err := h.importService.ImportCreate(r.Context(), user.ID, doc)
	if err != nil {
		_ = templates.ImportErrorResult(fmt.Sprintf("Import failed: %v", err)).Render(r.Context(), w)
		return
	}
	h.recordCreated(r.Context(), result.QuestID, user.ID, services.NoteImported)

	h.redirect(w, r, "/admin/quests")
}

// ImportInstanceUpdate updates an existing instance from an uploaded v8 JSON document.
//
//	POST /admin/quests/{id}/import
func (h *Handler) ImportInstanceUpdate(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	questID := chi.URLParam(r, "id")

	ok, err := h.accessService.CanAdminAccessQuest(r.Context(), user.ID, questID)
	if err != nil || !ok {
		_ = templates.ImportErrorResult("You do not have permission to update this game.").Render(r.Context(), w)
		return
	}

	// An import rewrites the whole tree, which is the largest edit there is, so
	// it is refused while the game is running like every other one. The quest
	// comes from the URL rather than the session, so the route middleware
	// cannot make this check.
	quest, err := h.questService.GetByID(r.Context(), questID)
	if err != nil {
		_ = templates.ImportErrorResult("Could not load this game.").Render(r.Context(), w)
		return
	}
	if !middlewares.QuestEditable(quest, r) {
		_ = templates.ImportErrorResult(middlewares.QuestRunningMessage).Render(r.Context(), w)
		return
	}

	doc, err := parseUploadedDoc(w, r)
	if err != nil {
		_ = templates.ImportErrorResult(fmt.Sprintf("Could not read file: %v", err)).Render(r.Context(), w)
		return
	}

	_, err = h.importService.ImportUpdate(r.Context(), user.ID, questID, doc)
	if err != nil {
		_ = templates.ImportErrorResult(fmt.Sprintf("Import failed: %v", err)).Render(r.Context(), w)
		return
	}

	h.redirect(w, r, "/admin/quests")
}

// maxDocMB is the document limit in the units the error speaks: a reader
// told "over 4 MB" should be able to match that to the cap.
const maxDocMB = 4

const maxDocBytes = maxDocMB << 20 // 4 MB

// maxFramingMB is the MIME framing and any other fields a request carries
// around the document, so the ceiling sits above the limit rather than on it.
const maxFramingMB = 1

//nolint:mnd // Bytes are the cap; megabytes are how it is said.
const maxRequestBytes = maxDocBytes + (maxFramingMB << 20)

// parseUploadedDoc reads a GameDoc from a multipart file upload (field "file") or raw JSON body.
func parseUploadedDoc(w http.ResponseWriter, r *http.Request) (*game.GameDoc, error) {
	contentType := r.Header.Get("Content-Type")

	data, err := readUploadData(w, r, contentType)
	if err != nil {
		return nil, err
	}

	var doc game.GameDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return &doc, nil
}

// readUploadData reads the raw bytes from either a multipart upload or a raw JSON body. The body is
// capped before anything reads it, so an oversized import is refused rather than spooled to disk and
// then truncated into a parse error.
func readUploadData(w http.ResponseWriter, r *http.Request, contentType string) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)

	if !strings.HasPrefix(contentType, "multipart/form-data") {
		return readDocument(io.LimitReader(r.Body, maxDocBytes+1))
	}
	if err := r.ParseMultipartForm(maxDocBytes); err != nil {
		return nil, fmt.Errorf("parse form: %w", err)
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		return nil, fmt.Errorf("read file field: %w", err)
	}
	defer f.Close()
	return readDocument(io.LimitReader(f, maxDocBytes+1))
}

// readDocument reads a document and refuses one past the cap, which a limit reader alone would
// silently shorten.
func readDocument(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if len(data) > maxDocBytes {
		return nil, fmt.Errorf("document too large: over %d MB", maxDocMB)
	}
	return data, nil
}
