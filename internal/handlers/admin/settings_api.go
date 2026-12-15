package admin

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	templates "github.com/nathanhollows/Rapua/v8/internal/templates/admin"
	"github.com/nathanhollows/Rapua/v8/models"
)

// SettingsAPI lists the user's API tokens.
func (h *Handler) SettingsAPI(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	tokens, games, ok := h.apiTokensAndGames(w, r, user.ID)
	if !ok {
		return
	}
	c := templates.Settings(templates.SettingsAPI(tokens, games))
	if err := templates.Layout(c, *user, "Settings", "API access").Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "rendering api access page", "error", err)
	}
}

// SettingsAPINew fills the modal with the form for a new token.
func (h *Handler) SettingsAPINew(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	games, err := h.questService.FindByUserID(r.Context(), user.ID)
	if err != nil {
		h.handleError(w, r, "SettingsAPINew: listing games", "Your games could not be loaded.", "error", err)
		return
	}
	if err := templates.APITokenModal(games).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "rendering new api token form", "error", err)
	}
}

// SettingsAPICreate makes a token and swaps the form for the one view of its secret.
func (h *Handler) SettingsAPICreate(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	if err := r.ParseForm(); err != nil {
		h.refuseInModal(w, r, "SettingsAPICreate: parse form", "The form could not be read. Try again.", err)
		return
	}
	spec := services.NewAPIToken{
		Name:      r.FormValue("name"),
		Scopes:    chosenScopes(r.Form),
		AllQuests: r.FormValue("games") != "selected",
		QuestIDs:  r.Form["quest_ids"],
	}

	_, secret, err := h.apiTokenService.Create(r.Context(), user.ID, spec)
	switch {
	case errors.Is(err, services.ErrAPITokenName),
		errors.Is(err, services.ErrAPITokenNoScopes),
		errors.Is(err, services.ErrAPITokenNoGames),
		errors.Is(err, services.ErrAPITokenGame),
		errors.Is(err, services.ErrAPITokenScope):
		h.refuseInModal(w, r, "SettingsAPICreate: refused", sentence(err.Error()), err)
		return
	case err != nil:
		h.refuseInModal(w, r, "SettingsAPICreate", "The token could not be made. Try again.", err)
		return
	}

	siteURL := strings.TrimSuffix(os.Getenv("SITE_URL"), "/")
	if err := templates.APITokenCreated(secret, siteURL).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "rendering new api token", "error", err)
		return
	}
	h.renderAPITokenList(w, r, user.ID)
}

// chosenScopes uses the checkboxes only for a custom token: they are still sent
// when another level hides them. An unknown level gives none, which is refused.
func chosenScopes(form url.Values) []string {
	level := form.Get("level")
	if level == models.APITokenCustom {
		return form["scopes"]
	}
	return models.APITokenLevelScopes(level)
}

// refuseInModal keeps the form as it is, with what was typed, and says why in a
// toast. Without the reswap the empty answer would blank the modal.
func (h *Handler) refuseInModal(w http.ResponseWriter, r *http.Request, logMsg, flashMsg string, err error) {
	w.Header().Set("Hx-Reswap", "none")
	h.handleError(w, r, logMsg, flashMsg, "error", err)
}

// SettingsAPIRevokeModal asks before revoking, saying when the token was last used.
func (h *Handler) SettingsAPIRevokeModal(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	tokens, err := h.apiTokenService.List(r.Context(), user.ID)
	if err != nil {
		h.handleError(w, r, "SettingsAPIRevokeModal: listing", "Your tokens could not be loaded.", "error", err)
		return
	}
	id := chi.URLParam(r, "id")
	for i := range tokens {
		if tokens[i].ID != id || tokens[i].Revoked() {
			continue
		}
		if err := templates.APITokenRevokeModal(tokens[i], time.Now().UTC()).Render(r.Context(), w); err != nil {
			h.logger.ErrorContext(r.Context(), "rendering revoke token modal", "error", err)
		}
		return
	}
	h.handleError(w, r, "SettingsAPIRevokeModal: not found", "That token is already revoked, or is not yours.")
}

// SettingsAPIRevoke withdraws a token.
func (h *Handler) SettingsAPIRevoke(w http.ResponseWriter, r *http.Request) {
	user := h.UserFromContext(r.Context())

	err := h.apiTokenService.Revoke(r.Context(), user.ID, chi.URLParam(r, "id"))
	if errors.Is(err, repositories.ErrAPITokenNotFound) {
		h.handleError(w, r, "SettingsAPIRevoke: not found", "That token is already revoked, or is not yours.")
		return
	}
	if err != nil {
		h.handleError(w, r, "SettingsAPIRevoke", "The token could not be revoked. Try again.", "error", err)
		return
	}

	h.renderAPITokenList(w, r, user.ID)
	h.handleSuccess(w, r, "Token revoked.")
}

func (h *Handler) renderAPITokenList(w http.ResponseWriter, r *http.Request, userID string) {
	tokens, games, ok := h.apiTokensAndGames(w, r, userID)
	if !ok {
		return
	}
	if err := templates.APITokenList(tokens, games, true).Render(r.Context(), w); err != nil {
		h.logger.ErrorContext(r.Context(), "rendering api tokens", "error", err)
	}
}

func (h *Handler) apiTokensAndGames(
	w http.ResponseWriter, r *http.Request, userID string,
) ([]models.APIToken, []models.Quest, bool) {
	tokens, err := h.apiTokenService.List(r.Context(), userID)
	if err != nil {
		h.handleError(w, r, "listing api tokens", "Your tokens could not be loaded.", "error", err)
		return nil, nil, false
	}
	games, err := h.questService.FindByUserID(r.Context(), userID)
	if err != nil {
		h.handleError(w, r, "listing games for api tokens", "Your games could not be loaded.", "error", err)
		return nil, nil, false
	}
	return tokens, games, true
}

// sentence turns a service error, lower case by Go convention, into a toast.
func sentence(msg string) string {
	if msg == "" {
		return msg
	}
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}
