package middlewares_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
)

type recorderSpy struct {
	steps       *[]string
	baselineErr error
	recordErr   error
}

func (s recorderSpy) Lock(questID string) func() {
	*s.steps = append(*s.steps, "lock "+questID)
	return func() { *s.steps = append(*s.steps, "unlock") }
}

func (s recorderSpy) EnsureBaseline(_ context.Context, questID, userID string) error {
	*s.steps = append(*s.steps, "baseline "+questID+" "+userID)
	return s.baselineErr
}

func (s recorderSpy) Record(_ context.Context, questID, userID string) (bool, error) {
	*s.steps = append(*s.steps, "record "+questID+" "+userID)
	return true, s.recordErr
}

func recordingRequest(
	t *testing.T, method string, spy recorderSpy, questOf middlewares.QuestOf, user *models.User,
) []string {
	t.Helper()
	handler := middlewares.RecordQuestEdits(newTestLogger(t), spy, questOf,
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			*spy.steps = append(*spy.steps, "handler")
			w.WriteHeader(http.StatusOK)
		}))

	req := httptest.NewRequest(method, "/admin/objective/x", nil)
	if user != nil {
		req = req.WithContext(context.WithValue(req.Context(), contextkeys.UserKey, user))
	}
	handler.ServeHTTP(httptest.NewRecorder(), req)
	return *spy.steps
}

func newSpy() recorderSpy {
	steps := []string{}
	return recorderSpy{steps: &steps}
}

// Without the lock, a second request could be credited with the first one's edit.
func TestRecordQuestEdits_BaselineThenEditThenRecordUnderOneLock(t *testing.T) {
	user := &models.User{ID: "u", CurrentQuestID: "q"}

	steps := recordingRequest(t, http.MethodPost, newSpy(), middlewares.CurrentQuest, user)

	assert.Equal(t, []string{"lock q", "baseline q u", "handler", "record q u", "unlock"}, steps)
}

func TestRecordQuestEdits_ReadsPassStraightThrough(t *testing.T) {
	user := &models.User{ID: "u", CurrentQuestID: "q"}

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		steps := recordingRequest(t, method, newSpy(), middlewares.CurrentQuest, user)
		assert.Equal(t, []string{"handler"}, steps, method)
	}
}

func TestRecordQuestEdits_NoUserOrNoQuestRecordsNothing(t *testing.T) {
	assert.Equal(t, []string{"handler"},
		recordingRequest(t, http.MethodPost, newSpy(), middlewares.CurrentQuest, nil))
	assert.Equal(t, []string{"handler"},
		recordingRequest(t, http.MethodPost, newSpy(), middlewares.CurrentQuest, &models.User{ID: "u"}))
}

func TestRecordQuestEdits_RecordsAgainstTheQuestTheRouteNames(t *testing.T) {
	user := &models.User{ID: "u", CurrentQuestID: "open"}
	named := func(*http.Request, *models.User) string { return "named" }

	steps := recordingRequest(t, http.MethodPost, newSpy(), named, user)

	assert.Equal(t, []string{"lock named", "baseline named u", "handler", "record named u", "unlock"}, steps)
}

// The edit is already saved, so a recording failure must not fail the request.
func TestRecordQuestEdits_AFailureToRecordDoesNotFailTheRequest(t *testing.T) {
	user := &models.User{ID: "u", CurrentQuestID: "q"}
	spy := newSpy()
	spy.baselineErr = errors.New("disk full")
	spy.recordErr = errors.New("disk full")

	steps := recordingRequest(t, http.MethodPost, spy, middlewares.CurrentQuest, user)

	assert.Equal(t, []string{"lock q", "baseline q u", "handler", "record q u", "unlock"}, steps,
		"the handler still runs, and the lock is still released")
}
