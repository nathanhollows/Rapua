// Package mcpserver offers the game API as Model Context Protocol tools at /mcp.
//
// The tools call the same service as the JSON API, in process, so a token can
// do exactly the same things through either.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/api"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/internal/specgen"
)

const specURI = "rapua://spec/v8"

// instructions is what an agent reads before any tool. It carries the
// workflow, since nothing else tells the agent when to stop and ask.
const instructions = `Rapua builds location-based quest games. Each game is a JSON document; read the spec (get_spec, or the rapua://spec/v8 resource) before writing one.

To change a game:
1. get_outline for its structure, settings and ids, then get_objective for the objectives you will change. get_game returns everything, and is large.
2. plan_update with edits: a list of small changes, made in order, that leave everything else alone. Always add a note saying what the change does and why, in plain words and at most 200 characters, such as "Shortened the harbour clues, because teams were running out of time". History shows it beside the change, where counts alone would not say what happened. The plan lists each change, what it would cost players, and anything blocking it.
3. Show the plan to the person. Get their explicit go-ahead before applying anything that removes content or touches a game that is running.
4. apply_update with the same edits and the plan_token. A plan expires after 30 minutes, and is refused if the game changed since. The answer lists the ids of everything added, and says whether teams have the change.

A running game holds changes back until they are published, so "published": false means teams still see the old version: say so. Planning with allow_live publishes the change as it is applied. Otherwise the person publishes from Rapua, or you call get_unpublished, show them the whole list (it may include their own unfinished edits), and publish_game once they agree.

Edits look like this. Targets are ids, or slugs for objectives:
- {"op": "set", "fields": {"name": "Harbour walk", "settings": {"enable_points": false}}} changes the game's own settings.
- {"op": "set", "target": "pier", "fields": {"title": "Find the pier", "routing": "free_roam", "children_min": 2}} changes an objective. Only the fields named change, and null clears one.
- {"op": "set", "target": "<block id>", "fields": {"prompt": "What colour is it?", "points": 20}} changes a block.
- {"op": "add", "block": {"type": "text", "content": "Well spotted."}, "into": "pier", "list": "reveal"} adds a block. Use into "start" or "finish", without a list, for those pages. For several, send "blocks": [...] in place of "block", and they go in together in that order.
- {"op": "add", "objective": {"slug": "harbour", "title": "The harbour", "routing": "ordered"}, "after": "pier"} adds an objective. Later edits can use its slug. "objectives": [...] adds several.
- {"op": "move", "target": "pier", "into": "harbour"} moves an objective with everything in it. Blocks move the same way, and keep teams' progress.
- {"op": "remove", "target": "<id>"} removes an objective with everything in it, or a block.
To reorder, move with before or after. Move things rather than removing and adding them again, which loses teams' progress.

A plan also takes a whole document in place of edits, for a rewrite. Start from get_game and keep every "id": an objective without its id is refused, and a block without its id is deleted and recreated. Anything left out is removed.

Make one plan per coherent change (a section, a rename pass) rather than one large rewrite: each apply is one entry in the game's History, which the person can undo as a unit.

Images are linked by URL, and a link can stop working. Checking that one still loads is optional: worth it only when it seems relevant, such as on a game that hasn't been touched in a long time. A missing image shows as broken in the editor's phone view, where the person can spot it.

There is no way to playtest a game from here. Starting a run spends one of the person's credits, so leave that to them.`

// New returns the /mcp handler. It must sit behind middlewares.APITokenAuth.
func New(logger *slog.Logger, games api.GameService) http.Handler {
	cache := mcp.NewSchemaCache()
	return mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		p, ok := api.Principal(r)
		if !ok {
			logger.ErrorContext(r.Context(), "mcp: reached without a token", "path", r.URL.Path)
			return nil
		}
		return newServer(logger, games, p, cache)
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// The default is smaller than the API's, so a large game would work
		// through one and not the other.
		MaxRequestBodyBytes: api.MaxBodyBytes,
		// The guard is for unauthenticated local servers a web page could reach.
		// This one needs a token, and behind a reverse proxy every request
		// arrives on localhost with the public host name, which it would refuse.
		DisableLocalhostProtection: true,
	})
}

