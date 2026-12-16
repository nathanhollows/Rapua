package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The operations an Edit can make.
const (
	EditSet    = "set"
	EditAdd    = "add"
	EditRemove = "remove"
	EditMove   = "move"
)

const (
	fieldTarget     = "target"
	fieldList       = "list"
	fieldInto       = "into"
	fieldBefore     = "before"
	fieldAfter      = "after"
	fieldObjectives = "objectives"
	fieldBlocks     = "blocks"
)

const (
	pageStart  = "start"
	pageFinish = "finish"
	listProof  = "proof"
	listReveal = "reveal"
)

// Edit is one change to part of a document. Edits are made in order, so a later
// one can name an objective an earlier one added, by its slug.
type Edit struct {
	Op         string           `json:"op"                   jsonschema:"set, add, remove or move"`
	Target     string           `json:"target,omitempty"     jsonschema:"set, remove, move: an objective's id or slug, or a block's id. Leave out to set the game's own name and settings"`
	Fields     map[string]any   `json:"fields,omitempty"     jsonschema:"set: only the fields to change, named as in the spec. null clears one. A list is replaced whole, so keep the ids of its items"`
	Objective  map[string]any   `json:"objective,omitempty"  jsonschema:"add: a new objective, with any blocks and children it has, and no ids"`
	Block      map[string]any   `json:"block,omitempty"      jsonschema:"add: a new block, with its type and no id"`
	Objectives []map[string]any `json:"objectives,omitempty" jsonschema:"add: several new objectives, placed together in this order"`
	Blocks     []map[string]any `json:"blocks,omitempty"     jsonschema:"add: several new blocks, placed together in this order"`
	Into       string           `json:"into,omitempty"       jsonschema:"add, move: the objective to put it last in, by id or slug. For a block, start or finish means that page"`
	List       string           `json:"list,omitempty"       jsonschema:"add, move: with into, which of the objective's lists a block goes in: proof or reveal"`
	Before     string           `json:"before,omitempty"     jsonschema:"add, move: put it just before this objective or block, instead of using into"`
	After      string           `json:"after,omitempty"      jsonschema:"add, move: put it just after this objective or block, instead of using into"`
}

// EditError says which edit could not be made, and why.
type EditError struct {
	Index int
	Err   error
}

func (e *EditError) Error() string { return fmt.Sprintf("edits[%d]: %s", e.Index, e.Err) }

func (e *EditError) Unwrap() error { return e.Err }

// ApplyEdits changes doc in place. It stops at the first edit that cannot be
// made, leaving doc part changed, so the caller passes a copy.
func ApplyEdits(doc *GameDoc, edits []Edit) error {
	for i := range edits {
		if err := applyEdit(doc, &edits[i]); err != nil {
			return &EditError{Index: i, Err: err}
		}
	}
	return nil
}

func applyEdit(doc *GameDoc, edit *Edit) error {
	if err := edit.checkShape(); err != nil {
		return err
	}
	switch edit.Op {
	case EditSet:
		return applySet(doc, edit)
	case EditAdd:
		return applyAdd(doc, edit)
	case EditRemove:
		return applyRemove(doc, edit.Target)
	default:
		return applyMove(doc, edit)
	}
}

// checkShape refuses a field the operation does not use: ignoring it would do
// something other than what was meant.
func (e *Edit) checkShape() error {
	var allowed []string
	switch e.Op {
	case EditSet:
		allowed = []string{fieldTarget, "fields"}
	case EditAdd:
		allowed = []string{
			"objective",
			"block",
			fieldObjectives,
			fieldBlocks,
			fieldInto,
			fieldList,
			fieldBefore,
			fieldAfter,
		}
	case EditRemove:
		allowed = []string{fieldTarget}
	case EditMove:
		allowed = []string{fieldTarget, fieldInto, fieldList, fieldBefore, fieldAfter}
	default:
		return fmt.Errorf("op %q is not one of set, add, remove or move", e.Op)
	}
	for _, field := range []struct {
		name string
		used bool
	}{
		{fieldTarget, e.Target != ""}, {"fields", e.Fields != nil}, {"objective", e.Objective != nil},
		{"block", e.Block != nil}, {fieldObjectives, e.Objectives != nil}, {fieldBlocks, e.Blocks != nil},
		{fieldInto, e.Into != ""}, {fieldList, e.List != ""},
		{fieldBefore, e.Before != ""}, {fieldAfter, e.After != ""},
	} {
		if field.used && !slices.Contains(allowed, field.name) {
			return fmt.Errorf("%s does not use %q", e.Op, field.name)
		}
	}
	switch {
	case e.Op == EditSet && len(e.Fields) == 0:
		return errors.New("set needs the fields to change")
	case (e.Op == EditRemove || e.Op == EditMove) && e.Target == "":
		return fmt.Errorf("%s needs a target", e.Op)
	case e.Op == EditAdd && e.additions() != 1:
		return errors.New("add needs one of objective, block, objectives or blocks")
	case e.Objectives != nil && len(e.Objectives) == 0, e.Blocks != nil && len(e.Blocks) == 0:
		return errors.New("the list of things to add is empty")
	case e.Op == EditAdd || e.Op == EditMove:
		return e.checkPlace()
	}
	return nil
}

