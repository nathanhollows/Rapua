package templates

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/history"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/internal/templates/brand"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sampleBird  = "Pick a bird"
	sampleFish  = "Pick a fish"
	sampleBurst = 10
)

func sampleHistory() []HistoryRow {
	now := time.Now().UTC()
	one := 1
	zero := 0
	rows := []HistoryRow{
		{
			Name: sampleBird, Summary: "Edited the quiz question", Text: "Edited the quiz question on “Pick a bird”",
			Tone: "edit", Icon: "pencil", At: now.Add(-20 * time.Minute),
			Label: "Edited the quiz question (10 edits)", EditCount: sampleBurst,
			Edits: []HistoryEdit{
				{At: now.Add(-20 * time.Minute), Text: "“Which bird cannot fly?”"},
				{At: now.Add(-20*time.Minute - 4*time.Second), Text: "“Which bird can not fly?”"},
				{At: now.Add(-20*time.Minute - 9*time.Second), Text: "“Which bird cannt fly”"},
			},
		},
		{
			Name: sampleBird, Summary: "Changed the routing, rewrote the description and 2 more",
			At: now.Add(-40 * time.Minute), Label: "Changed the routing of Pick a bird",
			Status: "Redone", StatusAt: now.Add(-8 * time.Minute),
		},
		{
			Name: sampleFish, Summary: "Moved into “Pick a bird”", Text: "Moved “Pick a fish” into “Pick a bird”",
			Tone: "move", Icon: "corner-down-right", At: now.Add(-50 * time.Minute),
			Label: "Moved Fish into Pick a bird",
		},
		{
			Name: sampleFish, Summary: "Moved into “Pick a bird”", Text: "Moved “Pick an owl” into “Pick a bird”",
			Tone: "move", Icon: "corner-down-right", At: now.Add(-60 * time.Minute),
			Label: "Moved Owl into Pick a bird", Undone: true, Status: "Undone", StatusAt: now.Add(-5 * time.Minute),
			Verb: "Redo",
		},
		{
			Name: "Pick a reptile", Summary: "Deleted, with 4 inside", Text: "Deleted “Pick a reptile”, with 4 inside",
			Tone: "remove", Icon: "trash-2", At: now.Add(-26 * time.Hour),
			Label: "Deleted Pick a reptile",
		},
		{
			Name: sampleBird, Summary: "Set the description", Text: "Set the description of “Pick a bird”",
			Icon: "text", At: now.Add(-27 * time.Hour),
			Blocked: history.ReasonChangedAgain, BlockedAt: now.Add(-25 * time.Minute),
		},
		{
			Name: "The game", Summary: history.NoteStarts, At: now.Add(-30 * time.Hour),
			Blocked: "That is where it started.", Origin: true,
		},
	}
	for i := range rows {
		rows[i].Entry = int64(100 - i)
	}

	rows[0].Preview = mustJSON(history.Preview{
		Rows:   []string{"bird"},
		Fields: []history.PreviewField{{Unit: "bird", Field: "description"}},
		Lines:  []string{"The description of “Pick a bird” goes back to “Find a bird.”"},
	})
	rows[1].Preview = mustJSON(history.Preview{
		Rows:  []string{"bird", "fish"},
		Lines: []string{"The routing of “Pick a bird” goes back to “free roam”", "“Pick a fish” is published again"},
	})
	rows[2].Preview = mustJSON(history.Preview{
		Rows:   []string{"fish"},
		Ghosts: []history.PreviewGhost{{ID: "fish", Title: "Pick a fish", Index: &zero, Note: "Moves back here"}},
		Lines:  []string{"“Pick a fish” moves back to the top level"},
	})
	rows[3].Preview = mustJSON(history.Preview{
		Rows: []string{"fish"}, Lines: []string{"“Pick a fish” moves back into “Pick a bird”"},
	})
	rows[4].Preview = mustJSON(history.Preview{
		Ghosts: []history.PreviewGhost{{
			ID: "reptile", Title: "Pick a reptile", Index: &one, Note: "Comes back here, with 4 inside",
		}},
		Lines: []string{"“Pick a reptile” comes back at the top level, with 4 inside"},
	})
	return rows
}

