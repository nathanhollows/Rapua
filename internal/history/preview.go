package history

import (
	"fmt"
	"strings"

	"github.com/nathanhollows/Rapua/v8/game"
)

const maxPreviewLines = 6

type Preview struct {
	Rows []string `json:"rows,omitempty"`
	// Going are objectives the undo removes.
	Going       []string            `json:"going,omitempty"`
	Fields      []PreviewField      `json:"fields,omitempty"`
	Blocks      []string            `json:"blocks,omitempty"`
	Ghosts      []PreviewGhost      `json:"ghosts,omitempty"`
	BlockGhosts []PreviewBlockGhost `json:"blockGhosts,omitempty"`
	Lines       []string            `json:"lines,omitempty"`
}

type PreviewField struct {
	Unit  string `json:"unit"`
	Field string `json:"field"`
}

type PreviewGhost struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Parent string `json:"parent,omitempty"`
	// Index may be absent, in which case the ghost is drawn last.
	Index *int   `json:"index,omitempty"`
	Note  string `json:"note"`
}

type PreviewBlockGhost struct {
	Unit    string            `json:"unit,omitempty"`
	Context game.BlockContext `json:"context"`
	// Index may be absent, in which case the ghost is drawn last.
	Index *int   `json:"index,omitempty"`
	Title string `json:"title"`
}

func (p *Preview) IsEmpty() bool {
	return len(p.Rows) == 0 && len(p.Going) == 0 && len(p.Fields) == 0 &&
		len(p.Blocks) == 0 && len(p.Ghosts) == 0 &&
		len(p.BlockGhosts) == 0 && len(p.Lines) == 0
}

func previewOf(changes []game.Change, blockName func(string) string) Preview {
	p := &previewBuilder{blockName: blockName, seen: map[string]bool{}, moves: movesOf(changes)}
	for i := range changes {
		p.add(&changes[i], changes)
	}

	preview := Preview{
		Rows: p.rows, Going: p.going, Fields: p.fields, Blocks: p.blocks, Ghosts: p.ghosts,
		BlockGhosts: p.blockGhosts,
	}
	extra := 0
	for i, line := range p.lines {
		if i < maxPreviewLines {
			preview.Lines = append(preview.Lines, line.String())
		} else {
			extra += line.count
		}
	}
	if extra > 0 {
		preview.Lines = append(preview.Lines, fmt.Sprintf("And %d more", extra))
	}
	return preview
}

// previewLine is one effect of the undo. Blocks have no names, so several can
// share a line, which then has to say how many it stands for.
type previewLine struct {
	one   string
	many  func(count int) string
	count int
}

func (l *previewLine) String() string {
	if l.count > 1 && l.many != nil {
		return capitalise(l.many(l.count))
	}
	return capitalise(l.one)
}

type previewBuilder struct {
	blockName func(string) string
	seen      map[string]bool
	moves     map[string]*blockMove

	rows   []string
	going  []string
	fields []PreviewField
	blocks []string
	ghosts []PreviewGhost
	lines  []*previewLine

	blockGhosts []PreviewBlockGhost
}

func (p *previewBuilder) once(key string) bool {
	if p.seen[key] {
		return false
	}
	p.seen[key] = true
	return true
}

func (p *previewBuilder) row(id string) {
	if id != "" && p.once("row:"+id) {
		p.rows = append(p.rows, id)
	}
}

func (p *previewBuilder) block(id string) {
	if id != "" && p.once("block:"+id) {
		p.blocks = append(p.blocks, id)
	}
}

func (p *previewBuilder) line(text string) {
	if text != "" && p.once("line:"+text) {
		p.lines = append(p.lines, &previewLine{one: text, count: 1})
	}
}

// tally is line for text that different things can share, counting each id once.
func (p *previewBuilder) tally(id, one string, many func(count int) string) {
	if !p.once("tally:" + one + ":" + id) {
		return
	}
	for _, line := range p.lines {
		if line.one == one {
			line.count++
			return
		}
	}
	p.lines = append(p.lines, &previewLine{one: one, many: many, count: 1})
}

