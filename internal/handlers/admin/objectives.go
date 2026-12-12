package admin

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	pTemplates "github.com/nathanhollows/Rapua/v8/internal/templates/players"
	"github.com/nathanhollows/Rapua/v8/models"
)

// ObjectiveNew creates the objective with a default title and redirects to edit.
func (h *Handler) ObjectiveNew(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	// Where the objective goes is decided before it exists: creating it loose
	// and moving it after would leave a moment with two roots.
	parentID := r.URL.Query().Get("parentId")
	if parentID == "" {
		root, rootErr := h.objectiveService.FindRoot(r.Context(), user.CurrentQuestID)
		if rootErr != nil {
			h.handleError(w, r, "ObjectiveNew: finding root objective",
				"Error creating objective", "error", rootErr)
			return
		}
		parentID = root.ID
	}

	objective, err := h.objectiveService.CreateObjective(
		r.Context(), user.CurrentQuestID, parentID, "New Objective",
	)
	if err != nil {
		h.handleError(w, r, "ObjectiveNew: creating objective", "Error creating objective", "error", err)
		return
	}

	editPath := "/admin/objective/" + objective.Slug
	if r.Header.Get("Hx-Request") == htmxHeaderTrue {
		w.Header().Set("Hx-Location", editPath)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, editPath, http.StatusFound)
}

func (h *Handler) ObjectiveEdit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "ObjectiveEdit: parsing form", "Error parsing form", "error", err)
		return
	}

	slug := chi.URLParam(r, "slug")
	user := h.UserFromContext(r.Context())

	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.logger.WarnContext(r.Context(),
				"ObjectiveEdit: objective not found",
				"quest_id",
				user.CurrentQuestID,
				"objective_slug",
				slug,
			)
			h.redirect(w, r, "/admin/quest")
			return
		}
		h.handleError(w, r, "ObjectiveEdit: finding objective", "Error finding objective", "error", err)
		return
	}

	proofBlocks, err := h.blockService.FindByOwnerIDAndContext(
		r.Context(),
		objective.ID,
		blocks.ContextObjectiveProof,
	)
	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"ObjectiveEdit: getting proof blocks",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
			"objective_id",
			objective.ID,
		)
		h.redirect(w, r, "/admin/quest")
		return
	}

	revealBlocks, err := h.blockService.FindByOwnerIDAndContext(
		r.Context(),
		objective.ID,
		blocks.ContextObjectiveReveal,
	)
	if err != nil {
		h.logger.ErrorContext(r.Context(),
			"ObjectiveEdit: getting reveal blocks",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
			"objective_id",
			objective.ID,
		)
		h.redirect(w, r, "/admin/quest")
		return
	}

	children, err := h.objectiveService.FindChildren(r.Context(), user.CurrentQuestID, objective.ID)
	if err != nil {
		h.handleError(w, r, "ObjectiveEdit: finding children", "Error finding objective", "error", err)
		return
	}

	// Whole-quest lint: a band is only wrong relative to its children, so this
	// row cannot be judged alone.
	lintResult, err := h.lintService.LintQuest(r.Context(), user.CurrentQuestID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "ObjectiveEdit: linting quest",
			"error", err, "quest_id", user.CurrentQuestID)
		lintResult = services.QuestLint{Unavailable: true}
	}

	parentTitle, parentPill := h.containerContext(r, user.CurrentQuestID, *objective)
	before, after := h.listNeighbours(r, user.CurrentQuestID, *objective)

	data := templates.EditObjectiveData{
		Settings:       user.CurrentQuest.Settings,
		ParentTitle:    parentTitle,
		ParentPill:     parentPill,
		SiblingsBefore: before,
		SiblingsAfter:  after,
		Objective:      *objective,
		ProofBlocks:    proofBlocks,
		RevealBlocks:   revealBlocks,
		ChildCount:     publishedChildCount(children),
		Lint:           lintResult,
	}

	c := templates.LockedEditor(user.CurrentQuest, templates.EditObjective(data))
	err = templates.Layout(c, *user, "Quest", "Edit Objective").Render(r.Context(), w)
	if err != nil {
		h.handleError(w, r, "ObjectiveEdit: rendering template", "Error rendering template", "error", err)
	}
}

// boolPtr names a visibility decision. ObjectiveUpdateData.Draft is a pointer
// so a form that does not offer the control leaves the state alone.
func boolPtr(b bool) *bool { return &b }

