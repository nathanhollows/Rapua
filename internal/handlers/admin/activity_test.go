package admin //nolint:testpackage // Sets the handler's services directly.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/uptrace/bun/schema"
)

// The stats refresh carries the game card's line with it, so the two agree.
func TestActivityStats_RefreshesTheGameLineUnlessClosed(t *testing.T) {
	dbc, cleanup := setupObjectiveTestDB(t)
	defer cleanup()
	h := newObjectiveTestHandler(t, dbc)
	transactor := db.NewTransactor(dbc)
	states := repositories.NewBlockStateRepository(dbc)
	h.runService = services.NewRunService(
		transactor,
		repositories.NewRunRepository(dbc, nil),
		nil,
		states,
		repositories.NewObjectiveRepository(dbc),
		repositories.NewObjectiveContextCompletionRepository(dbc),
		repositories.NewSectionFinishRepository(dbc),
		repositories.NewBlockRepository(dbc, states),
		repositories.NewRunEventRepository(dbc),
		repositories.NewRunVariableRepository(dbc),
	)
	user := objectiveTestQuest(t, dbc)
	user.CurrentQuest.ID = user.CurrentQuestID

	stats := func() string {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/admin/activity/stats", nil)
		h.ActivityStats(w, withObjectiveUser(req, user))
		return w.Body.String()
	}

	assert.NotContains(t, stats(), `id="game-line"`, "a closed quest's card has no line")

	user.CurrentQuest.StartTime = schema.NullTime{Time: time.Now().Add(-time.Hour)}
	open := stats()
	assert.Contains(t, open, `id="game-line"`)
	assert.Contains(t, open, `hx-swap-oob="true"`)
}
