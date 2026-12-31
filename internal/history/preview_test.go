package history //nolint:testpackage // The preview is unexported.

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func index(i int) *int { return &i }

// stored round-trips through JSON, which turns numbers into float64 and lists into []any.
func stored(t *testing.T, changes ...game.Change) []game.Change {
	t.Helper()
	raw, err := json.Marshal(changes)
	require.NoError(t, err)
	var out []game.Change
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestPreview_ARenameMarksTheRowAndSaysWhatItGoesBackTo(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a parrot",
		Field: game.FieldTitle, Before: "Pick a bird", After: "Pick a parrot",
	}), blockNames)

	assert.Equal(t, []string{"bird"}, got.Rows)
	assert.Equal(t, []PreviewField{{Unit: "bird", Field: game.FieldTitle}}, got.Fields)
	assert.Equal(t, []string{"“Pick a parrot” goes back to “Pick a bird”"}, got.Lines)
}

// The slug change is implied by the rename.
func TestPreview_ATitleAndItsAddressAreOneLine(t *testing.T) {
	title := game.Change{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: "B", Field: game.FieldTitle, Before: "A", After: "B",
	}
	slug := game.Change{
		Kind: game.ChangeField, Unit: "bird", UnitTitle: "B", Field: game.FieldSlug, Before: "a", After: "b",
	}
	got := previewOf(stored(t, title, slug), blockNames)

	assert.Len(t, got.Lines, 1)
}

func TestPreview_FieldsAreSaidInTheWordsOfTheAuthor(t *testing.T) {
	cases := []struct {
		name          string
		field         string
		before, after any
		want          string
	}{
		{"cleared description", game.FieldDescription, "", "x", "The description of “Pick a bird” is cleared"},
		{
			"restored description", game.FieldDescription, "Find one", "x",
			"The description of “Pick a bird” goes back to “Find one”",
		},
		{"shown", game.FieldDraft, false, true, "“Pick a bird” is shown to players again"},
		{"hidden", game.FieldDraft, true, false, "“Pick a bird” is hidden again"},
		{
			"no gate", game.FieldDepends, []string{}, []string{"met"},
			"“Pick a bird” no longer waits for anything",
		},
		{
			"gate", game.FieldDepends, []string{"met", "guide"}, []string{},
			"“Pick a bird” waits for met, guide again",
		},
		{
			"routing", game.FieldRouting, "free_roam", "ordered",
			"The routing of “Pick a bird” goes back to “free roam”",
		},
		{
			"band", game.FieldChildrenMin, 2, 3,
			"How many are needed to finish “Pick a bird” goes back to 2",
		},
		{
			"unset band", game.FieldChildrenMax, nil, 3,
			"How many are needed to finish “Pick a bird” goes back to not set",
		},
	}

	for _, c := range cases {
		got := previewOf(stored(t, game.Change{
			Kind: game.ChangeField, Unit: "bird", UnitTitle: "Pick a bird",
			Field: c.field, Before: c.before, After: c.after,
		}), blockNames)

		require.Len(t, got.Lines, 1, c.name)
		assert.Equal(t, c.want, got.Lines[0], c.name)
	}
}

func TestPreview_TheGamesOwnSettings(t *testing.T) {
	got := previewOf(stored(t,
		game.Change{Kind: game.ChangeSetting, Field: game.SettingName, Before: "The zoo", After: "The aquarium"},
		game.Change{Kind: game.ChangeSetting, Field: game.SettingEnablePoints, Before: true, After: false},
	), blockNames)

	assert.Empty(t, got.Rows, "the game is not a row")
	assert.Equal(t, []string{"The game goes back to being called “The zoo”", "Points turn back on"}, got.Lines)
}

func TestPreview_AnAddedObjectiveWouldGo(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeObjectiveAdded, Unit: "owl", UnitTitle: "Owl", Inside: 3,
	}), blockNames)

	assert.Equal(t, []string{"owl"}, got.Going)
	assert.Empty(t, got.Rows)
	assert.Equal(t, []string{"“Owl” is removed, with 3 inside"}, got.Lines)
}

func TestPreview_ADeletedObjectiveComesBackWhereItStood(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeObjectiveRemoved, Unit: "reptile", UnitTitle: "Pick a reptile",
		FromParent: "fish", FromParentTitle: "Pick a fish", FromIndex: index(2), Inside: 4,
	}), blockNames)

	require.Len(t, got.Ghosts, 1)
	ghost := got.Ghosts[0]
	assert.Equal(t, "reptile", ghost.ID)
	assert.Equal(t, "Pick a reptile", ghost.Title)
	assert.Equal(t, "fish", ghost.Parent)
	require.NotNil(t, ghost.Index)
	assert.Equal(t, 2, *ghost.Index)
	assert.Equal(t, "Comes back here, with 4 inside", ghost.Note)
	assert.Equal(t, []string{"“Pick a reptile” comes back inside “Pick a fish”, with 4 inside"}, got.Lines)
}