func (e *Edit) additions() int {
	given := 0
	for _, used := range []bool{e.Objective != nil, e.Block != nil, e.Objectives != nil, e.Blocks != nil} {
		if used {
			given++
		}
	}
	return given
}

func (e *Edit) checkPlace() error {
	given := 0
	for _, place := range []string{e.Into, e.Before, e.After} {
		if place != "" {
			given++
		}
	}
	if given != 1 {
		return errors.New("say where it goes with one of into, before or after")
	}
	if e.List != "" && e.Into == "" {
		return errors.New("list is only used with into: before and after already say which list")
	}
	return nil
}

// objectivePlace is an objective and the list it sits in. The root has no list.
type objectivePlace struct {
	siblings *[]ObjectiveDoc
	index    int
	node     *ObjectiveDoc
}

// locateObjective prefers an id, as a slug could be renamed to look like one.
func locateObjective(doc *GameDoc, ref string) (objectivePlace, bool) {
	for _, matches := range []func(*ObjectiveDoc) bool{
		func(obj *ObjectiveDoc) bool { return obj.ID != "" && obj.ID == ref },
		func(obj *ObjectiveDoc) bool { return obj.Slug != "" && obj.Slug == ref },
	} {
		if matches(&doc.Structure) {
			return objectivePlace{node: &doc.Structure}, true
		}
		if place, ok := locateChild(&doc.Structure, matches); ok {
			return place, true
		}
	}
	return objectivePlace{}, false
}

func locateChild(parent *ObjectiveDoc, matches func(*ObjectiveDoc) bool) (objectivePlace, bool) {
	for i := range parent.Children {
		child := &parent.Children[i]
		if matches(child) {
			return objectivePlace{siblings: &parent.Children, index: i, node: child}, true
		}
		if place, ok := locateChild(child, matches); ok {
			return place, true
		}
	}
	return objectivePlace{}, false
}

type blockPlace struct {
	list  *[]BlockDoc
	index int
}

func locateBlock(doc *GameDoc, id string) (blockPlace, bool) {
	var found blockPlace
	look := func(list *[]BlockDoc) bool {
		for i, block := range *list {
			if stored, _ := block["id"].(string); stored != "" && stored == id {
				found = blockPlace{list: list, index: i}
				return true
			}
		}
		return false
	}
	var walk func(obj *ObjectiveDoc) bool
	walk = func(obj *ObjectiveDoc) bool {
		if look(&obj.Proof.Blocks) || look(&obj.Reveal.Blocks) {
			return true
		}
		for i := range obj.Children {
			if walk(&obj.Children[i]) {
				return true
			}
		}
		return false
	}
	ok := look(&doc.Start) || look(&doc.Finish) || walk(&doc.Structure)
	return found, ok
}

func noObjective(ref string) error { return fmt.Errorf("no objective has the id or slug %q", ref) }

func noBlock(id string) error { return fmt.Errorf("no block has the id %q", id) }

func noTarget(ref string) error {
	return fmt.Errorf("no objective has the id or slug %q, and no block has that id", ref)
}

func applySet(doc *GameDoc, edit *Edit) error {
	if edit.Target == "" {
		return setGame(doc, edit.Fields)
	}
	if place, ok := locateObjective(doc, edit.Target); ok {
		return setObjective(place.node, edit.Fields)
	}
	if place, ok := locateBlock(doc, edit.Target); ok {
		return setBlock((*place.list)[place.index], edit.Fields)
	}
	return noTarget(edit.Target)
}

func setGame(doc *GameDoc, fields map[string]any) error {
	for name := range fields {
		if name != "name" && name != "settings" {
			return fmt.Errorf("the game has no %q to set: it takes name and settings", name)
		}
	}
	if value, ok := fields["name"]; ok {
		name, isText := value.(string)
		if !isText {
			return errors.New("name must be text")
		}
		doc.Name = name
	}
	value, ok := fields["settings"]
	if !ok {
		return nil
	}
	changed, isObject := value.(map[string]any)
	if !isObject {
		return errors.New("settings must be an object")
	}
	merged, err := merge(doc.Settings, changed, knownSettingsDocFields, nil)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	doc.Settings = merged
	return nil
}

