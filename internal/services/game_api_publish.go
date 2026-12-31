package services

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

// GameAPIPublisher holds a running game's edits back from its teams.
type GameAPIPublisher interface {
	Pending(ctx context.Context, questID string) ([]game.Change, error)
	Waiting(ctx context.Context, questID string) (Waiting, error)
	PublishSeen(ctx context.Context, questID, userID, reason, seen string) error
	PublishHeld(ctx context.Context, questID, userID, reason string) error
}

// Unpublished is what a game holds that its teams have not been given.
type Unpublished struct {
	Summary string   `json:"summary"`
	Changes []string `json:"changes"`
	// Seen is handed back to publish exactly this list. Empty when nothing waits.
	Seen string `json:"seen,omitempty"`
}

// GetUnpublished lets a tool show a person what Publish would release.
func (s *GameAPIService) GetUnpublished(ctx context.Context, p Principal, questID string) (*Unpublished, error) {
	if _, err := s.changeable(ctx, p, questID); err != nil {
		return nil, err
	}
	waiting, err := s.publisher.Waiting(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("finding what is waiting: %w", err)
	}
	unpublished := &Unpublished{Summary: "Nothing is waiting to be published.", Changes: []string{}}
	if len(waiting.Changes) > 0 {
		unpublished.Summary, unpublished.Changes = s.history.Describe(waiting.Changes)
		unpublished.Seen = waiting.Seen
	}
	return unpublished, nil
}

// Publish gives teams what GetUnpublished listed. It releases a person's edits
// as well as the caller's, so it is refused if the list has changed.
func (s *GameAPIService) Publish(ctx context.Context, p Principal, questID, seen, reason string) error {
	if !p.Token.Can(models.ScopeGamesUpdateLive) {
		return ErrAPIScope
	}
	if _, err := s.writable(ctx, p, questID); err != nil {
		return err
	}
	reason = plainLine(reason)
	if utf8.RuneCountInString(reason) > MaxPlanNote {
		return ErrAPINoteTooLong
	}
	return s.publisher.PublishSeen(ctx, questID, p.User.ID, reason, seen)
}

// release only warns on failure, as the change is already saved. The caller
// holds the quest's lock.
func (s *GameAPIService) release(
	ctx context.Context, p Principal, quest *models.Quest, claims PlanClaims, applied *Applied,
) {
	// A game teams cannot play publishes itself as the change is recorded.
	if quest.GetStatus() == models.Active && claims.AllowLive {
		if err := s.publisher.PublishHeld(ctx, quest.ID, p.User.ID, claims.Note); err != nil {
			s.logger.ErrorContext(ctx, "game api: change made but not published",
				"quest_id", quest.ID, "token_id", p.Token.ID, "error", err)
			applied.Warning = joinLines(applied.Warning,
				"The change was saved but could not be published, so teams do not have it. Tell the person.")
		}
	}
	pending, err := s.publisher.Pending(ctx, quest.ID)
	if err != nil {
		s.logger.ErrorContext(ctx, "game api: finding what is waiting", "quest_id", quest.ID, "error", err)
		return
	}
	applied.Published = len(pending) == 0
}

func joinLines(first, second string) string {
	if first == "" {
		return second
	}
	return first + " " + second
}
