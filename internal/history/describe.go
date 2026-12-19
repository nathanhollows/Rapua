package history

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nathanhollows/Rapua/v8/game"
)

const theGame = "The game"

const (
	maxListedPhrases = 3
	namedBeforeCount = 2
)

type historyDescription struct {
	Name string
	// Summary is for museum designers, so it avoids field names.
	Summary string
	// Sentence names every objective, for a list that has no heading per row.
	Sentence string
	// Units uses the empty string for the quest itself.
	Units []string
}

func describeChanges(changes []game.Change, blockName func(blockType string) string) historyDescription {
	return describePart(changes, changes, blockName)
}

// describePart words some of an edit's changes. It takes them all because a
// block moved between objectives is only a move when both ends are known.
func describePart(part, all []game.Change, blockName func(blockType string) string) historyDescription {
	units, titles := unitsOf(part)
	moves := movesOf(all)
	// With one unit the row heading already names it.
	explicit := len(units) > 1

	return historyDescription{
		Name:     nameOf(units, titles),
		Summary:  sentence(phrasesOf(part, &wording{explicit: explicit, blockName: blockName, moves: moves})),
		Sentence: sentence(phrasesOf(part, &wording{explicit: true, blockName: blockName, moves: moves})),
		Units:    units,
	}
}

// phrasesOf gives blocks that read the same one phrase with a count, since a
// phrase said once would pass for one block.
func phrasesOf(changes []game.Change, words *wording) []string {
	type group struct {
		change *game.Change
		blocks map[string]bool
	}
	var order []string
	groups := map[string]*group{}
	for i := range changes {
		one := words.phrase(&changes[i], changes, 1)
		if one == "" {
			continue
		}
		if groups[one] == nil {
			groups[one] = &group{change: &changes[i], blocks: map[string]bool{}}
			order = append(order, one)
		}
		groups[one].blocks[changes[i].BlockID] = true
	}
	phrases := make([]string, 0, len(order))
	for _, one := range order {
		phrases = append(phrases, words.phrase(groups[one].change, changes, len(groups[one].blocks)))
	}
	return phrases
}

func unitsOf(changes []game.Change) ([]string, map[string]string) {
	var units []string
	titles := map[string]string{}
	for i := range changes {
		unit := changes[i].Unit
		if _, ok := titles[unit]; !ok {
			units = append(units, unit)
		}
		if changes[i].UnitTitle != "" || unit == "" {
			titles[unit] = changes[i].UnitTitle
		}
	}
	return units, titles
}

func nameOf(units []string, titles map[string]string) string {
	if len(units) == 0 {
		return theGame
	}
	name := titleOrGame(titles[units[0]])
	if rest := len(units) - 1; rest > 0 {
		return fmt.Sprintf("%s and %d more", name, rest)
	}
	return name
}

func titleOrGame(title string) string {
	if title = strings.TrimSpace(title); title == "" {
		return theGame
	}
	return title
}

func sentence(phrases []string) string {
	switch {
	case len(phrases) == 0:
		return ""
	case len(phrases) == 1:
		return capitalise(phrases[0])
	case len(phrases) <= maxListedPhrases:
		head := strings.Join(phrases[:len(phrases)-1], ", ")
		return capitalise(head + " and " + phrases[len(phrases)-1])
	default:
		return capitalise(fmt.Sprintf("%s, %s and %d more",
			phrases[0], phrases[1], len(phrases)-namedBeforeCount))
	}
}

