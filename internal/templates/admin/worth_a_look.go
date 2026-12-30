package templates

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
)

const (
	didntFinishMeans = "They stopped here, or answered and left without passing."
	wentQuietMeans   = "Their last move was here, and they have since gone silent or the quest has closed."
	movedOnMeans     = "They answered here without passing, then went to another objective or finished."
)

type findingPart struct {
	Text  string
	Means string // Defines Text in a tooltip.
	Href  string
}

type findingLine struct {
	Headline []findingPart
	Detail   []findingPart
}

func said(text string) findingPart { return findingPart{Text: text} }

// Wording says what was seen, never why: the events cannot tell.
func findingLines(found services.QuestFindings) []findingLine {
	concerns := found.WorthALook()
	lines := make([]findingLine, 0, len(concerns))
	for _, concern := range concerns {
		objective := found.Objectives[concern.ObjectiveID]
		line := findingLine{}
		title := findingPart{Text: "“" + objective.Title + "”", Href: "/admin/objective/" + objective.Slug}
		switch concern.Headline.Kind {
		case services.FindingDidntFinish:
			line.Headline = []findingPart{
				said(fmt.Sprintf("%d of %d teams ", concern.Headline.Teams, concern.Headline.Tried)),
				{Text: "didn’t finish", Means: didntFinishMeans},
				said(" "), title,
			}
			line.Detail = leftDetail(found.Findings.Objectives[concern.ObjectiveID])
			if concern.Also != nil {
				line.Detail = append(line.Detail, said(fmt.Sprintf(
					" %d %s.", concern.Also.Teams, gaveAnswer(found, concern.Also.Answer))))
			}
		case services.FindingSameWrong:
			line.Headline = []findingPart{said(fmt.Sprintf("%d teams %s at ",
				concern.Headline.Teams, gaveAnswer(found, concern.Headline.Answer))), title}
			if accepted := acceptedAnswer(found.Blocks[concern.Headline.Answer.BlockID]); accepted != "" {
				line.Detail = []findingPart{said("It only accepts “" + accepted + "”.")}
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func leftDetail(result services.ObjectiveFindings) []findingPart {
	quiet := findingPart{Text: "went quiet there", Means: wentQuietMeans}
	moved := findingPart{Text: "moved on", Means: movedOnMeans}
	switch {
	case result.MovedOn == 0:
		return []findingPart{said(fmt.Sprintf("All %d ", result.WentQuiet)), quiet, said(".")}
	case result.WentQuiet == 0:
		return []findingPart{said(fmt.Sprintf("All %d ", result.MovedOn)), moved, said(".")}
	default:
		return []findingPart{
			said(fmt.Sprintf("%d ", result.WentQuiet)), quiet,
			said(fmt.Sprintf(", %d ", result.MovedOn)), moved, said("."),
		}
	}
}

func gaveAnswer(found services.QuestFindings, answer services.WrongAnswer) string {
	block := found.Blocks[answer.BlockID]
	quoted := "“" + strings.Join(answer.Values, "”, “") + "”"
	switch block.Type {
	case "password":
		return "typed " + quoted
	case "pincode":
		return "entered " + quoted
	case "scan":
		return "scanned " + quoted
	case "quiz":
		return "chose “" + strings.Join(optionTexts(block, answer.Values), "” and “") + "”"
	}
	return "answered " + quoted
}

func optionTexts(block models.Block, ids []string) []string {
	var data struct {
		Options []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"options"`
	}
	texts := make([]string, 0, len(ids))
	if json.Unmarshal(block.Data, &data) != nil {
		return texts
	}
	for _, id := range ids {
		for _, option := range data.Options {
			if option.ID == id {
				texts = append(texts, option.Text)
			}
		}
	}
	return texts
}

func acceptedAnswer(block models.Block) string {
	var data struct {
		Answer  string `json:"answer"`
		Pincode string `json:"pincode"`
	}
	if json.Unmarshal(block.Data, &data) != nil {
		return ""
	}
	switch block.Type {
	case "password":
		return data.Answer
	case "pincode":
		return data.Pincode
	}
	return ""
}

// FindingMark is the short form of a finding, for an objective's row.
type FindingMark struct {
	Text string
	Tip  string
}

// FindingMarks marks only the rows "Worth a look" lists, so the two agree.
func FindingMarks(found services.QuestFindings) map[string]FindingMark {
	concerns := found.WorthALook()
	marks := make(map[string]FindingMark, len(concerns))
	for _, concern := range concerns {
		var mark FindingMark
		switch concern.Headline.Kind {
		case services.FindingDidntFinish:
			mark.Text = fmt.Sprintf("%d didn’t finish", concern.Headline.Teams)
			mark.Tip = fmt.Sprintf("Of %d teams that tried, %s.",
				concern.Headline.Tried, howTheyLeft(found.Findings.Objectives[concern.ObjectiveID]))
		case services.FindingSameWrong:
			mark.Text = fmt.Sprintf("%d %s", concern.Headline.Teams, gaveAnswer(found, concern.Headline.Answer))
			// The row may cut the answer short, so the tip says it in full.
			mark.Tip = fmt.Sprintf("%s, of %d teams that tried.", mark.Text, concern.Headline.Tried)
			if accepted := acceptedAnswer(found.Blocks[concern.Headline.Answer.BlockID]); accepted != "" {
				mark.Tip += " It only accepts “" + accepted + "”."
			}
		}
		marks[concern.ObjectiveID] = mark
	}
	return marks
}

func howTheyLeft(result services.ObjectiveFindings) string {
	switch {
	case result.MovedOn == 0:
		return fmt.Sprintf("%d went quiet here", result.WentQuiet)
	case result.WentQuiet == 0:
		return fmt.Sprintf("%d moved on", result.MovedOn)
	default:
		return fmt.Sprintf("%d went quiet here and %d moved on", result.WentQuiet, result.MovedOn)
	}
}
