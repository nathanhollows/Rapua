package players

import (
	"fmt"
	"maps"
	"net/http"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/blocks"
	playerTemplates "github.com/nathanhollows/Rapua/v8/internal/templates/players"
	"github.com/nathanhollows/Rapua/v8/models"
)

// GetTeamNameBlock returns the team name block with proper state.
func (h *PlayerHandler) GetTeamNameBlock(w http.ResponseWriter, r *http.Request) {
	blockID := chi.URLParam(r, "id")

	team, err := h.getRunFromContext(r.Context())
	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"failed to get team from context for team name block",
			"error", err.Error(),
			"block_id", blockID,
		)
		h.handleError(
			w,
			r,
			"getting team from context",
			"Unable to load your team information. Please try refreshing the page.",
		)
		return
	}

	// Get the block
	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleError(
			w,
			r,
			fmt.Errorf("getting block %s: %w", blockID, err).Error(),
			"This block could not be found. It may have been deleted by the game organiser.",
		)
		return
	}

	// Ensure it's a team name block
	teamNameBlock, ok := block.(*blocks.TeamNameChangerBlock)
	if !ok {
		h.handleError(
			w,
			r,
			"invalid block type",
			"This block has an unexpected configuration. Please contact the game organiser.",
		)
		return
	}

	// Determine which template to render based on team state
	if team.Name == "" {
		// No name set - show incomplete form
		err = templates.TeamNameChangerForm(*teamNameBlock, "").Render(r.Context(), w)
	} else {
		// Name is set - show complete state (or editable if AllowChanging is true)
		err = templates.TeamNameChangerComplete(
			*teamNameBlock, team.Name, teamNameBlock.AllowChanging,
		).Render(r.Context(), w)
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"failed to render team name block template",
			"error", err.Error(),
			"block_id", blockID,
			"team_code", team.Code,
			"has_team_name", team.Name != "",
		)
	}
}

// GetGameStatusAlertBlock returns the game status alert block with proper state.
func (h *PlayerHandler) GetGameStatusAlertBlock(w http.ResponseWriter, r *http.Request) {
	blockID := chi.URLParam(r, "id")

	team, err := h.getRunFromContext(r.Context())
	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"failed to get team from context for game status alert block",
			"error", err.Error(),
			"block_id", blockID,
		)
		h.handleError(w, r, "getting team from context", "Unable to load game status. Please try refreshing the page.")
		return
	}

	// Get the block
	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleError(w, r, fmt.Errorf("getting block %s: %w", blockID, err).Error(), "This block could not be found.")
		return
	}

	// Ensure it's a game status alert block
	gameStatusBlock, ok := block.(*blocks.GameStatusAlertBlock)
	if !ok {
		h.handleError(w, r, "invalid block type", "This block has an unexpected configuration.")
		return
	}

	// Determine which template to render based on instance status
	status := team.Quest.GetStatus()
	switch status {
	case models.Closed:
		err = templates.GameStatusAlertClosed(*gameStatusBlock).Render(r.Context(), w)
	case models.Scheduled:
		err = templates.GameStatusAlertScheduled(*gameStatusBlock, team.Quest.StartTime.Time).Render(r.Context(), w)
	case models.Active:
		err = templates.GameStatusAlertActive(*gameStatusBlock).Render(r.Context(), w)
	default:
		err = templates.GameStatusAlertClosed(*gameStatusBlock).Render(r.Context(), w)
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"failed to render game status alert block template",
			"error", err.Error(),
			"block_id", blockID,
			"instance_status", status.String(),
		)
	}
}

// GetStartGameButtonBlock returns the start game button block with proper state.
func (h *PlayerHandler) GetStartGameButtonBlock(w http.ResponseWriter, r *http.Request) {
	blockID := chi.URLParam(r, "id")

	team, err := h.getRunFromContext(r.Context())
	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"failed to get team from context for start game button block",
			"error", err.Error(),
			"block_id", blockID,
		)
		h.handleError(w, r, "getting team from context", "Unable to load start button. Please try refreshing the page.")
		return
	}

	// Get the block
	block, err := h.blockService.GetByBlockID(r.Context(), blockID)
	if err != nil {
		h.handleError(w, r, fmt.Errorf("getting block %s: %w", blockID, err).Error(), "This block could not be found.")
		return
	}

	// Ensure it's a start game button block
	startButtonBlock, ok := block.(*blocks.StartGameButtonBlock)
	if !ok {
		h.handleError(w, r, "invalid block type", "This block has an unexpected configuration.")
		return
	}

	// Determine which template to render based on instance status
	status := team.Quest.GetStatus()
	switch status {
	case models.Closed:
		err = templates.StartGameButtonClosed(*startButtonBlock).Render(r.Context(), w)
	case models.Scheduled:
		err = templates.StartGameButtonScheduled(*startButtonBlock).Render(r.Context(), w)
	case models.Active:
		err = templates.StartGameButtonActive(*startButtonBlock).Render(r.Context(), w)
	default:
		err = templates.StartGameButtonClosed(*startButtonBlock).Render(r.Context(), w)
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"failed to render start game button block template",
			"error", err.Error(),
			"block_id", blockID,
			"instance_status", status.String(),
		)
	}
}

