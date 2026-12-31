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
	GetOutline(ctx context.Context, p services.Principal, questID string) (*game.Outline, error)
	GetObjective(ctx context.Context, p services.Principal, questID, ref string) (*game.ObjectiveView, error)
	LintGame(ctx context.Context, p services.Principal, questID string) (game.LintResult, error)
	CreateGame(ctx context.Context, p services.Principal, doc *game.GameDoc) (*services.CreatedGame, error)
	DuplicateGame(ctx context.Context, p services.Principal, questID, name string) (*services.CreatedGame, error)
	SaveAsTemplate(ctx context.Context, p services.Principal, questID, name string) (*services.GameSummary, error)
	PlanUpdate(
		ctx context.Context, p services.Principal, questID string, change services.GameChange, opts services.PlanOptions,
	) (*services.Plan, error)
	ApplyUpdate(
		ctx context.Context, p services.Principal, questID string, change services.GameChange, planToken string,
	) (*services.Applied, error)
	GetUnpublished(ctx context.Context, p services.Principal, questID string) (*services.Unpublished, error)
	Publish(ctx context.Context, p services.Principal, questID, seen, reason string) error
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
	r.Get("/games/{id}/outline", h.withPrincipal(h.getOutline))
	r.Get("/games/{id}/objectives/{objective}", h.withPrincipal(h.getObjective))
	r.Get("/games/{id}/lint", h.withPrincipal(h.lintGame))
	r.Post("/games", h.withPrincipal(h.createGame))
	r.Post("/games/{id}/plan", h.withPrincipal(h.planUpdate))
	r.Post("/games/{id}/apply", h.withPrincipal(h.applyUpdate))
	r.Get("/games/{id}/unpublished", h.withPrincipal(h.getUnpublished))
	r.Post("/games/{id}/publish", h.withPrincipal(h.publish))
	r.Post("/games/{id}/duplicate", h.withPrincipal(h.duplicateGame))
	r.Post("/games/{id}/template", h.withPrincipal(h.saveAsTemplate))
}

