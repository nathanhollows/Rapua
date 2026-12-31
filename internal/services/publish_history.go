package services

import (
	"context"
	"fmt"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

// Releases lists the publishes an owner would recognise, newest first: not the
// ones a closed quest makes by itself.
func (s *PublishService) Releases(ctx context.Context, questID string) ([]models.QuestPublication, error) {
	return s.published.Releases(ctx, questID)
}

// OpenedAt comes from the schedule, as the log holds no entry for a quest
// opening at a set time.
func OpenedAt(quest *models.Quest) (time.Time, bool) {
	opened := quest.StartTime.Time
	return opened, !opened.IsZero() && !opened.After(time.Now())
}

// ReleaseTimes lets History keep edits either side of a release apart.
func (s *PublishService) ReleaseTimes(ctx context.Context, questID string) ([]time.Time, error) {
	releases, err := s.Releases(ctx, questID)
	if err != nil {
		return nil, err
	}
	times := make([]time.Time, 0, len(releases)+1)
	for i := range releases {
		times = append(times, releases[i].CreatedAt)
	}
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("listing releases: %w", err)
	}
	if opened, ok := OpenedAt(quest); ok {
		times = append(times, opened)
	}
	return times, nil
}

// PublishedDocument is the quest as players have it, or nil if it has never
// been published.
func (s *PublishService) PublishedDocument(ctx context.Context, questID string) (*game.GameDoc, error) {
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("reading the published version: %w", err)
	}
	return s.publishedDocument(ctx, quest)
}

func (s *PublishService) publishedDocument(ctx context.Context, quest *models.Quest) (*game.GameDoc, error) {
	published, err := s.published.Get(ctx, quest.ID)
	if err != nil || published == nil {
		return nil, err
	}
	named := *quest
	named.Name = published.Name
	doc, _, err := s.export.document(&named, &published.Settings, published.Objectives, published.Blocks)
	if err != nil {
		return nil, fmt.Errorf("reading the published copy: %w", err)
	}
	return doc, nil
}
