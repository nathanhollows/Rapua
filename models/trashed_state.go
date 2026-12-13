package models

import (
	"encoding/json"
	"time"

	"github.com/uptrace/bun"
)

const (
	TrashedBlockState        = "block_state"
	TrashedContextCompletion = "context_completion"
	TrashedSectionFinish     = "section_finish"
	TrashedUploadLink        = "upload_link"
)

// TrashedState keeps run progress for a deleted block or objective so an undo
// can restore it. It references the run so deleting a team also deletes this.
type TrashedState struct {
	bun.BaseModel `bun:"table:trashed_state"`

	ID      int64  `bun:"id,pk,autoincrement"`
	QuestID string `bun:"quest_id,notnull,type:varchar(36)"`
	// RunCode is empty for an upload link, which belongs to no run.
	RunCode string `bun:"run_code,nullzero"`
	Kind    string `bun:"kind,notnull,type:varchar(32)"`
	// RefID has no foreign key because its target is deleted.
	RefID     string          `bun:"ref_id,notnull,type:varchar(36)"`
	Data      json.RawMessage `bun:"data,notnull,type:jsonb"`
	TrashedAt time.Time       `bun:"trashed_at,nullzero,notnull,default:current_timestamp"`
}
