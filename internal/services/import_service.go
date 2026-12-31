package services

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// ImportResult summarises what happened during an import.
type ImportResult struct {
	QuestID  string
	Created  ImportStats
	Updated  ImportStats
	Deleted  ImportStats
	Warnings []string
}

// ImportStats counts entities affected by an import operation.
type ImportStats struct {
	Objectives int
	Blocks     int
	Groups     int
}

// ImportService creates or updates instances from a GameDoc.
type ImportService struct {
	logger               *slog.Logger
	transactor           db.Transactor
	instanceRepo         repositories.QuestRepository
	instanceSettingsRepo repositories.QuestSettingsRepository
	objectiveRepo        repositories.ObjectiveRepository
	blockRepo            repositories.BlockRepository
	trashedRepo          repositories.TrashedStateRepository
	published            publishedCopier
}

// NewImportService creates a new ImportService with the provided dependencies.
func NewImportService(
	logger *slog.Logger,
	transactor db.Transactor,
	instanceRepo repositories.QuestRepository,
	instanceSettingsRepo repositories.QuestSettingsRepository,
	objectiveRepo repositories.ObjectiveRepository,
	blockRepo repositories.BlockRepository,
	trashedRepo repositories.TrashedStateRepository,
	published publishedCopier,
) *ImportService {
	return &ImportService{
		logger:               logger,
		transactor:           transactor,
		instanceRepo:         instanceRepo,
		instanceSettingsRepo: instanceSettingsRepo,
		objectiveRepo:        objectiveRepo,
		blockRepo:            blockRepo,
		trashedRepo:          trashedRepo,
		published:            published,
	}
}

// valueOrEmpty reads an optional document string, where absent means empty on
// a create: there is nothing stored yet to leave alone.
func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ImportCreate parses a GameDoc and creates a brand-new instance.
// The doc ID field is ignored; a fresh UUID is always assigned.
func (s *ImportService) ImportCreate(ctx context.Context, userID string, doc *game.GameDoc) (*ImportResult, error) {
	// Lint the document
	result := game.Lint(doc, blocks.Registry())
	if !result.IsValid() {
		msgs := make([]string, len(result.Errors))
		for i, e := range result.Errors {
			msgs[i] = fmt.Sprintf("[%s] %s: %s", e.Code, e.Path, e.Message)
		}
		return nil, fmt.Errorf("document has %d lint error(s): %v", len(result.Errors), msgs)
	}

	tx, err := s.transactor.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("import: begin transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				s.logger.ErrorContext(ctx, "import: rollback after panic", "error", rbErr)
			}
			panic(p)
		}
	}()

	stats, err := s.importCreate(ctx, tx, userID, doc)
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, fmt.Errorf("import: %w; rollback failed: %w", err, rbErr)
		}
		return nil, fmt.Errorf("import: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("import: commit: %w", err)
	}

	var warnings []string
	for _, w := range result.Warnings {
		warnings = append(warnings, fmt.Sprintf("[%s] %s: %s", w.Code, w.Path, w.Message))
	}

	return &ImportResult{
		QuestID:  stats.QuestID,
		Created:  stats.Created,
		Warnings: warnings,
	}, nil
}

// InvalidDocumentError keeps Messages apart from the full report so authors can
// be shown them alone.
type InvalidDocumentError struct {
	Messages []string
	// Diagnostics keeps each error's code and path, which an agent needs to find it.
	Diagnostics []string
	report      string
}

func newInvalidDocumentError(errs []game.LintDiag) *InvalidDocumentError {
	report := make([]string, len(errs))
	messages := make([]string, len(errs))
	for i, e := range errs {
		report[i] = fmt.Sprintf("[%s] %s: %s", e.Code, e.Path, e.Message)
		messages[i] = e.Message
	}
	return &InvalidDocumentError{
		Messages:    messages,
		Diagnostics: report,
		report:      fmt.Sprintf("document has %d lint error(s): %v", len(errs), report),
	}
}

func (e *InvalidDocumentError) Error() string { return e.report }

