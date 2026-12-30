package history

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
)

const (
	reasonOrigin     = "That is where it started."
	reasonOpaque     = "This kind of change cannot be undone."
	reasonUndone     = "Already undone."
	reasonNothing    = "This ended up changing nothing."
	reasonNoSnapshot = "This was deleted before deletions were kept, so it cannot be put back."
	reasonSeveral    = "This change also touched other things. Undo it from the game's history."
	// ReasonChangedAgain leaves {time} for the page, which knows the reader's timezone.
	ReasonChangedAgain = "Changed again later ({time}). Undo that first."
	// ReasonChangedInside is for a row held up by an edit that only the objective's own history lists.
	ReasonChangedInside = "Changed inside an objective since ({time}). Open its history to undo that first."
	// ReasonChangedOnQuest is for a row held up by an edit that only the quest's history lists.
	ReasonChangedOnQuest = "Changed on the quest page since ({time}). Undo that there first."
)

const opaqueSummary = "Changed something the history has no words for"

// rows is shared by List and Undo so what is offered and what happens cannot differ.
func (s *Service) rows(ctx context.Context, questID string) ([]Entry, error) {
	edits, err := s.editRepo.List(ctx, questID, defaultLimit)
	if err != nil {
		return nil, fmt.Errorf("history: listing: %w", err)
	}

	releases, err := s.releaseTimes(ctx, questID)
	if err != nil {
		// The list still reads, only stacked across publishes.
		s.logger.WarnContext(ctx, "history: listing rows", "quest_id", questID, "error", err)
	}
	entries := make([]Entry, 0, len(edits))
	for i := range edits {
		// Before consolidation the same run shows as a row that changed nothing,
		// which offers no undo either, so leaving it out loses the reader nothing.
		if edits[i].Abandoned {
			continue
		}
		var changes []game.Change
		if err := json.Unmarshal(edits[i].Changes, &changes); err != nil {
			// One unreadable entry should not hide the rest of the log.
			s.logger.WarnContext(ctx, "history: unreadable changes", "edit_id", edits[i].ID, "error", err)
			continue
		}

		entry := Entry{
			ID: edits[i].ID, IDs: []int64{edits[i].ID}, At: edits[i].CreatedAt, UserID: edits[i].UserID,
			oldest: edits[i].CreatedAt, Merged: max(edits[i].Merged, 1), Undoes: edits[i].Undoes,
			Via: edits[i].Via, era: s.era(releases, edits[i].CreatedAt),
		}
		switch {
		case len(changes) == 0 && edits[i].Note != "":
			entry.Name, entry.Summary, entry.Origin = theGame, edits[i].Note, true
			entry.Sentence = entry.Summary
		case len(changes) == 0:
			entry.Name, entry.Summary, entry.Opaque = theGame, opaqueSummary, true
			entry.Sentence = entry.Summary
		default:
			described := describeChanges(changes, blocks.NameForType)
			entry.Name, entry.Summary, entry.Units = described.Name, described.Summary, described.Units
			entry.Sentence = described.Sentence
			entry.runs = [][]game.Change{changes}
			entry.net = changes
			entry.Preview = previewOf(changes, blocks.NameForType)
			entry.Edits = []Edit{{At: entry.At, Text: editText(changes)}}
			// An undo has no key, else it would stack with the edit it reversed.
			// A bulk change has none so it is undone whole, apart from its author's
			// own edits.
			if entry.Undoes == nil && entry.Via == "" {
				entry.key = stackKey(changes)
			}
			if summary := bulkSummary(changes); entry.Via == ViaPublished && summary != "" {
				entry.Name, entry.Summary = restoredName, summary
				entry.Sentence = restoredName + ": " + lowerFirst(summary)
			} else if entry.Via != "" && summary != "" {
				entry.Note = edits[i].Note
				entry.Name, entry.Summary = bulkPrefix+entry.Via, summary
				entry.Sentence = bulkPrefix + quoted(entry.Via) + ": " + lowerFirst(summary)
			}
		}
		entries = append(entries, entry)
	}

	rows := describeStacks(stackEntries(entries, s.stackGap))
	judge(rows)
	return rows, nil
}

