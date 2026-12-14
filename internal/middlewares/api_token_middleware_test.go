package middlewares

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errTestInvalid = errors.New("invalid")

type stubVerifier struct {
	token   *models.APIToken
	user    *models.User
	err     error
	got     string
	touched bool
}

func (s *stubVerifier) Verify(_ context.Context, raw string) (*models.APIToken, *models.User, error) {
	s.got = raw
	return s.token, s.user, s.err
}

func (s *stubVerifier) Touch(_ context.Context, _ *models.APIToken) { s.touched = true }

func serveAPI(t *testing.T, verifier *stubVerifier, header string) (*httptest.ResponseRecorder, *http.Request) {
	t.Helper()
	var reached *http.Request
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = r
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v8/me", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	APITokenAuth(slog.New(slog.DiscardHandler), verifier, errTestInvalid)(next).ServeHTTP(rec, req)
	return rec, reached
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
	return body.Error.Code
}

func TestAPITokenAuth_AdmitsAValidToken(t *testing.T) {
	verifier := &stubVerifier{
		token: &models.APIToken{ID: "t1"},
		user:  &models.User{ID: "u1", EmailVerified: true},
	}
	rec, reached := serveAPI(t, verifier, "bearer rapua_secret")

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "rapua_secret", verifier.got, "the scheme is case-insensitive")
	assert.True(t, verifier.touched)
	require.NotNil(t, reached)
	user, _ := reached.Context().Value(contextkeys.UserKey).(*models.User)
	assert.Equal(t, "u1", user.ID)
	token, ok := APITokenFromContext(reached.Context())
	require.True(t, ok)
	assert.Equal(t, "t1", token.ID)
}

func TestAPITokenAuth_Refuses(t *testing.T) {
	tests := []struct {
		name     string
		verifier *stubVerifier
		header   string
		status   int
		code     string
	}{
		{"no header", &stubVerifier{}, "", http.StatusUnauthorized, "unauthorized"},
		{"another scheme", &stubVerifier{}, "Basic abc", http.StatusUnauthorized, "unauthorized"},
		{"empty bearer", &stubVerifier{}, "Bearer   ", http.StatusUnauthorized, "unauthorized"},
		{
			"invalid token",
			&stubVerifier{err: errTestInvalid},
			"Bearer rapua_x",
			http.StatusUnauthorized,
			"unauthorized",
		},
		{"server failure", &stubVerifier{err: errors.New("db down")}, "Bearer rapua_x",
			http.StatusInternalServerError, "server_error"},
		{"unverified email", &stubVerifier{
			token: &models.APIToken{ID: "t1"}, user: &models.User{ID: "u1"},
		}, "Bearer rapua_x", http.StatusForbidden, "unverified"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, reached := serveAPI(t, tt.verifier, tt.header)
			assert.Nil(t, reached)
			assert.Equal(t, tt.status, rec.Code)
			assert.Equal(t, tt.code, errorCode(t, rec))
			assert.False(t, tt.verifier.touched)
		})
	}
}

func TestAPITokenAuth_IgnoresTheSessionCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v8/me", nil)
	req.AddCookie(&http.Cookie{Name: "admin", Value: "anything"})
	rec := httptest.NewRecorder()
	APITokenAuth(slog.New(slog.DiscardHandler), &stubVerifier{}, errTestInvalid)(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("reached the handler") }),
	).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, `Bearer realm="rapua"`, rec.Header().Get("WWW-Authenticate"))
}
