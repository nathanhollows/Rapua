package services_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type historyHarness struct {
	t       *testing.T
	dbc     *bun.DB
	history *services.HistoryService
	export  *services.ExportService
	imports *services.ImportService
	edits   repositories.QuestEditRepository
	userID  string
	questID string
}

func newHistoryHarness(t *testing.T) (*historyHarness, func()) {
	t.Helper()
	dbc, cleanup := setupDB(t)

	blockStateRepo := repositories.NewBlockStateRepository(dbc)
	blockRepo := repositories.NewBlockRepository(dbc, blockStateRepo)
	instanceRepo := repositories.NewQuestRepository(dbc)
	settingsRepo := repositories.NewQuestSettingsRepository(dbc)
	objectiveRepo := repositories.NewObjectiveRepository(dbc)
	editRepo := repositories.NewQuestEditRepository(dbc)

	export := services.NewExportService(instanceRepo, settingsRepo, objectiveRepo, blockRepo)
	imports := services.NewImportService(
		slog.New(slog.DiscardHandler), db.NewTransactor(dbc), instanceRepo, settingsRepo, objectiveRepo, blockRepo,
	)

	userID := gofakeit.UUID()
	insertTestUser(t, dbc, userID)
	doc := docWithObjective("pick-a-bird", "Pick a bird")
	result, err := imports.ImportCreate(context.Background(), userID, doc)
	require.NoError(t, err)

	return &historyHarness{
		t:   t,
		dbc: dbc,
		history: services.NewHistoryService(
			editRepo, export, imports, db.NewTransactor(dbc), slog.New(slog.DiscardHandler),
		),
		export:  export,
		imports: imports,
		edits:   editRepo,
		userID:  userID,
		questID: result.QuestID,
	}, cleanup
}

func (h *historyHarness) edit(change func(doc *game.GameDoc)) {
	h.t.Helper()
	ctx := context.Background()
	doc, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(h.t, err)
	change(doc)
	_, err = h.imports.ImportUpdate(ctx, h.userID, h.questID, doc)
	require.NoError(h.t, err)
}

// request mirrors the middleware's sequence.
func (h *historyHarness) request(userID string, change func(doc *game.GameDoc)) bool {
	h.t.Helper()
	ctx := context.Background()
	unlock := h.history.Lock(h.questID)
	defer unlock()
	require.NoError(h.t, h.history.EnsureBaseline(ctx, h.questID, userID))
	h.edit(change)
	recorded, err := h.history.Record(ctx, h.questID, userID)
	require.NoError(h.t, err)
	return recorded
}

func (h *historyHarness) entries() int {
	h.t.Helper()
	list, err := h.edits.List(context.Background(), h.questID, 0)
	require.NoError(h.t, err)
	return len(list)
}

func renameBird() func(*game.GameDoc) {
	return func(doc *game.GameDoc) { doc.Structure.Children[0].Title = "Pick a parrot" }
}

// Change detection by hash needs a deterministic encoding.
func TestHistoryService_ACapturedQuestEncodesTheSameEveryTime(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	first, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	second, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	firstBytes, err := json.Marshal(first)
	require.NoError(t, err)
	secondBytes, err := json.Marshal(second)
	require.NoError(t, err)

	assert.Equal(t, string(firstBytes), string(secondBytes))
}

// Otherwise saving an unchanged form would look like an edit.
func TestHistoryService_ImportingAnExportChangesNothing(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	before, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	beforeBytes, err := json.Marshal(before)
	require.NoError(t, err)

	h.edit(func(*game.GameDoc) {})

	after, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	afterBytes, err := json.Marshal(after)
	require.NoError(t, err)
	assert.Equal(t, string(beforeBytes), string(afterBytes))
}

func TestHistoryService_TheFirstEditHasSomethingToBeComparedWith(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()

	recorded := h.request(h.userID, renameBird())

	assert.True(t, recorded)
	assert.Equal(t, 2, h.entries(), "where the history starts, and the edit")

	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "Pick a parrot", entries[0].Name)
	assert.Equal(t, "Renamed it to “Pick a parrot”", entries[0].Summary)
	assert.Equal(t, "The game", entries[1].Name)
	assert.Equal(t, services.NoteHistoryStarts, entries[1].Summary)
}

func TestHistoryService_AnEditThatChangedNothingRecordsNothing(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()

	h.request(h.userID, renameBird())
	recorded := h.request(h.userID, func(*game.GameDoc) {})

	assert.False(t, recorded)
	assert.Equal(t, 2, h.entries())
}

