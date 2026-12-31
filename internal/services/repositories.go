package services

import (
	"context"

	"github.com/uptrace/bun"
)

// publishedCopier gives a new quest its published copy in the same transaction.
type publishedCopier interface {
	CopyTx(ctx context.Context, tx *bun.Tx, questID string) error
}

type copyRecorder interface {
	RecordTx(ctx context.Context, tx *bun.Tx, questID, kind string, copies map[string]string) error
}
