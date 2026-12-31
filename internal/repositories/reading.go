package repositories

import "context"

// ShowsEdits reports whether a request may see edits not yet published, as an
// owner's preview does.
type ShowsEdits func(context.Context) bool

// reading says which copy of a quest a repository reads.
type reading struct {
	published  bool
	showsEdits ShowsEdits
}

// table keeps the caller's alias so that the rest of the query works against
// either copy.
func (r reading) table(ctx context.Context, name, alias string) string {
	if r.published && (r.showsEdits == nil || !r.showsEdits(ctx)) {
		name = "published_" + name
	}
	return name + " AS " + alias
}
