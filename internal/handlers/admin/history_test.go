package admin

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsciiJSON_NamesSurviveAHeader(t *testing.T) {
	encoded, err := json.Marshal(map[string]string{"summary": "Moved “Te Aro” into “Āwhina” 🦜"})
	require.NoError(t, err)

	header := asciiJSON(encoded)

	for _, r := range header {
		assert.Less(t, r, rune(0x80), "browsers read header bytes as Latin-1")
	}
	var back map[string]string
	require.NoError(t, json.Unmarshal([]byte(header), &back))
	assert.Equal(t, "Moved “Te Aro” into “Āwhina” 🦜", back["summary"])
}