// publishedFormValue is the "published" checkbox's on-value, both where the
// full edit form submits it and where the tree's eye toggle does.
const publishedFormValue = "true"

func strPtr(s string) *string { return &s }

func intPtr(v int) *int { return &v }

// parseBandBound returns nil for a blank field: omitted differs from an
// explicit 0 (see game.FillBand).
func parseBandBound(raw string) (*int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil //nolint:nilnil // nil means "omitted," not an error
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// containerContext names the section this objective sits in, and the pill a
// player sees on its heading, so the preview can show the row inside it.
func (h *Handler) containerContext(
	r *http.Request, questID string, objective models.Objective,
) (string, string) {
	if objective.ParentID == "" {
		return "", ""
	}
	parent, err := h.objectiveService.GetByID(r.Context(), objective.ParentID)
	if err != nil || parent.ParentID == "" {
		return "", ""
	}
	siblings, err := h.objectiveService.FindChildren(r.Context(), questID, parent.ID)
	if err != nil {
		return parent.Title, ""
	}
	offered := 0
	for _, sibling := range siblings {
		if !sibling.Draft {
			offered++
		}
	}
	return parent.Title, pTemplates.SectionPill(*parent, offered)
}

// listNeighbours is the sibling context the preview draws this row among.
// Drafts and secrets are left out because a player's list does not show them.
func (h *Handler) listNeighbours(
	r *http.Request, questID string, objective models.Objective,
) ([]templates.ListRow, []templates.ListRow) {
	if objective.ParentID == "" {
		return nil, nil
	}
	siblings, err := h.objectiveService.FindChildren(r.Context(), questID, objective.ParentID)
	if err != nil {
		return nil, nil
	}
	const maxBefore, maxAfter = 1, 2
	var before, after []models.Objective
	seenSelf := false
	for _, sibling := range siblings {
		if sibling.ID == objective.ID {
			seenSelf = true
			continue
		}
		if sibling.Draft || sibling.Secret {
			continue
		}
		if seenSelf {
			if len(after) < maxAfter {
				after = append(after, sibling)
			}
		} else {
			before = append(before, sibling)
			if len(before) > maxBefore {
				before = before[1:]
			}
		}
	}
	return h.listRows(r, before), h.listRows(r, after)
}

// listRows draws neighbours the way the player's list does: the icon comes
// from the first block of the proof that asks for something.
func (h *Handler) listRows(r *http.Request, objectives []models.Objective) []templates.ListRow {
	rows := make([]templates.ListRow, 0, len(objectives))
	for _, objective := range objectives {
		row := templates.ListRow{Title: objective.Title, Description: objective.Description, IsDoor: true}
		proof, err := h.blockService.FindByOwnerIDAndContext(r.Context(), objective.ID, blocks.ContextObjectiveProof)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "listRows: getting proof blocks",
				"error", err, "objective_id", objective.ID)
		}
		row.IsDoor = len(proof) == 0
		for _, block := range proof {
			if block.RequiresValidation() {
				row.IconSVG = block.GetIconSVG()
				break
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (h *Handler) ObjectiveEditPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "ObjectiveEditPost: parsing form", "Error parsing form", "error", err)
		return
	}

	user := h.UserFromContext(r.Context())
	objectiveSlug := chi.URLParam(r, "slug")

	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, objectiveSlug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.handleError(w, r, "ObjectiveEditPost: objective not found", "Objective not found",
				"quest_id", user.CurrentQuestID, "objective_slug", objectiveSlug)
			return
		}
		h.handleError(w, r, "ObjectiveEditPost: finding objective", "Error finding objective", "error", err)
		return
	}

	// A title field that arrives blank is refused rather than ignored: ignoring it
	// left the box empty on screen while the stored title stayed, and the next
	// reload undid what the author had just typed. A form that omits the field
	// is a different request (the settings popover) and says nothing about it.
	if values, sent := r.Form["title"]; sent && strings.TrimSpace(values[0]) == "" {
		if renderErr := templates.ObjectiveVisibilityOOB(objective.Draft).
			Render(r.Context(), w); renderErr != nil {
			h.logger.ErrorContext(r.Context(), "ObjectiveEditPost: rendering visibility", "error", renderErr)
		}
		h.handleError(w, r, "ObjectiveEditPost: blank title", "A task needs a title", "objective_id", objective.ID)
		return
	}

	// The checkbox is absent from the form when unticked, so its absence is the
	// instruction to park rather than a form that said nothing.
	published := r.FormValue("published") == publishedFormValue

	minBound, err := parseBandBound(r.FormValue("children_min"))
	if err != nil {
		h.handleError(w, r, "ObjectiveEditPost: parsing children_min", "Invalid completion band", "error", err)
		return
	}
	maxBound, err := parseBandBound(r.FormValue("children_max"))
	if err != nil {
		h.handleError(w, r, "ObjectiveEditPost: parsing children_max", "Invalid completion band", "error", err)
		return
	}
	maxNextBound, err := parseBandBound(r.FormValue("max_next"))
	if err != nil {
		h.handleError(w, r, "ObjectiveEditPost: parsing max_next", "Invalid randomised window", "error", err)
		return
	}
	maxNext := 0
	if maxNextBound != nil {
		maxNext = *maxNextBound
	}

	// presentStrPtr, not strPtr: an absent key leaves the stored description
	// alone and an empty one clears it, which is the distinction the pointer
	// exists to carry. Only this form offers the field; the settings popover
	// does not, and must not wipe what was written here.
	data := services.ObjectiveUpdateData{
		Title:       r.FormValue("title"),
		Draft:       boolPtr(!published),
		Routing:     presentStrPtr(r, "routing"),
		MaxNext:     presentIntPtr(r, "max_next", maxNext),
		Band:        bandUpdate(r, minBound, maxBound),
		FinishLabel: presentStrPtr(r, "finish_label"),
		Description: presentStrPtr(r, "description"),
	}

	err = h.objectiveService.UpdateObjective(r.Context(), objective, data)
	if errors.Is(err, services.ErrParkingBreaksBand) ||
		errors.Is(err, services.ErrCannotDraftRoot) ||
		errors.Is(err, services.ErrInvalidRouting) ||
		errors.Is(err, services.ErrInvalidBand) {
		// The visibility button flips before the server has agreed, so a
		// refusal has to put the stored state back. Otherwise the form keeps
		// submitting what was just rejected and nothing saves again.
		if renderErr := templates.ObjectiveVisibilityOOB(objective.Draft).
			Render(r.Context(), w); renderErr != nil {
			h.logger.ErrorContext(r.Context(), "ObjectiveEditPost: rendering visibility", "error", renderErr)
		}
		h.handleError(w, r, "ObjectiveEditPost: refused settings change", err.Error(), "error", err)
		return
	}
	if err != nil {
		h.handleError(w, r, "ObjectiveEditPost: updating objective", "Error updating objective", "error", err)
		return
	}

	// Re-lint and send the panel back with the toast. The form saves without a
	// swap, so a panel rendered at page load would otherwise still be
	// describing the objective as it was before this edit.
	lintResult, lintErr := h.lintService.LintQuest(r.Context(), user.CurrentQuestID)
	if lintErr != nil {
		h.logger.ErrorContext(r.Context(), "ObjectiveEditPost: linting quest",
			"error", lintErr, "quest_id", user.CurrentQuestID)
		lintResult = services.QuestLint{Unavailable: true}
	}
	if renderErr := templates.ObjectiveLintPanelOOB(lintResult, objective.ID).
		Render(r.Context(), w); renderErr != nil {
		h.logger.ErrorContext(r.Context(), "ObjectiveEditPost: rendering lint panel", "error", renderErr)
	}

	h.handleSuccess(w, r, "Objective updated")
}