// ImportUpdate parses a GameDoc and reconciles it with an existing instance.
func (s *ImportService) ImportUpdate(
	ctx context.Context,
	userID, questID string,
	doc *game.GameDoc,
) (*ImportResult, error) {
	return s.importUpdateWith(ctx, userID, questID, doc, false, nil)
}

// ImportUpdateRestoring recreates unknown ids and restores their run progress.
// It is not the default because in any other document an unknown id means it was
// written against another quest.
//
// Lint errors in known are tolerated: an undo must not be refused for a problem
// the quest already had, only for one it would add.
func (s *ImportService) ImportUpdateRestoring(
	ctx context.Context,
	userID, questID string,
	doc *game.GameDoc,
	known []game.LintDiag,
) (*ImportResult, error) {
	return s.importUpdateWith(ctx, userID, questID, doc, true, known)
}

// introducedDiags keeps the diagnostics not already known. It matches by subject
// because paths are positions, which an undo or a move can shift, and because
// two blocks with the same fault get the same message.
func introducedDiags(found, known []game.LintDiag) []game.LintDiag {
	key := func(diag game.LintDiag) string {
		return diag.Code + "\x00" + diag.Subject + "\x00" + diag.Message
	}
	tolerated := map[string]int{}
	for _, diag := range known {
		tolerated[key(diag)]++
	}
	var introduced []game.LintDiag
	for _, diag := range found {
		if tolerated[key(diag)] > 0 {
			tolerated[key(diag)]--
			continue
		}
		introduced = append(introduced, diag)
	}
	return introduced
}

func (s *ImportService) importUpdateWith(
	ctx context.Context,
	userID, questID string,
	doc *game.GameDoc,
	restoring bool,
	known []game.LintDiag,
) (*ImportResult, error) {
	// Lint the document
	lintResult := game.Lint(doc, blocks.Registry())
	if introduced := introducedDiags(lintResult.Errors, known); len(introduced) > 0 {
		return nil, newInvalidDocumentError(introduced)
	}

	// Load existing instance
	existing, err := s.instanceRepo.GetByID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("import update: load instance: %w", err)
	}
	if existing.UserID != userID {
		return nil, ErrUserNotAuthenticated
	}

	existingObjectives, err := s.objectiveRepo.FindByQuestID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("import update: load objectives: %w", err)
	}

	existingOwnerIDs := make([]string, 0, len(existingObjectives)+1)
	existingOwnerIDs = append(existingOwnerIDs, questID)
	for i := range existingObjectives {
		existingOwnerIDs = append(existingOwnerIDs, existingObjectives[i].ID)
	}
	existingBlocks, err := s.blockRepo.FindModelsByOwnerIDs(ctx, existingOwnerIDs)
	if err != nil {
		return nil, fmt.Errorf("import update: load blocks: %w", err)
	}

	// Build indexes for reconciliation
	objByID := make(map[string]*models.Objective, len(existingObjectives))
	objBySlug := make(map[string]*models.Objective, len(existingObjectives))
	for i := range existingObjectives {
		objByID[existingObjectives[i].ID] = &existingObjectives[i]
		objBySlug[existingObjectives[i].Slug] = &existingObjectives[i]
	}
	blockByID := make(map[string]models.Block, len(existingBlocks))
	for _, b := range existingBlocks {
		blockByID[b.ID] = b
	}

	// Read before the transaction: a pool read while it is open deadlocks SQLite.
	settings, err := s.instanceSettingsRepo.GetByQuestID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("import update: load settings: %w", err)
	}

	tx, err := s.transactor.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("import update: begin transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				s.logger.ErrorContext(ctx, "import update: rollback after panic", "error", rbErr)
			}
			panic(p)
		}
	}()

	importResult, err := s.importUpdate(ctx, tx, existing, settings, doc, objByID, objBySlug, blockByID, restoring)
	if err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, fmt.Errorf("import update: %w; rollback failed: %w", err, rbErr)
		}
		return nil, fmt.Errorf("import update: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("import update: commit: %w", err)
	}

	for _, w := range lintResult.Warnings {
		importResult.Warnings = append(importResult.Warnings, fmt.Sprintf("[%s] %s: %s", w.Code, w.Path, w.Message))
	}

	return importResult, nil
}

// --- Internal create implementation ---

