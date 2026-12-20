package game

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Reasons a lock cannot wait on a variable, from UnusableDepends.
const (
	// UnusableNeverSet means waiting on it would shut the lock for good: what
	// sets it is behind this lock, or comes after it in an ordered section.
	UnusableNeverSet = "never_set"
	// UnusableExclusive means it is another option of a choice the lock
	// already waits on, and a player picks only one.
	UnusableExclusive = "exclusive"
	// UnusableSetLater means it is set, but only once players have left the
	// block: by a later objective in an ordered section, or after its proof.
	UnusableSetLater = "set_later"
)

// UnusableDepends reports which of names the lock on owner (an objective or
// block id) cannot wait on, each with its reason: a lint error, or a warning
// that the block would show only after players have left it. Names the lock
// already waits on are reported only if they are already broken, so an editor
// can offer to remove them. A missing owner reports nothing.
//
// It adds each name to the lock in turn and lints again, rather than
// reasoning about order itself, so the editor can never offer a name the lint
// would then reject.
func UnusableDepends(doc *GameDoc, registry BlockRegistry, owner string, names []string) map[string]string {
	gate := findGate(doc, owner)
	if gate == nil {
		return nil
	}
	out := make(map[string]string)
	current := gate.get()
	broken := gateDiags(Lint(doc, registry), gate.path)
	for i, name := range current {
		if reason := reasonFor(broken, gate.path, i, name); reason != "" {
			out[name] = reason
		}
	}
	defer gate.restore()
	for _, name := range names {
		if slices.Contains(current, name) {
			continue
		}
		gate.set(append(slices.Clone(current), name))
		if reason := reasonFor(gateDiags(Lint(doc, registry), gate.path), gate.path, len(current), name); reason != "" {
			out[name] = reason
		}
	}
	return out
}

// reasonFor is why the lock can't wait on the name at index i. Most
// diagnostics land on the name's own place. The unsatisfiable one lands on the
// whole list, so the name is read from after "waits on" to avoid mistaking a
// quoted objective slug for a variable.
func reasonFor(diags []LintDiag, path string, i int, name string) string {
	own := fmt.Sprintf("%s[%d]", path, i)
	for _, diag := range diags {
		reason := unusableReason(diag.Code)
		if reason == "" {
			continue
		}
		if diag.Path == own {
			return reason
		}
		if _, waited, found := strings.Cut(diag.Message, " waits on "); found && diag.Path == path &&
			strings.Contains(waited, strconv.Quote(name)) {
			return reason
		}
	}
	return ""
}

func unusableReason(code string) string {
	switch code {
	case "DEPENDS_UNSATISFIABLE":
		return UnusableNeverSet
	case "DEPENDS_EXCLUSIVE_CHOICES":
		return UnusableExclusive
	case "BLOCK_DEPENDS_SET_LATER", "BLOCK_DEPENDS_TOO_LATE":
		return UnusableSetLater
	}
	return ""
}

func gateDiags(result LintResult, path string) []LintDiag {
	var out []LintDiag
	for _, diag := range slices.Concat(result.Errors, result.Warnings) {
		if diag.Path == path || strings.HasPrefix(diag.Path, path+"[") {
			out = append(out, diag)
		}
	}
	return out
}

// lockRef reads and writes one lock, wherever it lives in the document.
type lockRef struct {
	path    string
	get     func() []string
	set     func([]string)
	restore func()
}

func findGate(doc *GameDoc, owner string) *lockRef {
	if owner == "" {
		return nil
	}
	if ref := blockGate(doc.Start, "start", owner); ref != nil {
		return ref
	}
	if ref := blockGate(doc.Finish, "finish", owner); ref != nil {
		return ref
	}
	return objectiveGate(&doc.Structure, "structure", owner)
}

func objectiveGate(o *ObjectiveDoc, path, owner string) *lockRef {
	if o.ID == owner {
		return &lockRef{
			path: path + ".depends",
			get:  func() []string { return o.Depends },
			set:  func(names []string) { o.Depends = names },
			restore: func(original DependsField) func() {
				return func() { o.Depends = original }
			}(o.Depends),
		}
	}
	if ref := blockGate(o.Proof.Blocks, path+".proof.blocks", owner); ref != nil {
		return ref
	}
	if ref := blockGate(o.Reveal.Blocks, path+".reveal.blocks", owner); ref != nil {
		return ref
	}
	for i := range o.Children {
		if ref := objectiveGate(&o.Children[i], fmt.Sprintf("%s.children[%d]", path, i), owner); ref != nil {
			return ref
		}
	}
	return nil
}

func blockGate(list []BlockDoc, path, owner string) *lockRef {
	for i, b := range list {
		if id, _ := b["id"].(string); id != owner {
			continue
		}
		original, had := b["depends"]
		return &lockRef{
			path: fmt.Sprintf("%s[%d].depends", path, i),
			get: func() []string {
				names, _ := docStrings(b["depends"])
				return names
			},
			set: func(names []string) { b["depends"] = names },
			restore: func() {
				if had {
					b["depends"] = original
				} else {
					delete(b, "depends")
				}
			},
		}
	}
	return nil
}
