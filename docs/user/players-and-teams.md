---
title: "Players and Teams"
sidebar: true
order: 6
---

# Players and Teams

Individual and team play with the same way in Rapua. Players can either play solo or share a single device to play as a team. Here's how it works:

- **Individual Play**: Each player uses their own device and a unique team code to play independently.
- **Team Play**: A group shares one device and uses a single team code. Progress is tracked collectively for the team.

**Key Differences**:

| Feature               | Individual Play     | Team Play              |
|:----------------------|:--------------------|:-----------------------|
| **Progress Tracking** | Personal            | Shared                |
| **Device Required**   | One per player      | One per team          |
| **Collaboration**     | Solo                | Team-based            |

## Getting Teams Started

1. **Share the Team Code**:
   - Use the steps below to copy and distribute the team code.
2. **Player Registration**:
   - Instruct players to visit `rapua.nz` and enter their team code.
   - Registered teams appear active on the teams page and will show up in the [Activity](/admin/activity) view.
4. **Begin Play**:
   - Players will automatically be directed to the Start page to set their team name and start the game.
   - The Start page is also where players will wait for the game to start if it's scheduled.

<video autoplay loop muted src="/static/images/docs/user/teams-start-test.webm" frameborder="0" allowfullscreen controls></video>

## Creating Teams

1. Navigate to the [Teams](/admin/runs) section in your dashboard.
2. Click `Add Teams` to batch create multiple teams at once.
    - You can specify the number of teams to create and assign a team name prefix.
    - Teams are automatically assigned unique codes for players to join.
3. Click `Create` to add the teams. They will appear in the list where you can manage them further.

Rapua generates random team codes. Team names are blank by default and players will have the option to set their own team names when they start playing.

## Copying Team Codes

1. Navigate to the [Teams](/admin/runs) section in your dashboard.
3. Click `Copy Codes` to copy the team codes to your clipboard.
    - You can limit codes to specific teams by selecting them before copying.

## Distributing Team Codes

Once you've copied the team codes, you can distribute them to your players by:
* Email, chat apps, or any communication method your players use.
* Display team codes and player names on a shared screen or projector.
* Create "quickstart cards" with team codes and instructions for players to join.
    - Note: This is a feature from [The Amazing Trace](/docs/user/history#the-amazing-trace-2022) that will eventually be ported over. [#46](https://github.com/nathanhollows/Rapua/issues/46)

## Deleting Teams

Delete a team from the run's own page, or several at once from the [Teams](/admin/runs) section of your dashboard. Deleting removes the team and all of its data, which is what you want once the game is done and the results are no longer needed.

A run cannot be cleared and reused. Codes are cheap: after a [trial run](/docs/user/phases-of-game-setup#3-testing), delete the test teams and add a fresh set for the live game.

## Worth a look

Once five teams have started, the [Activity](/admin/activity) page points out up to three objectives:

- **Didn't finish:** at least three teams, and a quarter of those that tried, went quiet there or moved on without passing.
- **Same wrong answer:** at least three teams, and a quarter of those that tried, gave it.

The same objectives are marked on the Quest page. It says what happened, not why. Publishing a change to an objective starts its count again.

## Downloading data

Choose **Download data** on the [Runs](/admin/runs) page to take your quest's data elsewhere. Tick what you want and it arrives as one zip file.

| File | What it holds |
|---|---|
| `runs.csv` | One line per run: code, name, when it started and finished, points, status, progress and the versions it played. |
| `events.csv` | One line per thing that happened, such as an objective opened or an answer given. The `data` column holds the details as JSON. Removed objectives keep their names if History recorded the removal. |
| `quest.json` | The quest as it is now, including edits not yet published. |
| `versions.csv` and `versions/` | Each version teams could play: its number, when it was published, why, and the quest itself. A run's `versions` column uses these numbers. It is empty for play from before versions were kept. |
| `origins.csv` | Only for a copied quest. The quest it was copied from, and for each objective and block the original it descends from, so copies can be compared. To match a copy with its original, use `copied_from`, or the `id` where a line has no record. Copies made before this was recorded are not listed. |
| `images/` | The photos and videos teams uploaded, named by run code and block. Any that can no longer be found are listed in `missing.txt`. |

Times are in UTC. Nothing is anonymised, so remove names and photos yourself before sharing the files.

A name or title that starts with `=`, `+`, `-` or `@` gets an apostrophe in front, so that a spreadsheet shows it rather than running it as a formula.

Deleting a run also deletes its data, so download first.

## Team roles

Sometimes it's useful for teams to have specific roles or responsibilities. Here are some common roles you might consider:

- **App Lead**: Scans QR codes and interacts with Rapua.
- **Navigator**: Leads the team in solving clues and deciding where to go next.
- **Timekeeper**: Keeps track of time and ensures the team stays on schedule.
- **Photographer**: Captures moments and memories during the game.
