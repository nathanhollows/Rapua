package server //nolint:testpackage // The router is assembled by an unexported function.

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDataDownloadRoute(t *testing.T) {
	h := newHistoryRig(t)

	rec := h.request(http.MethodGet, "/admin/runs/download?runs=on&quest=on", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/zip", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
	archive, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	require.Len(t, archive.File, 2)

	rec = h.request(http.MethodGet, "/admin/runs/download", nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// The open quest comes from the session, which must not reach another's.
	h.questID = h.strangerQuestID
	rec = h.request(http.MethodGet, "/admin/runs/download?runs=on", nil)
	require.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/admin/quests", rec.Header().Get("Location"))
}

// A zip cut short must reach the browser as a failed download.
func TestDataDownloadRoute_AbortsWhenWritingFails(t *testing.T) {
	h := newHistoryRig(t)

	// A directory where a photo should be opens, and then cannot be read.
	require.NoError(t, os.MkdirAll(filepath.Join(h.uploadsDir, "2026", "a.jpg"), 0o750))
	run := &models.Run{ID: "r1", Code: "ABCD", QuestID: h.questID}
	_, err := h.dbc.NewInsert().Model(run).Exec(context.Background())
	require.NoError(t, err)
	_, err = h.dbc.NewInsert().Model(&models.Upload{
		ID: "u1", QuestID: h.questID, RunCode: "ABCD", Storage: "local",
		OriginalURL: "http://x.test/static/uploads/2026/a.jpg",
	}).Exec(context.Background())
	require.NoError(t, err)

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.request(http.MethodGet, "/admin/runs/download?images=on", nil)
	})
}