func mustJSON(preview history.Preview) string {
	encoded, err := json.Marshal(preview)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func previewJSON(t *testing.T, preview history.Preview) string {
	t.Helper()
	encoded, err := json.Marshal(preview)
	require.NoError(t, err)
	return string(encoded)
}

func TestHistoryDrawer_FetchesItsListWhenOpened(t *testing.T) {
	html := renderComponent(t, HistoryDrawer(""))

	assert.Contains(t, html, `id="history-list"`)
	assert.Contains(t, html, `hx-get="/admin/history"`)
	assert.Contains(t, html, `hx-trigger="history-open"`)
	assert.Contains(t, html, ">History<")
	assert.NotContains(t, html, "History of")
}

func TestHistoryDrawer_ObjectiveAsksForItsOwnLogByID(t *testing.T) {
	html := renderComponent(t, HistoryDrawer("obj-1"))

	assert.Contains(t, html, `hx-get="/admin/history?objective=obj-1"`)
	assert.Contains(t, html, "This objective only", "fixed words, as autosave would leave a title stale")
}

func TestHistoryList_ARowIsOneSentenceWithItsNamesInBold(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Contains(t, html, `Deleted <b>Pick a reptile</b>, with 4 inside`)
	assert.NotContains(t, html, "Deleted “Pick a reptile”", "bold sets the name apart, so its quotes go")
}

func TestHistoryList_ARowWithNoSentenceShowsItsSummary(t *testing.T) {
	row := HistoryRow{Name: "x", Summary: "Renamed it to “Pick a parrot”", At: time.Now()}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, true))

	assert.Contains(t, html, "Renamed it to <b>Pick a parrot</b>")
}

func TestHistoryList_ARowIsColouredAsItsMarksOnThePage(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Contains(t, html, "history-remove")
	assert.Contains(t, html, "history-move")
	assert.Contains(t, html, "history-edit", "a row with no tone reads as a change in place")
}

func TestHistoryList_WhereTheLogBeginsIsARuleNotARow(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Equal(t, 1, strings.Count(html, "data-history-start"))
	assert.Equal(t, len(sampleHistory())-1, strings.Count(html, "data-history-row"))
	assert.NotContains(t, html, "That is where it started.")
}

func TestHistoryList_SaysSoWhenNothingHasChanged(t *testing.T) {
	html := renderComponent(t, HistoryList(nil, false))

	assert.Contains(t, html, "Nothing has changed yet.")
	assert.NotContains(t, html, "<ul")
}

func TestHistoryList_RowsCarryTheirInstant(t *testing.T) {
	at := time.Date(2026, 10, 24, 14, 48, 0, 0, time.UTC)
	html := renderComponent(t, HistoryList([]HistoryRow{{Name: "x", Summary: "y", At: at}}, false))

	assert.Contains(t, html, `datetime="2026-10-24T14:48:00Z"`)
	assert.Contains(t, html, "14:48", "the server's own wording, for a page without script")
	assert.Contains(t, html, "data-history-row")
}

func TestHistoryList_ABurstIsOnePlainRowWithItsCountSaidOnce(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.NotContains(t, html, `class="stack`, "no layers: the card is not a pile")
	assert.NotContains(t, html, "badge-ghost badge-sm shrink-0\">10 edits", "no second statement of the count")
	assert.Equal(t, 1, strings.Count(html, ">10 edits<"), "said once, as the disclosure")
	assert.Contains(t, html, `10 edits</summary>`)
	assert.NotContains(t, html, "Show the 10", "the disclosure is the only way in")
	assert.Contains(t, html, "7 more, a few seconds apart", "the latest few are listed and the rest counted")
	assert.Contains(t, html, "“Which bird cannot fly?”")
	start := strings.Index(html, "<details")
	listed := html[start : start+strings.Index(html[start:], "</details>")]
	assert.Equal(t, 3, strings.Count(listed, "datetime="),
		"each edit carries its instant, so the script can put it in the reader's timezone")
}

