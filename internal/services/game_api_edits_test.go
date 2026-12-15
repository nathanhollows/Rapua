package services_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// edit plans and applies edits, checking that apply did what the plan said.
func (f planFixture) edit(t *testing.T, edits ...game.Edit) (*services.Plan, *game.GameDoc) {
	t.Helper()
	ctx := context.Background()
	change := services.GameChange{Edits: edits}
	plan, err := f.games.PlanUpdate(ctx, f.editor, f.questID, change, false)
	require.NoError(t, err)
	require.NotEmpty(t, plan.PlanToken, plan.Blockers)
	applied, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, change, plan.PlanToken)
	require.NoError(t, err)
	assert.Equal(t, plan.Summary, applied.Summary)
	assert.Len(t, applied.Changes, len(plan.Changes))
	return plan, f.doc(t)
}

func TestEdits_Restructure(t *testing.T) {
	f := setupPlan(t)
	before := f.doc(t).Structure.Children[0]
	blockID, _ := before.Proof.Blocks[0]["id"].(string)
	f.played(t, blockID)

	_, doc := f.edit(t,
		game.Edit{Op: game.EditSet, Fields: map[string]any{"settings": map[string]any{"enable_points": false}}},
		game.Edit{Op: game.EditAdd, Into: f.doc(t).Structure.ID, Objective: map[string]any{
			"slug": "woods", "title": "The woods", "routing": "free_roam", "children_min": 1,
		}},
		game.Edit{Op: game.EditMove, Target: "bird", Into: "woods"},
		game.Edit{Op: game.EditAdd, After: "bird", Objective: map[string]any{
			"slug": "fern", "title": "Find a fern",
			"proof": map[string]any{"blocks": []any{map[string]any{"type": "free_text", "prompt": "How tall?"}}},
		}},
		game.Edit{Op: game.EditSet, Target: blockID, Fields: map[string]any{"prompt": "Which bird?", "points": 20}},
	)

	assert.False(t, doc.Settings.EnablePoints)
	require.Len(t, doc.Structure.Children, 1)
	woods := doc.Structure.Children[0]
	assert.Equal(t, game.RouteStrategyFreeRoam, woods.Routing)
	require.Len(t, woods.Children, 2)
	bird := woods.Children[0]
	assert.Equal(t, before.ID, bird.ID, "moved, not remade")
	assert.Equal(t, blockID, bird.Proof.Blocks[0]["id"])
	assert.Equal(t, "Which bird?", bird.Proof.Blocks[0]["prompt"])
	assert.InDelta(t, 20, bird.Proof.Blocks[0]["points"], 0)
	assert.Equal(t, before.Reveal, bird.Reveal, "not named, so untouched")
	assert.Equal(t, "fern", woods.Children[1].Slug)
}

func TestEdits_AMovedBlockKeepsItsProgress(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	blockID, _ := f.doc(t).Structure.Children[0].Proof.Blocks[0]["id"].(string)
	f.played(t, blockID)
	f.edit(t, game.Edit{Op: game.EditAdd, After: "bird", Objective: map[string]any{
		"slug": "fern", "title": "Find a fern",
		"proof": map[string]any{"blocks": []any{map[string]any{"type": "free_text", "prompt": "How tall?"}}},
	}})

	plan, doc := f.edit(t,
		game.Edit{Op: game.EditMove, Target: blockID, Into: "fern", List: "proof"})

	assert.Zero(t, plan.Damage.RunsWithProgressOnRemoved)
	assert.Len(t, doc.Structure.Children[1].Proof.Blocks, 2)
	count, err := repositories.NewBlockStateRepository(f.dbc).CountRunsWithProgress(ctx, f.questID, []string{blockID})
	require.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestEdits_SayWhichOneIsWrong(t *testing.T) {
	f := setupPlan(t)
	_, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID, services.GameChange{Edits: []game.Edit{
		{Op: game.EditSet, Target: "bird", Fields: map[string]any{"title": "Heron"}},
		{Op: game.EditRemove, Target: "heron"},
	}}, false)

	var invalid *services.InvalidDocumentError
	require.ErrorAs(t, err, &invalid)
	assert.Contains(t, invalid.Diagnostics[0], "edits[1]")
	assert.Equal(t, "Pick a bird", f.doc(t).Structure.Children[0].Title)
}

