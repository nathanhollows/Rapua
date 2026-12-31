package templates //nolint:testpackage // The marker is unexported.

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHistoryRelease_QuotesTheReasonAsText(t *testing.T) {
	var out strings.Builder
	row := HistoryRow{Release: true, Note: `<script>alert("x")</script>`}
	require.NoError(t, historyRelease(row).Render(context.Background(), &out))

	assert.Contains(t, out.String(), `<q class="history-reason">&lt;script&gt;`)
	assert.NotContains(t, out.String(), "<script>")
}