func TestHistoryList_AConsolidatedRowIsCountedButNotListed(t *testing.T) {
	row := HistoryRow{Name: sampleBird, Summary: "Set the description", At: time.Now(), EditCount: 10}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.Equal(t, 1, strings.Count(html, ">10 edits<"))
	assert.NotContains(t, html, "<details")
	assert.NotContains(t, html, "<summary")
	assert.NotContains(t, html, "Show the")
}

func TestHistoryList_AnUndoneChangeSaysSoOnItself(t *testing.T) {
	at := time.Date(2026, 10, 24, 14, 55, 0, 0, time.UTC)
	row := HistoryRow{
		Name: "Pick a bird", Summary: "Renamed it", At: time.Now(),
		Undone: true, Status: "Undone", StatusAt: at, Verb: "Redo",
	}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.NotContains(t, html, "line-through", "a struck-through name reads as deleted")
	assert.Contains(t, html, "history-undone", "the tile goes hollow")
	assert.Contains(t, html, `data-verb="Redo"`)
	assert.Contains(t, html, `Undone <time`, "said when the row is opened")
	assert.Contains(t, html, `data-status`)
}

func TestHistoryList_ABlockedRowSaysWhyOnItself(t *testing.T) {
	row := HistoryRow{
		Name:    "Pick a bird",
		Summary: "Renamed it",
		At:      time.Now(),
		Blocked: "Changed again later ({time}). Undo that first.",
	}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.Contains(t, html, `data-blocked="Changed again later ({time}). Undo that first."`)
	assert.Contains(t, html, "data-blocked-note")
	assert.Contains(t, html, "data-reason", "the full reason opens under the row")
	assert.Contains(t, html, "data-show-blocker")
}

func TestHistoryList_AChangeNeverUndoneSaysNothingOfIt(t *testing.T) {
	row := HistoryRow{Name: "Pick a bird", Summary: "Renamed it", At: time.Now()}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.NotContains(t, html, "Undone")
	assert.NotContains(t, html, "Redone")
}

func TestHistoryList_ARowsOwnTimeIsMarkedApartFromTheRest(t *testing.T) {
	row := HistoryRow{
		Name: "x", Summary: "y", At: time.Now(), Status: "Redone", StatusAt: time.Now(),
		EditCount: 2, Edits: []HistoryEdit{{At: time.Now(), Text: "a"}, {At: time.Now(), Text: "b"}},
	}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.Equal(t, 1, strings.Count(html, "data-row-time"))
	assert.Greater(t, strings.Count(html, "datetime="), 1)
}

func TestHistoryList_TheWholeRowIsWhatIsLit(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Regexp(t, `<li class="history-item[^"]*" data-history-row>`, html)
}

func TestHistoryList_OnlyAnUndoableRowCarriesAPreview(t *testing.T) {
	undoable := HistoryRow{
		Name: "x", Summary: "y", At: time.Now(),
		Preview: previewJSON(t, history.Preview{Rows: []string{"bird"}, Lines: []string{"“B” goes back to “A”"}}),
	}
	blocked := undoable
	blocked.Blocked = "Already undone."

	assert.Contains(t, renderComponent(t, HistoryList([]HistoryRow{undoable}, false)), "data-preview=")
	assert.NotContains(t, renderComponent(t, HistoryList([]HistoryRow{blocked}, false)), "data-preview=")
}

func TestHistoryList_AnUndoableRowHoldsWhatUndoingWouldDoBesideItsButton(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Contains(t, html, "data-history-more")
	assert.Contains(t, html, "data-history-lines")
	assert.Contains(t, html, "data-history-do")
	assert.Contains(t, renderComponent(t, HistoryDrawer("")), "data-history-objective")
}