// setObjective changes an objective's own fields. Its blocks and children have
// ids of their own, and replacing them in bulk is how progress gets lost.
func setObjective(obj *ObjectiveDoc, fields map[string]any) error {
	settable := map[string]bool{}
	for name := range knownObjectiveDocFields {
		settable[name] = true
	}
	for name, instead := range map[string]string{
		"id": "an id never changes", "children": "add, move or remove objectives instead",
		listProof: "add, set, move or remove its blocks instead", listReveal: "add, set, move or remove its blocks instead",
	} {
		if _, ok := fields[name]; ok {
			return fmt.Errorf("%s cannot be set on an objective: %s", name, instead)
		}
		delete(settable, name)
	}
	own := *obj
	own.Proof, own.Reveal, own.Children = ObjectiveContextDoc{}, ObjectiveContextDoc{}, nil
	// Left out, these four mean "keep what is stored", so clearing one has to say so.
	merged, err := merge(own, fields, settable, map[string]any{
		"description": "", "draft": false, "pass_through": false, "secret": false,
	})
	if err != nil {
		return err
	}
	// Lint passes over routing until there are children for it to order.
	if _, ok := fields["routing"]; ok {
		switch merged.Routing {
		case "", RouteStrategyOrdered, RouteStrategyFreeRoam, RouteStrategyRandomised:
		default:
			return fmt.Errorf("routing %q is not one of %s, %s or %s", string(merged.Routing),
				string(RouteStrategyOrdered), string(RouteStrategyFreeRoam), string(RouteStrategyRandomised))
		}
	}
	merged.Proof, merged.Reveal, merged.Children = obj.Proof, obj.Reveal, obj.Children
	*obj = merged
	return nil
}

// setBlock leaves unknown fields to lint, which knows what each type takes.
func setBlock(block BlockDoc, fields map[string]any) error {
	if _, ok := fields["id"]; ok {
		return errors.New("id cannot be set on a block: an id never changes")
	}
	for name, value := range fields {
		if value == nil {
			delete(block, name)
			continue
		}
		block[name] = value
	}
	return nil
}

// merge lays fields over value through its JSON, so names and types are the
// document's own. A null clears a field to cleared, or to its absence.
func merge[T any](value T, fields map[string]any, known map[string]bool, cleared map[string]any) (T, error) {
	var none T
	raw, err := json.Marshal(value)
	if err != nil {
		return none, err
	}
	whole := map[string]any{}
	if err = json.Unmarshal(raw, &whole); err != nil {
		return none, err
	}
	for name, field := range fields {
		if !known[name] {
			return none, fmt.Errorf("there is no field %q here", name)
		}
		if field == nil {
			if empty, ok := cleared[name]; ok {
				whole[name] = empty
			} else {
				delete(whole, name)
			}
			continue
		}
		whole[name] = field
	}
	if raw, err = json.Marshal(whole); err != nil {
		return none, err
	}
	var merged T
	if err = json.Unmarshal(raw, &merged); err != nil {
		return none, wrongType(err)
	}
	return merged, nil
}

func wrongType(err error) error {
	var typed *json.UnmarshalTypeError
	if errors.As(err, &typed) {
		return fmt.Errorf("%s cannot be a %s", typed.Field, typed.Value)
	}
	return err
}

func applyAdd(doc *GameDoc, edit *Edit) error {
	switch {
	case edit.Block != nil:
		return addBlock(doc, edit, edit.Block)
	case edit.Objective != nil:
		return addObjective(doc, edit, edit.Objective)
	case edit.Blocks != nil:
		return addEach(doc, edit, fieldBlocks, edit.Blocks, addBlock)
	}
	return addEach(doc, edit, fieldObjectives, edit.Objectives, addObjective)
}

// addEach keeps the list's order. After puts each one directly behind the same
// neighbour, so those go in last first.
func addEach(
	doc *GameDoc, edit *Edit, field string, items []map[string]any,
	add func(*GameDoc, *Edit, map[string]any) error,
) error {
	for i := range items {
		at := i
		if edit.After != "" {
			at = len(items) - 1 - i
		}
		if err := add(doc, edit, items[at]); err != nil {
			return fmt.Errorf("%s[%d]: %w", field, at, err)
		}
	}
	return nil
}

func addBlock(doc *GameDoc, edit *Edit, fields map[string]any) error {
	if _, ok := fields["id"]; ok {
		return errNewHasID
	}
	// Copied, as a later edit may set fields on the same list.
	return placeBlock(doc, edit, maps.Clone(BlockDoc(fields)))
}

