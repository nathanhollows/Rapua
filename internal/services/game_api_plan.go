package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
)

// placeholderPrefix marks ids made up for the diff, so new things without ids
// still show as added. They never reach the database.
const placeholderPrefix = "new:"

type blockSlot struct {
	owner     string
	context   game.BlockContext
	blockType string
}

// docIndex is what the plan's checks need of a document: its objectives by id
// and slug, and every block by id with the list it sits in.
type docIndex struct {
	objectives map[string]*game.ObjectiveDoc
	slugs      map[string]string
	blocks     map[string]blockSlot
	blockDocs  map[string]game.BlockDoc
}

func indexGameDoc(doc *game.GameDoc) *docIndex {
	idx := &docIndex{
		objectives: map[string]*game.ObjectiveDoc{}, slugs: map[string]string{}, blocks: map[string]blockSlot{},
		blockDocs: map[string]game.BlockDoc{},
	}
	idx.addBlocks("", game.ContextStart, doc.Start)
	idx.addBlocks("", game.ContextFinish, doc.Finish)
	walkObjectives(&doc.Structure, func(obj *game.ObjectiveDoc) {
		if obj.ID != "" {
			idx.objectives[obj.ID] = obj
			idx.slugs[obj.Slug] = obj.ID
		}
		idx.addBlocks(obj.ID, game.ContextObjectiveProof, obj.Proof.Blocks)
		idx.addBlocks(obj.ID, game.ContextObjectiveReveal, obj.Reveal.Blocks)
	})
	return idx
}

func (idx *docIndex) addBlocks(owner string, context game.BlockContext, list []game.BlockDoc) {
	for _, block := range list {
		if id := blockID(block); id != "" {
			idx.blocks[id] = blockSlot{owner: owner, context: context, blockType: blockType(block)}
			idx.blockDocs[id] = block
		}
	}
}

func walkObjectives(obj *game.ObjectiveDoc, visit func(*game.ObjectiveDoc)) {
	visit(obj)
	for i := range obj.Children {
		walkObjectives(&obj.Children[i], visit)
	}
}

func blockID(block game.BlockDoc) string {
	id, _ := block["id"].(string)
	return id
}

func blockType(block game.BlockDoc) string {
	kind, _ := block["type"].(string)
	return kind
}

// DecodeGameDoc reads a document sent by an agent or script. It refuses fields
// the format does not have, which decoding alone would drop: a misspelt
// "depends" would quietly unlock an objective.
func DecodeGameDoc(raw []byte) (*game.GameDoc, error) {
	doc := &game.GameDoc{}
	if err := json.Unmarshal(raw, doc); err != nil {
		return nil, newInvalidDocumentError([]game.LintDiag{{Code: "INVALID_JSON", Message: err.Error()}})
	}
	if unknown := game.UnknownFields(raw); len(unknown) > 0 {
		return nil, newInvalidDocumentError(unknown)
	}
	return doc, nil
}

func cloneGameDoc(doc *game.GameDoc) (*game.GameDoc, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("copying document: %w", err)
	}
	clone := &game.GameDoc{}
	if err := json.Unmarshal(raw, clone); err != nil {
		return nil, fmt.Errorf("copying document: %w", err)
	}
	return clone, nil
}

// strictIDs refuses what the file import would guess at. An objective matched
// by slug alone would carry its old progress into content the agent thinks is
// new, and an id the game does not hold is a typo or a deleted thing, which
// only Undo may bring back.
func strictIDs(current *docIndex, incoming *game.GameDoc) []string {
	var blockers []string
	walkObjectives(&incoming.Structure, func(obj *game.ObjectiveDoc) {
		switch {
		case obj.ID == "" && current.slugs[obj.Slug] != "":
			blockers = append(blockers, fmt.Sprintf(
				"Objective %q has no id but its slug matches an existing objective. Include the id from "+
					"get_game, or it is created anew and the old one deleted.", obj.Slug))
		case obj.ID != "" && current.objectives[obj.ID] == nil:
			blockers = append(blockers, fmt.Sprintf(
				"Objective %q has id %s, which this game does not have. Leave the id off a new objective.",
				obj.Slug, obj.ID))
		}
	})
	check := func(list []game.BlockDoc, where string) {
		for _, block := range list {
			id := blockID(block)
			if id == "" {
				continue
			}
			stored, ok := current.blocks[id]
			switch {
			case !ok:
				blockers = append(blockers, fmt.Sprintf(
					"A %s block in %s has id %s, which this game does not have. Leave the id off a new block.",
					blockType(block), where, id))
			case stored.blockType != blockType(block):
				// Teams' progress on the block was recorded by its old type.
				blockers = append(blockers, fmt.Sprintf(
					"Block %s in %s is a %s block and cannot become a %s block. Leave the id off to replace it.",
					id, where, stored.blockType, blockType(block)))
			}
		}
	}
	check(incoming.Start, "the start page")
	check(incoming.Finish, "the finish page")
	walkObjectives(&incoming.Structure, func(obj *game.ObjectiveDoc) {
		check(obj.Proof.Blocks, fmt.Sprintf("%q", obj.Slug))
		check(obj.Reveal.Blocks, fmt.Sprintf("%q", obj.Slug))
	})
	sort.Strings(blockers)
	return blockers
}

