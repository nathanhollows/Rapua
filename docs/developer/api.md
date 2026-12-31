---
title: "API"
sidebar: true
order: 25
tag: updated
tag_until: 2027-01-14
---

# API

The game API reads, creates and changes games with an API token. The same operations are offered as MCP tools at `/mcp`. Users make tokens under Settings → API access; see [API access](/docs/user/api-access) for what each permission means.

Every request sends `Authorization: Bearer rapua_…`. Session cookies are ignored. Each token may make 120 requests a minute, shared between the API and MCP.

## Endpoints

Public, no token:

| Method | Path | |
|---|---|---|
| GET | `/api/v8/spec` | The [game spec](game-spec) as JSON. |
| POST | `/api/v8/lint` | Lints a document without saving it. |

With a token:

| Method | Path | Permission | Body |
|---|---|---|---|
| GET | `/api/v8/me` | | |
| GET | `/api/v8/games` | `games:read` or `templates:read` | |
| GET | `/api/v8/games/{id}` | `games:read` | |
| GET | `/api/v8/games/{id}/outline` | `games:read` | |
| GET | `/api/v8/games/{id}/objectives/{id or slug}` | `games:read` | |
| GET | `/api/v8/games/{id}/lint` | `games:read` | |
| POST | `/api/v8/games` | `games:create` | a game document |
| POST | `/api/v8/games/{id}/plan` | `games:update` or `games:update_live` | `{"edits": […], "note": "…", "allow_live": false}` |
| POST | `/api/v8/games/{id}/apply` | `games:update` or `games:update_live` | `{"edits": […], "plan_token": "…"}` |
| GET | `/api/v8/games/{id}/unpublished` | `games:update` or `games:update_live` | |
| POST | `/api/v8/games/{id}/publish` | `games:update_live` | `{"seen": "…", "reason": "…"}` |
| POST | `/api/v8/games/{id}/duplicate` | `games:create` | `{"name": "…"}` |
| POST | `/api/v8/games/{id}/template` | `templates:create` | `{"name": "…"}` |

No permission implies another. `games:update` changes games that are not running, and `games:update_live` changes those that are, checked again when the plan is applied. `/games` lists games with `games:read` and templates with `templates:read`, and reading or linting a template needs `templates:read` instead of `games:read`. Planning a change needs the ids from `GET /games/{id}`, so a token that changes games usually needs `games:read` too. The API never changes a template.

`/games` gives each game's `last_edited` and `runs`, to tell apart games of the same name. `runs` counts teams: `total` includes codes nobody has used, `started` is those that pressed start, and `playing_now` is those that have not finished and did something in the last hour.

The outline gives each block's opening words as `text`. Read the objective for the rest.

`duplicate` makes a new game from a copy, without any teams. Duplicating a template also needs `templates:read`.

## Plan and apply

A change to an existing game is planned, then applied.

