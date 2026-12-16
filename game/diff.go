package game

import (
	"encoding/json"
	"reflect"
	"sort"
)

type ChangeKind string

const (
	ChangeSetting           ChangeKind = "setting"
	ChangeField             ChangeKind = "field"
	ChangeObjectiveAdded    ChangeKind = "objective_added"
	ChangeObjectiveRemoved  ChangeKind = "objective_removed"
	ChangeObjectiveMoved    ChangeKind = "objective_moved"
	ChangeSiblingsReordered ChangeKind = "siblings_reordered"
	ChangeBlockAdded        ChangeKind = "block_added"
	ChangeBlockRemoved      ChangeKind = "block_removed"
	ChangeBlockField        ChangeKind = "block_field"
	ChangeBlocksReordered   ChangeKind = "blocks_reordered"
)

const (
	SettingName             = "name"
	SettingEnablePoints     = "enable_points"
	SettingShowLeaderboard  = "show_leaderboard"
	SettingProgressFeedback = "progress_feedback"
)

const (
	FieldTitle       = "title"
	FieldSlug        = "slug"
	FieldDescription = "description"
	FieldDraft       = "draft"
	FieldPassThrough = "pass_through"
	FieldSecret      = "secret"
	FieldDepends     = "depends"
	FieldRouting     = "routing"
	FieldChildrenMin = "children_min"
	FieldChildrenMax = "children_max"
	FieldMaxNext     = "max_next"
	FieldFinishLabel = "finish_label"
)

// Change carries titles as well as ids so a deleted objective can still be named.
//
// It is stored as JSON, so Before and After read back as float64 and []any:
// readers must not assume the original Go types.
type Change struct {
	Kind ChangeKind `json:"kind"`
	// Unit is empty for the quest itself.
	Unit      string `json:"unit,omitempty"`
	UnitTitle string `json:"unit_title,omitempty"`

	Field  string `json:"field,omitempty"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`

	Context   BlockContext `json:"context,omitempty"`
	BlockID   string       `json:"block_id,omitempty"`
	BlockType string       `json:"block_type,omitempty"`

	FromParent      string `json:"from_parent,omitempty"`
	FromParentTitle string `json:"from_parent_title,omitempty"`
	// FromIndex is a pointer because zero is a real position and some entries have none.
	FromIndex     *int   `json:"from_index,omitempty"`
	ToParent      string `json:"to_parent,omitempty"`
	ToParentTitle string `json:"to_parent_title,omitempty"`
	// ToIndex lets a round trip that ended somewhere else be told from no move at all.
	ToIndex *int `json:"to_index,omitempty"`

	Inside int `json:"inside,omitempty"`

	// Edited marks a block whose content changed as it moved, which has no field
	// changes of its own.
	Edited bool `json:"edited,omitempty"`

	// Snapshot is the only record of removed content.
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
}

type objectiveNode struct {
	doc    *ObjectiveDoc
	parent string
}

type blockRef struct {
	doc   BlockDoc
	owner string
	ctx   BlockContext
}

type blockList struct {
	owner string
	ctx   BlockContext
	ids   []string
}

type docIndex struct {
	rootID     string
	nodes      map[string]*objectiveNode
	order      []string
	blocks     map[string]blockRef
	blockLists []blockList
	children   map[string][]string
}

func indexDoc(doc *GameDoc) *docIndex {
	idx := &docIndex{
		rootID:   doc.Structure.ID,
		nodes:    map[string]*objectiveNode{},
		blocks:   map[string]blockRef{},
		children: map[string][]string{},
	}
	idx.addBlocks("", ContextStart, doc.Start)
	idx.addBlocks("", ContextFinish, doc.Finish)
	idx.walk(&doc.Structure, "")
	return idx
}

// unit files the root's changes under the quest.
func (idx *docIndex) unit(id string) string {
	if id == idx.rootID {
		return ""
	}
	return id
}