func TestPreview_ADeletedTopLevelObjectiveComesBackAtTheTop(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeObjectiveRemoved, Unit: "owl", UnitTitle: "Owl", FromIndex: index(0),
	}), blockNames)

	assert.Equal(t, []string{"“Owl” comes back at the top level"}, got.Lines)
	require.NotNil(t, got.Ghosts[0].Index, "the first place is still a place")
	assert.Zero(t, *got.Ghosts[0].Index)
}

// Stored entries may lack an index.
func TestPreview_ADeletionRecordedWithoutAPlaceHasNone(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeObjectiveRemoved, Unit: "owl", UnitTitle: "Owl", FromParent: "fish", FromParentTitle: "Fish",
	}), blockNames)

	assert.Nil(t, got.Ghosts[0].Index)
}

func TestPreview_AMovedObjectiveIsMarkedAndGhostedBackWhereItCameFrom(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeObjectiveMoved, Unit: "owl", UnitTitle: "Owl",
		FromParent: "fish", FromParentTitle: "Pick a fish", FromIndex: index(1),
		ToParent: "bird", ToParentTitle: "Pick a bird",
	}), blockNames)

	assert.Equal(t, []string{"owl"}, got.Rows, "where it is now")
	require.Len(t, got.Ghosts, 1)
	assert.Equal(t, "fish", got.Ghosts[0].Parent, "where it would return")
	assert.Equal(t, "Moves back here", got.Ghosts[0].Note)
	assert.Equal(t, []string{"“Owl” moves back into “Pick a fish”"}, got.Lines)
}

func TestPreview_ASwapMarksBothRows(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeSiblingsReordered, Unit: "fish", UnitTitle: "Pick a fish",
		Before: []string{"trout", "eel"}, After: []string{"eel", "trout"},
	}), blockNames)

	assert.Equal(t, []string{"trout", "eel"}, got.Rows)
	assert.Equal(t, []string{"What is inside “Pick a fish” goes back to its old order"}, got.Lines)
}

func TestPreview_AReorderMarksOnlyWhatMoved(t *testing.T) {
	cases := map[string]struct {
		before, after, moved []string
	}{
		"dragged to the top":    {[]string{"a", "b", "c", "d"}, []string{"d", "a", "b", "c"}, []string{"d"}},
		"dragged to the bottom": {[]string{"a", "b", "c", "d"}, []string{"b", "c", "d", "a"}, []string{"a"}},
		"swapped neighbours":    {[]string{"a", "b", "c", "d"}, []string{"a", "c", "b", "d"}, []string{"b", "c"}},
		"swapped ends":          {[]string{"a", "b", "c", "d"}, []string{"d", "b", "c", "a"}, []string{"a", "d"}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := previewOf(stored(t, game.Change{
				Kind: game.ChangeSiblingsReordered, Before: tc.before, After: tc.after,
			}), blockNames)

			assert.Equal(t, tc.moved, got.Rows)
		})
	}
}

func TestPreview_ADeletedBlockSaysWhereItComesBack(t *testing.T) {
	second := 1
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeBlockRemoved, Unit: "bird", Context: game.ContextObjectiveProof,
		BlockID: "quiz", BlockType: "choice", FromIndex: &second,
	}), blockNames)

	require.Len(t, got.BlockGhosts, 1)
	assert.Equal(t, "bird", got.BlockGhosts[0].Unit)
	assert.Equal(t, game.ContextObjectiveProof, got.BlockGhosts[0].Context)
	assert.Equal(t, &second, got.BlockGhosts[0].Index)
}

func TestPreview_ABlockEditMarksTheBlockAndItsObjective(t *testing.T) {
	got := previewOf(stored(t, game.Change{
		Kind: game.ChangeBlockField, Unit: "bird", UnitTitle: "Pick a bird", Context: game.ContextObjectiveProof,
		BlockID: "quiz", BlockType: "choice", Field: "question", Before: "Which bird cannot fly?", After: "x",
	}), blockNames)

	assert.Equal(t, []string{"bird"}, got.Rows)
	assert.Equal(t, []string{"quiz"}, got.Blocks)
	assert.Equal(t, []string{"The Choice block’s question goes back to “Which bird cannot fly?”"}, got.Lines)
}

