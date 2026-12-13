package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
)

var ErrNotUndoable = errors.New("this kind of change cannot be undone")

var ErrNoSnapshot = errors.New("the change did not record what it removed")

var ErrNothingToRevert = errors.New("the change names something that is no longer there")

// Undoable is false for a removal without a snapshot: there is nothing to put back.
func Undoable(changes []Change) bool {
	for i := range changes {
		switch changes[i].Kind {
		case ChangeObjectiveRemoved, ChangeBlockRemoved:
			if len(changes[i].Snapshot) == 0 {
				return false
			}
		case ChangeSetting, ChangeField, ChangeBlockField, ChangeObjectiveAdded, ChangeBlockAdded,
			ChangeObjectiveMoved, ChangeSiblingsReordered, ChangeBlocksReordered:
		}
	}
	return true
}

// plain round-trips through JSON so live and stored values compare equal.
func plain(value any) any {
	raw, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return value
	}
	return out
}

func samePlain(a, b any) bool { return reflect.DeepEqual(plain(a), plain(b)) }

func cloneDoc(doc *GameDoc) (*GameDoc, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	out := &GameDoc{}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, err
	}
	return out, nil
}

// findObjective treats the empty id as the root: changes name the quest's top level that way.
func findObjective(doc *GameDoc, id string) *ObjectiveDoc {
	if id == "" || id == doc.Structure.ID {
		return &doc.Structure
	}
	var find func(node *ObjectiveDoc) *ObjectiveDoc
	find = func(node *ObjectiveDoc) *ObjectiveDoc {
		for i := range node.Children {
			if node.Children[i].ID == id {
				return &node.Children[i]
			}
			if found := find(&node.Children[i]); found != nil {
				return found
			}
		}
		return nil
	}
	return find(&doc.Structure)
}

func parentOfObjective(doc *GameDoc, id string) *ObjectiveDoc {
	var find func(node *ObjectiveDoc) *ObjectiveDoc
	find = func(node *ObjectiveDoc) *ObjectiveDoc {
		for i := range node.Children {
			if node.Children[i].ID == id {
				return node
			}
			if found := find(&node.Children[i]); found != nil {
				return found
			}
		}
		return nil
	}
	return find(&doc.Structure)
}

func findBlock(doc *GameDoc, id string) BlockDoc {
	for _, list := range [][]BlockDoc{doc.Start, doc.Finish} {
		for _, block := range list {
			if block["id"] == id {
				return block
			}
		}
	}
	var find func(node *ObjectiveDoc) BlockDoc
	find = func(node *ObjectiveDoc) BlockDoc {
		for _, list := range [][]BlockDoc{node.Proof.Blocks, node.Reveal.Blocks} {
			for _, block := range list {
				if block["id"] == id {
					return block
				}
			}
		}
		for i := range node.Children {
			if found := find(&node.Children[i]); found != nil {
				return found
			}
		}
		return nil
	}
	return find(&doc.Structure)
}

func blocksOf(doc *GameDoc, owner string, ctx BlockContext) *[]BlockDoc {
	switch ctx {
	case ContextStart:
		return &doc.Start
	case ContextFinish:
		return &doc.Finish
	case ContextObjectiveProof:
		if node := findObjective(doc, owner); node != nil {
			return &node.Proof.Blocks
		}
	case ContextObjectiveReveal:
		if node := findObjective(doc, owner); node != nil {
			return &node.Reveal.Blocks
		}
	}
	return nil
}

func childIDs(node *ObjectiveDoc) []string {
	ids := make([]string, 0, len(node.Children))
	for i := range node.Children {
		ids = append(ids, node.Children[i].ID)
	}
	return ids
}