func TestHistoryList_ABlockedRowOffersNoButton(t *testing.T) {
	row := HistoryRow{Name: "x", Summary: "y", At: time.Now(), Blocked: "Already undone."}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.NotContains(t, html, "data-history-do")
}

func TestEditObjective_FieldsAPreviewCanMarkSayWhichTheyAre(t *testing.T) {
	html := renderEditor(t)

	for _, field := range []string{"title", "description", "draft"} {
		assert.Contains(t, html, `data-history-field="`+field+`"`, field)
	}
}

func TestHistoryList_BlockedRowsExplainThemselves(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Contains(t, html, `data-blocked="Changed again later ({time}). Undo that first."`)
	assert.Contains(t, html, `aria-disabled="true"`)
	assert.NotContains(t, html, `disabled=""`, "a disabled button cannot take focus")
}

func TestHistoryList_ControlsSurviveTheEditingLock(t *testing.T) {
	html := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Equal(
		t,
		strings.Count(html, "<button")-strings.Count(html, "data-history-do"),
		strings.Count(html, "data-ignore-lock"),
		"every button opts out of the lock but the ones that undo, as the lock re-enables what it finds",
	)
}

func TestHistoryDrawer_UndoIsARealEditTheLockCanDisable(t *testing.T) {
	drawer := renderComponent(t, HistoryDrawer(""))
	list := renderComponent(t, HistoryList(sampleHistory(), false))

	assert.Contains(t, drawer, `hx-post="/admin/history/undo"`)
	assert.Contains(t, list, `form="history-undo"`)
	assert.NotContains(t, list, "btn-disabled", "it works now")

	start := strings.Index(list, `data-history-do`)
	require.Positive(t, start)
	button, _, _ := strings.Cut(list[strings.LastIndex(list[:start], "<button"):], ">")
	assert.NotContains(t, button, "data-ignore-lock")
}

func TestHistoryDrawer_ItsOwnButtonsSurviveTheLock(t *testing.T) {
	html := renderComponent(t, HistoryDrawer(""))

	assert.Equal(t, strings.Count(html, "<button"), strings.Count(html, "data-ignore-lock"),
		"the drawer itself only opens and closes; undo and redo live on the rows")
}

func TestHistoryList_ARowCarriesWhatUndoNeeds(t *testing.T) {
	row := HistoryRow{
		Name: "x", Summary: "y", At: time.Now(), Entry: 42, Verb: "Redo",
		Preview: previewJSON(t, history.Preview{Rows: []string{"bird"}}),
	}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.Contains(t, html, `data-entry="42"`)
	assert.Contains(t, html, `data-verb="Redo"`)
}

func TestHistoryList_ABlockedRowCarriesTheInstantItNames(t *testing.T) {
	at := time.Date(2026, 10, 24, 14, 41, 0, 0, time.UTC)
	row := HistoryRow{
		Name: "x", Summary: "y", At: time.Now(),
		Blocked: history.ReasonChangedAgain, BlockedAt: at,
	}

	html := renderComponent(t, HistoryList([]HistoryRow{row}, false))

	assert.Contains(t, html, `data-blocked="Changed again later ({time}). Undo that first."`)
	assert.Contains(t, html, `data-blocked-at="2026-10-24T14:41:00Z"`)
}

func TestObjectiveTree_OffersHistory(t *testing.T) {
	html := renderTree(t, models.Objective{ID: "root", Slug: "root"}, nil)

	assert.Contains(t, html, `data-history-open`)
	assert.Contains(t, html, `id="history-drawer"`)
	assert.Less(t, strings.Index(html, `data-history-open`), strings.Index(html, `id="quest-builder"`),
		"the drawer sits outside the region every edit swaps")
	assert.Less(t, strings.Index(html, `id="history-drawer"`), strings.Index(html, `id="quest-builder"`))
}

func TestEditObjective_OffersItsOwnHistory(t *testing.T) {
	html := renderEditor(t)

	assert.Contains(t, html, `data-history-open`)
	assert.Contains(t, html, "This objective only")
	assert.Contains(t, html, `hx-get="/admin/history?objective=obj"`)
}

