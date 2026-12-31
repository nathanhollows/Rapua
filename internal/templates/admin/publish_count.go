package templates

import "context"

type waitingCountKey struct{}

// WithWaitingCount saves every page passing the count through. count is costly,
// so it only runs if the nav is drawn.
func WithWaitingCount(ctx context.Context, count func(context.Context) int) context.Context {
	return context.WithValue(ctx, waitingCountKey{}, count)
}

func waitingCount(ctx context.Context) int {
	count, ok := ctx.Value(waitingCountKey{}).(func(context.Context) int)
	if !ok {
		return 0
	}
	return count(ctx)
}