func (p *previewBuilder) add(change *game.Change, all []game.Change) {
	switch change.Kind {
	case game.ChangeSetting:
		p.line(settingUndo(change))
	case game.ChangeField:
		p.row(change.Unit)
		if change.Unit != "" && p.once("field:"+change.Unit+":"+change.Field) {
			p.fields = append(p.fields, PreviewField{Unit: change.Unit, Field: change.Field})
		}
		if change.Field == game.FieldSlug && hasField(all, change.Unit, game.FieldTitle) {
			return
		}
		p.line(fieldUndo(change))
	case game.ChangeObjectiveAdded:
		if p.once("going:" + change.Unit) {
			p.going = append(p.going, change.Unit)
		}
		p.line(quoted(titleOrObjective(change.UnitTitle)) + " is removed" + insideTail(change))
	case game.ChangeObjectiveRemoved:
		p.ghosts = append(p.ghosts, PreviewGhost{
			ID: change.Unit, Title: titleOrObjective(change.UnitTitle),
			Parent: change.FromParent, Index: change.FromIndex, Note: "Comes back here" + insideTail(change),
		})
		p.line(quoted(titleOrObjective(change.UnitTitle)) + " comes back" + parentPhrase(change) + insideTail(change))
	case game.ChangeObjectiveMoved:
		p.row(change.Unit)
		p.ghosts = append(p.ghosts, PreviewGhost{
			ID: change.Unit, Title: titleOrObjective(change.UnitTitle),
			Parent: change.FromParent, Index: change.FromIndex, Note: "Moves back here",
		})
		p.line(quoted(titleOrObjective(change.UnitTitle)) + " moves back" + movedBackTo(change))
	case game.ChangeSiblingsReordered:
		p.reordered(change)
	case game.ChangeBlockField:
		p.row(change.Unit)
		p.block(change.BlockID)
		name, field := p.blockWords(change), strings.ReplaceAll(change.Field, "_", " ")
		then := thenText(change.Before)
		p.tally(change.BlockID, fmt.Sprintf("The %s’s %s goes back to %s", name, field, then), func(n int) string {
			return fmt.Sprintf("%s goes back to %s on %d %ss", field, then, n, name)
		})
	case game.ChangeBlockAdded:
		p.row(change.Unit)
		p.block(change.BlockID)
		if p.movedBack(change) {
			return
		}
		name, tail := p.blockWords(change), pageTail(change)
		p.tally(change.BlockID, "The "+name+" is removed"+tail, func(n int) string {
			return fmt.Sprintf("%d %ss are removed%s", n, name, tail)
		})
	case game.ChangeBlockRemoved:
		p.row(change.Unit)
		p.blockGhosts = append(p.blockGhosts, PreviewBlockGhost{
			Unit: change.Unit, Context: change.Context, Index: change.FromIndex, Title: p.blockWords(change),
		})
		if p.movedBack(change) {
			return
		}
		name, tail := p.blockWords(change), pageTail(change)
		p.tally(change.BlockID, "The "+name+" comes back"+tail, func(n int) string {
			return fmt.Sprintf("%d %ss come back%s", n, name, tail)
		})
	case game.ChangeBlocksReordered:
		p.row(change.Unit)
		for _, id := range movedIDs(anyStrings(change.Before), anyStrings(change.After)) {
			p.block(id)
		}
		p.tally(change.Unit, "The blocks go back to their old order"+pageTail(change), func(n int) string {
			return fmt.Sprintf("The blocks in %d objectives go back to their old order", n)
		})
	}
}

// movedBack words both halves of a block's move as the one thing undoing it does.
func (p *previewBuilder) movedBack(change *game.Change) bool {
	move := p.moves[change.BlockID]
	if move == nil {
		return false
	}
	if move.returned() && !move.edited {
		name, where := p.blockWords(change), move.backTo()
		p.tally(change.BlockID, "The "+name+" stays in "+where, func(n int) string {
			return fmt.Sprintf("%d %ss stay in %s", n, name, where)
		})
		return true
	}
	name, where := p.blockWords(change), move.backTo()
	p.tally(change.BlockID, "The "+name+" moves back to "+where, func(n int) string {
		return fmt.Sprintf("%d %ss move back to %s", n, name, where)
	})
	return true
}

func (p *previewBuilder) reordered(change *game.Change) {
	for _, id := range movedIDs(anyStrings(change.Before), anyStrings(change.After)) {
		p.row(id)
	}
	if change.Unit == "" {
		p.line("the top level goes back to its old order")
		return
	}
	p.line("what is inside " + quoted(titleOrObjective(change.UnitTitle)) + " goes back to its old order")
}

// swapped is how many places a straight swap displaces.
const swapped = 2

// movedIDs uses the longest common subsequence so dragging one row to the top
// marks that row, not every row it pushed down. A straight swap marks both.
func movedIDs(before, after []string) []string {
	var displaced []string
	for i := range min(len(before), len(after)) {
		if before[i] != after[i] {
			displaced = append(displaced, before[i])
		}
	}
	if len(displaced) == swapped {
		return displaced
	}

	kept := make([][]int, len(before)+1)
	for i := range kept {
		kept[i] = make([]int, len(after)+1)
	}
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			if before[i] == after[j] {
				kept[i][j] = kept[i+1][j+1] + 1
			} else {
				kept[i][j] = max(kept[i+1][j], kept[i][j+1])
			}
		}
	}

	var moved []string
	i, j := 0, 0
	for i < len(before) {
		switch {
		case j < len(after) && before[i] == after[j]:
			i++
			j++
		case j < len(after) && kept[i][j+1] > kept[i+1][j]:
			j++
		default:
			moved = append(moved, before[i])
			i++
		}
	}
	return moved
}

