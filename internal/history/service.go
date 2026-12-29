package history

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
)

const NoteStarts = "History starts here"

const NoteCreated = "Created"

const NoteImported = "Imported from a file"

const defaultLimit = 200

type Edit struct {
	At   time.Time
	Text string
}

type Entry struct {
	// ID is the newest edit in the row; IDs are newest first.
	ID     int64
	IDs    []int64
	At     time.Time
	UserID string
	Edits  []Edit
	// Merged exceeds len(IDs) after consolidation, which drops the folded edits.
	Merged  int
	Name    string
	Summary string
	// Sentence is Summary with every objective named, so it reads without Name.
	Sentence string
	// Units uses the empty string for the quest itself.
	Units   []string
	Preview Preview
	// Origin marks where the log begins, so it cannot be undone.
	Origin bool
	// Opaque marks a change that cannot be described or undone, shown so nothing is hidden.
	Opaque bool
	Undoes *int64
	// Via names the API token behind a bulk change.
	Via string
	// Note is what the maker of a bulk change said it was for.
	Note   string
	Undone bool
	// State is "undone", "redone" or empty.
	State   string
	StateAt time.Time
	// ActID is the undo entry when the row is undone, so acting on it redoes.
	ActID     int64
	Blocked   string
	BlockedAt time.Time

	key    string
	oldest time.Time
	// era stops stacks spanning a release.
	era int
	// runs is newest edit first.
	runs [][]game.Change
	net  []game.Change
}

func (e *Entry) Count() int { return e.Merged }

func (e *Entry) Listable() bool { return len(e.Edits) == e.Merged }

// Service detects edits by hashing the exported quest, because editing
// handlers answer 200 even when they refuse an edit.
type Service struct {
	editRepo   repositories.QuestEditRepository
	export     DocumentExporter
	importer   DocumentImporter
	transactor db.Transactor
	logger     *slog.Logger

	// locks serialises each quest's edits so a diff is not attributed to the wrong author.
	locks sync.Map

	stackGap time.Duration

	afterStore func(ctx context.Context, questID, userID string)
	releases   func(ctx context.Context, questID string) ([]time.Time, error)
}

type DocumentExporter interface {
	ExportInstance(ctx context.Context, questID string) (*game.GameDoc, []string, error)
}

// DocumentImporter must restore removed things under their old ids, so team
// progress on them survives an undo.
type DocumentImporter interface {
	ImportUpdateRestoring(
		ctx context.Context, userID, questID string, doc *game.GameDoc, known []game.LintDiag,
	) (*services.ImportResult, error)
}

func NewService(
	editRepo repositories.QuestEditRepository, export DocumentExporter, importer DocumentImporter,
	transactor db.Transactor, logger *slog.Logger,
) *Service {
	return &Service{
		editRepo: editRepo, export: export, importer: importer, transactor: transactor,
		logger: logger, stackGap: defaultStackGap,
	}
}

// OnRecorded sets a hook that runs under the quest's lock, so it must not take it.
func (s *Service) OnRecorded(after func(ctx context.Context, questID, userID string)) {
	s.afterStore = after
}

// SplitAt keeps edits either side of a release apart, so undoing what is
// waiting does not also undo what players have.
func (s *Service) SplitAt(releases func(ctx context.Context, questID string) ([]time.Time, error)) {
	s.releases = releases
}

// era counts the releases made by a moment.
func (s *Service) era(releases []time.Time, at time.Time) int {
	era := 0
	for _, release := range releases {
		if !release.After(at) {
			era++
		}
	}
	return era
}

func (s *Service) releaseTimes(ctx context.Context, questID string) []time.Time {
	if s.releases == nil {
		return nil
	}
	times, err := s.releases(ctx, questID)
	if err != nil {
		s.logger.WarnContext(ctx, "history: listing releases", "quest_id", questID, "error", err)
	}
	return times
}

