// Package api answers the token-authenticated JSON API used by agents and scripts.
//
// Handlers here only translate: every decision about what a token may do is
// made by services.GameAPIService, which the MCP tools call too.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/internal/middlewares"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
)

type GameService interface {
	ListGames(ctx context.Context, p services.Principal) ([]services.GameSummary, error)
	GetGame(ctx context.Context, p services.Principal, questID string) (*game.GameDoc, error)
	LintGame(ctx context.Context, p services.Principal, questID string) (game.LintResult, error)
}

type Handler struct {
	logger *slog.Logger
	games  GameService
}

func NewHandler(logger *slog.Logger, games GameService) *Handler {
	return &Handler{logger: logger, games: games}
}

// Register adds the token-authenticated routes. The caller puts them behind
// middlewares.APITokenAuth.
func (h *Handler) Register(r chi.Router) {
	r.Get("/me", h.withPrincipal(h.me))
	r.Get("/games", h.withPrincipal(h.listGames))
	r.Get("/games/{id}", h.withPrincipal(h.getGame))
	r.Get("/games/{id}/lint", h.withPrincipal(h.lintGame))
}

func principal(r *http.Request) (services.Principal, bool) {
	user, ok := r.Context().Value(contextkeys.UserKey).(*models.User)
	if !ok || user == nil {
		return services.Principal{}, false
	}
	token, ok := middlewares.APITokenFromContext(r.Context())
	if !ok {
		return services.Principal{}, false
	}
	return services.Principal{User: user, Token: token}, true
}

// An unauthenticated request here is a routing mistake, so it is logged as an error.
func (h *Handler) withPrincipal(next func(http.ResponseWriter, *http.Request, services.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(r)
		if !ok {
			h.logger.ErrorContext(r.Context(), "api: route reached without a token", "path", r.URL.Path)
			writeError(w, http.StatusUnauthorized, "unauthorized", "Send an API token.")
			return
		}
		next(w, r, p)
	}
}

type meResponse struct {
	User  meUser  `json:"user"`
	Token meToken `json:"token"`
}

type meUser struct {
	Name string `json:"name"`
}

type meToken struct {
	Name     string   `json:"name"`
	Prefix   string   `json:"prefix"`
	Scopes   []string `json:"scopes"`
	AllGames bool     `json:"all_games"`
}

func (h *Handler) me(w http.ResponseWriter, _ *http.Request, p services.Principal) {
	writeJSON(w, http.StatusOK, meResponse{
		User: meUser{Name: p.User.Name},
		Token: meToken{
			Name:     p.Token.Name,
			Prefix:   p.Token.Prefix,
			Scopes:   p.Token.Scopes,
			AllGames: p.Token.AllQuests,
		},
	})
}

func (h *Handler) listGames(w http.ResponseWriter, r *http.Request, p services.Principal) {
	games, err := h.games.ListGames(r.Context(), p)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"games": games})
}

func (h *Handler) getGame(w http.ResponseWriter, r *http.Request, p services.Principal) {
	doc, err := h.games.GetGame(r.Context(), p, chi.URLParam(r, "id"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) lintGame(w http.ResponseWriter, r *http.Request, p services.Principal) {
	result, err := h.games.LintGame(r.Context(), p, chi.URLParam(r, "id"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) serviceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, services.ErrAPIGameNotFound):
		writeError(w, http.StatusNotFound, "not_found", capitalise(err))
	case errors.Is(err, services.ErrAPIGameScope):
		writeError(w, http.StatusForbidden, "forbidden_game", capitalise(err))
	case errors.Is(err, services.ErrAPIScope):
		writeError(w, http.StatusForbidden, "forbidden_scope", capitalise(err))
	default:
		h.logger.ErrorContext(r.Context(), "api: request failed", "path", r.URL.Path, "error", err)
		writeError(w, http.StatusInternalServerError, "server_error", "Something went wrong on our side.")
	}
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// Service errors are lower case by Go convention; a caller reads a sentence.
func capitalise(err error) string {
	msg := err.Error()
	first, size := utf8.DecodeRuneInString(msg)
	if size == 0 {
		return msg
	}
	return string(unicode.ToUpper(first)) + msg[size:] + "."
}
