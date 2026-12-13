package admin

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/a-h/templ"
	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	adminTemplates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/blocks"
)

// BlockCreate creates a new block using query parameters.
func (h *Handler) BlockCreate(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "BlockCreate: parsing form", "Could not create block", "error", err)
		return
	}

	// Parse query parameters
	ownerID := r.FormValue("owner")
	contextParam := r.FormValue("context")
	blockType := r.FormValue("type")

	// Validate required parameters
	if ownerID == "" {
		h.handleError(w, r, "BlockCreate: missing owner parameter", "Owner parameter is required", "owner", ownerID)
		return
	}
	if contextParam == "" {
		h.handleError(
			w,
			r,
			"BlockCreate: missing context parameter",
			"Context parameter is required",
			"context",
			contextParam,
		)
		return
	}
	if blockType == "" {
		h.handleError(w, r, "BlockCreate: missing type parameter", "Type parameter is required", "type", blockType)
		return
	}

	// Validate context parameter
	validContexts := []blocks.BlockContext{
		blocks.ContextStart,
		blocks.ContextFinish,
		blocks.ContextObjectiveProof,
		blocks.ContextObjectiveReveal,
	}
	blockContext := blocks.BlockContext(contextParam)
	isValidContext := slices.Contains(validContexts, blocks.BlockContext(contextParam))
	if !isValidContext {
		h.handleError(
			w,
			r,
			"BlockCreate: invalid context parameter",
			"Invalid context parameter",
			"context",
			contextParam,
		)
		return
	}

	// Check access based on context type (instance for start/complete, objective otherwise)
	access, err := h.accessService.CanAdminAccessBlockOwner(r.Context(), user.ID, ownerID, blockContext)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		h.handleError(w, r, "BlockCreate: checking access", "Could not create block", "error", err)
		return
	}

	if !access {
		w.WriteHeader(http.StatusForbidden)
		h.handleError(w, r, "BlockCreate: access denied", "Could not create block. Access denied", "owner", ownerID)
		return
	}

	block, err := h.blockService.NewBlockWithOwnerAndContext(r.Context(), ownerID, blockContext, blockType)
	if err != nil {
		// A block the page cannot hold is the request's fault, not the server's.
		status := http.StatusInternalServerError
		if errors.Is(err, services.ErrBlockNotValidForContext) {
			status = http.StatusBadRequest
		}
		h.handleErrorWithStatus(w, r, status, "BlockCreate: creating block", "Could not create block", "error", err)
		return
	}

	err = adminTemplates.ObjectiveBlockAdded(user.CurrentQuest.Settings, block, blockContext, true).
		Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "BlockCreate: rendering template", "error", err)
	}
	// After the block's own markup, since this rides the same response as an
	// out-of-band swap. Adding the first interactive block or the first start
	// button is precisely when the block-presence diagnostics clear, so
	// without this the panel keeps telling the author their fix failed.
	h.refreshLintPanel(w, r, ownerID, blockContext)
}