// newServer is built per request, so each tool acts for that request's token.
func newServer(logger *slog.Logger, games api.GameService, p services.Principal, cache *mcp.SchemaCache) *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "rapua", Title: "Rapua"},
		&mcp.ServerOptions{Instructions: instructions, SchemaCache: cache},
	)
	t := tools{logger: logger, games: games, p: p}

	server.AddResource(&mcp.Resource{
		URI: specURI, Name: "spec", MIMEType: "application/json",
		Description: "The Rapua v8 game document spec.",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		spec, err := specgen.GenerateJSON()
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
			{URI: specURI, MIMEType: "application/json", Text: string(spec)},
		}}, nil
	})

	mcp.AddTool(server, readOnly("whoami",
		"Says which token this is, what it may do, and whether it reaches all games."), t.whoami)
	mcp.AddTool(server, readOnly("get_spec",
		"Returns the game document spec: every field, block type and lint rule."), t.getSpec)
	mcp.AddTool(server, readOnly("lint_document",
		"Checks a game document without saving it. Use it while drafting."), t.lintDocument)
	mcp.AddTool(server, readOnly("list_games",
		"Lists the games this token can reach, with id, name, status, when each was last edited, and how many "+
			"teams it has. Templates are marked."), t.listGames)
	mcp.AddTool(server, readOnly(
		"get_game",
		"Returns a game's whole document, which can be large. Use get_outline and get_objective for most changes.",
	), t.getGame)
	mcp.AddTool(server, readOnly("get_outline",
		"Returns a game's settings, start and finish pages, and objectives in order, with each block's type, id and "+
			"opening words. Start most changes here."), t.getOutline)
	mcp.AddTool(server, readOnly("get_objective",
		"Returns one objective in full, with its blocks, and names its parent and children."), t.getObjective)
	mcp.AddTool(server, readOnly("lint_game",
		"Lints a saved game. Error paths point into the document get_game returns."), t.lintGame)
	mcp.AddTool(server, &mcp.Tool{
		Name: "plan_update",
		Description: "Plans a change to a game without making it. Send edits, or a whole document to rewrite the game. " +
			"Returns the changes, what they cost players, warnings, and blockers. With no blockers it returns a " +
			"plan_token for apply_update. A running game's change waits to be published unless allow_live is true, " +
			"which needs the person's go-ahead.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, t.planUpdate)
	mcp.AddTool(server, &mcp.Tool{
		Name: "apply_update",
		Description: "Makes a planned change. Send the same edits or document you planned with, and its plan_token. " +
			"Confirm with the person first if the plan removes anything or the game is running.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true)},
	}, t.applyUpdate)
	mcp.AddTool(server, readOnly("get_unpublished",
		"Lists edits a game holds that its teams have not been given, with the seen value publish_game needs."),
		t.getUnpublished)
	mcp.AddTool(server, &mcp.Tool{
		Name: "publish_game",
		Description: "Gives teams everything get_unpublished listed. Show the person that list and get their " +
			"go-ahead first. Needs a token that may change running games.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true)},
	}, t.publishGame)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_game",
		Description: "Creates a new game from a document. It needs no plan: nothing existing changes.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false)},
	}, t.createGame)
	mcp.AddTool(server, &mcp.Tool{
		Name: "duplicate_game",
		Description: "Makes a new game from a copy of a game or template, with the given name and no teams. " +
			"Use it to try a large change on a copy first.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false)},
	}, t.duplicateGame)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "save_as_template",
		Description: "Saves a copy of a game as a new template with the given name. The game is unchanged.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false)},
	}, t.saveAsTemplate)
	return server
}

func readOnly(name, description string) *mcp.Tool {
	return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}
}

func ptr[T any](v T) *T { return &v }

type tools struct {
	logger *slog.Logger
	games  api.GameService
	p      services.Principal
}

type none struct{}

type gameInput struct {
	GameID string `json:"game_id" jsonschema:"the game's id, from list_games"`
}

// Documents arrive as plain objects: the spec, not a schema here, says what
// they hold, and a schema inferred from the Go types would be both huge and stricter
// than the lint that explains mistakes.
type documentInput struct {
	Document map[string]any `json:"document" jsonschema:"a whole game document"`
}

type objectiveInput struct {
	GameID    string `json:"game_id"   jsonschema:"the game's id"`
	Objective string `json:"objective" jsonschema:"the objective's id or slug"`
}

type planInput struct {
	GameID    string         `json:"game_id"              jsonschema:"the game's id"`
	Edits     []game.Edit    `json:"edits,omitempty"      jsonschema:"changes to make in order, leaving the rest of the game alone"`
	Document  map[string]any `json:"document,omitempty"   jsonschema:"instead of edits: the whole game document, edited from get_game"`
	AllowLive bool           `json:"allow_live,omitempty" jsonschema:"publish a running game's change to teams as soon as it is applied; ask the person first"`
	Note      string         `json:"note,omitempty"       jsonschema:"what this change does and why, in plain words for the person reading the game's History; at most 200 characters"`
}

type applyInput struct {
	GameID    string         `json:"game_id"            jsonschema:"the game's id"`
	Edits     []game.Edit    `json:"edits,omitempty"    jsonschema:"the same edits you planned with"`
	Document  map[string]any `json:"document,omitempty" jsonschema:"the same document you planned with"`
	PlanToken string         `json:"plan_token"         jsonschema:"the plan_token plan_update returned"`
}

type publishInput struct {
	GameID string `json:"game_id"          jsonschema:"the game's id"`
	Seen   string `json:"seen"             jsonschema:"the seen value from get_unpublished"`
	Reason string `json:"reason,omitempty" jsonschema:"why, for the person reading History; at most 200 characters"`
}

