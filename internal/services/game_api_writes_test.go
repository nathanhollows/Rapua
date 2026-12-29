package services_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type planFixture struct {
	apiTokenFixture
	questID string
	editor  services.Principal
}

// setupPlan makes a game with one objective and a token that may change it.
func setupPlan(t *testing.T) planFixture {
	t.Helper()
	f := setupAPITokens(t)
	questID := f.importDoc(t, docWithObjective("bird", "Pick a bird"))
	editor := f.principal(t, services.NewAPIToken{
		Name: "Claude", Scopes: []string{models.ScopeGamesRead, models.ScopeGamesUpdate}, AllQuests: true,
	})
	return planFixture{apiTokenFixture: f, questID: questID, editor: editor}
}

func (f planFixture) doc(t *testing.T) *game.GameDoc {
	t.Helper()
	doc, err := f.games.GetGame(context.Background(), f.editor, f.questID)
	require.NoError(t, err)
	return doc
}

func (f planFixture) plan(t *testing.T, doc *game.GameDoc) *services.Plan {
	t.Helper()
	plan, err := f.games.PlanUpdate(
		context.Background(),
		f.editor,
		f.questID,
		services.GameChange{Document: doc},
		services.PlanOptions{},
	)
	require.NoError(t, err)
	return plan
}

// played gives a team progress on a block.
func (f planFixture) played(t *testing.T, blockID string) {
	t.Helper()
	ctx := context.Background()
	run := &models.Run{ID: gofakeit.UUID(), Code: gofakeit.LetterN(4), Name: "Team", QuestID: f.questID}
	_, err := f.dbc.NewInsert().Model(run).Exec(ctx)
	require.NoError(t, err)
	_, err = f.dbc.NewInsert().Model(&models.RunBlockState{
		RunCode: run.Code, BlockID: blockID, QuestID: f.questID, IsComplete: true,
	}).Exec(ctx)
	require.NoError(t, err)
}

func TestPlan_ARenameIsPlannedAndApplied(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"

	plan := f.plan(t, doc)

	assert.Empty(t, plan.Blockers)
	assert.Equal(t, "1 objective edited", plan.Summary)
	assert.Equal(t, []string{"Renamed “Pick a bird” to “Pick a heron”"}, plan.Changes)
	require.NotEmpty(t, plan.PlanToken)

	applied, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.NoError(t, err)
	assert.NotZero(t, applied.HistoryEntryID)
	assert.Equal(t, plan.Changes, applied.Changes, "what was planned is what was done")
	assert.Equal(t, "Pick a heron", f.doc(t).Structure.Children[0].Title)
}

func TestPlan_AddsAndRemovesAsTheImportDoes(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children = []game.ObjectiveDoc{docWithObjective("fish", "Find a fish").Structure.Children[0]}

	plan := f.plan(t, doc)
	require.NotEmpty(t, plan.PlanToken, plan.Blockers)
	applied, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.NoError(t, err)

	assert.Equal(t, plan.Summary, applied.Summary)
	assert.Len(t, applied.Changes, len(plan.Changes))
}

func TestPlan_LeavingOutAFlagIsNotAChange(t *testing.T) {
	f := setupPlan(t)
	doc := f.doc(t)
	doc.Structure.Children[0].Description = nil
	doc.Structure.Children[0].Draft = nil

	plan := f.plan(t, doc)

	assert.Equal(t, "Nothing would change.", plan.Summary)
	assert.Empty(t, plan.PlanToken, "there is nothing to apply")
}

func TestPlan_ObjectivesMustKeepTheirIDs(t *testing.T) {
	f := setupPlan(t)

	noID := f.doc(t)
	noID.Structure.Children[0].ID = ""
	plan := f.plan(t, noID)
	require.Len(t, plan.Blockers, 1)
	assert.Contains(t, plan.Blockers[0], "Include the id from get_game")
	assert.Empty(t, plan.PlanToken)

	unknown := f.doc(t)
	unknown.Structure.Children[0].ID = gofakeit.UUID()
	plan = f.plan(t, unknown)
	require.Len(t, plan.Blockers, 1)
	assert.Contains(t, plan.Blockers[0], "which this game does not have")
}

