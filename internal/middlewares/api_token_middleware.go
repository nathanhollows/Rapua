package middlewares

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/httprate"
	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/models"
)

// APITokenVerifier is what the middleware needs of the token service.
type APITokenVerifier interface {
	Verify(ctx context.Context, raw string) (*models.APIToken, *models.User, error)
	Touch(ctx context.Context, token *models.APIToken)
}

// APITokenAuth admits a request carrying a valid bearer token, as the user who
// made the token. invalid is the verifier's error for a token it refuses; any
// other error is the server's fault, not the caller's.
//
// It never reads the session cookie. The API sits outside CSRF protection,
// which is only safe while nothing a browser sends on its own can authenticate
// there.
func APITokenAuth(logger *slog.Logger, verifier APITokenVerifier, invalid error) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearerToken(r)
			if !ok {
				writeAPIAuthError(w, http.StatusUnauthorized, "unauthorized",
					"Send an API token as: Authorization: Bearer <token>.")
				return
			}

			token, user, err := verifier.Verify(r.Context(), raw)
			if errors.Is(err, invalid) {
				writeAPIAuthError(w, http.StatusUnauthorized, "unauthorized",
					"This token is not valid. It may have been revoked.")
				return
			}
			if err != nil {
				logger.ErrorContext(r.Context(), "api: verifying token", "error", err)
				writeAPIAuthError(w, http.StatusInternalServerError, "server_error",
					"The token could not be checked. Try again.")
				return
			}

			// The same rule the admin pages apply: OAuth sign-ups skip verification.
			if !user.EmailVerified && user.Provider == "" {
				writeAPIAuthError(w, http.StatusForbidden, "unverified",
					"Verify the account's email address before using its tokens.")
				return
			}

			verifier.Touch(r.Context(), token)
			logger.InfoContext(r.Context(), "api: request",
				"token_id", token.ID, "user_id", user.ID, "method", r.Method, "path", r.URL.Path)

			ctx := context.WithValue(r.Context(), contextkeys.UserKey, user)
			ctx = context.WithValue(ctx, contextkeys.APITokenKey, token)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, raw, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	raw = strings.TrimSpace(raw)
	return raw, raw != ""
}

// APITokenFromContext returns the token a request was authenticated with.
func APITokenFromContext(ctx context.Context) (*models.APIToken, bool) {
	token, ok := ctx.Value(contextkeys.APITokenKey).(*models.APIToken)
	return token, ok && token != nil
}

// RateLimitByAPIToken gives each token its own budget, so one busy agent cannot
// starve another sharing an address. It must run after APITokenAuth.
func RateLimitByAPIToken(limit int, window time.Duration) func(http.Handler) http.Handler {
	return httprate.Limit(
		limit,
		window,
		httprate.WithKeyFuncs(func(r *http.Request) (string, error) {
			if token, ok := APITokenFromContext(r.Context()); ok {
				return token.ID, nil
			}
			return clientIPKey(r)
		}),
		httprate.WithLimitHandler(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
			writeAPIAuthError(w, http.StatusTooManyRequests, "rate_limited",
				"Too many requests with this token. Wait and try again.")
		}),
	)
}

// Duplicates the API package's error shape: importing it would be a cycle.
func writeAPIAuthError(w http.ResponseWriter, status int, code, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="rapua"`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}
