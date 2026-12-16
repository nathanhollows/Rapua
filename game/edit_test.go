package game_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The root's slug is start, as it is in a real game, so it is mistakable for
// the start page.
const editable = `{
	"rapua": "v8", "id": "g", "name": "Hunt", "settings": {"enable_points": true, "show_leaderboard": true},
	"start": [{"type": "start_button", "id": "s1"}], "finish": [],
	"structure": {"id": "root", "slug": "start", "title": "Hunt", "routing": "ordered", "proof": {}, "reveal": {}, "children": [
		{"id": "A", "slug": "a", "title": "A", "description": "Look up", "draft": true, "routing": "ordered", "children_min": 1,
			"proof": {"blocks": [{"type": "text", "id": "a1", "content": "one"}, {"type": "text", "id": "a2", "points": 5}]},
			"reveal": {"blocks": [{"type": "text", "id": "a3"}]},
			"children": [{"id": "A1", "slug": "a-1", "title": "A1", "proof": {}, "reveal": {}}]},
		{"id": "B", "slug": "b", "title": "B", "proof": {}, "reveal": {}},
		{"id": "C", "slug": "c", "title": "C", "proof": {}, "reveal": {}}
	]}
}`

func edited(t *testing.T, edits string) (*game.GameDoc, error) {
	t.Helper()
	doc := &game.GameDoc{}
	require.NoError(t, json.Unmarshal([]byte(editable), doc))
	var list []game.Edit
	require.NoError(t, json.Unmarshal([]byte(edits), &list))
	return doc, game.ApplyEdits(doc, list)
}

func slugs(obj game.ObjectiveDoc) []string {
	out := []string{}
	for _, child := range obj.Children {
		out = append(out, child.Slug)
	}
	return out
}

func ids(list []game.BlockDoc) []any {
	out := []any{}
	for _, block := range list {
		out = append(out, block["id"])
	}
	return out
}

func TestApplyEdits_SetChangesOnlyWhatIsNamed(t *testing.T) {
	doc, err := edited(t, `[
		{"op": "set", "fields": {"name": "Walk", "settings": {"enable_points": false}}},
		{"op": "set", "target": "a", "fields": {"title": "Alpha", "routing": "free_roam", "children_min": null, "children_max": 1}},
		{"op": "set", "target": "a1", "fields": {"content": "uno", "points": 10}},
		{"op": "set", "target": "a2", "fields": {"points": null}}
	]`)
	require.NoError(t, err)

	assert.Equal(t, "Walk", doc.Name)
	assert.False(t, doc.Settings.EnablePoints)
	assert.True(t, doc.Settings.ShowLeaderboard, "not named, so kept")
	a := doc.Structure.Children[0]
	assert.Equal(t, "Alpha", a.Title)
	assert.Equal(t, game.RouteStrategyFreeRoam, a.Routing)
	assert.Nil(t, a.ChildrenMin)
	assert.Equal(t, 1, *a.ChildrenMax)
	assert.Equal(t, "A", a.ID)
	assert.Equal(t, "Look up", *a.Description)
	assert.Equal(t, []string{"a-1"}, slugs(a))
	assert.Equal(t, game.BlockDoc{"type": "text", "id": "a1", "content": "uno", "points": 10.0}, a.Proof.Blocks[0])
	assert.Equal(t, game.BlockDoc{"type": "text", "id": "a2"}, a.Proof.Blocks[1])
}

func TestApplyEdits_NullSaysAFlagIsClear(t *testing.T) {
	doc, err := edited(t, `[{"op": "set", "target": "A", "fields": {"draft": null, "description": null}}]`)
	require.NoError(t, err)
	a := doc.Structure.Children[0]
	require.NotNil(t, a.Draft, "left out it would mean: keep what is stored")
	assert.False(t, *a.Draft)
	require.NotNil(t, a.Description)
	assert.Empty(t, *a.Description)
}