// BlockKit adds a section template's blocks together or not at all.
// POST /admin/blocks/kit  (owner, context, kit).
func (h *Handler) BlockKit(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleErrorWithStatus(
			w, r, http.StatusBadRequest, "BlockKit: parsing form", "Could not add the template", "error", err,
		)
		return
	}
	ownerID := r.FormValue("owner")
	blockContext := blocks.BlockContext(r.FormValue("context"))
	kit := services.BlockKit(r.FormValue("kit"))

	if ownerID == "" || kit == "" {
		h.handleErrorWithStatus(
			w, r, http.StatusBadRequest, "BlockKit: missing parameter", "Could not add the template",
			"owner", ownerID, "kit", kit,
		)
		return
	}
	pageKit := kit.IsPageKit()
	onSystemPage := blockContext == blocks.ContextStart || blockContext == blocks.ContextFinish
	onObjective := blockContext == blocks.ContextObjectiveProof || blockContext == blocks.ContextObjectiveReveal
	// A page template goes on a page and an objective template on an objective.
	if !(pageKit && onSystemPage) && !(!pageKit && onObjective) {
		h.handleErrorWithStatus(
			w, r, http.StatusBadRequest, "BlockKit: invalid context", "Could not add the template",
			"context", blockContext,
		)
		return
	}

	access, err := h.accessService.CanAdminAccessBlockOwner(r.Context(), user.ID, ownerID, blockContext)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		h.handleError(w, r, "BlockKit: checking access", "Could not add the template", "error", err)
		return
	}
	if !access {
		w.WriteHeader(http.StatusForbidden)
		h.handleError(w, r, "BlockKit: access denied", "Could not add the template. Access denied", "owner", ownerID)
		return
	}

	points := 0
	if user.CurrentQuest.Settings.EnablePoints {
		points = services.DefaultKitPoints
	}
	var made []blocks.Block
	if pageKit {
		made, err = h.blockService.CreatePageKit(r.Context(), ownerID, blockContext, kit, user.CurrentQuest.Name)
	} else {
		made, err = h.blockService.CreateKit(r.Context(), ownerID, blockContext, kit, points)
	}
	if errors.Is(err, services.ErrPageNotEmpty) {
		h.handleErrorWithStatus(
			w, r, http.StatusConflict, "BlockKit: page not empty", "That page already has blocks, so a template can't be added",
			"error", err,
		)
		return
	}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, services.ErrUnknownBlockKit) || errors.Is(err, services.ErrBlockNotValidForContext) {
			status = http.StatusBadRequest
		}
		h.handleErrorWithStatus(w, r, status, "BlockKit: creating blocks", "Could not add the template", "error", err)
		return
	}

	selected := firstInteractive(made)
	for i, block := range made {
		err = adminTemplates.ObjectiveBlockAdded(
			user.CurrentQuest.Settings, block, blockContext, i == selected,
		).Render(r.Context(), w)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "BlockKit: rendering template", "error", err)
		}
	}
	h.refreshLintPanel(w, r, ownerID, blockContext)
}

// firstInteractive is the block worth putting the cursor in after a kit lands.
func firstInteractive(list []blocks.Block) int {
	for i, block := range list {
		if game.CanSetVars(block) || block.RequiresValidation() {
			return i
		}
	}
	return 0
}

// BlockGet retrieves a single block by ID.
// GET /admin/blocks/{id}.
func (h *Handler) BlockGet(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	blockID := chi.URLParam(r, "id")
	if blockID == "" {
		h.handleError(w, r, "BlockGet: missing block ID", "Block ID is required", "id", blockID)
		return
	}

	access, err := h.accessService.CanAdminAccessBlock(r.Context(), user.ID, blockID)
	if err != nil {
		h.handleError(w, r, "BlockGet: checking access", "Could not retrieve block", "error", err)
		return
	}
	if !access {
		h.handleError(w, r, "BlockGet: access denied", "Could not retrieve block. Access denied", "blockID", blockID)
		return
	}

	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleError(w, r, "BlockGet: getting block", "Could not find block", "error", err)
		return
	}

	err = templates.RenderAdminEdit(user.CurrentQuest.Settings, block).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "BlockGet: rendering template", "error", err)
	}
}

// BlockUpdate updates a block.
// PUT /admin/blocks/{id}.
func (h *Handler) BlockUpdate(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	blockID := chi.URLParam(r, "id")
	if blockID == "" {
		h.handleError(w, r, "BlockUpdate: missing block ID", "Block ID is required", "id", blockID)
		return
	}

	access, err := h.accessService.CanAdminAccessBlock(r.Context(), user.ID, blockID)
	if err != nil {
		h.handleError(w, r, "BlockUpdate: checking access", "Could not update block", "error", err)
		return
	}
	if !access {
		h.handleError(w, r, "BlockUpdate: access denied", "Could not update block. Access denied", "blockID", blockID)
		return
	}

	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleError(w, r, "BlockUpdate: getting block", "Could not update block", "error", err)
		return
	}

	err = r.ParseForm()
	if err != nil {
		h.handleError(w, r, "BlockUpdate: parsing form", "Could not update block", "error", err)
		return
	}

	data := make(map[string][]string)
	maps.Copy(data, r.PostForm)

	_, err = h.blockService.UpdateBlock(r.Context(), block, data)
	if err != nil {
		h.handleError(w, r, "BlockUpdate: updating block", "Could not update block", "error", err)
		return
	}

	h.refreshLintPanel(w, r, block.GetOwnerID(), h.contextOfBlock(r, block))
	h.handleSuccess(w, r, "Block updated")
}