// ObjectiveSettingsPost touches only the fields the tree's popover submits:
// the pointer update data leaves everything it does not name alone.
func (h *Handler) ObjectiveSettingsPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "ObjectiveSettingsPost: parsing form", "Could not update settings", "error", err)
		return
	}

	user := h.UserFromContext(r.Context())
	objectiveSlug := chi.URLParam(r, "slug")

	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, objectiveSlug)
	if err != nil {
		h.handleError(w, r, "ObjectiveSettingsPost: finding objective", "Objective not found", "error", err)
		return
	}

	minBound, err := parseBandBound(r.FormValue("children_min"))
	if err != nil {
		h.handleError(w, r, "ObjectiveSettingsPost: parsing children_min", "Invalid completion band", "error", err)
		return
	}
	maxBound, err := parseBandBound(r.FormValue("children_max"))
	if err != nil {
		h.handleError(w, r, "ObjectiveSettingsPost: parsing children_max", "Invalid completion band", "error", err)
		return
	}
	maxNextBound, err := parseBandBound(r.FormValue("max_next"))
	if err != nil {
		h.handleError(w, r, "ObjectiveSettingsPost: parsing max_next", "Invalid randomised window", "error", err)
		return
	}
	maxNext := 0
	if maxNextBound != nil {
		maxNext = *maxNextBound
	}

	data := services.ObjectiveUpdateData{
		Routing:     presentStrPtr(r, "routing"),
		MaxNext:     presentIntPtr(r, "max_next", maxNext),
		Band:        bandUpdate(r, minBound, maxBound),
		FinishLabel: presentStrPtr(r, "finish_label"),
	}

	err = h.objectiveService.UpdateObjective(r.Context(), objective, data)
	if errors.Is(err, services.ErrInvalidRouting) || errors.Is(err, services.ErrInvalidBand) {
		h.handleError(w, r, "ObjectiveSettingsPost: refused settings change", err.Error(), "error", err)
		return
	}
	if err != nil {
		h.handleError(w, r, "ObjectiveSettingsPost: updating objective", "Error updating settings", "error", err)
		return
	}

	h.handleUndoable(w, r, "Settings updated")
}

