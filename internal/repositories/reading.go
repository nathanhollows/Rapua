package repositories

import (
	"context"

	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
)

// readsPublished makes a repository read the copy teams play rather than the one
// being edited. Previews still read the editor's, so that an owner can try edits
// before publishing them.
type readsPublished bool

// table names what to read in place of an editor table, under the alias the
// query already refers to it by.
func (published readsPublished) table(ctx context.Context, name, alias string) string {
	if bool(published) && ctx.Value(contextkeys.PreviewKey) == nil {
		name = "published_" + name
	}
	return name + " AS " + alias
}
