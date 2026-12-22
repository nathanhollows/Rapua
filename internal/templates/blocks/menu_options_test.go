package blocks

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/stretchr/testify/assert"
)

// Menus list their options in the spec's order, blank first, so they don't
// shuffle between loads.
func TestMenuOptions_FollowTheSpecOrder(t *testing.T) {
	values := func(opts []menuOption) []string {
		out := make([]string, len(opts))
		for i, o := range opts {
			out[i] = o.Value
		}
		return out
	}
	header := &blocks.HeaderBlock{}
	assert.Equal(t, []string{"small", "medium", "large"}, values(menuOptions(header, "size", header.GetTitleSizes())))
	start := &blocks.StartGameButtonBlock{}
	assert.Equal(t, []string{"", "primary", "secondary", "accent", "neutral"},
		values(menuOptions(start, "style", start.GetButtonStyles())))
}
