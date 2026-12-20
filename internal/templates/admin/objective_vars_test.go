package templates

import (
	"strings"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A row's own lock is a pill of its own, ahead of the one for what its blocks
// wait for and set.
func TestObjectiveTree_SplitsTheLockFromWhatTheRowHolds(t *testing.T) {
	gated := &ObjectiveTreeNode{
		Objective: models.Objective{ID: "door", Slug: "door", Title: "Door", Depends: game.DependsField{"key", "lamp"}},
		BlockVars: services.VarUsage{
			Gated: []services.VarRef{{BlockName: "Text", Vars: []string{"met_guide"}}},
			Sets:  []services.VarRef{{BlockName: "Choice", Vars: []string{"left", "right"}}},
		},
	}
	html := renderRow(t, gated)
	lock := strings.Index(html, `<span class="sr-only">Hidden until</span>`)
	title := strings.Index(html, ">Door</a>")
	rest := strings.Index(html, `<span class="sr-only">Content hidden until</span>`)
	require.NotEqual(t, -1, lock)
	require.NotEqual(t, -1, rest)
	assert.Less(t, title, lock, "both follow the title")
	assert.Less(t, lock, rest, "the lock comes first")
	assert.Contains(t, html, `data-var="left" data-role="sets"`)

	plain := renderRow(t, &ObjectiveTreeNode{Objective: models.Objective{ID: "hall", Slug: "hall", Title: "Hall"}})
	assert.NotContains(t, plain, "objective-vars")
}

// A chip carries its variable and which end of the link it is, for matching
// pills, and says where the other end is. A variable nothing sets turns the
// mark amber.
func TestObjectiveTree_ChipsNameTheOtherEnd(t *testing.T) {
	index := &VarIndex{
		SetBy:    map[string][]string{"kept": {"gates"}, "cut": {"gates"}, "searched": {"flowers"}},
		WaitedBy: map[string][]string{"kept": {"gates"}, "cut": {"gates"}, "searched": {"gates", "guy"}},
		Titles:   map[string]string{"gates": "Gates", "flowers": "Flowers", "guy": "Right, this guy"},
	}
	node := &ObjectiveTreeNode{
		Objective: models.Objective{ID: "gates", Slug: "gates", Title: "Gates"},
		BlockVars: services.VarUsage{
			Sets: []services.VarRef{{BlockName: "Choice", Vars: []string{"kept", "cut"}}},
			Gated: []services.VarRef{
				{BlockName: "Text", Vars: []string{"kept"}},
				{BlockName: "Text", Vars: []string{"cut"}},
				{BlockName: "Image", Vars: []string{"searched"}},
				{BlockName: "Video", Vars: []string{"lost"}},
			},
		},
		Vars: index,
	}
	html := renderRow(t, node)

	assert.Contains(t, html, `data-var="kept" data-role="waits" title="Set by this page.">kept</span>`)
	assert.Contains(t, html, `data-var="kept" data-role="sets" title="Used by this page.">kept</span>`)
	assert.Contains(t, html, `data-var="searched" data-role="waits" title="Set by Flowers.">searched</span>`)
	assert.Contains(
		t,
		html,
		`class="var-chip var-chip-warn" data-var="lost" data-role="waits" title="Nothing in the quest sets this.">lost</span>`,
	)
	assert.Contains(t, html, "var-tone-warn")
}