func TestHistoryService_ABaselineIsNotRepeated(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	for range 3 {
		require.NoError(t, h.history.EnsureBaseline(ctx, h.questID, h.userID))
	}

	assert.Equal(t, 1, h.entries())
}

func TestHistoryService_SettingsAndNameAreEdits(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()

	h.request(h.userID, func(doc *game.GameDoc) {
		doc.Name = "The aquarium trip"
		doc.Settings.EnablePoints = !doc.Settings.EnablePoints
	})

	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "The game", entries[0].Name)
	assert.Contains(t, entries[0].Summary, "Renamed the game to “The aquarium trip”")
}

func TestHistoryService_AnObjectivesHistoryIsOnlyItsOwn(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	h.request(h.userID, renameBird())
	h.request(h.userID, func(doc *game.GameDoc) { doc.Name = "Another name" })
	exported, _, err := h.export.ExportInstance(ctx, h.questID)
	require.NoError(t, err)
	birdID := exported.Structure.Children[0].ID

	entries, err := h.history.List(ctx, h.questID, birdID)

	require.NoError(t, err)
	require.Len(t, entries, 1, "the rename, and neither the game's rename nor where the history starts")
	assert.Equal(t, "Renamed it to “Pick a parrot”", entries[0].Summary)
}

func TestHistoryService_ACreatedQuestBeginsItsLogByNamingHow(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	require.NoError(t, h.history.RecordCreated(ctx, h.questID, h.userID, services.NoteImported))

	entries, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, services.NoteImported, entries[0].Summary)

	h.request(h.userID, renameBird())
	assert.Equal(t, 2, h.entries())
}

func TestHistoryService_ConcurrentEditsAreAttributedToTheirOwnAuthors(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	other := gofakeit.UUID()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		h.request(h.userID, renameBird())
	}()
	go func() {
		defer wg.Done()
		h.request(other, func(doc *game.GameDoc) { doc.Name = "The aquarium trip" })
	}()
	wg.Wait()

	list, err := h.edits.List(ctx, h.questID, 0)
	require.NoError(t, err)
	require.Len(t, list, 3, "the baseline and both edits")

	entries, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	byAuthor := map[string]string{}
	for _, entry := range entries[:2] {
		byAuthor[entry.UserID] = entry.Summary
	}
	assert.Equal(t, "Renamed it to “Pick a parrot”", byAuthor[h.userID])
	assert.Equal(t, "Renamed the game to “The aquarium trip”", byAuthor[other])
}

// store bypasses the service to control timestamps.
func (h *historyHarness) store(user string, at time.Time, changes ...game.Change) {
	h.t.Helper()
	encoded, err := json.Marshal(changes)
	require.NoError(h.t, err)
	require.NoError(h.t, h.edits.Create(context.Background(), &models.QuestEdit{
		QuestID: h.questID, UserID: user, CreatedAt: at, Hash: at.String(), Changes: encoded,
	}))
}

func typed(unit, field, value string) game.Change {
	return game.Change{Kind: game.ChangeField, Unit: unit, UnitTitle: "Pick a bird", Field: field, After: value}
}

func TestHistoryService_ABurstOfEditsIsOneRowWithItsEdits(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	base := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)

	h.store(h.userID, base.Add(-10*time.Minute), typed("bird", "routing", "ordered"))
	for i, text := range []string{"F", "Fi", "Fin"} {
		h.store(h.userID, base.Add(time.Duration(i*2)*time.Second), typed("bird", "description", text))
	}

	entries, err := h.history.List(ctx, h.questID, "")

	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, 3, entries[0].Count())
	assert.Equal(t, "Set the description", entries[0].Summary)
	require.Len(t, entries[0].Edits, 3)
	assert.Equal(t, "“Fin”", entries[0].Edits[0].Text, "newest first")
	assert.Equal(t, "“F”", entries[0].Edits[2].Text)
	assert.Equal(t, 1, entries[1].Count())
}

func TestHistoryService_AnotherAuthorsEditIsNotFoldedIn(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	base := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)

	h.store(h.userID, base, typed("bird", "description", "a"))
	h.store("someone-else", base.Add(2*time.Second), typed("bird", "description", "b"))

	entries, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	assert.Len(t, entries, 2)
}