// List filtered to an objective blocks rows that also touched others, since
// undoing them here would undo the rest too.
func (s *Service) List(ctx context.Context, questID, objectiveID string) ([]Entry, error) {
	all, err := s.rows(ctx, questID)
	if err != nil {
		return nil, err
	}
	rows := fold(all)
	if objectiveID == "" {
		return rows, nil
	}

	own := make([]Entry, 0, len(rows))
	for i := range rows {
		row := rows[i]
		if !slices.Contains(row.Units, objectiveID) {
			continue
		}
		if len(row.Units) > 1 || row.Via != "" {
			part := changesOf(row.net, objectiveID)
			described := describePart(part, row.net, blocks.NameForType)
			row.Name, row.Summary, row.Units = described.Name, described.Summary, described.Units
			row.Sentence = described.Sentence
			row.Preview = Preview{}
			switch {
			// Redoing it here would redo the whole of it too.
			case row.Via != "":
				row.Blocked, row.BlockedAt = reasonBulk(row.Via), time.Time{}
			case row.Blocked == "":
				row.Blocked = reasonSeveral
			}
		}
		own = append(own, row)
	}
	return own, nil
}

// QuestPage is List for the quest's own page, which leaves out edits that only
// change what is inside an objective, as nothing there shows them.
func (s *Service) QuestPage(ctx context.Context, questID string) ([]Entry, error) {
	rows, err := s.List(ctx, questID, "")
	if err != nil {
		return nil, err
	}
	return questLevel(rows), nil
}

// questLevel keeps a row that is empty, such as the origin, or touches anything the quest page shows.
// It also keeps a row that spans objectives, or a bulk change, since each
// objective's page blocks those and this is the only place left to undo them.
func questLevel(rows []Entry) []Entry {
	kept := make([]Entry, 0, len(rows))
	shown := map[time.Time]bool{}
	for i := range rows {
		hidden := len(rows[i].net) > 0 && !slices.ContainsFunc(rows[i].net, showsOnQuestPage)
		if hidden && rows[i].Via == "" && objectivesIn(rows[i].Units) < 2 {
			continue
		}
		kept = append(kept, rows[i])
		shown[rows[i].At] = true
	}

	// A hidden edit can hold a visible row up, so the page has to say where to look.
	for i := range kept {
		if kept[i].Blocked == ReasonChangedAgain && !shown[kept[i].BlockedAt] {
			kept[i].Blocked = ReasonChangedInside
		}
	}
	return kept
}

func objectivesIn(units []string) int {
	count := 0
	for _, unit := range units {
		if unit != "" {
			count++
		}
	}
	return count
}

// ObjectivePage is List for an objective's own page, which leaves out
// reordering what is inside it, as only the quest page shows that order.
func (s *Service) ObjectivePage(ctx context.Context, questID, objectiveID string) ([]Entry, error) {
	rows, err := s.List(ctx, questID, objectiveID)
	if err != nil {
		return nil, err
	}
	return objectiveLevel(rows, objectiveID), nil
}

func objectiveLevel(rows []Entry, objectiveID string) []Entry {
	kept := make([]Entry, 0, len(rows))
	shown := map[time.Time]bool{}
	for i := range rows {
		own := changesOf(rows[i].net, objectiveID)
		if len(own) > 0 && !slices.ContainsFunc(own, showsOnObjectivePage) {
			continue
		}
		kept = append(kept, rows[i])
		shown[rows[i].At] = true
	}

	// A hidden reorder can hold a visible row up, so the page has to say where to look.
	for i := range kept {
		if kept[i].Blocked == ReasonChangedAgain && !shown[kept[i].BlockedAt] {
			kept[i].Blocked = ReasonChangedOnQuest
		}
	}
	return kept
}

func showsOnObjectivePage(change game.Change) bool {
	return change.Kind != game.ChangeSiblingsReordered
}

// The tree rows show an objective's title, routing and flags, but not its text or address.
func showsOnQuestPage(change game.Change) bool {
	blockKinds := []game.ChangeKind{
		game.ChangeBlockAdded, game.ChangeBlockRemoved, game.ChangeBlockField, game.ChangeBlocksReordered,
	}
	if slices.Contains(blockKinds, change.Kind) {
		return false
	}
	if change.Kind == game.ChangeField {
		return change.Field != game.FieldDescription && change.Field != game.FieldSlug
	}
	return true
}

const (
	stateUndone = "undone"
	stateRedone = "redone"
)