// ObjectiveDraftTogglePost touches Draft only: the rest of
// ObjectiveUpdateData is left at its zero/nil "unchanged" value.
func (h *Handler) ObjectiveDraftTogglePost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "ObjectiveDraftTogglePost: parsing form", "Could not update visibility", "error", err)
		return
	}

	user := h.UserFromContext(r.Context())
	objectiveSlug := chi.URLParam(r, "slug")

	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, objectiveSlug)
	if err != nil {
		h.handleError(w, r, "ObjectiveDraftTogglePost: finding objective", "Objective not found", "error", err)
		return
	}

	published := r.FormValue("published") == publishedFormValue
	err = h.objectiveService.UpdateObjective(r.Context(), objective, services.ObjectiveUpdateData{
		Draft: boolPtr(!published),
	})
	if errors.Is(err, services.ErrParkingBreaksBand) || errors.Is(err, services.ErrCannotDraftRoot) {
		h.handleError(w, r, "ObjectiveDraftTogglePost: refused visibility change", err.Error(), "error", err)
		return
	}
	if err != nil {
		h.handleError(w, r, "ObjectiveDraftTogglePost: updating objective", "Error updating visibility", "error", err)
		return
	}

	h.handleUndoable(w, r, "Visibility updated")
}

// ObjectivePassThroughTogglePost touches PassThrough only, the same way the
// draft toggle touches Draft.
func (h *Handler) ObjectivePassThroughTogglePost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(
			w, r, "ObjectivePassThroughTogglePost: parsing form", "Could not update pass-through", "error", err,
		)
		return
	}

	user := h.UserFromContext(r.Context())
	slug := chi.URLParam(r, "slug")
	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, slug)
	if err != nil {
		h.handleError(w, r, "ObjectivePassThroughTogglePost: finding objective", "Objective not found", "error", err)
		return
	}

	err = h.objectiveService.UpdateObjective(r.Context(), objective, services.ObjectiveUpdateData{
		PassThrough: boolPtr(r.FormValue("pass_through") == publishedFormValue),
	})
	// The sentinel's own text rather than the wrapped error, which ends in the
	// objective's id and is no use to an author.
	for _, refusal := range []error{services.ErrCannotPassThroughRoot, services.ErrPassThroughRangedBand} {
		if errors.Is(err, refusal) {
			h.handleError(w, r, "ObjectivePassThroughTogglePost: refused", refusal.Error(), "error", err)
			return
		}
	}
	if err != nil {
		h.handleError(
			w, r, "ObjectivePassThroughTogglePost: updating objective", "Error updating pass-through", "error", err,
		)
		return
	}

	h.handleUndoable(w, r, "Pass-through updated")
}