type createResult struct {
	QuestID string
	Created ImportStats
}

func (s *ImportService) importCreate(
	ctx context.Context,
	tx *bun.Tx,
	userID string,
	doc *game.GameDoc,
) (*createResult, error) {
	// Create Instance
	newInstance := &models.Quest{
		Name:   doc.Name,
		UserID: userID,
	}
	if err := s.instanceRepo.CreateTx(ctx, tx, newInstance); err != nil {
		return nil, fmt.Errorf("create instance: %w", err)
	}

	// Create QuestSettings
	settings := &models.QuestSettings{
		QuestID:          newInstance.ID,
		EnablePoints:     doc.Settings.EnablePoints,
		ShowLeaderboard:  doc.Settings.ShowLeaderboard,
		ProgressFeedback: game.ProgressFeedback(doc.Settings.ProgressFeedback).Normalised(),
	}
	if err := s.instanceSettingsRepo.CreateTx(ctx, tx, settings); err != nil {
		return nil, fmt.Errorf("create settings: %w", err)
	}

	stats := ImportStats{}
	if err := s.createObjectiveTree(ctx, tx, newInstance.ID, "", 0, doc.Structure, &stats); err != nil {
		return nil, err
	}

	// Create start/finish blocks
	startCount, err := s.createBlockDocs(ctx, tx, newInstance.ID, doc.Start, game.ContextStart, false)
	if err != nil {
		return nil, fmt.Errorf("create start blocks: %w", err)
	}
	finishCount, err := s.createBlockDocs(ctx, tx, newInstance.ID, doc.Finish, game.ContextFinish, false)
	if err != nil {
		return nil, fmt.Errorf("create finish blocks: %w", err)
	}
	stats.Blocks += startCount + finishCount

	if err := s.published.CopyTx(ctx, tx, newInstance.ID); err != nil {
		return nil, err
	}

	return &createResult{QuestID: newInstance.ID, Created: stats}, nil
}

// createObjectiveTree writes one node and everything beneath it, returning the
// new row's id so its children can name it as their parent. A node with
// children counts as a section in the import stats; the document itself draws
// no such distinction.
func (s *ImportService) createObjectiveTree(
	ctx context.Context,
	tx *bun.Tx,
	questID, parentID string,
	position int,
	objDoc game.ObjectiveDoc,
	stats *ImportStats,
) error {
	objID, blockCount, err := s.createObjective(ctx, tx, questID, parentID, position, objDoc, "")
	if err != nil {
		return err
	}
	stats.Blocks += blockCount
	if len(objDoc.Children) > 0 {
		stats.Groups++
	} else {
		stats.Objectives++
	}

	// The repository appends, so creating secrets last is what puts them there.
	for i, child := range secretDocsLast(objDoc.Children) {
		if err := s.createObjectiveTree(ctx, tx, questID, objID, i, child, stats); err != nil {
			return err
		}
	}
	return nil
}

func (s *ImportService) createObjective(
	ctx context.Context,
	tx *bun.Tx,
	questID, parentID string,
	position int,
	objDoc game.ObjectiveDoc,
	id string,
) (string, int, error) {
	obj := &models.Objective{
		ID:          id,
		QuestID:     questID,
		ParentID:    parentID,
		Position:    position,
		Slug:        objDoc.Slug,
		Title:       objDoc.Title,
		Description: valueOrEmpty(objDoc.Description),
		Draft:       objDoc.IsDraft(),
		PassThrough: objDoc.IsPassThrough(),
		Secret:      objDoc.IsSecret(),
		Depends:     game.NormaliseDepends(objDoc.Depends),
		Routing:     objDoc.Routing,
		ChildrenMin: objDoc.ChildrenMin,
		ChildrenMax: objDoc.ChildrenMax,
		MaxNext:     objDoc.MaxNext,
		FinishLabel: objDoc.FinishLabel,
	}
	if err := s.objectiveRepo.CreateTx(ctx, tx, obj); err != nil {
		return "", 0, fmt.Errorf("create objective %q: %w", objDoc.Slug, err)
	}

	count := 0
	for _, pair := range []struct {
		docs []game.BlockDoc
		ctx  game.BlockContext
	}{
		{objDoc.Proof.Blocks, game.ContextObjectiveProof},
		{objDoc.Reveal.Blocks, game.ContextObjectiveReveal},
	} {
		n, err := s.createBlockDocs(ctx, tx, obj.ID, pair.docs, pair.ctx, id != "")
		if err != nil {
			return "", 0, fmt.Errorf("create blocks for %q context %q: %w", objDoc.Slug, pair.ctx, err)
		}
		count += n
	}

	return obj.ID, count, nil
}