func blockIDs(blocks []BlockDoc) []string {
	ids := make([]string, 0, len(blocks))
	for _, block := range blocks {
		id, _ := block["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func keepOrder(order, among []string) []string {
	inAmong := map[string]bool{}
	for _, id := range among {
		inAmong[id] = true
	}
	out := []string{}
	for _, id := range order {
		if inAmong[id] {
			out = append(out, id)
		}
	}
	return out
}

// Applies guards a revert against overwriting later work.
func Applies(doc *GameDoc, changes []Change) bool {
	// A block moved between lists is a removal and an add of the same id, so the
	// removal's block is expected to be somewhere else now.
	added := map[string]bool{}
	for i := range changes {
		if changes[i].Kind == ChangeBlockAdded {
			added[changes[i].BlockID] = true
		}
	}
	for i := range changes {
		if !appliesOne(doc, &changes[i], added) {
			return false
		}
	}
	return true
}

func appliesOne(doc *GameDoc, change *Change, added map[string]bool) bool {
	switch change.Kind {
	case ChangeSetting:
		return samePlain(settingValue(doc, change.Field), change.After)
	case ChangeField:
		node := findObjective(doc, change.Unit)
		if node == nil {
			return false
		}
		for _, field := range objectiveFields(node) {
			if field.name == change.Field {
				return samePlain(field.value, change.After)
			}
		}
		return false
	case ChangeBlockField:
		block := findBlock(doc, change.BlockID)
		return block != nil && samePlain(block[change.Field], change.After)
	case ChangeObjectiveMoved:
		parent := parentOfObjective(doc, change.Unit)
		return parent != nil && unitOf(doc, parent) == change.ToParent
	case ChangeSiblingsReordered:
		node := findObjective(doc, change.Unit)
		return node != nil && slices.Equal(keepOrder(childIDs(node), anyIDs(change.After)), anyIDs(change.After))
	case ChangeBlocksReordered:
		list := blocksOf(doc, change.Unit, change.Context)
		return list != nil && slices.Equal(keepOrder(blockIDs(*list), anyIDs(change.After)), anyIDs(change.After))
	case ChangeObjectiveAdded:
		parent := parentOfObjective(doc, change.Unit)
		return parent != nil && unitOf(doc, parent) == change.ToParent
	case ChangeObjectiveRemoved:
		return findObjective(doc, change.Unit) == nil && findObjective(doc, change.FromParent) != nil
	case ChangeBlockAdded:
		list := blocksOf(doc, change.Unit, change.Context)
		return list != nil && slices.Contains(blockIDs(*list), change.BlockID)
	case ChangeBlockRemoved:
		return (findBlock(doc, change.BlockID) == nil || added[change.BlockID]) &&
			blocksOf(doc, change.Unit, change.Context) != nil
	}
	return false
}

func unitOf(doc *GameDoc, node *ObjectiveDoc) string {
	if node == &doc.Structure || node.ID == doc.Structure.ID {
		return ""
	}
	return node.ID
}

func settingValue(doc *GameDoc, field string) any {
	switch field {
	case SettingName:
		return doc.Name
	case SettingEnablePoints:
		return doc.Settings.EnablePoints
	case SettingShowLeaderboard:
		return doc.Settings.ShowLeaderboard
	case SettingProgressFeedback:
		return doc.Settings.ProgressFeedback
	}
	return nil
}

// anyIDs accepts []any because that is how ids come back from storage.
func anyIDs(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if id, ok := item.(string); ok {
				out = append(out, id)
			}
		}
		return out
	}
	return nil
}

// Revert returns a copy of the document with the changes undone. It does not
// check Applies.
//
// The changes are a set of differences, not a sequence, so they are undone in
// phases: a row moved into an added objective must leave before it is dropped,
// and a row moved out of a deleted one must wait for it to return.
func Revert(doc *GameDoc, changes []Change) (*GameDoc, error) {
	reverted, err := cloneDoc(doc)
	if err != nil {
		return nil, fmt.Errorf("copying the document: %w", err)
	}
	r := &reversal{doc: reverted}

	// Last first, as a later change was made on top of an earlier one.
	phases := []func(*Change) error{
		r.values, r.orders, r.detach, r.dropAdded, r.collectRemoved,
	}
	for _, phase := range phases {
		for i := len(changes) - 1; i >= 0; i-- {
			if err := phase(&changes[i]); err != nil {
				return nil, err
			}
		}
	}
	if err := r.restore(); err != nil {
		return nil, err
	}
	return reverted, nil
}

type reversal struct {
	doc *GameDoc

	// Returns wait until all removals are done, so recorded indexes still hold.
	objectives []returning
	blocks     []returningBlock
	// leaving stops a restored subtree bringing back a second copy of a moved row.
	leaving map[string]bool
}

type returning struct {
	parent string
	index  *int
	node   *ObjectiveDoc
}

type returningBlock struct {
	owner string
	ctx   BlockContext
	index *int
	block BlockDoc
}

