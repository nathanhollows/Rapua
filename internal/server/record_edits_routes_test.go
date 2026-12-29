package server //nolint:testpackage // The router is assembled by an unexported function.

import (
	"net/http"
	"reflect"
	"sort"
	"testing"

	"github.com/go-chi/chi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unrecorded lists every admin route that writes something yet is left out of
// the history. Each one must change nothing the quest's export holds, else an
// edit through it is credited to whoever edits next.
var unrecorded = map[string]string{
	"POST /admin/history/undo":                    "records itself under the same lock",
	"POST /admin/publish":                         "releases edits already recorded",
	"POST /admin/history/restore":                 "records itself under the same lock",
	"POST /admin/runs/add":                        "runs are not part of the quest",
	"DELETE /admin/runs/{runCode}":                "runs are not part of the quest",
	"POST /admin/quests/new":                      "a new quest records its creation",
	"POST /admin/quests/import":                   "a new quest records its creation",
	"POST /admin/quests/import/check":             "changes nothing",
	"POST /admin/quests/{id}":                     "only lists quests",
	"POST /admin/quests/delete":                   "the history goes with the quest",
	"POST /admin/quests/duplicate":                "a new quest records its creation",
	"POST /admin/markdown/preview":                "changes nothing",
	"POST /admin/schedule/":                       "the schedule is not part of the export",
	"POST /admin/notify/all":                      "notifications are not part of the quest",
	"POST /admin/notify/team":                     "notifications are not part of the quest",
	"POST /admin/facilitator/create-link":         "links are not part of the quest",
	"POST /admin/templates/create":                "a new template records its creation",
	"DELETE /admin/templates/":                    "the history goes with the template",
	"POST /admin/templates/launch":                "a new quest records its creation",
	"POST /admin/templates/launch-from-link":      "a new quest records its creation",
	"POST /admin/templates/{id}/share":            "share links are not part of the export",
	"POST /admin/media/upload":                    "an upload is not part of the export until a block uses it",
	"POST /admin/settings/profile":                "the account, not a quest",
	"POST /admin/settings/security":               "the account, not a quest",
	"POST /admin/settings/api":                    "the account, not a quest",
	"POST /admin/settings/api/{id}/revoke":        "the account, not a quest",
	"DELETE /admin/settings/delete-account":       "the account, not a quest",
	"POST /admin/credits/purchase/create-session": "the account, not a quest",
}

func TestAdminRoutes_EveryWriteIsRecordedOrListedAsSafe(t *testing.T) {
	h := newHistoryRig(t)
	mux, ok := h.router.(chi.Routes)
	require.True(t, ok)
	recording := reflect.ValueOf(editRecording{}.wrap).Pointer()

	var missing, stale []string
	seen := map[string]bool{}
	require.NoError(t, chi.Walk(mux, func(
		method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler,
	) error {
		if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
			return nil
		}
		key := method + " " + route
		seen[key] = true
		recorded := false
		for _, mw := range mws {
			if reflect.ValueOf(mw).Pointer() == recording {
				recorded = true
			}
		}
		if _, listed := unrecorded[key]; !recorded && !listed {
			missing = append(missing, key)
		}
		return nil
	}))
	for key := range unrecorded {
		if !seen[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)

	assert.Empty(t, missing, "wrap these in editRecording, or list them in unrecorded with the reason")
	assert.Empty(t, stale, "these routes no longer exist")
}