// createBlockDocs creates all blocks from a slice of BlockDoc for the given owner+context.
func (s *ImportService) createBlockDocs(
	ctx context.Context,
	tx *bun.Tx,
	ownerID string,
	docs []game.BlockDoc,
	blockCtx game.BlockContext,
	keepIDs bool,
) (int, error) {
	for i, doc := range docs {
		block, err := docToBlock(doc, ownerID, i, keepIDs)
		if err != nil {
			return i, fmt.Errorf("block[%d]: %w", i, err)
		}
		if _, err := s.blockRepo.CreateTx(ctx, tx, block, ownerID, blockCtx); err != nil {
			return i, fmt.Errorf("create block[%d] type=%q: %w", i, block.GetType(), err)
		}
	}
	return len(docs), nil
}

// freeSlugs parks the slug of every row the document will rename or drop, so a
// restored row can take it back before that row is written or deleted.
func (s *ImportService) freeSlugs(
	ctx context.Context, tx *bun.Tx, root game.ObjectiveDoc, objByID map[string]*models.Objective,
) error {
	wanted := map[string]string{}
	var walk func(game.ObjectiveDoc)
	walk = func(doc game.ObjectiveDoc) {
		if doc.ID != "" {
			wanted[doc.ID] = doc.Slug
		}
		for _, child := range doc.Children {
			walk(child)
		}
	}
	walk(root)

	for id, objective := range objByID {
		if slug, kept := wanted[id]; kept && slug == objective.Slug {
			continue
		}
		parked := *objective
		parked.Slug = "~" + id
		if err := s.objectiveRepo.UpdateTx(ctx, tx, &parked); err != nil {
			return fmt.Errorf("free slug %q: %w", objective.Slug, err)
		}
	}
	return nil
}

// --- Internal update implementation ---

func (s *ImportService) importUpdate(
	ctx context.Context,
	tx *bun.Tx,
	existing *models.Quest,
	settings *models.QuestSettings,
	doc *game.GameDoc,
	objByID map[string]*models.Objective,
	objBySlug map[string]*models.Objective,
	blockByID map[string]models.Block,
	restoring bool,
) (*ImportResult, error) {
	result := &ImportResult{QuestID: existing.ID}

	// Update instance name
	existing.Name = doc.Name
	if err := s.instanceRepo.UpdateTx(ctx, tx, existing); err != nil {
		return nil, fmt.Errorf("update instance: %w", err)
	}

	settings.EnablePoints = doc.Settings.EnablePoints
	settings.ShowLeaderboard = doc.Settings.ShowLeaderboard
	settings.ProgressFeedback = game.ProgressFeedback(doc.Settings.ProgressFeedback).Normalised()
	if err := s.instanceSettingsRepo.UpdateTx(ctx, tx, settings); err != nil {
		return nil, fmt.Errorf("update settings: %w", err)
	}

	if restoring {
		if err := s.freeSlugs(ctx, tx, doc.Structure, objByID); err != nil {
			return nil, err
		}
	}

	state := &reconcileState{
		objByID:      objByID,
		objBySlug:    objBySlug,
		blockByID:    blockByID,
		seenObjIDs:   make(map[string]bool),
		seenBlockIDs: make(map[string]bool),
		secret:       make(map[string]bool),
		result:       result,
		restoring:    restoring,
	}

	if err := s.reconcileObjectiveTree(ctx, tx, existing.ID, "", 0, doc.Structure, state); err != nil {
		return nil, err
	}

	// Reconcile start/finish blocks
	if err := s.reconcileBlocks(ctx, tx, existing.ID, doc.Start, game.ContextStart, state); err != nil {
		return nil, err
	}
	if err := s.reconcileBlocks(ctx, tx, existing.ID, doc.Finish, game.ContextFinish, state); err != nil {
		return nil, err
	}

	if err := s.deleteDroppedBlocks(ctx, tx, state); err != nil {
		return nil, err
	}

	if err := s.deleteOrphans(ctx, tx, state); err != nil {
		return nil, err
	}

	// Placement last, once the orphans are gone: their slots are freed by the
	// deletes above, and the document's own rows then settle into a tree with
	// nothing left over to collide with.
	if err := s.objectiveRepo.PlaceTx(ctx, tx, secretPlacementsLast(state.placements, state.secret)); err != nil {
		return nil, err
	}

	// Last, because restored rows reference what was just recreated.
	if err := s.trashedRepo.RestoreRunStateTx(ctx, tx, state.restoredObjectives, state.restoredBlocks); err != nil {
		return nil, err
	}

	return result, nil
}

