package services

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
)

// ReviewGroup is everything waiting on one objective or page, worded for the
// owner to read before publishing it.
type ReviewGroup struct {
	Title string
	// Tag marks a whole group that is arriving or going: "New" or "Removed".
	Tag   string
	Items []ReviewItem
}

// ReviewItem is one difference. Was and Now are empty where there is nothing to
// show side by side, such as a new block.
type ReviewItem struct {
	Label    string
	Was, Now string
	// Compared says Was and Now hold the two values, either of which may be empty.
	Compared bool
}

// maxReviewValue keeps one long passage from burying the other changes.
const maxReviewValue = 400

// ReviewChanges groups changes by where the owner would go to edit them, in the
// order the changes arrive.
func ReviewChanges(changes []game.Change) []ReviewGroup {
	var groups []*ReviewGroup
	byKey := map[string]*ReviewGroup{}
	group := func(change *game.Change) *ReviewGroup {
		key, title := reviewPlace(change)
		if byKey[key] == nil {
			byKey[key] = &ReviewGroup{Title: title}
			groups = append(groups, byKey[key])
		}
		return byKey[key]
	}

	moved := movedBlocks(changes)
	for i := range changes {
		change := &changes[i]
		if moved[change.BlockID] && change.Kind == game.ChangeBlockRemoved {
			continue
		}
		g := group(change)
		if tag := reviewTag(change.Kind); tag != "" {
			g.Tag = tag
			continue
		}
		g.Items = append(g.Items, reviewItem(change, moved[change.BlockID]))
	}

	out := make([]ReviewGroup, len(groups))
	for i, g := range groups {
		out[i] = *g
	}
	return out
}

// reviewTag is what a change says about a whole group, if it is that kind.
func reviewTag(kind game.ChangeKind) string {
	if kind == game.ChangeObjectiveAdded {
		return "New"
	}
	if kind == game.ChangeObjectiveRemoved {
		return "Removed"
	}
	return ""
}

// movedBlocks are those that left one place and arrived in another.
func movedBlocks(changes []game.Change) map[string]bool {
	left := map[string]bool{}
	for i := range changes {
		if changes[i].Kind == game.ChangeBlockRemoved {
			left[changes[i].BlockID] = true
		}
	}
	moved := map[string]bool{}
	for i := range changes {
		if changes[i].Kind == game.ChangeBlockAdded && left[changes[i].BlockID] {
			moved[changes[i].BlockID] = true
		}
	}
	return moved
}

// reviewItem words one change within its group.
func reviewItem(change *game.Change, moved bool) ReviewItem {
	switch change.Kind {
	case game.ChangeObjectiveMoved:
		if change.ToParent == "" {
			return ReviewItem{Label: "Moved to the top level"}
		}
		return ReviewItem{Label: "Moved into " + change.ToParentTitle}
	case game.ChangeSiblingsReordered:
		return ReviewItem{Label: "Order changed"}
	case game.ChangeBlocksReordered:
		return ReviewItem{Label: "Blocks reordered"}
	case game.ChangeBlockAdded:
		if moved {
			return ReviewItem{Label: reviewBlock(change) + " moved here"}
		}
		return ReviewItem{Label: reviewBlock(change) + " added"}
	case game.ChangeBlockRemoved:
		return ReviewItem{Label: reviewBlock(change) + " removed"}
	case game.ChangeBlockField:
		return compared(reviewBlock(change)+": "+reviewWords(change.Field), change.Before, change.After)
	case game.ChangeField, game.ChangeSetting, game.ChangeObjectiveAdded, game.ChangeObjectiveRemoved:
		return reviewField(change)
	}
	return reviewField(change)
}

func reviewPlace(change *game.Change) (string, string) {
	switch {
	case change.Unit != "":
		title := change.UnitTitle
		if strings.TrimSpace(title) == "" {
			title = "An untitled objective"
		}
		return change.Unit, title
	case change.Context == game.ContextStart:
		return "start", "Start page"
	case change.Context == game.ContextFinish:
		return "finish", "Finish page"
	default:
		return "settings", "Settings"
	}
}

func reviewBlock(change *game.Change) string {
	if name := blocks.NameForType(change.BlockType); name != "" {
		return reviewWords(name) + " block"
	}
	return "Block"
}

func reviewField(change *game.Change) ReviewItem {
	switch change.Field {
	case game.FieldDraft:
		// Stored as whether it is hidden, which reads backwards as a question.
		hidden, _ := change.After.(bool)
		if hidden {
			return ReviewItem{Label: "Hidden from players"}
		}
		return ReviewItem{Label: "Shown to players"}
	case game.FieldSlug:
		return compared("Address", change.Before, change.After)
	case game.SettingEnablePoints:
		return compared("Points", change.Before, change.After)
	case game.SettingShowLeaderboard:
		return compared("Leaderboard", change.Before, change.After)
	default:
		return compared(reviewWords(change.Field), change.Before, change.After)
	}
}

// compared shows both values, or only that the field changed when a value has no
// plain reading.
func compared(label string, before, after any) ReviewItem {
	was, wasOK := reviewValue(before)
	now, nowOK := reviewValue(after)
	if !wasOK || !nowOK {
		return ReviewItem{Label: label + " changed"}
	}
	return ReviewItem{Label: label, Was: was, Now: now, Compared: true}
}

func reviewValue(value any) (string, bool) {
	var text string
	switch typed := value.(type) {
	case nil:
	case string:
		text = typed
	case game.RouteStrategy:
		text = reviewWords(string(typed))
	case game.ProgressFeedback:
		text = reviewWords(string(typed))
	case bool:
		text = "Off"
		if typed {
			text = "On"
		}
	case int, float64:
		text = fmt.Sprint(typed)
	case []string:
		text = strings.Join(typed, ", ")
	case []any:
		parts := make([]string, len(typed))
		for i, part := range typed {
			word, ok := part.(string)
			if !ok {
				return "", false
			}
			parts[i] = word
		}
		text = strings.Join(parts, ", ")
	default:
		return "", false
	}
	if utf8.RuneCountInString(text) > maxReviewValue {
		text = string([]rune(text)[:maxReviewValue]) + "…"
	}
	return text, true
}

// reviewWords turns a field or engine name into words.
func reviewWords(name string) string {
	name = strings.ReplaceAll(name, "_", " ")
	first, size := utf8.DecodeRuneInString(name)
	if size == 0 {
		return name
	}
	return string(unicode.ToUpper(first)) + name[size:]
}
