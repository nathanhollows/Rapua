package services

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
)

// PublishService decides when players get to see a quest's edits.
type PublishService struct {
	published  *repositories.PublishedQuestRepository
	quests     repositories.QuestRepository
	export     *ExportService
	transactor db.Transactor
	// lock holds a quest against edits and undos, so that a publish cannot
	// copy one half way through.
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

// PublishIfNotOpen publishes whatever is waiting on a quest teams cannot play.
func (s *PublishService) PublishIfNotOpen(ctx context.Context, questID, userID string) {
	defer s.lock(questID)()
	s.AfterEdit(ctx, questID, userID)
}

// AfterEdit is PublishIfNotOpen for a caller already holding the quest's lock.
// A failure is only logged: the edit itself is saved, and stays waiting.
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

// compare returns the quest's document and how it differs from the published copy.
func (s *PublishService) compare(
	ctx context.Context, quest *models.Quest,
) (*game.GameDoc, []game.Change, error) {
	current, _, err := s.export.ExportInstance(ctx, quest.ID)
	if err != nil {
		return nil, nil, err
	}
	published, err := s.published.Get(ctx, quest.ID)
	if err != nil || published == nil {
		return current, nil, err
	}
	named := *quest
	named.Name = published.Name
	before, _, err := s.export.document(&named, &published.Settings, published.Objectives, published.Blocks)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the published copy: %w", err)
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

// logEntry returns what to write to the log, or nil if the log already says it.
// It reads before the transaction opens, as reads through the pool would
// otherwise deadlock against it.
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
	// Edits to a quest nobody is playing fold into one entry. An entry that a
	// team has played under is kept, as it says what they saw.
	if latest != nil && !latest.Open && !entry.Open && latest.Reason == "" && reason == "" {
		played, playErr := s.published.PlayedSince(ctx, latest)
		if playErr != nil {
			return nil, playErr
		}
		if !played {
			entry.ID = latest.ID
			if err := json.Unmarshal(latest.Changed, &changed); err != nil {
				return nil, fmt.Errorf("reading what an earlier publication changed: %w", err)
			}
		}
	}

	for i := range changes {
		if unit := changes[i].Unit; unit != "" && !slices.Contains(changed, unit) {
			changed = append(changed, unit)
		}
	}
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
