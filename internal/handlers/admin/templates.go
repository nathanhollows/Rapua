package admin

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/flash"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

// getTemplateByID prefers the URL id over the form's because history is recorded
// against the URL. Others' templates read as not found so ids are not disclosed.
func (h *Handler) getTemplateByID(
	w http.ResponseWriter,
	r *http.Request,
) (*models.Quest, bool) {
	user := h.UserFromContext(r.Context())

	id := chi.URLParam(r, "id")
	if id == "" {
		if err := r.ParseForm(); err == nil {
			id = r.Form.Get("id")
		}
	}

	if id == "" {
		h.handleError(w, r, "TemplateName: missing id", "Could not find the template ID")
		return nil, false
	}

	template, err := h.templateService.GetByID(r.Context(), id)
	if err != nil || template.UserID != user.ID {
		h.handleError(w, r, "TemplateName: getting template", "Error getting template",
			"error", err, "template_id", id, "user_id", user.ID)
		return nil, false
	}

	return template, true
}

// TemplatesCreate creates a new template, which is a type of instance.
func (h *Handler) TemplatesCreate(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "TemplateCreate: parsing form", "Error parsing form", "error", err)
		return
	}

	name := r.FormValue("name")
	id := r.FormValue("id")

	if id == "" {
		h.handleError(w, r, "TemplateCreate: missing id", "Could not find the instance ID")
		return
	}
	if name == "" {
		h.handleError(w, r, "TemplateCreate: missing name", "Please provide a name for the template")
		return
	}

	template, err := h.templateService.CreateFromInstance(r.Context(), user.ID, id, name)
	if err != nil {
		h.handleError(
			w,
			r,
			"TemplateCreate: creating instance",
			"Error creating instance",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
		)
		return
	}

	h.recordCreated(r.Context(), template.ID, user.ID,
		h.copiedFrom(r.Context(), "Copied from", id, "Copied from another game"))

	err = templates.Toast(*flash.NewSuccess("Template created")).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "InstanceDelete: rendering template", "Error", err)
	}

	gameTemplates, err := h.templateService.Find(r.Context(), user.ID)
	if err != nil {
		h.handleError(w, r, "TemplatesCreate: getting templates", "Error getting templates", "error", err)
		return
	}
	err = templates.Templates(gameTemplates).Render(r.Context(), w)
	if err != nil {
		h.handleError(
			w,
			r,
			"Instances: rendering template",
			"Error rendering template",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
		)
	}
}

// TemplatesLaunch launches an instance from a template.
func (h *Handler) TemplatesLaunch(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "TemplatesLaunch: parsing form", "Error parsing form", "error", err)
		return
	}

	id := r.FormValue("id")
	if id == "" {
		h.handleError(w, r, "TemplatesLaunch: missing id", "Could not find the instance ID")
		return
	}

	name := r.FormValue("name")
	if name == "" {
		h.handleError(w, r, "TemplatesLaunch: missing name", "Please provide a name for the template")
		return
	}

	// Regenerate refers to location codes
	regen := r.Form.Has("regenerate")

	// Create a new instance from the template
	newGame, err := h.templateService.LaunchInstance(r.Context(), user.ID, id, name, regen)
	if err != nil {
		h.handleError(
			w,
			r,
			"TemplatesLaunch: creating instance",
			"Error creating instance",
			"error",
			err,
			"user_id",
			user.ID,
		)
		return
	}

	h.recordCreated(r.Context(), newGame.ID, user.ID,
		h.copiedFrom(r.Context(), "Started from the template", id, "Started from a template"))

	// Switch to the new instance
	err = h.userService.SwitchQuest(r.Context(), user, newGame.ID)
	if err != nil {
		h.handleError(w, r, "TemplatesLaunch: switching instance", "Error switching instance", "error", err)
		return
	}
	h.setCurrentQuest(w, r, newGame.ID)

	h.redirect(w, r, "/admin/quests")
}

// TemplatesLaunchFromLink launches an instance from a share link.
func (h *Handler) TemplatesLaunchFromLink(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "TemplatesLaunchFromLink: parsing form", "Error parsing form", "error", err)
		return
	}

	linkID := r.FormValue("link")
	if linkID == "" {
		h.handleError(w, r, "TemplatesLaunchFromLink: missing link", "Could not find the share link ID")
		return
	}

	shareLink, err := h.templateService.GetShareLink(r.Context(), linkID)
	if err != nil {
		h.handleError(w, r, "TemplatesLaunchFromLink: getting template", "Error getting template", "error", err)
		return
	}
	if shareLink.IsExpired() {
		h.handleError(w, r, "TemplatesLaunchFromLink: expired link", "The share link has expired")
		return
	}

	name := r.FormValue("name")
	if name == "" {
		h.handleError(w, r, "TemplatesLaunchFromLink: missing name", "Please provide a name for the template")
		return
	}

	// Regenerate refers to location codes
	regen := r.Form.Has("regenerate")

	// Create a new instance from the template
	newGame, err := h.templateService.LaunchInstanceFromShareLink(r.Context(), user.ID, linkID, name, regen)
	if err != nil {
		h.handleError(
			w,
			r,
			"TemplatesLaunchFromLink: creating instance",
			"Error creating instance",
			"error",
			err,
			"user_id",
			user.ID,
		)
		return
	}

	h.recordCreated(r.Context(), newGame.ID, user.ID, "Started from a shared template")

	// Switch to the new instance
	err = h.userService.SwitchQuest(r.Context(), user, newGame.ID)
	if err != nil {
		h.handleError(w, r, "TemplatesLaunchFromLink: switching instance", "Error switching instance", "error", err)
		return
	}
	h.setCurrentQuest(w, r, newGame.ID)

	h.redirect(w, r, "/admin/quests")
}