// ObjectiveSecretTogglePost posts from the tree and from the edit page alike.
func (h *Handler) ObjectiveSecretTogglePost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "ObjectiveSecretTogglePost: parsing form", "Could not update secrecy", "error", err)
		return
	}

	user := h.UserFromContext(r.Context())
	slug := chi.URLParam(r, "slug")
	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, slug)
	if err != nil {
		h.handleError(w, r, "ObjectiveSecretTogglePost: finding objective", "Objective not found", "error", err)
		return
	}

	err = h.objectiveService.UpdateObjective(r.Context(), objective, services.ObjectiveUpdateData{
		Secret: boolPtr(r.FormValue("secret") == publishedFormValue),
	})
	// The edit page shows the stored state, refusals included; the tree
	// re-fetches itself instead.
	if r.FormValue("surface") == "edit" {
		if renderErr := templates.ObjectiveSecretOOB(*objective).Render(r.Context(), w); renderErr != nil {
			h.logger.ErrorContext(r.Context(), "ObjectiveSecretTogglePost: rendering control", "error", renderErr)
		}
	}
	if errors.Is(err, services.ErrCannotSecretRoot) {
		h.handleError(w, r, "ObjectiveSecretTogglePost: refused", services.ErrCannotSecretRoot.Error(), "error", err)
		return
	}
	if err != nil {
		h.handleError(w, r, "ObjectiveSecretTogglePost: updating objective", "Error updating secrecy", "error", err)
		return
	}

	if objective.Secret {
		h.handleUndoable(w, r, "Secret: players find it by scanning")
		return
	}
	h.handleUndoable(w, r, "No longer secret")
}

// ObjectiveReposition always responds with a flash, never a redirect: the
// tree re-fetches regardless of outcome, refused moves included.
func (h *Handler) ObjectiveReposition(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "ObjectiveReposition: parsing form", "Could not move objective", "error", err)
		return
	}

	user := h.UserFromContext(r.Context())

	objectiveID := r.FormValue("objective_id")
	parentID := r.FormValue("parent_id")
	position, err := strconv.Atoi(r.FormValue("position"))
	if err != nil {
		h.handleError(w, r, "ObjectiveReposition: parsing position", "Could not move objective", "error", err)
		return
	}

	err = h.objectiveService.Reposition(r.Context(), user.CurrentQuestID, objectiveID, parentID, position)
	if err != nil {
		h.handleError(w, r, "ObjectiveReposition: moving objective", "Could not move objective", "error", err)
		return
	}

	h.handleUndoable(w, r, "Objective moved")
}

func (h *Handler) ObjectiveDelete(w http.ResponseWriter, r *http.Request) {
	objectiveSlug := chi.URLParam(r, "slug")

	user := h.UserFromContext(r.Context())

	objective, err := h.objectiveService.GetByQuestIDAndSlug(r.Context(), user.CurrentQuestID, objectiveSlug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.handleError(w, r, "ObjectiveDelete: objective not found", "Objective not found",
				"quest_id", user.CurrentQuestID, "objective_slug", objectiveSlug)
			return
		}
		h.handleError(w, r, "ObjectiveDelete: finding objective", "Error finding objective", "error", err)
		return
	}

	if err = h.deleteService.DeleteObjective(r.Context(), objective.ID); err != nil {
		h.handleError(w, r, "ObjectiveDelete: deleting objective", "Error deleting objective", "error", err)
		return
	}

	h.redirectUndoable(w, r, "/admin/quest", "Objective deleted.")
}

// presentStrPtr names a field only when the form carried it. Routing has no
// legitimate empty value, so blanking it and never mentioning it have to read
// differently: the update data leaves unnamed fields alone, and a form that
// does not offer the control must not be taken to have cleared it.
func presentStrPtr(r *http.Request, name string) *string {
	if !r.Form.Has(name) {
		return nil
	}
	return strPtr(r.FormValue(name))
}

// publishedChildCount is what the completion band counts: a band naming a row
// no run loads is a band no run can meet, so the picker must not offer it.
func publishedChildCount(children []models.Objective) int {
	count := 0
	for i := range children {
		if !children[i].Draft {
			count++
		}
	}
	return count
}

// presentIntPtr names a field only when the form carried it, so a control the
// form never offered is not read as an instruction to zero it.
func presentIntPtr(r *http.Request, name string, value int) *int {
	if !r.Form.Has(name) {
		return nil
	}
	return intPtr(value)
}

// bandUpdate distinguishes a form that did not offer the band from one whose
// fields the author emptied. Both editors always submit both keys, so their
// presence is what says the band was on screen at all.
func bandUpdate(r *http.Request, minBound, maxBound *int) *services.BandUpdate {
	if !r.Form.Has("children_min") && !r.Form.Has("children_max") {
		return nil
	}
	return &services.BandUpdate{Min: minBound, Max: maxBound}
}
