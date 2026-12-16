package blocks

import (
	"fmt"
	"slices"

	"github.com/nathanhollows/Rapua/v8/game"
)

// Block re-exports game.Block; see game package for full documentation.
type Block = game.Block

// BlockContext re-exports game.BlockContext; see game package for full documentation.
type BlockContext = game.BlockContext

// BaseBlock re-exports game.BaseBlock; see game package for full documentation.
type BaseBlock = game.BaseBlock

// PlayerState re-exports game.PlayerState; see game package for full documentation.
type PlayerState = game.PlayerState

// RegisteredBlock re-exports game.RegisteredBlock; see game package for full documentation.
type RegisteredBlock = game.RegisteredBlock

// Blocks re-exports game.Blocks; see game package for full documentation.
type Blocks = game.Blocks

// ErrBlockTypeNotFound is returned when a block type is not registered.
var ErrBlockTypeNotFound = game.ErrBlockTypeNotFound

// FormValueTrue is the string value "true" used in form checkbox comparisons.
const FormValueTrue = game.FormValueTrue

// BlockContext constants re-exported from game/.
const (
	ContextStart           = game.ContextStart
	ContextFinish          = game.ContextFinish
	ContextObjectiveProof  = game.ContextObjectiveProof
	ContextObjectiveReveal = game.ContextObjectiveReveal
)

//nolint:gochecknoglobals // Central block registry pattern requires package-level state
var (
	blockRegistry   = make(map[string]*RegisteredBlock)
	contextRegistry = make(map[BlockContext][]string)
)

// registerBlock is an internal helper to register blocks with their contexts.
func registerBlock(prototype Block, contexts []BlockContext) {
	registration := &RegisteredBlock{
		BlockType:         prototype.GetType(),
		Prototype:         prototype,
		SupportedContexts: contexts,
	}

	blockRegistry[prototype.GetType()] = registration

	// Update context registry
	for _, context := range contexts {
		if contextRegistry[context] == nil {
			contextRegistry[context] = make([]string, 0)
		}
		contextRegistry[context] = append(contextRegistry[context], prototype.GetType())
	}
}

