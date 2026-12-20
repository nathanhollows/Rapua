package admin

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

// The index covers every owner: rows' locks, rows' blocks and the quest's own
// pages, which carry no title.
func TestAttachBlockVars_IndexesEveryOwner(t *testing.T) {
	gates := &templates.ObjectiveTreeNode{Objective: models.Objective{ID: "gates", Title: "Gates"}}
	lawn := &templates.ObjectiveTreeNode{Objective: models.Objective{ID: "lawn", Depends: game.DependsField{"key"}}}
	usage := map[string]services.VarUsage{
		"gates": {
			Sets:  []services.VarRef{{Vars: []string{"left", "key"}}},
			Gated: []services.VarRef{{Vars: []string{"left"}}},
		},
		"quest": {Gated: []services.VarRef{{Vars: []string{"key"}}}},
	}

	attachBlockVars([]*templates.ObjectiveTreeNode{gates, lawn}, usage)

	index := gates.Vars
	assert.Same(t, index, lawn.Vars, "every row shares one index")
	assert.Equal(t, []string{"gates"}, index.SetBy["key"])
	assert.Equal(t, []string{"lawn", "quest"}, index.WaitedBy["key"])
	assert.Equal(t, []string{"gates"}, index.WaitedBy["left"])
	assert.Equal(t, "Gates", index.Titles["gates"])
	assert.NotContains(t, index.Titles, "quest")
}