// TestRenderHistoryDrawerPreview writes a browsable page to RAPUA_PREVIEW so the
// layout can be checked by eye. URL hashes: #pin2, #hover3, #blocked, #light,
// #edits, #closed, #toast, #selftest.
func TestRenderHistoryDrawerPreview(t *testing.T) {
	path := os.Getenv("RAPUA_PREVIEW")
	if path == "" {
		t.Skip("set RAPUA_PREVIEW to write a browsable copy of the page")
	}

	owl := &ObjectiveTreeNode{Objective: models.Objective{ID: "owl", Slug: "owl", Title: "Pick an owl"}}
	bird := &ObjectiveTreeNode{
		Objective: models.Objective{ID: "bird", Slug: "bird", Title: sampleBird},
		Children:  []*ObjectiveTreeNode{owl},
	}
	fish := &ObjectiveTreeNode{Objective: models.Objective{ID: "fish", Slug: "fish", Title: sampleFish}}
	page := renderComponent(t, ObjectiveTree(services.QuestLint{}, models.Objective{ID: "root", Slug: "root"},
		[]*ObjectiveTreeNode{bird, fish}, models.QuestSettings{}))

	// A static page has no server for htmx to fetch the list from.
	const loading = `<p class="pt-4 text-sm text-base-content/60">Loading the history.</p>`
	require.Contains(t, page, loading)
	page = strings.Replace(page, loading, renderComponent(t, HistoryList(sampleHistory(), false)), 1)

	wd, err := os.Getwd()
	require.NoError(t, err)
	css := "file://" + filepath.Join(wd, "..", "..", "..", "static", "css", "admin.css")

	sample := flash.NewSuccess("Objective moved")
	sample.UndoEntry = 3
	toasts := renderComponent(t, brand.ToastKit()) +
		`<template id="sample-toast">` + renderComponent(t, Toast(*sample)) + `</template>`

	doc := fmt.Sprintf(`<!DOCTYPE html>
<html lang="en" data-theme="dracula">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="%s">
</head>
<body class="bg-base-200 min-h-screen"><div id="alerts" class="toasts" aria-live="polite"></div>%s<div id="app"><main>%s</main></div>
<script>
// selfTest exercises script behaviour that Go tests cannot see.
function selfTest(picks) {
  var out = [];
  var redo = Array.from(picks).find(function (p) { return p.dataset.verb === 'Redo'; });
  redo.click();
  var more = redo.closest('[data-history-row]').querySelector('[data-history-more]');
  out.push('opened=' + !more.hidden);
  out.push('button=' + more.querySelector('[data-history-do]').textContent);
  out.push('entry=' + more.querySelector('[data-history-do]').dataset.entry);
  out.push('lines=' + more.querySelectorAll('li').length);
  var blocked = Array.from(picks).find(function (p) { return p.dataset.blockedAt; });
  blocked.click();
  out.push('blocked=' + blocked.closest('[data-history-row]').querySelector('[data-reason]').textContent);
  out.push('rowTime=' + document.querySelector('[data-history-row] time[data-row-time]').textContent);
  out.push('rowTimeTitle=' + document.querySelector('[data-history-row] time[data-row-time]').title);
  out.push('status=' + document.querySelector('[data-status]').title);
  out.push('edits=' + Array.from(document.querySelectorAll('details time')).map(function (t) { return t.textContent; }).join(' | '));
  out.push('headings=' + document.querySelectorAll('#history-list li[role=presentation]').length);
  out.push('redoRowClosed=' + more.hidden);
  sessionStorage.setItem('rapua.history.after', JSON.stringify({ entry: 7, redo: false, drawer: true }));
  document.dispatchEvent(new Event('DOMContentLoaded'));
  var fromDrawer = document.querySelector('#alerts .toast-item:last-child');
  out.push('drawerAlert=' + (fromDrawer ? fromDrawer.textContent : 'nothing') + ' undo=' + !!(fromDrawer && fromDrawer.querySelector('#toast-undo')));
  document.getElementById('alerts').innerHTML = '';
  document.querySelector('[data-history-close]').click();
  sessionStorage.setItem('rapua.history.after', JSON.stringify({ entry: 9, redo: false }));
  document.dispatchEvent(new Event('DOMContentLoaded'));
  var announced = document.querySelector('#alerts .toast-item');
  out.push('announced=' + (announced ? announced.textContent : 'nothing'));
  out.push('announcedRedo=' + (announced && announced.querySelector('#toast-undo') ? announced.querySelector('#toast-undo').getAttribute('hx-vals') : 'none'));
  out.push('drawerStayedShut=' + !document.getElementById('history-drawer').hasAttribute('data-open'));
  var pre = document.createElement('pre');
  pre.id = 'selftest';
  pre.textContent = out.join('\n');
  document.body.appendChild(pre);
}
document.addEventListener('DOMContentLoaded', function () {
  // selfTest fires this event again, which must not repeat the setup.
  if (window.__shellRan) return;
  window.__shellRan = true;
  var h = location.hash;
  if (h.indexOf('light') > -1) document.documentElement.setAttribute('data-theme', 'cupcake');
  var list = document.getElementById('history-list');
  document.body.dispatchEvent(new CustomEvent('htmx:afterSwap', { detail: { target: list } }));
  if (h.indexOf('closed') === -1) document.querySelector('[data-history-open]').click();
  var picks = document.querySelectorAll('[data-history-pick]');
  var pin = /pin(\d+)/.exec(h);
  if (pin) picks[Number(pin[1])].click();
  var hover = /hover(\d+)/.exec(h);
  if (hover) picks[Number(hover[1])].dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
  if (h.indexOf('toast') > -1) document.getElementById('alerts').append(document.getElementById('sample-toast').content.querySelector('.toast-item').cloneNode(true));
  if (h.indexOf('edits') > -1) document.querySelector('details').open = true;
  if (h.indexOf('blocked') > -1) picks[picks.length - 1].dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
  if (h.indexOf('selftest') > -1) selfTest(picks);
});
</script>
</body>
</html>`, css, toasts, page)
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
}