func TestPlan_ANewObjectiveIsAddedWithoutAnID(t *testing.T) {
	f := setupPlan(t)
	doc := f.doc(t)
	doc.Structure.Children = append(
		doc.Structure.Children,
		docWithObjective("fish", "Find a fish").Structure.Children[0],
	)

	plan := f.plan(t, doc)

	assert.Empty(t, plan.Blockers)
	assert.Equal(t, "1 objective added", plan.Summary, "its blocks come with it")
}

// droppedIDWarnings leaves out the lint warnings every fixture game has.
func droppedIDWarnings(plan *services.Plan) []string {
	var found []string
	for _, warning := range plan.Warnings {
		if strings.Contains(warning, "keep its id from get_game") {
			found = append(found, warning)
		}
	}
	return found
}

func TestPlan_ADroppedBlockIDWarnsAndCountsTheProgressLost(t *testing.T) {
	f := setupPlan(t)
	doc := f.doc(t)
	proof := doc.Structure.Children[0].Proof.Blocks[0]
	blockID, _ := proof["id"].(string)
	f.played(t, blockID)
	delete(proof, "id")

	plan := f.plan(t, doc)

	assert.Empty(t, plan.Blockers)
	assert.Len(t, droppedIDWarnings(plan), 1)
	assert.Equal(t, models.RunTally{Total: 1}, plan.Damage.Runs)
	assert.Equal(t, 1, plan.Damage.RunsWithProgressOnRemoved)
}

func TestPlan_ANewBlockOfAnotherTypeDoesNotWarn(t *testing.T) {
	f := setupPlan(t)
	doc := f.doc(t)
	reveal := &doc.Structure.Children[0].Reveal
	reveal.Blocks = append(reveal.Blocks, game.BlockDoc{"type": "free_text", "prompt": "Anything else?"})

	plan := f.plan(t, doc)

	assert.Empty(t, droppedIDWarnings(plan))
	assert.Equal(t, "1 block added", plan.Summary)
}

func TestApply_RefusesAPlanForSomethingElse(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	plan := f.plan(t, doc)

	altered := f.doc(t)
	altered.Structure.Children[0].Title = "Pick a crow"
	_, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: altered}, plan.PlanToken)
	require.ErrorIs(t, err, services.ErrPlanInvalid, "another document")

	other := f.principal(t, services.NewAPIToken{
		Name: "Other", Scopes: []string{models.ScopeGamesRead, models.ScopeGamesUpdate}, AllQuests: true,
	})
	_, err = f.games.ApplyUpdate(ctx, other, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.ErrorIs(t, err, services.ErrPlanInvalid, "another token")
}

func TestApply_AnEditSincePlanningMakesItStale(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	plan := f.plan(t, doc)

	_, err := f.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("name = ?", "Renamed meanwhile").Where("id = ?", f.questID).Exec(ctx)
	require.NoError(t, err)

	_, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.ErrorIs(t, err, services.ErrPlanStale)
}

func TestApply_PlayIsNotAChangeToTheGame(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	plan := f.plan(t, doc)

	blockID, _ := doc.Structure.Children[0].Proof.Blocks[0]["id"].(string)
	f.played(t, blockID)

	_, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.NoError(t, err)
}

// start makes the game run, as of an hour ago.
func (f planFixture) start(t *testing.T) {
	t.Helper()
	_, err := f.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("start_time = ?", bun.NullTime{Time: time.Now().UTC().Add(-time.Hour)}).
		Where("id = ?", f.questID).Exec(context.Background())
	require.NoError(t, err)
}