//nolint:gochecknoinits // Block registry initialization requires init for package-level setup
func init() {
	// Content blocks.
	registerBlock(
		&MarkdownBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&AlertBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&ButtonBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&DividerBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&HeaderBlock{},
		[]BlockContext{ContextStart, ContextFinish, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&ImageBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&MapBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(&RandomTextBlock{}, []BlockContext{ContextObjectiveProof, ContextObjectiveReveal})
	registerBlock(
		&ToggleTextBlock{},
		[]BlockContext{ContextStart, ContextFinish, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&YoutubeBlock{},
		[]BlockContext{ContextFinish, ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)

	// Interactive blocks.
	registerBlock(
		&ChecklistBlock{},
		[]BlockContext{ContextStart, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&ChoiceBlock{},
		[]BlockContext{ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&ClueBlock{},
		[]BlockContext{ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(
		&FreeTextBlock{},
		[]BlockContext{ContextFinish, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(&PasswordBlock{}, []BlockContext{ContextObjectiveProof, ContextObjectiveReveal})
	registerBlock(
		&PhotoBlock{},
		[]BlockContext{ContextFinish, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(&PincodeBlock{}, []BlockContext{ContextObjectiveProof, ContextObjectiveReveal})
	registerBlock(&QuizBlock{}, []BlockContext{ContextObjectiveProof, ContextObjectiveReveal})
	registerBlock(
		&ScanBlock{},
		[]BlockContext{ContextObjectiveProof, ContextObjectiveReveal},
	)
	// Proof only. A geofence asks whether the player is standing somewhere,
	// which is a thing to prove rather than a thing to reveal.
	registerBlock(&GeofenceBlock{}, []BlockContext{ContextObjectiveProof})
	registerBlock(
		&RatingBlock{},
		[]BlockContext{ContextFinish, ContextObjectiveProof, ContextObjectiveReveal},
	)
	registerBlock(&SortingBlock{}, []BlockContext{ContextObjectiveProof, ContextObjectiveReveal})

	// System blocks
	registerBlock(&GameStatusAlertBlock{}, []BlockContext{ContextStart})
	registerBlock(&StartGameButtonBlock{}, []BlockContext{ContextStart})
	registerBlock(&TeamNameChangerBlock{}, []BlockContext{ContextStart})
}

// Public API functions

// GetBlocksForContext returns block instances available for a specific context.
func GetBlocksForContext(context BlockContext) Blocks {
	blockTypes := contextRegistry[context]
	if blockTypes == nil {
		return Blocks{}
	}

	blocks := make(Blocks, 0, len(blockTypes))
	for _, blockType := range blockTypes {
		if registration := blockRegistry[blockType]; registration != nil {
			blocks = append(blocks, registration.Prototype)
		}
	}

	return blocks
}

// CanBlockBeUsedInContext checks if a block type can be used in a specific context.
func CanBlockBeUsedInContext(blockType string, context BlockContext) bool {
	registration := blockRegistry[blockType]
	if registration == nil {
		return false
	}

	if slices.Contains(registration.SupportedContexts, context) {
		return true
	}

	return false
}

// NameForType returns empty for an unregistered type.
func NameForType(blockType string) string {
	registration := blockRegistry[blockType]
	if registration == nil {
		return ""
	}
	return registration.Prototype.GetName()
}

// IconSVGForType returns the icon a block type draws itself with, for the
// places that hold a type string rather than a block. Empty for a type nothing
// registered, which a caller renders as nothing rather than guessing.
func IconSVGForType(blockType string) string {
	registration := blockRegistry[blockType]
	if registration == nil {
		return ""
	}
	return registration.Prototype.GetIconSVG()
}

// Registry returns a game.BlockRegistry backed by this package's block registry.
// Used by the linter and import service so they don't need to import blocks/ directly.
func Registry() game.BlockRegistry {
	return &registryImpl{}
}

// GetRegisteredBlocks returns all registered block instances (one per type).
func GetRegisteredBlocks() []RegisteredBlock {
	out := make([]RegisteredBlock, 0, len(blockRegistry))
	for _, reg := range blockRegistry {
		out = append(out, *reg)
	}
	return out
}

// registryImpl implements game.BlockRegistry using the package-level registries.
type registryImpl struct{}

func (r *registryImpl) IsValidType(blockType string) bool {
	return blockRegistry[blockType] != nil
}

func (r *registryImpl) CanUseInContext(blockType string, ctx BlockContext) bool {
	return CanBlockBeUsedInContext(blockType, ctx)
}

func (r *registryImpl) KnownFields(blockType string) []string {
	reg := blockRegistry[blockType]
	if reg == nil {
		return nil
	}
	sp, ok := reg.Prototype.(game.SpecProvider)
	if !ok {
		return nil
	}
	spec := sp.GetSpec()
	names := make([]string, 0, len(spec.Fields))
	for _, f := range spec.Fields {
		names = append(names, f.Name)
	}
	return names
}

// IsInteractive reports whether a block asks something of the player. It reads
// RequiresValidation because that is what the question means: a block the
// player has to satisfy before the context clears.
func (r *registryImpl) IsInteractive(blockType string) bool {
	reg := blockRegistry[blockType]
	if reg == nil {
		return false
	}
	return reg.Prototype.RequiresValidation()
}

func (r *registryImpl) ValidateBlock(blockType, path string, doc game.BlockDoc) ([]game.LintDiag, []game.LintDiag) {
	reg := blockRegistry[blockType]
	if reg == nil {
		return nil, nil
	}
	var errs, warns []game.LintDiag
	if v, ok := reg.Prototype.(game.BlockDocValidator); ok {
		errs, warns = v.ValidateBlockDoc(path, doc)
	}
	if sp, ok := reg.Prototype.(game.SpecProvider); ok {
		reported := map[string]bool{}
		for _, diag := range slices.Concat(errs, warns) {
			reported[diag.Path] = true
		}
		// The block's own word on a field says more than that it is blank.
		for _, diag := range lintFields(path, sp.GetSpec().Fields, doc) {
			if !reported[diag.Path] {
				warns = append(warns, diag)
			}
		}
	}
	return errs, warns
}

func (r *registryImpl) CanSetVars(blockType string) bool {
	reg := blockRegistry[blockType]
	return reg != nil && game.CanSetVars(reg.Prototype)
}

func (r *registryImpl) DocVars(blockType string, doc game.BlockDoc) (game.DocVars, bool) {
	reg := blockRegistry[blockType]
	if reg == nil {
		return game.DocVars{}, false
	}
	if v, ok := reg.Prototype.(game.DocVarsReporter); ok {
		return v.DocVars(doc), true
	}
	return game.DocVars{}, false
}

func CreateFromBaseBlock(baseBlock BaseBlock) (Block, error) { //nolint:funlen
	// Check if block type exists in registry
	registration := blockRegistry[baseBlock.Type]
	if registration == nil {
		return nil, fmt.Errorf("%w: %s", ErrBlockTypeNotFound, baseBlock.Type)
	}

	// Use the existing constructor functions
	switch baseBlock.Type {
	case "text":
		return NewMarkdownBlock(baseBlock), nil
	case "divider":
		return NewDividerBlock(baseBlock), nil
	case "alert":
		return NewAlertBlock(baseBlock), nil
	case "password":
		return NewAnswerBlock(baseBlock), nil
	case scanBlockType:
		return NewScanBlock(baseBlock), nil
	case geofenceBlockType:
		return NewGeofenceBlock(baseBlock), nil
	case "pincode":
		return NewPincodeBlock(baseBlock), nil
	case checklistBlockType:
		return NewChecklistBlock(baseBlock), nil
	case "youtube":
		return NewYoutubeBlock(baseBlock), nil
	case "image":
		return NewImageBlock(baseBlock), nil
	case sortingBlockType:
		return NewSortingBlock(baseBlock), nil
	case quizBlockType:
		return NewQuizBlock(baseBlock), nil
	case "clue":
		return NewClueBlock(baseBlock), nil
	case "button":
		return NewButtonBlock(baseBlock), nil
	case "random_text":
		return NewRandomTextBlock(baseBlock), nil
	case "free_text":
		return NewFreeTextBlock(baseBlock), nil
	case "photo":
		return NewPhotoBlock(baseBlock), nil
	case "header":
		return NewHeaderBlock(baseBlock), nil
	case "team_name":
		return NewTeamNameChangerBlock(baseBlock), nil
	case "game_status":
		return NewGameStatusAlertBlock(baseBlock), nil
	case "start_button":
		return NewStartGameButtonBlock(baseBlock), nil
	case "rating":
		return NewRatingBlock(baseBlock), nil
	case "toggle_text":
		return NewToggleTextBlock(baseBlock), nil
	case mapBlockType:
		return NewMapBlock(baseBlock), nil
	case "choice":
		return NewChoiceBlock(baseBlock), nil
	default:
		return nil, fmt.Errorf("%w: %s", ErrBlockTypeNotFound, baseBlock.Type)
	}
}

// NewMarkdownBlock creates a new markdown block instance.
func NewMarkdownBlock(base BaseBlock) *MarkdownBlock {
	return &MarkdownBlock{
		BaseBlock: base,
	}
}

func NewDividerBlock(base BaseBlock) *DividerBlock {
	return &DividerBlock{
		BaseBlock: base,
	}
}

func NewAlertBlock(base BaseBlock) *AlertBlock {
	return &AlertBlock{
		BaseBlock: base,
	}
}

func NewScanBlock(base BaseBlock) *ScanBlock {
	return &ScanBlock{
		BaseBlock: base,
	}
}

func NewGeofenceBlock(base BaseBlock) *GeofenceBlock {
	return &GeofenceBlock{
		BaseBlock: base,
	}
}

func NewAnswerBlock(base BaseBlock) *PasswordBlock {
	return &PasswordBlock{
		BaseBlock: base,
	}
}

func NewPincodeBlock(base BaseBlock) *PincodeBlock {
	return &PincodeBlock{
		BaseBlock: base,
	}
}

func NewChecklistBlock(base BaseBlock) *ChecklistBlock {
	return &ChecklistBlock{
		BaseBlock: base,
	}
}

func NewYoutubeBlock(base BaseBlock) *YoutubeBlock {
	return &YoutubeBlock{
		BaseBlock: base,
	}
}

func NewImageBlock(base BaseBlock) *ImageBlock {
	return &ImageBlock{
		BaseBlock: base,
	}
}

func NewSortingBlock(base BaseBlock) *SortingBlock {
	return &SortingBlock{
		BaseBlock: base,
	}
}

func NewClueBlock(base BaseBlock) *ClueBlock {
	return &ClueBlock{
		BaseBlock: base,
	}
}

func NewButtonBlock(base BaseBlock) *ButtonBlock {
	return &ButtonBlock{
		BaseBlock: base,
	}
}

func NewRandomTextBlock(base BaseBlock) *RandomTextBlock {
	return &RandomTextBlock{
		BaseBlock: base,
	}
}

func NewFreeTextBlock(base BaseBlock) *FreeTextBlock {
	return &FreeTextBlock{
		BaseBlock: base,
	}
}

func NewPhotoBlock(base BaseBlock) *PhotoBlock {
	return &PhotoBlock{
		BaseBlock: base,
	}
}

func NewHeaderBlock(base BaseBlock) *HeaderBlock {
	return &HeaderBlock{
		BaseBlock: base,
	}
}

func NewTeamNameChangerBlock(base BaseBlock) *TeamNameChangerBlock {
	return &TeamNameChangerBlock{
		BaseBlock: base,
	}
}

func NewGameStatusAlertBlock(base BaseBlock) *GameStatusAlertBlock {
	return &GameStatusAlertBlock{
		BaseBlock:     base,
		ShowCountdown: true,
	}
}

func NewStartGameButtonBlock(base BaseBlock) *StartGameButtonBlock {
	return &StartGameButtonBlock{
		BaseBlock: base,
	}
}

func NewRatingBlock(base BaseBlock) *RatingBlock {
	return &RatingBlock{
		BaseBlock: base,
	}
}

func NewToggleTextBlock(base BaseBlock) *ToggleTextBlock {
	return &ToggleTextBlock{
		BaseBlock: base,
	}
}

func NewMapBlock(base BaseBlock) *MapBlock {
	return &MapBlock{
		BaseBlock: base,
	}
}
