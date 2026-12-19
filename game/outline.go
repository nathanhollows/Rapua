package game

import "strings"

// Outline is a game with only the opening words of its objectives' blocks:
// enough to see the structure and find ids. Its shape differs from GameDoc's so that one
// sent back as a document is refused, where a lookalike would erase the content.
type Outline struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Settings  SettingsDoc   `json:"settings"`
	Start     []BlockDoc    `json:"start"`
	Finish    []BlockDoc    `json:"finish"`
	Structure OutlineObject `json:"structure"`
}

// OutlineObject is one objective: its settings, and what it holds by id.
type OutlineObject struct {
	ID          string          `json:"id"`
	Slug        string          `json:"slug"`
	Title       string          `json:"title"`
	Description string          `json:"description,omitempty"`
	Draft       bool            `json:"draft,omitempty"`
	PassThrough bool            `json:"pass_through,omitempty"`
	Secret      bool            `json:"secret,omitempty"`
	Depends     DependsField    `json:"depends,omitempty"`
	Routing     RouteStrategy   `json:"routing,omitempty"`
	ChildrenMin *int            `json:"children_min,omitempty"`
	ChildrenMax *int            `json:"children_max,omitempty"`
	MaxNext     int             `json:"max_next,omitempty"`
	FinishLabel string          `json:"finish_label,omitempty"`
	Proof       []OutlineBlock  `json:"proof,omitempty"`
	Reveal      []OutlineBlock  `json:"reveal,omitempty"`
	Children    []OutlineObject `json:"children,omitempty"`
}

// OutlineBlock is a block by type and id, with the start of what it says.
type OutlineBlock struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Text   string `json:"text,omitempty"`
	Points any    `json:"points,omitempty"`
}

// NewOutline outlines a document. The start and finish pages are kept whole, as
// they have no objective to read them through.
func NewOutline(doc *GameDoc) *Outline {
	return &Outline{
		ID: doc.ID, Name: doc.Name, Settings: doc.Settings, Start: doc.Start, Finish: doc.Finish,
		Structure: outlineObjective(&doc.Structure),
	}
}

func outlineObjective(obj *ObjectiveDoc) OutlineObject {
	node := OutlineObject{
		ID: obj.ID, Slug: obj.Slug, Title: obj.Title, Description: excerpt(obj.description()),
		Draft: obj.IsDraft(), PassThrough: obj.IsPassThrough(), Secret: obj.IsSecret(), Depends: obj.Depends,
		Routing: obj.Routing, ChildrenMin: obj.ChildrenMin, ChildrenMax: obj.ChildrenMax,
		MaxNext: obj.MaxNext, FinishLabel: obj.FinishLabel,
		Proof: outlineBlocks(obj.Proof.Blocks), Reveal: outlineBlocks(obj.Reveal.Blocks),
	}
	for i := range obj.Children {
		node.Children = append(node.Children, outlineObjective(&obj.Children[i]))
	}
	return node
}

func outlineBlocks(list []BlockDoc) []OutlineBlock {
	var out []OutlineBlock
	for _, block := range list {
		kind, _ := block["type"].(string)
		id, _ := block["id"].(string)
		out = append(out, OutlineBlock{Type: kind, ID: id, Text: blockText(block), Points: block["points"]})
	}
	return out
}

func (o *ObjectiveDoc) description() string {
	if o.Description == nil {
		return ""
	}
	return *o.Description
}

const outlineText = 80

// blockText is what tells a block from others of its type: the first of these
// fields it has, which no block type uses for its answer.
func blockText(block BlockDoc) string {
	for _, field := range []string{
		"content", "question", "prompt", "title", "clue", "text", "caption", FieldDescription, "url",
	} {
		if text, _ := block[field].(string); strings.TrimSpace(text) != "" {
			return excerpt(text)
		}
	}
	return ""
}

func excerpt(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= outlineText {
		return string(runes)
	}
	return string(runes[:outlineText]) + "…"
}

// ObjectiveView is one objective in full, with what surrounds it named only.
type ObjectiveView struct {
	Objective ObjectiveDoc `json:"objective"`
	// Parent is empty for the root.
	Parent   string         `json:"parent,omitempty"`
	Children []ObjectiveRef `json:"children"`
}

// ObjectiveRef names an objective.
type ObjectiveRef struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

// ViewObjective finds an objective by id or slug, or returns nil.
func ViewObjective(doc *GameDoc, ref string) *ObjectiveView {
	place, ok := locateObjective(doc, ref)
	if !ok {
		return nil
	}
	view := &ObjectiveView{Objective: *place.node, Children: []ObjectiveRef{}}
	for _, child := range place.node.Children {
		view.Children = append(view.Children, ObjectiveRef{ID: child.ID, Slug: child.Slug, Title: child.Title})
	}
	view.Objective.Children = nil
	if parent := parentOfObjective(doc, place.node.ID); parent != nil {
		view.Parent = parent.ID
	}
	return view
}
