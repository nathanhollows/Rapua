package server //nolint:testpackage // The API routes are assembled by an unexported function.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bearer struct {
	secret string
	next   http.RoundTripper
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.secret)
	return b.next.RoundTrip(req)
}

// connect speaks MCP to the rig over real HTTP, as Claude Code would.
func (rig *apiRig) connect(t *testing.T, secret string) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(rig.router)
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             srv.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: bearer{secret: secret, next: http.DefaultTransport}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func call(t *testing.T, session *mcp.ClientSession, name string, args any) (map[string]any, *mcp.CallToolResult) {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	var out map[string]any
	if !result.IsError {
		data, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, &out))
	}
	return out, result
}

func errorText(result *mcp.CallToolResult) string {
	if len(result.Content) == 0 {
		return ""
	}
	text, _ := result.Content[0].(*mcp.TextContent)
	if text == nil {
		return ""
	}
	return text.Text
}

func TestMCP_NeedsAToken(t *testing.T) {
	rig := newAPIRig(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestMCP_PlansAndAppliesAChange(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name:      "Claude",
		Scopes:    []string{models.ScopeGamesRead, models.ScopeGamesCreate, models.ScopeGamesUpdate},
		AllQuests: true,
	})
	session := rig.connect(t, secret)
	assert.Contains(t, session.InitializeResult().Instructions, "explicit go-ahead")

	tools, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	assert.ElementsMatch(t, []string{
		"whoami", "get_spec", "lint_document", "list_games", "get_game", "get_outline", "get_objective", "lint_game",
		"plan_update", "apply_update", "create_game", "duplicate_game",
		"save_as_template",
		"get_unpublished",
		"publish_game",
	}, names)

	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(gameJSON), &doc))
	created, result := call(t, session, "create_game", map[string]any{"document": doc})
	require.False(t, result.IsError, errorText(result))
	id, _ := created["id"].(string)

	stored, result := call(t, session, "get_game", map[string]any{"game_id": id})
	require.False(t, result.IsError, errorText(result))
	structure, _ := stored["structure"].(map[string]any)
	children, _ := structure["children"].([]any)
	require.Len(t, children, 1)
	children[0].(map[string]any)["title"] = "Find the old pier"

	plan, result := call(t, session, "plan_update", map[string]any{"game_id": id, "document": stored})
	require.False(t, result.IsError, errorText(result))
	token, _ := plan["plan_token"].(string)
	require.NotEmpty(t, token, plan["blockers"])

	applied, result := call(t, session, "apply_update",
		map[string]any{"game_id": id, "document": stored, "plan_token": token})
	require.False(t, result.IsError, errorText(result))
	assert.NotZero(t, applied["history_entry_id"])

	_, result = call(t, session, "apply_update",
		map[string]any{"game_id": id, "document": stored, "plan_token": token})
	require.True(t, result.IsError)
	assert.Contains(t, errorText(result), "changed since")
}

func TestMCP_ToolsKeepToTheTokensPermissions(t *testing.T) {
	rig := newAPIRig(t)
	session := rig.connect(
		t,
		rig.token(t, services.NewAPIToken{Name: "Reader", Scopes: []string{models.ScopeGamesRead}, AllQuests: true}),
	)

	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(gameJSON), &doc))
	_, result := call(t, session, "create_game", map[string]any{"document": doc})
	require.True(t, result.IsError)
	assert.Contains(t, errorText(result), "permission")

	_, result = call(t, session, "create_game", map[string]any{"document": map[string]any{"rapua": "v8"}})
	require.True(t, result.IsError, "the permission is checked before the document")
}

func TestMCP_SharesTheAPIsRateLimit(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{Name: "Busy", Scopes: []string{models.ScopeGamesRead}, AllQuests: true})
	for range apiRequestsPerToken {
		rig.get(t, "/api/v8/me", secret)
	}

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
}

func TestMCP_EditsPartOfAGame(t *testing.T) {
	rig := newAPIRig(t)
	session := rig.connect(t, rig.token(t, services.NewAPIToken{
		Name:      "Claude",
		Scopes:    []string{models.ScopeGamesRead, models.ScopeGamesCreate, models.ScopeGamesUpdate},
		AllQuests: true,
	}))
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(gameJSON), &doc))
	created, result := call(t, session, "create_game", map[string]any{"document": doc})
	require.False(t, result.IsError, errorText(result))
	id := created["id"]

	outline, result := call(t, session, "get_outline", map[string]any{"game_id": id})
	require.False(t, result.IsError, errorText(result))
	assert.Contains(t, outline, "structure")

	edits := []map[string]any{
		{"op": "set", "target": "pier", "fields": map[string]any{"title": "Find the old pier", "description": nil}},
		{"op": "add", "into": "pier", "list": "reveal", "block": map[string]any{"type": "text", "content": "Onwards."}},
	}
	plan, result := call(t, session, "plan_update",
		map[string]any{"game_id": id, "edits": edits, "note": "Clearer directions to the pier"})
	require.False(t, result.IsError, errorText(result))
	assert.Equal(t, []any{}, plan["blockers"], "none is an empty list, not null")
	_, result = call(t, session, "apply_update",
		map[string]any{"game_id": id, "edits": edits, "plan_token": plan["plan_token"]})
	require.False(t, result.IsError, errorText(result))

	view, result := call(t, session, "get_objective", map[string]any{"game_id": id, "objective": "pier"})
	require.False(t, result.IsError, errorText(result))
	objective, _ := view["objective"].(map[string]any)
	assert.Equal(t, "Find the old pier", objective["title"])

	lint, result := call(t, session, "lint_game", map[string]any{"game_id": id})
	require.False(t, result.IsError, errorText(result))
	assert.Equal(t, []any{}, lint["errors"])

	_, result = call(t, session, "plan_update", map[string]any{"game_id": id, "edits": []map[string]any{
		{"op": "remove", "target": "jetty"},
	}})
	require.True(t, result.IsError)
	assert.Contains(t, errorText(result), "edits[0]")
}

func TestMCPAndAPI_BothDuplicate(t *testing.T) {
	rig := newAPIRig(t)
	secret := rig.token(t, services.NewAPIToken{
		Name: "Claude", Scopes: []string{models.ScopeGamesRead, models.ScopeGamesCreate}, AllQuests: true,
	})
	session := rig.connect(t, secret)
	rec, created := rig.post(t, "/api/v8/games", secret, gameJSON)
	require.Equal(t, http.StatusCreated, rec.Code, created)
	id, _ := created["id"].(string)

	rec, copied := rig.post(t, "/api/v8/games/"+id+"/duplicate", secret, map[string]any{"name": "By API"})
	require.Equal(t, http.StatusCreated, rec.Code, copied)
	_, result := call(t, session, "duplicate_game", map[string]any{"game_id": copied["id"], "name": "By MCP"})
	require.False(t, result.IsError, errorText(result))
}
