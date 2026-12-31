package history_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type consolidationHarness struct {
	*historyHarness
	consolidation *history.ConsolidationService
	events        repositories.RunEventRepository
	runCode       string
}

func newConsolidationHarness(t *testing.T) (*consolidationHarness, func()) {
	t.Helper()
	h, cleanup := newHistoryHarness(t)
	ch := &consolidationHarness{historyHarness: h, events: repositories.NewRunEventRepository(h.dbc)}
	ch.consolidation = history.NewConsolidationService(
		h.edits, ch.events, db.NewTransactor(h.dbc), h.history, slog.New(slog.DiscardHandler),
	)
	return ch, cleanup
}

// played records a team doing something in the quest that long ago.
func (h *consolidationHarness) played(age time.Duration) {
	h.t.Helper()
	ctx := context.Background()
	if h.runCode == "" {
		h.runCode = "PLAYED"
		_, err := h.dbc.NewInsert().Model(&models.Run{
			ID: "run-played", Code: h.runCode, Name: "Team", QuestID: h.questID,
		}).Exec(ctx)
		require.NoError(h.t, err)
	}
	require.NoError(h.t, h.events.Record(ctx, &models.RunEvent{
		RunCode: h.runCode, QuestID: h.questID, Type: models.EventObjectiveViewed,
		CreatedAt: time.Now().UTC().Add(-age),
	}))
}

type entry struct {
	quest     string
	user      string
	age       time.Duration
	changes   []game.Change
	note      string
	undoes    *int64
	abandoned bool
	via       string
}

func (h *consolidationHarness) add(e entry) int64 {
	h.t.Helper()
	if e.quest == "" {
		e.quest = h.questID
	}
	if e.user == "" {
		e.user = h.userID
	}
	encoded, err := json.Marshal(append([]game.Change{}, e.changes...))
	require.NoError(h.t, err)
	edit := &models.QuestEdit{
		QuestID: e.quest, UserID: e.user, CreatedAt: time.Now().UTC().Add(-e.age),
		Hash: "h", Changes: encoded, Note: e.note, Undoes: e.undoes, Abandoned: e.abandoned, Via: e.via,
	}
	require.NoError(h.t, h.edits.Create(context.Background(), edit))
	return edit.ID
}

// newest occupies the protected newest slot so earlier entries can merge.
func (h *consolidationHarness) newest() {
	h.t.Helper()
	h.add(entry{age: time.Minute, changes: []game.Change{{
		Kind: game.ChangeSetting, Field: game.SettingName, Before: "a", After: "b",
	}}})
}

// burst returns ids oldest first.
func (h *consolidationHarness) burst(endingAge time.Duration, values ...string) []int64 {
	h.t.Helper()
	var ids []int64
	previous := ""
	for i, value := range values {
		age := endingAge + time.Duration(len(values)-1-i)*5*time.Second
		ids = append(ids, h.add(entry{age: age, changes: []game.Change{{
			Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a bird",
			Field: game.FieldDescription, Before: previous, After: value,
		}}}))
		previous = value
	}
	return ids
}

func (h *consolidationHarness) stored() map[int64]models.QuestEdit {
	h.t.Helper()
	edits, err := h.edits.List(context.Background(), h.questID, 0)
	require.NoError(h.t, err)
	byID := map[int64]models.QuestEdit{}
	for i := range edits {
		byID[edits[i].ID] = edits[i]
	}
	return byID
}

func (h *consolidationHarness) consolidate() history.ConsolidationStats {
	h.t.Helper()
	stats, err := h.consolidation.ConsolidateQuest(context.Background(), h.questID)
	require.NoError(h.t, err)
	return stats
}

const (
	settled = 72 * time.Hour
	recent  = time.Hour
)

func TestConsolidation_ABulkChangeIsNeverMerged(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	description := func(before, after string) []game.Change {
		return []game.Change{{
			Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a bird",
			Field: game.FieldDescription, Before: before, After: after,
		}}
	}
	first := h.add(entry{age: settled + 10*time.Second, changes: description("", "F")})
	bulk := h.add(entry{age: settled + 5*time.Second, changes: description("F", "Fi"), via: "Claude"})
	last := h.add(entry{age: settled, changes: description("Fi", "Fin")})
	h.newest()

	stats := h.consolidate()

	assert.Equal(t, history.ConsolidationStats{}, stats, "the bulk change splits the burst into lone edits")
	stored := h.stored()
	for _, id := range []int64{first, bulk, last} {
		assert.Contains(t, stored, id)
	}
	assert.Equal(t, "Claude", stored[bulk].Via)
}