func secretDocsLast(children []game.ObjectiveDoc) []game.ObjectiveDoc {
	ordered := make([]game.ObjectiveDoc, 0, len(children))
	for _, secret := range []bool{false, true} {
		for _, child := range children {
			if child.IsSecret() == secret {
				ordered = append(ordered, child)
			}
		}
	}
	return ordered
}

// secretPlacementsLast renumbers each sibling list with its secrets at the
// tail. It reads the stored flag, since a document that omits secret keeps it.
func secretPlacementsLast(placements []repositories.Placement, secret map[string]bool) []repositories.Placement {
	byParent := map[string][]int{}
	var parents []string
	for i, placement := range placements {
		if _, ok := byParent[placement.ParentID]; !ok {
			parents = append(parents, placement.ParentID)
		}
		byParent[placement.ParentID] = append(byParent[placement.ParentID], i)
	}
	for _, parent := range parents {
		indexes := byParent[parent]
		slices.SortStableFunc(indexes, func(a, b int) int {
			pa, pb := placements[a], placements[b]
			if secret[pa.ObjectiveID] != secret[pb.ObjectiveID] {
				if secret[pa.ObjectiveID] {
					return 1
				}
				return -1
			}
			return cmp.Compare(pa.Position, pb.Position)
		})
		for position, i := range indexes {
			placements[i].Position = position
		}
	}
	return placements
}

func (s *ImportService) deleteOrphans(ctx context.Context, tx *bun.Tx, state *reconcileState) error {
	var objectiveIDs, blockIDs []string
	for objID := range state.objByID {
		if state.seenObjIDs[objID] {
			continue
		}
		objectiveIDs = append(objectiveIDs, objID)
		for id, b := range state.blockByID {
			if b.OwnerID == objID {
				blockIDs = append(blockIDs, id)
			}
		}
	}
	if err := s.trashedRepo.StashUploadLinksTx(ctx, tx, blockIDs); err != nil {
		return err
	}

	for _, objID := range objectiveIDs {
		obj := state.objByID[objID]
		// blocks.owner_id has no FK, so the row delete below would not cascade.
		if err := s.blockRepo.DeleteByOwnerID(ctx, tx, objID); err != nil {
			return fmt.Errorf("delete blocks for orphan objective %q: %w", obj.Slug, err)
		}
		if err := s.objectiveRepo.Delete(ctx, tx, objID); err != nil {
			return fmt.Errorf("delete orphan objective %q: %w", obj.Slug, err)
		}
		state.result.Deleted.Objectives++
		state.result.Warnings = append(state.result.Warnings,
			fmt.Sprintf("objective %q (id=%s) was in DB but not in document; deleted", obj.Slug, objID))
	}
	return nil
}

// reconcileState is what an update carries down the document walk: what the
// quest already holds, what the walk has matched so far, and the placements it
// has gathered.
type reconcileState struct {
	objByID    map[string]*models.Objective
	objBySlug  map[string]*models.Objective
	blockByID  map[string]models.Block
	seenObjIDs map[string]bool
	// seenBlockIDs is quest-wide because a block can move between lists, and its
	// old list may be walked before the new one.
	seenBlockIDs map[string]bool
	// placements are applied in one call once the whole document has been
	// walked. Writing each row where it belongs as the walk reaches it would
	// put it on a slot another row has not left yet, which is any document that
	// reorders siblings or drops one from the middle.
	placements         []repositories.Placement
	walked             []blockList
	secret             map[string]bool
	result             *ImportResult
	restoring          bool
	restoredObjectives []string
	restoredBlocks     []string
}