// Principal is who an authenticated request acts for. The MCP server shares it.
func Principal(r *http.Request) (services.Principal, bool) {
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
		p, ok := Principal(r)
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

func (h *Handler) getOutline(w http.ResponseWriter, r *http.Request, p services.Principal) {
	outline, err := h.games.GetOutline(r.Context(), p, chi.URLParam(r, "id"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, outline)
}

func (h *Handler) getObjective(w http.ResponseWriter, r *http.Request, p services.Principal) {
	view, err := h.games.GetObjective(r.Context(), p, chi.URLParam(r, "id"), chi.URLParam(r, "objective"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *Handler) lintGame(w http.ResponseWriter, r *http.Request, p services.Principal) {
	result, err := h.games.LintGame(r.Context(), p, chi.URLParam(r, "id"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) createGame(w http.ResponseWriter, r *http.Request, p services.Principal) {
	var raw json.RawMessage
	if !readJSON(w, r, &raw) {
		return
	}
	doc, ok := h.document(w, r, raw)
	if !ok {
		return
	}
	created, err := h.games.CreateGame(r.Context(), p, doc)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

type nameRequest struct {
	Name string `json:"name"`
}

func (h *Handler) duplicateGame(w http.ResponseWriter, r *http.Request, p services.Principal) {
	var req nameRequest
	if !readJSON(w, r, &req) {
		return
	}
	created, err := h.games.DuplicateGame(r.Context(), p, chi.URLParam(r, "id"), req.Name)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) saveAsTemplate(w http.ResponseWriter, r *http.Request, p services.Principal) {
	var req nameRequest
	if !readJSON(w, r, &req) {
		return
	}
	template, err := h.games.SaveAsTemplate(r.Context(), p, chi.URLParam(r, "id"), req.Name)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, template)
}

type planRequest struct {
	Document  json.RawMessage `json:"document"`
	Edits     json.RawMessage `json:"edits"`
	AllowLive bool            `json:"allow_live"`
	Note      string          `json:"note"`
}

// planUpdate answers 200 even with blockers: a plan that says no is still a plan.
func (h *Handler) planUpdate(w http.ResponseWriter, r *http.Request, p services.Principal) {
	var req planRequest
	if !readJSON(w, r, &req) {
		return
	}
	change, ok := h.change(w, r, req.Document, req.Edits)
	if !ok {
		return
	}
	plan, err := h.games.PlanUpdate(r.Context(), p, chi.URLParam(r, "id"), change,
		services.PlanOptions{AllowLive: req.AllowLive, Note: req.Note})
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

type applyRequest struct {
	Document  json.RawMessage `json:"document"`
	Edits     json.RawMessage `json:"edits"`
	PlanToken string          `json:"plan_token"`
}

func (h *Handler) applyUpdate(w http.ResponseWriter, r *http.Request, p services.Principal) {
	var req applyRequest
	if !readJSON(w, r, &req) {
		return
	}
	change, ok := h.change(w, r, req.Document, req.Edits)
	if !ok {
		return
	}
	applied, err := h.games.ApplyUpdate(r.Context(), p, chi.URLParam(r, "id"), change, req.PlanToken)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, applied)
}

// change leaves it to the service to refuse both or neither.
func (h *Handler) change(
	w http.ResponseWriter, r *http.Request, document, edits json.RawMessage,
) (services.GameChange, bool) {
	var change services.GameChange
	var err error
	if sent(document) {
		if change.Document, err = services.DecodeGameDoc(document); err != nil {
			h.serviceError(w, r, err)
			return change, false
		}
	}
	if sent(edits) {
		if change.Edits, err = services.DecodeGameEdits(edits); err != nil {
			h.serviceError(w, r, err)
			return change, false
		}
	}
	return change, true
}

func sent(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

func (h *Handler) document(w http.ResponseWriter, r *http.Request, raw json.RawMessage) (*game.GameDoc, bool) {
	if !sent(raw) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "Send a game document.")
		return nil, false
	}
	doc, err := services.DecodeGameDoc(raw)
	if err != nil {
		h.serviceError(w, r, err)
		return nil, false
	}
	return doc, true
}

// MaxBodyBytes allows the 4 MB document the public lint takes, with room for
// the fields around it. The MCP server shares it.
const MaxBodyBytes = 5 << 20

// readJSON takes JSON only: the API has no file uploads, unlike the public lint.
func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The request is over 5 MB.")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "The body is not valid JSON: "+err.Error())
		return false
	}
	return true
}

const (
	codeForbiddenScope = "forbidden_scope"
	codeInvalidRequest = "invalid_request"
)

// expected lists the errors a caller caused and can act on, so their message is safe to show.
//
//nolint:gochecknoglobals // A definition, not state: one place says what a caller may see.
var expected = []struct {
	err    error
	status int
	code   string
}{
	{services.ErrAPIGameNotFound, http.StatusNotFound, "not_found"},
	{services.ErrAPIGameScope, http.StatusForbidden, "forbidden_game"},
	{services.ErrAPIScope, http.StatusForbidden, codeForbiddenScope},
	{services.ErrAPILiveScope, http.StatusForbidden, codeForbiddenScope},
	{services.ErrAPIOnlyLiveScope, http.StatusForbidden, codeForbiddenScope},
	{services.ErrAPITemplate, http.StatusForbidden, "template"},
	{services.ErrAPIObjectiveNotFound, http.StatusNotFound, "not_found"},
	{services.ErrAPIOneChange, http.StatusBadRequest, codeInvalidRequest},
	{services.ErrAPINoteTooLong, http.StatusBadRequest, codeInvalidRequest},
	{services.ErrAPINameRequired, http.StatusBadRequest, codeInvalidRequest},
	{services.ErrPlanInvalid, http.StatusConflict, "plan_invalid"},
	{services.ErrPlanExpired, http.StatusConflict, "plan_expired"},
	{services.ErrPlanStale, http.StatusConflict, "plan_stale"},
	{services.ErrAPIUnpublished, http.StatusConflict, "unpublished_edits"},
	{services.ErrChangedSince, http.StatusConflict, "changed_since_review"},
	{services.ErrPlanNoKey, http.StatusServiceUnavailable, "plans_unavailable"},
}

// Expected reports whether err is one the caller can act on, as opposed to a
// fault on the server whose detail stays in the log.
func Expected(err error) bool {
	for _, known := range expected {
		if errors.Is(err, known.err) {
			return true
		}
	}
	return false
}

func (h *Handler) serviceError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *services.InvalidDocumentError
	if errors.As(err, &invalid) {
		writeErrorWith(w, http.StatusUnprocessableEntity, "invalid_document",
			"What you sent has errors. Fix them and try again.", invalid.Diagnostics)
		return
	}
	for _, known := range expected {
		if errors.Is(err, known.err) {
			writeError(w, known.status, known.code, capitalise(err))
			return
		}
	}
	h.logger.ErrorContext(r.Context(), "api: request failed", "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "server_error", "Something went wrong on our side.")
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
	writeErrorWith(w, status, code, message, nil)
}

func writeErrorWith(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, Details: details}})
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

func (h *Handler) getUnpublished(w http.ResponseWriter, r *http.Request, p services.Principal) {
	unpublished, err := h.games.GetUnpublished(r.Context(), p, chi.URLParam(r, "id"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, unpublished)
}

type publishRequest struct {
	Seen   string `json:"seen"`
	Reason string `json:"reason"`
}

func (h *Handler) publish(w http.ResponseWriter, r *http.Request, p services.Principal) {
	var req publishRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := h.games.Publish(r.Context(), p, chi.URLParam(r, "id"), req.Seen, req.Reason); err != nil {
		h.serviceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"published": true})
}