func TestToast_OffersToUndoWhenItNamesARow(t *testing.T) {
	offered := flash.NewSuccess("Objective moved")
	offered.UndoEntry = 42

	with := renderComponent(t, Toast(*offered))
	without := renderComponent(t, Toast(*flash.NewSuccess("Objective moved")))

	assert.Contains(t, with, `hx-post="/admin/history/undo"`)
	assert.Contains(t, with, `entry&#34;: 42`)
	assert.Contains(t, with, `id="toast-undo"`)
	assert.NotContains(t, without, "toast-undo")
}

// The Start and Complete pages have no drawer, but a toast's Undo there still
// answers with an event that only the history script handles.
func TestSystemPageEditor_CarriesTheScriptThatAnswersAToastUndo(t *testing.T) {
	page := renderComponent(t, SystemPageEditor(services.QuestLint{}, "", EditPageData{PageType: "start"}))

	assert.Contains(t, page, "history-undone")
}

func TestHistory_ABulkChangeLeadsWithItsNoteAsPlainText(t *testing.T) {
	var page bytes.Buffer
	require.NoError(t, HistoryList([]HistoryRow{{
		Summary: "10 blocks added", Text: "Bulk change via “Claude”: 10 blocks added",
		Via: "Claude", Note: "Added <a href=x>photos</a> to “The pier”", At: time.Now(),
	}}, false).Render(context.Background(), &page))

	html := page.String()
	assert.Contains(t, html, "<b>Claude</b>: Added &lt;a href=x&gt;photos&lt;/a&gt; to “The pier”")
	assert.Contains(t, html, `<span class="history-counts">10 blocks added</span>`)
	assert.NotContains(t, html, "Bulk change via")
}