// reconcileObjectiveTree matches one node against what is stored and recurses,
// returning the row's id so its children can name it as their parent.
func (s *ImportService) reconcileObjectiveTree(
	ctx context.Context,
	tx *bun.Tx,
	questID, parentID string,
	position int,
	objDoc game.ObjectiveDoc,
	state *reconcileState,
) error {
	objID, err := s.reconcileObjective(ctx, tx, questID, parentID, position, objDoc, state)
	if err != nil {
		return err
	}

	for i, child := range objDoc.Children {
		if err := s.reconcileObjectiveTree(ctx, tx, questID, objID, i, child, state); err != nil {
			return err
		}
	}
	return nil
}

// ErrObjectiveIDNotInQuest is returned when a document names an objective id
// this quest does not have. Import will not guess what was meant.
var ErrObjectiveIDNotInQuest = errors.New("objective id does not belong to this quest")

// reconcileObjective matches an ObjectiveDoc to an existing objective by ID or
// slug; creates one when there is no match.

func (s *ImportService) reconcileObjective(
	ctx context.Context,
	tx *bun.Tx,
	questID, parentID string,
	position int,
	objDoc game.ObjectiveDoc,
	state *reconcileState,
) (string, error) {
	// An id naming nothing in this quest is not a near miss to be recovered by
	// slug: it is a document written against some other quest, and adopting a
	// same-slugged row would move content the author never named.
	var existingObj *models.Objective
	if objDoc.ID != "" {
		existingObj = state.objByID[objDoc.ID]
		if existingObj == nil && !state.restoring {
			return "", fmt.Errorf("%w: objective %q names id %q", ErrObjectiveIDNotInQuest, objDoc.Slug, objDoc.ID)
		}
	}
	// Restoring, an id is the row itself: another now holding its slug is a
	// different objective, and teams' progress is not filed against it.
	if existingObj == nil && objDoc.Slug != "" && (!state.restoring || objDoc.ID == "") {
		existingObj = state.objBySlug[objDoc.Slug]
	}

	if existingObj == nil {
		return s.createReconciled(ctx, tx, questID, parentID, position, objDoc, state)
	}

	state.seenObjIDs[existingObj.ID] = true
	existingObj.Title = objDoc.Title
	// Only when the document says so: an omitted key leaves what is stored,
	// the same way an omitted draft does.
	if objDoc.Description != nil {
		existingObj.Description = *objDoc.Description
	}
	existingObj.Slug = objDoc.Slug
	// An omitted key leaves the stored state alone: a document with no opinion
	// about draft must not publish a section somebody deliberately parked.
	if objDoc.Draft != nil {
		existingObj.Draft = *objDoc.Draft
	}
	if objDoc.PassThrough != nil {
		existingObj.PassThrough = *objDoc.PassThrough
	}
	if objDoc.Secret != nil {
		existingObj.Secret = *objDoc.Secret
	}
	// Unlike the flags above, an omitted gate is no gate: a document that
	// leaves depends out is saying the objective is open.
	existingObj.Depends = game.NormaliseDepends(objDoc.Depends)
	existingObj.Routing = objDoc.Routing
	existingObj.ChildrenMin = objDoc.ChildrenMin
	existingObj.ChildrenMax = objDoc.ChildrenMax
	existingObj.MaxNext = objDoc.MaxNext
	existingObj.FinishLabel = objDoc.FinishLabel

	if err := s.objectiveRepo.UpdateTx(ctx, tx, existingObj); err != nil {
		return "", fmt.Errorf("update objective %q: %w", objDoc.Slug, err)
	}
	// UpdateTx deliberately cannot move a row. Placement is gathered for one
	// call at the end of the walk rather than written here, because a document
	// that reorders or removes a sibling would otherwise put a row on a slot
	// another row still holds.
	state.placements = append(state.placements, repositories.Placement{
		ObjectiveID: existingObj.ID, ParentID: parentID, Position: position,
	})
	state.secret[existingObj.ID] = existingObj.Secret

	if err := s.reconcileObjectiveBlocks(ctx, tx, existingObj.ID, objDoc, state); err != nil {
		return "", err
	}

	state.result.Updated.Objectives++
	return existingObj.ID, nil
}

