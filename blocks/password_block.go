package blocks

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nathanhollows/Rapua/v8/game"
)

type PasswordBlock struct {
	BaseBlock
	Prompt          string `json:"prompt"`
	Answer          string `json:"answer"`
	UnlockedContent string `json:"unlocked_content"`
}

type passwordBlockData struct {
	Attempts int      `json:"attempts"`
	Guesses  []string `json:"guesses"`
}

// Basic Attributes Getters

func (b *PasswordBlock) GetID() string      { return b.ID }
func (b *PasswordBlock) GetType() string    { return "password" }
func (b *PasswordBlock) GetOwnerID() string { return b.OwnerID }
func (b *PasswordBlock) GetName() string    { return "Password" }
func (b *PasswordBlock) GetDescription() string {
	return "Players must enter the correct answer to a prompt."
}
func (b *PasswordBlock) GetOrder() int  { return b.Order }
func (b *PasswordBlock) GetPoints() int { return b.Points }
func (b *PasswordBlock) GetIconSVG() string {
	return `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-key"><path d="m15.5 7.5 2.3 2.3a1 1 0 0 0 1.4 0l2.1-2.1a1 1 0 0 0 0-1.4L19 4"/><path d="m21 2-9.6 9.6"/><circle cx="7.5" cy="15.5" r="5.5"/></svg>`
}
func (b *PasswordBlock) GetAdminData() interface{} {
	return &b
}
func (b *PasswordBlock) GetData() json.RawMessage {
	data, _ := json.Marshal(b)
	return data
}

// Data Operations

func (b *PasswordBlock) ParseData() error {
	return json.Unmarshal(b.Data, b)
}

func (b *PasswordBlock) UpdateBlockData(input map[string][]string) error {
	// Points
	if input["points"] != nil {
		points, err := strconv.Atoi(input["points"][0])
		if err != nil {
			return errors.New("points must be an integer")
		}
		b.Points = points
	}
	// Prompt and Answer
	if input["prompt"] == nil || input["answer"] == nil {
		return errors.New("prompt and answer are required fields")
	}
	b.Prompt = input["prompt"][0]
	b.Answer = input["answer"][0]
	if input["unlocked_content"] != nil {
		b.UnlockedContent = input["unlocked_content"][0]
	}
	return nil
}

// ToYAML returns the block's data for YAML export.
func (b *PasswordBlock) ToYAML() map[string]any {
	m := map[string]any{
		"prompt": b.Prompt,
		"answer": b.Answer,
	}
	if b.UnlockedContent != "" {
		m["unlocked_content"] = b.UnlockedContent
	}
	return m
}

// Validation and Points Calculation

func (b *PasswordBlock) RequiresValidation() bool { return true }

func (b *PasswordBlock) ValidatePlayerInput(state PlayerState, input map[string][]string) (PlayerState, error) {
	if input["answer"] == nil {
		return state, errors.New("answer is a required field")
	}

	newPlayerData := passwordBlockData{}
	if state.GetPlayerData() != nil {
		if err := json.Unmarshal(state.GetPlayerData(), &newPlayerData); err != nil {
			return state, fmt.Errorf("parse player data: %w", err)
		}
	}

	// Increment the number of attempts and save guesses
	newPlayerData.Attempts++
	newPlayerData.Guesses = append(newPlayerData.Guesses, input["answer"][0])

	guess := input["answer"][0]
	guess = strings.TrimSpace(strings.ToLower(guess))

	if guess != strings.TrimSpace(strings.ToLower(b.Answer)) {
		// Incorrect answer, save player data and return an error
		playerData, err := json.Marshal(newPlayerData)
		if err != nil {
			return state, errors.New("error saving player data")
		}
		state.SetPlayerData(playerData)
		return state, nil
	}

	// Correct answer, update state to complete
	playerData, err := json.Marshal(newPlayerData)
	if err != nil {
		return state, errors.New("error saving player data")
	}
	state.SetPlayerData(playerData)
	state.SetComplete(true)
	state.SetPointsAwarded(b.Points)
	return state, nil
}

// Submission returns the guess when it was wrong.
func (b *PasswordBlock) Submission(input map[string][]string, state PlayerState) json.RawMessage {
	if state.IsComplete() || len(input["answer"]) == 0 {
		return nil
	}
	return marshalSubmission(map[string]string{"answer": reportText(input["answer"][0])})
}

// ValidateBlockDoc implements game.BlockDocValidator.
func (b *PasswordBlock) ValidateBlockDoc(path string, doc game.BlockDoc) ([]game.LintDiag, []game.LintDiag) {
	if !isBlank(doc["answer"]) {
		return nil, nil
	}
	return nil, []game.LintDiag{{
		Path: path + ".answer", Code: codeCannotBeCompleted,
		Message: "this block has no answer, so players can never get past it",
	}}
}
