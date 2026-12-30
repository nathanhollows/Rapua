package templates

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"unicode"

	"github.com/nathanhollows/Rapua/v8/models"
)

// switchSearchFrom is how many quests a list holds before it gets a search box.
const switchSearchFrom = 7

const (
	// tileLetters is as many letters as a tile holds.
	tileLetters = 2
	// tileColours matches the .quest-tile-N classes.
	tileColours = 6
)

// questGroup is the quests in one state, under the switcher's heading for it.
type questGroup struct {
	status models.GameStatus
	title  string
	quests []models.Quest
}

// switchGroups sorts quests by state, keeping the
// order they arrive in within each. Empty states are left out.
func switchGroups(quests []models.Quest) []questGroup {
	var groups []questGroup
	for _, state := range []struct {
		status models.GameStatus
		title  string
	}{
		{models.Active, "Live"},
		{models.Scheduled, "Scheduled"},
		{models.Closed, "Closed"},
	} {
		matching := filter(quests, func(q models.Quest) bool {
			return q.GetStatus() == state.status
		})
		if len(matching) > 0 {
			groups = append(groups, questGroup{status: state.status, title: state.title, quests: matching})
		}
	}
	return groups
}

// sharedNames is the names held by more than one quest. The current quest
// counts, as a listed one can be mistaken for it.
func sharedNames(quests []models.Quest) map[string]bool {
	shared := make(map[string]bool, len(quests))
	for _, q := range quests {
		_, seen := shared[q.Name]
		shared[q.Name] = seen
	}
	return shared
}

// dateLabel tells apart quests that share a name. The last edit says more than
// the creation date, which copies made together have in common.
func dateLabel(quest models.Quest) string {
	verb, at := "Created", quest.CreatedAt
	if !quest.LastEdited.IsZero() {
		verb, at = "Edited", quest.LastEdited.Time
	}
	return verb + " " + at.Local().Format("2 Jan 2006")
}

// tileColour gives a quest a colour that stays with it, so that quests sharing
// a name still look different.
func tileColour(questID string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(questID))
	return fmt.Sprintf("quest-tile-%d", h.Sum32()%tileColours)
}

// initials is up to two letters standing for a name, passing over small words.
func initials(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	})
	var out []rune
	for _, word := range words {
		if len(out) == tileLetters {
			break
		}
		if len(words) > 1 && slices.Contains([]string{"a", "an", "of", "the"}, strings.ToLower(word)) {
			continue
		}
		out = append(out, unicode.ToUpper([]rune(word)[0]))
	}
	return string(out)
}
