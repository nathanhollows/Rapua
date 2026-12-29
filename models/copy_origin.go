package models

import "github.com/uptrace/bun"

const (
	CopyOfQuest     = "quest"
	CopyOfObjective = "objective"
	CopyOfBlock     = "block"
)

type CopyOrigin struct {
	bun.BaseModel `bun:"table:copy_origins"`

	ID      string `bun:"id,pk"`
	QuestID string `bun:"quest_id"`
	Kind    string `bun:"kind"`
	// OriginID is the immediate source for a quest, but the first recorded
	// original for an objective or block, so distant copies still match.
	OriginID string `bun:"origin_id"`
}
