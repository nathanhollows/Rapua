package services //nolint:testpackage // the clock is unexported.

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanToken_RoundTrips(t *testing.T) {
	s := NewPlanTokenService([]byte("secret"))
	claims := PlanClaims{TokenID: "t", QuestID: "q", ChangeHash: "d", ContentHash: "c", LastEdit: 98, AllowLive: true,
		Note: "Shorter clues | teams ran late"}

	token, expires, err := s.Sign(claims)
	require.NoError(t, err)
	got, err := s.Verify(token)

	require.NoError(t, err)
	claims.Expires = expires
	assert.Equal(t, claims, got)
}

func TestPlanToken_RefusesWhatItDidNotSign(t *testing.T) {
	s := NewPlanTokenService([]byte("secret"))
	token, _, err := s.Sign(PlanClaims{TokenID: "t", QuestID: "q", ChangeHash: "d", ContentHash: "c"})
	require.NoError(t, err)

	other, _, err := NewPlanTokenService([]byte("another")).Sign(PlanClaims{TokenID: "t", QuestID: "q"})
	require.NoError(t, err)

	encoded, signature, _ := strings.Cut(token, ".")
	otherPayload, _, _ := strings.Cut(other, ".")
	for name, bad := range map[string]string{
		"signed with another key": other,
		"no signature":            encoded,
		"payload swapped":         otherPayload + "." + signature,
		"garbage":                 "not-a-token",
	} {
		_, err := s.Verify(bad)
		assert.ErrorIs(t, err, ErrPlanInvalid, name)
	}
}

func TestPlanToken_Expires(t *testing.T) {
	s := NewPlanTokenService([]byte("secret"))
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	token, _, err := s.Sign(PlanClaims{TokenID: "t"})
	require.NoError(t, err)

	s.now = func() time.Time { return start.Add(planTokenTTL) }
	_, err = s.Verify(token)
	assert.ErrorIs(t, err, ErrPlanExpired)
}

func TestPlanToken_WithoutASecretSignsNothing(t *testing.T) {
	s := NewPlanTokenService(nil)
	_, _, err := s.Sign(PlanClaims{TokenID: "t"})
	require.ErrorIs(t, err, ErrPlanNoKey, "an empty key would let anyone forge a plan")
	_, err = s.Verify("anything.at-all")
	require.ErrorIs(t, err, ErrPlanNoKey)
}
