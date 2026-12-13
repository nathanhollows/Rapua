package game

import "strings"

// Claims (what an undo relies on) and touches (what a change alters) differ:
// editing a title claims only the title, but adding an objective claims all of it.

func claimKey(parts ...string) string { return strings.Join(parts, ":") }

// claimsOf leaves the list unclaimed for adds and removes, so any one of several
// deletions can be undone alone. Moves and reorders claim it because undoing one
// over a changed list is ambiguous.
func claimsOf(change *Change) []string {
	switch change.Kind {
	case ChangeSetting:
		return []string{claimKey("setting", change.Field)}
	case ChangeField:
		return []string{claimKey("field", change.Unit, change.Field)}
	case ChangeBlockField:
		return []string{claimKey("blockfield", change.BlockID, change.Field)}
	case ChangeObjectiveMoved:
		return []string{claimKey("list", change.FromParent), claimKey("list", change.ToParent)}
	case ChangeSiblingsReordered:
		return []string{claimKey("list", change.Unit)}
	case ChangeBlocksReordered:
		return []string{claimKey("blocks", change.Unit, string(change.Context))}
	case ChangeBlockAdded:
		return []string{claimKey("block", change.BlockID)}
	case ChangeBlockRemoved:
		// It can only come back to an owner that is still there.
		return []string{claimKey("block", change.BlockID), claimKey("exists", change.Unit)}
	case ChangeObjectiveAdded:
		return []string{claimKey("in", change.Unit)}
	case ChangeObjectiveRemoved:
		return []string{claimKey("exists", change.Unit), claimKey("exists", change.FromParent)}
	}
	return nil
}

// touchesOf adds "in" so edits inside an objective conflict with having added it.
func touchesOf(change *Change) []string {
	var touches []string
	inUnit := true
	switch change.Kind {
	case ChangeSetting:
		touches, inUnit = claimsOf(change), false
	case ChangeSiblingsReordered:
		touches, inUnit = claimsOf(change), false
	case ChangeField, ChangeBlockField, ChangeBlocksReordered:
		touches = claimsOf(change)
	case ChangeObjectiveMoved:
		// Moving a row in makes it part of the destination, so undoing that
		// objective's add would take the row with it.
		touches = append(claimsOf(change), insideKeys(change.ToParent)...)
	case ChangeBlockAdded, ChangeBlockRemoved:
		touches = []string{
			claimKey("blocks", change.Unit, string(change.Context)),
			claimKey("block", change.BlockID),
		}
	case ChangeObjectiveAdded:
		touches = append([]string{claimKey("list", change.ToParent)}, insideKeys(change.ToParent)...)
		inUnit = false
	case ChangeObjectiveRemoved:
		touches = []string{claimKey("list", change.FromParent), claimKey("exists", change.Unit)}
	}
	if inUnit && change.Unit != "" {
		touches = append(touches, claimKey("in", change.Unit))
	}
	return touches
}

// insideKeys is empty for the quest itself, which no add can be undone around.
func insideKeys(parent string) []string {
	if parent == "" {
		return nil
	}
	return []string{claimKey("in", parent)}
}

func Claims(changes []Change) map[string]bool {
	claims := map[string]bool{}
	for i := range changes {
		for _, key := range claimsOf(&changes[i]) {
			claims[key] = true
		}
	}
	return claims
}

func Touches(changes []Change) map[string]bool {
	touches := map[string]bool{}
	for i := range changes {
		for _, key := range touchesOf(&changes[i]) {
			touches[key] = true
		}
	}
	return touches
}

func Conflict(claims, touches map[string]bool) bool {
	for key := range touches {
		if claims[key] {
			return true
		}
	}
	return false
}
