---
title: "API"
sidebar: true
order: 25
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
| GET | `/api/v8/games/{id}/lint` | `games:read` | |
| POST | `/api/v8/games` | `games:create` | a game document |
| POST | `/api/v8/games/{id}/plan` | `games:update` or `games:update_live` | `{"document": …, "allow_live": false}` |
| POST | `/api/v8/games/{id}/apply` | `games:update` or `games:update_live` | `{"document": …, "plan_token": "…"}` |
| POST | `/api/v8/games/{id}/template` | `templates:create` | `{"name": "…"}` |

No permission implies another. `games:update` changes games that are not running, and `games:update_live` changes those that are, checked again when the plan is applied. `/games` lists games with `games:read` and templates with `templates:read`, and reading or linting a template needs `templates:read` instead of `games:read`. Planning a change needs the ids from `GET /games/{id}`, so a token that changes games usually needs `games:read` too. The API never changes a template.

## Plan and apply

A change to an existing game is planned, then applied.

1. `GET /games/{id}` and edit that document. Send the whole document, not a patch.
2. `POST /games/{id}/plan`. The response lists the changes, the damage (`runs`, `runs_with_progress_on_removed`, `live`), warnings, and blockers. With no blockers it carries a `plan_token`, valid for 30 minutes.
3. `POST /games/{id}/apply` with the same document and the `plan_token`. The response gives the History entry it made.

A plan says no with blockers, not an error status, so it answers 200 either way.

### Ids

- Every existing objective must keep the `id` that `get` returned. An objective without one whose slug matches an existing objective is a blocker, as is an id the game does not have.
- A new objective or block has no id.
- A block that loses its id is deleted and recreated, which loses teams' progress on it. The plan warns when a new block takes the place of a removed one of the same type.
- A block cannot change type. Leave the id off to replace it.
- Leaving out `description`, `draft`, `pass_through` or `secret` keeps the stored value.

### What makes a plan fail

The `plan_token` is signed, not stored. It binds the token, the game, the exact document, and the game's content and latest History entry when planned. Apply refuses it if:

- the document differs from the one planned (`plan_invalid`)
- it is older than 30 minutes (`plan_expired`)
- the game's content changed since: any edit to its name, scoring settings, pages, objectives or blocks (`plan_stale`). Players playing does not count. An edit that was undone or put back still counts, so a plan cannot redo what a person undid.
- the game is running and the plan was made without `allow_live` (`live_game`)

Each apply is recorded as one History entry with `via` set to the token's name. It never stacks or merges with other entries, so a person can undo it as a unit. Unrecorded edits made before the apply are recorded under their author first, so they are never folded into it.

If the change is made but History cannot record it, apply still answers 200, without a `history_entry_id` and with a `note` saying so. Do not retry it.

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
| 409 | `plan_invalid`, `plan_expired`, `plan_stale`, `live_game` | See above. |
| 413 | `too_large` | The body is over 5 MB. |
| 422 | `invalid_document` | Lint errors, unknown fields, or blocks that cannot be read, listed in `details`. |
| 503 | `plans_unavailable` | The server has no `SESSION_KEY`, so it cannot sign plans. |

## MCP

`/mcp` serves the streamable HTTP transport, statelessly, behind the same token. Its tools are `whoami`, `get_spec`, `lint_document`, `list_games`, `get_game`, `lint_game`, `plan_update`, `apply_update`, `create_game` and `save_as_template`, and the spec is the resource `rapua://spec/v8`. The server's instructions tell agents to show a plan and wait for a person's go-ahead before removing content or changing a running game.

The tools call `services.GameAPIService`, as the JSON handlers do, so both enforce the same rules.