func (r *reversal) values(change *Change) error {
	switch change.Kind {
	case ChangeSetting:
		return revertSetting(r.doc, change)
	case ChangeField:
		node := findObjective(r.doc, change.Unit)
		if node == nil {
			return fmt.Errorf("%w: objective %q", ErrNothingToRevert, change.Unit)
		}
		return setObjectiveField(node, change.Field, change.Before)
	case ChangeBlockField:
		block := findBlock(r.doc, change.BlockID)
		if block == nil {
			return fmt.Errorf("%w: block %q", ErrNothingToRevert, change.BlockID)
		}
		if change.Before == nil {
			delete(block, change.Field)
		} else {
			block[change.Field] = change.Before
		}
	case ChangeObjectiveAdded, ChangeObjectiveRemoved, ChangeObjectiveMoved,
		ChangeSiblingsReordered, ChangeBlockAdded, ChangeBlockRemoved, ChangeBlocksReordered:
	}
	return nil
}

// orders sends unnamed rows to the end, where removing them leaves the rest undisturbed.
func (r *reversal) orders(change *Change) error {
	switch change.Kind {
	case ChangeSiblingsReordered:
		node := findObjective(r.doc, change.Unit)
		if node == nil {
			return fmt.Errorf("%w: objective %q", ErrNothingToRevert, change.Unit)
		}
		reorderChildren(node, anyIDs(change.Before))
	case ChangeBlocksReordered:
		list := blocksOf(r.doc, change.Unit, change.Context)
		if list == nil {
			return fmt.Errorf("%w: blocks of %q", ErrNothingToRevert, change.Unit)
		}
		reorderBlocks(list, anyIDs(change.Before))
	case ChangeSetting, ChangeField, ChangeBlockField, ChangeObjectiveAdded, ChangeObjectiveRemoved,
		ChangeObjectiveMoved, ChangeBlockAdded, ChangeBlockRemoved:
	}
	return nil
}

func (r *reversal) detach(change *Change) error {
	if change.Kind != ChangeObjectiveMoved {
		return nil
	}
	node, ok := r.remove(change.Unit)
	if !ok {
		return fmt.Errorf("%w: objective %q", ErrNothingToRevert, change.Unit)
	}
	if r.leaving == nil {
		r.leaving = map[string]bool{}
	}
	r.leaving[change.Unit] = true
	r.objectives = append(r.objectives, returning{parent: change.FromParent, index: change.FromIndex, node: &node})
	return nil
}

// locate also searches detached rows: something added inside a moved row is
// there by the time it is dropped.
func (r *reversal) locate(id string) *ObjectiveDoc {
	if node := findObjective(r.doc, id); node != nil {
		return node
	}
	for i := range r.objectives {
		if found := findWithin(r.objectives[i].node, id); found != nil {
			return found
		}
	}
	return nil
}

func (r *reversal) remove(id string) (ObjectiveDoc, bool) {
	if node, ok := removeObjective(r.doc, id); ok {
		return node, true
	}
	for i := range r.objectives {
		if node, ok := removeWithin(r.objectives[i].node, id); ok {
			return node, true
		}
	}
	return ObjectiveDoc{}, false
}

func (r *reversal) blocksIn(owner string, ctx BlockContext) *[]BlockDoc {
	if list := blocksOf(r.doc, owner, ctx); list != nil && (owner == "" || findObjective(r.doc, owner) != nil) {
		return list
	}
	node := r.locate(owner)
	if node == nil {
		return nil
	}
	switch ctx {
	case ContextObjectiveProof:
		return &node.Proof.Blocks
	case ContextObjectiveReveal:
		return &node.Reveal.Blocks
	case ContextStart, ContextFinish:
	}
	return nil
}

func findWithin(node *ObjectiveDoc, id string) *ObjectiveDoc {
	if node.ID == id {
		return node
	}
	for i := range node.Children {
		if found := findWithin(&node.Children[i], id); found != nil {
			return found
		}
	}
	return nil
}

func removeWithin(node *ObjectiveDoc, id string) (ObjectiveDoc, bool) {
	for i := range node.Children {
		if node.Children[i].ID == id {
			found := node.Children[i]
			node.Children = slices.Delete(node.Children, i, i+1)
			return found, true
		}
		if found, ok := removeWithin(&node.Children[i], id); ok {
			return found, true
		}
	}
	return ObjectiveDoc{}, false
}