// BlockDelete deletes a block by ID.
// DELETE /admin/blocks/{id}.
func (h *Handler) BlockDelete(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	blockID := chi.URLParam(r, "id")
	if blockID == "" {
		h.handleError(w, r, "BlockDeleteRESTful: missing block ID", "Block ID is required", "id", blockID)
		return
	}

	access, err := h.accessService.CanAdminAccessBlock(r.Context(), user.ID, blockID)
	if err != nil {
		h.handleError(w, r, "BlockDeleteRESTful: checking access", "Could not delete block", "error", err)
		return
	}
	if !access {
		h.handleError(
			w,
			r,
			"BlockDeleteRESTful: access denied",
			"Could not delete block. Access denied",
			"blockID",
			blockID,
		)
		return
	}

	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleError(w, r, "BlockDeleteRESTful: getting block", "Could not delete block", "error", err)
		return
	}

	// Read before the delete: afterwards the row is gone and the lookup can
	// only guess, which put finish-page diagnostics in the start-page panel.
	blockContext := h.contextOfBlock(r, block)

	err = h.deleteService.DeleteBlock(r.Context(), block.GetID())
	if err != nil {
		h.handleError(w, r, "BlockDeleteRESTful: deleting block", "Could not delete block", "error", err)
		return
	}

	h.refreshLintPanel(w, r, block.GetOwnerID(), blockContext)
	h.handleUndoable(w, r, "Block deleted")
}

// BlockList lists blocks with optional filtering.
// GET /admin/blocks?owner={uuid}&context={context}.
func (h *Handler) BlockList(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	// Parse query parameters
	ownerID := r.URL.Query().Get("owner")
	contextParam := r.URL.Query().Get("context")

	var foundBlocks blocks.Blocks
	var err error

	if ownerID == "" {
		h.handleError(w, r, "BlockList: missing owner parameter", "Owner parameter is required", "owner", ownerID)
		return
	}

	// Determine context for access check
	var blockContext blocks.BlockContext
	if contextParam != "" {
		blockContext = blocks.BlockContext(contextParam)
	} else {
		// Default to objective-proof for context-agnostic queries: the access
		// check only cares which owner-type branch it takes (quest vs.
		// objective), and an objective owner is now the common case.
		blockContext = blocks.ContextObjectiveProof
	}

	// Check access to the owner (instance for start/complete, objective otherwise)
	access, err := h.accessService.CanAdminAccessBlockOwner(r.Context(), user.ID, ownerID, blockContext)
	if err != nil {
		h.handleError(w, r, "BlockList: checking access", "Could not list blocks", "error", err)
		return
	}
	if !access {
		h.handleError(w, r, "BlockList: access denied", "Could not list blocks. Access denied", "owner", ownerID)
		return
	}

	if contextParam != "" {
		// List blocks for specific owner and context
		foundBlocks, err = h.blockService.FindByOwnerIDAndContext(r.Context(), ownerID, blockContext)
	} else {
		// List all blocks for owner (context agnostic)
		foundBlocks, err = h.blockService.FindByOwnerID(r.Context(), ownerID)
	}

	if err != nil {
		h.handleError(w, r, "BlockList: finding blocks", "Could not list blocks", "error", err)
		return
	}

	// Return JSON response for API
	w.Header().Set("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(foundBlocks)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "BlockList: encoding JSON", "error", err)
		h.handleError(w, r, "BlockList: encoding response", "Could not encode response", "error", err)
	}
}

// BlockReorder reorders blocks.
// POST /admin/blocks/reorder.
func (h *Handler) BlockReorder(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	err := r.ParseForm()
	if err != nil {
		h.handleErrorWithStatus(
			w, r, http.StatusBadRequest, "BlockReorder: parsing form", "Could not reorder blocks", "error", err,
		)
		return
	}

	blockOrder := r.Form["block_id"]

	for _, blockID := range blockOrder {
		access, accessErr := h.accessService.CanAdminAccessBlock(r.Context(), user.ID, blockID)
		if accessErr != nil {
			h.handleErrorWithStatus(
				w, r, http.StatusInternalServerError,
				"BlockReorder: checking access", "Could not reorder blocks", "error", accessErr,
			)
			return
		}
		if !access {
			h.handleErrorWithStatus(
				w, r, http.StatusForbidden,
				"BlockReorder: access denied", "Could not reorder blocks. Access denied", "blockID", blockID,
			)
			return
		}
	}

	err = h.blockService.ReorderBlocks(r.Context(), blockOrder)
	if err != nil {
		h.handleErrorWithStatus(
			w, r, http.StatusInternalServerError,
			"BlockReorder: reordering blocks", "Could not reorder blocks", "error", err,
		)
		return
	}

	h.handleUndoable(w, r, "Blocks reordered")
}

