package history

import (
	"context"
	"errors"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
)

// ViaPublished marks the entry made by reverting unpublished changes, so it
// is worded as that and undone whole.
const ViaPublished = "Published version"

const restoredName = "Reverted unpublished changes"

// Restore writes an earlier document over the quest as one undoable entry. The
// document is loaded under the quest's lock, and nil means there is none.
func (s *Service) Restore(
	ctx context.Context,
	questID, userID string,
	load func(context.Context) (*game.GameDoc, error),
) (bool, error) {
	ctx = context.WithoutCancel(ctx)
	unlock := s.Lock(questID)
	defer unlock()

	// Read first, so that nothing recording sets off can change what is put back.
	doc, err := load(ctx)
	if err != nil || doc == nil {
		return false, err
	}
	// Unrecorded edits get their own entry, so undoing this one brings them back.
	if _, recordErr := s.Record(ctx, questID, userID); recordErr != nil {
		return false, recordErr
	}

	// Players already have this document, so its own problems must not refuse it.
	known := game.Lint(doc, blocks.Registry()).Errors
	_, err = s.importer.ImportUpdateRestoring(ctx, userID, questID, doc, known)
	if err != nil {
		var invalid *services.InvalidDocumentError
		if errors.As(err, &invalid) && len(invalid.Messages) > 0 {
			return false, refuse("The published version can no longer be put back: " + invalid.Messages[0])
		}
		return false, fmt.Errorf("history: restoring the published version: %w", err)
	}
	edit, err := s.recordAs(ctx, questID, userID, ViaPublished, "")
	return edit != nil, err
}