func (idx *docIndex) blockPosition(id string) *int {
	ref, ok := idx.blocks[id]
	if !ok {
		return nil
	}
	for _, list := range idx.blockLists {
		if list.owner != ref.owner || list.ctx != ref.ctx {
			continue
		}
		for i, blockID := range list.ids {
			if blockID == id {
				return &i
			}
		}
	}
	return nil
}

func (idx *docIndex) position(id string) *int {
	node := idx.nodes[id]
	if node == nil {
		return nil
	}
	for i, sibling := range idx.children[node.parent] {
		if sibling == id {
			return &i
		}
	}
	return nil
}

func (idx *docIndex) title(id string) string {
	if id == idx.rootID {
		return ""
	}
	if node, ok := idx.nodes[id]; ok {
		return node.doc.Title
	}
	return ""
}

func (idx *docIndex) walk(obj *ObjectiveDoc, parent string) {
	if obj.ID != "" {
		idx.nodes[obj.ID] = &objectiveNode{doc: obj, parent: parent}
		idx.order = append(idx.order, obj.ID)
		if parent != "" {
			idx.children[parent] = append(idx.children[parent], obj.ID)
		}
		owner := obj.ID
		if owner == idx.rootID {
			owner = ""
		}
		idx.addBlocks(owner, ContextObjectiveProof, obj.Proof.Blocks)
		idx.addBlocks(owner, ContextObjectiveReveal, obj.Reveal.Blocks)
	}
	for i := range obj.Children {
		idx.walk(&obj.Children[i], obj.ID)
	}
}

func (idx *docIndex) addBlocks(owner string, ctx BlockContext, docs []BlockDoc) {
	list := blockList{owner: owner, ctx: ctx}
	for _, doc := range docs {
		id, _ := doc["id"].(string)
		// Only hand-made documents lack block ids, and those cannot be matched.
		if id == "" {
			continue
		}
		idx.blocks[id] = blockRef{doc: doc, owner: owner, ctx: ctx}
		list.ids = append(list.ids, id)
	}
	idx.blockLists = append(idx.blockLists, list)
}

// Diff matches by id, so a rename is not a delete plus an add. Its order is deterministic.
func Diff(before, after *GameDoc) []Change {
	if before == nil || after == nil {
		return nil
	}
	oldIdx, newIdx := indexDoc(before), indexDoc(after)

	var changes []Change
	changes = append(changes, diffSettings(before, after)...)
	changes = append(changes, diffObjectives(oldIdx, newIdx)...)
	changes = append(changes, diffBlocks(oldIdx, newIdx)...)
	return changes
}

func diffSettings(before, after *GameDoc) []Change {
	var changes []Change
	if before.Name != after.Name {
		changes = append(changes, Change{
			Kind: ChangeSetting, Field: SettingName, Before: before.Name, After: after.Name,
		})
	}
	if before.Settings.EnablePoints != after.Settings.EnablePoints {
		changes = append(changes, Change{
			Kind: ChangeSetting, Field: SettingEnablePoints,
			Before: before.Settings.EnablePoints, After: after.Settings.EnablePoints,
		})
	}
	if before.Settings.ShowLeaderboard != after.Settings.ShowLeaderboard {
		changes = append(changes, Change{
			Kind: ChangeSetting, Field: SettingShowLeaderboard,
			Before: before.Settings.ShowLeaderboard, After: after.Settings.ShowLeaderboard,
		})
	}
	if before.Settings.ProgressFeedback != after.Settings.ProgressFeedback {
		changes = append(changes, Change{
			Kind: ChangeSetting, Field: SettingProgressFeedback,
			Before: before.Settings.ProgressFeedback, After: after.Settings.ProgressFeedback,
		})
	}
	return changes
}

