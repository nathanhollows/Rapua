package services_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// edit plans and applies edits, checking that apply did what the plan said.
func (f planFixture) edit(t *testing.T, edits ...game.Edit) (*services.Plan, *game.GameDoc) {
	t.Helper()
	ctx := context.Background()
	change := services.GameChange{Edits: edits}
	plan, err := f.games.PlanUpdate(ctx, f.editor, f.questID, change, services.PlanOptions{})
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

func TestEdits_ABlockMovedIntoANewObjectiveKeepsItsProgress(t *testing.T) {
	for _, list := range []string{"proof", "reveal"} {
		f := setupPlan(t)
		blockID, _ := f.doc(t).Structure.Children[0].Proof.Blocks[0]["id"].(string)
		f.played(t, blockID)

		plan, doc := f.edit(
			t,
			game.Edit{
				Op:        game.EditAdd,
				After:     "bird",
				Objective: map[string]any{"slug": "fern", "title": "Find a fern"},
			},
			game.Edit{Op: game.EditMove, Target: blockID, Into: "fern", List: list},
		)

		assert.Zero(t, plan.Damage.RunsWithProgressOnRemoved, list)
		fern := doc.Structure.Children[1]
		moved := slices.Concat(fern.Proof.Blocks, fern.Reveal.Blocks)
		require.Len(t, moved, 1, list)
		assert.Equal(t, blockID, moved[0]["id"], list)
		count, err := repositories.NewBlockStateRepository(f.dbc).CountRunsWithProgress(
			context.Background(), f.questID, []string{blockID})
		require.NoError(t, err)
		assert.Equal(t, 1, count, list)
	}
}

func TestEdits_SayWhichOneIsWrong(t *testing.T) {
	f := setupPlan(t)
	_, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID, services.GameChange{Edits: []game.Edit{
		{Op: game.EditSet, Target: "bird", Fields: map[string]any{"title": "Heron"}},
		{Op: game.EditRemove, Target: "heron"},
	}}, services.PlanOptions{})

	var invalid *services.InvalidDocumentError
	require.ErrorAs(t, err, &invalid)
	assert.Contains(t, invalid.Diagnostics[0], "edits[1]")
	assert.Equal(t, "Pick a bird", f.doc(t).Structure.Children[0].Title)
}

func TestEdits_LintStillBlocks(t *testing.T) {
	f := setupPlan(t)
	plan, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID, services.GameChange{Edits: []game.Edit{
		{Op: game.EditSet, Target: "bird", Fields: map[string]any{"slug": nil}},
	}}, services.PlanOptions{})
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
	plan, err := f.games.PlanUpdate(ctx, f.editor, f.questID, rename("Heron"), services.PlanOptions{})
	require.NoError(t, err)

	_, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, rename("Duck"), plan.PlanToken)
	require.ErrorIs(t, err, services.ErrPlanInvalid)

	_, err = f.games.PlanUpdate(ctx, f.editor, f.questID, services.GameChange{}, services.PlanOptions{})
	require.ErrorIs(t, err, services.ErrAPIOneChange)
	both := rename("Duck")
	both.Document = f.doc(t)
	_, err = f.games.PlanUpdate(ctx, f.editor, f.questID, both, services.PlanOptions{})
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
		}, services.PlanOptions{})
		require.NoError(t, err)
		assert.Contains(t, strings.Join(plan.Blockers, " "), "UNDEFINED_VAR", "nothing would ever open the vault")
		assert.Empty(t, plan.PlanToken)
	}
}