type copyInput struct {
	GameID string `json:"game_id" jsonschema:"the game to copy"`
	Name   string `json:"name"    jsonschema:"the copy's name"`
}

func (t tools) whoami(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
	return nil, map[string]any{
		"user": t.p.User.Name, "token": t.p.Token.Name,
		"scopes": t.p.Token.Scopes, "all_games": t.p.Token.AllQuests,
	}, nil
}

func (t tools) getSpec(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
	spec, err := specgen.GenerateJSON()
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(spec)}}}, nil, nil
}

func (t tools) lintDocument(
	_ context.Context,
	_ *mcp.CallToolRequest,
	in documentInput,
) (*mcp.CallToolResult, any, error) {
	data, err := json.Marshal(in.Document)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, services.LintDocument(data), nil
}

func (t tools) listGames(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
	games, err := t.games.ListGames(ctx, t.p)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, map[string]any{"games": games}, nil
}

func (t tools) getGame(ctx context.Context, _ *mcp.CallToolRequest, in gameInput) (*mcp.CallToolResult, any, error) {
	doc, err := t.games.GetGame(ctx, t.p, in.GameID)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, doc, nil
}

func (t tools) getOutline(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in gameInput,
) (*mcp.CallToolResult, any, error) {
	outline, err := t.games.GetOutline(ctx, t.p, in.GameID)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, outline, nil
}

func (t tools) getObjective(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in objectiveInput,
) (*mcp.CallToolResult, any, error) {
	view, err := t.games.GetObjective(ctx, t.p, in.GameID, in.Objective)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, view, nil
}

func (t tools) lintGame(ctx context.Context, _ *mcp.CallToolRequest, in gameInput) (*mcp.CallToolResult, any, error) {
	result, err := t.games.LintGame(ctx, t.p, in.GameID)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, result, nil
}

func (t tools) duplicateGame(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in copyInput,
) (*mcp.CallToolResult, any, error) {
	created, err := t.games.DuplicateGame(ctx, t.p, in.GameID, in.Name)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, created, nil
}

func (t tools) planUpdate(ctx context.Context, _ *mcp.CallToolRequest, in planInput) (*mcp.CallToolResult, any, error) {
	change, err := t.change(in.Document, in.Edits)
	if err != nil {
		return nil, nil, err
	}
	plan, err := t.games.PlanUpdate(ctx, t.p, in.GameID, change,
		services.PlanOptions{AllowLive: in.AllowLive, Note: in.Note})
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, plan, nil
}

func (t tools) applyUpdate(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in applyInput,
) (*mcp.CallToolResult, any, error) {
	change, err := t.change(in.Document, in.Edits)
	if err != nil {
		return nil, nil, err
	}
	applied, err := t.games.ApplyUpdate(ctx, t.p, in.GameID, change, in.PlanToken)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, applied, nil
}

func (t tools) createGame(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in documentInput,
) (*mcp.CallToolResult, any, error) {
	doc, err := t.decode(in.Document)
	if err != nil {
		return nil, nil, err
	}
	created, err := t.games.CreateGame(ctx, t.p, doc)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, created, nil
}

func (t tools) saveAsTemplate(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in copyInput,
) (*mcp.CallToolResult, any, error) {
	template, err := t.games.SaveAsTemplate(ctx, t.p, in.GameID, in.Name)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, template, nil
}

func (t tools) change(document map[string]any, edits []game.Edit) (services.GameChange, error) {
	change := services.GameChange{Edits: edits}
	if document == nil {
		return change, nil
	}
	doc, err := t.decode(document)
	change.Document = doc
	return change, err
}

func (t tools) decode(raw map[string]any) (*game.GameDoc, error) {
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, t.fail(err)
	}
	doc, err := services.DecodeGameDoc(data)
	if err != nil {
		return nil, t.fail(err)
	}
	return doc, nil
}

// fail turns a service error into what the agent reads. Errors the agent can
// act on pass through; anything else is logged and kept from it.
func (t tools) fail(err error) error {
	var invalid *services.InvalidDocumentError
	if errors.As(err, &invalid) {
		data, _ := json.Marshal(invalid.Diagnostics)
		return fmt.Errorf("what you sent has errors; fix them and try again: %s", data)
	}
	if api.Expected(err) {
		return err
	}
	t.logger.Error("mcp: tool failed", "token", t.p.Token.ID, "error", err)
	return errors.New("something went wrong on Rapua's side")
}

func (t tools) getUnpublished(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in gameInput,
) (*mcp.CallToolResult, any, error) {
	unpublished, err := t.games.GetUnpublished(ctx, t.p, in.GameID)
	if err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, unpublished, nil
}

func (t tools) publishGame(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	in publishInput,
) (*mcp.CallToolResult, any, error) {
	if err := t.games.Publish(ctx, t.p, in.GameID, in.Seen, in.Reason); err != nil {
		return nil, nil, t.fail(err)
	}
	return nil, map[string]any{"published": true}, nil
}
