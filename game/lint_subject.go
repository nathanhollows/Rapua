package game

import (
	"regexp"
	"strconv"
	"strings"
)

// listChildren is where a document keeps the objectives inside another.
const listChildren = "children"

var listIndex = regexp.MustCompile(`\[\d+\]`)

// subjectOf names what a diagnostic's path points at by the nearest id and the
// field beneath it, so the same fault is known again after things move. A path
// with no id along it is its own subject.
func (d *GameDoc) subjectOf(path string) string {
	segments := strings.Split(path, ".")
	var node any = d
	id, below := "", path
	for i, segment := range segments {
		if node = step(node, segment); node == nil {
			break
		}
		if found := idOf(node); found != "" {
			id, below = found, strings.Join(segments[i+1:], ".")
		}
	}
	return id + "." + listIndex.ReplaceAllString(below, "[]")
}

func idOf(node any) string {
	switch at := node.(type) {
	case *ObjectiveDoc:
		return at.ID
	case map[string]any:
		id, _ := at["id"].(string)
		return id
	}
	return ""
}

// step follows one segment of a path, such as "structure" or "children[2]". It
// returns nil where the path leaves objectives and blocks.
func step(node any, segment string) any {
	name, rest, _ := strings.Cut(segment, "[")
	index := -1
	if n, err := strconv.Atoi(strings.TrimSuffix(rest, "]")); err == nil {
		index = n
	}
	block := func(list []BlockDoc) any {
		if index < 0 || index >= len(list) {
			return nil
		}
		return map[string]any(list[index])
	}

	switch at := node.(type) {
	case *GameDoc:
		switch name {
		case "structure":
			return &at.Structure
		case "start":
			return block(at.Start)
		case "finish":
			return block(at.Finish)
		}
	case *ObjectiveDoc:
		switch name {
		case listChildren:
			if index >= 0 && index < len(at.Children) {
				return &at.Children[index]
			}
		case listProof:
			return &at.Proof
		case listReveal:
			return &at.Reveal
		}
	case *ObjectiveContextDoc:
		if name == "blocks" {
			return block(at.Blocks)
		}
	case map[string]any:
		if items, ok := at[name].([]any); ok && index >= 0 && index < len(items) {
			return items[index]
		}
	}
	return nil
}