func TestPlanNote_ReachesHistory(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	change := services.GameChange{Edits: []game.Edit{
		{Op: game.EditSet, Target: "bird", Fields: map[string]any{"title": "Heron"}},
	}}
	plan, err := f.games.PlanUpdate(ctx, f.editor, f.questID, change, services.PlanOptions{
		Note: "  Renamed the bird,\n\tas <b>parrots</b> | are \u202e gone 👩\u200d👧 می\u200cروم",
	})
	require.NoError(t, err)
	applied, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, change, plan.PlanToken)
	require.NoError(t, err)

	var edit models.QuestEdit
	require.NoError(t, f.dbc.NewSelect().Model(&edit).Where("id = ?", applied.HistoryEntryID).Scan(ctx))
	assert.Equal(
		t,
		"Renamed the bird, as <b>parrots</b> | are gone 👩\u200d👧 می\u200cروم",
		edit.Note,
		"one line of plain text",
	)
}

func TestPlanNote_HasALimit(t *testing.T) {
	f := setupPlan(t)
	plan := func(length int) error {
		_, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID, services.GameChange{Edits: []game.Edit{
			{Op: game.EditSet, Target: "bird", Fields: map[string]any{"title": "Heron"}},
		}}, services.PlanOptions{Note: strings.Repeat("ā", length)})
		return err
	}
	require.NoError(t, plan(services.MaxPlanNote), "characters, not bytes")
	require.ErrorIs(t, plan(services.MaxPlanNote+1), services.ErrAPINoteTooLong)
}

func TestPlanNote_IsAskedForOnALargePlan(t *testing.T) {
	f := setupPlan(t)
	warnings := func(stops int, note string) string {
		var edits []game.Edit
		for i := range stops {
			edits = append(edits, game.Edit{Op: game.EditAdd, After: "bird", Objective: map[string]any{
				"slug": fmt.Sprintf("stop-%d", i), "title": fmt.Sprintf("Stop %d", i),
			}})
		}
		plan, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID,
			services.GameChange{Edits: edits}, services.PlanOptions{Note: note})
		require.NoError(t, err)
		return strings.Join(plan.Warnings, " ")
	}
	assert.Contains(t, warnings(6, ""), "has no note")
	assert.NotContains(t, warnings(6, "More stops"), "has no note")
	assert.NotContains(t, warnings(1, ""), "has no note")
}

func TestPlanNote_IsAskedForHoweverFewLinesSayIt(t *testing.T) {
	f := setupPlan(t)
	var edits []game.Edit
	for range 20 {
		edits = append(edits, game.Edit{
			Op: game.EditAdd, Into: "bird", List: "reveal", Block: map[string]any{"type": "text", "content": "Hi"},
		})
	}
	plan, err := f.games.PlanUpdate(context.Background(), f.editor, f.questID,
		services.GameChange{Edits: edits}, services.PlanOptions{Note: "\u200d"})
	require.NoError(t, err)
	assert.Less(t, len(plan.Changes), 5, "blocks alike share a line")
	assert.Contains(t, strings.Join(plan.Warnings, " "), "has no note", "nor does an invisible note count")
}

func TestApply_NamesWhatItAdded(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	text := func(content string) map[string]any { return map[string]any{"type": "text", "content": content} }
	before := f.doc(t)
	first, _ := before.Structure.Children[0].Proof.Blocks[0]["id"].(string)
	change := services.GameChange{Edits: []game.Edit{
		{Op: game.EditAdd, After: first, Blocks: []map[string]any{text("One"), text("Two"), text("Three")}},
		{Op: game.EditAdd, After: "bird", Objectives: []map[string]any{
			{"slug": "nest", "title": "Nest"}, {"slug": "egg", "title": "Egg"},
		}},
	}}
	plan, err := f.games.PlanUpdate(ctx, f.editor, f.questID, change, services.PlanOptions{})
	require.NoError(t, err)
	require.Empty(t, plan.Blockers)
	applied, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, change, plan.PlanToken)
	require.NoError(t, err)

	after := f.doc(t)
	proof := after.Structure.Children[0].Proof.Blocks
	require.Len(t, applied.Added, 5)
	for i, content := range []string{"One", "Two", "Three"} {
		assert.Equal(t, content, proof[i+1]["content"], "a list keeps its order")
		assert.Equal(t, services.AddedItem{
			ID: proof[i+1]["id"].(string), Type: "text", In: "bird", List: "proof",
		}, applied.Added[i])
	}
	for i, slug := range []string{"nest", "egg"} {
		assert.Equal(t, slug, after.Structure.Children[i+1].Slug)
		assert.Equal(t, after.Structure.Children[i+1].ID, applied.Added[i+3].ID)
	}

	outline, err := f.games.GetOutline(ctx, f.editor, f.questID)
	require.NoError(t, err)
	assert.Equal(t, "Two", outline.Structure.Children[0].Proof[2].Text)
}

