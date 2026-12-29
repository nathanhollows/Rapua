package services

import (
	"context"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

// Releases lists the publishes an owner would recognise, newest first: not the
// ones a closed quest makes by itself.
func (s *PublishService) Releases(ctx context.Context, questID string) ([]models.QuestPublication, error) {
	return s.published.Releases(ctx, questID)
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