func TestApplyEdits_Rearranges(t *testing.T) {
	for name, tc := range map[string]struct {
		edits string
		root  []string
		a     []string
	}{
		"before":             {`[{"op": "move", "target": "C", "before": "A"}]`, []string{"c", "a", "b"}, []string{"a-1"}},
		"after, moving down": {`[{"op": "move", "target": "a", "after": "b"}]`, []string{"b", "a", "c"}, []string{"a-1"}},
		"into a section":     {`[{"op": "move", "target": "b", "into": "a"}]`, []string{"a", "c"}, []string{"a-1", "b"}},
		"out of a section":   {`[{"op": "move", "target": "a-1", "into": "start"}]`, []string{"a", "b", "c", "a-1"}, []string{}},
		"remove":             {`[{"op": "remove", "target": "b"}]`, []string{"a", "c"}, []string{"a-1"}},
	} {
		doc, err := edited(t, tc.edits)
		require.NoError(t, err, name)
		assert.Equal(t, tc.root, slugs(doc.Structure), name)
		for _, child := range doc.Structure.Children {
			if child.Slug == "a" {
				assert.Equal(t, tc.a, slugs(child), name)
			}
		}
	}
}

func TestApplyEdits_ALaterEditReachesAnAddedObjective(t *testing.T) {
	doc, err := edited(t, `[
		{"op": "add", "objective": {"slug": "new", "title": "New", "routing": "ordered", "children": [{"slug": "n-1", "title": "N1"}]}, "before": "b"},
		{"op": "move", "target": "c", "into": "new"},
		{"op": "move", "target": "a", "before": "n-1"},
		{"op": "add", "block": {"type": "text", "content": "hi"}, "into": "new", "list": "reveal"}
	]`)
	require.NoError(t, err)
	assert.Equal(t, []string{"new", "b"}, slugs(doc.Structure))
	added := doc.Structure.Children[0]
	assert.Equal(t, []string{"a", "n-1", "c"}, slugs(added))
	assert.Equal(t, []string{"a-1"}, slugs(added.Children[0]), "a section moves with what is in it")
	assert.Equal(t, "hi", added.Reveal.Blocks[0]["content"])
}

func TestApplyEdits_Blocks(t *testing.T) {
	doc, err := edited(t, `[
		{"op": "add", "block": {"type": "text"}, "after": "a1"},
		{"op": "move", "target": "a2", "into": "b", "list": "reveal"},
		{"op": "move", "target": "a3", "before": "a1"},
		{"op": "add", "block": {"type": "image"}, "into": "start"},
		{"op": "add", "block": {"type": "text"}, "into": "finish"},
		{"op": "remove", "target": "s1"}
	]`)
	require.NoError(t, err)
	a, b := doc.Structure.Children[0], doc.Structure.Children[1]
	assert.Equal(t, []any{"a3", "a1", nil}, ids(a.Proof.Blocks))
	assert.Empty(t, a.Reveal.Blocks)
	assert.Equal(t, []any{"a2"}, ids(b.Reveal.Blocks))
	require.Len(t, doc.Start, 1)
	assert.Equal(t, "image", doc.Start[0]["type"], "start is the page, though the root has that slug too")
	assert.Len(t, doc.Finish, 1)
}