// fold leaves an undo as its own row when its original is outside the list.
func fold(rows []Entry) []Entry {
	byID := make(map[int64]*Entry, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}

	// Newest first, so each chain is too, and its head is the latest thing done.
	chains := map[int64][]*Entry{}
	folded := map[int64]bool{}
	for i := range rows {
		if rows[i].Undoes == nil {
			continue
		}
		if base := baseOf(&rows[i], byID); base != nil {
			chains[base.ID] = append(chains[base.ID], &rows[i])
			folded[rows[i].ID] = true
		}
	}

	out := make([]Entry, 0, len(rows))
	for i := range rows {
		row := rows[i]
		if folded[row.ID] {
			continue
		}
		row.ActID = row.ID
		if chain := chains[row.ID]; len(chain) > 0 {
			// The row's button reverses the latest of the chain.
			head := chain[0]
			row.ActID = head.ID
			row.Blocked, row.BlockedAt = head.Blocked, head.BlockedAt
			row.Preview = head.Preview
			row.State, row.StateAt = stateRedone, head.At
			row.Undone = false
			if len(chain)%2 == 1 {
				row.State, row.Undone = stateUndone, true
			}
		}
		out = append(out, row)
	}
	return out
}

func baseOf(row *Entry, byID map[int64]*Entry) *Entry {
	base := byID[*row.Undoes]
	for base != nil && base.Undoes != nil {
		base = byID[*base.Undoes]
	}
	return base
}

func changesOf(changes []game.Change, objectiveID string) []game.Change {
	var kept []game.Change
	for i := range changes {
		if changes[i].Unit == objectiveID {
			kept = append(kept, changes[i])
		}
	}
	return kept
}

// judge expects rows newest first.
func judge(rows []Entry) {
	byID := make(map[int64]*Entry, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}

	voided := voidPairs(rows, byID)

	// Overwriting keeps the oldest later touch: the one to undo first.
	touched := map[string]time.Time{}
	for i := range rows {
		row := &rows[i]
		row.Blocked, row.BlockedAt = blockReason(row, touched)
		if voided[row.ID] || row.Origin || row.Opaque {
			continue
		}
		for key := range game.Touches(row.net) {
			touched[key] = row.At
		}
	}

	for i := range rows {
		if rows[i].Undoes != nil {
			rows[i].Summary, rows[i].Sentence = undoSummary(&rows[i], byID)
		}
	}
}

// voidPairs discounts each undo and its target so they block nothing. Newest
// first matters: a redo must void its undo before that undo voids the original.
func voidPairs(rows []Entry, byID map[int64]*Entry) map[int64]bool {
	voided := map[int64]bool{}
	for i := range rows {
		row := &rows[i]
		if row.Undoes == nil || voided[row.ID] {
			continue
		}
		voided[row.ID] = true
		voided[*row.Undoes] = true
		if target, ok := byID[*row.Undoes]; ok {
			target.Undone = true
		}
	}
	return voided
}

func blockReason(row *Entry, touched map[string]time.Time) (string, time.Time) {
	switch {
	case row.Origin:
		return reasonOrigin, time.Time{}
	case row.Opaque:
		return reasonOpaque, time.Time{}
	case row.Undone:
		return reasonUndone, time.Time{}
	case len(row.net) == 0:
		return reasonNothing, time.Time{}
	case !game.Undoable(row.net):
		return reasonNoSnapshot, time.Time{}
	}

	var at time.Time
	blocked := false
	for key := range game.Claims(row.net) {
		if when, ok := touched[key]; ok && (!blocked || when.Before(at)) {
			at, blocked = when, true
		}
	}
	if blocked {
		return ReasonChangedAgain, at
	}
	return "", time.Time{}
}

// undoDepth counts the undos down to the original edit, which may be outside
// the list: odd undoes it, even redoes it.
func undoDepth(row *Entry, byID map[int64]*Entry) (int, *Entry) {
	depth := 1
	base := byID[*row.Undoes]
	for base != nil && base.Undoes != nil {
		depth++
		base = byID[*base.Undoes]
	}
	return depth, base
}

// redoes says whether an undo that deep puts the original edit back.
func redoes(depth int) bool { return depth&1 == 0 }

// undoSummary returns the summary and the sentence.
func undoSummary(row *Entry, byID map[int64]*Entry) (string, string) {
	depth, base := undoDepth(row, byID)
	verb := "Undid"
	if redoes(depth) {
		verb = "Redid"
	}
	if base == nil {
		return verb + " an earlier change", verb + " an earlier change"
	}
	return verb + ": " + base.Summary, verb + ": " + base.Sentence
}

func (e *Entry) IsUndo() bool { return e.Undoes != nil }

// Lead is the change a row's icon stands for. A moved block leads as a move. An empty kind means the row
// changed nothing it can describe.
func (e *Entry) Lead() (game.ChangeKind, string) {
	if len(e.net) == 0 {
		return "", ""
	}
	if movesOf(e.net)[e.net[0].BlockID] != nil {
		return game.ChangeObjectiveMoved, ""
	}
	return e.net[0].Kind, e.net[0].Field
}
