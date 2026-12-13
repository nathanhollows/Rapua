package services //nolint:testpackage // The lint filter is unexported.

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
)

func TestIntroducedErrors_IgnoresWhatTheQuestAlreadyHad(t *testing.T) {
	had := game.LintDiag{Code: "SECRET_NEEDS_SCAN", Path: "structure.children[0]", Message: "needs a scan"}
	moved := game.LintDiag{Code: "SECRET_NEEDS_SCAN", Path: "structure.children[1]", Message: "needs a scan"}
	fresh := game.LintDiag{Code: "MISSING_SLUG", Path: "structure.children[0].slug", Message: "slug is required"}

	assert.Empty(t, introducedErrors([]game.LintDiag{moved}, []game.LintDiag{had}), "a shifted path is the same error")
	assert.Equal(t, []game.LintDiag{fresh}, introducedErrors([]game.LintDiag{moved, fresh}, []game.LintDiag{had}))
	assert.Len(t, introducedErrors([]game.LintDiag{had, moved}, []game.LintDiag{had}), 1, "a second copy is new")
}
