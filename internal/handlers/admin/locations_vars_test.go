package admin

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

// A variable is a row's own only while nothing else touches it: another row's
// lock, another row's block, or the quest's own pages.
func TestAttachBlockVars_MarksOnlyRowOwnVariablesLocal(t *testing.T) {
	gates := &templates.ObjectiveTreeNode{Objective: models.Objective{ID: "gates"}}
	lawn := &templates.ObjectiveTreeNode{Objective: models.Objective{ID: "lawn", Depends: game.DependsField{"key"}}}
	usage := map[string]services.VarUsage{
		"gates": {
			Sets:  []services.VarRef{{Vars: []string{"left", "right", "key", "note"}}},
			Gated: []services.VarRef{{Vars: []string{"left", "right"}}},
		},
		"quest": {Gated: []services.VarRef{{Vars: []string{"note"}}}},
	}

	attachBlockVars([]*templates.ObjectiveTreeNode{gates, lawn}, usage)

	assert.Equal(t, map[string]bool{"left": true, "right": true}, gates.LocalVars)
	assert.Empty(t, lawn.LocalVars)
}
