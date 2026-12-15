package models

import (
	"slices"
	"time"

	"github.com/uptrace/bun"
)

// What a token may do. Each scope allows one thing and implies no other.
const (
	ScopeGamesRead       = "games:read"
	ScopeGamesCreate     = "games:create"
	ScopeGamesUpdate     = "games:update"
	ScopeGamesUpdateLive = "games:update_live"
	ScopeTemplatesRead   = "templates:read"
	ScopeTemplatesCreate = "templates:create"
)

// APITokenScopes are the scopes a token can be given, in the order a form lists them.
func APITokenScopes() []string {
	return []string{
		ScopeGamesRead, ScopeGamesCreate, ScopeGamesUpdate, ScopeGamesUpdateLive,
		ScopeTemplatesRead, ScopeTemplatesCreate,
	}
}

// APIToken lets an agent or script act as the admin who made it, within its
// scopes. A token reaches every game its user has, including ones made later,
// unless AllQuests is false, when it reaches only those in api_token_quests.
type APIToken struct {
	bun.BaseModel `bun:"table:api_tokens"`

	ID     string `bun:"id,pk,type:varchar(36)"`
	UserID string `bun:"user_id,notnull,type:varchar(36)"`
	Name   string `bun:"name,notnull,type:varchar(100)"`
	// Prefix is the start of the token, so a list can tell tokens apart
	// without showing them.
	Prefix string `bun:"prefix,notnull,type:varchar(16)"`
	// Hash is the token's sha256: the token itself is shown once and never kept.
	Hash       string       `bun:"hash,notnull,unique,type:varchar(64)"`
	Scopes     StrArray     `bun:"scopes,notnull,type:text"`
	AllQuests  bool         `bun:"all_quests,notnull"`
	CreatedAt  time.Time    `bun:"created_at,notnull"`
	LastUsedAt bun.NullTime `bun:"last_used_at,nullzero"`
	RevokedAt  bun.NullTime `bun:"revoked_at,nullzero"`

	// QuestIDs is filled by listings, for a token that is not given every game.
	QuestIDs []string `bun:"-"`
}

// Can reports whether the token has a scope.
func (t *APIToken) Can(scope string) bool {
	return slices.Contains(t.Scopes, scope)
}

// Revoked reports whether the token has been withdrawn.
func (t *APIToken) Revoked() bool { return !t.RevokedAt.Time.IsZero() }

// APITokenQuest is one game a token reaches when it is not given all of them.
type APITokenQuest struct {
	bun.BaseModel `bun:"table:api_token_quests"`

	TokenID string `bun:"token_id,pk,type:varchar(36)"`
	QuestID string `bun:"quest_id,pk,type:varchar(36)"`
}
