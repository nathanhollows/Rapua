// Package services provides entity duplication with transaction safety.
package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"

	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// DuplicationService coordinates cascading duplications across related entities.
type DuplicationService struct {
	logger               *slog.Logger
	transactor           db.Transactor
	instanceRepo         repositories.QuestRepository
	instanceSettingsRepo repositories.QuestSettingsRepository
	objectiveRepo        repositories.ObjectiveRepository
	blockRepo            repositories.BlockRepository
	published            publishedCopier
	origins              copyRecorder
}

// NewDuplicationService creates a new DuplicationService with the provided dependencies.
func NewDuplicationService(
	logger *slog.Logger,
	transactor db.Transactor,
	instanceRepo repositories.QuestRepository,
	instanceSettingsRepo repositories.QuestSettingsRepository,
	objectiveRepo repositories.ObjectiveRepository,
	blockRepo repositories.BlockRepository,
	published publishedCopier,
	origins copyRecorder,
) *DuplicationService {
	return &DuplicationService{
		logger:               logger,
		transactor:           transactor,
		instanceRepo:         instanceRepo,
		instanceSettingsRepo: instanceSettingsRepo,
		objectiveRepo:        objectiveRepo,
		blockRepo:            blockRepo,
		published:            published,
		origins:              origins,
	}
}

// DuplicateQuest duplicates a non-template quest and all its content with transaction safety.
// Returns ErrUserNotAuthenticated if user doesn't own the source instance.
// Returns error if source instance is a template (use CreateTemplateFromInstance instead).
func (s *DuplicationService) DuplicateQuest(
	ctx context.Context,
	user *models.User,
	sourceInstanceID string,
	name string,
) (*models.Quest, error) {
	return s.duplicateInstanceOrCreateTemplate(ctx, user, sourceInstanceID, name, false)
}

// CreateTemplateFromQuest creates a template from an existing non-template quest.
// Returns ErrUserNotAuthenticated if user doesn't own the source instance.
// Returns error if source instance is already a template.
func (s *DuplicationService) CreateTemplateFromQuest(
	ctx context.Context,
	user *models.User,
	sourceInstanceID string,
	name string,
) (*models.Quest, error) {
	return s.duplicateInstanceOrCreateTemplate(ctx, user, sourceInstanceID, name, true)
}

// duplicateInstanceOrCreateTemplate is the common implementation for duplicating instances and creating templates.
func (s *DuplicationService) duplicateInstanceOrCreateTemplate(
	ctx context.Context,
	user *models.User,
	sourceInstanceID string,
	name string,
	asTemplate bool,
) (*models.Quest, error) {
	if user == nil {
		return nil, ErrUserNotAuthenticated
	}

	if sourceInstanceID == "" {
		return nil, errors.New("sourceInstanceID cannot be empty")
	}

	if name == "" {
		return nil, errors.New("name cannot be empty")
	}

	// Verify ownership before starting transaction
	sourceInstance, err := s.instanceRepo.GetByID(ctx, sourceInstanceID)
	if err != nil {
		return nil, fmt.Errorf("finding source instance: %w", err)
	}

	if sourceInstance.UserID != user.ID {
		return nil, ErrUserNotAuthenticated
	}

	if sourceInstance.IsTemplate {
		if asTemplate {
			return nil, errors.New("cannot create template from template")
		}
		return nil, errors.New("cannot duplicate a template instance; use CreateInstanceFromTemplate instead")
	}

	// Start transaction
	tx, err := s.transactor.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			if rollbackErr := tx.Rollback(); rollbackErr != nil {
				s.logger.ErrorContext(ctx, "transaction rollback after panic", "error", rollbackErr)
			}
			panic(p)
		}
	}()

	operationName := "duplicating instance"
	if asTemplate {
		operationName = "creating template"
	}

	newInstance, err := s.duplicateInstance(ctx, tx, sourceInstance, user.ID, name, asTemplate)
	if err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, fmt.Errorf("%s: %w; rollback failed: %w", operationName, err, rollbackErr)
		}
		return nil, fmt.Errorf("%s: %w", operationName, err)
	}

	err = tx.Commit()
	if err != nil {
		return nil, fmt.Errorf("committing transaction: %w", err)
	}

	return newInstance, nil
}

