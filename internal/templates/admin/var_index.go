package templates

import (
	"strings"
)

// VarIndex says, for every variable in a quest, which owners set it and which
// wait on it, so a row can say where the other end of its links is.
type VarIndex struct {
	SetBy    map[string][]string
	WaitedBy map[string][]string
	// Titles names the objectives. An owner missing from it is the quest
	// itself, whose blocks are on its start and finish pages.
	Titles map[string]string
}

// others is every owner on one side of a variable other than self, as titles,
// and whether self is among them.
func (ix *VarIndex) others(side map[string][]string, name, self string) ([]string, bool) {
	var titles []string
	here := false
	for _, owner := range side[name] {
		if owner == self {
			here = true
			continue
		}
		titles = append(titles, ix.title(owner))
	}
	return titles, here
}

func (ix *VarIndex) title(owner string) string {
	title, ok := ix.Titles[owner]
	switch {
	case !ok:
		return "a system page"
	case title == "":
		return "an untitled objective"
	}
	return title
}

// setWhere says where a variable something waits on is set. warn is true when
// nothing sets it, so whatever waits can never be seen.
func (ix *VarIndex) setWhere(name, self string) (string, bool) {
	if ix == nil {
		return "", false
	}
	titles, here := ix.others(ix.SetBy, name, self)
	if here {
		titles = append([]string{"this page"}, titles...)
	}
	if len(titles) == 0 {
		return "Nothing in the quest sets this.", true
	}
	return "Set by " + strings.Join(titles, ", ") + ".", false
}

// useWhere says what waits on a variable a block sets.
func (ix *VarIndex) useWhere(name, self string) string {
	if ix == nil {
		return ""
	}
	titles, here := ix.others(ix.WaitedBy, name, self)
	if here {
		titles = append([]string{"this page"}, titles...)
	}
	if len(titles) == 0 {
		return "Nothing waits for this yet."
	}
	return "Used by " + strings.Join(titles, ", ") + "."
}
