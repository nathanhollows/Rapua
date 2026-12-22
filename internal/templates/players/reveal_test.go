package templates

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObjectiveView_RevealOffersOnlyTheWayBack(t *testing.T) {
	html := render(t, ObjectiveView(ObjectiveViewData{
		Title: "Ask at the fale who the space is named for",
		Zone:  game.ContextObjectiveReveal,
	}))

	assert.Contains(t, html, `href="/objectives"`)
	assert.Contains(t, html, "Back to the quest")
	assert.Contains(t, html, "q-carry", "the reveal's way back fills and moves on")
	assert.NotContains(t, html, "Carry on", "Carry on is only for going on to a reveal")
	assert.NotContains(t, html, "/objective/", "no link to another task")
}

// blockState is a block the player has or hasn't finished.
type blockState struct{ done bool }

func (s blockState) GetBlockID() string             { return "rate" }
func (s blockState) GetPlayerID() string            { return "ABCDEF" }
func (s blockState) GetQuestID() string             { return "q" }
func (s blockState) GetPlayerData() json.RawMessage { return nil }
func (s blockState) SetPlayerData(json.RawMessage)  {}
func (s blockState) IsComplete() bool               { return s.done }
func (s blockState) SetComplete(bool)               {}
func (s blockState) GetPointsAwarded() int          { return 0 }
func (s blockState) SetPointsAwarded(int)           {}

// Carry on moves on by itself only when nothing on the reveal is left to do.
func TestObjectiveView_CarryOnWaitsForTheReveal(t *testing.T) {
	quiet := render(t, ObjectiveView(ObjectiveViewData{
		Title: "T", Zone: game.ContextObjectiveReveal,
		Blocks: blocks.Blocks{&blocks.MarkdownBlock{BaseBlock: blocks.BaseBlock{ID: "words"}, Content: "Well found."}},
	}))
	assert.Contains(t, quiet, `data-carry-auto="true"`)

	rating := &blocks.RatingBlock{BaseBlock: blocks.BaseBlock{ID: "rate"}, Prompt: "How was it?"}
	asking := render(t, ObjectiveView(ObjectiveViewData{
		Title: "T", Zone: game.ContextObjectiveReveal, Blocks: blocks.Blocks{rating},
		States: map[string]blocks.PlayerState{"rate": blockState{}},
	}))
	assert.Contains(t, asking, `data-carry-auto="false"`, "a rating not yet given would be skipped")

	answered := render(t, ObjectiveView(ObjectiveViewData{
		Title: "T", Zone: game.ContextObjectiveReveal, Blocks: blocks.Blocks{rating},
		States: map[string]blocks.PlayerState{"rate": blockState{done: true}},
	}))
	assert.Contains(t, answered, `data-carry-auto="true"`)

	hidden := render(t, ObjectiveView(ObjectiveViewData{
		Title: "T", Zone: game.ContextObjectiveReveal, Blocks: blocks.Blocks{rating},
		States: map[string]blocks.PlayerState{"rate": blockState{}},
		Hidden: map[string]bool{"rate": true},
	}))
	assert.Contains(t, hidden, `data-carry-auto="true"`, "a block still hidden asks nothing yet")
}

// A tap inside a video never reaches the page, so a video holds the button.
func TestObjectiveView_AVideoHoldsCarryOn(t *testing.T) {
	html := render(t, ObjectiveView(ObjectiveViewData{
		Title: "T",
		Zone:  game.ContextObjectiveReveal,
		Blocks: blocks.Blocks{
			&blocks.YoutubeBlock{BaseBlock: blocks.BaseBlock{ID: "v"}, URL: "https://www.youtube.com/watch?v=abc"},
		},
	}))
	assert.Contains(t, html, `data-carry-auto="false"`)
}

// The reveal replaces the proof from its top, not where the proof was scrolled to.
func TestProofDone_RevealOpensAtTheTop(t *testing.T) {
	assert.Contains(t, render(t, ProofDone("garden", true)), `hx-swap="outerHTML show:window:top"`)
}

func TestObjectiveView_TheWayBackIsPinnedToTheBottom(t *testing.T) {
	html := render(t, ObjectiveView(ObjectiveViewData{Title: "T", Zone: game.ContextObjectiveReveal}))

	assert.Contains(t, html, "q-page")
	assert.Contains(t, html, "mt-auto")
}

