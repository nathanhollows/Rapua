package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
)

const (
	// recentWindow keeps recent edits individually undoable.
	recentWindow = 48 * time.Hour

	// consolidationGap is separate from the display gap because merging is
	// irreversible and display tuning must not affect it.
	consolidationGap = time.Minute
)

type ConsolidationStats struct {
	Merged  int
	Deleted int
}

type HistoryConsolidationService struct {
	editRepo   repositories.QuestEditRepository
	transactor db.Transactor
	history    *HistoryService
	logger     *slog.Logger
	now        func() time.Time
}

func NewHistoryConsolidationService(
	editRepo repositories.QuestEditRepository,
	transactor db.Transactor,
	history *HistoryService,
	logger *slog.Logger,
) *HistoryConsolidationService {
	return &HistoryConsolidationService{
		editRepo: editRepo, transactor: transactor, history: history, logger: logger, now: time.Now,
	}
}

func (s *HistoryConsolidationService) Run(ctx context.Context) error {
	questIDs, err := s.editRepo.QuestIDsWithEditsBefore(ctx, s.now().Add(-recentWindow))
	if err != nil {
		return fmt.Errorf("consolidating history: finding quests: %w", err)
	}

	var failures []error
	for _, questID := range questIDs {
		stats, err := s.ConsolidateQuest(ctx, questID)
		if err != nil {
			s.logger.ErrorContext(ctx, "history: consolidating", "quest_id", questID, "error", err)
			failures = append(failures, fmt.Errorf("quest %s: %w", questID, err))
			continue
		}
		if stats != (ConsolidationStats{}) {
			s.logger.InfoContext(ctx, "history: consolidated", "quest_id", questID,
				"merged", stats.Merged, "deleted", stats.Deleted)
		}
	}
	return errors.Join(failures...)
}

func (s *HistoryConsolidationService) ConsolidateQuest(
	ctx context.Context, questID string,
) (ConsolidationStats, error) {
	// Stops a request recording an edit mid-pass.
	unlock := s.history.Lock(questID)
	defer unlock()

	edits, err := s.editRepo.List(ctx, questID, 0)
	if err != nil {
		return ConsolidationStats{}, fmt.Errorf("listing entries: %w", err)
	}
	if len(edits) == 0 {
		return ConsolidationStats{}, nil
	}

	// The recorded document points at the newest entry, and "Undid: ..." rows
	// need both ends of an undo.
	protected := map[int64]bool{edits[0].ID: true}
	for i := range edits {
		// Keep the entry that marks where the log begins.
		if edits[i].Note != "" && string(edits[i].Changes) == "[]" {
			protected[edits[i].ID] = true
		}
		if edits[i].Undoes != nil {
			protected[edits[i].ID] = true
			protected[*edits[i].Undoes] = true
		}
	}

	changesOf := make(map[int64][]game.Change, len(edits))
	rows := make([]HistoryEntry, 0, len(edits))
	for i := range edits {
		var changes []game.Change
		// Merging an unreadable entry would lose it.
		if err := json.Unmarshal(edits[i].Changes, &changes); err != nil {
			protected[edits[i].ID] = true
		}
		changesOf[edits[i].ID] = changes

		row := HistoryEntry{
			ID: edits[i].ID, IDs: []int64{edits[i].ID}, At: edits[i].CreatedAt, UserID: edits[i].UserID,
			oldest: edits[i].CreatedAt, Merged: max(edits[i].Merged, 1),
		}
		// No key keeps protected entries out of every stack.
		if !protected[edits[i].ID] {
			row.key = stackKey(changes)
		}
		rows = append(rows, row)
	}

	now := s.now()
	plan := s.plan(rows, changesOf, now.Add(-recentWindow))
	if len(plan.merges) == 0 && len(plan.deletes) == 0 {
		return ConsolidationStats{}, nil
	}

	if err := s.apply(ctx, plan); err != nil {
		return ConsolidationStats{}, err
	}
	return ConsolidationStats{Merged: len(plan.merges), Deleted: len(plan.deletes)}, nil
}

type merge struct {
	keep    int64
	changes []game.Change
	merged  int
}

type consolidation struct {
	merges  []merge
	deletes []int64
}

// plan expects rows newest first. A burst reaching into the recent window is
// left whole rather than split.
func (s *HistoryConsolidationService) plan(
	rows []HistoryEntry, changesOf map[int64][]game.Change, settledBefore time.Time,
) consolidation {
	var plan consolidation
	for _, row := range stackEntries(rows, consolidationGap) {
		if len(row.IDs) < 2 || !row.At.Before(settledBefore) {
			continue
		}

		run := make([][]game.Change, 0, len(row.IDs))
		for i := len(row.IDs) - 1; i >= 0; i-- {
			run = append(run, changesOf[row.IDs[i]])
		}
		composed := game.ComposeChanges(run...)

		if len(composed) == 0 {
			plan.deletes = append(plan.deletes, row.IDs...)
			continue
		}
		plan.merges = append(plan.merges, merge{keep: row.ID, changes: composed, merged: row.Merged})
		plan.deletes = append(plan.deletes, row.IDs[1:]...)
	}
	return plan
}

func (s *HistoryConsolidationService) apply(ctx context.Context, plan consolidation) error {
	tx, err := s.transactor.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}

	fail := func(step string, err error) error {
		if rbErr := tx.Rollback(); rbErr != nil {
			return fmt.Errorf("%s: %w; rollback failed: %w", step, err, rbErr)
		}
		return fmt.Errorf("%s: %w", step, err)
	}

	for _, m := range plan.merges {
		encoded, err := json.Marshal(m.changes)
		if err != nil {
			return fail("encoding merged changes", err)
		}
		if err := s.editRepo.UpdateMergedTx(ctx, tx, m.keep, encoded, m.merged); err != nil {
			return fail("updating merged entry", err)
		}
	}
	if err := s.editRepo.DeleteTx(ctx, tx, plan.deletes); err != nil {
		return fail("deleting merged entries", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing: %w", err)
	}
	return nil
}
