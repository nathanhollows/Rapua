package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/uptrace/bun"
)

// BlockReader is all that serving teams needs, and all the published copy offers.
type BlockReader interface {
	// GetByID fetches a block by its ID
	GetByID(ctx context.Context, blockID string) (blocks.Block, error)
	GetContext(ctx context.Context, blockID string) (blocks.BlockContext, error)
	// GetBlockAndStateByBlockIDAndRunCode fetches a block and its state by block ID and run code
	GetBlockAndStateByBlockIDAndRunCode(
		ctx context.Context, blockID, runCode, questID string,
	) (blocks.Block, blocks.PlayerState, error)
	// FindByOwnerID fetches all blocks for an owner (context agnostic)
	FindByOwnerID(ctx context.Context, ownerID string) (blocks.Blocks, error)
	// FindByOwnerIDAndContext fetches all blocks for an owner with specific context
	FindByOwnerIDAndContext(
		ctx context.Context,
		ownerID string,
		blockContext blocks.BlockContext,
	) (blocks.Blocks, error)
	// FindBlocksAndStatesByOwnerIDAndRunCode fetches blocks and their states by owner and run code
	FindBlocksAndStatesByOwnerIDAndRunCode(
		ctx context.Context,
		ownerID string,
		runCode string,
	) ([]blocks.Block, []blocks.PlayerState, error)
	// FindBlocksAndStatesByOwnerIDAndRunCodeWithContext fetches blocks and their states by owner, run code, and context
	FindBlocksAndStatesByOwnerIDAndRunCodeWithContext(
		ctx context.Context,
		ownerID string,
		runCode string,
		blockContext blocks.BlockContext,
	) ([]blocks.Block, []blocks.PlayerState, error)
	// FindModelsByOwnerIDs fetches raw model blocks for a list of owner IDs.
	// Unlike FindByOwnerID, the returned records preserve the Context field needed for export.
	FindModelsByOwnerIDs(ctx context.Context, ownerIDs []string) ([]models.Block, error)
	// FindOwnerIDsWithContext returns which of the given owners have at least
	// one block in a context. It answers a yes/no question, so it projects the
	// owner column rather than hydrating every block to look at one field.
	FindOwnerIDsWithContext(
		ctx context.Context, ownerIDs []string, blockContext blocks.BlockContext,
	) ([]string, error)
	// FindOwnerIDsWithCompletedBlock returns which of the given owners have a
	// block of one of the types, in the context, that the run has completed.
	FindOwnerIDsWithCompletedBlock(
		ctx context.Context, ownerIDs []string, runCode string, blockContext blocks.BlockContext, types []string,
	) ([]string, error)
	// AnyOfType reports whether any of the owners has a block of one of the
	// types in the context.
	AnyOfType(
		ctx context.Context, ownerIDs []string, blockContext blocks.BlockContext, types []string,
	) (bool, error)
}

