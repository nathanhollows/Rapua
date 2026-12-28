package blocks

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nathanhollows/Rapua/v8/game"
)

type PincodeBlock struct {
	BaseBlock
	Prompt          string `json:"prompt"`
	Pincode         string `json:"pincode"`
	UnlockedContent string `json:"unlocked_content"`
}

type pincodeBlockData struct {
	Attempts int      `json:"attempts"`
	Guesses  []string `json:"guesses"`
}

// Basic Attributes Getters

func (b *PincodeBlock) GetID() string      { return b.ID }
func (b *PincodeBlock) GetType() string    { return "pincode" }
func (b *PincodeBlock) GetOwnerID() string { return b.OwnerID }
func (b *PincodeBlock) GetName() string    { return "Pincode" }
func (b *PincodeBlock) GetDescription() string {
	return "Players must enter the correct pincode to a prompt."
}
func (b *PincodeBlock) GetOrder() int  { return b.Order }
func (b *PincodeBlock) GetPoints() int { return b.Points }
func (b *PincodeBlock) GetIconSVG() string {
	return `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-hash"><line x1="4" x2="20" y1="9" y2="9"/><line x1="4" x2="20" y1="15" y2="15"/><line x1="10" x2="8" y1="3" y2="21"/><line x1="16" x2="14" y1="3" y2="21"/></svg>`
}
func (b *PincodeBlock) GetAdminData() interface{} {
	return &b
}
func (b *PincodeBlock) GetData() json.RawMessage {
	data, _ := json.Marshal(b)
	return data
}

// Data Operations

func (b *PincodeBlock) ParseData() error {
	return json.Unmarshal(b.Data, b)
}

func (b *PincodeBlock) UpdateBlockData(input map[string][]string) error {
	// Points
	if input["points"] != nil {
		points, err := strconv.Atoi(input["points"][0])
		if err != nil {
			return errors.New("points must be an integer")
		}
		b.Points = points
	}
	// Prompt and Pincode
	if input["prompt"] == nil || input["pincode"] == nil {
		return errors.New("prompt and pincode are required fields")
	}
	b.Prompt = input["prompt"][0]
	b.Pincode = input["pincode"][0]
	if input["unlocked_content"] != nil {
		b.UnlockedContent = input["unlocked_content"][0]
	}
	return nil
}

// ToYAML returns the block's data for YAML export.
func (b *PincodeBlock) ToYAML() map[string]any {
	m := map[string]any{
		"prompt":  b.Prompt,
		"pincode": b.Pincode,
	}
	if b.UnlockedContent != "" {
		m["unlocked_content"] = b.UnlockedContent
	}
	return m
}

// Validation and Points Calculation

func (b *PincodeBlock) RequiresValidation() bool { return true }

func (b *PincodeBlock) ValidatePlayerInput(state PlayerState, input map[string][]string) (PlayerState, error) {
	if input["pincode"] == nil {
		return state, errors.New("pincode is a required field")
	}

	pincodeGuess := pincodeFrom(input)
	if pincodeGuess == "" {
		return state, errors.New("pincode cannot be empty")
	}

	if len(pincodeGuess) != len(b.Pincode) {
		return state, errors.New("pincode length does not match the required length")
	}

	newPlayerData := pincodeBlockData{}
	if state.GetPlayerData() != nil {
		err := json.Unmarshal(state.GetPlayerData(), &newPlayerData)
		if err != nil {
			return state, fmt.Errorf("unmarshalling player data %w", err)
		}
	}

	// Increment the number of attempts and save guesses
	newPlayerData.Attempts++
	newPlayerData.Guesses = append(newPlayerData.Guesses, pincodeGuess)

	if pincodeGuess != b.Pincode {
		// Incorrect pincode, save player data and return an error
		playerData, err := json.Marshal(newPlayerData)
		if err != nil {
			return state, errors.New("error saving player data")
		}
		state.SetPlayerData(playerData)
		return state, nil
	}

	// Correct pincode, update state to complete
	playerData, err := json.Marshal(newPlayerData)
	if err != nil {
		return state, errors.New("error saving player data")
	}
	state.SetPlayerData(playerData)
	state.SetComplete(true)
	state.SetPointsAwarded(b.Points)
	return state, nil
}

// pincodeFrom reads the whole guess: one box per digit posts one value each, in
// order, and a single field posts one.
func pincodeFrom(input map[string][]string) string {
	return strings.Join(input["pincode"], "")
}

// Submission returns the guess when it was wrong.
func (b *PincodeBlock) Submission(input map[string][]string, state PlayerState) json.RawMessage {
	if state.IsComplete() {
		return nil
	}
	return marshalSubmission(map[string]string{"pincode": reportText(pincodeFrom(input))})
}

// ValidateBlockDoc implements game.BlockDocValidator.
func (b *PincodeBlock) ValidateBlockDoc(path string, doc game.BlockDoc) ([]game.LintDiag, []game.LintDiag) {
	if !isBlank(doc["pincode"]) {
		return nil, nil
	}
	return nil, []game.LintDiag{{
		Path: path + ".pincode", Code: codeCannotBeCompleted,
		Message: "this block has no PIN, so players can never get past it",
	}}
}
