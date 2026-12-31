package services_test

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func setupDataExport(t *testing.T) (*services.DataExportService, *bun.DB, string, string) {
	t.Helper()
	dbc, cleanup := setupDB(t)
	t.Cleanup(cleanup)

	transactor := db.NewTransactor(dbc)
	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	runRepo := repositories.NewRunRepository(dbc, nil)
	eventRepo := repositories.NewRunEventRepository(dbc)
	uploadRepo := repositories.NewUploadRepository(dbc)
	exporter := services.NewExportService(
		repositories.NewQuestRepository(dbc), repositories.NewQuestSettingsRepository(dbc), objectiveRepo, blockRepo,
	)
	runService := services.NewRunService(
		transactor, runRepo,
		services.NewCreditService(transactor, repositories.NewCreditRepository(dbc),
			repositories.NewRunStartLogRepository(dbc), nil),
		blockStateRepo, objectiveRepo,
		repositories.NewObjectiveContextCompletionRepository(dbc),
		repositories.NewSectionFinishRepository(dbc), blockRepo,
		eventRepo, repositories.NewRunVariableRepository(dbc),
	)

	questID := newTestQuest(t, dbc)
	uploadsDir := t.TempDir()
	svc := services.NewDataExportService(
		newTLogger(t), runRepo, runService, eventRepo, objectiveRepo, &uploadRepo, exporter,
		repositories.NewQuestEditRepository(dbc),
		repositories.NewPublishedQuestRepository(dbc), repositories.NewCopyOriginRepository(dbc), uploadsDir,
	)
	return svc, dbc, questID, uploadsDir
}

func newTestQuest(t *testing.T, dbc *bun.DB) string {
	t.Helper()
	ctx := context.Background()
	user := &models.User{ID: "owner", Name: "Owner", Email: "owner@example.com"}
	_, err := dbc.NewInsert().Model(user).Exec(ctx)
	require.NoError(t, err)
	quest := &models.Quest{ID: "quest-1", Name: "Trail", UserID: user.ID}
	_, err = dbc.NewInsert().Model(quest).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.QuestSettings{QuestID: quest.ID}).Exec(ctx)
	require.NoError(t, err)
	insertObjective(t, dbc, &models.Objective{ID: "root", QuestID: quest.ID, Slug: "root", Title: "Trail"})
	insertObjective(t, dbc, &models.Objective{
		ID: "pier", QuestID: quest.ID, ParentID: "root", Slug: "pier", Title: "=The pier",
	})
	return quest.ID
}

func unzip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	files := map[string]string{}
	for _, file := range reader.File {
		open, err := file.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(open)
		require.NoError(t, err)
		require.NoError(t, open.Close())
		files[file.Name] = string(content)
	}
	return files
}

func TestDataExport_EverythingChosen(t *testing.T) {
	svc, dbc, questID, uploadsDir := setupDataExport(t)
	ctx := context.Background()

	_, err := dbc.NewInsert().Model(&models.Run{ID: "r1", Code: "ABCD", Name: "=SUM(A1)", QuestID: questID}).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.RunEvent{
		RunCode: "ABCD", QuestID: questID, Type: models.EventObjectiveViewed, ObjectiveID: "pier",
	}).Exec(ctx)
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(uploadsDir, "2026", "01", "02"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(uploadsDir, "2026", "01", "02", "a.jpg"), []byte("photo"), 0o600))
	uploads := []*models.Upload{
		{ID: "u1", QuestID: questID, RunCode: "ABCD", OriginalURL: "http://x.test/static/uploads/2026/01/02/a.jpg"},
		{ID: "u2", QuestID: questID, RunCode: "ABCD", OriginalURL: "http://x.test/static/uploads/2026/01/02/gone.jpg"},
		{ID: "u3", QuestID: questID, RunCode: "ABCD", OriginalURL: "http://x.test/static/uploads/../../secret"},
		// The quest's own picture, which is not a team's upload.
		{ID: "u4", QuestID: questID, OriginalURL: "http://x.test/static/uploads/2026/01/02/a.jpg"},
	}
	for _, upload := range uploads {
		upload.Storage = "local"
		upload.Timestamp = time.Now()
		_, err = dbc.NewInsert().Model(upload).Exec(ctx)
		require.NoError(t, err)
	}

	export, err := svc.Prepare(ctx, questID, services.DataExportParts{
		Runs: true, Events: true, Quest: true, Images: true,
	})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, export.Write(ctx, &out))
	files := unzip(t, out.Bytes())
	archive, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	require.NoError(t, err)
	for _, file := range archive.File {
		assert.WithinDuration(t, time.Now(), file.Modified, time.Minute, file.Name)
	}

	runs, err := csv.NewReader(bytes.NewBufferString(files["runs.csv"])).ReadAll()
	require.NoError(t, err)
	require.Len(t, runs, 2)
	assert.Equal(t, []string{"ABCD", "'=SUM(A1)"}, runs[1][:2])

	events, err := csv.NewReader(bytes.NewBufferString(files["events.csv"])).ReadAll()
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, []string{"pier", "pier", "'=The pier"}, events[1][3:6])

	assert.Contains(t, files["quest.json"], `"slug": "pier"`)
	assert.Equal(t, "photo", files["images/ABCD__u1.jpg"])
	assert.Contains(t, files["missing.txt"], "gone.jpg")
	assert.Contains(t, files["missing.txt"], "secret")
	assert.Len(t, files, 5)
}