func TestEdits_LintStillBlocks(t *testing.T) {
	f := setupPlan(t)
	plan, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID, services.GameChange{Edits: []game.Edit{
		{Op: game.EditSet, Target: "bird", Fields: map[string]any{"slug": nil}},
	}}, false)
	require.NoError(t, err)
	assert.NotEmpty(t, plan.Blockers)
	assert.Empty(t, plan.PlanToken)
}

func TestEdits_ApplyOnlyWhatWasPlanned(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	rename := func(title string) services.GameChange {
		return services.GameChange{Edits: []game.Edit{
			{Op: game.EditSet, Target: "bird", Fields: map[string]any{"title": title}},
		}}
	}
	plan, err := f.games.PlanUpdate(ctx, f.editor, f.questID, rename("Heron"), false)
	require.NoError(t, err)

	_, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, rename("Duck"), plan.PlanToken)
	require.ErrorIs(t, err, services.ErrPlanInvalid)

	_, err = f.games.PlanUpdate(ctx, f.editor, f.questID, services.GameChange{}, false)
	require.ErrorIs(t, err, services.ErrAPIOneChange)
	both := rename("Duck")
	both.Document = f.doc(t)
	_, err = f.games.PlanUpdate(ctx, f.editor, f.questID, both, false)
	require.ErrorIs(t, err, services.ErrAPIOneChange)
}

func TestEdits_WarnOnlyAboutWhatTheyAdd(t *testing.T) {
	f := setupPlan(t)
	label := func(target string) game.Edit {
		return game.Edit{Op: game.EditSet, Target: target, Fields: map[string]any{"finish_label": "Done"}}
	}
	first, _ := f.edit(t, label("bird"))
	require.NotEmpty(t, first.Warnings)

	second, _ := f.edit(t, game.Edit{Op: game.EditSet, Target: "bird", Fields: map[string]any{"title": "Heron"}})
	assert.Empty(t, second.Warnings, "it had that warning already")
}

func TestOutlineAndObjective(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()

	outline, err := f.games.GetOutline(ctx, f.editor, f.questID)
	require.NoError(t, err)
	require.Len(t, outline.Structure.Children, 1)
	view, err := f.games.GetObjective(ctx, f.editor, f.questID, outline.Structure.Children[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "Pick a bird", view.Objective.Title)
	_, err = f.games.GetObjective(ctx, f.editor, f.questID, "nope")
	require.ErrorIs(t, err, services.ErrAPIObjectiveNotFound)
}

func TestEdits_RemovingWhatOpensAnotherObjectiveIsABlocker(t *testing.T) {
	f := setupPlan(t)
	blockID, _ := f.doc(t).Structure.Children[0].Proof.Blocks[0]["id"].(string)
	f.edit(t,
		game.Edit{Op: game.EditSet, Target: blockID, Fields: map[string]any{"sets": "key"}},
		game.Edit{Op: game.EditAdd, After: "bird", Objective: map[string]any{
			"slug": "vault", "title": "Open the vault", "depends": []any{"key"},
			"proof": map[string]any{"blocks": []any{map[string]any{"type": "free_text", "prompt": "Inside?"}}},
		}},
	)

	for _, target := range []string{"bird", blockID} {
		plan, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID, services.GameChange{
			Edits: []game.Edit{{Op: game.EditRemove, Target: target}},
		}, false)
		require.NoError(t, err)
		assert.Contains(t, strings.Join(plan.Blockers, " "), "UNDEFINED_VAR", "nothing would ever open the vault")
		assert.Empty(t, plan.PlanToken)
	}
}
