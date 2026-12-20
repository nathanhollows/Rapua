package templates

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

// An objective's own gate is named on the row; what its blocks set or wait on
// is an icon. Each tooltip says in a sentence what the mark means for a team,
// naming the block and the variable, and what the hover outlines.
func TestObjectiveTree_BadgesVariables(t *testing.T) {
	gated := &ObjectiveTreeNode{
		Objective: models.Objective{ID: "door", Slug: "door", Title: "Door", Depends: game.DependsField{"key", "lamp"}},
		BlockVars: services.VarUsage{
			Gated: []services.VarRef{{BlockName: "Text", Vars: []string{"met_guide"}}},
			Sets: []services.VarRef{
				{BlockName: "Quiz", Vars: []string{"door_open"}},
				{BlockName: "Choice", Vars: []string{"left", "right"}},
			},
		},
	}
	html := renderRow(t, gated)
	mono := func(name string) string { return `<span class="font-mono">` + name + `</span>` }
	assert.Contains(t, html, "key, lamp")
	assert.Contains(t, html, "Teams can&#39;t start this until "+mono("key")+" and "+mono("lamp")+" are both set.")
	assert.Contains(t, html, "The Text block stays hidden until "+mono("met_guide")+" is set.")
	assert.Contains(t, html, "Completing the Quiz block sets "+mono("door_open")+".")
	assert.Contains(t, html,
		"The Choice block sets "+mono("left")+" or "+mono("right")+", whichever option the team picks.")
	assert.Contains(t, html, "Rows with a block that sets them are outlined.")
	assert.Contains(t, html, "Rows with a block that sets it are outlined.")
	assert.Contains(t, html, "Rows waiting on them are outlined.")

	plain := renderRow(t, &ObjectiveTreeNode{Objective: models.Objective{ID: "hall", Slug: "hall", Title: "Hall"}})
	assert.NotContains(t, plain, "can&#39;t start this")
	assert.NotContains(t, plain, "stays hidden")
	assert.NotContains(t, plain, "Sets a variable")
}

// A choice that reveals content on its own page names nothing another row could
// match, so its variables fold into one mark rather than repeating under the
// key and the hidden page. A variable another row uses keeps its name.
func TestObjectiveTree_FoldsRowOnlyVariablesIntoReveals(t *testing.T) {
	node := &ObjectiveTreeNode{
		Objective: models.Objective{ID: "gates", Slug: "gates", Title: "Gates"},
		BlockVars: services.VarUsage{
			Sets: []services.VarRef{
				{BlockName: "Choice", Vars: []string{"found", "missing"}},
				{BlockName: "Quiz", Vars: []string{"searched"}},
			},
			Gated: []services.VarRef{
				{BlockName: "Text", Vars: []string{"found"}},
				{BlockName: "Image", Vars: []string{"missing"}},
			},
		},
		LocalVars: map[string]bool{"found": true, "missing": true},
	}
	html := renderRow(t, node)

	assert.Contains(t, html, "Reveals here")
	assert.Contains(t, html, "The Text block stays hidden until <span class=\"font-mono\">found</span> is set.")
	assert.Contains(t, html, `data-var-key="searched"`, "the linked key keeps its name")
	assert.NotContains(t, html, "found, missing", "the row-only names are not listed at rest")
	assert.NotContains(t, html, "Hidden content", "every hidden block is revealed by the row itself")
}

// A key nothing waits on yet is still a key: folding it away would hide the
// variable an author is about to lock something on.
func TestObjectiveTree_AnUnusedKeyIsNotAReveal(t *testing.T) {
	node := &ObjectiveTreeNode{
		Objective: models.Objective{ID: "pier", Slug: "pier", Title: "Pier"},
		BlockVars: services.VarUsage{Sets: []services.VarRef{{BlockName: "Quiz", Vars: []string{"done"}}}},
		LocalVars: map[string]bool{"done": true},
	}
	html := renderRow(t, node)

	assert.NotContains(t, html, "Reveals here")
	assert.Contains(t, html, `data-var-key="done"`)
}
