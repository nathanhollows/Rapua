package services_test

import (
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/uptrace/bun"
)

func TestOpenedAt_OnlyOnceTheQuestHasOpened(t *testing.T) {
	at := func(d time.Duration) *models.Quest {
		return &models.Quest{StartTime: bun.NullTime{Time: time.Now().Add(d)}}
	}

	_, never := services.OpenedAt(&models.Quest{})
	_, scheduled := services.OpenedAt(at(time.Hour))
	opened, ok := services.OpenedAt(at(-time.Hour))

	assert.False(t, never)
	assert.False(t, scheduled)
	assert.True(t, ok)
	assert.WithinDuration(t, time.Now().Add(-time.Hour), opened, time.Minute)
}