// ValidateBlock runs input validation on the block.
func (h *PlayerHandler) ValidateBlock(w http.ResponseWriter, r *http.Request) {
	team, err := h.getRunFromContext(r.Context())
	if err != nil {
		h.handleError(w, r, "validateBlock: getting team from context", "Something went wrong!")
		return
	}

	err = r.ParseForm()
	if err != nil {
		h.handleError(w, r, fmt.Errorf("validateBlock: parsing form: %w", err).Error(), "Something went wrong!")
		return
	}
	data := make(map[string][]string)
	maps.Copy(data, r.PostForm)

	state, block, err := h.checkInService.ValidateAndUpdateBlockState(r.Context(), *team, data)
	if err != nil {
		blockID := "unknown"
		if block != nil {
			blockID = block.GetID()
		}
		h.logger.ErrorContext(r.Context(),
			"validateBlock: validating and updating block state",
			"Something went wrong. Please try again.",
			err,
			"block",
			blockID,
			"team",
			team.Code,
		)
		return
	}

	err = templates.RenderPlayerUpdate(team.Quest.Settings, block, state).Render(r.Context(), w)
	if err != nil {
		h.handleError(w, r, fmt.Errorf("validateBlock: rendering template: %w", err).Error(), "Something went wrong!")
		return
	}

	if !state.IsComplete() {
		return
	}
	// The reveal is drawn with the run's variables as they now stand, so when
	// it replaces the page there is nothing left to unlock on it.
	if h.renderObjectiveZoneSwapIfProofJustCompleted(w, r, team, block) {
		return
	}
	if sets := game.VarsSetBy(block, state); len(sets) > 0 && !isPreview(r.Context()) {
		h.renderUnlockedBlocks(w, r, team, block, sets)
	}
}

// renderObjectiveZoneSwapIfProofJustCompleted reports whether it swapped the
// zone. The reveal is often content-only with nothing to POST, so its completion
// is triggered here.
func (h *PlayerHandler) renderObjectiveZoneSwapIfProofJustCompleted(
	w http.ResponseWriter, r *http.Request, team *models.Run, block blocks.Block,
) bool {
	blockContext, err := h.blockService.GetBlockContext(r.Context(), block.GetID())
	if err != nil || blockContext != blocks.ContextObjectiveProof {
		return false
	}

	pending, err := h.checkInService.IsObjectiveContextPending(
		r.Context(),
		team,
		block.GetOwnerID(),
		blocks.ContextObjectiveProof,
	)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "validateBlock: checking proof completion", "error", err.Error())
		return false
	}
	if pending {
		return false
	}

	// A block answered on an objective the run cannot reach still saves its
	// state, so the proof can read as done when the game never accepted it.
	// Completing the reveal turns that away quietly; drawing it would not.
	objective, err := h.checkInService.GetObjectiveByID(r.Context(), block.GetOwnerID())
	if err != nil {
		h.logger.ErrorContext(r.Context(), "validateBlock: loading objective", "error", err.Error())
		return false
	}
	reachable, err := h.checkInService.ObjectiveIsReachable(r.Context(), team, objective)
	if err != nil || !reachable {
		return false
	}

	err = h.checkInService.CompleteObjectiveContext(
		r.Context(),
		team,
		block.GetOwnerID(),
		blocks.ContextObjectiveReveal,
	)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "validateBlock: completing reveal context", "error", err.Error())
		return false
	}

	revealBlocks, revealStates, err := h.blockService.FindByOwnerIDAndRunCodeWithStateAndContext(
		r.Context(), block.GetOwnerID(), team.Code, team.QuestID, blocks.ContextObjectiveReveal,
	)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "validateBlock: loading reveal blocks", "error", err.Error())
		if isPreview(r.Context()) {
			return false
		}
		// The reveal is already complete, so players still get the way to it.
		// The reveal page shows whatever it holds, even if that is nothing.
		if err := playerTemplates.ProofDone(objective.Slug, true).Render(r.Context(), w); err != nil {
			h.logger.ErrorContext(r.Context(), "validateBlock: rendering carry on", "error", err.Error())
		}
		return true
	}
	hidden := h.hiddenBlocks(r.Context(), team, revealBlocks)

	// A preview has nobody to surprise, so it takes the reveal at once.
	if isPreview(r.Context()) {
		data := playerTemplates.ObjectiveViewData{
			Settings: team.Quest.Settings,
			Zone:     blocks.ContextObjectiveReveal,
			Blocks:   revealBlocks,
			States:   revealStates,
			Hidden:   hidden,
		}
		if err := playerTemplates.ObjectiveZoneUpdate(data).Render(r.Context(), w); err != nil {
			h.logger.ErrorContext(r.Context(), "validateBlock: rendering reveal zone", "error", err.Error())
		}
		return true
	}
	// Already complete, so leaving before Carry on fills loses nothing.
	// A reveal with nothing showing would be an empty page, so Carry on goes
	// straight back to the quest instead.
	showsSomething := false
	for _, rb := range revealBlocks {
		if !hidden[rb.GetID()] {
			showsSomething = true
			break
		}
	}
	if err := playerTemplates.ProofDone(objective.Slug, showsSomething).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "validateBlock: rendering carry on", "error", err.Error())
	}
	return true
}