// Lock is separate from EnsureBaseline and Record so one request can hold it
// across the handler it wraps.
func (s *Service) Lock(questID string) func() {
	mu, _ := s.locks.LoadOrStore(questID, &sync.Mutex{})
	lock, _ := mu.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

type snapshot struct {
	doc  *game.GameDoc
	raw  []byte
	hash string
}

// capture relies on the export being deterministic, as the hash detects change.
func (s *Service) capture(ctx context.Context, questID string) (*snapshot, error) {
	doc, _, err := s.export.ExportInstance(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("history: export: %w", err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("history: encoding document: %w", err)
	}
	sum := sha256.Sum256(raw)
	return &snapshot{doc: doc, raw: raw, hash: hex.EncodeToString(sum[:])}, nil
}

// Snapshot returns the quest's document with the hash the history compares,
// so a plan can tell later whether the quest's content has changed since.
func (s *Service) Snapshot(ctx context.Context, questID string) (*game.GameDoc, string, error) {
	snap, err := s.capture(ctx, questID)
	if err != nil {
		return nil, "", err
	}
	return snap.doc, snap.hash, nil
}

// LastEdited is when each quest was last changed, for those with a history.
func (s *Service) LastEdited(ctx context.Context, questIDs []string) (map[string]time.Time, error) {
	edited, err := s.editRepo.LastEdited(ctx, questIDs)
	if err != nil {
		return nil, fmt.Errorf("history: reading when quests were edited: %w", err)
	}
	return edited, nil
}

// LatestID is the quest's newest entry, or zero before its history starts.
func (s *Service) LatestID(ctx context.Context, questID string) (int64, error) {
	state, err := s.editRepo.State(ctx, questID)
	if err != nil {
		return 0, fmt.Errorf("history: reading the recorded document: %w", err)
	}
	if state == nil {
		return 0, nil
	}
	return state.EditID, nil
}

func gzipBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write(raw); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzipDoc(packed []byte) (*game.GameDoc, error) {
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	doc := &game.GameDoc{}
	if err := json.Unmarshal(raw, doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// store writes the entry and state in one transaction, else the next edit would
// report these changes again.
func (s *Service) store(
	ctx context.Context, questID, userID string, snap *snapshot, changes []game.Change, note string, undoes *int64,
	via string,
) (*models.QuestEdit, error) {
	packed, err := gzipBytes(snap.raw)
	if err != nil {
		return nil, fmt.Errorf("history: compressing document: %w", err)
	}
	if changes == nil {
		changes = []game.Change{}
	}
	encoded, err := json.Marshal(changes)
	if err != nil {
		return nil, fmt.Errorf("history: encoding changes: %w", err)
	}
	edit := &models.QuestEdit{
		QuestID:   questID,
		UserID:    userID,
		CreatedAt: time.Now().UTC(),
		Hash:      snap.hash,
		Changes:   encoded,
		Undoes:    undoes,
		Note:      note,
		Via:       via,
	}

	tx, err := s.transactor.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("history: beginning transaction: %w", err)
	}
	fail := func(step string, err error) (*models.QuestEdit, error) {
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, fmt.Errorf("history: %s: %w; rollback failed: %w", step, err, rbErr)
		}
		return nil, fmt.Errorf("history: %s: %w", step, err)
	}
	if err := s.editRepo.CreateTx(ctx, tx, edit); err != nil {
		return fail("saving entry", err)
	}
	state := &models.QuestEditState{QuestID: questID, EditID: edit.ID, Hash: snap.hash, Doc: packed}
	if err := s.editRepo.SaveStateTx(ctx, tx, state); err != nil {
		return fail("saving the recorded document", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("history: committing: %w", err)
	}
	if s.afterStore != nil {
		s.afterStore(ctx, questID, userID)
	}
	return edit, nil
}

// EnsureBaseline must run before the edit. The caller holds the quest's lock.
func (s *Service) EnsureBaseline(ctx context.Context, questID, userID string) error {
	state, err := s.editRepo.State(ctx, questID)
	if err != nil {
		return fmt.Errorf("history: reading the recorded document: %w", err)
	}
	if state != nil {
		return nil
	}
	snap, err := s.capture(ctx, questID)
	if err != nil {
		return err
	}
	_, err = s.store(ctx, questID, userID, snap, nil, NoteStarts, nil, "")
	return err
}

// Record reports whether anything changed. The caller holds the quest's lock.
func (s *Service) Record(ctx context.Context, questID, userID string) (bool, error) {
	edit, err := s.recordAs(ctx, questID, userID, "", "")
	return edit != nil, err
}

// RecordAs records what changed as one bulk change made through via, which
// never stacks or merges, so it is undone whole. The caller holds the quest's
// lock, and records first so no earlier edit is swept into the bulk change. It
// returns nil when nothing changed.
func (s *Service) RecordAs(ctx context.Context, questID, userID, via, note string) (*models.QuestEdit, error) {
	return s.recordAs(ctx, questID, userID, via, note)
}

func (s *Service) recordAs(ctx context.Context, questID, userID, via, note string) (*models.QuestEdit, error) {
	snap, err := s.capture(ctx, questID)
	if err != nil {
		return nil, err
	}
	state, err := s.editRepo.State(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("history: reading the recorded document: %w", err)
	}
	if state == nil {
		return s.store(ctx, questID, userID, snap, nil, NoteStarts, nil, via)
	}
	if state.Hash == snap.hash {
		return nil, nil //nolint:nilnil // nothing changed, so there is no entry
	}

	// Restart the log rather than guess at what changed.
	previous, err := gunzipDoc(state.Doc)
	if err != nil {
		s.logger.WarnContext(ctx, "history: the recorded document is unreadable", "quest_id", questID, "error", err)
		return s.store(ctx, questID, userID, snap, nil, NoteStarts, nil, via)
	}
	changes := game.Diff(previous, snap.doc)
	if len(changes) == 0 {
		// A note on an entry without changes marks where the log begins.
		note = ""
	}
	return s.store(ctx, questID, userID, snap, changes, note, nil, via)
}

func (s *Service) RecordCreated(ctx context.Context, questID, userID, note string) error {
	unlock := s.Lock(questID)
	defer unlock()

	snap, err := s.capture(ctx, questID)
	if err != nil {
		return err
	}
	_, err = s.store(ctx, questID, userID, snap, nil, note, nil, "")
	return err
}
