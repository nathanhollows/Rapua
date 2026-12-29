package history //nolint:testpackage // Stacking is unexported.

import (
	"strings"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
)

var stackStart = time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)

func edit(id int64, user string, seconds int, changes ...game.Change) Entry {
	at := stackStart.Add(time.Duration(seconds) * time.Second)
	return Entry{
		ID: id, IDs: []int64{id}, At: at, UserID: user, oldest: at, Merged: 1,
		key: stackKey(changes), runs: [][]game.Change{changes},
		Edits: []Edit{{At: at, Text: editText(changes)}},
	}
}

func newestFirst(entries ...Entry) []Entry {
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	return entries
}

func typing(unit, field, value string) game.Change {
	return game.Change{Kind: game.ChangeField, Unit: unit, UnitTitle: unit, Field: field, After: value}
}

func ids(entries []Entry) [][]int64 {
	out := make([][]int64, 0, len(entries))
	for i := range entries {
		out = append(out, entries[i].IDs)
	}
	return out
}

func TestStack_ABurstOnOneFieldIsOneRow(t *testing.T) {
	got := stackEntries(newestFirst(
		edit(1, "u", 0, typing("bird", "description", "F")),
		edit(2, "u", 2, typing("bird", "description", "Fi")),
		edit(3, "u", 4, typing("bird", "description", "Fin")),
	), defaultStackGap)

	assert.Equal(t, [][]int64{{3, 2, 1}}, ids(got))
	assert.Equal(t, int64(3), got[0].ID, "the row is the newest edit")
	assert.Equal(t, 3, got[0].Count())
	assert.Equal(t, "“Fin”", got[0].Edits[0].Text)
	assert.Equal(t, "“F”", got[0].Edits[2].Text)
}

func TestStack_LongTypingThatNeverPausesStaysOneRow(t *testing.T) {
	var entries []Entry
	for i := range 20 {
		entries = append(entries, edit(int64(i+1), "u", i*20, typing("bird", "description", "x")))
	}

	got := stackEntries(newestFirst(entries...), defaultStackGap)

	assert.Len(t, got, 1, "twenty edits over more than six minutes, none 30s from the last")
	assert.Equal(t, 20, got[0].Count())
}

func TestStack_APauseBeginsANewRow(t *testing.T) {
	got := stackEntries(newestFirst(
		edit(1, "u", 0, typing("bird", "description", "a")),
		edit(2, "u", 5, typing("bird", "description", "b")),
		edit(3, "u", 5+31, typing("bird", "description", "c")),
	), defaultStackGap)

	assert.Equal(t, [][]int64{{3}, {2, 1}}, ids(got))
}

func TestStack_TheGapIsTheCallersToTune(t *testing.T) {
	entries := newestFirst(
		edit(1, "u", 0, typing("bird", "description", "a")),
		edit(2, "u", 40, typing("bird", "description", "b")),
	)

	assert.Len(t, stackEntries(entries, 30*time.Second), 2)
	assert.Len(t, stackEntries(entries, time.Minute), 1)
}

func TestStack_DifferentAuthorsDoNotStack(t *testing.T) {
	got := stackEntries(newestFirst(
		edit(1, "sam", 0, typing("bird", "description", "a")),
		edit(2, "priya", 2, typing("bird", "description", "b")),
	), defaultStackGap)

	assert.Len(t, got, 2)
}

func TestStack_DifferentThingsDoNotStack(t *testing.T) {
	got := stackEntries(newestFirst(
		edit(1, "u", 0, typing("bird", "description", "a")),
		edit(2, "u", 2, typing("bird", "title", "b")),
		edit(3, "u", 4, typing("fish", "title", "c")),
	), defaultStackGap)

	assert.Len(t, got, 3)
}

func TestStack_ARowIsOnlyAdjacentEdits(t *testing.T) {
	got := stackEntries(newestFirst(
		edit(1, "u", 0, typing("bird", "description", "a")),
		edit(2, "u", 1, typing("bird", "description", "b")),
		edit(3, "u", 2, typing("bird", "routing", "ordered")),
		edit(4, "u", 3, typing("bird", "description", "c")),
	), defaultStackGap)

	assert.Equal(t, [][]int64{{4}, {3}, {2, 1}}, ids(got))
}

func TestStack_EntriesWithNoChangesNeverStack(t *testing.T) {
	origin := func(id int64, seconds int) Entry {
		at := stackStart.Add(time.Duration(seconds) * time.Second)
		return Entry{ID: id, IDs: []int64{id}, At: at, UserID: "u", oldest: at, Merged: 1, Origin: true}
	}

	got := stackEntries(newestFirst(origin(1, 0), origin(2, 1)), defaultStackGap)

	assert.Len(t, got, 2)
}

