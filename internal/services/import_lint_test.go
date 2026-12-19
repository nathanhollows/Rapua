package services //nolint:testpackage // The lint filter is unexported.

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
)

func TestIntroducedDiags_IgnoresWhatTheQuestAlreadyHad(t *testing.T) {
	had := game.LintDiag{Code: "SECRET_NEEDS_SCAN", Path: "structure.children[0]", Message: "needs a scan"}
	moved := game.LintDiag{Code: "SECRET_NEEDS_SCAN", Path: "structure.children[1]", Message: "needs a scan"}
	fresh := game.LintDiag{Code: "MISSING_SLUG", Path: "structure.children[0].slug", Message: "slug is required"}

	assert.Empty(t, introducedDiags([]game.LintDiag{moved}, []game.LintDiag{had}), "a shifted path is the same error")
	assert.Equal(t, []game.LintDiag{fresh}, introducedDiags([]game.LintDiag{moved, fresh}, []game.LintDiag{had}))
	assert.Len(t, introducedDiags([]game.LintDiag{had, moved}, []game.LintDiag{had}), 1, "a second copy is new")
}

// Filling one blank PIN while adding another leaves the same message once, on a
// different block.
func TestIntroducedDiags_TellsBlocksApart(t *testing.T) {
	pin := func(id, code string) game.BlockDoc {
		return game.BlockDoc{"id": id, "type": "pincode", "pincode": code}
	}
	lint := func(proof ...game.BlockDoc) []game.LintDiag {
		return game.Lint(&game.GameDoc{Rapua: "v8", Name: "G", Structure: game.ObjectiveDoc{
			ID: "root", Slug: "root", Routing: game.RouteStrategyOrdered, Children: []game.ObjectiveDoc{{
				ID: "a", Slug: "a", Title: "A", Proof: game.ObjectiveContextDoc{Blocks: proof},
			}},
		}}, blocks.Registry()).Warnings
	}
	blank := lint(pin("one", ""), pin("two", "12"))
	about := func(diags []game.LintDiag) []string {
		var subjects []string
		for _, diag := range diags {
			subjects = append(subjects, diag.Subject)
		}
		return subjects
	}

	assert.Equal(t, []string{"two.pincode"}, about(introducedDiags(lint(pin("one", "34"), pin("two", "")), blank)))
	assert.Empty(t, introducedDiags(lint(pin("two", "12"), pin("one", "")), blank), "moved, not new")
	assert.Len(t, introducedDiags(lint(pin("one", "34"), pin("two", "12"), pin("", "")), blank), 1,
		"a new block has no id yet")
}