func (r *reversal) dropAdded(change *Change) error {
	switch change.Kind {
	case ChangeObjectiveAdded:
		node, ok := r.remove(change.Unit)
		if !ok {
			return fmt.Errorf("%w: objective %q", ErrNothingToRevert, change.Unit)
		}
		// Rows moved in have left by now, so anything beyond what the add made
		// was put there since and dropping the objective would delete it.
		if held := countBelow(&node); held > change.Inside {
			return fmt.Errorf("%w: objective %q now holds other objectives", ErrNothingToRevert, change.Unit)
		}
	case ChangeBlockAdded:
		list := r.blocksIn(change.Unit, change.Context)
		if list == nil || !removeBlock(list, change.BlockID) {
			return fmt.Errorf("%w: block %q", ErrNothingToRevert, change.BlockID)
		}
	case ChangeSetting, ChangeField, ChangeBlockField, ChangeObjectiveRemoved, ChangeObjectiveMoved,
		ChangeSiblingsReordered, ChangeBlockRemoved, ChangeBlocksReordered:
	}
	return nil
}

func countBelow(node *ObjectiveDoc) int {
	total := 0
	for i := range node.Children {
		total += 1 + countBelow(&node.Children[i])
	}
	return total
}

func (r *reversal) collectRemoved(change *Change) error {
	switch change.Kind {
	case ChangeObjectiveRemoved:
		if len(change.Snapshot) == 0 {
			return fmt.Errorf("%w: objective %q", ErrNoSnapshot, change.Unit)
		}
		node := ObjectiveDoc{}
		if err := json.Unmarshal(change.Snapshot, &node); err != nil {
			return fmt.Errorf("reading what was removed: %w", err)
		}
		// Rows moved out before the removal return by their own change.
		r.prune(&node)
		r.objectives = append(r.objectives, returning{parent: change.FromParent, index: change.FromIndex, node: &node})
	case ChangeBlockRemoved:
		if len(change.Snapshot) == 0 {
			return fmt.Errorf("%w: block %q", ErrNoSnapshot, change.BlockID)
		}
		block := BlockDoc{}
		if err := json.Unmarshal(change.Snapshot, &block); err != nil {
			return fmt.Errorf("reading what was removed: %w", err)
		}
		r.blocks = append(r.blocks, returningBlock{
			owner: change.Unit, ctx: change.Context, index: change.FromIndex, block: block,
		})
	case ChangeSetting, ChangeField, ChangeBlockField, ChangeObjectiveAdded, ChangeObjectiveMoved,
		ChangeSiblingsReordered, ChangeBlockAdded, ChangeBlocksReordered:
	}
	return nil
}

func (r *reversal) prune(node *ObjectiveDoc) {
	kept := node.Children[:0]
	for i := range node.Children {
		child := node.Children[i]
		if r.leaving[child.ID] || r.locate(child.ID) != nil {
			continue
		}
		r.prune(&child)
		kept = append(kept, child)
	}
	node.Children = kept
}

func (r *reversal) restore() error {
	if err := r.restoreObjectives(); err != nil {
		return err
	}
	return r.restoreBlocks()
}

// restoreObjectives fills a waiting row before restoring it, because insertion
// copies it. Lowest index first so each lands where it was.
func (r *reversal) restoreObjectives() error {
	remaining := r.objectives
	for len(remaining) > 0 {
		// locate searches r.objectives, where a parent may still be waiting.
		r.objectives = remaining
		ready, later := r.readyToReturn(remaining)
		if len(ready) == 0 {
			return fmt.Errorf("%w: somewhere to put %q back", ErrNothingToRevert, remaining[0].node.ID)
		}

		groups := map[string][]returning{}
		var parents []string
		for _, item := range ready {
			if _, seen := groups[item.parent]; !seen {
				parents = append(parents, item.parent)
			}
			groups[item.parent] = append(groups[item.parent], item)
		}
		sort.Strings(parents)
		for _, parent := range parents {
			items := groups[parent]
			node := r.locate(parent)
			sort.SliceStable(items, func(i, j int) bool { return placeOf(items[i].index) < placeOf(items[j].index) })
			for _, item := range items {
				at := min(placeOf(item.index), len(node.Children))
				node.Children = slices.Insert(node.Children, at, *item.node)
			}
		}
		remaining = later
	}
	r.objectives = nil
	return nil
}

func (r *reversal) readyToReturn(waiting []returning) ([]returning, []returning) {
	var ready, later []returning
	for _, item := range waiting {
		if r.locate(item.parent) == nil || holdsAnothersParent(item, waiting) {
			later = append(later, item)
			continue
		}
		ready = append(ready, item)
	}
	return ready, later
}

