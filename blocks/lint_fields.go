package blocks

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nathanhollows/Rapua/v8/game"
)

const (
	fieldTypeList     = "list"
	fieldTypeMarkdown = "markdown"
	styleAccent       = "accent"
	styleDefaultLabel = "Default"
)

// codeCannotBeCompleted marks a block no player can ever complete.
const codeCannotBeCompleted = "CANNOT_BE_COMPLETED"

// lintFields checks a block document against its spec. It warns, never errs: a
// block starts out blank in the editor, and an error would stop every other
// change to a game with one unfinished block.
func lintFields(path string, fields []game.FieldSpec, doc map[string]any) []game.LintDiag {
	var warns []game.LintDiag
	for i := range fields {
		field := &fields[i]
		fieldPath := path + "." + field.Name
		value := doc[field.Name]
		if isBlank(value) {
			if field.Required && blankMatters(field.Type) {
				warns = append(warns, game.LintDiag{
					Path: fieldPath, Code: "MISSING_REQUIRED_FIELD",
					Message: fmt.Sprintf("%q is required, and is missing or blank", field.Name),
				})
			}
			continue
		}
		if text, ok := value.(string); ok && len(field.Enum) > 0 && !slices.Contains(field.Enum, text) {
			warns = append(warns, game.LintDiag{
				Path: fieldPath, Code: "UNKNOWN_VALUE",
				Message: fmt.Sprintf("%q is not a value %q takes; use one of %s",
					text, field.Name, strings.Join(field.Enum, ", ")),
			})
		}
		items, ok := value.([]any)
		if !ok || field.Items == nil {
			continue
		}
		for n, item := range items {
			if object, isObject := item.(map[string]any); isObject {
				warns = append(warns, lintFields(fmt.Sprintf("%s[%d]", fieldPath, n), field.Items.Fields, object)...)
			}
		}
	}
	return warns
}

// blankMatters leaves out numbers and switches, where an omitted zero or false
// is an ordinary value.
func blankMatters(fieldType string) bool {
	return fieldType == "string" || fieldType == fieldTypeMarkdown || fieldType == fieldTypeList
}

func isBlank(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	}
	return false
}
