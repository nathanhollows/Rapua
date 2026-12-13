package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

var ErrBeforeHistory = errors.New("that is before the history begins")

type RewindError struct {
	// EntryID is zero when no single entry is at fault.
	EntryID int64
	Reason  string
}

func (e *RewindError) Error() string {
	if e.EntryID == 0 {
		return "the game cannot be rebuilt as it was: " + e.Reason
	}
	return fmt.Sprintf("the game cannot be rebuilt as it was: entry %d: %s", e.EntryID, e.Reason)
}

// StateAt reverses later entries from the current quest, as old documents are
// not kept. A consolidated entry counts as made at its newest edit, which is
// exact whenever a team played, as consolidation never merges across play.
func (s *HistoryService) StateAt(ctx context.Context, questID string, at time.Time) (*game.GameDoc, error) {
	// No edit may land between reading the quest and the log.
	unlock := s.Lock(questID)
	defer unlock()

	entries, err := s.editRepo.List(ctx, questID, 0)
	if err != nil {
		return nil, fmt.Errorf("history: listing: %w", err)
	}
	if len(entries) == 0 || at.Before(entries[len(entries)-1].CreatedAt) {
		return nil, ErrBeforeHistory
	}

	snap, err := s.capture(ctx, questID)
	if err != nil {
		return nil, err
	}
	state, err := s.editRepo.State(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("history: reading the recorded document: %w", err)
	}
	if state == nil || state.Hash != snap.hash {
		return nil, &RewindError{Reason: "the game has changes the history has not recorded yet"}
	}

	doc := snap.doc
	for i := range entries {
		if !entries[i].CreatedAt.After(at) {
			break
		}
		// Its step was put back, so the game never kept it.
		if entries[i].Abandoned {
			continue
		}
		doc, err = rewindEntry(doc, &entries[i])
		if err != nil {
			return nil, err
		}
	}
	return doc, nil
}

func rewindEntry(doc *game.GameDoc, entry *models.QuestEdit) (*game.GameDoc, error) {
	var changes []game.Change
	if err := json.Unmarshal(entry.Changes, &changes); err != nil {
		return nil, &RewindError{EntryID: entry.ID, Reason: "its changes cannot be read"}
	}
	if len(changes) == 0 {
		if entry.Note != "" {
			return nil, &RewindError{EntryID: entry.ID, Reason: "the history was begun again here"}
		}
		return nil, &RewindError{EntryID: entry.ID, Reason: "it changed something the history has no words for"}
	}
	if !game.Applies(doc, changes) {
		return nil, &RewindError{EntryID: entry.ID, Reason: "the game is not as the entry left it"}
	}
	earlier, err := game.Revert(doc, changes)
	switch {
	case errors.Is(err, game.ErrNoSnapshot):
		return nil, &RewindError{EntryID: entry.ID, Reason: "it removed something from before removals were kept"}
	case err != nil:
		return nil, &RewindError{EntryID: entry.ID, Reason: err.Error()}
	}
	return earlier, nil
}
