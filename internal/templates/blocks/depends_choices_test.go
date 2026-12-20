package blocks_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nathanhollows/Rapua/v8/game"
	bTemplates "github.com/nathanhollows/Rapua/v8/internal/templates/blocks"
)

// Names are alphabetical, and one the lock can't use is blocked at the back
// with a tooltip saying why. One already ticked stays tickable, so it can be
// removed.
func TestDependsChoices_HoldsBackUnusableNames(t *testing.T) {
	var out strings.Builder
	unusable := map[string]string{"late": game.UnusableSetLater, "stuck": game.UnusableNeverSet}
	require.NoError(t, bTemplates.DependsChoices(
		[]string{"late", "stuck", "middle", "early"}, []string{"stuck"}, unusable,
	).Render(context.Background(), &out))
	html := out.String()

	assert.Contains(t, html, `name="depends" value="early" aria-label="early" class="btn btn-xs font-mono"`)
	assert.Contains(
		t,
		html,
		`name="depends" value="stuck" aria-label="stuck: does not work here. Only set behind this lock`,
	)
	assert.Contains(
		t,
		html,
		`<input type="checkbox" aria-label="late: unavailable. Only set once players have moved on from here`,
		"a disabled box can't take focus, so the reason is in its label",
	)
	assert.NotContains(t, html, `value="late"`, "a held-back name is never sent")
	order := []int{
		strings.Index(html, `aria-label="early"`), strings.Index(html, `aria-label="middle"`),
		strings.Index(html, `aria-label="stuck:`), strings.Index(html, `aria-label="late:`),
	}
	assert.IsIncreasing(t, order, "usable alphabetically, then ticked but unusable, then blocked")
}