// TemplatesDelete deletes a template.
func (h *Handler) TemplatesDelete(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "TemplateDelete: parsing form", "Error parsing form", "error", err)
		return
	}

	id := r.Form.Get("id")
	if id == "" {
		h.handleError(w, r, "TemplateDelete: missing id", "Could not find the instance ID")
		return
	}

	template, err := h.templateService.GetByID(r.Context(), id)
	if err != nil {
		h.handleError(
			w,
			r,
			"TemplateDelete: getting template",
			"Error getting template",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
		)
		return
	}

	err = h.deleteService.DeleteQuest(r.Context(), user.ID, template.ID)
	if err != nil {
		h.handleError(
			w,
			r,
			"InstanceDelete: deleting instance",
			"Error deleting instance",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
		)
	} else {
		err = templates.Toast(*flash.NewSuccess("Template deleted")).Render(r.Context(), w)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "InstanceDelete: rendering template", "Error", err)
		}
	}

	gameTemplates, err := h.templateService.Find(r.Context(), user.ID)
	if err != nil {
		h.handleError(w, r, "TemplatesCreate: getting templates", "Error getting templates", "error", err)
		return
	}
	err = templates.Templates(gameTemplates).Render(r.Context(), w)
	if err != nil {
		h.handleError(
			w,
			r,
			"Instances: rendering template",
			"Error rendering template",
			"error",
			err,
			"quest_id",
			user.CurrentQuestID,
		)
	}
}

// Fragments //

// TemplatesName retrieves the name of a template.
func (h *Handler) TemplatesName(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	template, ok := h.getTemplateByID(w, r)
	if !ok {
		return
	}

	if err := templates.TemplateName(*template).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "InstanceDelete: rendering template", "Error", err, "user_id", user.ID)
		_ = templates.TemplateName(*template).Render(r.Context(), w)
	}
}

// TemplatesNameEdit shows the form to edit the name of a template.
func (h *Handler) TemplatesNameEdit(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	template, ok := h.getTemplateByID(w, r)
	if !ok {
		return
	}

	if err := templates.TemplateNameEdit(*template).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "InstanceDelete: rendering template", "Error", err, "user_id", user.ID)
		_ = templates.TemplateNameEdit(*template).Render(r.Context(), w)
	}
}

// TemplatesNameEditPost updates the name of a template.
func (h *Handler) TemplatesNameEditPost(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	// Fetch template, considering form data or URL param
	template, ok := h.getTemplateByID(w, r)
	if !ok {
		return
	}

	if err := r.ParseForm(); err != nil {
		h.handleError(
			w,
			r,
			"TemplateNameEditPost: parsing form",
			"Error parsing form",
			"error",
			err,
			"user_id",
			user.ID,
		)
		_ = templates.TemplateNameEdit(*template).Render(r.Context(), w)
		return
	}

	name := r.Form.Get("name")
	if name == "" {
		h.handleError(w, r, "TemplateNameEditPost: missing name", "Please provide a name for the template")
		_ = templates.TemplateNameEdit(*template).Render(r.Context(), w)
		return
	}

	template.Name = name
	if err := h.templateService.Update(r.Context(), template); err != nil {
		h.logger.ErrorContext(r.Context(), "InstanceDelete: rendering template", "Error", err)
		_ = templates.TemplateNameEdit(*template).Render(r.Context(), w)
		return
	}

	h.handleSuccess(w, r, "Updated template name")

	if err := templates.TemplateName(*template).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "InstanceDelete: rendering template", "Error", err)
	}
}

func (h *Handler) TemplatesShare(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())
	template, ok := h.getTemplateByID(w, r)
	if !ok {
		return
	}

	if err := templates.TemplateShareModal(*template).Render(r.Context(), w); err != nil {
		h.handleError(
			w,
			r,
			"TemplateShare: rendering template",
			"Error rendering template",
			"error",
			err,
			"user_id",
			user.ID,
		)
	}
}

func (h *Handler) TemplatesSharePost(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.handleError(w, r, "TemplateSharePost: parsing form", "Error parsing form", "error", err, "user_id", user.ID)
		return
	}

	usesStr := r.Form.Get("limit")
	uses := 0
	if usesStr != "" {
		var err error
		uses, err = strconv.Atoi(usesStr)
		if err != nil {
			h.handleError(
				w,
				r,
				"TemplateSharePost: parsing uses",
				"Error parsing uses",
				"error",
				err,
				"user_id",
				user.ID,
			)
			return
		}
	}

	data := services.ShareLinkData{
		TemplateID: r.Form.Get("id"),
		Validity:   r.Form.Get("validity"),
		MaxUses:    uses,
		Regenerate: r.Form.Has("regenerate"),
	}

	link, err := h.templateService.CreateShareLink(r.Context(), user.ID, data)
	if err != nil {
		h.handleError(w, r, "TemplateSharePost: creating link", "Error creating link", "error", err, "user_id", user.ID)
		_ = templates.TemplateShareModal(models.Quest{}).Render(r.Context(), w)
		return
	}

	err = templates.ShareLinkCopyModal(link).Render(r.Context(), w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "TemplateSharePost: rendering template", "Error", err, "user_id", user.ID)
	}
}