func TestDataExport_OnlyWhatWasChosen(t *testing.T) {
	svc, _, questID, _ := setupDataExport(t)
	ctx := context.Background()

	_, err := svc.Prepare(ctx, questID, services.DataExportParts{})
	require.ErrorIs(t, err, services.ErrNothingToExport)

	export, err := svc.Prepare(ctx, questID, services.DataExportParts{Runs: true})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, export.Write(ctx, &out))
	files := unzip(t, out.Bytes())
	assert.Len(t, files, 1)
	assert.Contains(t, files, "runs.csv")
}

func TestDataExport_NamesObjectivesSinceRemoved(t *testing.T) {
	svc, dbc, questID, _ := setupDataExport(t)
	ctx := context.Background()

	_, err := dbc.NewInsert().Model(&models.Run{ID: "r1", Code: "ABCD", QuestID: questID}).Exec(ctx)
	require.NoError(t, err)
	for _, id := range []string{"cove", "cave"} {
		_, err = dbc.NewInsert().Model(&models.RunEvent{
			RunCode: "ABCD", QuestID: questID, Type: models.EventObjectiveViewed, ObjectiveID: id,
		}).Exec(ctx)
		require.NoError(t, err)
	}
	// A removed section carries what was inside it.
	_, err = dbc.NewInsert().Model(&models.QuestEdit{
		QuestID: questID, UserID: "owner", CreatedAt: time.Now(), Hash: "h",
		Changes: []byte(`[{"kind":"objective_removed","unit":"cove","snapshot":` +
			`{"id":"cove","slug":"cove","title":"The cove","children":[{"id":"cave","slug":"cave","title":"The cave"}]}}]`),
	}).Exec(ctx)
	require.NoError(t, err)

	export, err := svc.Prepare(ctx, questID, services.DataExportParts{Events: true})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, export.Write(ctx, &out))
	events, err := csv.NewReader(bytes.NewBufferString(unzip(t, out.Bytes())["events.csv"])).ReadAll()
	require.NoError(t, err)
	require.Len(t, events, 3)
	assert.Equal(t, []string{"cove", "cove", "The cove"}, events[1][3:6])
	assert.Equal(t, []string{"cave", "cave", "The cave"}, events[2][3:6])
}

func TestDataExport_VersionsRunsPlayed(t *testing.T) {
	svc, dbc, questID, _ := setupDataExport(t)
	ctx := context.Background()

	_, err := dbc.NewInsert().Model(&models.Run{ID: "r1", Code: "ABCD", QuestID: questID}).Exec(ctx)
	require.NoError(t, err)
	start := time.Now().UTC().Add(-time.Hour)
	for i, reason := range []string{"", "Typo", "Later"} {
		var doc bytes.Buffer
		writer := gzip.NewWriter(&doc)
		_, err = writer.Write([]byte(`{"name":"Trail"}`))
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		_, err = dbc.NewInsert().Model(&models.QuestPublication{
			QuestID: questID, UserID: "owner", CreatedAt: start.Add(time.Duration(i) * 10 * time.Minute),
			Reason: reason, Changed: []byte(`[]`), Doc: doc.Bytes(),
		}).Exec(ctx)
		require.NoError(t, err)
	}
	for _, minutes := range []int{-5, 5, 15} {
		_, err = dbc.NewInsert().Model(&models.RunEvent{
			RunCode: "ABCD", QuestID: questID, Type: models.EventObjectiveViewed, ObjectiveID: "pier",
			CreatedAt: start.Add(time.Duration(minutes) * time.Minute),
		}).Exec(ctx)
		require.NoError(t, err)
	}

	export, err := svc.Prepare(ctx, questID, services.DataExportParts{Runs: true, Quest: true})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, export.Write(ctx, &out))
	files := unzip(t, out.Bytes())

	runs, err := csv.NewReader(bytes.NewBufferString(files["runs.csv"])).ReadAll()
	require.NoError(t, err)
	assert.Equal(t, "1 2", runs[1][len(runs[1])-1])
	assert.Contains(t, files["versions/3.json"], `"name": "Trail"`)
	assert.Contains(t, files["versions.csv"], "Typo")
}

func TestDataExport_SaysWhereACopyCameFrom(t *testing.T) {
	svc, dbc, questID, _ := setupDataExport(t)
	ctx := context.Background()
	_, err := dbc.NewInsert().Model(&models.CopyOrigin{
		ID: questID, QuestID: questID, Kind: models.CopyOfQuest, OriginID: "source",
	}).Exec(ctx)
	require.NoError(t, err)

	export, err := svc.Prepare(ctx, questID, services.DataExportParts{Quest: true})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, export.Write(ctx, &out))

	assert.Contains(t, unzip(t, out.Bytes())["origins.csv"], "quest,"+questID+",source")
}
