---
title: "API access"
sidebar: true
order: 16
tag: updated
tag_until: 2027-01-14
---

# API access

An API token lets another tool work on your games for you: an AI agent like Claude, or your own scripts. Make one under [Settings → API access](/admin/settings/api).

A token acts as you. It can only do what you choose when you make it, and only to the games you choose.

## What a token can do

Pick how far you trust it:

- **Look.** Reads your games and templates, and checks games for problems.
- **Build.** Also creates games, changes ones that aren't running, and saves games as templates. This suits most tools: its changes can be undone from History, and no team is playing when they're made.
- **Run.** Also changes games while teams are playing, and publishes those changes to them.
- **Custom.** Choose each permission yourself.

A token keeps the permissions it was made with. If a level gains one later, make a new token to get it.

### Custom permissions

Each permission allows one thing and nothing else.

- **Read games.** Reads a game's document and checks it for problems.
- **Create games.** From scratch, or as a copy of a game it reaches. A new game never changes anything that exists.
- **Change games that aren't running.** Games that are closed or scheduled. If one starts in the meantime, the change is refused.
- **Change running games.** Changes games while teams are playing, and publishes to them. A published change may cost a team progress, or remove the objective they were on.
- **Read templates.** All of your templates, whichever games the token reaches.
- **Save games as templates.** Copies a game into a new template. The game is unchanged.

Tools usually read a game before changing it, so tick **Read games** along with either kind of change.

A token can't start, schedule or delete games, and it can't see what players did, only how many teams a game has. It can't start a real playtest either: that spends a credit, so it stays with you.

## Which games

**All games** includes games you make later. **Selected games** reaches only the games you tick, plus any game the token creates itself.

## How changes are made

A tool can change just part of a game, such as one block, the order of objectives or whether points are on, and leaves the rest alone. A change is made in two steps. The tool first asks for a **plan**, which lists what would change, how many teams have progress on anything it removes, and whether the game is running. It then **applies** that exact plan. If you or anyone else edits the game in between, the plan is refused and has to be made again.

A tool connected over MCP is told to show you the plan and wait for your go-ahead before removing anything or changing a running game.

A change to a running game waits to be published, like your own edits, unless the tool asks for it to reach teams at once. It can't ask while other edits are waiting, as that would publish them too. A tool with permission to change running games can also list what is waiting and publish it, once you agree.

## Undoing a change

Each change made with a token is one entry in the game's History, named after the token: "Bulk change via Claude". Tools can add a short note on what they changed and why, and the entry then leads with that. The note is the tool's own account; the counts beneath it, and the list you see when you open the entry, are worked out by Rapua. Undo it there to put the whole change back. Removed objectives and blocks come back with teams' progress and uploads for 30 days.

On an objective's own History, the entry shows what it did to that objective, but it can only be undone from the game's History, as a whole.

## Connecting Claude Code

When you make a token, Rapua shows it once, with a command to connect Claude Code. It looks like this:

```sh
claude mcp add --transport http rapua https://rapua.nz/mcp --header "Authorization: Bearer rapua_…"
```

Other tools that speak MCP connect to the same address with the same header. Scripts can use the [API](/docs/developer/api) directly.

## Revoking a token

Revoke a token from Settings and anything using it stops working straight away. A revoked token stays in the list if it was ever used, so History can still say which token made a change.