func diffObjectives(oldIdx, newIdx *docIndex) []Change {
	var changes []Change

	for _, id := range newIdx.order {
		oldNode, kept := oldIdx.nodes[id]
		if !kept {
			continue
		}
		newNode := newIdx.nodes[id]
		changes = append(changes, diffObjectiveFields(newIdx, id, oldNode.doc, newNode.doc)...)
		if oldNode.parent != newNode.parent && id != newIdx.rootID {
			changes = append(changes, Change{
				Kind: ChangeObjectiveMoved, Unit: id, UnitTitle: newNode.doc.Title,
				FromParent: oldIdx.unit(oldNode.parent), FromParentTitle: oldIdx.title(oldNode.parent),
				FromIndex: oldIdx.position(id),
				ToParent:  newIdx.unit(newNode.parent), ToParentTitle: newIdx.title(newNode.parent),
				ToIndex: newIdx.position(id),
			})
		}
	}

	changes = append(changes, diffSiblings(oldIdx, newIdx)...)
	changes = append(changes, diffAdded(oldIdx, newIdx)...)
	changes = append(changes, diffRemoved(oldIdx, newIdx)...)
	return changes
}

// objectiveFields treats absent and empty alike: the distinction only instructs
// an import, it is not an edit.
func objectiveFields(obj *ObjectiveDoc) []struct {
	name  string
	value any
} {
	description := ""
	if obj.Description != nil {
		description = *obj.Description
	}
	depends := []string{}
	if len(obj.Depends) > 0 {
		depends = append(depends, obj.Depends...)
	}
	return []struct {
		name  string
		value any
	}{
		{FieldTitle, obj.Title},
		{FieldSlug, obj.Slug},
		{FieldDescription, description},
		{FieldDraft, obj.IsDraft()},
		{FieldPassThrough, obj.IsPassThrough()},
		{FieldSecret, obj.IsSecret()},
		{FieldDepends, depends},
		{FieldRouting, string(obj.Routing)},
		{FieldChildrenMin, optionalInt(obj.ChildrenMin)},
		{FieldChildrenMax, optionalInt(obj.ChildrenMax)},
		{FieldMaxNext, obj.MaxNext},
		{FieldFinishLabel, obj.FinishLabel},
	}
}

// optionalInt keeps nil because an omitted bound and zero mean different things.
func optionalInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func diffObjectiveFields(idx *docIndex, id string, before, after *ObjectiveDoc) []Change {
	var changes []Change
	oldFields, newFields := objectiveFields(before), objectiveFields(after)
	for i := range newFields {
		if reflect.DeepEqual(oldFields[i].value, newFields[i].value) {
			continue
		}
		changes = append(changes, Change{
			Kind: ChangeField, Unit: idx.unit(id), UnitTitle: after.Title,
			Field: newFields[i].name, Before: oldFields[i].value, After: newFields[i].value,
		})
	}
	return changes
}

// diffSiblings compares only children present on both sides, so an add or move
// is not also reported as a reorder.
func diffSiblings(oldIdx, newIdx *docIndex) []Change {
	var changes []Change
	parents := make([]string, 0, len(newIdx.children))
	for parent := range newIdx.children {
		parents = append(parents, parent)
	}
	sort.Strings(parents)

	for _, parent := range parents {
		before, after := keptTogether(
			oldIdx.children[parent], newIdx.children[parent],
			func(id string) bool { return oldIdx.nodes[id] != nil && oldIdx.nodes[id].parent == parent },
			func(id string) bool { return newIdx.nodes[id] != nil && newIdx.nodes[id].parent == parent },
		)
		if reflect.DeepEqual(before, after) {
			continue
		}
		changes = append(changes, Change{
			Kind: ChangeSiblingsReordered, Unit: newIdx.unit(parent), UnitTitle: newIdx.title(parent),
			Before: before, After: after,
		})
	}
	return changes
}

