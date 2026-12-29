package templates //nolint:testpackage // The nav's slot is unexported.

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublishSlot_DrawsTheButtonWithThePage(t *testing.T) {
	render := func(ctx context.Context) string {
		var out strings.Builder
		require.NoError(t, publishSlot().Render(ctx, &out))
		return out.String()
	}

	waiting := WithWaitingCount(context.Background(), func(context.Context) int { return 2 })
	assert.Contains(t, render(waiting), "btn-accent")
	assert.NotContains(t, render(context.Background()), "<button")
}
