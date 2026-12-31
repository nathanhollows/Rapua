package services

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
)

const undoNote = "Undo restores removed content, with teams' progress and uploads for 30 days."

// CreatedGame is a game an agent made.
type CreatedGame struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Warnings []string `json:"warnings"`
}

// Plan is what a change would do, checked against the game as it is now.
type Plan struct {
	Summary  string     `json:"summary"`
	Changes  []string   `json:"changes"`
	Damage   PlanDamage `json:"damage"`
	Warnings []string   `json:"warnings"`
	// Blockers must all be cleared before there is a plan to apply.
	Blockers  []string   `json:"blockers"`
	PlanToken string     `json:"plan_token,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// PlanDamage counts, never names, the play a change would touch.
type PlanDamage struct {
	Live                      bool            `json:"live"`
	Runs                      models.RunTally `json:"runs"`
	RunsWithProgressOnRemoved int             `json:"runs_with_progress_on_removed"`
	Undo                      string          `json:"undo"`
}

// Applied is a plan carried out.
type Applied struct {
	HistoryEntryID int64    `json:"history_entry_id,omitempty"`
	Summary        string   `json:"summary"`
	Changes        []string `json:"changes"`
	// Added lists what is new, whose ids only exist now, in document order.
	Added []AddedItem `json:"added"`
	Undo  string      `json:"undo,omitempty"`
	// Published is false while a running game holds edits back.
	Published bool `json:"published"`
	// Warning is set when the change was made but not recorded or published.
	Warning string `json:"warning,omitempty"`
}

// AddedItem is an objective or a block that an apply created.
type AddedItem struct {
	ID string `json:"id"`
	// Slug and Title are an objective's, and Type a block's.
	Slug  string `json:"slug,omitempty"`
	Title string `json:"title,omitempty"`
	Type  string `json:"type,omitempty"`
	// In is the slug of the objective holding a block, or start or finish.
	In string `json:"in,omitempty"`
	// List is proof or reveal.
	List string `json:"list,omitempty"`
}

func addedItems(before, after *game.GameDoc) []AddedItem {
	known := indexGameDoc(before)
	added := []AddedItem{}
	blocksIn := func(in, list string, docs []game.BlockDoc) {
		for _, block := range docs {
			if _, had := known.blocks[blockID(block)]; !had {
				added = append(added, AddedItem{ID: blockID(block), Type: blockType(block), In: in, List: list})
			}
		}
	}
	blocksIn("start", "", after.Start)
	walkObjectives(&after.Structure, func(obj *game.ObjectiveDoc) {
		if _, had := known.objectives[obj.ID]; !had {
			added = append(added, AddedItem{ID: obj.ID, Slug: obj.Slug, Title: obj.Title})
		}
		blocksIn(obj.Slug, "proof", obj.Proof.Blocks)
		blocksIn(obj.Slug, "reveal", obj.Reveal.Blocks)
	})
	blocksIn("finish", "", after.Finish)
	return added
}

// CreateGame makes a game from a document. Nothing is lost by it, so it needs
// no plan.
func (s *GameAPIService) CreateGame(ctx context.Context, p Principal, doc *game.GameDoc) (*CreatedGame, error) {
	if !p.Token.Can(models.ScopeGamesCreate) {
		return nil, ErrAPIScope
	}
	// Linted here as well so the caller gets the typed error with each diagnostic.
	if lint := game.Lint(doc, blocks.Registry()); !lint.IsValid() {
		return nil, newInvalidDocumentError(lint.Errors)
	}
	work, err := cloneGameDoc(doc)
	if err != nil {
		return nil, err
	}
	failed, err := parseBlocks(indexGameDoc(&game.GameDoc{}), work)
	if err != nil {
		return nil, err
	}
	if len(failed) > 0 {
		return nil, newInvalidDocumentError(failed)
	}

	// Once the game exists the rest must run, and must not report failure: the
	// caller would try again and make a second game.
	ctx = context.WithoutCancel(ctx)
	result, err := s.importer.ImportCreate(ctx, p.User.ID, doc)
	if err != nil {
		return nil, err
	}
	created := &CreatedGame{ID: result.QuestID, Name: doc.Name, Warnings: orEmpty(result.Warnings)}
	s.settleCreated(ctx, p, created, "Created via "+p.Token.Name)
	return created, nil
}

// settleCreated starts a new game's history and lets the token reach it. The
// game exists by now, so a failure is a warning.
func (s *GameAPIService) settleCreated(ctx context.Context, p Principal, created *CreatedGame, note string) {
	if err := s.history.RecordCreated(ctx, created.ID, p.User.ID, note); err != nil {
		s.logger.ErrorContext(ctx, "game api: recording creation", "quest_id", created.ID, "error", err)
		created.Warnings = append(created.Warnings, "The game was created, but its History could not be started.")
	}
	if err := s.tokens.Grant(ctx, p.Token, created.ID); err != nil {
		s.logger.ErrorContext(ctx, "game api: granting new game", "quest_id", created.ID, "error", err)
		created.Warnings = append(created.Warnings,
			"The game was created, but this token was not given access to it. Do not create it again.")
	}
}

// DuplicateGame makes a new game from a copy of a game or template. Runs are
// not copied, so nothing about players is.
func (s *GameAPIService) DuplicateGame(
	ctx context.Context, p Principal, questID, name string,
) (*CreatedGame, error) {
	if !p.Token.Can(models.ScopeGamesCreate) {
		return nil, ErrAPIScope
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrAPINameRequired
	}
	source, err := s.owned(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	copyQuest := s.copier.DuplicateQuest
	if source.IsTemplate {
		// Templates sit outside the token's games, so this is what reaches them.
		if !p.Token.Can(models.ScopeTemplatesRead) {
			return nil, ErrAPIScope
		}
		copyQuest = s.copier.CreateQuestFromTemplate
	} else if err = s.selected(ctx, p, questID); err != nil {
		return nil, err
	}

	ctx = context.WithoutCancel(ctx)
	quest, err := copyQuest(ctx, p.User, questID, name)
	if err != nil {
		return nil, fmt.Errorf("duplicating the game: %w", err)
	}
	created := &CreatedGame{ID: quest.ID, Name: quest.Name, Warnings: []string{}}
	s.settleCreated(ctx, p, created, fmt.Sprintf("Copied from “%s” via %s", source.Name, p.Token.Name))
	return created, nil
}

// SaveAsTemplate copies a game the token reaches into a new template.
func (s *GameAPIService) SaveAsTemplate(
	ctx context.Context, p Principal, questID, name string,
) (*GameSummary, error) {
	if !p.Token.Can(models.ScopeTemplatesCreate) {
		return nil, ErrAPIScope
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrAPINameRequired
	}
	if _, err := s.writable(ctx, p, questID); err != nil {
		return nil, err
	}
	template, err := s.templates.CreateFromInstance(ctx, p.User.ID, questID, name)
	if err != nil {
		return nil, fmt.Errorf("saving as a template: %w", err)
	}
	return &GameSummary{ID: template.ID, Name: template.Name, Template: true}, nil
}

// MaxPlanNote is in characters. The column holds 255.
const MaxPlanNote = 200

// largePlan is how many objectives and blocks changed are too many to make sense of without a note.
const largePlan = 5

// PlanOptions are what a plan carries besides the change.
type PlanOptions struct {
	// AllowLive asks for a running game's change to be published when applied.
	AllowLive bool
	// Note says what the change does and why, for the person reading History.
	Note string
}

// PlanUpdate works out a change against the game as it is now and says what it
// would do. Only a plan without blockers is signed.
func (s *GameAPIService) PlanUpdate(
	ctx context.Context, p Principal, questID string, change GameChange, opts PlanOptions,
) (*Plan, error) {
	if err := change.check(); err != nil {
		return nil, err
	}
	note := plainLine(opts.Note)
	if utf8.RuneCountInString(note) > MaxPlanNote {
		return nil, ErrAPINoteTooLong
	}
	quest, err := s.changeable(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	// Read before the content, so an edit landing between the two makes the
	// plan stale rather than passing unseen.
	lastEdit, err := s.history.LatestID(ctx, questID)
	if err != nil {
		return nil, err
	}
	current, contentHash, err := s.history.Snapshot(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("reading the game: %w", err)
	}
	work, err := change.result(current)
	if err != nil {
		return nil, err
	}
	currentIdx := indexGameDoc(current)
	plan := &Plan{Changes: []string{}, Warnings: []string{}, Blockers: orEmpty(strictIDs(currentIdx, work))}
	fillOmitted(currentIdx, work)

	lint := game.Lint(work, blocks.Registry())
	plan.Blockers = append(plan.Blockers, describeDiags(lint.Errors)...)
	// A large game has warnings of its own, which would bury those this adds.
	known := game.Lint(current, blocks.Registry()).Warnings
	plan.Warnings = append(plan.Warnings, describeDiags(introducedDiags(lint.Warnings, known))...)

	// After lint, which names unknown fields that parsing a block drops.
	failed, err := parseBlocks(currentIdx, work)
	if err != nil {
		return nil, err
	}
	plan.Blockers = append(plan.Blockers, describeDiags(failed)...)

	workIdx := indexGameDoc(work)
	plan.Warnings = append(plan.Warnings, droppedBlockIDs(currentIdx, workIdx, work)...)
	if err = s.measure(ctx, quest, currentIdx, workIdx, plan); err != nil {
		return nil, err
	}
	if err = s.checkRelease(ctx, questID, opts.AllowLive, plan); err != nil {
		return nil, err
	}

	diffed, err := cloneGameDoc(work)
	if err != nil {
		return nil, err
	}
	withPlaceholders(diffed)
	changes := game.Diff(current, diffed)
	if len(changes) == 0 {
		plan.Summary = "Nothing would change."
		return plan, nil
	}
	plan.Summary, plan.Changes = s.history.Describe(changes)
	if touched := thingsChanged(changes); note == "" && touched >= largePlan {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("This plan changes %d objectives and blocks and has no "+
			"note. Plan it again with a note saying what it does and why, which the game's History will lead with.",
			touched))
	}

	if len(plan.Blockers) > 0 {
		return plan, nil
	}
	return plan, s.sign(plan, change, PlanClaims{
		TokenID: p.Token.ID, QuestID: questID, ContentHash: contentHash,
		LastEdit: lastEdit, AllowLive: opts.AllowLive, Note: note,
	})
}

func (s *GameAPIService) sign(plan *Plan, change GameChange, claims PlanClaims) error {
	var err error
	if claims.ChangeHash, err = change.hash(); err != nil {
		return err
	}
	token, expires, err := s.plans.Sign(claims)
	if err != nil {
		return fmt.Errorf("signing the plan: %w", err)
	}
	plan.PlanToken, plan.ExpiresAt = token, &expires
	return nil
}

// plainLine makes one line of plain text: a History row has no room for
// paragraphs, and unseen characters could disguise or reorder what it says.
// The two joiners stay, as emoji and some scripts are misspelt without them.
func plainLine(text string) string {
	const zeroWidthNonJoiner, zeroWidthJoiner = '\u200c', '\u200d'
	visible := false
	line := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsGraphic(r):
			visible = true
			return r
		case r == zeroWidthNonJoiner, r == zeroWidthJoiner:
			return r
		}
		return -1
	}, text)
	if !visible {
		return ""
	}
	return strings.Join(strings.Fields(line), " ")
}

// thingsChanged counts objectives and blocks, not lines of the summary, which
// gives any number of blocks alike a single line.
func thingsChanged(changes []game.Change) int {
	things := map[string]bool{}
	inside := 0
	for i := range changes {
		change := &changes[i]
		if change.BlockID != "" {
			things["block:"+change.BlockID] = true
			continue
		}
		things["objective:"+change.Unit] = true
		if change.Kind == game.ChangeObjectiveAdded || change.Kind == game.ChangeObjectiveRemoved {
			inside += change.Inside
		}
	}
	return len(things) + inside
}

func (s *GameAPIService) measure(
	ctx context.Context, quest *models.Quest, current, incoming *docIndex, plan *Plan,
) error {
	runs, err := s.runs.Tally(ctx, []string{quest.ID}, time.Now().Add(-playingWithin))
	if err != nil {
		return fmt.Errorf("counting runs: %w", err)
	}
	touched, err := s.blockStates.CountRunsWithProgress(ctx, quest.ID, removedBlocks(current, incoming))
	if err != nil {
		return fmt.Errorf("counting progress on removed blocks: %w", err)
	}
	plan.Damage = PlanDamage{
		Live:                      quest.GetStatus() == models.Active,
		Runs:                      runs[quest.ID],
		RunsWithProgressOnRemoved: touched,
		Undo:                      undoNote,
	}
	return nil
}

// checkRelease stops allow_live publishing a person's unfinished edits.
func (s *GameAPIService) checkRelease(ctx context.Context, questID string, allowLive bool, plan *Plan) error {
	if !plan.Damage.Live {
		return nil
	}
	if !allowLive {
		plan.Warnings = append(plan.Warnings,
			"This game is running: the change is saved, but teams do not see it until it is published.")
		return nil
	}
	pending, err := s.publisher.Pending(ctx, questID)
	if err != nil {
		return fmt.Errorf("finding what is waiting: %w", err)
	}
	if len(pending) > 0 {
		plan.Blockers = append(plan.Blockers, capitalise(ErrAPIUnpublished))
	}
	return nil
}

// ApplyUpdate carries out a plan. It follows Undo's order: lock, record what a
// person left unrecorded so it stays theirs, check nothing changed, write, and
// record the write as one bulk change.
func (s *GameAPIService) ApplyUpdate(
	ctx context.Context, p Principal, questID string, change GameChange, planToken string,
) (*Applied, error) {
	if err := change.check(); err != nil {
		return nil, err
	}
	if _, err := s.changeable(ctx, p, questID); err != nil {
		return nil, err
	}
	claims, err := s.plans.Verify(planToken)
	if err != nil {
		return nil, err
	}
	changeHash, err := change.hash()
	if err != nil {
		return nil, err
	}
	if claims.TokenID != p.Token.ID || claims.QuestID != questID || claims.ChangeHash != changeHash {
		return nil, ErrPlanInvalid
	}

	// An abandoned request must not change the game without recording it.
	ctx = context.WithoutCancel(ctx)
	unlock := s.history.Lock(questID)
	defer unlock()

	// Read before Record, whose entry may hold only what the plan already saw.
	lastEdit, err := s.history.LatestID(ctx, questID)
	if err != nil {
		return nil, err
	}
	if _, err = s.history.Record(ctx, questID, p.User.ID); err != nil {
		return nil, fmt.Errorf("recording earlier edits: %w", err)
	}
	current, contentHash, err := s.history.Snapshot(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("reading the game: %w", err)
	}
	if contentHash != claims.ContentHash || lastEdit != claims.LastEdit {
		return nil, ErrPlanStale
	}
	// Read again under the lock: the game may have started since the plan.
	quest, err := s.quests.GetByID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("loading game: %w", err)
	}
	if err = mayChange(p, quest); err != nil {
		return nil, err
	}
	if quest.GetStatus() == models.Active && claims.AllowLive {
		pending, pendingErr := s.publisher.Pending(ctx, questID)
		if pendingErr != nil {
			return nil, fmt.Errorf("finding what is waiting: %w", pendingErr)
		}
		if len(pending) > 0 {
			return nil, ErrAPIUnpublished
		}
	}

	work, err := change.result(current)
	if err != nil {
		return nil, err
	}
	fillOmitted(indexGameDoc(current), work)
	if _, err = s.importer.ImportUpdate(ctx, p.User.ID, questID, work); err != nil {
		return nil, err
	}
	applied := s.recordApplied(ctx, p, questID, claims.Note, current)
	s.release(ctx, p, quest, claims, applied)
	return applied, nil
}

// recordApplied logs a change already made. A failure here is reported in the
// result: an error would make the caller retry, and the retry would log the
// change as the person's own edit.
func (s *GameAPIService) recordApplied(
	ctx context.Context, p Principal, questID, note string, before *game.GameDoc,
) *Applied {
	applied := &Applied{Changes: []string{}, Added: []AddedItem{}, Undo: "Undo this from the game's History."}
	edit, err := s.history.RecordAs(ctx, questID, p.User.ID, p.Token.Name, note)
	switch {
	case err != nil:
		s.logger.ErrorContext(ctx, "game api: change made but not recorded",
			"quest_id", questID, "token_id", p.Token.ID, "error", err)
		applied.Undo, applied.Warning = "", "The change was made, but could not be recorded in History, so it cannot be undone there "+
			"on its own. Tell the person, and do not apply it again."
	case edit == nil:
		applied.Summary = "Nothing changed."
		return applied
	default:
		applied.HistoryEntryID = edit.ID
	}

	after, _, err := s.history.Snapshot(ctx, questID)
	if err != nil {
		s.logger.ErrorContext(ctx, "game api: reading the changed game", "quest_id", questID, "error", err)
		applied.Summary = "The change was made."
		return applied
	}
	applied.Summary, applied.Changes = s.history.Describe(game.Diff(before, after))
	applied.Added = addedItems(before, after)
	return applied
}

// changeable loads a game the token may change as it is now, running or not.
func (s *GameAPIService) changeable(ctx context.Context, p Principal, questID string) (*models.Quest, error) {
	if !p.Token.Can(models.ScopeGamesUpdate) && !p.Token.Can(models.ScopeGamesUpdateLive) {
		return nil, ErrAPIScope
	}
	quest, err := s.writable(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	return quest, mayChange(p, quest)
}

func mayChange(p Principal, quest *models.Quest) error {
	running := quest.GetStatus() == models.Active
	switch {
	case running && !p.Token.Can(models.ScopeGamesUpdateLive):
		return ErrAPILiveScope
	case !running && !p.Token.Can(models.ScopeGamesUpdate):
		return ErrAPIOnlyLiveScope
	}
	return nil
}

// writable loads a game the principal may act on. The caller checks the scope
// for the action, as none of them implies reading. A template is refused as one before any
// scope is checked, as no permission would let the API change it.
func (s *GameAPIService) writable(ctx context.Context, p Principal, questID string) (*models.Quest, error) {
	quest, err := s.owned(ctx, p, questID)
	if err != nil {
		return nil, err
	}
	if quest.IsTemplate {
		return nil, ErrAPITemplate
	}
	if err := s.selected(ctx, p, questID); err != nil {
		return nil, err
	}
	return quest, nil
}

func describeDiags(diags []game.LintDiag) []string {
	lines := make([]string, len(diags))
	for i, diag := range diags {
		lines[i] = fmt.Sprintf("[%s] %s: %s", diag.Code, diag.Path, diag.Message)
	}
	return lines
}

func capitalise(err error) string {
	msg := err.Error()
	if msg == "" {
		return msg
	}
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