func TestPlan_ARunningGameHoldsChangesUntilPublished(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	f.editor = f.principal(t, services.NewAPIToken{
		Name:      "Claude",
		Scopes:    []string{models.ScopeGamesRead, models.ScopeGamesUpdate, models.ScopeGamesUpdateLive},
		AllQuests: true,
	})
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"

	quiet := f.plan(t, doc)
	f.start(t)

	applied, err := f.games.ApplyUpdate(
		ctx, f.editor, f.questID, services.GameChange{Document: doc}, quiet.PlanToken,
	)
	require.NoError(t, err)
	assert.False(t, applied.Published, "it was not asked to reach teams")

	// What is waiting may be a person's, so allow_live will not take it along.
	doc = f.doc(t)
	doc.Structure.Children[0].Title = "Pick an egret"
	ask := services.PlanOptions{AllowLive: true}
	blocked, err := f.games.PlanUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, ask)
	require.NoError(t, err)
	require.Len(t, blocked.Blockers, 1)
	assert.Empty(t, blocked.PlanToken)

	waiting, err := f.games.GetUnpublished(ctx, f.editor, f.questID)
	require.NoError(t, err)
	require.NotEmpty(t, waiting.Changes)
	require.ErrorIs(t, f.games.Publish(ctx, f.editor, f.questID, "stale", ""), services.ErrChangedSince)
	require.NoError(t, f.games.Publish(ctx, f.editor, f.questID, waiting.Seen, "Typo"))

	asked, err := f.games.PlanUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, ask)
	require.NoError(t, err)
	assert.Empty(t, asked.Blockers)
	applied, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, asked.PlanToken)
	require.NoError(t, err)
	assert.True(t, applied.Published)
}

func TestApply_AskingIsNotEnoughToChangeARunningGame(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	asked, err := f.games.PlanUpdate(
		ctx,
		f.editor,
		f.questID,
		services.GameChange{Document: doc},
		services.PlanOptions{AllowLive: true},
	)
	require.NoError(t, err)
	require.NotEmpty(t, asked.PlanToken)

	f.start(t)

	_, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, asked.PlanToken)
	require.ErrorIs(t, err, services.ErrAPILiveScope, "it started after the plan")
	_, err = f.games.PlanUpdate(
		ctx,
		f.editor,
		f.questID,
		services.GameChange{Document: doc},
		services.PlanOptions{AllowLive: true},
	)
	require.ErrorIs(t, err, services.ErrAPILiveScope)
	assert.Equal(t, "Pick a bird", f.doc(t).Structure.Children[0].Title)
}

// Every action is tried with every permission alone, so a permission that
// grows a second use, or an action that needs two, fails here.
func TestScopes_EachAllowsOneThing(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	running := planFixture{
		apiTokenFixture: f.apiTokenFixture,
		questID:         f.importDoc(t, docWithObjective("bird", "Pick a bird")), editor: f.editor,
	}
	runningDoc := running.doc(t)
	runningDoc.Structure.Children[0].Title = "Pick a heron"
	running.start(t)
	templateID := f.importGame(t, "Template")
	_, err := f.dbc.NewUpdate().Model((*models.Quest)(nil)).
		Set("is_template = ?", true).Where("id = ?", templateID).Exec(ctx)
	require.NoError(t, err)

	lists := func(p services.Principal, template bool) error {
		games, listErr := f.games.ListGames(ctx, p)
		for _, listed := range games {
			if listed.Template == template {
				return nil
			}
		}
		return errors.Join(listErr, errors.New("none listed"))
	}
	change := func(p services.Principal, questID string, doc *game.GameDoc) error {
		plan, planErr := f.games.PlanUpdate(
			ctx,
			p,
			questID,
			services.GameChange{Document: doc},
			services.PlanOptions{AllowLive: true},
		)
		if planErr != nil {
			return planErr
		}
		_, planErr = f.games.ApplyUpdate(ctx, p, questID, services.GameChange{Document: doc}, plan.PlanToken)
		return planErr
	}
	actions := []struct {
		name, scope string
		try         func(p services.Principal) error
	}{
		{"list games", models.ScopeGamesRead, func(p services.Principal) error { return lists(p, false) }},
		{"read a game", models.ScopeGamesRead, func(p services.Principal) error {
			_, err := f.games.GetGame(ctx, p, f.questID)
			return err
		}},
		{"lint a game", models.ScopeGamesRead, func(p services.Principal) error {
			_, err := f.games.LintGame(ctx, p, f.questID)
			return err
		}},
		{"create a game", models.ScopeGamesCreate, func(p services.Principal) error {
			_, err := f.games.CreateGame(ctx, p, minimalValidDoc("New"))
			return err
		}},
		{"change a game", models.ScopeGamesUpdate, func(p services.Principal) error {
			return change(p, f.questID, doc)
		}},
		{"change a running game", models.ScopeGamesUpdateLive, func(p services.Principal) error {
			return change(p, running.questID, runningDoc)
		}},
		{"list templates", models.ScopeTemplatesRead, func(p services.Principal) error { return lists(p, true) }},
		{"read a template", models.ScopeTemplatesRead, func(p services.Principal) error {
			_, err := f.games.GetGame(ctx, p, templateID)
			return err
		}},
		{"save a template", models.ScopeTemplatesCreate, func(p services.Principal) error {
			_, err := f.games.SaveAsTemplate(ctx, p, f.questID, "Copy")
			return err
		}},
	}
	for _, scope := range models.APITokenScopes() {
		p := f.principal(t, services.NewAPIToken{Name: scope, Scopes: []string{scope}, AllQuests: true})
		for _, action := range actions {
			err := action.try(p)
			if action.scope == scope {
				require.NoError(t, err, "%s should allow: %s", scope, action.name)
			} else {
				require.Error(t, err, "%s should not allow: %s", scope, action.name)
			}
		}
	}
}