func (s *ImportService) createReconciled(
	ctx context.Context,
	tx *bun.Tx,
	questID, parentID string,
	position int,
	objDoc game.ObjectiveDoc,
	state *reconcileState,
) (string, error) {
	keepID := state.restoring && objDoc.ID != ""
	id := ""
	if keepID {
		id = objDoc.ID
	}
	// Its blocks are matched, not created with it: one may be moving in from
	// another objective, and has to keep its id and teams' progress.
	bare := objDoc
	bare.Proof.Blocks, bare.Reveal.Blocks = nil, nil
	newObjID, _, err := s.createObjective(ctx, tx, questID, parentID, position, bare, id)
	if err != nil {
		return "", err
	}
	if keepID {
		state.restoredObjectives = append(state.restoredObjectives, newObjID)
	}
	state.result.Created.Objectives++
	if err = s.reconcileObjectiveBlocks(ctx, tx, newObjID, objDoc, state); err != nil {
		return "", err
	}
	// A new row is appended by the repository, which is the right default
	// but not what the document said. It is placed with the rest.
	state.placements = append(state.placements, repositories.Placement{
		ObjectiveID: newObjID, ParentID: parentID, Position: position,
	})
	state.secret[newObjID] = objDoc.IsSecret()
	return newObjID, nil
}

// reconcileObjectiveBlocks reconciles both of an objective's lists.
func (s *ImportService) reconcileObjectiveBlocks(
	ctx context.Context, tx *bun.Tx, objectiveID string, objDoc game.ObjectiveDoc, state *reconcileState,
) error {
	err := s.reconcileBlocks(ctx, tx, objectiveID, objDoc.Proof.Blocks, game.ContextObjectiveProof, state)
	if err != nil {
		return err
	}
	return s.reconcileBlocks(ctx, tx, objectiveID, objDoc.Reveal.Blocks, game.ContextObjectiveReveal, state)
}

// reconcileBlocks reconciles blocks for a given owner+context.
// Blocks with IDs are matched and updated; blocks without IDs are created.
// Blocks in DB not present in doc are deleted.
func (s *ImportService) reconcileBlocks(
	ctx context.Context,
	tx *bun.Tx,
	ownerID string,
	docs []game.BlockDoc,
	blockCtx game.BlockContext,
	state *reconcileState,
) error {
	blockByID, result := state.blockByID, state.result
	state.walked = append(state.walked, blockList{ownerID: ownerID, ctx: blockCtx})

	for i, doc := range docs {
		idStr, _ := doc["id"].(string)
		if existing, exists := blockByID[idStr]; exists && idStr != "" {
			state.seenBlockIDs[idStr] = true
			// Update: replace Data and Points. Owner and context follow the
			// document, as a block can be moved between lists.
			blockType, _ := doc["type"].(string)
			data, points, err := updatedBlockData(existing, doc, state.restoring)
			if err != nil {
				return fmt.Errorf("block %q: %w", idStr, err)
			}
			existing.Type = blockType
			existing.Data = data
			existing.Points = points
			existing.Ordering = i
			existing.OwnerID = ownerID
			existing.Context = blockCtx
			blockByID[idStr] = existing

			if _, err := tx.NewUpdate().
				Model(&existing).
				Column("type", "data", "points", "ordering", "owner_id", "context").
				WherePK().
				Exec(ctx); err != nil {
				return fmt.Errorf("update block %q: %w", idStr, err)
			}
			result.Updated.Blocks++
			continue
		}

		// Create new block (ID absent or not found in DB)
		keepID := state.restoring && idStr != ""
		block, err := docToBlock(doc, ownerID, i, keepID)
		if err != nil {
			return fmt.Errorf("block[%d]: %w", i, err)
		}
		if _, err := s.blockRepo.CreateTx(ctx, tx, block, ownerID, blockCtx); err != nil {
			return fmt.Errorf("create block[%d]: %w", i, err)
		}
		if keepID {
			state.restoredBlocks = append(state.restoredBlocks, idStr)
		}
		result.Created.Blocks++
	}

	return nil
}

