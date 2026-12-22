package blocks

import (
	"html/template"
	"slices"

	"github.com/a-h/templ"
	"github.com/kaugesaar/lucide-go"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/render"
)

func stringToMarkdown(s string) template.HTML {
	md, err := render.MarkdownToHTML(s, nil)
	if err != nil {
		//nolint:gosec // Error message from goldmark, not user input
		return template.HTML(err.Error())
	}

	return md
}

func icon(icon string, attrs templ.Attributes) templ.Component {
	return templ.Raw(lucide.Icon(icon, attrs))
}

// menuOption is one entry in an editor's select menu.
type menuOption struct {
	Value string
	Label string
}

// menuOptions lists a field's labelled values in the order its spec gives,
// with the blank option first. Ranging over the label map directly would
// shuffle the menu on every load.
func menuOptions(block game.SpecProvider, field string, labels map[string]string) []menuOption {
	var order []string
	for _, f := range block.GetSpec().Fields {
		if f.Name == field {
			order = f.Enum
		}
	}
	var options []menuOption
	if label, ok := labels[""]; ok {
		options = append(options, menuOption{"", label})
	}
	for _, value := range order {
		if label, ok := labels[value]; ok {
			options = append(options, menuOption{value, label})
		}
	}
	var rest []string
	for value := range labels {
		if value != "" && !slices.Contains(order, value) {
			rest = append(rest, value)
		}
	}
	slices.Sort(rest)
	for _, value := range rest {
		options = append(options, menuOption{value, labels[value]})
	}
	return options
}
