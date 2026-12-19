package mcpserver //nolint:testpackage // The error mapping is unexported.

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func failingTools() (tools, *bytes.Buffer) {
	var log bytes.Buffer
	return tools{
		logger: slog.New(slog.NewTextHandler(&log, nil)),
		p:      services.Principal{User: &models.User{ID: "u"}, Token: &models.APIToken{ID: "t"}},
	}, &log
}

func TestFail_PassesOnWhatTheAgentCanActOn(t *testing.T) {
	tool, log := failingTools()

	require.ErrorIs(t, tool.fail(fmt.Errorf("wrapped: %w", services.ErrPlanStale)), services.ErrPlanStale)
	invalid := tool.fail(&services.InvalidDocumentError{Diagnostics: []string{"structure: no"}})
	assert.Contains(t, invalid.Error(), "structure: no")
	assert.Empty(t, log.String())
}

func TestFail_LogsAFaultAndKeepsItFromTheAgent(t *testing.T) {
	tool, log := failingTools()

	err := tool.fail(errors.New("no such column: secret"))

	assert.NotContains(t, err.Error(), "secret")
	assert.Contains(t, log.String(), "secret")
}
