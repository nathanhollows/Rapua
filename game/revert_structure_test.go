package game_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// grower never repeats ids, as the diff matches by id.
type grower struct{ next int }

func (g *grower) id(prefix string) string {
	g.next++
	return fmt.Sprintf("%s%d", prefix, g.next)
}

func (g *grower) newObjective(rng *rand.Rand) game.ObjectiveDoc {
	id := g.id("n")
	node := game.ObjectiveDoc{ID: id, Slug: id, Title: "New " + id}
	for range rng.Intn(3) {
		node.Proof.Blocks = append(node.Proof.Blocks, game.BlockDoc{
			"id": g.id("b"), "type": "free_text", "prompt": "Q " + id,
		})
	}
	for range rng.Intn(3) {
		node.Reveal.Blocks = append(node.Reveal.Blocks, game.BlockDoc{
			"id": g.id("b"), "type": "text", "content": "R " + id,
		})
	}
	if rng.Intn(3) == 0 {
		child := game.ObjectiveDoc{ID: g.id("n"), Title: "Child"}
		child.Slug = child.ID
		node.Children = append(node.Children, child)
	}
	return node
}

func allObjectives(doc *game.GameDoc) []*game.ObjectiveDoc {
	var out []*game.ObjectiveDoc
	var walk func(node *game.ObjectiveDoc)
	walk = func(node *game.ObjectiveDoc) {
		out = append(out, node)
		for i := range node.Children {
			walk(&node.Children[i])
		}
	}
	walk(&doc.Structure)
	return out
}

func contains(node *game.ObjectiveDoc, id string) bool {
	for i := range node.Children {
		if node.Children[i].ID == id || contains(&node.Children[i], id) {
			return true
		}
	}
	return false
}

func removeChild(parent *game.ObjectiveDoc, index int) game.ObjectiveDoc {
	child := parent.Children[index]
	parent.Children = append(parent.Children[:index], parent.Children[index+1:]...)
	return child
}

func insertChild(parent *game.ObjectiveDoc, index int, child game.ObjectiveDoc) {
	parent.Children = append(parent.Children[:index], append([]game.ObjectiveDoc{child}, parent.Children[index:]...)...)
}

func structuralEdit(rng *rand.Rand, g *grower, doc *game.GameDoc) {
	nodes := allObjectives(doc)
	node := nodes[rng.Intn(len(nodes))]

	switch rng.Intn(9) {
	case 0:
		insertChild(node, rng.Intn(len(node.Children)+1), g.newObjective(rng))
	case 1, 2:
		if len(nodes) == 1 {
			return
		}
		parentOf := func(target *game.ObjectiveDoc) (*game.ObjectiveDoc, int) {
			for _, candidate := range nodes {
				for i := range candidate.Children {
					if candidate.Children[i].ID == target.ID {
						return candidate, i
					}
				}
			}
			return nil, 0
		}
		victim := nodes[1+rng.Intn(len(nodes)-1)]
		if parent, at := parentOf(victim); parent != nil {
			removeChild(parent, at)
		}
	case 3:
		if len(nodes) < 3 {
			return
		}
		mover := nodes[1+rng.Intn(len(nodes)-1)]
		target := nodes[rng.Intn(len(nodes))]
		if target.ID == mover.ID || contains(mover, target.ID) {
			return
		}
		for _, candidate := range nodes {
			for i := range candidate.Children {
				if candidate.Children[i].ID == mover.ID {
					taken := removeChild(candidate, i)
					// Removal shifts slices, so the target must be found again.
					found := findNode(doc, target.ID)
					if found == nil {
						return
					}
					insertChild(found, rng.Intn(len(found.Children)+1), taken)
					return
				}
			}
		}
	case 4:
		blocks := &node.Proof.Blocks
		if rng.Intn(2) == 0 {
			blocks = &node.Reveal.Blocks
		}
		at := rng.Intn(len(*blocks) + 1)
		block := game.BlockDoc{"id": g.id("b"), "type": "text", "content": "added"}
		*blocks = append((*blocks)[:at], append([]game.BlockDoc{block}, (*blocks)[at:]...)...)
	case 5:
		blocks := &node.Proof.Blocks
		if len(*blocks) == 0 {
			blocks = &node.Reveal.Blocks
		}
		if len(*blocks) > 0 {
			at := rng.Intn(len(*blocks))
			*blocks = append((*blocks)[:at], (*blocks)[at+1:]...)
		}
	case 6:
		node.Title = fmt.Sprintf("Title %d", rng.Intn(1000))
	case 7:
		if len(node.Children) > 1 {
			a, b := rng.Intn(len(node.Children)), rng.Intn(len(node.Children))
			node.Children[a], node.Children[b] = node.Children[b], node.Children[a]
		}
	default:
		blocks := node.Reveal.Blocks
		if len(blocks) > 0 {
			blocks[rng.Intn(len(blocks))]["content"] = fmt.Sprintf("Content %d", rng.Intn(1000))
		}
	}
}

func findNode(doc *game.GameDoc, id string) *game.ObjectiveDoc {
	for _, node := range allObjectives(doc) {
		if node.ID == id {
			return node
		}
	}
	return nil
}