func TestPlan_NeedsTheUpdatePermission(t *testing.T) {
	f := setupPlan(t)
	reader := f.principal(
		t,
		services.NewAPIToken{Name: "Reader", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)

	_, err := f.games.PlanUpdate(
		context.Background(),
		reader,
		f.questID,
		services.GameChange{Document: f.doc(t)},
		services.PlanOptions{},
	)

	require.ErrorIs(t, err, services.ErrAPIScope)
}

func TestCreateGame_JoinsANarrowTokensGames(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	p := f.principal(t, services.NewAPIToken{
		Name:     "Maker",
		Scopes:   []string{models.ScopeGamesRead, models.ScopeGamesCreate},
		QuestIDs: []string{f.quests[0]},
	})

	created, err := f.games.CreateGame(ctx, p, docWithObjective("bird", "Pick a bird"))
	require.NoError(t, err)

	_, err = f.games.GetGame(ctx, p, created.ID)
	require.NoError(t, err, "a game the token made is one it can reach")

	reader := f.principal(
		t,
		services.NewAPIToken{Name: "Reader", Scopes: []string{models.ScopeGamesRead}, AllQuests: true},
	)
	_, err = f.games.CreateGame(ctx, reader, minimalValidDoc("Nope"))
	require.ErrorIs(t, err, services.ErrAPIScope)
}

func TestSaveAsTemplate(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	p := f.principal(t, services.NewAPIToken{
		Name:      "Saver",
		Scopes:    []string{models.ScopeTemplatesCreate, models.ScopeTemplatesRead},
		AllQuests: true,
	})

	_, err := f.games.SaveAsTemplate(ctx, p, f.questID, "  ")
	require.ErrorIs(t, err, services.ErrAPINameRequired)

	template, err := f.games.SaveAsTemplate(ctx, p, f.questID, "Bird walk")
	require.NoError(t, err)
	assert.True(t, template.Template)

	doc, err := f.games.GetGame(ctx, p, template.ID)
	require.NoError(t, err)
	assert.Len(t, doc.Structure.Children, 1)

	_, err = f.games.PlanUpdate(ctx, f.editor, template.ID, services.GameChange{Document: doc}, services.PlanOptions{})
	require.ErrorIs(t, err, services.ErrAPITemplate, "the API never changes a template")
}

func TestPlan_ABlockThatCannotLoadIsABlocker(t *testing.T) {
	f := setupPlan(t)

	edited := f.doc(t)
	edited.Structure.Children[0].Proof.Blocks[0]["prompt"] = 42
	plan := f.plan(t, edited)
	require.Len(t, plan.Blockers, 1)
	assert.Contains(t, plan.Blockers[0], "structure.children[0].proof.blocks[0]")
	assert.Empty(t, plan.PlanToken)

	added := f.doc(t)
	reveal := &added.Structure.Children[0].Reveal
	reveal.Blocks = append(reveal.Blocks, game.BlockDoc{"type": "free_text", "prompt": 42})
	plan = f.plan(t, added)
	require.Len(t, plan.Blockers, 1)
	assert.Contains(t, plan.Blockers[0], "structure.children[0].reveal.blocks[1]")
}

func TestPlan_ABlockKeepsItsType(t *testing.T) {
	f := setupPlan(t)
	doc := f.doc(t)
	doc.Structure.Children[0].Proof.Blocks[0]["type"] = "photo"

	plan := f.plan(t, doc)

	require.Len(t, plan.Blockers, 1)
	assert.Contains(t, plan.Blockers[0], "Leave the id off")
}

func TestApply_NewItemsInAnExistingBlockGetIDs(t *testing.T) {
	f := setupAPITokens(t)
	ctx := context.Background()
	source := docWithObjective("bird", "Pick a bird")
	source.Structure.Children[0].Proof.Blocks = []game.BlockDoc{
		{"type": "checklist", "items": []any{map[string]any{"description": "Binoculars"}}},
	}
	pf := planFixture{apiTokenFixture: f, questID: f.importDoc(t, source), editor: f.principal(t, services.NewAPIToken{
		Name: "Claude", Scopes: []string{models.ScopeGamesRead, models.ScopeGamesUpdate}, AllQuests: true,
	})}

	doc := pf.doc(t)
	block := doc.Structure.Children[0].Proof.Blocks[0]
	items, _ := block["items"].([]any)
	require.Len(t, items, 1)
	block["items"] = append(items, map[string]any{"description": "Notebook"})
	plan := pf.plan(t, doc)
	require.NotEmpty(t, plan.PlanToken, plan.Blockers)
	_, err := f.games.ApplyUpdate(ctx, pf.editor, pf.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.NoError(t, err)

	saved, _ := pf.doc(t).Structure.Children[0].Proof.Blocks[0]["items"].([]any)
	require.Len(t, saved, 2)
	for _, item := range saved {
		fields, _ := item.(map[string]any)
		assert.NotEmpty(t, fields["id"], "items sharing an empty id collapse into one when played")
	}
}

// An old row can hold data its block no longer parses. It must not stop work elsewhere.
func TestPlan_AnUntouchedMalformedBlockIsLeftAlone(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	blockID, _ := f.doc(t).Structure.Children[0].Proof.Blocks[0]["id"].(string)
	_, err := f.dbc.NewUpdate().Model((*models.Block)(nil)).
		Set("data = ?", `{"prompt": 42}`).Where("id = ?", blockID).Exec(ctx)
	require.NoError(t, err)

	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	plan := f.plan(t, doc)
	require.NotEmpty(t, plan.PlanToken, plan.Blockers)
	assert.Equal(t, "1 objective edited", plan.Summary)
	_, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.NoError(t, err)
}

// brokenHistory fails as a database missing a migration does.
type brokenHistory struct{ services.GameAPIHistory }

func (brokenHistory) RecordCreated(context.Context, string, string, string) error {
	return errors.New("no such column: via")
}

// hangsUp is an importer whose caller disconnects once the game is saved.
type hangsUp struct {
	services.GameAPIImporter

	cancel context.CancelFunc
}

func (h hangsUp) ImportCreate(
	ctx context.Context, userID string, doc *game.GameDoc,
) (*services.ImportResult, error) {
	result, err := h.GameAPIImporter.ImportCreate(ctx, userID, doc)
	h.cancel()
	return result, err
}

func TestCreateGame_AGameThatExistsIsReported(t *testing.T) {
	f := setupAPITokens(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := f.principal(t, services.NewAPIToken{
		Name:     "Maker",
		Scopes:   []string{models.ScopeGamesRead, models.ScopeGamesCreate},
		QuestIDs: []string{f.quests[0]},
	})
	games := newGameAPIServiceWith(f.dbc, f.svc, func(deps *services.GameAPIDeps) {
		deps.History = brokenHistory{deps.History}
		deps.Importer = hangsUp{GameAPIImporter: deps.Importer, cancel: cancel}
	})

	created, err := games.CreateGame(ctx, p, docWithObjective("bird", "Pick a bird"))

	require.NoError(t, err, "an error would make the caller create it again")
	assert.Contains(t, strings.Join(created.Warnings, " "), "History could not be started")
	_, err = games.GetGame(context.Background(), p, created.ID)
	require.NoError(t, err, "the token is given its game though the caller has gone")
}

func TestCreateGame_SaysWhichBlockCannotLoad(t *testing.T) {
	f := setupAPITokens(t)
	p := f.principal(t, services.NewAPIToken{
		Name: "Maker", Scopes: []string{models.ScopeGamesRead, models.ScopeGamesCreate}, AllQuests: true,
	})
	doc := docWithObjective("bird", "Pick a bird")
	doc.Structure.Children[0].Proof.Blocks[0]["prompt"] = 42

	_, err := f.games.CreateGame(context.Background(), p, doc)

	var invalid *services.InvalidDocumentError
	require.ErrorAs(t, err, &invalid)
	assert.Contains(t, invalid.Diagnostics[0], "structure.children[0].proof.blocks[0]")
}

func TestDecodeGameDoc_RefusesAFieldItWouldDrop(t *testing.T) {
	_, err := services.DecodeGameDoc([]byte(`{"rapua": "v8", "structure": {"children": [{"dependz": ["key"]}]}}`))

	var invalid *services.InvalidDocumentError
	require.ErrorAs(t, err, &invalid)
	assert.Contains(t, invalid.Diagnostics[0], "structure.children[0].dependz")
}

func TestApply_AnUndoneChangeIsNotAppliedAgain(t *testing.T) {
	f := setupPlan(t)
	ctx := context.Background()
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	plan := f.plan(t, doc)
	applied, err := f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.NoError(t, err)

	var log *history.Service
	newGameAPIServiceWith(f.dbc, f.svc, func(deps *services.GameAPIDeps) {
		log, _ = deps.History.(*history.Service)
	})
	_, err = log.Undo(ctx, f.questID, f.userID, applied.HistoryEntryID)
	require.NoError(t, err)
	require.Equal(t, "Pick a bird", f.doc(t).Structure.Children[0].Title)

	_, err = f.games.ApplyUpdate(ctx, f.editor, f.questID, services.GameChange{Document: doc}, plan.PlanToken)
	require.ErrorIs(t, err, services.ErrPlanStale, "the content matches the plan again, but a person undid it")
	assert.Equal(t, "Pick a bird", f.doc(t).Structure.Children[0].Title)
}

// forgetful writes nothing down, as a database that fills up mid-apply would.
type forgetful struct{ services.GameAPIHistory }

func (forgetful) RecordAs(context.Context, string, string, string, string) (*models.QuestEdit, error) {
	return nil, errors.New("database or disk is full")
}

func TestApply_AChangeThatWasMadeIsReported(t *testing.T) {
	f := setupPlan(t)
	games := newGameAPIServiceWith(f.dbc, f.svc, func(deps *services.GameAPIDeps) {
		deps.History = forgetful{deps.History}
	})
	doc := f.doc(t)
	doc.Structure.Children[0].Title = "Pick a heron"
	plan := f.plan(t, doc)

	applied, err := games.ApplyUpdate(
		context.Background(),
		f.editor,
		f.questID,
		services.GameChange{Document: doc},
		plan.PlanToken,
	)

	require.NoError(t, err, "an error would make the caller retry a change that was made")
	assert.Zero(t, applied.HistoryEntryID)
	assert.Equal(t, plan.Changes, applied.Changes)
	assert.Contains(t, applied.Warning, "could not be recorded")
	assert.Equal(t, "Pick a heron", f.doc(t).Structure.Children[0].Title)
}
