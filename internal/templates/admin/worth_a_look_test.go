package templates_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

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
		Objectives:  map[string]models.Objective{"o": {Slug: "pier", Title: "The pier"}},
		EditorSlugs: map[string]string{"o": "pier"},
		Blocks:      map[string]models.Block{"b": {Type: "password", Data: json.RawMessage(`{"answer":"harbour"}`)}},
	}

	got := render(t, templates.WorthALook(found))

	for _, want := range []string{
		`href="/admin/objective/pier"`, "Open the objective", "3 of 8 teams", "didn’t finish", "The pier",
		"went quiet there", "moved on", "4 typed “harbor”.", "1 trouble spot",
	} {
		assert.Contains(t, got, want)
	}
}

func TestWorthALook_LinksTheBlockThatDrewTheAnswer(t *testing.T) {
	found := services.QuestFindings{
		Findings: services.Findings{
			Started:    8,
			Objectives: map[string]services.ObjectiveFindings{"o": {Passed: 8}},
			Concerns: []services.Concern{{
				ObjectiveID: "o",
				Headline: services.Finding{
					Kind: services.FindingSameWrong, Teams: 4, Tried: 8,
					Answer: services.WrongAnswer{BlockID: "b", Values: []string{"x"}, Teams: 4},
				},
			}},
		},
		Objectives:  map[string]models.Objective{"o": {Slug: "pier", Title: "The pier"}},
		EditorSlugs: map[string]string{"o": "pier"},
		Blocks: map[string]models.Block{
			"b": {Type: "quiz", Data: json.RawMessage(`{"options":[{"id":"x","text":"The old one"}]}`)},
		},
	}

	got := render(t, templates.WorthALook(found))

	for _, want := range []string{
		`href="/admin/objective/pier?block=b"`, "Open the quiz",
		"4 of 8 teams picked the same wrong answer.", "“The old one”",
	} {
		assert.Contains(t, got, want)
	}
}

func TestWorthALook_OffersNoLinkToADeletedObjective(t *testing.T) {
	got := render(t, templates.WorthALook(sameWrong(time.Time{}, "harbor", "pier")))

	assert.Contains(t, got, "1 trouble spot")
	assert.NotContains(t, got, "href=")
}

func TestWorthALook_IsSilentUntilEnoughTeamsStart(t *testing.T) {
	few := services.QuestFindings{Findings: services.Findings{Started: 4}}
	assert.NotContains(t, render(t, templates.WorthALook(few)), "trouble spot")

	enough := services.QuestFindings{Findings: services.Findings{Started: 5}}
	assert.NotContains(t, render(t, templates.WorthALook(enough)), "trouble spot", "nothing to report")
}

// sameWrong is a quest where four teams gave one password at each objective.
func sameWrong(since time.Time, answer string, objectives ...string) services.QuestFindings {
	found := services.QuestFindings{
		Findings:   services.Findings{Started: 8, Objectives: map[string]services.ObjectiveFindings{}},
		Objectives: map[string]models.Objective{},
		Blocks:     map[string]models.Block{"b": {Type: "password", Data: json.RawMessage(`{"answer":"harbour"}`)}},
	}
	for _, id := range objectives {
		found.Findings.Objectives[id] = services.ObjectiveFindings{Passed: 8, Since: since}
		found.Objectives[id] = models.Objective{Slug: id, Title: id}
		found.Findings.Concerns = append(found.Findings.Concerns, services.Concern{
			ObjectiveID: id,
			Headline: services.Finding{
				Kind: services.FindingSameWrong, Teams: 4, Tried: 8,
				Answer: services.WrongAnswer{BlockID: "b", Values: []string{answer}, Teams: 4},
			},
		})
	}
	return found
}

func TestWorthALook_DismissalKeyFollowsTheAnswerAndThePublish(t *testing.T) {
	key := func(found services.QuestFindings) string {
		return regexp.MustCompile(`data-finding="([^"]*)"`).FindStringSubmatch(render(t, templates.WorthALook(found)))[1]
	}
	before := key(sameWrong(time.Time{}, "Harbor", "pier"))

	assert.Equal(t, before, key(sameWrong(time.Time{}, "harbor", "pier")), "capitals are one answer")
	assert.NotEqual(t, before, key(sameWrong(time.Time{}, "arbour", "pier")), "another answer")
	assert.NotEqual(t, before, key(sameWrong(time.Unix(1000, 0), "harbor", "pier")), "a publish")
}

func TestWorthALook_HoldsFurtherFindingsBack(t *testing.T) {
	var ids []string
	for i := range services.WorthALookMax + 1 {
		ids = append(ids, fmt.Sprintf("stop-%d", i))
	}

	got := render(t, templates.WorthALook(sameWrong(time.Time{}, "harbor", ids...)))

	assert.Contains(t, got, "3 trouble spots")
	assert.Equal(t, services.WorthALookMax+1, strings.Count(got, "data-finding="))
	assert.Equal(t, 1, strings.Count(got, " hidden"))
}