1. `GET /games/{id}/outline` for the structure, settings and ids, and `GET /games/{id}/objectives/{id}` for the content you need.
2. `POST /games/{id}/plan` with your [edits](#edits). The response lists the changes, the damage (`runs` as above, `runs_with_progress_on_removed`, `live`), warnings, and blockers. With no blockers it carries a `plan_token`, valid for 30 minutes.
3. `POST /games/{id}/apply` with the same edits and the `plan_token`. The response gives the History entry it made, and lists the id of every objective and block it `added`. A `warning` in it means the change was made but History could not record it: tell someone, and don't apply it again.

A plan says no with blockers, not an error status, so it answers 200 either way.

`note` is optional: plain text, at most 200 characters, saying what the change does and why. The History entry leads with it, so whoever reads or undoes the change later knows what it was for. Send it with the plan; the plan token carries it to apply. A plan of five or more changes without one warns.

Plan warnings are only those the change adds. `GET /games/{id}/lint` lists the rest.

### Edits

`edits` is a list of changes to parts of the game, made in order. Everything they don't name is left alone. If one can't be made, none are, and the error names it: `edits[2]`.

| `op` | Fields | |
|---|---|---|
| `set` | `target`, `fields` | Changes only the fields named. `null` clears one. |
| `add` | `objective`, `block`, `objectives` or `blocks`, and a place | Adds something new. Leave ids off it. The plurals take a list and keep its order. |
| `move` | `target` and a place | Moves an objective with everything in it, or a block. Ids and teams' progress are kept. |
| `remove` | `target` | Removes an objective with everything in it, or a block. |

`target` is an objective's id or slug, or a block's id. An edit can use the slug of an objective added earlier in the list. Without a `target`, `set` changes the game's own `name` and `settings`.

A place is one of:

- `before` or `after`: the id of a block, or the id or slug of an objective, to put it beside.
- `into`: the objective to put it last in. For a block, add `list`: `proof` or `reveal`. A block can also go into `start` or `finish`, with no `list`.

```json
{
  "edits": [
    {"op": "set", "fields": {"settings": {"enable_points": false}}},
    {"op": "add", "objective": {"slug": "harbour", "title": "The harbour", "routing": "free_roam", "children_min": 2}, "after": "welcome"},
    {"op": "move", "target": "pier", "into": "harbour"},
    {"op": "set", "target": "pier", "fields": {"title": "Find the old pier"}},
    {"op": "add", "block": {"type": "text", "content": "Well spotted."}, "into": "pier", "list": "reveal"},
    {"op": "remove", "target": "3e741c0f-9a49-4fd3-9081-a89795eacc5e"}
  ]
}
```

`set` replaces a list inside a block whole, such as a checklist's `items`. Keep the ids of the items that stay.

### Whole documents

To rewrite a game, send `document` in place of `edits`: the whole document from `GET /games/{id}`, changed. Anything left out is removed, and anything a person changed since you read it is put back, so prefer edits.

With a document:


- Every existing objective must keep the `id` that `get` returned. An objective without one whose slug matches an existing objective is a blocker, as is an id the game does not have.
- A new objective or block has no id.
- A block that loses its id is deleted and recreated, which loses teams' progress on it. The plan warns when a new block takes the place of a removed one of the same type.
- A block cannot change type. Leave the id off to replace it.
- Leaving out `description`, `draft`, `pass_through` or `secret` keeps the stored value.

### What makes a plan fail

The `plan_token` is signed, not stored. It binds the token, the game, the exact edits or document, and the game's content and latest History entry when planned. Apply refuses it if:

- the edits or document differ from those planned (`plan_invalid`)
- it is older than 30 minutes (`plan_expired`)
- the game's content changed since: any edit to its name, scoring settings, pages, objectives or blocks (`plan_stale`). Players playing does not count. An edit that was undone or put back still counts, so a plan cannot redo what a person undid.
- the plan asked for `allow_live` on a running game and other edits are now waiting (`unpublished_edits`)

Each apply is recorded as one History entry with `via` set to the token's name. It never stacks or merges with other entries, so a person can undo it as a unit. Unrecorded edits made before the apply are recorded under their author first, so they are never folded into it.

If the change is made but History cannot record it, apply still answers 200, without a `history_entry_id` and with a `warning` saying so. Do not retry it.

## Publishing

A change to a running game is saved, but teams keep the old version until it is published. `apply` answers `"published": false` while anything is waiting.

Plan with `"allow_live": true` to publish the change as it is applied. That is blocked while other edits are waiting, as it would publish them too.

`GET /games/{id}/unpublished` lists what is waiting, with a `seen` value. Send it to `POST /games/{id}/publish` to publish exactly that list, with an optional `reason` for History. If the list has changed since, the answer is `changed_since_review`.

## Errors

Errors look like `{"error": {"code": "…", "message": "…", "details": …}}`.

| Status | Code | |
|---|---|---|
| 400 | `invalid_json`, `invalid_request` | The body could not be read, or is missing a field. |
| 401 | `unauthorized` | No token, or a revoked one. |
| 403 | `forbidden_scope` | The token lacks the permission. |
| 403 | `forbidden_game` | The token does not reach this game. |
| 403 | `template` | Templates cannot be changed. |
| 404 | `not_found` | No such game, or not yours. |
| 409 | `plan_invalid`, `plan_expired`, `plan_stale`, `unpublished_edits`, `changed_since_review` | See above. |
| 413 | `too_large` | The body is over 5 MB. |
| 422 | `invalid_document` | Lint errors, unknown fields, blocks that cannot be read, or an edit that cannot be made, listed in `details`. |
| 503 | `plans_unavailable` | The server has no `SESSION_KEY`, so it cannot sign plans. |

## MCP

`/mcp` serves the streamable HTTP transport, statelessly, behind the same token. Its tools are `whoami`, `get_spec`, `lint_document`, `list_games`, `get_game`, `get_outline`, `get_objective`, `lint_game`, `get_unpublished`, `publish_game`, `plan_update`, `apply_update`, `create_game`, `duplicate_game` and `save_as_template`, and the spec is the resource `rapua://spec/v8`. The server's instructions tell agents to show a plan and wait for a person's go-ahead before removing content or changing a running game.

The tools call `services.GameAPIService`, as the JSON handlers do, so both enforce the same rules.