// A clock that stepped back gives an older entry a later time.
func TestStack_EntriesWhoseTimesRunBackwardsAreNeverFolded(t *testing.T) {
	got := stackEntries(newestFirst(
		edit(1, "u", 100, typing("bird", "description", "a")),
		edit(2, "u", 0, typing("bird", "description", "b")),
	), defaultStackGap)

	assert.Len(t, got, 2)
}

func TestStack_NothingToStackIsNothing(t *testing.T) {
	assert.Empty(t, stackEntries(nil, defaultStackGap))
}

// A title edit also changes the slug.
func TestStackKey_ATitleAndItsAddressAreOneThing(t *testing.T) {
	first := stackKey([]game.Change{typing("bird", "title", "P"), typing("bird", "slug", "p")})
	second := stackKey([]game.Change{typing("bird", "slug", "pi"), typing("bird", "title", "Pi")})

	assert.Equal(t, first, second)
}

func TestStackKey_AnyFieldOfOneBlockIsTheSameBlock(t *testing.T) {
	question := game.Change{Kind: game.ChangeBlockField, BlockID: "quiz", Field: "question"}
	answer := game.Change{Kind: game.ChangeBlockField, BlockID: "quiz", Field: "answer"}
	other := game.Change{Kind: game.ChangeBlockField, BlockID: "photo", Field: "question"}

	assert.Equal(t, stackKey([]game.Change{question}), stackKey([]game.Change{answer}))
	assert.NotEqual(t, stackKey([]game.Change{question}), stackKey([]game.Change{other}))
}

func TestStackKey_MovesNameTheRowThatMoved(t *testing.T) {
	owl := game.Change{Kind: game.ChangeObjectiveMoved, Unit: "owl"}
	heron := game.Change{Kind: game.ChangeObjectiveMoved, Unit: "heron"}

	again := game.Change{Kind: game.ChangeObjectiveMoved, Unit: "owl", ToParent: "elsewhere"}

	assert.Equal(t, stackKey([]game.Change{owl}), stackKey([]game.Change{again}), "wherever it was dropped")
	assert.NotEqual(t, stackKey([]game.Change{owl}), stackKey([]game.Change{heron}))
}

func TestStackKey_AddingAndDeletingAreNeverTheSameAsEditing(t *testing.T) {
	added := game.Change{Kind: game.ChangeObjectiveAdded, Unit: "owl"}
	removed := game.Change{Kind: game.ChangeObjectiveRemoved, Unit: "owl"}

	assert.NotEqual(t, stackKey([]game.Change{added}), stackKey([]game.Change{removed}))
	assert.NotEqual(t, stackKey([]game.Change{added}), stackKey([]game.Change{typing("owl", "title", "x")}))
}

func TestStackKey_NoChangesHasNoKey(t *testing.T) {
	assert.Empty(t, stackKey(nil))
}

func TestEditText(t *testing.T) {
	question := typing("q", "question", "Which bird cannot fly?")
	assert.Equal(t, "“Which bird cannot fly?”", editText([]game.Change{question}))
	assert.Equal(t, "Cleared", editText([]game.Change{typing("q", "description", "")}))
	assert.Equal(t, "On", editText([]game.Change{{Kind: game.ChangeSetting, After: true}}))
	assert.Equal(t, "3", editText([]game.Change{{Kind: game.ChangeField, After: float64(3)}}))
	assert.Empty(t, editText([]game.Change{{Kind: game.ChangeObjectiveMoved, Unit: "owl"}}))
	assert.Empty(t, editText(nil))
}

func TestEditText_LongValuesAreCutAtACharacter(t *testing.T) {
	long := strings.Repeat("é", 80)

	got := editText([]game.Change{typing("q", "question", long)})

	assert.Equal(t, "“"+long[:2*maxEditText]+"…”", got)
}

func TestEditText_CollapsesWhitespaceSoAParagraphIsOneLine(t *testing.T) {
	got := editText([]game.Change{typing("q", "content", "Line one\n\n   line two")})

	assert.Equal(t, "“Line one line two”", got)
}

func TestStackKey_DifferentDragsOfTheSameListDoNotStack(t *testing.T) {
	reorder := func(before, after []string) []game.Change {
		return []game.Change{{Kind: game.ChangeSiblingsReordered, Unit: "s", Before: before, After: after}}
	}
	first := reorder([]string{"a", "b", "c", "d"}, []string{"b", "a", "c", "d"})
	second := reorder([]string{"b", "a", "c", "d"}, []string{"b", "a", "d", "c"})
	again := reorder([]string{"a", "b", "c", "d"}, []string{"b", "a", "c", "d"})

	assert.NotEqual(t, stackKey(first), stackKey(second))
	assert.Equal(t, stackKey(first), stackKey(again))
}

func TestStack_EditsEitherSideOfAPublishStayApart(t *testing.T) {
	before := edit(1, "u", 0, typing("bird", "description", "a"))
	after := edit(2, "u", 5, typing("bird", "description", "b"))
	after.era = 1

	assert.Len(t, stackEntries(newestFirst(before, after), defaultStackGap), 2)
}
