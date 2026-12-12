package game_test

import (
	"reflect"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// changeField fails on unknown types so a new kind of field is not silently skipped.
func changeField(t *testing.T, field reflect.Value, name string) {
	t.Helper()
	switch value := field.Interface().(type) {
	case string:
		field.SetString(value + "x")
	case bool:
		field.SetBool(!value)
	case int:
		field.SetInt(int64(value + 7))
	case *string:
		text := "changed"
		field.Set(reflect.ValueOf(&text))
	case *bool:
		on := value == nil || !*value
		field.Set(reflect.ValueOf(&on))
	case *int:
		n := 7
		field.Set(reflect.ValueOf(&n))
	case game.DependsField:
		field.Set(reflect.ValueOf(game.DependsField{"a_variable"}))
	case game.RouteStrategy:
		if value == game.RouteStrategyFreeRoam {
			field.Set(reflect.ValueOf(game.RouteStrategyOrdered))
		} else {
			field.Set(reflect.ValueOf(game.RouteStrategyFreeRoam))
		}
	default:
		t.Fatalf("field %s has a type (%T) this test has no rule for: teach it one, and make Diff report the field",
			name, value)
	}
}

// A field the diff misses is recorded as an empty change that undo cannot restore.
func TestDiff_NoticesEveryFieldOfAnObjective(t *testing.T) {
	notAuthored := map[string]string{
		"ID": "the identity changes are matched by",
	}
	// The diff reports these as additions and removals, not field changes.
	structural := map[string]func(doc *game.GameDoc){
		"Proof": func(doc *game.GameDoc) {
			doc.Structure.Children[0].Proof.Blocks = append(doc.Structure.Children[0].Proof.Blocks,
				game.BlockDoc{"id": "new", "type": "markdown", "content": "x"})
		},
		"Reveal": func(doc *game.GameDoc) {
			doc.Structure.Children[0].Reveal.Blocks = append(doc.Structure.Children[0].Reveal.Blocks,
				game.BlockDoc{"id": "new", "type": "markdown", "content": "x"})
		},
		"Children": func(doc *game.GameDoc) {
			added := game.ObjectiveDoc{ID: "new", Slug: "new", Title: "New"}
			doc.Structure.Children = append(doc.Structure.Children, added)
		},
	}

	kind := reflect.TypeOf(game.ObjectiveDoc{})
	for i := range kind.NumField() {
		name := kind.Field(i).Name
		if _, skip := notAuthored[name]; skip {
			continue
		}

		before := diffFixture()
		after := clone(t, before)
		if change, ok := structural[name]; ok {
			change(after)
		} else {
			node := objective(after, "bird")
			changeField(t, reflect.ValueOf(node).Elem().Field(i), "ObjectiveDoc."+name)
		}

		assert.NotEmpty(t, game.Diff(before, after), "ObjectiveDoc.%s changed and the diff did not notice", name)
	}
}

func TestDiff_NoticesEveryFieldOfTheGame(t *testing.T) {
	notAuthored := map[string]string{
		"Rapua":     "the document's version",
		"ID":        "the quest's identity",
		"Structure": "the objectives, covered by their own test",
	}

	kind := reflect.TypeOf(game.GameDoc{})
	for i := range kind.NumField() {
		name := kind.Field(i).Name
		if _, skip := notAuthored[name]; skip {
			continue
		}

		before := diffFixture()
		after := clone(t, before)
		switch name {
		case "Start":
			after.Start = append(after.Start, game.BlockDoc{"id": "new", "type": "markdown", "content": "x"})
		case "Finish":
			after.Finish = append(after.Finish, game.BlockDoc{"id": "new", "type": "markdown", "content": "x"})
		case "Settings":
			continue // TestDiff_NoticesEverySetting covers these.
		default:
			changeField(t, reflect.ValueOf(after).Elem().Field(i), "GameDoc."+name)
		}

		assert.NotEmpty(t, game.Diff(before, after), "GameDoc.%s changed and the diff did not notice", name)
	}
}

func TestDiff_NoticesEverySetting(t *testing.T) {
	kind := reflect.TypeOf(game.SettingsDoc{})
	for i := range kind.NumField() {
		before := diffFixture()
		after := clone(t, before)
		changeField(t, reflect.ValueOf(&after.Settings).Elem().Field(i), "SettingsDoc."+kind.Field(i).Name)

		name := kind.Field(i).Name
		assert.NotEmpty(t, game.Diff(before, after), "SettingsDoc.%s changed and the diff did not notice", name)
	}
}

func TestRevert_RestoresEveryFieldOfAnObjectiveTheDiffNotices(t *testing.T) {
	kind := reflect.TypeOf(game.ObjectiveDoc{})
	for i := range kind.NumField() {
		name := kind.Field(i).Name
		switch name {
		case "ID", "Proof", "Reveal", "Children":
			continue
		}

		before := diffFixture()
		after := clone(t, before)
		changeField(t, reflect.ValueOf(objective(after, "bird")).Elem().Field(i), "ObjectiveDoc."+name)
		changes := game.Diff(before, after)
		require.NotEmpty(t, changes, name)

		reverted, err := game.Revert(after, changes)

		require.NoError(t, err, name)
		assert.Equal(t, bytesOf(t, before), bytesOf(t, reverted), "ObjectiveDoc.%s was not put back", name)
	}
}

func TestRevert_RestoresEverySettingTheDiffNotices(t *testing.T) {
	kind := reflect.TypeOf(game.SettingsDoc{})
	for i := range kind.NumField() {
		before := diffFixture()
		after := clone(t, before)
		changeField(t, reflect.ValueOf(&after.Settings).Elem().Field(i), "SettingsDoc."+kind.Field(i).Name)
		changes := game.Diff(before, after)
		require.NotEmpty(t, changes)

		reverted, err := game.Revert(after, changes)

		require.NoError(t, err)
		assert.Equal(t, bytesOf(t, before), bytesOf(t, reverted), kind.Field(i).Name)
	}

	name := diffFixture()
	renamed := clone(t, name)
	renamed.Name = "Something else"
	reverted, err := game.Revert(renamed, game.Diff(name, renamed))
	require.NoError(t, err)
	assert.Equal(t, name.Name, reverted.Name)
}
