package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/api"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failing struct {
	api.GameService

	err error
}

func (f failing) ListGames(context.Context, services.Principal) ([]services.GameSummary, error) {
	return nil, f.err
}

type failure struct {
	Error struct {
		Code    string   `json:"code"`
		Message string   `json:"message"`
		Details []string `json:"details"`
	} `json:"error"`
}

func answer(t *testing.T, err error) (int, failure) {
	t.Helper()
	router := chi.NewRouter()
	api.NewHandler(slog.New(slog.DiscardHandler), failing{err: err}).Register(router)
	ctx := context.WithValue(context.Background(), contextkeys.UserKey, &models.User{ID: "u"})
	ctx = context.WithValue(ctx, contextkeys.APITokenKey, &models.APIToken{ID: "t"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/games", nil).WithContext(ctx))
	var body failure
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return rec.Code, body
}

func TestErrors_TheCallerCausedSayWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{services.ErrAPIGameNotFound, http.StatusNotFound, "not_found"},
		{services.ErrAPIGameScope, http.StatusForbidden, "forbidden_game"},
		{services.ErrAPIScope, http.StatusForbidden, "forbidden_scope"},
		{services.ErrAPILiveScope, http.StatusForbidden, "forbidden_scope"},
		{services.ErrAPIOnlyLiveScope, http.StatusForbidden, "forbidden_scope"},
		{services.ErrAPITemplate, http.StatusForbidden, "template"},
		{services.ErrAPIObjectiveNotFound, http.StatusNotFound, "not_found"},
		{services.ErrAPIOneChange, http.StatusBadRequest, "invalid_request"},
		{services.ErrAPINameRequired, http.StatusBadRequest, "invalid_request"},
		{services.ErrPlanInvalid, http.StatusConflict, "plan_invalid"},
		{services.ErrPlanExpired, http.StatusConflict, "plan_expired"},
		{services.ErrPlanStale, http.StatusConflict, "plan_stale"},
		{services.ErrAPIUnpublished, http.StatusConflict, "unpublished_edits"},
		{services.ErrPlanNoKey, http.StatusServiceUnavailable, "plans_unavailable"},
	} {
		status, body := answer(t, fmt.Errorf("wrapped: %w", tc.err))
		assert.Equal(t, tc.status, status, tc.code)
		assert.Equal(t, tc.code, body.Error.Code)
		assert.NotEmpty(t, body.Error.Message, tc.code)
	}
}

func TestErrors_AnInvalidDocumentListsWhatIsWrong(t *testing.T) {
	status, body := answer(t, &services.InvalidDocumentError{Diagnostics: []string{"structure: no"}})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, "invalid_document", body.Error.Code)
	assert.Equal(t, []string{"structure: no"}, body.Error.Details)
}

func TestErrors_AFaultKeepsItsDetailToTheLog(t *testing.T) {
	status, body := answer(t, errors.New("no such column: secret"))
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Equal(t, "server_error", body.Error.Code)
	assert.NotContains(t, body.Error.Message, "secret")
}
