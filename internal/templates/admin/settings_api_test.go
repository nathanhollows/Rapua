package templates //nolint:testpackage // apiTokenUsage is unexported.

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func TestAPITokenUsage(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	usedAt := func(at time.Time) models.APIToken {
		return models.APIToken{LastUsedAt: bun.NullTime{Time: at}}
	}

	assert.Equal(t, "It has never been used.", apiTokenUsage(models.APIToken{}, now))
	assert.Equal(t, "It was last used 3 days ago, on 12 Dec 2026.",
		apiTokenUsage(usedAt(now.Add(-3*day)), now))
	assert.Equal(t, "It was last used on 1 Nov 2026.",
		apiTokenUsage(usedAt(time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)), now),
		"past a fortnight the date says more than \"over 2 weeks ago\"")
}

func TestAPITokenModal_OffersEveryScope(t *testing.T) {
	var page bytes.Buffer
	require.NoError(t, APITokenModal(nil).Render(context.Background(), &page))
	for _, scope := range models.APITokenScopes() {
		assert.Contains(t, page.String(), `name="scopes" value="`+scope+`"`)
	}
	assert.NotContains(t, page.String(), "disabled", "no permission is forced on")
}

func TestAPITokenSummary_SaysOnlyWhatItMayDo(t *testing.T) {
	token := models.APIToken{AllQuests: true, Scopes: models.StrArray{models.ScopeGamesUpdateLive}}
	assert.Equal(t, "Change running games · All games · Never used", apiTokenSummary(token, nil))
	token.Scopes = models.StrArray{models.ScopeGamesRead, models.ScopeGamesUpdate}
	assert.Equal(t, "Read, change · All games · Never used", apiTokenSummary(token, nil))
}