func (p *previewBuilder) blockWords(change *game.Change) string {
	if name := p.blockName(change.BlockType); name != "" {
		return name + " block"
	}
	return "block"
}

// pageTail skips objective blocks: the highlighted row already shows where.
func pageTail(change *game.Change) string {
	switch change.Context {
	case game.ContextStart:
		return " on the start page"
	case game.ContextFinish:
		return " on the finish page"
	case game.ContextObjectiveProof, game.ContextObjectiveReveal:
	}
	return ""
}

func parentPhrase(change *game.Change) string {
	if change.FromParent == "" {
		return " at the top level"
	}
	return " inside " + quoted(titleOrObjective(change.FromParentTitle))
}

func movedBackTo(change *game.Change) string {
	if change.FromParent == "" {
		return " to the top level"
	}
	return " into " + quoted(titleOrObjective(change.FromParentTitle))
}

func settingUndo(change *game.Change) string {
	switch change.Field {
	case game.SettingName:
		return "the game goes back to being called " + thenText(change.Before)
	case game.SettingEnablePoints:
		return "points turn back " + onOff(change.Before)
	case game.SettingShowLeaderboard:
		return "the leaderboard turns back " + onOff(change.Before)
	case game.SettingProgressFeedback:
		before, _ := change.Before.(string)
		return "players see progress as " + progressFeedbackWords(game.ProgressFeedback(before)) + " again"
	}
	return ""
}

// progressFeedbackWords matches the labels on the quest page's picker.
func progressFeedbackWords(feedback game.ProgressFeedback) string {
	switch feedback.Normalised() {
	case game.ProgressFeedbackCount:
		return "a count only"
	case game.ProgressFeedbackNone:
		return "nothing"
	case game.ProgressFeedbackFraction:
	}
	return "a count out of the total"
}

func fieldUndo(change *game.Change) string {
	who := "the game"
	if change.Unit != "" {
		who = quoted(titleOrObjective(change.UnitTitle))
	}
	then := thenText(change.Before)

	switch change.Field {
	case game.FieldTitle:
		return fmt.Sprintf("%s goes back to %s", who, then)
	case game.FieldSlug:
		return "the address of " + who + " goes back to " + then
	case game.FieldDescription:
		if before, _ := change.Before.(string); before == "" {
			return "the description of " + who + " is cleared"
		}
		return "the description of " + who + " goes back to " + then
	case game.FieldDraft:
		if hidden, _ := change.Before.(bool); hidden {
			return who + " is hidden again"
		}
		return who + " is shown to players again"
	case game.FieldPassThrough:
		if through, _ := change.Before.(bool); through {
			return who + " becomes a pass-through again"
		}
		return who + " is a place again"
	case game.FieldSecret:
		if secret, _ := change.Before.(bool); secret {
			return who + " becomes a secret again"
		}
		return who + " is listed again"
	case game.FieldDepends:
		if len(anyStrings(change.Before)) == 0 {
			return who + " no longer waits for anything"
		}
		return who + " waits for " + strings.Join(anyStrings(change.Before), ", ") + " again"
	case game.FieldRouting:
		return "the routing of " + who + " goes back to " + then
	case game.FieldChildrenMin, game.FieldChildrenMax:
		return "how many are needed to finish " + who + " goes back to " + then
	case game.FieldMaxNext:
		return "how many " + who + " offers at once goes back to " + then
	case game.FieldFinishLabel:
		return "the finish button of " + who + " goes back to " + then
	}
	return ""
}

// thenText strips underscores because they come from engine values, not authors.
func thenText(value any) string {
	switch typed := value.(type) {
	case nil:
		return "not set"
	case string:
		if typed == "" {
			return "empty"
		}
		return "“" + truncate(strings.ReplaceAll(typed, "_", " ")) + "”"
	case bool:
		return onOff(typed)
	case float64, int:
		return fmt.Sprint(typed)
	case []string:
		return listText(typed)
	case []any:
		return listText(anyStrings(typed))
	}
	return "its old value"
}

func listText(items []string) string {
	if len(items) == 0 {
		return "nothing"
	}
	return strings.Join(items, ", ")
}

// anyStrings accepts []any because that is how lists come back from storage.
func anyStrings(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}