// A player stuck on a task needs a way out that is not the dock.
func TestObjectiveView_ProofHasTheWayBackToo(t *testing.T) {
	html := render(t, ObjectiveView(ObjectiveViewData{Title: "Scan the tag", Zone: game.ContextObjectiveProof}))

	assert.Contains(t, html, "Back to the quest")
	assert.NotContains(t, html, "data-carry", "nothing counts down on a task")
}

// The description is read on arrival, so only the proof shows it.
func TestObjectiveView_RevealIsNeutralAndProofTakesTheSectionsHue(t *testing.T) {
	data := ObjectiveViewData{Title: "T", Description: "Second bed on the left", Hue: HueFor(2)}

	data.Zone = game.ContextObjectiveProof
	proof := render(t, ObjectiveView(data))
	assert.Contains(t, proof, hueClass(HueFor(2)))
	assert.NotContains(t, proof, "q-neutral")
	assert.Contains(t, proof, "Second bed on the left")

	data.Zone = game.ContextObjectiveReveal
	reveal := render(t, ObjectiveView(data))
	assert.Contains(t, reveal, "q-neutral")
	assert.NotContains(t, reveal, hueClass(HueFor(2)))
	assert.NotContains(t, reveal, "Second bed on the left")
}

// A page with no blocks is skipped in play, so its preview has no button.
func TestObjectiveView_EmptyPreviewHasNoButton(t *testing.T) {
	html := render(t, ObjectiveView(ObjectiveViewData{Title: "T", Zone: game.ContextObjectiveReveal, Preview: true}))

	assert.NotContains(t, html, "q-carry")
	assert.NotContains(t, html, "objective-footer")
	assert.NotContains(t, html, "q-title", "an empty page draws no title in the editor")
}

// The editor's phone shows the button players get, solid and going nowhere.
func TestObjectiveView_PreviewShowsTheButtonPlayersGet(t *testing.T) {
	words := md("w", "Well found.")
	revealPage := render(
		t,
		ObjectiveView(ObjectiveViewData{Title: "T", Zone: game.ContextObjectiveReveal, Preview: true, Blocks: words}),
	)
	assert.Contains(t, revealPage, "data-carry-preview")
	assert.Contains(t, revealPage, "is-full")
	assert.Contains(t, revealPage, "Back to the quest")
	assert.NotContains(t, revealPage, "href=", "the preview goes nowhere")
	assert.NotContains(t, revealPage, "objective-footer")

	proofThenReveal := render(
		t,
		ObjectiveView(
			ObjectiveViewData{
				Title:     "T",
				Zone:      game.ContextObjectiveProof,
				Preview:   true,
				Blocks:    words,
				HasReveal: true,
			},
		),
	)
	assert.Contains(t, proofThenReveal, "Carry on")

	proofOnly := render(
		t,
		ObjectiveView(ObjectiveViewData{Title: "T", Zone: game.ContextObjectiveProof, Preview: true, Blocks: words}),
	)
	assert.Contains(t, proofOnly, "Back to the quest")
	assert.NotContains(t, proofOnly, "Carry on")
}

// A page that opens with its own header doesn't repeat the title above it.
func TestObjectiveView_AnOpeningHeaderReplacesTheTitle(t *testing.T) {
	header := &blocks.HeaderBlock{BaseBlock: blocks.BaseBlock{ID: "h"}, TitleText: "The fale"}
	withHeader := render(t, ObjectiveView(ObjectiveViewData{
		Title: "Ask at the fale", Zone: game.ContextObjectiveReveal,
		Blocks: append(blocks.Blocks{header}, md("w", "Well found.")...),
	}))
	assert.NotContains(t, withHeader, "Ask at the fale")

	textFirst := render(t, ObjectiveView(ObjectiveViewData{
		Title: "Ask at the fale", Zone: game.ContextObjectiveReveal,
		Blocks: append(md("w", "Well found."), header),
	}))
	assert.Contains(t, textFirst, "Ask at the fale")

	hiddenHeader := render(t, ObjectiveView(ObjectiveViewData{
		Title: "Ask at the fale", Zone: game.ContextObjectiveReveal,
		Blocks: append(blocks.Blocks{header}, md("w", "Well found.")...),
		Hidden: map[string]bool{"h": true},
	}))
	assert.Contains(t, hiddenHeader, "Ask at the fale", "a header players can't see yet names nothing")
}

