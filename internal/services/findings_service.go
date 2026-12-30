package services

import (
	"context"
	"fmt"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
)

type playedQuestReader interface {
	Get(ctx context.Context, questID string) (*repositories.PublishedQuest, error)
	Changes(ctx context.Context, questID string) ([]models.QuestPublication, error)
}

type editedObjectiveReader interface {
	FindByQuestID(ctx context.Context, questID string) ([]models.Objective, error)
}

type FindingsService struct {
	events repositories.RunEventRepository
	quests playedQuestReader
	editor editedObjectiveReader
}

func NewFindingsService(
	events repositories.RunEventRepository, quests playedQuestReader, editor editedObjectiveReader,
) *FindingsService {
	return &FindingsService{events: events, quests: quests, editor: editor}
}

type QuestFindings struct {
	Findings

	Objectives map[string]models.Objective
	Blocks     map[string]models.Block
	// EditorSlugs is where each objective is now, and omits deleted ones.
	EditorSlugs map[string]string
}

// For judges the published quest: unpublished edits have reached no team.
func (s *FindingsService) For(ctx context.Context, questID string, open bool) (QuestFindings, error) {
	var found QuestFindings
	quest, err := s.quests.Get(ctx, questID)
	if err != nil || quest == nil {
		return found, err
	}
	publications, err := s.quests.Changes(ctx, questID)
	if err != nil {
		return found, err
	}
	events, err := s.events.ListByQuestSince(ctx, questID, time.Time{})
	if err != nil {
		return found, fmt.Errorf("reading events: %w", err)
	}
	edited, err := s.editor.FindByQuestID(ctx, questID)
	if err != nil {
		return found, fmt.Errorf("reading objectives: %w", err)
	}

	found.Findings = BuildFindings(FindingsInput{
		Events:       events,
		Objectives:   quest.Objectives,
		Blocks:       quest.Blocks,
		Publications: publications,
		Open:         open,
		Now:          time.Now(),
	})
	found.Objectives = make(map[string]models.Objective, len(quest.Objectives))
	for _, objective := range quest.Objectives {
		found.Objectives[objective.ID] = objective
	}
	found.Blocks = make(map[string]models.Block, len(quest.Blocks))
	for _, block := range quest.Blocks {
		found.Blocks[block.ID] = block
	}
	found.EditorSlugs = make(map[string]string, len(edited))
	for _, objective := range edited {
		found.EditorSlugs[objective.ID] = objective.Slug
	}
	return found, nil
}
