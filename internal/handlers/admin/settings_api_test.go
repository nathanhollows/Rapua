package admin //nolint:testpackage // chosenScopes is unexported.

import (
	"net/url"
	"testing"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

func TestChosenScopes(t *testing.T) {
	ticked := []string{models.ScopeGamesUpdateLive}
	form := func(level string) url.Values { return url.Values{"level": {level}, "scopes": ticked} }

	assert.Equal(t, ticked, chosenScopes(form(models.APITokenCustom)))
	assert.Equal(t, models.APITokenLevelScopes(models.APITokenLook), chosenScopes(form(models.APITokenLook)),
		"a box ticked before switching level is ignored")
	assert.Empty(t, chosenScopes(form("admin")))
	assert.Empty(t, chosenScopes(url.Values{"scopes": ticked}))
}