func TestConsolidation_AnOldBurstBecomesOneEntryThatStillCountsItsEdits(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ids := h.burst(settled, "F", "Fi", "Fin")
	h.newest()

	stats := h.consolidate()

	assert.Equal(t, history.ConsolidationStats{Merged: 1, Deleted: 2}, stats)
	stored := h.stored()
	require.Contains(t, stored, ids[2], "the newest of the burst survives")
	assert.NotContains(t, stored, ids[0])
	assert.NotContains(t, stored, ids[1])
	assert.Equal(t, 3, stored[ids[2]].Merged)

	var changes []game.Change
	require.NoError(t, json.Unmarshal(stored[ids[2]].Changes, &changes))
	require.Len(t, changes, 1)
	assert.Empty(t, changes[0].Before, "before the first edit")
	assert.Equal(t, "Fin", changes[0].After, "after the last")
}

// A merge cannot be undone, so without the publish times none is made.
func TestConsolidation_MergesNothingWhenPublishTimesCannotBeRead(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ids := h.burst(settled, "F", "Fi", "Fin")
	h.newest()
	h.history.SplitAt(func(context.Context, string) ([]time.Time, error) {
		return nil, errors.New("disk full")
	})

	_, err := h.consolidation.ConsolidateQuest(context.Background(), h.questID)

	require.Error(t, err)
	stored := h.stored()
	for _, id := range ids {
		assert.Contains(t, stored, id)
	}
}

func TestConsolidation_TheListStillSaysHowManyButCannotListThem(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.burst(settled, "F", "Fi", "Fin")
	h.newest()
	h.consolidate()

	entries, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	require.Len(t, entries, 2)
	merged := entries[1]
	assert.Equal(t, 3, merged.Count(), "still three edits")
	assert.False(t, merged.Listable(), "but the edits themselves are gone")
}

func TestConsolidation_ARecentBurstIsLeftAlone(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.burst(recent, "F", "Fi", "Fin")
	h.newest()

	stats := h.consolidate()

	assert.Zero(t, stats)
	assert.Len(t, h.stored(), 4)
}

func TestConsolidation_ABurstThatReachesIntoTheRecentWindowIsNotSplit(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.add(entry{age: 48*time.Hour + 20*time.Second, changes: typedChange("a")})
	h.add(entry{age: 48*time.Hour + 10*time.Second, changes: typedChange("b")})
	h.add(entry{age: 48*time.Hour - 10*time.Second, changes: typedChange("c")})
	h.newest()

	assert.Zero(t, h.consolidate())
	assert.Len(t, h.stored(), 4)
}

func typedChange(value string) []game.Change {
	return []game.Change{{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a bird", Field: game.FieldDescription, After: value,
	}}
}

func TestConsolidation_APauseKeepsTwoBurstsApart(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	first := h.burst(settled+time.Hour, "a", "ab")
	second := h.burst(settled, "abc", "abcd")
	h.newest()

	stats := h.consolidate()

	assert.Equal(t, 2, stats.Merged)
	stored := h.stored()
	assert.Contains(t, stored, first[1])
	assert.Contains(t, stored, second[1])
	assert.Equal(t, 2, stored[first[1]].Merged)
	assert.Equal(t, 2, stored[second[1]].Merged)
}

func TestConsolidation_AnotherAuthorsEditIsNotMergedIn(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.add(entry{age: settled + 10*time.Second, changes: typedChange("a")})
	h.add(entry{age: settled, user: "someone-else", changes: typedChange("b")})
	h.newest()

	assert.Zero(t, h.consolidate())
}

func TestConsolidation_AMergedEntryRemembersWhenItsRunBegan(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ids := h.burst(settled, "F", "Fi", "Fin")
	h.newest()
	began := h.stored()[ids[0]].CreatedAt

	h.consolidate()

	kept := h.stored()[ids[2]]
	assert.True(t, began.Equal(kept.FirstAt), "first_at: want %v, got %v", began, kept.FirstAt)
	assert.True(t, kept.CreatedAt.After(kept.FirstAt), "created_at stays the run's end")
	assert.False(t, kept.Abandoned)
}

