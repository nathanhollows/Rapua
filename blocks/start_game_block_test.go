package blocks_test

import (
	"testing"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartGameButtonBlock_UpdateBlockData(t *testing.T) {
	block := blocks.StartGameButtonBlock{}
	data := map[string][]string{
		"scheduled_text": {"Please wait"},
		"active_text":    {"Let's go!"},
		"style":          {"primary"},
	}

	err := block.UpdateBlockData(data)
	require.NoError(t, err)
	assert.Equal(t, "Please wait", block.ScheduledButtonText)
	assert.Equal(t, "Let's go!", block.ActiveButtonText)
	assert.Equal(t, "primary", block.ButtonStyle)
}

func TestStartGameButtonBlock_UpdateBlockData_EmptyButtonText(t *testing.T) {
	block := blocks.StartGameButtonBlock{
		ScheduledButtonText: "Original",
		ActiveButtonText:    "Original",
	}
	data := map[string][]string{
		"scheduled_text": {""},
		"active_text":    {""},
	}

	err := block.UpdateBlockData(data)
	require.NoError(t, err)
	assert.Empty(t, block.ScheduledButtonText)
	assert.Empty(t, block.ActiveButtonText)
}

func TestStartGameButtonBlock_UpdateBlockData_ButtonStyle(t *testing.T) {
	block := blocks.StartGameButtonBlock{}
	data := map[string][]string{
		"style": {"accent"},
	}

	err := block.UpdateBlockData(data)
	require.NoError(t, err)
	assert.Equal(t, "accent", block.ButtonStyle)
}

// The editor submits whatever its dropdown shows, so a plain button needs an
// option of its own or the next save gives it a style.
func TestStartGameButtonBlock_OffersThePlainStyle(t *testing.T) {
	block := blocks.StartGameButtonBlock{}
	label, ok := block.GetButtonStyles()[""]
	assert.True(t, ok)
	assert.Equal(t, "Default", label)
}