// Rows must match in both lists so undo means the same from either.
func TestHistoryService_AnObjectivesRowsAreTheQuestsRows(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	base := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)

	h.store(h.userID, base, typed("bird", "description", "a"))
	h.store(h.userID, base.Add(1*time.Second), typed("fish", "description", "x"))
	h.store(h.userID, base.Add(2*time.Second), typed("bird", "description", "b"))

	quest, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	require.Len(t, quest, 3)

	objective, err := h.history.List(context.Background(), h.questID, "bird")
	require.NoError(t, err)
	require.Len(t, objective, 2)
	assert.Equal(t, quest[0].ID, objective[0].ID)
	assert.Equal(t, quest[2].ID, objective[1].ID)
}

func TestHistoryService_WhereTheLogBeginsIsNeverStacked(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	require.NoError(t, h.history.RecordCreated(ctx, h.questID, h.userID, services.NoteCreated))
	require.NoError(t, h.history.RecordCreated(ctx, h.questID, h.userID, services.NoteImported))

	entries, err := h.history.List(ctx, h.questID, "")

	require.NoError(t, err)
	assert.Len(t, entries, 2)
}

func described(before, after string) game.Change {
	return game.Change{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a bird",
		Field: game.FieldDescription, Before: before, After: after,
	}
}

func TestHistoryService_ABurstIsWordedByWhatItDidAsAWhole(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	base := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)
	h.store(h.userID, base, described("", "F"))
	h.store(h.userID, base.Add(2*time.Second), described("F", "Fi"))
	h.store(h.userID, base.Add(4*time.Second), described("Fi", "Fin"))

	entries, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "Set the description", entries[0].Summary)
}

func TestHistoryService_ABurstOverAnExistingValueRewritesIt(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	base := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)
	h.store(h.userID, base, described("Old", "Ol"))
	h.store(h.userID, base.Add(2*time.Second), described("Ol", "New"))

	entries, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "Rewrote the description", entries[0].Summary)
}

func TestHistoryService_ABurstThatCameToNothingKeepsItsNewestWords(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	base := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)
	h.store(h.userID, base, described("", "F"))
	h.store(h.userID, base.Add(2*time.Second), described("F", ""))

	entries, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, 2, entries[0].Count())
	assert.Equal(t, "Cleared the description", entries[0].Summary)
}

func renameBirdTo(title string) func(*game.GameDoc) {
	return func(doc *game.GameDoc) { doc.Structure.Children[0].Title = title }
}

func TestHistoryService_AQuestKeepsOneRecordedDocumentAndItIsTheNewest(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()

	for _, title := range []string{"One", "Two", "Three"} {
		h.request(h.userID, renameBirdTo(title))
	}

	state, err := h.edits.State(ctx, h.questID)
	require.NoError(t, err)
	require.NotNil(t, state)
	logged, err := h.edits.List(ctx, h.questID, 0)
	require.NoError(t, err)
	assert.Equal(t, logged[0].ID, state.EditID, "it is the result of the newest entry")
	assert.Equal(t, logged[0].Hash, state.Hash)
	var documents int
	require.NoError(t, h.dbc.NewRaw(`SELECT count(*) FROM quest_edit_state`).Scan(ctx, &documents))
	assert.Equal(t, 1, documents)
}

func TestHistoryService_TheNextEditIsComparedWithWhatTheLastLeft(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()

	h.request(h.userID, renameBirdTo("One"))
	h.request("another", func(doc *game.GameDoc) { doc.Name = "A new name" })

	row := newestRow(t, h)
	assert.Equal(t, "Renamed the game to “A new name”", row.Summary, "not the rename before it as well")
}

func TestHistoryService_AChangeMadeOutsideTheLogIsReportedWithTheNextEdit(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	h.request(h.userID, renameBirdTo("One"))
	h.edit(func(doc *game.GameDoc) { doc.Name = "Changed outside the log" })

	h.request(h.userID, renameBirdTo("Two"))

	entries, err := h.history.List(context.Background(), h.questID, "")
	require.NoError(t, err)
	assert.Contains(t, entries[0].Summary, "Renamed the game to “Changed outside the log”")
}

func TestHistoryService_ALostRecordedDocumentRestartsTheLog(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, renameBirdTo("One"))
	_, err := h.dbc.ExecContext(ctx, `DELETE FROM quest_edit_state`)
	require.NoError(t, err)

	recorded := h.request(h.userID, renameBirdTo("Two"))

	assert.True(t, recorded)
	entries, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)
	assert.Equal(t, "Renamed it to “Two”", entries[0].Summary)
	assert.Equal(t, services.NoteHistoryStarts, entries[1].Summary)
}