func TestConsolidation_AnEntryNeverMergedHasNoStart(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	lone := h.add(entry{age: settled, changes: typedChange("a")})
	h.newest()

	h.consolidate()

	assert.True(t, h.stored()[lone].FirstAt.IsZero())
}

func TestConsolidation_ABurstThatPutItselfBackIsKeptAsWhatWasTried(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ids := h.burst(settled, "F", "Fi", "")
	h.newest()
	began := h.stored()[ids[0]].CreatedAt

	stats := h.consolidate()

	assert.Equal(t, history.ConsolidationStats{Merged: 1, Deleted: 2}, stats)
	stored := h.stored()
	require.Contains(t, stored, ids[2])
	kept := stored[ids[2]]
	assert.True(t, kept.Abandoned)
	assert.Equal(t, 3, kept.Merged)
	assert.True(t, began.Equal(kept.FirstAt))

	var changes []game.Change
	require.NoError(t, json.Unmarshal(kept.Changes, &changes))
	require.Len(t, changes, 1)
	assert.Equal(t, "bird", changes[0].Unit, "what was tried")
	assert.Equal(t, "F", changes[0].After, "the first step")
}

func TestConsolidation_WhatWasTriedStaysOutOfTheHistory(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.burst(settled, "F", "")
	h.newest()
	h.consolidate()

	entries, err := h.history.List(context.Background(), h.questID, "")

	require.NoError(t, err)
	require.Len(t, entries, 1, "only the newest entry")
}

func TestConsolidation_WhatWasTriedIsNeverMergedAgain(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	tried := h.add(entry{age: settled + 10*time.Second, changes: typedChange("a"), abandoned: true})
	next := h.add(entry{age: settled, changes: typedChange("b")})
	h.newest()

	assert.Zero(t, h.consolidate())
	stored := h.stored()
	assert.Contains(t, stored, tried)
	assert.Contains(t, stored, next)
}

func TestConsolidation_TheNewestEntryIsNeverTouchedHoweverOld(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.add(entry{age: 200*24*time.Hour + 10*time.Second, changes: typedChange("a")})
	h.add(entry{age: 200*24*time.Hour + 5*time.Second, changes: typedChange("b")})
	newest := h.add(entry{age: 200 * 24 * time.Hour, changes: typedChange("c")})

	stats := h.consolidate()

	stored := h.stored()
	require.Contains(t, stored, newest)
	assert.Equal(t, 1, stored[newest].Merged)
	assert.Equal(t, 1, stats.Merged)
}

func TestConsolidation_WhereTheLogBeginsIsNeverMerged(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	first := h.add(entry{age: 200 * 24 * time.Hour, note: history.NoteStarts})
	second := h.add(entry{age: 200*24*time.Hour - time.Second, note: history.NoteCreated})
	h.newest()

	stats := h.consolidate()

	assert.Zero(t, stats)
	stored := h.stored()
	assert.Contains(t, stored, first)
	assert.Contains(t, stored, second)
}

func TestConsolidation_AnUndoAndWhatItReversedAreKeptWhole(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	original := h.add(entry{age: 200 * 24 * time.Hour, changes: typedChange("a")})
	h.add(entry{age: 200*24*time.Hour - 5*time.Second, changes: typedChange("b")})
	reversal := h.add(entry{age: 200*24*time.Hour - 10*time.Second, changes: typedChange("c"), undoes: &original})
	h.newest()

	assert.Zero(t, h.consolidate().Merged)

	stored := h.stored()
	for _, id := range []int64{original, reversal} {
		require.Contains(t, stored, id)
		assert.Equal(t, 1, stored[id].Merged, "the pair was not folded into anything")
	}
}

func TestConsolidation_RunningTwiceChangesNothingTheSecondTime(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.add(entry{age: 100 * 24 * time.Hour, changes: typedChange("old")})
	h.burst(settled+time.Hour, "a", "ab", "abc")
	h.burst(settled, "x", "xy")
	h.newest()
	first := h.consolidate()
	afterFirst := h.stored()

	second := h.consolidate()

	assert.NotZero(t, first)
	assert.Zero(t, second)
	assert.Equal(t, afterFirst, h.stored())
}

