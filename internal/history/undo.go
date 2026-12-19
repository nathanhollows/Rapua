package history

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
)

// UndoRefusedError carries a user-facing reason. Nothing was changed.
type UndoRefusedError struct {
	Reason string
}

func (e *UndoRefusedError) Error() string { return e.Reason }

func refuse(reason string) error { return &UndoRefusedError{Reason: reason} }

type UndoResult struct {
	// EntryID is the undo's own entry: undoing it is the redo.
	EntryID int64
	Redo    bool
	Summary string
}

// Undo takes a row by its newest entry's id.
//
// It holds the quest's lock throughout: the import reads the quest before its
// transaction, so an edit landing in between would be reverted too.
func (s *Service) Undo(ctx context.Context, questID, userID string, rowID int64) (*UndoResult, error) {
	// An abandoned request must not change the quest without recording it.
	ctx = context.WithoutCancel(ctx)

	unlock := s.Lock(questID)
	defer unlock()

	// Unrecorded edits must be able to block the undo.
	if _, err := s.Record(ctx, questID, userID); err != nil {
		return nil, err
	}
	rows, err := s.rows(ctx, questID)
	if err != nil {
		return nil, err
	}
	row := rowByID(rows, rowID)
	if row == nil {
		return nil, refuse("That change is no longer in the history.")
	}
	if row.Blocked != "" {
		return nil, refuse(sayWithoutTime(row.Blocked))
	}

	before, err := s.capture(ctx, questID)
	if err != nil {
		return nil, err
	}
	if !game.Applies(before.doc, row.net) {
		return nil, refuse("The game has changed since, so this can no longer be put back as it was.")
	}
	reverted, err := game.Revert(before.doc, row.net)
	if err != nil {
		return nil, refuse("This change can no longer be put back as it was.")
	}

	known := game.Lint(before.doc, blocks.Registry()).Errors
	if _, err := s.importer.ImportUpdateRestoring(ctx, userID, questID, reverted, known); err != nil {
		var invalid *services.InvalidDocumentError
		if errors.As(err, &invalid) && len(invalid.Messages) > 0 {
			return nil, refuse("Undoing this would leave the game unable to run: " + invalid.Messages[0])
		}
		return nil, fmt.Errorf("history: writing back the undone document: %w", err)
	}

	return s.recordUndo(ctx, questID, userID, before, row)
}

func (s *Service) recordUndo(
	ctx context.Context, questID, userID string, before *snapshot, undone *Entry,
) (*UndoResult, error) {
	after, err := s.capture(ctx, questID)
	if err != nil {
		return nil, err
	}
	if after.hash == before.hash {
		return nil, refuse("Undoing this changed nothing.")
	}

	target := undone.ID
	edit, err := s.store(ctx, questID, userID, after, game.Diff(before.doc, after.doc), "", &target, "")
	if err != nil {
		return nil, err
	}

	rows, err := s.rows(ctx, questID)
	if err != nil {
		return nil, err
	}
	result := &UndoResult{EntryID: edit.ID, Redo: undone.IsUndo()}
	if row := rowByID(rows, edit.ID); row != nil {
		result.Summary = row.Sentence
		// Undoing a redo reverses an undo too, so only the chain's depth tells.
		byID := make(map[int64]*Entry, len(rows))
		for i := range rows {
			byID[rows[i].ID] = &rows[i]
		}
		depth, _ := undoDepth(row, byID)
		result.Redo = redoes(depth)
	}
	return result, nil
}

func rowByID(rows []Entry, id int64) *Entry {
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

// sayWithoutTime is for readers with no page to fill the time placeholder.
func sayWithoutTime(reason string) string {
	return strings.ReplaceAll(reason, " ({time})", "")
}

// OfferUndo offers only if this request made a new entry, else the button would
// undo some earlier edit. The caller holds the quest's lock.
func (s *Service) OfferUndo(ctx context.Context, questID, userID string) (int64, bool) {
	recorded, err := s.Record(ctx, questID, userID)
	if err != nil || !recorded {
		return 0, false
	}
	rows, err := s.rows(ctx, questID)
	if err != nil || len(rows) == 0 {
		return 0, false
	}
	newest := &rows[0]
	if newest.UserID != userID || newest.Blocked != "" {
		return 0, false
	}
	return newest.ID, true
}
