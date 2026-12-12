package game

import "reflect"

// composeKey never folds adds or removes: later edits do not cancel them.
func composeKey(change *Change) (string, bool) {
	switch change.Kind {
	case ChangeSetting:
		return "setting:" + change.Field, true
	case ChangeField:
		return "field:" + change.Unit + ":" + change.Field, true
	case ChangeBlockField:
		return "block_field:" + change.BlockID + ":" + change.Field, true
	case ChangeObjectiveMoved:
		return "moved:" + change.Unit, true
	case ChangeSiblingsReordered:
		return "siblings:" + change.Unit, true
	case ChangeBlocksReordered:
		return "blocks:" + change.Unit + ":" + string(change.Context), true
	case ChangeObjectiveAdded, ChangeObjectiveRemoved, ChangeBlockAdded, ChangeBlockRemoved:
	}
	return "", false
}

func unchanged(change *Change) bool {
	switch change.Kind {
	case ChangeSetting, ChangeField, ChangeBlockField, ChangeSiblingsReordered, ChangeBlocksReordered:
		return reflect.DeepEqual(change.Before, change.After)
	case ChangeObjectiveMoved:
		// Without both positions a round trip cannot be shown to have changed nothing.
		return change.FromParent == change.ToParent &&
			change.FromIndex != nil && change.ToIndex != nil && *change.FromIndex == *change.ToIndex
	case ChangeObjectiveAdded, ChangeObjectiveRemoved, ChangeBlockAdded, ChangeBlockRemoved:
	}
	return false
}

// ComposeChanges folds a run of edits, oldest first. Adds and removes are kept
// as they are, since folding them needs the content beneath.
func ComposeChanges(run ...[]Change) []Change {
	var composed []Change
	at := map[string]int{}
	// Latest titles win, to match Diff.
	titles := map[string]string{}

	for _, changes := range run {
		for i := range changes {
			change := changes[i]
			if change.UnitTitle != "" {
				titles[change.Unit] = change.UnitTitle
			}
			key, foldable := composeKey(&change)
			position, seen := at[key]
			if !foldable || !seen {
				if foldable {
					at[key] = len(composed)
				}
				composed = append(composed, change)
				continue
			}

			folded := &composed[position]
			folded.After = change.After
			folded.ToParent, folded.ToParentTitle, folded.ToIndex = change.ToParent, change.ToParentTitle, change.ToIndex
		}
	}

	kept := composed[:0]
	for i := range composed {
		if unchanged(&composed[i]) {
			continue
		}
		if title, ok := titles[composed[i].Unit]; ok {
			composed[i].UnitTitle = title
		}
		kept = append(kept, composed[i])
	}
	return kept
}