func TestPreview_BlocksComingAndGoing(t *testing.T) {
	added := previewOf(stored(t, game.Change{
		Kind: game.ChangeBlockAdded, Unit: "bird", UnitTitle: "B", Context: game.ContextObjectiveReveal,
		BlockID: "photo", BlockType: "image",
	}), blockNames)
	removed := previewOf(stored(t, game.Change{
		Kind: game.ChangeBlockRemoved, Context: game.ContextFinish, BlockID: "alert", BlockType: "alert",
	}), blockNames)

	assert.Equal(t, []string{"The Image block is removed"}, added.Lines)
	assert.Equal(t, []string{"photo"}, added.Blocks)
	assert.Equal(t, []string{"The Alert block comes back on the finish page"}, removed.Lines)
	assert.Empty(t, removed.Rows, "the finish page is not an objective")
}

func TestPreview_ManyThingsAreSixLinesAndACount(t *testing.T) {
	var changes []game.Change
	for i := range 9 {
		changes = append(changes, game.Change{
			Kind: game.ChangeField, Unit: fmt.Sprintf("o%d", i), UnitTitle: fmt.Sprintf("Objective %d", i),
			Field: game.FieldRouting, Before: "ordered", After: "free_roam",
		})
	}

	got := previewOf(stored(t, changes...), blockNames)

	require.Len(t, got.Lines, maxPreviewLines+1)
	assert.Equal(t, "And 3 more", got.Lines[maxPreviewLines])
	assert.Len(t, got.Rows, 9, "every row is still marked, whatever is said")
}

func TestPreview_BlocksThatReadTheSameAreCounted(t *testing.T) {
	var changes []game.Change
	for i := range 3 {
		unit, id := fmt.Sprintf("o%d", i), fmt.Sprintf("b%d", i)
		changes = append(changes,
			game.Change{Kind: game.ChangeBlockAdded, Unit: unit, BlockID: "new" + id, BlockType: "image"},
			game.Change{Kind: game.ChangeBlockRemoved, Unit: unit, BlockID: "old" + id, BlockType: "choice"},
			game.Change{
				Kind: game.ChangeBlockField, Unit: unit, BlockID: id, BlockType: "choice",
				Field: "points", Before: 10, After: 20,
			},
			game.Change{
				Kind: game.ChangeBlocksReordered, Unit: unit, Context: game.ContextObjectiveProof,
				Before: []string{"x", "y"}, After: []string{"y", "x"},
			},
			// The same objective's other list.
			game.Change{
				Kind: game.ChangeBlocksReordered, Unit: unit, Context: game.ContextObjectiveReveal,
				Before: []string{"p", "q"}, After: []string{"q", "p"},
			},
		)
	}

	got := previewOf(stored(t, changes...), blockNames)

	assert.Equal(t, []string{
		"3 Image blocks are removed",
		"3 Choice blocks come back",
		"Points goes back to 10 on 3 Choice blocks",
		"The blocks in 3 objectives go back to their old order",
	}, got.Lines)
}

// The count under the cut is of changes, not of the lines that were cut.
func TestPreview_TheRestCountsEveryBlock(t *testing.T) {
	var changes []game.Change
	for i := range maxPreviewLines {
		changes = append(changes, game.Change{
			Kind: game.ChangeField, Unit: fmt.Sprintf("o%d", i), UnitTitle: fmt.Sprintf("Objective %d", i),
			Field: game.FieldRouting, Before: "ordered", After: "free_roam",
		})
	}
	for i := range 4 {
		changes = append(changes, game.Change{
			Kind: game.ChangeBlockAdded, Unit: "o1", BlockID: fmt.Sprintf("b%d", i), BlockType: "image",
		})
	}

	got := previewOf(stored(t, changes...), blockNames)

	assert.Equal(t, "And 4 more", got.Lines[maxPreviewLines])
}

func TestPreview_NothingToUndoIsEmpty(t *testing.T) {
	got := previewOf(nil, blockNames)

	assert.True(t, got.IsEmpty())
}

func TestPreview_AStackIsPreviewedAsItsComposedChanges(t *testing.T) {
	rename := func(from, to string) []game.Change {
		return []game.Change{{
			Kind: game.ChangeField, Unit: "bird", UnitTitle: to, Field: game.FieldTitle, Before: from, After: to,
		}}
	}
	first := rename("Pick a bird", "Pick a bird B")
	second := rename("Pick a bird B", "Pick a bird BC")
	entries := describeStacks([]Entry{{
		IDs: []int64{2, 1}, Merged: 2, runs: [][]game.Change{second, first},
	}})

	require.Len(t, entries, 1)
	assert.Equal(t, []string{"“Pick a bird BC” goes back to “Pick a bird”"}, entries[0].Preview.Lines)
}
