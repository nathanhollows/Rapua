package models

import (
	"encoding/json"
	"time"

	"github.com/uptrace/bun"
)

// QuestPublication records one time a quest's published copy changed.
type QuestPublication struct {
	bun.BaseModel `bun:"table:quest_publications"`

	ID        int64     `bun:"id,pk,autoincrement"`
	QuestID   string    `bun:"quest_id"`
	UserID    string    `bun:"user_id"`
	CreatedAt time.Time `bun:"created_at"`
	Reason    string    `bun:"reason"`
	// Open is whether the quest was open to teams at the time.
	Open bool `bun:"open"`
	// Changed lists the ids of the objectives and pages whose content differs
	// from the copy before. Moving or reordering alone does not count.
	Changed json.RawMessage `bun:"changed"`
	// Doc is the gzipped document that was published.
	Doc []byte `bun:"doc"`
}