func TestDuplicateGame_CopiesWithinTheTokensReach(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	maker := func(quests []string, scopes ...string) services.Principal {
		return f.principal(t, services.NewAPIToken{
			Name: "Maker", Scopes: scopes, AllQuests: quests == nil, QuestIDs: quests,
		})
	}

	p := maker([]string{f.questID}, models.ScopeGamesCreate, models.ScopeGamesRead)
	created, err := f.games.DuplicateGame(ctx, p, f.questID, " Trial ")
	require.NoError(t, err)
	assert.Empty(t, created.Warnings)
	assert.Equal(t, "Trial", created.Name)
	copied, err := f.games.GetGame(ctx, p, created.ID)
	require.NoError(t, err, "a token with selected games reaches the copy it made")
	assert.Equal(t, "bird", copied.Structure.Children[0].Slug)

	_, err = f.games.DuplicateGame(ctx, p, f.quests[0], "Other")
	require.ErrorIs(t, err, services.ErrAPIGameScope)
	_, err = f.games.DuplicateGame(ctx, p, f.questID, " ")
	require.ErrorIs(t, err, services.ErrAPINameRequired)
	_, err = f.games.DuplicateGame(ctx, f.editor, f.questID, "Trial")
	require.ErrorIs(t, err, services.ErrAPIScope)

	template, err := f.games.SaveAsTemplate(ctx, maker(nil, models.ScopeTemplatesCreate), f.questID, "Template")
	require.NoError(t, err)
	_, err = f.games.DuplicateGame(ctx, p, template.ID, "From template")
	require.ErrorIs(t, err, services.ErrAPIScope)
	_, err = f.games.DuplicateGame(
		ctx, maker(nil, models.ScopeGamesCreate, models.ScopeTemplatesRead), template.ID, "From template")
	require.NoError(t, err)
}

func TestListGames_TellsGamesOfOneNameApart(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i, run := range []struct {
		started, finished bool
		active            time.Duration
	}{{}, {started: true, active: 2 * time.Minute}, {started: true, active: 3 * time.Hour}, {started: true, finished: true}} {
		code := fmt.Sprintf("RUN%d", i)
		_, err := f.dbc.NewInsert().Model(&models.Run{
			ID: code, Code: code, QuestID: f.questID, HasStarted: run.started,
		}).Exec(ctx)
		require.NoError(t, err)
		if !run.started {
			continue
		}
		kind := models.EventRunStarted
		if run.finished {
			kind = models.EventRunCompleted
		}
		_, err = f.dbc.NewInsert().Model(&models.RunEvent{
			RunCode: code, QuestID: f.questID, Type: kind, CreatedAt: now.Add(-run.active),
		}).Exec(ctx)
		require.NoError(t, err)
	}

	games, err := f.games.ListGames(ctx, f.editor)
	require.NoError(t, err)
	for _, listed := range games {
		require.NotNil(t, listed.LastEdited)
		assert.WithinDuration(t, now, *listed.LastEdited, time.Minute)
		if listed.ID == f.questID {
			assert.Equal(t, models.RunTally{Total: 4, Started: 3, PlayingNow: 1}, *listed.Runs)
		} else {
			assert.Equal(t, models.RunTally{}, *listed.Runs)
		}
	}
}