func (r *reversal) restoreBlocks() error {
	groups := map[string][]returningBlock{}
	var keys []string
	for _, item := range r.blocks {
		key := item.owner + "\x00" + string(item.ctx)
		if _, seen := groups[key]; !seen {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], item)
	}
	for _, key := range keys {
		items := groups[key]
		list := r.blocksIn(items[0].owner, items[0].ctx)
		if list == nil {
			return fmt.Errorf("%w: somewhere to put blocks back", ErrNothingToRevert)
		}
		sort.SliceStable(items, func(i, j int) bool { return placeOf(items[i].index) < placeOf(items[j].index) })
		for _, item := range items {
			at := min(placeOf(item.index), len(*list))
			*list = slices.Insert(*list, at, item.block)
		}
	}
	return nil
}

func holdsAnothersParent(item returning, waiting []returning) bool {
	for _, other := range waiting {
		if other.node != item.node && findWithin(item.node, other.parent) != nil {
			return true
		}
	}
	return false
}

func placeOf(index *int) int {
	if index == nil {
		return math.MaxInt
	}
	return *index
}

func removeObjective(doc *GameDoc, id string) (ObjectiveDoc, bool) {
	parent := parentOfObjective(doc, id)
	if parent == nil {
		return ObjectiveDoc{}, false
	}
	for i := range parent.Children {
		if parent.Children[i].ID == id {
			node := parent.Children[i]
			parent.Children = slices.Delete(parent.Children, i, i+1)
			return node, true
		}
	}
	return ObjectiveDoc{}, false
}

func removeBlock(list *[]BlockDoc, id string) bool {
	for i, block := range *list {
		if block["id"] == id {
			*list = slices.Delete(*list, i, i+1)
			return true
		}
	}
	return false
}

func revertSetting(doc *GameDoc, change *Change) error {
	switch change.Field {
	case SettingName:
		name, _ := change.Before.(string)
		doc.Name = name
	case SettingEnablePoints:
		on, _ := change.Before.(bool)
		doc.Settings.EnablePoints = on
	case SettingShowLeaderboard:
		on, _ := change.Before.(bool)
		doc.Settings.ShowLeaderboard = on
	case SettingProgressFeedback:
		feedback, _ := change.Before.(string)
		doc.Settings.ProgressFeedback = feedback
	default:
		return fmt.Errorf("%w: setting %q", ErrNotUndoable, change.Field)
	}
	return nil
}

// toInt accepts float64 because that is how numbers come back from storage.
func toInt(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case float64:
		return int(typed)
	}
	return 0
}

func setObjectiveField(node *ObjectiveDoc, field string, value any) error {
	text, _ := value.(string)
	switch field {
	case FieldTitle:
		node.Title = text
	case FieldSlug:
		node.Slug = text
	case FieldDescription:
		// Optional values are set even when empty: on import, absence means "keep what is stored".
		node.Description = &text
	case FieldDraft:
		draft, _ := value.(bool)
		node.Draft = &draft
	case FieldPassThrough:
		through, _ := value.(bool)
		node.PassThrough = &through
	case FieldSecret:
		secret, _ := value.(bool)
		node.Secret = &secret
	case FieldDepends:
		node.Depends = DependsField(anyIDs(value))
	case FieldRouting:
		node.Routing = RouteStrategy(text)
	case FieldChildrenMin:
		node.ChildrenMin = optionalIntFrom(value)
	case FieldChildrenMax:
		node.ChildrenMax = optionalIntFrom(value)
	case FieldMaxNext:
		node.MaxNext = toInt(value)
	case FieldFinishLabel:
		node.FinishLabel = text
	default:
		return fmt.Errorf("%w: field %q", ErrNotUndoable, field)
	}
	return nil
}

func optionalIntFrom(value any) *int {
	if value == nil {
		return nil
	}
	n := toInt(value)
	return &n
}

func reorderChildren(node *ObjectiveDoc, order []string) {
	place := map[string]int{}
	for i, id := range order {
		place[id] = i
	}
	sort.SliceStable(node.Children, func(i, j int) bool {
		return rank(place, node.Children[i].ID, len(order)) < rank(place, node.Children[j].ID, len(order))
	})
}

func reorderBlocks(list *[]BlockDoc, order []string) {
	place := map[string]int{}
	for i, id := range order {
		place[id] = i
	}
	sort.SliceStable(*list, func(i, j int) bool {
		a, _ := (*list)[i]["id"].(string)
		b, _ := (*list)[j]["id"].(string)
		return rank(place, a, len(order)) < rank(place, b, len(order))
	})
}

func rank(place map[string]int, id string, unnamed int) int {
	if at, ok := place[id]; ok {
		return at
	}
	return unnamed
}
