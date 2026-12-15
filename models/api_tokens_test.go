package models_test

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

func TestAPITokenLevels(t *testing.T) {
	for _, level := range []string{models.APITokenLook, models.APITokenBuild, models.APITokenRun} {
		scopes := models.APITokenLevelScopes(level)
		token := models.APIToken{Scopes: scopes}
		assert.Equal(t, level, token.Level())
		assert.Equal(t, level == models.APITokenRun, token.Can(models.ScopeGamesUpdateLive),
			"only run reaches games being played")
		for _, scope := range scopes {
			assert.Contains(t, models.APITokenScopes(), scope)
		}
	}
	assert.Equal(t, models.APITokenCustom, (&models.APIToken{Scopes: []string{models.ScopeGamesRead}}).Level())
	assert.Nil(t, models.APITokenLevelScopes(models.APITokenCustom))
	assert.Nil(t, models.APITokenLevelScopes("admin"))
}