// CreateQuestFromTemplate creates a regular quest from a template.
// Returns error if source is not a template.
func (s *DuplicationService) CreateQuestFromTemplate(
	ctx context.Context,
	user *models.User,
	templateID string,
	name string,
) (*models.Quest, error) {
	return s.createInstanceFromTemplate(ctx, user, templateID, name, false)
}

// CreateQuestFromSharedTemplate creates a regular quest from a shared template.
// Bypasses ownership check for share link scenarios.
// Returns error if source is not a template.
func (s *DuplicationService) CreateQuestFromSharedTemplate(
	ctx context.Context,
	user *models.User,
	templateID string,
	name string,
) (*models.Quest, error) {
	return s.createInstanceFromTemplate(ctx, user, templateID, name, false)
}

// createInstanceFromTemplate is the internal implementation that creates an instance from a template.
func (s *DuplicationService) createInstanceFromTemplate(
	ctx context.Context,
	user *models.User,
	templateID string,
	name string,
	checkOwnership bool,
) (*models.Quest, error) {
	if user == nil {
		return nil, ErrUserNotAuthenticated
	}

	if templateID == "" {
		return nil, errors.New("templateID cannot be empty")
	}

	if name == "" {
		return nil, errors.New("name cannot be empty")
	}

	// Verify template exists and is a template
	template, err := s.instanceRepo.GetByID(ctx, templateID)
	if err != nil {
		return nil, fmt.Errorf("finding template: %w", err)
	}

	if !template.IsTemplate {
		return nil, errors.New("source is not a template")
	}

	// Check ownership only if requested (not for share links)
	if checkOwnership && template.UserID != user.ID {
		return nil, ErrUserNotAuthenticated
	}

	// Start transaction
	tx, err := s.transactor.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			if rollbackErr := tx.Rollback(); rollbackErr != nil {
				s.logger.ErrorContext(ctx, "transaction rollback after panic", "error", rollbackErr)
			}
			panic(p)
		}
	}()

	newInstance, err := s.duplicateInstance(ctx, tx, template, user.ID, name, false)
	if err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, fmt.Errorf("creating instance from template: %w; rollback failed: %w", err, rollbackErr)
		}
		return nil, fmt.Errorf("creating instance from template: %w", err)
	}

	err = tx.Commit()
	if err != nil {
		return nil, fmt.Errorf("committing transaction: %w", err)
	}

	return newInstance, nil
}

