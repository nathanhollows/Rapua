package history

import (
	"fmt"
	"slices"

	"github.com/nathanhollows/Rapua/v8/game"
)

// blockPlace is one list of blocks: an objective's proof or reveal, or a page.
type blockPlace struct {
	unit, title string
	context     game.BlockContext
}

func (p blockPlace) String() string {
	switch p.context {
	case game.ContextStart:
		return "the start page"
	case game.ContextFinish:
		return "the finish page"
	case game.ContextObjectiveProof, game.ContextObjectiveReveal:
	}
	return quoted(titleOrObjective(p.title))
}

func (p blockPlace) list() string {
	if p.context == game.ContextObjectiveReveal {
		return "the reveal"
	}
	return "the proof"
}

// blockMove is a block that kept its id in a new place. The log holds one as a
// removal and an addition, which is how it is undone but not what happened.
type blockMove struct {
	from, to blockPlace
	edited   bool
}

// returned is a block moved away and back, which undoing would leave there.
func (m *blockMove) returned() bool {
	return m.from.unit == m.to.unit && m.from.context == m.to.context
}

func (m *blockMove) within() bool { return m.from.unit == m.to.unit && m.from.unit != "" }

// movesOf finds the moved blocks by id. A stack can hold several moves of one
// block, so it runs from the first removal to the last addition, which may be
// back where it began. When one end of a move is inside an objective that was
// itself added or removed, only the other end is logged, and that change names
// the objective.
func movesOf(changes []game.Change) map[string]*blockMove {
	added, removed := map[string][]*game.Change{}, map[string][]*game.Change{}
	for i := range changes {
		change := &changes[i]
		switch change.Kind { //nolint:exhaustive // Only whole blocks move.
		case game.ChangeBlockAdded:
			added[change.BlockID] = append(added[change.BlockID], change)
		case game.ChangeBlockRemoved:
			removed[change.BlockID] = append(removed[change.BlockID], change)
		}
	}

	moves := map[string]*blockMove{}
	for id, left := range removed {
		first, arrived := left[0], added[id]
		switch {
		case len(arrived) == len(left):
			moves[id] = &blockMove{from: placeOf(first), to: placeOf(arrived[len(arrived)-1])}
		case len(arrived) == 0 && first.ToParent != "":
			moves[id] = &blockMove{
				from: placeOf(first), to: blockPlace{unit: first.ToParent, title: first.ToParentTitle},
			}
		}
	}
	for id, arrived := range added {
		if first := arrived[0]; len(removed[id]) == 0 && first.FromParent != "" {
			moves[id] = &blockMove{
				from: blockPlace{unit: first.FromParent, title: first.FromParentTitle}, to: placeOf(first),
			}
		}
	}
	for id, move := range moves {
		edited := func(change *game.Change) bool { return change.Edited }
		move.edited = slices.ContainsFunc(added[id], edited) || slices.ContainsFunc(removed[id], edited)
	}
	return moves
}

func placeOf(change *game.Change) blockPlace {
	return blockPlace{unit: change.Unit, title: change.UnitTitle, context: change.Context}
}

func (w *wording) move(move *blockMove, blocks string) string {
	verb := "moved "
	if move.edited {
		verb = "moved and edited "
	}
	if move.returned() {
		return fmt.Sprintf("%s%s away and back, on %s", verb, blocks, move.to)
	}
	if !move.within() {
		return fmt.Sprintf("%s%s from %s to %s", verb, blocks, move.from, move.to)
	}
	where := ""
	if w.explicit {
		where = " on " + move.to.String()
	}
	return verb + blocks + " from " + move.from.list() + " to " + move.to.list() + where
}

// backTo is where undoing the move puts the block.
func (m *blockMove) backTo() string {
	where := m.from.String()
	if m.within() {
		where = m.from.list()
	}
	if m.edited {
		where += ", as it was before"
	}
	return where
}