// blockList names a list of blocks the walk has reconciled.
type blockList struct {
	ownerID string
	ctx     game.BlockContext
}

// deleteDroppedBlocks runs after every list is walked: a block's old list can
// come before its new one, and deleting it there would lose a block that only moved.
func (s *ImportService) deleteDroppedBlocks(ctx context.Context, tx *bun.Tx, state *reconcileState) error {
	var dropped []string
	for id, b := range state.blockByID {
		if state.seenBlockIDs[id] {
			continue
		}
		for _, list := range state.walked {
			if b.OwnerID == list.ownerID && b.Context == list.ctx {
				dropped = append(dropped, id)
				break
			}
		}
	}
	if err := s.trashedRepo.StashUploadLinksTx(ctx, tx, dropped); err != nil {
		return err
	}
	for _, id := range dropped {
		if err := s.blockRepo.Delete(ctx, tx, id); err != nil {
			return fmt.Errorf("delete block %q: %w", id, err)
		}
		delete(state.blockByID, id)
		state.result.Deleted.Blocks++
	}
	return nil
}

// --- Helpers ---

// docToBlock converts a BlockDoc to a blocks.Block ready for DB insertion.
// ownerID and ordering are set on the base block.
func docToBlock(doc game.BlockDoc, ownerID string, ordering int, keepID bool) (blocks.Block, error) {
	blockType, _ := doc["type"].(string)
	if blockType == "" {
		return nil, errors.New("block doc missing type field")
	}

	data, bPoints := docToDataAndPoints(doc)

	id := ""
	if keepID {
		id, _ = doc["id"].(string)
	}
	base := blocks.BaseBlock{
		ID:      id,
		OwnerID: ownerID,
		Type:    blockType,
		Data:    data,
		Order:   ordering,
		Points:  bPoints,
	}

	block, err := blocks.CreateFromBaseBlock(base)
	if err != nil {
		return nil, fmt.Errorf("unknown block type %q: %w", blockType, err)
	}
	if err := block.ParseData(); err != nil {
		return nil, fmt.Errorf("parse data for block type %q: %w", blockType, err)
	}
	if assigner, ok := block.(blocks.IDAssigner); ok {
		if err := assigner.AssignMissingIDs(); err != nil {
			return nil, fmt.Errorf("assign item ids for block type %q: %w", blockType, err)
		}
	}
	return block, nil
}

// updatedBlockData is what to store for a block the quest already has. A changed
// block is parsed, as one its type cannot read breaks the page it sits on. An
// undo writes back what the log held, and an unchanged block may be an old row
// its type no longer reads: neither is this document's to correct.
func updatedBlockData(existing models.Block, doc game.BlockDoc, restoring bool) (json.RawMessage, int, error) {
	data, points := docToDataAndPoints(doc)
	blockType, _ := doc["type"].(string)
	if restoring || (existing.Type == blockType && sameJSON(existing.Data, data)) {
		return data, points, nil
	}
	block, err := docToBlock(doc, existing.OwnerID, existing.Ordering, true)
	if err != nil {
		return nil, 0, err
	}
	return block.GetData(), points, nil
}

func sameJSON(a, b json.RawMessage) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}

// docToDataAndPoints extracts the block-specific data JSON and points from a BlockDoc.
// The "type", "id", and "points" fields are stripped; the rest is marshaled as Data.
func docToDataAndPoints(doc game.BlockDoc) (json.RawMessage, int) {
	var points int
	if pVal, ok := doc["points"]; ok {
		switch v := pVal.(type) {
		case float64:
			points = int(v)
		case int:
			points = v
		}
	}

	// Build data map without the promoted fields
	dataMap := make(map[string]any, len(doc))
	for k, v := range doc {
		if k == "type" || k == "id" || k == "points" {
			continue
		}
		dataMap[k] = v
	}

	data, _ := json.Marshal(dataMap)
	return data, points
}
