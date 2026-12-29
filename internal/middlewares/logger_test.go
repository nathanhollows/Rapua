package middlewares_test

import (
	"log/slog"
	"testing"
)

// newTestLogger sends the middleware's warnings to the test log rather than
// stderr, so a warning is visible beside the assertion that expected it.
func newTestLogger(t *testing.T) *slog.Logger {
	t.Helper()
	return slog.New(slog.NewTextHandler(testWriter{t}, nil))
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s", p)
	return len(p), nil
}
