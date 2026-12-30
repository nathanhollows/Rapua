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

type FindingsService struct {
	events repositories.RunEventRepository
	runs   runLister
	quests playedQuestReader
}

func NewFindingsService(
	events repositories.RunEventRepository, runs runLister, quests playedQuestReader,
) *FindingsService {
	return &FindingsService{events: events, runs: runs, quests: quests}
}

type QuestFindings struct {
	Findings

	Objectives map[string]models.Objective
	Blocks     map[string]models.Block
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
	runs, err := s.runs.FindAll(ctx, questID)
	if err != nil {
		return found, fmt.Errorf("reading runs: %w", err)
	}

	// Deleting a run leaves its events behind.
	exists := make(map[string]bool, len(runs))
	for _, run := range runs {
		exists[run.Code] = true
	}
	kept := events[:0]
	for _, event := range events {
		if exists[event.RunCode] {
			kept = append(kept, event)
		}
	}

	found.Findings = BuildFindings(FindingsInput{
		Events:       kept,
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
	return found, nil
}
