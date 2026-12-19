package blocks_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The spec is all an agent sees, so what it lists must be what the editor offers.
func TestSpecs_ListTheValuesTheEditorOffers(t *testing.T) {
	for _, tc := range []struct {
		block   game.SpecProvider
		field   string
		options map[string]string
	}{
		{&blocks.HeaderBlock{}, "size", (&blocks.HeaderBlock{}).GetTitleSizes()},
		{&blocks.AlertBlock{}, "style", (&blocks.AlertBlock{}).GetStyles()},
		{&blocks.ButtonBlock{}, "style", (&blocks.ButtonBlock{}).GetStyles()},
		{&blocks.StartGameButtonBlock{}, "style", (&blocks.StartGameButtonBlock{}).GetButtonStyles()},
	} {
		spec := tc.block.GetSpec()
		i := slices.IndexFunc(spec.Fields, func(f game.FieldSpec) bool { return f.Name == tc.field })
		require.GreaterOrEqual(t, i, 0)
		offered := slices.DeleteFunc(slices.Collect(maps.Keys(tc.options)), func(v string) bool { return v == "" })
		assert.ElementsMatch(t, offered, spec.Fields[i].Enum, spec.Type)
	}
}

func TestValidateBlock_Fields(t *testing.T) {
	option := func(text string, correct bool) map[string]any {
		return map[string]any{"text": text, "correct": correct}
	}
	for name, tc := range map[string]struct {
		doc  game.BlockDoc
		want []string
	}{
		"blank password":        {game.BlockDoc{"type": "password", "answer": " "}, []string{"CANNOT_BE_COMPLETED p.answer"}},
		"missing pin":           {game.BlockDoc{"type": "pincode"}, []string{"CANNOT_BE_COMPLETED p.pincode"}},
		"scan without codes":    {game.BlockDoc{"type": "scan"}, []string{"CANNOT_BE_COMPLETED p.codes"}},
		"scan with blank code":  {game.BlockDoc{"type": "scan", "codes": []any{map[string]any{"value": " "}}}, []string{"CANNOT_BE_COMPLETED p.codes"}},
		"scan":                  {game.BlockDoc{"type": "scan", "codes": []any{map[string]any{"value": ""}, map[string]any{"value": "owl"}}}, nil},
		"location without area": {game.BlockDoc{"type": "geofence"}, []string{"CANNOT_BE_COMPLETED p.area"}},
		"location without radius": {
			game.BlockDoc{"type": "geofence", "area": map[string]any{"type": "circle", "center": []any{170.5, -45.8}}},
			[]string{"CANNOT_BE_COMPLETED p.area"},
		},
		"location without centre": {
			game.BlockDoc{"type": "geofence", "area": map[string]any{"type": "circle", "centre": []any{170.5, -45.8}, "radius": 20.0}},
			[]string{"CANNOT_BE_COMPLETED p.area"},
		},
		"location": {
			game.BlockDoc{"type": "geofence", "area": map[string]any{"type": "circle", "center": []any{170.5, -45.8}, "radius": 20.0}}, nil,
		},
		"password":         {game.BlockDoc{"type": "password", "answer": "owl"}, nil},
		"blank text":       {game.BlockDoc{"type": "text", "content": ""}, []string{"MISSING_REQUIRED_FIELD p.content"}},
		"unknown scoring":  {game.BlockDoc{"type": "sorting", "scoring": "partial", "items": []any{map[string]any{"description": "a"}}}, []string{"UNKNOWN_VALUE p.scoring"}},
		"blank list":       {game.BlockDoc{"type": "sorting", "items": []any{}}, []string{"MISSING_REQUIRED_FIELD p.items"}},
		"blank option":     {game.BlockDoc{"type": "quiz", "question": "Q", "options": []any{option("", true)}}, []string{"MISSING_REQUIRED_FIELD p.options[0].text"}},
		"unwinnable retry": {game.BlockDoc{"type": "quiz", "question": "Q", "allow_retry": true, "options": []any{option("a", false)}}, []string{"CANNOT_BE_COMPLETED p.options"}},
		"one try, no right answer": {
			game.BlockDoc{"type": "quiz", "question": "Q", "options": []any{option("a", false)}}, nil,
		},
	} {
		blockType, _ := tc.doc["type"].(string)
		errs, warns := blocks.Registry().ValidateBlock(blockType, "p", tc.doc)
		var got []string
		for _, w := range warns {
			got = append(got, w.Code+" "+w.Path)
		}
		assert.Empty(t, errs, name)
		assert.Equal(t, tc.want, got, name)
	}
}