type BlockRepository interface {
	BlockReader

	// Create creates a new block for an owner with specific context
	Create(
		ctx context.Context,
		block blocks.Block,
		ownerID string,
		blockContext blocks.BlockContext,
	) (blocks.Block, error)
	// UserOwnsBlock checks if a user owns a block
	UserOwnsBlock(ctx context.Context, userID, blockID string) (bool, error)
	// Update updates an existing block
	Update(ctx context.Context, block blocks.Block) (blocks.Block, error)
	// Delete deletes a block by its ID. Block states and uploads are left in place.
	Delete(ctx context.Context, tx *bun.Tx, blockID string) error
	// DeleteByOwnerID deletes all of an owner's blocks, leaving block states and uploads.
	DeleteByOwnerID(ctx context.Context, tx *bun.Tx, ownerID string) error
	// Reorder reorders the blocks for a specific location
	Reorder(ctx context.Context, blockIDs []string) error
	// CreateMany adds blocks to the end of a list in one transaction, so a set
	// that belongs together is all there or not there at all. The blocks come
	// back in the order given, with their new IDs.
	CreateMany(
		ctx context.Context, list []blocks.Block, ownerID string, blockContext blocks.BlockContext,
	) ([]blocks.Block, error)
	// Move puts a block in another context and orders the list it joins, in one
	// transaction, so a failure cannot leave it in neither.
	Move(ctx context.Context, blockID string, blockContext blocks.BlockContext, order []string) error
	// DuplicateBlocksByOwner duplicates all blocks from oldOwnerID to newOwnerID
	// Preserves all block properties including context, ordering, points, etc.
	DuplicateBlocksByOwner(ctx context.Context, oldOwnerID, newOwnerID string) error
	// DuplicateBlocksByOwnerTx returns the source id of each new block id.
	DuplicateBlocksByOwnerTx(
		ctx context.Context, tx *bun.Tx, oldOwnerID, newOwnerID string,
	) (map[string]string, error)
	// CreateTx creates a new block within a transaction
	CreateTx(
		ctx context.Context,
		tx *bun.Tx,
		block blocks.Block,
		ownerID string,
		blockContext blocks.BlockContext,
	) (blocks.Block, error)
	// BulkCreate inserts multiple blocks for an owner with specific context
	// Blocks should have Order set explicitly; IDs will be generated
	BulkCreate(ctx context.Context, blockList []blocks.Block, ownerID string, blockContext blocks.BlockContext) error
	// BulkCreateTx is BulkCreate within a transaction.
	BulkCreateTx(
		ctx context.Context,
		tx *bun.Tx,
		blockList []blocks.Block,
		ownerID string,
		blockContext blocks.BlockContext,
	) error
}

type blockRepository struct {
	db        *bun.DB
	stateRepo BlockStateRepository
	reading
}

func NewBlockRepository(db *bun.DB, stateRepo BlockStateRepository) BlockRepository {
	return &blockRepository{
		db:        db,
		stateRepo: stateRepo,
	}
}

// NewPublishedBlockRepository reads what has been published, for serving teams.
func NewPublishedBlockRepository(db *bun.DB, stateRepo BlockStateRepository, showsEdits ShowsEdits) BlockReader {
	return &blockRepository{db: db, stateRepo: stateRepo, reading: reading{published: true, showsEdits: showsEdits}}
}