func TestConsolidation_ALogReadsTheSameAfterAsBefore(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.burst(settled+time.Hour, "a", "ab", "abc")
	h.add(entry{age: settled + 30*time.Minute, changes: []game.Change{{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a bird", Field: game.FieldRouting, After: "ordered",
	}}})
	h.burst(settled, "x", "xy")
	h.newest()
	before, err := h.history.List(ctx, h.questID, "")
	require.NoError(t, err)

	h.consolidate()
	after, err := h.history.List(ctx, h.questID, "")

	require.NoError(t, err)
	require.Len(t, after, len(before))
	for i := range before {
		assert.Equal(t, before[i].Name, after[i].Name, "row %d", i)
		assert.Equal(t, before[i].Summary, after[i].Summary, "row %d", i)
		assert.Equal(t, before[i].Count(), after[i].Count(), "row %d", i)
		assert.Equal(t, before[i].ID, after[i].ID, "row %d", i)
	}
}

func TestConsolidation_WaitsForTheQuestsLock(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.burst(settled, "a", "ab")
	h.newest()

	unlock := h.history.Lock(h.questID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = h.consolidation.ConsolidateQuest(context.Background(), h.questID)
	}()

	select {
	case <-done:
		t.Fatal("consolidated while an edit held the quest's lock")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not run once the lock was released")
	}
}

func TestConsolidation_RunWorksThroughEveryQuestWithSomethingOld(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ctx := context.Background()
	other, err := h.imports.ImportCreate(ctx, h.userID, routeFixtureDoc("The aquarium trip"))
	require.NoError(t, err)

	for _, quest := range []string{h.questID, other.QuestID} {
		for i, value := range []string{"a", "ab"} {
			h.add(entry{
				quest: quest, age: settled + time.Duration(1-i)*5*time.Second, changes: typedChange(value),
			})
		}
		h.add(entry{quest: quest, age: time.Minute})
	}

	require.NoError(t, h.consolidation.Run(ctx))

	for _, quest := range []string{h.questID, other.QuestID} {
		edits, err := h.edits.List(ctx, quest, 0)
		require.NoError(t, err)
		assert.Len(t, edits, 2, "the burst became one, beside the newest")
	}
}

func routeFixtureDoc(name string) *game.GameDoc {
	doc := docWithObjective("pick-a-bird", "Pick a bird")
	doc.Name = name
	return doc
}

func TestConsolidation_AQuestWithNothingOldIsLeftAlone(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.burst(recent, "a", "ab")

	require.NoError(t, h.consolidation.Run(context.Background()))

	assert.Len(t, h.stored(), 2)
}

func TestConsolidation_PlayBetweenTwoEditsSplitsTheBurst(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ids := h.burst(settled, "a", "ab", "abc")
	h.played(settled + 7*time.Second)
	h.newest()

	stats := h.consolidate()

	assert.Equal(t, history.ConsolidationStats{Merged: 1, Deleted: 1}, stats)
	stored := h.stored()
	require.Contains(t, stored, ids[0], "the edit the team played against stands alone")
	assert.Equal(t, 1, stored[ids[0]].Merged)
	assert.NotContains(t, stored, ids[1])
	require.Contains(t, stored, ids[2])
	assert.Equal(t, 2, stored[ids[2]].Merged)
}

func TestConsolidation_PlayOutsideABurstLeavesItWhole(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	ids := h.burst(settled, "a", "ab", "abc")
	h.played(settled + 30*time.Second)
	h.played(settled - 30*time.Second)
	h.newest()

	stats := h.consolidate()

	assert.Equal(t, history.ConsolidationStats{Merged: 1, Deleted: 2}, stats)
	assert.Equal(t, 3, h.stored()[ids[2]].Merged)
}

func TestConsolidation_PlayInEveryGapLeavesEveryEdit(t *testing.T) {
	h, cleanup := newConsolidationHarness(t)
	defer cleanup()
	h.burst(settled, "a", "ab", "abc")
	h.played(settled + 7*time.Second)
	h.played(settled + 2*time.Second)
	h.newest()

	assert.Zero(t, h.consolidate())
	assert.Len(t, h.stored(), 4)
}
