package templates //nolint:testpackage // The switcher and status templates are unexported.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// running is a quest in progress, which is the only state the lock engages in.
func running() models.Quest {
	return models.Quest{
		ID:        "quest-1",
		StartTime: bun.NullTime{Time: time.Now().Add(-time.Hour)},
		EndTime:   bun.NullTime{Time: time.Now().Add(time.Hour)},
	}
}

// Unlocking one quest must not unlock another.
// Session storage, not local: an unlock must not survive to a later day.
// The id reaches the script as data, never spliced into source.
// scriptBodies is the contents of every script element on the page.
// A restored unlock must show on the button, or the page looks locked while
// edits save.
// The control lives in the bar, not the page header, so it survives navigation.
// The button moves before the page is parsed. Moved after it, a full load
// painted the button at the top of the page first, and it jumped into the bar.
// A stopped quest drops its remembered unlock, so a restart asks again.
// The wording itself is tested in starts_at_test.go against a fixed now.
func TestQuestStatus_ScheduledSaysWhenItStarts(t *testing.T) {
	start := time.Now().Local().Add(3 * time.Hour)
	quest := models.Quest{ID: "q", StartTime: bun.NullTime{Time: start}}

	assert.Contains(t, startsAt(quest), "Starts ")
	assert.NotEqual(t, "Scheduled", startsAt(quest),
		"a quest with a start time says when, not that it has one")
}

func TestQuestStatus_NoStartTimeFallsBackToTheWord(t *testing.T) {
	assert.Equal(t, "Scheduled", startsAt(models.Quest{}))
}

// Rewriting one button's classes in script left it with neither state's styling.
// The warning colour does not say which way the switch goes.
// Relocking must not need a page reload.
// renderNav renders the bar, where the status lives.
func renderNav(t *testing.T, quest models.Quest) string {
	t.Helper()
	var out strings.Builder
	user := models.User{CurrentQuestID: quest.ID, CurrentQuest: quest}
	require.NoError(t, nav(user, "Quest").Render(context.Background(), &out))
	return out.String()
}

// Each state has its own icon, tone and words.
func TestQuestSwitch_IconFollowsTheState(t *testing.T) {
	cases := map[string]struct {
		quest models.Quest
		icon  string
		word  string
	}{
		"live": {running(), `class="w-6 h-6 shrink-0 text-success"`, "Live"},
		"scheduled": {
			models.Quest{ID: "q", StartTime: bun.NullTime{Time: time.Now().Add(time.Hour)}},
			`class="w-6 h-6 shrink-0 text-info"`,
			"Starts ",
		},
		"closed": {models.Quest{ID: "q"}, `class="w-6 h-6 shrink-0 text-base-content/45"`, "Closed"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			html := renderNav(t, c.quest)
			assert.Contains(t, html, c.icon)
			assert.Contains(t, html, `<span class="sr-only">`+c.word)
		})
	}
}

// The tooltip carries the full name, which truncates.
func TestQuestSwitch_TitleSaysNameAndState(t *testing.T) {
	quest := running()
	quest.Name = "A very long game name that will not fit"
	html := renderNav(t, quest)

	assert.Contains(t, html, `data-tip="A very long game name that will not fit is live. Click to switch quests."`)
	assert.Contains(t, html, "truncate")
}

// The lock sits left of the switcher so the switcher does not shift.
// The current quest is listed and marked, with nowhere to switch to.
func TestQuestSwitch_ListMarksTheCurrentQuest(t *testing.T) {
	current := running()
	current.Name = "Current game"
	other := models.Quest{ID: "other", Name: "Other game"}
	user := models.User{CurrentQuestID: current.ID, CurrentQuest: current, Quests: []models.Quest{current, other}}

	var out strings.Builder
	require.NoError(t, nav(user, "Quest").Render(context.Background(), &out))
	html := out.String()

	assert.Contains(t, html, `aria-current="true"`)
	assert.NotContains(t, html, "/admin/quests/"+current.ID+"/switch")
	assert.Contains(t, html, "/admin/quests/other/switch")
	assert.NotContains(t, html, "data-switcher-search", "a short list needs no search")
}

func TestQuestSwitch_ScheduledRowSaysWhenItStarts(t *testing.T) {
	current := running()
	soon := models.Quest{ID: "soon", Name: "Soon", StartTime: bun.NullTime{Time: time.Now().Add(48 * time.Hour)}}
	user := models.User{CurrentQuestID: current.ID, CurrentQuest: current, Quests: []models.Quest{current, soon}}

	var out strings.Builder
	require.NoError(t, nav(user, "Quest").Render(context.Background(), &out))

	assert.Contains(t, out.String(), "data-starts-at>"+startsAt(soon))
}

func TestInitials(t *testing.T) {
	for name, want := range map[string]string{
		"Everton Fire Warden Training":      "EF",
		"The Committee of Petty Grievances": "CP",
		"Fragrifert's lost fragrance":       "FL",
		"Testing":                           "T",
		"":                                  "",
	} {
		assert.Equal(t, want, initials(name), name)
	}
}

func TestSwitchGroups_ByStateKeepingOrder(t *testing.T) {
	live := running()
	closedA := models.Quest{ID: "a"}
	closedB := models.Quest{ID: "b"}

	groups := switchGroups([]models.Quest{closedB, live, closedA})

	require.Len(t, groups, 2, "no heading for a state with no quests")
	assert.Equal(t, "Live", groups[0].title)
	assert.Equal(t, "Closed", groups[1].title)
	assert.Equal(t, []models.Quest{closedB, closedA}, groups[1].quests)
}

func TestQuestSwitch_DatesOnlySharedNames(t *testing.T) {
	created := time.Date(2026, time.November, 3, 9, 0, 0, 0, time.UTC)
	current := running()
	current.Name = "Induction"
	user := models.User{CurrentQuestID: current.ID, CurrentQuest: current, Quests: []models.Quest{
		current,
		{ID: "twin", Name: "Induction", CreatedAt: created},
		{ID: "edited", Name: "Induction", CreatedAt: created, LastEdited: bun.NullTime{Time: created.AddDate(0, 1, 0)}},
		{ID: "other", Name: "Zoo", CreatedAt: created},
	}}

	var out strings.Builder
	require.NoError(t, nav(user, "Quest").Render(context.Background(), &out))

	assert.Equal(t, 1, strings.Count(out.String(), "Created 3 Nov 2026"))
	assert.Equal(t, 1, strings.Count(out.String(), "Edited 3 Dec 2026"))
}

func TestQuestSwitch_TitleReadsAsASentence(t *testing.T) {
	soon := bun.NullTime{Time: time.Now().Add(48 * time.Hour)}

	assert.Equal(t, "Zoo is closed. Click to switch quests.", questSwitchTitle(models.Quest{Name: "Zoo"}))
	assert.Contains(t, questSwitchTitle(models.Quest{Name: "Zoo", StartTime: soon}), "Zoo starts ")
}