// stored round-trips through JSON, which changes value types.
func stored(t *testing.T, changes []game.Change) []game.Change {
	t.Helper()
	raw, err := json.Marshal(changes)
	require.NoError(t, err)
	var out []game.Change
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestRevert_PutsBackAnyEditOfAnyKind(t *testing.T) {
	for seed := int64(1); seed <= 600; seed++ {
		rng := rand.New(rand.NewSource(seed))
		g := &grower{}
		before := diffFixture()
		for step := range 1 + rng.Intn(8) {
			after := clone(t, before)
			for range 1 + rng.Intn(3) {
				structuralEdit(rng, g, after)
			}
			changes := stored(t, game.Diff(before, after))

			require.True(t, game.Applies(after, changes), "seed %d step %d: %s", seed, step, describe(changes))
			reverted, err := game.Revert(after, changes)
			require.NoError(t, err, "seed %d step %d: %s", seed, step, describe(changes))
			require.Equal(t, bytesOf(t, before), bytesOf(t, reverted),
				"seed %d step %d: %s", seed, step, describe(changes))

			before = after
		}
	}
}

func describe(changes []game.Change) string {
	var out strings.Builder
	for _, c := range changes {
		fmt.Fprintf(&out, "[%s unit=%s block=%s from=%s to=%s] ", c.Kind, c.Unit, c.BlockID, c.FromParent, c.ToParent)
	}
	return out.String()
}

func TestRevert_RewindingAWholeHistoryGivesTheStart(t *testing.T) {
	for seed := int64(1); seed <= 400; seed++ {
		rng := rand.New(rand.NewSource(seed))
		g := &grower{}
		start := diffFixture()
		docs := []*game.GameDoc{start}
		var entries [][]game.Change
		for range 3 + rng.Intn(12) {
			next := clone(t, docs[len(docs)-1])
			for range 1 + rng.Intn(3) {
				structuralEdit(rng, g, next)
			}
			entries = append(entries, stored(t, game.Diff(docs[len(docs)-1], next)))
			docs = append(docs, next)
		}

		current := docs[len(docs)-1]
		for i := len(entries) - 1; i >= 0; i-- {
			require.True(t, game.Applies(current, entries[i]), "seed %d entry %d", seed, i)
			var err error
			current, err = game.Revert(current, entries[i])
			require.NoError(t, err, "seed %d entry %d", seed, i)
			require.Equal(t, bytesOf(t, docs[i]), bytesOf(t, current), "seed %d, after rewinding entry %d", seed, i)
		}
	}
}

func TestDiff_OnlyRemovalsCarryASnapshot(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = after.Structure.Children[1:]
	after.Structure.Children = append(after.Structure.Children, game.ObjectiveDoc{ID: "new", Slug: "new", Title: "New"})

	var removed, added game.Change
	for _, change := range game.Diff(before, after) {
		if change.Kind == game.ChangeObjectiveRemoved {
			removed = change
		}
		if change.Kind == game.ChangeObjectiveAdded {
			added = change
		}
	}

	assert.NotEmpty(t, removed.Snapshot)
	assert.Contains(t, string(removed.Snapshot), "Which bird cannot fly?", "the blocks beneath it, too")
	assert.Empty(t, added.Snapshot)
}

func TestDiff_ARemovedBlockCarriesItselfAndItsPlace(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	bird := objective(after, "bird")
	bird.Proof.Blocks = bird.Proof.Blocks[1:]

	changes := game.Diff(before, after)

	require.Len(t, changes, 1)
	assert.Equal(t, game.ChangeBlockRemoved, changes[0].Kind)
	assert.Contains(t, string(changes[0].Snapshot), "Which bird cannot fly?")
	require.NotNil(t, changes[0].FromIndex)
	assert.Zero(t, *changes[0].FromIndex)
}

func TestRevert_ARemovalWithNoSnapshotSaysSo(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = after.Structure.Children[1:]
	changes := game.Diff(before, after)
	changes[0].Snapshot = nil

	_, err := game.Revert(after, changes)

	assert.ErrorIs(t, err, game.ErrNoSnapshot)
}

func TestApplies_ARemovalNeedsTheThingToBeGone(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	after.Structure.Children = after.Structure.Children[1:]
	changes := game.Diff(before, after)

	assert.True(t, game.Applies(after, changes))
	assert.False(t, game.Applies(before, changes), "it is still there")
}

func TestApplies_AnAdditionNeedsTheThingToBeWhereItWasPut(t *testing.T) {
	before := diffFixture()
	after := clone(t, before)
	insertChild(&after.Structure, 1, game.ObjectiveDoc{ID: "new", Slug: "new", Title: "New"})
	changes := game.Diff(before, after)
	elsewhere := clone(t, after)
	taken := removeChild(&elsewhere.Structure, 1)
	insertChild(objective(elsewhere, "fish"), 0, taken)

	assert.True(t, game.Applies(after, changes))
	assert.False(t, game.Applies(elsewhere, changes), "it has been moved since")
	assert.False(t, game.Applies(before, changes), "it is gone")
}
