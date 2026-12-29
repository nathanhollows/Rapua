package services

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
)

// ErrChangedSince means the quest changed after the owner read what was waiting.
var ErrChangedSince = errors.New("the quest changed after it was reviewed")

// Waiting is what has not reached players yet.
type Waiting struct {
	Groups []ReviewGroup
	// Count is of objectives and blocks, not of lines.
	Count int
	// Seen identifies this exact list, to be handed back when publishing it.
	Seen string
	// Changes are the unworded form of Groups, for API clients.
	Changes []game.Change
}

// PublishService decides when players get to see a quest's edits.
type PublishService struct {
	published  *repositories.PublishedQuestRepository
	quests     repositories.QuestRepository
	export     *ExportService
	transactor db.Transactor
	// lock stops a publish copying a half-made edit or undo.
	lock   func(questID string) func()
	logger *slog.Logger
}

// NewPublishService creates a new PublishService.
func NewPublishService(
	published *repositories.PublishedQuestRepository,
	quests repositories.QuestRepository,
	export *ExportService,
	transactor db.Transactor,
	lock func(questID string) func(),
	logger *slog.Logger,
) *PublishService {
	return &PublishService{
		published: published, quests: quests, export: export,
		transactor: transactor, lock: lock, logger: logger,
	}
}

// Publish gives players the quest as it is now.
func (s *PublishService) Publish(ctx context.Context, questID, userID, reason string) error {
	defer s.lock(questID)()
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return fmt.Errorf("publishing: %w", err)
	}
	return s.publish(ctx, quest, userID, reason)
}

// PublishHeld is Publish for a caller already holding the quest's lock.
func (s *PublishService) PublishHeld(ctx context.Context, questID, userID, reason string) error {
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return fmt.Errorf("publishing: %w", err)
	}
	return s.publish(ctx, quest, userID, reason)
}

// Waiting words what is pending for the owner to read.
func (s *PublishService) Waiting(ctx context.Context, questID string) (Waiting, error) {
	changes, err := s.Pending(ctx, questID)
	if err != nil {
		return Waiting{}, err
	}
	seen, err := fingerprint(changes)
	if err != nil {
		return Waiting{}, err
	}
	return Waiting{
		Groups: ReviewChanges(changes), Count: thingsChanged(changes), Seen: seen, Changes: changes,
	}, nil
}

// PublishSeen publishes only if what is waiting is still what the owner read.
func (s *PublishService) PublishSeen(ctx context.Context, questID, userID, reason, seen string) error {
	defer s.lock(questID)()
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return fmt.Errorf("publishing: %w", err)
	}
	_, changes, err := s.compare(ctx, quest)
	if err != nil {
		return err
	}
	now, err := fingerprint(changes)
	if err != nil {
		return err
	}
	if now != seen {
		return ErrChangedSince
	}
	return s.publish(ctx, quest, userID, reason)
}

func fingerprint(changes []game.Change) (string, error) {
	encoded, err := json.Marshal(changes)
	if err != nil {
		return "", fmt.Errorf("identifying what is waiting: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// AfterEdit publishes an edit to a quest teams cannot play. The caller holds the
// quest's lock. A failure is only logged: the edit is saved, and stays waiting.
func (s *PublishService) AfterEdit(ctx context.Context, questID, userID string) {
	quest, err := s.quests.GetByID(ctx, questID)
	if err == nil && quest.GetStatus() != models.Active {
		err = s.publish(ctx, quest, userID, "")
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "publishing automatically", "quest_id", questID, "error", err)
	}
}

// Pending lists what players have not been given yet. A quest that has never
// been published has nothing to compare with.
func (s *PublishService) Pending(ctx context.Context, questID string) ([]game.Change, error) {
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("finding pending changes: %w", err)
	}
	_, changes, err := s.compare(ctx, quest)
	return changes, err
}

func (s *PublishService) compare(
	ctx context.Context, quest *models.Quest,
) (*game.GameDoc, []game.Change, error) {
	current, _, err := s.export.ExportInstance(ctx, quest.ID)
	if err != nil {
		return nil, nil, err
	}
	before, err := s.publishedDocument(ctx, quest)
	if err != nil || before == nil {
		return current, nil, err
	}
	return current, game.Diff(before, current), nil
}

func (s *PublishService) publish(ctx context.Context, quest *models.Quest, userID, reason string) error {
	doc, changes, err := s.compare(ctx, quest)
	if err != nil {
		return err
	}
	entry, err := s.logEntry(ctx, quest, userID, reason, doc, changes)
	if err != nil {
		return err
	}

	tx, err := s.transactor.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("publishing: beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Copied even when the documents match, as not every column is exported.
	if err := repositories.CopyToPublishedTx(ctx, tx, quest.ID); err != nil {
		return err
	}
	if entry != nil {
		if err := s.published.SaveTx(ctx, tx, entry); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// logEntry returns nil if there is nothing new to log. Call it before opening
// the transaction: its reads go through the pool and would deadlock.
func (s *PublishService) logEntry(
	ctx context.Context,
	quest *models.Quest,
	userID, reason string,
	doc *game.GameDoc,
	changes []game.Change,
) (*models.QuestPublication, error) {
	latest, err := s.published.Latest(ctx, quest.ID)
	if err != nil {
		return nil, err
	}
	if latest != nil && len(changes) == 0 {
		return nil, nil //nolint:nilnil // nothing to record
	}

	entry := &models.QuestPublication{
		QuestID: quest.ID,
		Open:    quest.GetStatus() == models.Active,
	}
	var changed []string
	// Closed edits fold into one entry, unless a team has played under it: that
	// one records what they saw.
	if latest != nil && !latest.Open && !entry.Open && latest.Reason == "" && reason == "" {
		played, playErr := s.published.PlayedSince(ctx, latest)
		if playErr != nil {
			return nil, playErr
		}
		if !played {
			entry.ID = latest.ID
			if decodeErr := json.Unmarshal(latest.Changed, &changed); decodeErr != nil {
				return nil, fmt.Errorf("reading what an earlier publication changed: %w", decodeErr)
			}
		}
	}

	changed = addChangedUnits(changed, changes)
	slices.Sort(changed)
	if changed == nil {
		changed = []string{}
	}
	if entry.Changed, err = json.Marshal(changed); err != nil {
		return nil, fmt.Errorf("encoding what changed: %w", err)
	}

	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if err := json.NewEncoder(writer).Encode(doc); err != nil {
		return nil, fmt.Errorf("encoding the published document: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("compressing the published document: %w", err)
	}

	entry.Doc = packed.Bytes()
	entry.UserID = userID
	entry.Reason = reason
	entry.CreatedAt = time.Now().UTC()
	return entry, nil
}

// addChangedUnits adds the objectives and pages the changes touch.
func addChangedUnits(changed []string, changes []game.Change) []string {
	for i := range changes {
		if onlyReordered(changes[i].Kind) {
			continue
		}
		if unit := changes[i].Unit; unit != "" && !slices.Contains(changed, unit) {
			changed = append(changed, unit)
		}
	}
	return changed
}

// Reordering leaves what teams are asked unchanged, so their results still hold.
func onlyReordered(kind game.ChangeKind) bool {
	return kind == game.ChangeObjectiveMoved ||
		kind == game.ChangeSiblingsReordered ||
		kind == game.ChangeBlocksReordered
}
