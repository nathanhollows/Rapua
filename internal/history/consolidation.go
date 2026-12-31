package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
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

type ConsolidationService struct {
	editRepo   repositories.QuestEditRepository
	events     repositories.RunEventRepository
	transactor db.Transactor
	history    *Service
	logger     *slog.Logger
	now        func() time.Time
}

func NewConsolidationService(
	editRepo repositories.QuestEditRepository,
	events repositories.RunEventRepository,
	transactor db.Transactor,
	history *Service,
	logger *slog.Logger,
) *ConsolidationService {
	return &ConsolidationService{
		editRepo: editRepo, events: events, transactor: transactor, history: history, logger: logger, now: time.Now,
	}
}

func (s *ConsolidationService) Run(ctx context.Context) error {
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

func (s *ConsolidationService) ConsolidateQuest(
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

	book, rows := readLog(edits)
	releases, err := s.history.releaseTimes(ctx, questID)
	if err != nil {
		return ConsolidationStats{}, err
	}
	for i := range rows {
		rows[i].era = s.history.era(releases, rows[i].At)
	}
	stacks := settledStacks(rows, s.now().Add(-recentWindow))
	if len(stacks) == 0 {
		return ConsolidationStats{}, nil
	}
	from, to := spanOf(stacks, book)
	played, err := s.events.TimesBetween(ctx, questID, from, to)
	if err != nil {
		return ConsolidationStats{}, fmt.Errorf("reading when teams played: %w", err)
	}

	plan := s.plan(stacks, book, played)
	if len(plan.merges) == 0 && len(plan.deletes) == 0 {
		return ConsolidationStats{}, nil
	}

	if err := s.apply(ctx, plan); err != nil {
		return ConsolidationStats{}, err
	}
	return ConsolidationStats{Merged: len(plan.merges), Deleted: len(plan.deletes)}, nil
}

// readLog expects edits newest first. Protected entries get no stack key, so
// they join no stack.
func readLog(edits []models.QuestEdit) (ledger, []Entry) {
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
		// Holds a first step, not a net change, so it composes with nothing.
		if edits[i].Abandoned {
			protected[edits[i].ID] = true
		}
		// A bulk change is undone whole, so nothing may be folded into it.
		if edits[i].Via != "" {
			protected[edits[i].ID] = true
		}
	}

	book := ledger{
		changes: make(map[int64][]game.Change, len(edits)),
		start:   make(map[int64]time.Time, len(edits)),
		end:     make(map[int64]time.Time, len(edits)),
		merged:  make(map[int64]int, len(edits)),
	}
	rows := make([]Entry, 0, len(edits))
	for i := range edits {
		id := edits[i].ID
		book.end[id] = edits[i].CreatedAt
		book.start[id] = edits[i].CreatedAt
		if !edits[i].FirstAt.IsZero() {
			book.start[id] = edits[i].FirstAt
		}
		book.merged[id] = max(edits[i].Merged, 1)

		var changes []game.Change
		// Merging an unreadable entry would lose it.
		if err := json.Unmarshal(edits[i].Changes, &changes); err != nil {
			protected[id] = true
		}
		book.changes[id] = changes

		row := Entry{
			ID: id, IDs: []int64{id}, At: edits[i].CreatedAt, UserID: edits[i].UserID,
			oldest: edits[i].CreatedAt, Merged: book.merged[id],
		}
		if !protected[id] {
			row.key = stackKey(changes)
		}
		rows = append(rows, row)
	}
	return book, rows
}

type merge struct {
	keep      int64
	changes   []game.Change
	merged    int
	firstAt   time.Time
	abandoned bool
}

type consolidation struct {
	merges  []merge
	deletes []int64
}

type ledger struct {
	changes map[int64][]game.Change
	start   map[int64]time.Time
	end     map[int64]time.Time
	merged  map[int64]int
}

// settledStacks leaves a burst reaching into the recent window whole rather
// than splitting it.
func settledStacks(rows []Entry, settledBefore time.Time) []Entry {
	var stacks []Entry
	for _, row := range stackEntries(rows, consolidationGap) {
		if len(row.IDs) > 1 && row.At.Before(settledBefore) {
			stacks = append(stacks, row)
		}
	}
	return stacks
}

// spanOf bounds the event lookup, so already merged history costs nothing.
func spanOf(stacks []Entry, book ledger) (time.Time, time.Time) {
	from, to := book.end[stacks[0].IDs[len(stacks[0].IDs)-1]], stacks[0].At
	for _, stack := range stacks[1:] {
		if oldest := book.end[stack.IDs[len(stack.IDs)-1]]; oldest.Before(from) {
			from = oldest
		}
		if stack.At.After(to) {
			to = stack.At
		}
	}
	return from, to
}

// splitAtPlay cuts a stack wherever a team played between two edits, so the
// history can still say what the team saw. Ids are newest first, played oldest.
func splitAtPlay(ids []int64, book ledger, played []time.Time) [][]int64 {
	var runs [][]int64
	current := []int64{ids[0]}
	for i := 1; i < len(ids); i++ {
		older, newer := ids[i], ids[i-1]
		// An event at the older edit's own time saw it.
		next := sort.Search(len(played), func(j int) bool { return !played[j].Before(book.end[older]) })
		if next < len(played) && played[next].Before(book.end[newer]) {
			runs = append(runs, current)
			current = nil
		}
		current = append(current, older)
	}
	return append(runs, current)
}

// plan keeps each run's newest entry, so id order says what was finished
// first and firstAt what was started first.
func (s *ConsolidationService) plan(
	stacks []Entry, book ledger, played []time.Time,
) consolidation {
	var plan consolidation
	for _, stack := range stacks {
		for _, ids := range splitAtPlay(stack.IDs, book, played) {
			if len(ids) == 1 {
				continue
			}

			oldest := ids[len(ids)-1]
			run := make([][]game.Change, 0, len(ids))
			merged := 0
			for i := len(ids) - 1; i >= 0; i-- {
				run = append(run, book.changes[ids[i]])
				merged += book.merged[ids[i]]
			}
			m := merge{
				keep: ids[0], changes: game.ComposeChanges(run...), merged: merged, firstAt: book.start[oldest],
			}

			// A run that came to nothing was still tried, so its first step stands in.
			if len(m.changes) == 0 {
				m.changes, m.abandoned = book.changes[oldest], true
			}
			plan.merges = append(plan.merges, m)
			plan.deletes = append(plan.deletes, ids[1:]...)
		}
	}
	return plan
}

func (s *ConsolidationService) apply(ctx context.Context, plan consolidation) error {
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
		edit := &models.QuestEdit{
			ID: m.keep, Changes: encoded, Merged: m.merged, FirstAt: m.firstAt, Abandoned: m.abandoned,
		}
		if err := s.editRepo.UpdateMergedTx(ctx, tx, edit); err != nil {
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
