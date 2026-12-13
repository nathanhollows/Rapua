package services

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
)

const defaultStackGap = 30 * time.Second

const maxEditText = 60

// stackKey identifies blocks without their field: typing a quiz question then
// its answer is one burst.
func stackKey(changes []game.Change) string {
	seen := map[string]bool{}
	var parts []string
	for i := range changes {
		part := changeIdentity(&changes[i])
		if !seen[part] {
			seen[part] = true
			parts = append(parts, part)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

func changeIdentity(change *game.Change) string {
	switch change.Kind {
	case game.ChangeSetting:
		return "setting:" + change.Field
	case game.ChangeField:
		return "field:" + change.Unit + ":" + change.Field
	case game.ChangeBlockField:
		return "block:" + change.BlockID
	case game.ChangeBlockAdded, game.ChangeBlockRemoved:
		return string(change.Kind) + ":" + change.BlockID
	case game.ChangeBlocksReordered:
		return fmt.Sprintf("%s:%s:%s:%s", change.Kind, change.Unit, change.Context, movedKey(change))
	case game.ChangeSiblingsReordered:
		return fmt.Sprintf("%s:%s:%s", change.Kind, change.Unit, movedKey(change))
	case game.ChangeObjectiveAdded, game.ChangeObjectiveRemoved, game.ChangeObjectiveMoved:
		return string(change.Kind) + ":" + change.Unit
	}
	return string(change.Kind)
}

// movedKey names the rows a reorder moved. Dragging one row and then another is
// two changes, and stacking them would make one Undo revert both.
func movedKey(change *game.Change) string {
	moved := movedIDs(anyStrings(change.Before), anyStrings(change.After))
	sort.Strings(moved)
	return strings.Join(moved, ",")
}

// stacks measures from the row's oldest edit so long typing stays one stack.
// A negative gap means the clock stepped backwards.
func (e *HistoryEntry) stacks(older *HistoryEntry, gap time.Duration) bool {
	apart := e.oldest.Sub(older.At)
	return e.key != "" && e.key == older.key && e.UserID == older.UserID && apart >= 0 && apart <= gap
}

// stackEntries expects entries newest first.
func stackEntries(entries []HistoryEntry, gap time.Duration) []HistoryEntry {
	stacked := make([]HistoryEntry, 0, len(entries))
	for i := range entries {
		if n := len(stacked); n > 0 && stacked[n-1].stacks(&entries[i], gap) {
			top := &stacked[n-1]
			top.IDs = append(top.IDs, entries[i].IDs...)
			top.Edits = append(top.Edits, entries[i].Edits...)
			top.Merged += entries[i].Merged
			top.runs = append(top.runs, entries[i].runs...)
			top.oldest = entries[i].At
			continue
		}
		stacked = append(stacked, entries[i])
	}
	return stacked
}

// describeStacks words the burst as a whole, as the newest edit alone can
// mislead. It composes as consolidation does so rows read the same afterwards.
func describeStacks(entries []HistoryEntry) []HistoryEntry {
	for i := range entries {
		entry := &entries[i]
		if !entry.isStack() {
			continue
		}
		oldestFirst := make([][]game.Change, 0, len(entry.runs))
		for _, run := range slices.Backward(entry.runs) {
			oldestFirst = append(oldestFirst, run)
		}
		composed := game.ComposeChanges(oldestFirst...)
		// Set even when empty, so a burst that came to nothing offers no undo.
		entry.net = composed
		if len(composed) == 0 {
			continue
		}
		described := describeChanges(composed, blocks.NameForType)
		entry.Name, entry.Summary, entry.Units = described.Name, described.Summary, described.Units
		entry.Sentence = described.Sentence
		entry.Preview = previewOf(composed, blocks.NameForType)
	}
	return entries
}

func editText(changes []game.Change) string {
	for i := range changes {
		switch changes[i].Kind {
		case game.ChangeSetting, game.ChangeField, game.ChangeBlockField:
			return valueText(changes[i].After)
		case game.ChangeObjectiveAdded, game.ChangeObjectiveRemoved, game.ChangeObjectiveMoved,
			game.ChangeSiblingsReordered, game.ChangeBlockAdded, game.ChangeBlockRemoved,
			game.ChangeBlocksReordered:
		}
	}
	return ""
}

func valueText(value any) string {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return "Cleared"
		}
		return "“" + truncate(typed) + "”"
	case bool:
		return onOffWord(typed)
	case nil:
		return "Cleared"
	case float64, int:
		return fmt.Sprint(typed)
	}
	return ""
}

func onOffWord(on bool) string {
	if on {
		return "On"
	}
	return "Off"
}

func truncate(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= maxEditText {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxEditText]) + "…"
}

// isStack is false for a single consolidated entry, whatever its Merged count.
func (e *HistoryEntry) isStack() bool { return len(e.IDs) > 1 }
