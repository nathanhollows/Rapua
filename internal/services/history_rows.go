package services

import (
	"context"
	"encoding/json"
	"fmt"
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
)

const opaqueSummary = "Changed something the history has no words for"

// rows is shared by List and Undo so what is offered and what happens cannot differ.
func (s *HistoryService) rows(ctx context.Context, questID string) ([]HistoryEntry, error) {
	edits, err := s.editRepo.List(ctx, questID, defaultHistoryLimit)
	if err != nil {
		return nil, fmt.Errorf("history: listing: %w", err)
	}

	entries := make([]HistoryEntry, 0, len(edits))
	for i := range edits {
		var changes []game.Change
		if err := json.Unmarshal(edits[i].Changes, &changes); err != nil {
			// One unreadable entry should not hide the rest of the log.
			s.logger.WarnContext(ctx, "history: unreadable changes", "edit_id", edits[i].ID, "error", err)
			continue
		}

		entry := HistoryEntry{
			ID: edits[i].ID, IDs: []int64{edits[i].ID}, At: edits[i].CreatedAt, UserID: edits[i].UserID,
			oldest: edits[i].CreatedAt, Merged: max(edits[i].Merged, 1), Undoes: edits[i].Undoes,
		}
		switch {
		case len(changes) == 0 && edits[i].Note != "":
			entry.Name, entry.Summary, entry.Origin = theGame, edits[i].Note, true
		case len(changes) == 0:
			entry.Name, entry.Summary, entry.Opaque = theGame, opaqueSummary, true
		default:
			described := describeChanges(changes, blocks.NameForType)
			entry.Name, entry.Summary, entry.Units = described.Name, described.Summary, described.Units
			entry.runs = [][]game.Change{changes}
			entry.net = changes
			entry.Preview = previewOf(changes, blocks.NameForType)
			entry.Edits = []HistoryEdit{{At: entry.At, Text: editText(changes)}}
			// An undo has no key, else it would stack with the edit it reversed.
			if entry.Undoes == nil {
				entry.key = stackKey(changes)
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
func (s *HistoryService) List(ctx context.Context, questID, objectiveID string) ([]HistoryEntry, error) {
	all, err := s.rows(ctx, questID)
	if err != nil {
		return nil, err
	}
	rows := fold(all)
	if objectiveID == "" {
		return rows, nil
	}

	own := make([]HistoryEntry, 0, len(rows))
	for i := range rows {
		row := rows[i]
		if !containsString(row.Units, objectiveID) {
			continue
		}
		if len(row.Units) > 1 {
			part := changesOf(row.net, objectiveID)
			described := describeChanges(part, blocks.NameForType)
			row.Name, row.Summary, row.Units = described.Name, described.Summary, described.Units
			row.Preview = Preview{}
			if row.Blocked == "" {
				row.Blocked = reasonSeveral
			}
		}
		own = append(own, row)
	}
	return own, nil
}

const (
	stateUndone = "undone"
	stateRedone = "redone"
)

// fold leaves an undo as its own row when its original is outside the list.
func fold(rows []HistoryEntry) []HistoryEntry {
	byID := make(map[int64]*HistoryEntry, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}

	// Newest first, so each chain is too, and its head is the latest thing done.
	chains := map[int64][]*HistoryEntry{}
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

	out := make([]HistoryEntry, 0, len(rows))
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

func baseOf(row *HistoryEntry, byID map[int64]*HistoryEntry) *HistoryEntry {
	base := byID[*row.Undoes]
	for base != nil && base.Undoes != nil {
		base = byID[*base.Undoes]
	}
	return base
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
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
func judge(rows []HistoryEntry) {
	byID := make(map[int64]*HistoryEntry, len(rows))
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
			rows[i].Summary = undoSummary(&rows[i], byID)
		}
	}
}

// voidPairs discounts each undo and its target so they block nothing. Newest
// first matters: a redo must void its undo before that undo voids the original.
func voidPairs(rows []HistoryEntry, byID map[int64]*HistoryEntry) map[int64]bool {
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

func blockReason(row *HistoryEntry, touched map[string]time.Time) (string, time.Time) {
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

func undoSummary(row *HistoryEntry, byID map[int64]*HistoryEntry) string {
	depth := 1
	base := byID[*row.Undoes]
	for base != nil && base.Undoes != nil {
		depth++
		base = byID[*base.Undoes]
	}
	verb := "Undid"
	if depth%2 == 0 {
		verb = "Redid"
	}
	if base == nil {
		return verb + " an earlier change"
	}
	return verb + ": " + base.Summary
}

func (e *HistoryEntry) IsUndo() bool { return e.Undoes != nil }