// parseBlocks reads each new or changed block as its type does, and reports the
// ones that fail: saved, they would break the page they sit on. The rest are
// rewritten as they will be stored, so the diff matches what apply does.
func parseBlocks(current *docIndex, doc *game.GameDoc) ([]game.LintDiag, error) {
	var failed []game.LintDiag
	parse := func(path string, list []game.BlockDoc) error {
		for i, block := range list {
			if stored, ok := current.blockDocs[blockID(block)]; ok && reflect.DeepEqual(stored, block) {
				continue
			}
			saved, problem, err := asStored(block)
			if err != nil {
				return err
			}
			if problem != "" {
				failed = append(failed, game.LintDiag{
					Path: fmt.Sprintf("%s[%d]", path, i), Code: "INVALID_BLOCK", Message: problem,
				})
				continue
			}
			list[i] = saved
		}
		return nil
	}
	err := errors.Join(parse("start", doc.Start), parse("finish", doc.Finish))
	var walk func(path string, obj *game.ObjectiveDoc)
	walk = func(path string, obj *game.ObjectiveDoc) {
		err = errors.Join(err,
			parse(path+".proof.blocks", obj.Proof.Blocks), parse(path+".reveal.blocks", obj.Reveal.Blocks))
		for i := range obj.Children {
			walk(fmt.Sprintf("%s.children[%d]", path, i), &obj.Children[i])
		}
	}
	walk("structure", &doc.Structure)
	return failed, err
}

// asStored is a block as the import would save it, or the problem with it. A
// block of an unknown type comes back as it was, as lint already refuses it.
func asStored(block game.BlockDoc) (game.BlockDoc, string, error) {
	parsed, err := docToBlock(block, "", 0, true)
	if errors.Is(err, blocks.ErrBlockTypeNotFound) || blockType(block) == "" {
		return block, "", nil
	}
	if err != nil {
		return nil, err.Error(), nil //nolint:nilerr // The problem is the answer, not a fault.
	}
	saved := game.BlockDoc{}
	if err := json.Unmarshal(parsed.GetData(), &saved); err != nil {
		return nil, "", fmt.Errorf("reading a parsed block: %w", err)
	}
	for _, key := range []string{"type", "id", "points"} {
		// An export leaves out zero points, so naming them is no change.
		if value, ok := block[key]; ok && value != float64(0) {
			saved[key] = value
		}
	}
	return saved, "", nil
}

// fillOmitted copies the flags a document may leave out, as the import keeps
// them when omitted and the diff must agree with what the import will do.
func fillOmitted(current *docIndex, incoming *game.GameDoc) {
	walkObjectives(&incoming.Structure, func(obj *game.ObjectiveDoc) {
		stored := current.objectives[obj.ID]
		if stored == nil {
			return
		}
		if obj.Description == nil {
			obj.Description = stored.Description
		}
		if obj.Draft == nil {
			obj.Draft = stored.Draft
		}
		if obj.PassThrough == nil {
			obj.PassThrough = stored.PassThrough
		}
		if obj.Secret == nil {
			obj.Secret = stored.Secret
		}
	})
}

// withPlaceholders gives new objectives and blocks made-up ids, since the diff
// matches by id and skips anything without one. Lint keeps slugs unique.
func withPlaceholders(doc *game.GameDoc) {
	n := 0
	fill := func(list []game.BlockDoc) {
		for _, block := range list {
			if blockID(block) == "" {
				n++
				block["id"] = fmt.Sprintf("%sblock:%d", placeholderPrefix, n)
			}
		}
	}
	fill(doc.Start)
	fill(doc.Finish)
	walkObjectives(&doc.Structure, func(obj *game.ObjectiveDoc) {
		if obj.ID == "" {
			obj.ID = placeholderPrefix + obj.Slug
		}
		fill(obj.Proof.Blocks)
		fill(obj.Reveal.Blocks)
	})
}

// droppedBlockIDs warns about a new block that matches a removed one by list
// and type: most likely the agent left its id off, and teams lose their
// progress on it.
func droppedBlockIDs(current, incoming *docIndex, doc *game.GameDoc) []string {
	removed := map[blockSlot]bool{}
	for id, slot := range current.blocks {
		if _, kept := incoming.blocks[id]; !kept {
			removed[slot] = true
		}
	}
	var warnings []string
	seen := map[blockSlot]bool{}
	check := func(owner string, context game.BlockContext, list []game.BlockDoc) {
		for _, block := range list {
			slot := blockSlot{owner: owner, context: context, blockType: blockType(block)}
			if blockID(block) != "" || !removed[slot] || seen[slot] {
				continue
			}
			seen[slot] = true
			name := blocks.NameForType(slot.blockType)
			if name == "" {
				name = slot.blockType
			}
			warnings = append(warnings, fmt.Sprintf(
				"A new %s block replaces a removed one in the same place. If it is the same block, keep its "+
					"id from get_game, or teams lose their progress on it.", name))
		}
	}
	check("", game.ContextStart, doc.Start)
	check("", game.ContextFinish, doc.Finish)
	walkObjectives(&doc.Structure, func(obj *game.ObjectiveDoc) {
		if obj.ID == "" {
			return
		}
		check(obj.ID, game.ContextObjectiveProof, obj.Proof.Blocks)
		check(obj.ID, game.ContextObjectiveReveal, obj.Reveal.Blocks)
	})
	return warnings
}

// removedBlocks is every stored block the document leaves out, including
// those under a removed objective, as teams' progress is kept on blocks.
func removedBlocks(current, incoming *docIndex) []string {
	var ids []string
	for id := range current.blocks {
		if _, kept := incoming.blocks[id]; !kept {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