// The description follows an opening header, since it often holds directions.
func TestObjectiveView_TheDescriptionFollowsAnOpeningHeader(t *testing.T) {
	header := &blocks.HeaderBlock{BaseBlock: blocks.BaseBlock{ID: "h"}, TitleText: "The front wall"}
	html := render(t, ObjectiveView(ObjectiveViewData{
		Title: "Ask at the fale", Description: "Second bed on the left", Zone: game.ContextObjectiveProof,
		Blocks: append(blocks.Blocks{header}, md("w", "Look closely.")...),
	}))
	assert.NotContains(t, html, "q-title")
	desc := strings.Index(html, "Second bed on the left")
	require.Positive(t, desc)
	assert.Greater(t, desc, strings.Index(html, "The front wall"), "below the header")
	assert.Less(t, desc, strings.Index(html, "Look closely."), "above the rest")
}

// An icon alone names nothing, so the plain title stays.
func TestObjectiveView_AnIconOnlyHeaderKeepsTheTitle(t *testing.T) {
	icon := &blocks.HeaderBlock{BaseBlock: blocks.BaseBlock{ID: "h"}, Icon: "leaf"}
	html := render(t, ObjectiveView(ObjectiveViewData{
		Title: "Ask at the fale", Description: "Second bed on the left", Zone: game.ContextObjectiveProof,
		Blocks: append(blocks.Blocks{icon}, md("p", "Look closely.")...),
	}))
	assert.Contains(t, html, "Ask at the fale")
	assert.Contains(t, html, "Second bed on the left")
	assert.NotContains(t, html, "q-desc")
}

func md(id, text string) blocks.Blocks {
	return blocks.Blocks{&blocks.MarkdownBlock{BaseBlock: blocks.BaseBlock{ID: id}, Content: text}}
}

// A finished proof swaps Carry on into its footer, leading to the reveal.
func TestProofDone_CarryOnLeadsToTheReveal(t *testing.T) {
	html := render(t, ProofDone("garden", true))

	assert.Contains(t, html, `id="objective-footer"`)
	assert.Contains(t, html, `hx-swap-oob="true"`)
	assert.Contains(t, html, `aria-live="polite"`)
	assert.Contains(t, html, `hx-get="/objective/garden"`)
	assert.Contains(t, html, `hx-select="#objective-page"`)
	assert.Contains(t, html, "Carry on")
	assert.Contains(t, html, `data-carry-auto="true"`)
	assert.NotContains(t, html, "q-toast", "the button replaces the toast")
}

// With nothing to reveal, Carry on skips the empty page and goes back.
func TestProofDone_WithoutARevealGoesBackToTheQuest(t *testing.T) {
	html := render(t, ProofDone("garden", false))

	assert.Contains(t, html, `href="/objectives"`)
	assert.Contains(t, html, `hx-boost="true"`)
	assert.Contains(t, html, "Back to the quest")
	assert.NotContains(t, html, "Carry on")
	assert.NotContains(t, html, "/objective/garden")
}

// The proof's footer is the slot ProofDone swaps into.
func TestObjectiveView_ProofFooterIsTheSlotCarryOnFills(t *testing.T) {
	html := render(t, ObjectiveView(ObjectiveViewData{Title: "T", Zone: game.ContextObjectiveProof}))

	assert.Contains(t, html, `id="objective-footer"`)
	assert.Contains(t, html, `aria-live="polite"`)
}

func TestHueOfObjective_IsTheColourTheListGaveItsSection(t *testing.T) {
	rows := tree(
		obj("root", "", "Quest"),
		obj("a", "root", "A"), obj("a1", "a", "A1"),
		obj("b", "root", "B"), obj("b1", "b", "B1"),
		obj("lone", "root", "Lone"),
	)

	assert.Equal(t, HueFor(1), HueOfObjective(rows, rows[4]), "b1 sits in the second section")
	assert.Equal(t, HueFor(0), HueOfObjective(rows, rows[2]))
	assert.Zero(t, HueOfObjective(rows, rows[5]), "a task under no section keeps the default")
}

// An unknown lucide name renders as nothing, so a typo is a blank tile, not an
// error.
func TestPlayerIcons_AllExist(t *testing.T) {
	for _, name := range []string{
		"check", "circle-x", "camera", "bell", "flag", "footprints", "trophy", "compass",
		"pencil", "book-open", "circle-dot", "chevron-right", "hourglass", "circle-check-big",
	} {
		assert.Contains(t, render(t, icon(name, nil)), "<svg", "icon %q", name)
	}
}