func TestApplyEdits_Refuses(t *testing.T) {
	for edit, want := range map[string]string{
		`{"op": "delete", "target": "a"}`:                                 "not one of",
		`{"op": "set", "target": "zzz", "fields": {"title": "x"}}`:        `"zzz"`,
		`{"op": "set", "target": "a"}`:                                    "needs the fields",
		`{"op": "set", "target": "a", "fields": {"titel": "x"}}`:          `"titel"`,
		`{"op": "set", "target": "a", "fields": {"title": 4}}`:            "title cannot be a number",
		`{"op": "set", "target": "b", "fields": {"routing": "sideways"}}`: "not one of ordered",
		`{"op": "set", "target": "a", "fields": {"children": []}}`:        "add, move or remove",
		`{"op": "set", "target": "a", "fields": {"proof": {}}}`:           "its blocks instead",
		`{"op": "set", "target": "a1", "fields": {"id": "x"}}`:            "never changes",
		`{"op": "set", "fields": {"settings": {"points": true}}}`:         `"points"`,
		`{"op": "set", "fields": {"routing": "ordered"}}`:                 "name and settings",
		`{"op": "set", "fields": {"name": null}}`:                         "must be text",
		`{"op": "remove", "target": "a", "into": "b"}`:                    `does not use "into"`,
		`{"op": "remove"}`:                                                                        "needs a target",
		`{"op": "remove", "target": "start"}`:                                                     "root",
		`{"op": "move", "target": "root", "into": "a"}`:                                           "root",
		`{"op": "move", "target": "a", "into": "a-1"}`:                                            "inside itself",
		`{"op": "move", "target": "a", "after": "a"}`:                                             "next to itself",
		`{"op": "move", "target": "a", "into": "A"}`:                                              "inside itself",
		`{"op": "move", "target": "a1", "after": "a1"}`:                                           "next to itself",
		`{"op": "move", "target": "A", "after": "a"}`:                                             "next to itself",
		`{"op": "move", "target": "a"}`:                                                           "one of into, before or after",
		`{"op": "move", "target": "a", "into": "b", "after": "c"}`:                                "one of into, before or after",
		`{"op": "move", "target": "a", "after": "root"}`:                                          "beside the root",
		`{"op": "move", "target": "a1", "into": "b"}`:                                             "proof or reveal",
		`{"op": "move", "target": "a1", "into": "b", "list": "middle"}`:                           "proof or reveal",
		`{"op": "move", "target": "a1", "before": "b"}`:                                           "no block",
		`{"op": "move", "target": "b", "into": "c", "list": "proof"}`:                             "only for blocks",
		`{"op": "add", "into": "a"}`:                                                              "one of objective, block, objectives or blocks",
		`{"op": "add", "block": {"type": "text", "id": "a1"}, "after": "a1"}`:                     "leave ids off",
		`{"op": "add", "blocks": [], "into": "a", "list": "proof"}`:                               "is empty",
		`{"op": "add", "blocks": [{"type": "text"}], "block": {"type": "text"}, "after": "a1"}`:   "one of objective",
		`{"op": "add", "blocks": [{"type": "text"}, {"type": "text", "id": "x"}], "after": "a1"}`: "blocks[1]: leave ids off",
		`{"op": "add", "objective": {"slug": "n", "id": "B"}, "into": "a"}`:                       "leave ids off",
		`{"op": "add", "objective": {"slug": "n", "dependz": ["x"]}, "into": "a"}`:                "objective.dependz",
		`{"op": "add", "objective": {"slug": "n", "children": 3}, "into": "a"}`:                   "children cannot be",
	} {
		_, err := edited(t, `[{"op": "set", "fields": {"name": "fine"}}, `+edit+`]`)
		var refused *game.EditError
		if assert.ErrorAs(t, err, &refused, edit) {
			assert.Equal(t, 1, refused.Index, edit)
			assert.Contains(t, refused.Error(), want, edit)
		}
	}
}

func TestOutline_AbridgesContentAndCannotBeSentBack(t *testing.T) {
	long := strings.Repeat("ō", 100)
	doc, err := edited(t, `[{"op": "set", "target": "a1", "fields": {"content": "# Look\n\n`+long+`"}}]`)
	require.NoError(t, err)
	raw, err := json.Marshal(game.NewOutline(doc))
	require.NoError(t, err)

	assert.Contains(t, string(raw), `{"type":"text","id":"a2","points":5}`)
	assert.Contains(t, string(raw), `"text":"# Look ō`, "on one line")
	assert.NotContains(t, string(raw), long, "a block's content is cut short")
	require.Error(t, json.Unmarshal(raw, &game.GameDoc{}),
		"read as a document it would empty every objective")
}

func TestViewObjective(t *testing.T) {
	doc, err := edited(t, `[]`)
	require.NoError(t, err)

	view := game.ViewObjective(doc, "a")
	require.NotNil(t, view)
	assert.Equal(t, "one", view.Objective.Proof.Blocks[0]["content"])
	assert.Equal(t, "root", view.Parent)
	assert.Equal(t, []game.ObjectiveRef{{ID: "A1", Slug: "a-1", Title: "A1"}}, view.Children)
	assert.Empty(t, view.Objective.Children)
	assert.Len(t, doc.Structure.Children[0].Children, 1, "the document is not changed")
	assert.Nil(t, game.ViewObjective(doc, "zzz"))
}