// duplicateInstance is the internal implementation that works within a transaction.
func (s *DuplicationService) duplicateInstance(
	ctx context.Context,
	tx *bun.Tx,
	sourceInstance *models.Quest,
	userID string,
	name string,
	asTemplate bool,
) (*models.Quest, error) {
	newInstance := &models.Quest{
		Name:       name,
		UserID:     userID,
		IsTemplate: asTemplate,
	}

	if err := s.instanceRepo.CreateTx(ctx, tx, newInstance); err != nil {
		return nil, fmt.Errorf("creating instance: %w", err)
	}

	// Duplicate settings
	settings := sourceInstance.Settings
	settings.QuestID = newInstance.ID // QuestID is the primary key
	if err := s.instanceSettingsRepo.CreateTx(ctx, tx, &settings); err != nil {
		return nil, fmt.Errorf("creating instance settings: %w", err)
	}

	// Ordered parent-before-child, so a copy's parent always exists by the time
	// the copy that names it is written.
	objectives, err := s.objectiveRepo.FindTreeByQuestID(ctx, sourceInstance.ID)
	if err != nil {
		return nil, fmt.Errorf("finding objectives: %w", err)
	}

	objectiveIDMap := make(map[string]string, len(objectives))
	objectiveCopies := make(map[string]string, len(objectives))
	blockCopies := make(map[string]string)
	for _, objective := range objectives {
		newObjective, copied, dupErr := s.duplicateObjective(ctx, tx, objective, newInstance.ID)
		if dupErr != nil {
			return nil, fmt.Errorf("duplicating objective %s: %w", objective.ID, dupErr)
		}
		objectiveIDMap[objective.ID] = newObjective.ID
		objectiveCopies[newObjective.ID] = objective.ID
		maps.Copy(blockCopies, copied)
	}

	// Duplicate blocks that belong directly to the instance (e.g., ContextStart and ContextFinish)
	pageCopies, err := s.blockRepo.DuplicateBlocksByOwnerTx(ctx, tx, sourceInstance.ID, newInstance.ID)
	if err != nil {
		return nil, fmt.Errorf("duplicating instance blocks: %w", err)
	}
	maps.Copy(blockCopies, pageCopies)

	for _, copied := range []struct {
		kind string
		ids  map[string]string
	}{
		{models.CopyOfQuest, map[string]string{newInstance.ID: sourceInstance.ID}},
		{models.CopyOfObjective, objectiveCopies},
		{models.CopyOfBlock, blockCopies},
	} {
		if err := s.origins.RecordTx(ctx, tx, newInstance.ID, copied.kind, copied.ids); err != nil {
			return nil, err
		}
	}

	if err := s.remapObjectiveParents(ctx, tx, objectives, objectiveIDMap); err != nil {
		return nil, err
	}

	if err := s.published.CopyTx(ctx, tx, newInstance.ID); err != nil {
		return nil, err
	}

	return newInstance, nil
}

// duplicateObjective runs within a transaction.
func (s *DuplicationService) duplicateObjective(
	ctx context.Context,
	tx *bun.Tx,
	sourceObjective models.Objective,
	newInstanceID string,
) (*models.Objective, map[string]string, error) {
	// Create new objective (copy all fields except ID, QuestID and placement).
	newObjective := sourceObjective
	newObjective.ID = "" // Reset ID so a new one is generated.
	newObjective.QuestID = newInstanceID
	// Placement names an objective in the source quest, and the copy has no
	// business pointing there: carrying it over would leave the duplicate's
	// rows parented across two quests.
	newObjective.ParentID = ""
	newObjective.Position = 0

	err := s.objectiveRepo.CreateTx(ctx, tx, &newObjective)
	if err != nil {
		return nil, nil, fmt.Errorf("creating objective: %w", err)
	}

	blockCopies, err := s.blockRepo.DuplicateBlocksByOwnerTx(ctx, tx, sourceObjective.ID, newObjective.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("duplicating blocks: %w", err)
	}

	return &newObjective, blockCopies, nil
}

// remapObjectiveParents points each copy at the copy of its source's parent.
// duplicateObjective clears placement precisely so it can be rewritten here in
// the copy's own ids: carrying the source's over would parent the duplicate
// across two quests.
func (s *DuplicationService) remapObjectiveParents(
	ctx context.Context, tx *bun.Tx, sources []models.Objective, idMap map[string]string,
) error {
	placements := make([]repositories.Placement, 0, len(sources))
	for _, source := range sources {
		if source.ParentID == "" {
			continue
		}
		newID, ok := idMap[source.ID]
		if !ok {
			continue
		}
		newParentID, ok := idMap[source.ParentID]
		if !ok {
			// The source tree was already damaged; copying the damage forward
			// is better than pointing the copy back into the original.
			continue
		}
		placements = append(placements, repositories.Placement{
			ObjectiveID: newID, ParentID: newParentID, Position: source.Position,
		})
	}
	return s.objectiveRepo.PlaceTx(ctx, tx, placements)
}