func keptTogether(before, after []string, stillBefore, stillAfter func(string) bool) ([]string, []string) {
	inAfter := map[string]bool{}
	for _, id := range after {
		if stillAfter(id) {
			inAfter[id] = true
		}
	}
	inBefore := map[string]bool{}
	for _, id := range before {
		if stillBefore(id) {
			inBefore[id] = true
		}
	}
	kept := []string{}
	for _, id := range before {
		if inBefore[id] && inAfter[id] {
			kept = append(kept, id)
		}
	}
	reordered := []string{}
	for _, id := range after {
		if inBefore[id] && inAfter[id] {
			reordered = append(reordered, id)
		}
	}
	return kept, reordered
}

// topOfSubtrees lets an added or removed subtree be reported once.
func topOfSubtrees(
	order []string, in map[string]bool, parentOf func(string) string,
) ([]string, map[string]int) {
	var tops []string
	inside := map[string]int{}
	topOf := func(id string) string {
		for {
			parent := parentOf(id)
			if !in[parent] {
				return id
			}
			id = parent
		}
	}
	for _, id := range order {
		if !in[id] {
			continue
		}
		top := topOf(id)
		if top == id {
			tops = append(tops, id)
		} else {
			inside[top]++
		}
	}
	return tops, inside
}

func diffAdded(oldIdx, newIdx *docIndex) []Change {
	added := map[string]bool{}
	for _, id := range newIdx.order {
		if oldIdx.nodes[id] == nil {
			added[id] = true
		}
	}
	tops, inside := topOfSubtrees(newIdx.order, added, func(id string) string { return newIdx.nodes[id].parent })

	var changes []Change
	for _, id := range tops {
		node := newIdx.nodes[id]
		changes = append(changes, Change{
			Kind: ChangeObjectiveAdded, Unit: id, UnitTitle: node.doc.Title, Inside: inside[id],
			ToParent: newIdx.unit(node.parent), ToParentTitle: newIdx.title(node.parent),
		})
	}
	return changes
}

func diffRemoved(oldIdx, newIdx *docIndex) []Change {
	removed := map[string]bool{}
	for _, id := range oldIdx.order {
		if newIdx.nodes[id] == nil {
			removed[id] = true
		}
	}
	tops, inside := topOfSubtrees(oldIdx.order, removed, func(id string) string { return oldIdx.nodes[id].parent })

	var changes []Change
	for _, id := range tops {
		node := oldIdx.nodes[id]
		changes = append(changes, Change{
			Kind: ChangeObjectiveRemoved, Unit: id, UnitTitle: node.doc.Title, Inside: inside[id],
			FromParent: oldIdx.unit(node.parent), FromParentTitle: oldIdx.title(node.parent),
			FromIndex: oldIdx.position(id), Snapshot: snapshotOf(node.doc),
		})
	}
	return changes
}

// snapshotOf drops marshal errors: Revert reports a missing snapshot.
func snapshotOf(value any) json.RawMessage {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return raw
}

// ownerPresent excludes blocks already covered by their objective being added or removed.
func ownerPresent(oldIdx, newIdx *docIndex, owner string) bool {
	if owner == "" {
		return true
	}
	return oldIdx.nodes[owner] != nil && newIdx.nodes[owner] != nil
}

func diffBlocks(oldIdx, newIdx *docIndex) []Change {
	var changes []Change

	for _, list := range newIdx.blockLists {
		for _, id := range list.ids {
			ref := newIdx.blocks[id]
			oldRef, existed := oldIdx.blocks[id]
			if existed && oldRef.owner == ref.owner && oldRef.ctx == ref.ctx {
				changes = append(changes, diffBlockFields(newIdx, id, oldRef.doc, ref)...)
				continue
			}
			if ownerPresent(oldIdx, newIdx, ref.owner) {
				changes = append(changes, blockArrived(oldIdx, newIdx, id, ref))
			}
		}
	}

	for _, list := range oldIdx.blockLists {
		for _, id := range list.ids {
			ref := oldIdx.blocks[id]
			newRef, exists := newIdx.blocks[id]
			if exists && newRef.owner == ref.owner && newRef.ctx == ref.ctx {
				continue
			}
			if ownerPresent(oldIdx, newIdx, ref.owner) {
				changes = append(changes, blockLeft(oldIdx, newIdx, id, ref))
			}
		}
	}

	changes = append(changes, diffBlockOrder(oldIdx, newIdx)...)
	return changes
}