// BlockMove puts a block in the other half of its objective, and saves the
// order of the list it joins. The same request carries both, so the block is
// never in one list with the other's order.
// POST /admin/blocks/{id}/move  (context, block_id...).
func (h *Handler) BlockMove(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	blockID := chi.URLParam(r, "id")
	if err := r.ParseForm(); err != nil {
		h.handleErrorWithStatus(
			w, r, http.StatusBadRequest, "BlockMove: parsing form", "Could not move block", "error", err,
		)
		return
	}
	to := blocks.BlockContext(r.FormValue("context"))
	order := r.Form["block_id"]

	for _, id := range append([]string{blockID}, order...) {
		access, err := h.accessService.CanAdminAccessBlock(r.Context(), user.ID, id)
		if err != nil {
			h.handleErrorWithStatus(
				w, r, http.StatusInternalServerError,
				"BlockMove: checking access", "Could not move block", "error", err,
			)
			return
		}
		if !access {
			h.handleErrorWithStatus(
				w, r, http.StatusForbidden,
				"BlockMove: access denied", "Could not move block. Access denied", "blockID", id,
			)
			return
		}
	}

	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleErrorWithStatus(
			w, r, http.StatusInternalServerError, "BlockMove: getting block", "Could not move block", "error", err,
		)
		return
	}

	if err = h.blockService.MoveBlock(r.Context(), blockID, to, order); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, services.ErrBlockNotMovable) || errors.Is(err, services.ErrBlockNotValidForContext) {
			status = http.StatusBadRequest
		}
		h.handleErrorWithStatus(w, r, status, "BlockMove: moving block", "Could not move block", "error", err)
		return
	}

	h.refreshLintPanel(w, r, block.GetOwnerID(), to)
	h.handleSuccess(w, r, "Block moved")
}

// contextOfBlock finds which context a block sits in by asking its owner for
// each. Only the system pages need the answer, and the Block interface does
// not carry a context: it is a property of the row, not of the block type.
func (h *Handler) contextOfBlock(r *http.Request, block blocks.Block) blocks.BlockContext {
	for _, candidate := range []blocks.BlockContext{blocks.ContextStart, blocks.ContextFinish} {
		found, err := h.blockService.FindByOwnerIDAndContext(r.Context(), block.GetOwnerID(), candidate)
		if err != nil {
			continue
		}
		for _, b := range found {
			if b.GetID() == block.GetID() {
				return candidate
			}
		}
	}
	return blocks.ContextStart
}

// refreshLintPanel re-renders the lint panel for whichever editor the block
// belongs to, as an out-of-band swap alongside the toast.
//
// Blocks are the one edit that can raise or clear a diagnostic without
// touching an objective's own fields: PROOF_CONTEXT_NO_INTERACTIVE_BLOCK and
// NO_START_BUTTON are both about which blocks are present, and both were
// invisible on the page that could fix them.
func (h *Handler) refreshLintPanel(
	w http.ResponseWriter, r *http.Request, ownerID string, blockContext blocks.BlockContext,
) {
	user := h.UserFromContext(r.Context())

	lintResult, err := h.lintService.LintQuest(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "refreshLintPanel: linting quest",
			"error", err, "quest_id", user.CurrentQuestID)
		lintResult = services.QuestLint{Unavailable: true}
	}

	// The quest owns the start and finish pages; any other owner is an
	// objective, and QuestLint knows which of those is the root.
	var panel templ.Component
	if ownerID == user.CurrentQuestID {
		panel = adminTemplates.SystemPageLintOOB(lintResult, systemPageLintPrefix(blockContext))
	} else {
		panel = adminTemplates.ObjectiveLintPanelOOB(lintResult, ownerID)
	}

	if renderErr := panel.Render(r.Context(), w); renderErr != nil {
		h.logger.ErrorContext(r.Context(), "refreshLintPanel: rendering panel", "error", renderErr)
	}
}