func capitalise(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if first == utf8.RuneError {
		return text
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

type wording struct {
	explicit  bool
	blockName func(string) string
	moves     map[string]*blockMove
}

func (w *wording) subject(change *game.Change) string {
	if change.Unit == "" {
		return "the game"
	}
	return quoted(titleOrObjective(change.UnitTitle))
}

func titleOrObjective(title string) string {
	if title = strings.TrimSpace(title); title == "" {
		return "an objective"
	}
	return title
}

func quoted(title string) string { return "“" + strings.TrimSpace(title) + "”" }

func (w *wording) it(change *game.Change) string {
	if w.explicit {
		return w.subject(change)
	}
	return "it"
}

func (w *wording) of(change *game.Change) string {
	if w.explicit {
		return " of " + w.subject(change)
	}
	return ""
}

// phrase words a change made to count blocks alike. Other kinds ignore count.
func (w *wording) phrase(change *game.Change, all []game.Change, count int) string {
	switch change.Kind {
	case game.ChangeSetting:
		return settingPhrase(change)
	case game.ChangeField:
		return w.fieldPhrase(change, all)
	case game.ChangeObjectiveAdded:
		return w.addedPhrase(change)
	case game.ChangeObjectiveRemoved:
		return w.removedPhrase(change)
	case game.ChangeObjectiveMoved:
		return w.movedPhrase(change)
	case game.ChangeSiblingsReordered:
		if change.Unit == "" {
			return "reordered the top level"
		}
		return "reordered what is inside " + quoted(titleOrObjective(change.UnitTitle))
	case game.ChangeBlockAdded:
		if move := w.moves[change.BlockID]; move != nil {
			return w.move(move, w.block(change, count))
		}
		return "added " + w.block(change, count) + w.place(change, "to")
	case game.ChangeBlockRemoved:
		if move := w.moves[change.BlockID]; move != nil {
			return w.move(move, w.block(change, count))
		}
		return "removed " + w.block(change, count) + w.place(change, "from")
	case game.ChangeBlockField:
		return "edited " + w.block(change, count) + w.place(change, "on")
	case game.ChangeBlocksReordered:
		return "reordered the blocks" + w.place(change, "on")
	}
	return ""
}

func settingPhrase(change *game.Change) string {
	switch change.Field {
	case game.SettingName:
		return fmt.Sprintf("renamed the game to %s", quoted(fmt.Sprint(change.After)))
	case game.SettingEnablePoints:
		return "turned points " + onOff(change.After)
	case game.SettingShowLeaderboard:
		return "turned the leaderboard " + onOff(change.After)
	case game.SettingProgressFeedback:
		return "changed how players see their progress"
	}
	return ""
}

func onOff(value any) string {
	if on, _ := value.(bool); on {
		return "on"
	}
	return "off"
}

func (w *wording) fieldPhrase(change *game.Change, all []game.Change) string {
	switch change.Field {
	case game.FieldTitle:
		// The unit's title is already the new one, so the old comes from the change.
		subject := w.it(change)
		if before, _ := change.Before.(string); w.explicit && strings.TrimSpace(before) != "" {
			subject = quoted(before)
		}
		return fmt.Sprintf("renamed %s to %s", subject, quoted(fmt.Sprint(change.After)))
	case game.FieldSlug:
		// A new title makes a new address, so the rename covers it.
		if hasField(all, change.Unit, game.FieldTitle) {
			return ""
		}
		return "changed the address" + w.of(change)
	case game.FieldDescription:
		return descriptionPhrase(change) + w.of(change)
	case game.FieldDraft:
		if on, _ := change.After.(bool); on {
			return "parked " + w.it(change)
		}
		return "published " + w.it(change)
	case game.FieldPassThrough:
		if on, _ := change.After.(bool); on {
			return "made " + w.it(change) + " a pass-through"
		}
		return "made " + w.it(change) + " a place again"
	case game.FieldSecret:
		if on, _ := change.After.(bool); on {
			return "made " + w.it(change) + " a secret"
		}
		return "listed " + w.it(change) + " again"
	case game.FieldDepends:
		return "changed what " + w.it(change) + " waits for"
	case game.FieldRouting:
		return "changed the routing" + w.of(change)
	case game.FieldChildrenMin, game.FieldChildrenMax:
		return "changed how many are needed to finish" + w.of(change)
	case game.FieldMaxNext:
		return "changed how many are offered at once" + w.of(change)
	case game.FieldFinishLabel:
		return "changed the finish button" + w.of(change)
	}
	return ""
}

func descriptionPhrase(change *game.Change) string {
	before, _ := change.Before.(string)
	after, _ := change.After.(string)
	switch {
	case before == "":
		return "set the description"
	case after == "":
		return "cleared the description"
	default:
		return "rewrote the description"
	}
}

func hasField(changes []game.Change, unit, field string) bool {
	for i := range changes {
		if changes[i].Kind == game.ChangeField && changes[i].Unit == unit && changes[i].Field == field {
			return true
		}
	}
	return false
}

func (w *wording) addedPhrase(change *game.Change) string {
	where := ""
	if change.ToParent != "" {
		where = " inside " + quoted(titleOrObjective(change.ToParentTitle))
	}
	if w.explicit {
		return "added " + quoted(titleOrObjective(change.UnitTitle)) + where + insideTail(change)
	}
	return "added" + where + insideTail(change)
}

func (w *wording) removedPhrase(change *game.Change) string {
	if w.explicit {
		return "deleted " + quoted(titleOrObjective(change.UnitTitle)) + insideTail(change)
	}
	return "deleted" + insideTail(change)
}

func (w *wording) movedPhrase(change *game.Change) string {
	to := " to the top level"
	if change.ToParent != "" {
		to = " into " + quoted(titleOrObjective(change.ToParentTitle))
	}
	if w.explicit {
		return "moved " + quoted(titleOrObjective(change.UnitTitle)) + to
	}
	return "moved" + to
}

func insideTail(change *game.Change) string {
	if change.Inside == 0 {
		return ""
	}
	return fmt.Sprintf(", with %d inside", change.Inside)
}

func (w *wording) block(change *game.Change, count int) string {
	name := w.blockName(change.BlockType)
	if count > 1 {
		return strings.Join(strings.Fields(fmt.Sprintf("%d %s blocks", count, name)), " ")
	}
	if name == "" {
		return "a block"
	}
	article := "a"
	if strings.ContainsRune("aeiouAEIOU", firstRune(name)) {
		article = "an"
	}
	return article + " " + name + " block"
}

func firstRune(text string) rune {
	first, _ := utf8.DecodeRuneInString(text)
	return first
}

func (w *wording) place(change *game.Change, preposition string) string {
	switch change.Context {
	case game.ContextStart:
		return " " + preposition + " the start page"
	case game.ContextFinish:
		return " " + preposition + " the finish page"
	case game.ContextObjectiveProof, game.ContextObjectiveReveal:
		if w.explicit {
			return " " + preposition + " " + w.subject(change)
		}
	}
	return ""
}