func addObjective(doc *GameDoc, edit *Edit, fields map[string]any) error {
	var unknown []LintDiag
	checkUnknownObjective("objective", fields, &unknown)
	if len(unknown) > 0 {
		paths := make([]string, len(unknown))
		for i, diag := range unknown {
			paths[i] = diag.Path
		}
		slices.Sort(paths)
		return fmt.Errorf("unknown fields: %s", strings.Join(paths, ", "))
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var obj ObjectiveDoc
	if err = json.Unmarshal(raw, &obj); err != nil {
		return wrongType(err)
	}
	if hasIDs(&obj) {
		return errNewHasID
	}
	return placeObjective(doc, edit, obj)
}

var errNewHasID = errors.New("leave ids off what is added; to bring in something the game already has, move it")

func hasIDs(obj *ObjectiveDoc) bool {
	if obj.ID != "" {
		return true
	}
	for _, block := range slices.Concat(obj.Proof.Blocks, obj.Reveal.Blocks) {
		if _, ok := block["id"]; ok {
			return true
		}
	}
	return slices.ContainsFunc(obj.Children, func(child ObjectiveDoc) bool { return hasIDs(&child) })
}

func applyRemove(doc *GameDoc, target string) error {
	if place, ok := locateObjective(doc, target); ok {
		if place.siblings == nil {
			return errRootStays
		}
		*place.siblings = slices.Delete(*place.siblings, place.index, place.index+1)
		return nil
	}
	if place, ok := locateBlock(doc, target); ok {
		*place.list = slices.Delete(*place.list, place.index, place.index+1)
		return nil
	}
	return noTarget(target)
}

var errRootStays = errors.New("the root holds the whole game, so it cannot be moved or removed")

var errBesideItself = errors.New("it cannot be placed next to itself")

func applyMove(doc *GameDoc, edit *Edit) error {
	if place, ok := locateObjective(doc, edit.Target); ok {
		return moveObjective(doc, edit, place)
	}
	place, ok := locateBlock(doc, edit.Target)
	if !ok {
		return noTarget(edit.Target)
	}
	if edit.Target == edit.Before || edit.Target == edit.After {
		return errBesideItself
	}
	block := (*place.list)[place.index]
	*place.list = slices.Delete(*place.list, place.index, place.index+1)
	return placeBlock(doc, edit, block)
}

func moveObjective(doc *GameDoc, edit *Edit, place objectivePlace) error {
	if place.siblings == nil {
		return errRootStays
	}
	beside := edit.Into + edit.Before + edit.After
	destination, exists := locateObjective(doc, beside)
	if !exists {
		return noObjective(beside)
	}
	if edit.Into == "" && destination.node == place.node {
		return errBesideItself
	}
	obj := *place.node
	*place.siblings = slices.Delete(*place.siblings, place.index, place.index+1)
	// The place existed a moment ago, so it left with the objective.
	if _, remains := locateObjective(doc, beside); !remains {
		return errors.New("an objective cannot be moved inside itself")
	}
	return placeObjective(doc, edit, obj)
}

func placeObjective(doc *GameDoc, edit *Edit, obj ObjectiveDoc) error {
	if edit.List != "" {
		return errors.New("list is only for blocks")
	}
	if edit.Into != "" {
		place, ok := locateObjective(doc, edit.Into)
		if !ok {
			return noObjective(edit.Into)
		}
		place.node.Children = append(place.node.Children, obj)
		return nil
	}
	beside := edit.Before + edit.After
	place, ok := locateObjective(doc, beside)
	if !ok {
		return noObjective(beside)
	}
	if place.siblings == nil {
		return errors.New("nothing goes beside the root; put it into the root instead")
	}
	index := place.index
	if edit.After != "" {
		index++
	}
	*place.siblings = slices.Insert(*place.siblings, index, obj)
	return nil
}

func placeBlock(doc *GameDoc, edit *Edit, block BlockDoc) error {
	if edit.Into == "" {
		beside := edit.Before + edit.After
		place, ok := locateBlock(doc, beside)
		if !ok {
			return noBlock(beside)
		}
		index := place.index
		if edit.After != "" {
			index++
		}
		*place.list = slices.Insert(*place.list, index, block)
		return nil
	}
	list, err := listToFill(doc, edit.Into, edit.List)
	if err != nil {
		return err
	}
	*list = append(*list, block)
	return nil
}

// listToFill reads start and finish as the pages unless a list is named, since
// an objective may use either as its slug, and the root usually does.
func listToFill(doc *GameDoc, into, list string) (*[]BlockDoc, error) {
	if list == "" {
		switch into {
		case pageStart:
			return &doc.Start, nil
		case pageFinish:
			return &doc.Finish, nil
		}
	}
	place, ok := locateObjective(doc, into)
	if !ok {
		return nil, noObjective(into)
	}
	switch list {
	case listProof:
		return &place.node.Proof.Blocks, nil
	case listReveal:
		return &place.node.Reveal.Blocks, nil
	}
	return nil, errors.New("say which list the block goes in: proof or reveal")
}
