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

	quizType     = "quiz"
	passwordType = "password"
	pincodeType  = "pincode"
)

type findingPart struct {
	Text  string
	Means string // Defines Text in a tooltip.
}

// findingCard is one finding, told from the place, to what happened, to the evidence.
type findingCard struct {
	// Key identifies what was dismissed: a publish or a different answer makes a new one.
	Key    string
	Teams  int // A dismissed finding returns once this grows.
	Title  string
	Href   string
	Action string
	Text   []findingPart
	Quote  string
}

func said(text string) findingPart { return findingPart{Text: text} }

// Wording says what was seen, never why: the events cannot tell.
func findingCards(found services.QuestFindings) []findingCard {
	// Every concern, so that one past the limit can take a dismissed one's place.
	concerns := found.Concerns
	cards := make([]findingCard, 0, len(concerns))
	for _, concern := range concerns {
		objective := found.Objectives[concern.ObjectiveID]
		card := findingCard{
			Key: fmt.Sprintf("%s:%s:%d", concern.ObjectiveID, concern.Headline.Kind,
				found.Findings.Objectives[concern.ObjectiveID].Since.Unix()),
			Teams: concern.Headline.Teams,
			Title: objective.Title,
		}
		// One deleted since publishing has nowhere to open.
		if slug, ok := found.EditorSlugs[concern.ObjectiveID]; ok {
			card.Href, card.Action = "/admin/objective/"+slug, "Open the objective"
		}
		switch concern.Headline.Kind {
		case services.FindingDidntFinish:
			card.Text = []findingPart{
				said(fmt.Sprintf("%d of %d teams ", concern.Headline.Teams, concern.Headline.Tried)),
				{Text: "didn’t finish", Means: didntFinishMeans},
				said(". "),
			}
			card.Text = append(card.Text, leftDetail(found.Findings.Objectives[concern.ObjectiveID])...)
			if concern.Also != nil {
				card.Text = append(card.Text, said(fmt.Sprintf(
					" %d %s.", concern.Also.Teams, gaveAnswer(found, concern.Also.Answer))))
			}
		case services.FindingSameWrong:
			answer := concern.Headline.Answer
			block := found.Blocks[answer.BlockID]
			card.Key += ":" + answer.BlockID + ":" + strings.ToLower(strings.Join(answer.Values, "|"))
			if card.Href != "" {
				card.Href += "?block=" + answer.BlockID
				card.Action = "Open the " + blockNoun(block.Type)
			}
			count := fmt.Sprintf("%d of %d teams ", concern.Headline.Teams, concern.Headline.Tried)
			if block.Type == quizType {
				card.Text = []findingPart{said(count + "picked the same wrong answer.")}
				card.Quote = "“" + strings.Join(optionTexts(block, answer.Values), "” and “") + "”"
				break
			}
			text := count + gaveAnswer(found, answer) + "."
			if accepted := acceptedAnswer(block); accepted != "" {
				text += " It only accepts “" + accepted + "”."
			}
			card.Text = []findingPart{said(text)}
		}
		cards = append(cards, card)
	}
	return cards
}

func blockNoun(blockType string) string {
	switch blockType {
	case quizType, passwordType, pincodeType:
		return blockType
	case "scan":
		return "scanner"
	}
	return "block"
}

// shownCards are the ones listed before anything is dismissed.
func shownCards(cards []findingCard) []findingCard {
	return cards[:min(len(cards), services.WorthALookMax)]
}

// findingsHeading counts the cards for the closed row.
func findingsHeading(cards []findingCard) string {
	if len(cards) == 1 {
		return "1 trouble spot"
	}
	return fmt.Sprintf("%d trouble spots", len(cards))
}

func findingTitles(cards []findingCard) string {
	titles := make([]string, len(cards))
	for i, card := range cards {
		titles[i] = card.Title
	}
	return strings.Join(titles, " · ")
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
			said(fmt.Sprintf(" and %d ", result.MovedOn)), moved, said("."),
		}
	}
}

func gaveAnswer(found services.QuestFindings, answer services.WrongAnswer) string {
	block := found.Blocks[answer.BlockID]
	quoted := "“" + strings.Join(answer.Values, "”, “") + "”"
	switch block.Type {
	case passwordType:
		return "typed " + quoted
	case pincodeType:
		return "entered " + quoted
	case "scan":
		return "scanned " + quoted
	case quizType:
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
	case passwordType:
		return data.Answer
	case pincodeType:
		return data.Pincode
	}
	return ""
}
