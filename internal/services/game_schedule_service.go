package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// Game scheduling errors.
var (
	ErrGameAlreadyActive = errors.New("game is already active")
	ErrGameAlreadyClosed = errors.New("game is already closed")
	ErrInvalidTimeRange  = errors.New("end time cannot be before start time")
	ErrStartAfterEnd     = errors.New("start time cannot be after end time")
)

type GameScheduleService struct {
	instanceRepo repositories.QuestRepository
	publish      func(ctx context.Context, questID, userID string) error
}

// PublishWith sets how waiting edits reach players before a quest opens to them.
func (s *GameScheduleService) PublishWith(publish func(ctx context.Context, questID, userID string) error) {
	s.publish = publish
}

func (s *GameScheduleService) publishWaiting(ctx context.Context, instance *models.Quest) error {
	if s.publish == nil {
		return nil
	}
	if err := s.publish(ctx, instance.ID, instance.UserID); err != nil {
		return fmt.Errorf("publishing waiting edits: %w", err)
	}
	return nil
}

func NewGameScheduleService(instanceRepo repositories.QuestRepository) *GameScheduleService {
	return &GameScheduleService{
		instanceRepo: instanceRepo,
	}
}

func (s *GameScheduleService) Start(ctx context.Context, instance *models.Quest) error {
	return s.SetStartTime(ctx, instance, time.Now())
}

func (s *GameScheduleService) Stop(ctx context.Context, instance *models.Quest) error {
	return s.SetEndTime(ctx, instance, time.Now())
}

func (s *GameScheduleService) SetStartTime(ctx context.Context, instance *models.Quest, start time.Time) error {
	if instance.GetStatus() == models.Active {
		return ErrGameAlreadyActive
	}
	if err := s.publishWaiting(ctx, instance); err != nil {
		return err
	}

	instance.StartTime = bun.NullTime{Time: start}
	if instance.EndTime.Before(start) {
		instance.EndTime = bun.NullTime{}
	}

	if err := s.instanceRepo.Update(ctx, instance); err != nil {
		return fmt.Errorf("failed to update game start time: %w", err)
	}

	return nil
}

func (s *GameScheduleService) SetEndTime(ctx context.Context, instance *models.Quest, end time.Time) error {
	if instance.GetStatus() == models.Closed {
		return ErrGameAlreadyClosed
	}

	if !instance.StartTime.IsZero() && end.Before(instance.StartTime.Time) {
		return ErrInvalidTimeRange
	}

	if instance.GetStatus() != models.Active {
		if err := s.publishWaiting(ctx, instance); err != nil {
			return err
		}
	}

	instance.EndTime = bun.NullTime{Time: end}
	if err := s.instanceRepo.Update(ctx, instance); err != nil {
		return fmt.Errorf("failed to update game end time: %w", err)
	}

	return nil
}

func (s *GameScheduleService) ScheduleGame(
	ctx context.Context,
	instance *models.Quest,
	start time.Time,
	endTime time.Time,
) error {
	if !endTime.IsZero() && start.After(endTime) {
		return ErrStartAfterEnd
	}

	// An open quest moved to later stops being open, so the old times alone do
	// not say whether it is about to open with edits still waiting.
	next := *instance
	next.StartTime = bun.NullTime{Time: start}
	next.EndTime = bun.NullTime{Time: endTime}
	if instance.GetStatus() != models.Active || next.GetStatus() != models.Active {
		if err := s.publishWaiting(ctx, instance); err != nil {
			return err
		}
	}

	instance.StartTime = bun.NullTime{Time: start}
	instance.EndTime = bun.NullTime{Time: endTime}

	if err := s.instanceRepo.Update(ctx, instance); err != nil {
		return fmt.Errorf("failed to schedule game: %w", err)
	}

	return nil
}
