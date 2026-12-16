package models

import (
	"encoding/json"
	"time"

	"github.com/uptrace/bun"
)

// QuestEdit is append-only apart from consolidation: an undo adds an entry.
type QuestEdit struct {
	ID        int64     `bun:"id,pk,autoincrement"`
	QuestID   string    `bun:"quest_id,notnull,type:varchar(36)"`
	UserID    string    `bun:"user_id,notnull,type:varchar(36)"`
	CreatedAt time.Time `bun:"created_at,notnull"`

	Hash    string          `bun:"hash,notnull,type:varchar(64)"`
	Changes json.RawMessage `bun:"changes,notnull,type:jsonb"`
	Undoes  *int64          `bun:"undoes"`
	// Merged exceeds one when consolidation has folded edits into this entry.
	Merged int `bun:"merged,nullzero,notnull,default:1"`
	// FirstAt is when a merged entry's first edit was made, as CreatedAt is its
	// last. It is zero for an entry that was never merged.
	FirstAt time.Time `bun:"first_at,nullzero"`
	// Abandoned marks a run its author put back as it was. Changes then holds
	// the run's first step, so what was tried is still known, and the history
	// leaves it out as there is nothing to undo.
	Abandoned bool `bun:"abandoned,notnull,default:false"`
	// Note describes an entry with no changes, or says in its author's words what
	// a bulk change was for.
	Note string `bun:"note,notnull,type:varchar(255)"`
	// Via names the API token that made a bulk change. Such an entry never
	// stacks or merges, so it is undone whole.
	Via string `bun:"via,notnull,type:varchar(100)"`
}

// QuestEditState holds the only stored document: the one the next edit is diffed
// against.
type QuestEditState struct {
	bun.BaseModel `bun:"table:quest_edit_state"`

	QuestID string `bun:"quest_id,pk,type:varchar(36)"`
	EditID  int64  `bun:"edit_id,notnull"`
	Hash    string `bun:"hash,notnull,type:varchar(64)"`
	// Doc is gzipped.
	Doc []byte `bun:"doc,notnull,type:blob"`
}
