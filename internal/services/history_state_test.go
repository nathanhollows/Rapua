package services_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type moment struct {
	label string
	at    time.Time
	state string
}

func lived(t *testing.T, h *historyHarness, edits map[string]func(*game.GameDoc), order []string) []moment {
	t.Helper()
	var moments []moment
	for _, label := range order {
		time.Sleep(4 * time.Millisecond)
		h.request(h.userID, edits[label])
		time.Sleep(4 * time.Millisecond)
		_, state := exportBytes(t, h)
		moments = append(moments, moment{label: label, at: time.Now().UTC(), state: state})
		time.Sleep(4 * time.Millisecond)
	}
	return moments
}

func marshalDoc(t *testing.T, doc *game.GameDoc) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(raw)
}

func TestStateAt_RebuildsTheQuestAsItWasAtEveryMomentOfItsLife(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.edit(func(doc *game.GameDoc) { doc.Structure = roundTripStructure() })
	require.NoError(t, h.history.EnsureBaseline(ctx, h.questID, h.userID))

	edits := map[string]func(*game.GameDoc){
		"renamed a leaf": func(doc *game.GameDoc) { findNode(doc, "heron").Title = "Grey heron" },
		"deleted a leaf": func(doc *game.GameDoc) {
			birds := findNode(doc, "birds")
			birds.Children = append(birds.Children[:1], birds.Children[2:]...)
		},
		"added an objective": func(doc *game.GameDoc) {
			doc.Structure.Children = append(doc.Structure.Children, leaf("kiosk", "Kiosk"))
		},
		"deleted a block": func(doc *game.GameDoc) {
			node := findNode(doc, "emu")
			node.Proof.Blocks = node.Proof.Blocks[:1]
		},
		"moved a leaf": func(doc *game.GameDoc) {
			fish, birds := findNode(doc, "fish"), findNode(doc, "birds")
			moved := birds.Children[len(birds.Children)-1]
			birds.Children = birds.Children[:len(birds.Children)-1]
			fish.Children = append([]game.ObjectiveDoc{moved}, fish.Children...)
		},
		"deleted a section": func(doc *game.GameDoc) {
			doc.Structure.Children = append(doc.Structure.Children[:1], doc.Structure.Children[2:]...)
		},
		"retitled the game": func(doc *game.GameDoc) { doc.Name = "The aquarium trip" },
	}
	order := []string{
		"renamed a leaf", "deleted a leaf", "added an objective", "deleted a block",
		"moved a leaf", "deleted a section", "retitled the game",
	}
	moments := lived(t, h, edits, order)

	for i := len(moments) - 1; i >= 0; i-- {
		rebuilt, err := h.history.StateAt(ctx, h.questID, moments[i].at)

		require.NoError(t, err, moments[i].label)
		assert.Equal(t, moments[i].state, marshalDoc(t, rebuilt), "as it was after: %s", moments[i].label)
	}
}

func TestStateAt_NowIsTheQuestAsItIs(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	_, now := exportBytes(t, h)

	rebuilt, err := h.history.StateAt(context.Background(), h.questID, time.Now().UTC().Add(time.Second))

	require.NoError(t, err)
	assert.Equal(t, now, marshalDoc(t, rebuilt))
}

func TestStateAt_BeforeTheLogBeganIsRefused(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	before := time.Now().UTC().Add(-time.Hour)
	h.request(h.userID, titleEditTo("Pick a parrot"))

	_, err := h.history.StateAt(context.Background(), h.questID, before)

	assert.ErrorIs(t, err, services.ErrBeforeHistory)
}

func TestStateAt_AQuestWithNoLogHasNoPast(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()

	_, err := h.history.StateAt(context.Background(), h.questID, time.Now().UTC())

	assert.ErrorIs(t, err, services.ErrBeforeHistory)
}

// What an unrecorded change did is unknown, so it cannot be rewound.
func TestStateAt_ARefusedWhenTheGameHasChangesTheLogHasNotRecorded(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	at := time.Now().UTC()
	time.Sleep(4 * time.Millisecond)
	h.edit(func(doc *game.GameDoc) { doc.Name = "Changed outside the log" })

	_, err := h.history.StateAt(context.Background(), h.questID, at)

	var refused *services.RewindError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "not recorded")
}

// A removal without a snapshot cannot be rewound.
func TestStateAt_ARemovalFromBeforeSnapshotsWereKeptStopsTheRebuild(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	at := time.Now().UTC()
	time.Sleep(4 * time.Millisecond)
	h.store(h.userID, time.Now().UTC(), game.Change{
		Kind: game.ChangeObjectiveRemoved, Unit: "gone", UnitTitle: "Gone", FromParent: "",
	})

	_, err := h.history.StateAt(context.Background(), h.questID, at)

	var refused *services.RewindError
	require.ErrorAs(t, err, &refused)
	assert.NotZero(t, refused.EntryID)
	assert.Contains(t, refused.Reason, "removals were kept")
}

func TestStateAt_AnEntryTheHistoryHasNoWordsForStopsTheRebuild(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	at := time.Now().UTC()
	time.Sleep(4 * time.Millisecond)
	h.store(h.userID, time.Now().UTC())

	_, err := h.history.StateAt(context.Background(), h.questID, at)

	var refused *services.RewindError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "no words for")
}

func TestStateAt_ALogBegunAgainCannotBeRewoundPast(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	at := time.Now().UTC()
	time.Sleep(4 * time.Millisecond)
	require.NoError(t, h.history.RecordCreated(ctx, h.questID, h.userID, services.NoteImported))

	_, err := h.history.StateAt(ctx, h.questID, at)

	var refused *services.RewindError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "begun again")
}

func TestStateAt_APutBackRunIsSteppedOver(t *testing.T) {
	h, cleanup := newHistoryHarness(t)
	defer cleanup()
	ctx := context.Background()
	h.request(h.userID, titleEditTo("Pick a parrot"))
	at := time.Now().UTC()
	_, then := exportBytes(t, h)
	time.Sleep(4 * time.Millisecond)
	tried, err := json.Marshal([]game.Change{{
		Kind: game.ChangeSetting, Field: game.SettingName, Before: "The zoo trip", After: "The reef trip",
	}})
	require.NoError(t, err)
	require.NoError(t, h.edits.Create(ctx, &models.QuestEdit{
		QuestID: h.questID, UserID: h.userID, CreatedAt: time.Now().UTC(), Hash: "h",
		Changes: tried, Merged: 2, Abandoned: true,
	}))

	rebuilt, err := h.history.StateAt(ctx, h.questID, at)

	require.NoError(t, err)
	assert.Equal(t, then, marshalDoc(t, rebuilt))
}
