package templates

import (
	"html/template"
	"strings"
	"time"

	"github.com/a-h/templ"
	lucide "github.com/kaugesaar/lucide-go"
	"github.com/nathanhollows/Rapua/v8/internal/render"
)

func icon(name string, attrs templ.Attributes) templ.Component {
	if paths, ok := brandIcons[name]; ok {
		// Drawn inside lucide's own frame, so attributes apply exactly as they
		// do to every other icon.
		frame := string(lucide.Icon("square", attrs))
		frame = frame[:strings.Index(frame, ">")+1] + paths + "</svg>"
		return templ.Raw(frame)
	}
	return templ.Raw(lucide.Icon(name, attrs))
}

// brandIcons are logos lucide dropped (it no longer ships brand marks), kept
// as its last drawings of them so the contact page still names each place.
var brandIcons = map[string]string{
	"github":   `<path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4" /> <path d="M9 18c-4.51 2-5-2-7-2" />`,
	"linkedin": `<path d="M16 8a6 6 0 0 1 6 6v7h-4v-7a2 2 0 0 0-2-2 2 2 0 0 0-2 2v7h-4v-7a6 6 0 0 1 6-6z" /> <rect width="4" height="12" x="2" y="9" /> <circle cx="4" cy="4" r="2" />`,
}

func currYear() string {
	return time.Now().Format("2006")
}

func stringToMarkdown(s string) template.HTML {
	md, err := render.MarkdownToHTMLFull(s)
	if err != nil {
		//nolint:gosec // Error message from goldmark, not user input
		return template.HTML(err.Error())
	}

	return md
}