// blockArrived names the old objective only when that went too: its removal then
// covers the block's, and nothing else would say the block had moved.
func blockArrived(oldIdx, newIdx *docIndex, id string, ref blockRef) Change {
	change := blockChange(ChangeBlockAdded, newIdx, id, ref)
	old, existed := oldIdx.blocks[id]
	if !existed {
		return change
	}
	change.Edited = !reflect.DeepEqual(old.doc, ref.doc)
	if !ownerPresent(oldIdx, newIdx, old.owner) {
		change.FromParent, change.FromParentTitle = old.owner, oldIdx.title(old.owner)
	}
	return change
}

// blockLeft is blockArrived for the other end, where the new objective was added.
func blockLeft(oldIdx, newIdx *docIndex, id string, ref blockRef) Change {
	change := blockChange(ChangeBlockRemoved, oldIdx, id, ref)
	next, exists := newIdx.blocks[id]
	if !exists {
		return change
	}
	change.Edited = !reflect.DeepEqual(ref.doc, next.doc)
	if !ownerPresent(oldIdx, newIdx, next.owner) {
		change.ToParent, change.ToParentTitle = next.owner, newIdx.title(next.owner)
	}
	return change
}

func blockChange(kind ChangeKind, idx *docIndex, id string, ref blockRef) Change {
	blockType, _ := ref.doc["type"].(string)
	change := Change{
		Kind: kind, Unit: ref.owner, UnitTitle: idx.title(ref.owner),
		Context: ref.ctx, BlockID: id, BlockType: blockType,
	}
	if kind == ChangeBlockRemoved {
		change.FromIndex = idx.blockPosition(id)
		change.Snapshot = snapshotOf(ref.doc)
	}
	return change
}

func diffBlockFields(idx *docIndex, id string, before BlockDoc, ref blockRef) []Change {
	keys := map[string]bool{}
	for key := range before {
		keys[key] = true
	}
	for key := range ref.doc {
		keys[key] = true
	}
	names := make([]string, 0, len(keys))
	for key := range keys {
		// Authors cannot edit either.
		if key == "id" || key == "type" {
			continue
		}
		names = append(names, key)
	}
	sort.Strings(names)

	var changes []Change
	for _, name := range names {
		if reflect.DeepEqual(before[name], ref.doc[name]) {
			continue
		}
		change := blockChange(ChangeBlockField, idx, id, ref)
		change.Field = name
		change.Before = before[name]
		change.After = ref.doc[name]
		changes = append(changes, change)
	}
	return changes
}

func diffBlockOrder(oldIdx, newIdx *docIndex) []Change {
	oldLists := map[[2]string][]string{}
	for _, list := range oldIdx.blockLists {
		oldLists[[2]string{list.owner, string(list.ctx)}] = list.ids
	}

	var changes []Change
	for _, list := range newIdx.blockLists {
		if !ownerPresent(oldIdx, newIdx, list.owner) {
			continue
		}
		inContext := func(idx *docIndex) func(string) bool {
			return func(id string) bool {
				ref, ok := idx.blocks[id]
				return ok && ref.owner == list.owner && ref.ctx == list.ctx
			}
		}
		before, after := keptTogether(
			oldLists[[2]string{list.owner, string(list.ctx)}], list.ids,
			inContext(oldIdx), inContext(newIdx),
		)
		if reflect.DeepEqual(before, after) {
			continue
		}
		changes = append(changes, Change{
			Kind: ChangeBlocksReordered, Unit: list.owner, UnitTitle: newIdx.title(list.owner),
			Context: list.ctx, Before: before, After: after,
		})
	}
	return changes
}
