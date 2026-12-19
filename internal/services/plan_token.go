package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
)

const (
	planTokenVersion = "v3"
	planTokenTTL     = 30 * time.Minute
	planTokenFields  = 9
)

var (
	// ErrPlanInvalid is a plan token that was tampered with, or belongs to
	// another token, game or document.
	ErrPlanInvalid = errors.New("this plan does not match; plan the change again")
	// ErrPlanExpired is a plan older than planTokenTTL.
	ErrPlanExpired = errors.New("this plan has expired; plan the change again")
	// ErrPlanNoKey is a server that cannot sign plans, so cannot change games.
	ErrPlanNoKey = errors.New("this server cannot change games until SESSION_KEY is set")
)

// PlanClaims is what a plan token binds: who planned what, against which
// content, and whether they asked to change a running game. LastEdit is the
// newest history entry: undoing an applied plan brings its content back, so
// the content alone would let the same plan redo what a person undid.
type PlanClaims struct {
	TokenID     string
	QuestID     string
	ChangeHash  string
	ContentHash string
	LastEdit    int64
	AllowLive   bool
	// Note goes into the History entry, so it is fixed when the change is planned.
	Note    string
	Expires time.Time
}

// PlanTokenService signs plans so apply can trust one without storing it.
type PlanTokenService struct {
	key []byte
	now func() time.Time
}

// NewPlanTokenService derives its own key so a plan token can never pass for
// any other signed value made from the same secret.
func NewPlanTokenService(secret []byte) *PlanTokenService {
	var key []byte
	if len(secret) > 0 {
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte("rapua/api-plan/v1"))
		key = mac.Sum(nil)
	}
	return &PlanTokenService{key: key, now: time.Now}
}

// Sign issues a token for the claims, expiring planTokenTTL from now.
func (s *PlanTokenService) Sign(claims PlanClaims) (string, time.Time, error) {
	if len(s.key) == 0 {
		return "", time.Time{}, ErrPlanNoKey
	}
	expires := s.now().Add(planTokenTTL).UTC().Truncate(time.Second)
	allow := "0"
	if claims.AllowLive {
		allow = "1"
	}
	payload := strings.Join([]string{
		planTokenVersion, claims.TokenID, claims.QuestID, claims.ChangeHash, claims.ContentHash, allow,
		strconv.FormatInt(expires.Unix(), 10), strconv.FormatInt(claims.LastEdit, 10),
		claims.Note,
	}, "|")
	token := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + s.sign(payload)
	return token, expires, nil
}

// Verify checks the signature before anything else, so an altered token says
// only that it is invalid.
func (s *PlanTokenService) Verify(token string) (PlanClaims, error) {
	if len(s.key) == 0 {
		return PlanClaims{}, ErrPlanNoKey
	}
	encoded, signature, ok := strings.Cut(token, ".")
	if !ok {
		return PlanClaims{}, ErrPlanInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return PlanClaims{}, ErrPlanInvalid
	}
	payload := string(raw)
	if !hmac.Equal([]byte(signature), []byte(s.sign(payload))) {
		return PlanClaims{}, ErrPlanInvalid
	}

	// The note comes last, and may hold the separator.
	parts := strings.SplitN(payload, "|", planTokenFields)
	if len(parts) != planTokenFields || parts[0] != planTokenVersion {
		return PlanClaims{}, ErrPlanInvalid
	}
	expiry, err := strconv.ParseInt(parts[6], 10, 64)
	if err != nil {
		return PlanClaims{}, ErrPlanInvalid
	}
	lastEdit, err := strconv.ParseInt(parts[7], 10, 64)
	if err != nil {
		return PlanClaims{}, ErrPlanInvalid
	}
	claims := PlanClaims{
		TokenID: parts[1], QuestID: parts[2], ChangeHash: parts[3], ContentHash: parts[4],
		LastEdit: lastEdit, AllowLive: parts[5] == "1", Note: parts[8], Expires: time.Unix(expiry, 0).UTC(),
	}
	if !s.now().Before(claims.Expires) {
		return PlanClaims{}, ErrPlanExpired
	}
	return claims, nil
}

func (s *PlanTokenService) sign(payload string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// HashGameDoc hashes the parsed document, not the bytes sent, so a client that
// re-encodes the same document still matches its plan.
func HashGameDoc(doc *game.GameDoc) (string, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("encoding document: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
