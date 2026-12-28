package admin

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/services"
)

// DataDownload sends the current quest's data as a zip.
//
//	GET /admin/runs/download?runs=on&events=on&quest=on&images=on
func (h *Handler) DataDownload(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	questID := user.CurrentQuestID

	ok, err := h.accessService.CanAdminAccessQuest(r.Context(), user.ID, questID)
	if err != nil || !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	query := r.URL.Query()
	export, err := h.dataExportService.Prepare(r.Context(), questID, services.DataExportParts{
		Runs:   query.Has("runs"),
		Events: query.Has("events"),
		Quest:  query.Has("quest"),
		Images: query.Has("images"),
	})
	if errors.Is(err, services.ErrNothingToExport) {
		http.Error(w, "Tick at least one thing to download.", http.StatusBadRequest)
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "DataDownload: preparing", "quest_id", questID, "error", err)
		http.Error(w, "Your data could not be put together. Please try again.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="rapua-data-%s.zip"`, time.Now().Format("2006-01-02")))
	if err := export.Write(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "DataDownload: writing", "quest_id", questID, "error", err)
		// Returning would end the response cleanly, and the browser would call a
		// zip that cannot open a finished download.
		panic(http.ErrAbortHandler)
	}
}
