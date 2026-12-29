package repositories

import (
	"context"

	"github.com/nathanhollows/Rapua/v8/internal/contextkeys"
)

// readsPublished marks a repository as serving teams. Previews are exempt so
// that an owner can try edits before publishing them.
type readsPublished bool

// table keeps the caller's alias so that the rest of the query works against
// either copy.
func (published readsPublished) table(ctx context.Context, name, alias string) string {
	if bool(published) && ctx.Value(contextkeys.PreviewKey) == nil {
		name = "published_" + name
	}
	return name + " AS " + alias
}
