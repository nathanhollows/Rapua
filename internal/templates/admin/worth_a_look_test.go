package templates_test

import (
	"encoding/json"
	"testing"

	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

func TestWorthALook_SaysWhatWasSeen(t *testing.T) {
	answer := services.WrongAnswer{BlockID: "b", Values: []string{"harbor"}, Teams: 4}
	found := services.QuestFindings{
		Findings: services.Findings{
			Started:    8,
			Objectives: map[string]services.ObjectiveFindings{"o": {Passed: 5, WentQuiet: 2, MovedOn: 1}},
			Concerns: []services.Concern{{
				ObjectiveID: "o",
				Headline:    services.Finding{Kind: services.FindingDidntFinish, Teams: 3, Tried: 8},
				Also:        &services.Finding{Kind: services.FindingSameWrong, Teams: 4, Tried: 8, Answer: answer},
			}},
		},
		Objectives: map[string]models.Objective{"o": {Slug: "pier", Title: "The pier"}},
		Blocks:     map[string]models.Block{"b": {Type: "password", Data: json.RawMessage(`{"answer":"harbour"}`)}},
	}

	got := render(t, templates.WorthALook(found))

	for _, want := range []string{
		`href="/admin/objective/pier"`, "3 of 8 teams", "didn’t finish", "The pier",
		"went quiet there", "moved on", "4 typed “harbor”.",
	} {
		assert.Contains(t, got, want)
	}
}

func TestWorthALook_IsSilentUntilEnoughTeamsStart(t *testing.T) {
	few := services.QuestFindings{Findings: services.Findings{Started: 4}}
	assert.NotContains(t, render(t, templates.WorthALook(few)), "Worth a look")

	enough := services.QuestFindings{Findings: services.Findings{Started: 5}}
	assert.Contains(t, render(t, templates.WorthALook(enough)), "Nothing stands out so far.")
}

func TestFindingMarks_MarkOnlyWhatStandsOut(t *testing.T) {
	found := services.QuestFindings{
		Findings: services.Findings{
			Started:    8,
			Objectives: map[string]services.ObjectiveFindings{"o": {Passed: 5, WentQuiet: 2, MovedOn: 1}},
			Concerns: []services.Concern{{
				ObjectiveID: "o",
				Headline:    services.Finding{Kind: services.FindingDidntFinish, Teams: 3, Tried: 8},
			}},
		},
	}

	marks := templates.FindingMarks(found)

	assert.Len(t, marks, 1)
	assert.Equal(t, templates.FindingMark{
		Text: "3 didn’t finish",
		Tip:  "Of 8 teams that tried, 2 went quiet here and 1 moved on.",
	}, marks["o"])
}