// FindByOwnerID fetches all blocks for an owner (context agnostic).
func (r *blockRepository) FindByOwnerID(ctx context.Context, ownerID string) (blocks.Blocks, error) {
	modelBlocks := []models.Block{}
	err := r.db.NewSelect().
		Model(&modelBlocks).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("owner_id = ?", ownerID).
		Order("ordering ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	return r.convertModelsToBlocks(modelBlocks)
}

// FindModelsByOwnerIDs fetches raw model blocks for multiple owner IDs in one query.
func (r *blockRepository) FindModelsByOwnerIDs(ctx context.Context, ownerIDs []string) ([]models.Block, error) {
	if len(ownerIDs) == 0 {
		return nil, nil
	}
	var modelBlocks []models.Block
	err := r.db.NewSelect().
		Model(&modelBlocks).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("owner_id IN (?)", bun.In(ownerIDs)).
		Order("owner_id ASC", "ordering ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	return modelBlocks, nil
}

// FindOwnerIDsWithContext implements BlockRepository.
func (r *blockRepository) FindOwnerIDsWithContext(
	ctx context.Context, ownerIDs []string, blockContext blocks.BlockContext,
) ([]string, error) {
	if len(ownerIDs) == 0 {
		return nil, nil
	}
	var owners []string
	err := r.db.NewSelect().
		Model((*models.Block)(nil)).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		ColumnExpr("DISTINCT owner_id").
		Where("owner_id IN (?)", bun.In(ownerIDs)).
		Where("context = ?", blockContext).
		Scan(ctx, &owners)
	if err != nil {
		return nil, err
	}
	return owners, nil
}

// FindOwnerIDsWithCompletedBlock implements BlockRepository.
func (r *blockRepository) FindOwnerIDsWithCompletedBlock(
	ctx context.Context, ownerIDs []string, runCode string, blockContext blocks.BlockContext, types []string,
) ([]string, error) {
	if len(ownerIDs) == 0 || len(types) == 0 {
		return nil, nil
	}
	var owners []string
	err := r.db.NewSelect().
		TableExpr(r.table(ctx, "blocks", "b")).
		ColumnExpr("DISTINCT b.owner_id").
		Join("JOIN run_block_states AS s ON s.block_id = b.id AND s.run_code = ?", runCode).
		Where("b.owner_id IN (?)", bun.In(ownerIDs)).
		Where("b.context = ?", blockContext).
		Where("b.type IN (?)", bun.In(types)).
		Where("s.is_complete").
		Scan(ctx, &owners)
	if err != nil {
		return nil, err
	}
	return owners, nil
}

// AnyOfType implements BlockRepository.
func (r *blockRepository) AnyOfType(
	ctx context.Context, ownerIDs []string, blockContext blocks.BlockContext, types []string,
) (bool, error) {
	if len(ownerIDs) == 0 || len(types) == 0 {
		return false, nil
	}
	return r.db.NewSelect().
		Model((*models.Block)(nil)).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("owner_id IN (?)", bun.In(ownerIDs)).
		Where("context = ?", blockContext).
		Where("type IN (?)", bun.In(types)).
		Exists(ctx)
}

// FindByOwnerIDAndContext fetches all blocks for an owner with specific context.
func (r *blockRepository) FindByOwnerIDAndContext(
	ctx context.Context,
	ownerID string,
	blockContext blocks.BlockContext,
) (blocks.Blocks, error) {
	modelBlocks := []models.Block{}
	err := r.db.NewSelect().
		Model(&modelBlocks).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("owner_id = ? AND context = ?", ownerID, blockContext).
		Order("ordering ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	return r.convertModelsToBlocks(modelBlocks)
}

// GetByID fetches a block by its ID.
func (r *blockRepository) GetByID(ctx context.Context, blockID string) (blocks.Block, error) {
	modelBlock := &models.Block{}
	err := r.db.NewSelect().
		Model(modelBlock).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("id = ?", blockID).
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	return convertModelToBlock(modelBlock)
}

func (r *blockRepository) GetContext(ctx context.Context, blockID string) (blocks.BlockContext, error) {
	modelBlock := &models.Block{}
	err := r.db.NewSelect().
		Model(modelBlock).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Column("context").
		Where("id = ?", blockID).
		Scan(ctx)
	if err != nil {
		return "", err
	}
	return modelBlock.Context, nil
}

// UserOwnsBlock: owner_id may be an instance or an objective.
func (r *blockRepository) UserOwnsBlock(ctx context.Context, userID, blockID string) (bool, error) {
	// For start/complete blocks: owner_id IS the quest_id.
	// For objective blocks: owner_id IS the objective_id, which belongs to an instance.
	objectiveContexts := []blocks.BlockContext{blocks.ContextObjectiveProof, blocks.ContextObjectiveReveal}
	count, err := r.db.NewSelect().
		Model((*models.Block)(nil)).
		ColumnExpr("1").
		Where("id = ?", blockID).
		WhereGroup(" AND ", func(q *bun.SelectQuery) *bun.SelectQuery {
			return q.
				// Instance-owned blocks (start/complete contexts).
				WhereGroup(" OR ", func(q *bun.SelectQuery) *bun.SelectQuery {
					return q.
						Where(
							"context IN (?)",
							bun.In([]blocks.BlockContext{blocks.ContextStart, blocks.ContextFinish}),
						).
						Where("owner_id IN (SELECT id FROM quests WHERE user_id = ?)", userID)
				}).
				// Objective-owned blocks (proof/reveal contexts).
				WhereGroup(" OR ", func(q *bun.SelectQuery) *bun.SelectQuery {
					return q.
						Where("context IN (?)", bun.In(objectiveContexts)).
						Where("owner_id IN (SELECT id FROM objectives WHERE quest_id IN (SELECT id FROM quests WHERE user_id = ?))", userID)
				})
		}).
		Limit(1).
		Count(ctx)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// Create saves a new block to the database.
func (r *blockRepository) Create(
	ctx context.Context,
	block blocks.Block,
	ownerID string,
	blockContext blocks.BlockContext,
) (blocks.Block, error) {
	modelBlock := models.Block{
		ID:                 uuid.New().String(),
		OwnerID:            ownerID,
		Type:               block.GetType(),
		Context:            blockContext,
		Data:               block.GetData(),
		Ordering:           block.GetOrder(),
		Points:             block.GetPoints(),
		ValidationRequired: block.RequiresValidation(),
	}

	count, err := r.db.NewSelect().
		Model((*models.Block)(nil)).
		Where("owner_id = ? AND context = ?", ownerID, blockContext).
		Count(ctx)
	if err != nil {
		return nil, err
	}
	modelBlock.Ordering = count

	// Insert into database

	_, err = r.db.NewInsert().Model(&modelBlock).Exec(ctx)
	if err != nil {
		return nil, err
	}
	// Convert back to block and return
	createdBlock, err := convertModelToBlock(&modelBlock)
	if err != nil {
		return nil, err
	}
	return createdBlock, nil
}

// CreateTx creates a new block within a transaction.
func (r *blockRepository) CreateTx(
	ctx context.Context,
	tx *bun.Tx,
	block blocks.Block,
	ownerID string,
	blockContext blocks.BlockContext,
) (blocks.Block, error) {
	blockID := block.GetID()
	if blockID == "" {
		blockID = uuid.New().String()
	}
	modelBlock := models.Block{
		ID:                 blockID,
		OwnerID:            ownerID,
		Type:               block.GetType(),
		Context:            blockContext,
		Data:               block.GetData(),
		Ordering:           block.GetOrder(),
		Points:             block.GetPoints(),
		ValidationRequired: block.RequiresValidation(),
	}

	_, err := tx.NewInsert().Model(&modelBlock).Exec(ctx)
	if err != nil {
		return nil, err
	}
	createdBlock, err := convertModelToBlock(&modelBlock)
	if err != nil {
		return nil, err
	}
	return createdBlock, nil
}

// Update saves an existing block to the database.
func (r *blockRepository) Update(ctx context.Context, block blocks.Block) (blocks.Block, error) {
	modelBlock := convertBlockToModel(block)
	_, err := r.db.NewUpdate().
		Model(&modelBlock).
		Column("data", "ordering", "points").
		WherePK().
		Exec(ctx)
	if err != nil {
		return nil, err
	}
	// Convert back to block and return
	updatedBlock, err := convertModelToBlock(&modelBlock)
	if err != nil {
		return nil, err
	}
	return updatedBlock, nil
}

// Convert block to model. Context is intentionally left zero: blocks.Block
// doesn't expose its own context, and the only caller (Update) restricts its
// write to data/ordering/points, so Context is never persisted from here.
func convertBlockToModel(block blocks.Block) models.Block {
	return models.Block{
		ID:                 block.GetID(),
		OwnerID:            block.GetOwnerID(),
		Type:               block.GetType(),
		Ordering:           block.GetOrder(),
		Data:               block.GetData(),
		Points:             block.GetPoints(),
		ValidationRequired: block.RequiresValidation(),
	}
}

func (r *blockRepository) convertModelsToBlocks(modelBlocks []models.Block) (blocks.Blocks, error) {
	b := make(blocks.Blocks, 0, len(modelBlocks))
	for _, modelBlock := range modelBlocks {
		block, err := convertModelToBlock(&modelBlock)
		if err != nil {
			// A row whose type is not registered is skipped rather than
			// failing the page. That covers a branch where the type exists and
			// a type that has since been retired, and it is silent either way:
			// the block simply is not there, and any gate it held opens. So
			// retiring a type means deleting its rows in the same change, not
			// leaving them for this to swallow.
			if errors.Is(err, blocks.ErrBlockTypeNotFound) {
				continue
			}
			return nil, err
		}
		b = append(b, block)
	}
	return b, nil
}

func convertModelToBlock(model *models.Block) (blocks.Block, error) {
	// Convert model to block
	newBlock, err := blocks.CreateFromBaseBlock(blocks.BaseBlock{
		ID:      model.ID,
		OwnerID: model.OwnerID,
		Type:    model.Type,
		Data:    model.Data,
		Order:   model.Ordering,
		Points:  model.Points,
	})
	if err != nil {
		return nil, err
	}
	err = newBlock.ParseData()
	if err != nil {
		return nil, err
	}
	return newBlock, nil
}

// Delete deletes a block from the database.
func (r *blockRepository) Delete(ctx context.Context, tx *bun.Tx, blockID string) error {
	_, err := tx.NewDelete().Model(&models.Block{}).Where("id = ?", blockID).Exec(ctx)
	return err
}

// DeleteByOwnerID deletes all of an owner's blocks.
func (r *blockRepository) DeleteByOwnerID(ctx context.Context, tx *bun.Tx, ownerID string) error {
	if _, err := tx.NewDelete().Model(&models.Block{}).Where("owner_id = ?", ownerID).Exec(ctx); err != nil {
		return fmt.Errorf("deleting blocks for owner %s: %w", ownerID, err)
	}
	return nil
}

func (r *blockRepository) CreateMany(
	ctx context.Context, list []blocks.Block, ownerID string, blockContext blocks.BlockContext,
) ([]blocks.Block, error) {
	created := make([]blocks.Block, 0, len(list))
	err := r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		count, err := tx.NewSelect().
			Model((*models.Block)(nil)).
			Where("owner_id = ? AND context = ?", ownerID, blockContext).
			Count(ctx)
		if err != nil {
			return err
		}
		for i, block := range list {
			model := models.Block{
				ID:                 uuid.New().String(),
				OwnerID:            ownerID,
				Type:               block.GetType(),
				Context:            blockContext,
				Data:               block.GetData(),
				Ordering:           count + i,
				Points:             block.GetPoints(),
				ValidationRequired: block.RequiresValidation(),
			}
			if _, err = tx.NewInsert().Model(&model).Exec(ctx); err != nil {
				return err
			}
			made, convErr := convertModelToBlock(&model)
			if convErr != nil {
				return convErr
			}
			created = append(created, made)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// Reorder reorders the blocks.
func (r *blockRepository) Reorder(ctx context.Context, blockIDs []string) error {
	return reorderBlocks(ctx, r.db, blockIDs)
}

func (r *blockRepository) Move(
	ctx context.Context, blockID string, blockContext blocks.BlockContext, order []string,
) error {
	return r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().
			Model((*models.Block)(nil)).
			Set("context = ?", string(blockContext)).
			Where("id = ?", blockID).
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, rowsErr := res.RowsAffected(); rowsErr == nil && n == 0 {
			return sql.ErrNoRows
		}
		return reorderBlocks(ctx, tx, order)
	})
}

// reorderBlocks numbers the blocks in the order given. An empty list has
// nothing to number, and an empty VALUES clause is not valid SQL.
func reorderBlocks(ctx context.Context, db bun.IDB, blockIDs []string) error {
	if len(blockIDs) == 0 {
		return nil
	}
	values := make([]struct {
		ID       string `bun:"id"`
		Ordering int    `bun:"ordering"`
	}, len(blockIDs))
	for i, blockID := range blockIDs {
		values[i].ID = blockID
		values[i].Ordering = i
	}
	vals := db.NewValues(&values)
	_, err := db.NewUpdate().
		With("_data", vals).
		Model((*models.Block)(nil)).
		TableExpr("_data").
		Set("ordering = _data.ordering").
		Where("block.id = _data.id").
		Exec(ctx)
	return err
}

// FindBlocksAndStatesByOwnerIDAndRunCode fetches all blocks for an owner with their existing player states.
// Does not create missing states - that's the service layer's responsibility.
func (r *blockRepository) FindBlocksAndStatesByOwnerIDAndRunCode(
	ctx context.Context,
	ownerID string,
	runCode string,
) ([]blocks.Block, []blocks.PlayerState, error) {
	if runCode == "" {
		return nil, nil, errors.New("team code must be set")
	}

	modelBlocks := []models.Block{}
	states := []models.RunBlockState{}

	err := r.db.NewSelect().
		Model(&modelBlocks).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("owner_id = ?", ownerID).
		Order("ordering ASC").
		Scan(ctx)
	if err != nil {
		return nil, nil, err
	}

	err = r.db.NewSelect().
		Model(&states).
		Where("block_id IN (?)", r.db.NewSelect().Model((*models.Block)(nil)).
			ModelTableExpr(r.table(ctx, "blocks", "block")).
			Column("id").Where("owner_id = ?", ownerID)).
		Where("run_code = ?", runCode).
		Scan(ctx)
	if err != nil {
		return nil, nil, err
	}

	foundBlocks, err := r.convertModelsToBlocks(modelBlocks)
	if err != nil {
		return nil, nil, err
	}

	playerStates := make([]blocks.PlayerState, 0, len(states))
	for _, state := range states {
		playerStates = append(playerStates, convertModelToPlayerStateData(state))
	}

	return foundBlocks, playerStates, nil
}

// FindBlocksAndStatesByOwnerIDAndRunCodeWithContext fetches blocks for an owner with specific context and their existing player states.
// Does not create missing states - that's the service layer's responsibility.
func (r *blockRepository) FindBlocksAndStatesByOwnerIDAndRunCodeWithContext(
	ctx context.Context,
	ownerID string,
	runCode string,
	blockContext blocks.BlockContext,
) ([]blocks.Block, []blocks.PlayerState, error) {
	if runCode == "" {
		return nil, nil, errors.New("team code must be set")
	}

	modelBlocks := []models.Block{}
	states := []models.RunBlockState{}

	err := r.db.NewSelect().
		Model(&modelBlocks).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("owner_id = ? AND context = ?", ownerID, blockContext).
		Order("ordering ASC").
		Scan(ctx)
	if err != nil {
		return nil, nil, err
	}

	err = r.db.NewSelect().
		Model(&states).
		Where("block_id IN (?)", r.db.NewSelect().Model((*models.Block)(nil)).
			ModelTableExpr(r.table(ctx, "blocks", "block")).
			Column("id").Where("owner_id = ? AND context = ?", ownerID, blockContext)).
		Where("run_code = ?", runCode).
		Scan(ctx)
	if err != nil {
		return nil, nil, err
	}

	foundBlocks, err := r.convertModelsToBlocks(modelBlocks)
	if err != nil {
		return nil, nil, err
	}

	playerStates := make([]blocks.PlayerState, 0, len(states))
	for _, state := range states {
		playerStates = append(playerStates, convertModelToPlayerStateData(state))
	}

	return foundBlocks, playerStates, nil
}

// GetBlockAndStateByBlockIDAndRunCode fetches a block by its ID with the player state for a given run.
func (r *blockRepository) GetBlockAndStateByBlockIDAndRunCode(
	ctx context.Context,
	blockID, runCode, questID string,
) (blocks.Block, blocks.PlayerState, error) {
	modelBlock := models.Block{}
	err := r.db.NewSelect().
		Model(&modelBlock).
		ModelTableExpr(r.table(ctx, "blocks", "block")).
		Where("id = ?", blockID).
		Scan(ctx)
	if err != nil {
		return nil, nil, err
	}

	state, err := r.stateRepo.GetByBlockAndRun(ctx, blockID, runCode, questID)
	if err != nil && err.Error() != "sql: no rows in result set" {
		return nil, nil, err
	} else if err != nil {
		state, err = r.stateRepo.NewBlockState(ctx, blockID, runCode, questID)
		if err != nil {
			return nil, nil, err
		}
	}

	block, err := convertModelToBlock(&modelBlock)
	if err != nil {
		return nil, nil, err
	}

	return block, state, nil
}

// DuplicateBlocksByOwner duplicates all blocks from one owner to another.
// This is more efficient than fetching, converting to domain, and recreating blocks
// because it preserves all fields (including context) at the model layer.
func (r *blockRepository) DuplicateBlocksByOwner(
	ctx context.Context,
	oldOwnerID, newOwnerID string,
) error {
	// Fetch all blocks for the old owner
	var originalBlocks []models.Block
	err := r.db.NewSelect().
		Model(&originalBlocks).
		Where("owner_id = ?", oldOwnerID).
		Scan(ctx)
	if err != nil {
		return err
	}

	// Nothing to duplicate
	if len(originalBlocks) == 0 {
		return nil
	}

	// Create new blocks with new IDs and owner
	newBlocks := make([]models.Block, len(originalBlocks))
	for i, original := range originalBlocks {
		newBlocks[i] = models.Block{
			ID:                 uuid.New().String(),
			OwnerID:            newOwnerID,
			Type:               original.Type,
			Context:            original.Context,
			Data:               original.Data,
			Ordering:           original.Ordering,
			Points:             original.Points,
			ValidationRequired: original.ValidationRequired,
		}
	}

	// Bulk insert all blocks
	_, err = r.db.NewInsert().
		Model(&newBlocks).
		Exec(ctx)

	return err
}

// DuplicateBlocksByOwnerTx duplicates all blocks from one owner to another within a transaction.
func (r *blockRepository) DuplicateBlocksByOwnerTx(
	ctx context.Context,
	tx *bun.Tx,
	oldOwnerID, newOwnerID string,
) (map[string]string, error) {
	// Fetch all blocks for the old owner
	var originalBlocks []models.Block
	err := tx.NewSelect().
		Model(&originalBlocks).
		Where("owner_id = ?", oldOwnerID).
		Scan(ctx)
	if err != nil {
		return nil, err
	}

	// Nothing to duplicate
	copies := make(map[string]string, len(originalBlocks))
	if len(originalBlocks) == 0 {
		return copies, nil
	}

	// Create new blocks with new IDs and owner
	newBlocks := make([]models.Block, len(originalBlocks))
	for i, original := range originalBlocks {
		newBlocks[i] = models.Block{
			ID:                 uuid.New().String(),
			OwnerID:            newOwnerID,
			Type:               original.Type,
			Context:            original.Context,
			Data:               original.Data,
			Ordering:           original.Ordering,
			Points:             original.Points,
			ValidationRequired: original.ValidationRequired,
		}
	}

	// Bulk insert all blocks
	_, err = tx.NewInsert().
		Model(&newBlocks).
		Exec(ctx)
	if err != nil {
		return nil, err
	}

	for i := range newBlocks {
		copies[newBlocks[i].ID] = originalBlocks[i].ID
	}
	return copies, nil
}

// BulkCreate inserts multiple blocks for an owner with specific context.
// Converts domain blocks to models and inserts them efficiently.
func (r *blockRepository) BulkCreate(
	ctx context.Context,
	blockList []blocks.Block,
	ownerID string,
	blockContext blocks.BlockContext,
) error {
	return bulkInsertBlocks(ctx, r.db, blockList, ownerID, blockContext)
}

// BulkCreateTx implements BlockRepository.
func (r *blockRepository) BulkCreateTx(
	ctx context.Context,
	tx *bun.Tx,
	blockList []blocks.Block,
	ownerID string,
	blockContext blocks.BlockContext,
) error {
	return bulkInsertBlocks(ctx, tx, blockList, ownerID, blockContext)
}

func bulkInsertBlocks(
	ctx context.Context,
	db bun.IDB,
	blockList []blocks.Block,
	ownerID string,
	blockContext blocks.BlockContext,
) error {
	if len(blockList) == 0 {
		return nil
	}

	modelBlocks := make([]models.Block, len(blockList))
	for i, block := range blockList {
		modelBlocks[i] = models.Block{
			ID:                 uuid.New().String(),
			OwnerID:            ownerID,
			Type:               block.GetType(),
			Context:            blockContext,
			Data:               block.GetData(),
			Ordering:           block.GetOrder(),
			Points:             block.GetPoints(),
			ValidationRequired: block.RequiresValidation(),
		}
	}

	_, err := db.NewInsert().Model(&modelBlocks).Exec(ctx)
	return err
}
