package history

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
)

const bulkPrefix = "Bulk change via "

// reasonBulk is why an objective's page cannot undo its part of a bulk change:
// the change wires objectives together, so only the whole can be put back.
func reasonBulk(via string) string {
	if via == ViaPublished {
		return "Part of going back to what players have. Undo it from the game's history."
	}
	return "Part of a bulk change via " + via + ". Undo it from the game's history."
}

func lowerFirst(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if first == utf8.RuneError {
		return text
	}
	return string(unicode.ToLower(first)) + text[size:]
}

// tally counts objectives or blocks by what happened to them, by id, so many
// changes to one thing count once.
type tally struct {
	added, removed, moved, edited map[string]bool
	reordered                     bool
}

func newTally() *tally {
	return &tally{
		added: map[string]bool{}, removed: map[string]bool{}, moved: map[string]bool{}, edited: map[string]bool{},
	}
}

// phrases leaves out edits to something added or removed, which are part of that.
func (t *tally) phrases(noun string) []string {
	edited := 0
	for id := range t.edited {
		if !t.added[id] && !t.removed[id] {
			edited++
		}
	}
	var phrases []string
	for _, count := range []struct {
		n    int
		verb string
	}{{len(t.added), "added"}, {len(t.removed), "removed"}, {len(t.moved), "moved"}, {edited, "edited"}} {
		if count.n == 1 {
			phrases = append(phrases, fmt.Sprintf("1 %s %s", noun, count.verb))
		} else if count.n > 1 {
			phrases = append(phrases, fmt.Sprintf("%d %ss %s", count.n, noun, count.verb))
		}
	}
	return phrases
}

// Describe words changes before they are made, as a plan shows them: the
// counts a bulk change is listed by, and one line per change naming what it
// touches. The drawer's own lines say what undoing does, so they cannot serve.
func (s *Service) Describe(changes []game.Change) (string, []string) {
	words := &wording{explicit: true, blockName: blocks.NameForType, moves: movesOf(changes)}
	lines := phrasesOf(changes, words)
	for i := range lines {
		lines[i] = capitalise(lines[i])
	}
	return bulkSummary(changes), lines
}

// bulkSummary counts rather than describes, since a bulk change is often too
// large to say in a sentence. The row opens to one line per change.
func bulkSummary(changes []game.Change) string {
	objectives, blocks := newTally(), newTally()
	moves := movesOf(changes)
	settings := false
	for i := range changes {
		change := &changes[i]
		if move := moves[change.BlockID]; move != nil {
			blocks.moved[change.BlockID] = true
			if move.edited {
				blocks.edited[change.BlockID] = true
			}
			continue
		}
		switch change.Kind {
		case game.ChangeSetting:
			settings = true
		case game.ChangeField:
			if change.Unit == "" {
				settings = true
			} else {
				objectives.edited[change.Unit] = true
			}
		case game.ChangeObjectiveAdded:
			objectives.added[change.Unit] = true
		case game.ChangeObjectiveRemoved:
			objectives.removed[change.Unit] = true
		case game.ChangeObjectiveMoved:
			objectives.moved[change.Unit] = true
		case game.ChangeSiblingsReordered:
			objectives.reordered = true
		case game.ChangeBlockAdded:
			blocks.added[change.BlockID] = true
		case game.ChangeBlockRemoved:
			blocks.removed[change.BlockID] = true
		case game.ChangeBlockField:
			blocks.edited[change.BlockID] = true
		case game.ChangeBlocksReordered:
			blocks.reordered = true
		}
	}

	phrases := append(objectives.phrases("objective"), blocks.phrases("block")...)
	if objectives.reordered {
		phrases = append(phrases, "objectives reordered")
	}
	if blocks.reordered {
		phrases = append(phrases, "blocks reordered")
	}
	if settings {
		phrases = append(phrases, "game settings changed")
	}
	return capitalise(strings.Join(phrases, ", "))
}
