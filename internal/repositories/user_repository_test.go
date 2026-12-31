package repositories_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/nathanhollows/Rapua/v8/internal/db"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupUserRepo(t *testing.T) (repositories.UserRepository, db.Transactor, func()) {
	t.Helper()
	dbc, cleanup := setupDB(t)

	transactor := db.NewTransactor(dbc)

	userRepository := repositories.NewUserRepository(dbc)
	return userRepository, transactor, cleanup
}

func TestUserRepository_Create(t *testing.T) {
	repo, _, cleanup := setupUserRepo(t)
	defer cleanup()
	ctx := context.Background()

	user := &models.User{
		Name:     gofakeit.Name(),
		Email:    gofakeit.Email(),
		Password: gofakeit.Password(true, true, true, true, true, 12),
		Provider: "local",
	}

	err := repo.Create(ctx, user)
	require.NoError(t, err)
	require.NotEmpty(t, user.ID)
}

func TestUserRepository_GetUserByEmail(t *testing.T) {
	repo, _, cleanup := setupUserRepo(t)
	defer cleanup()
	ctx := context.Background()

	// Seed user
	user := &models.User{
		Name:     gofakeit.Name(),
		Email:    gofakeit.Email(),
		Password: gofakeit.Password(true, true, true, true, true, 12),
		Provider: "local",
	}
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Test GetUserByEmail
	fetchedUser, err := repo.GetByEmail(ctx, user.Email)
	require.NoError(t, err)
	assert.Equal(t, user.Email, fetchedUser.Email)
	assert.Equal(t, user.Name, fetchedUser.Name)
}

func TestUserRepository_Update(t *testing.T) {
	repo, _, cleanup := setupUserRepo(t)
	defer cleanup()
	ctx := context.Background()

	// Seed user
	user := &models.User{
		Name:     gofakeit.Name(),
		Email:    gofakeit.Email(),
		Password: gofakeit.Password(true, true, true, true, true, 12),
		Provider: "local",
	}
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Update user

	// // ID is immutable
	// // Provider is immutable
	// "name",
	// "email_token",
	// "email_token_expiry",
	// "email_verified",
	// "password",
	// "current_quest_id",
	// "updated_at").

	newName := gofakeit.Name()
	newEmailToken := gofakeit.UUID()
	newEmailTokenExpiry := sql.NullTime{
		Time:  time.Now().Add(time.Hour * 24).UTC(),
		Valid: true,
	}
	newEmailVerified := gofakeit.Bool()
	newPassword := gofakeit.Password(true, true, true, true, true, 12)

	user.Name = newName
	user.EmailToken = newEmailToken
	user.EmailTokenExpiry = newEmailTokenExpiry
	user.EmailVerified = newEmailVerified
	user.Password = newPassword

	err = repo.Update(ctx, user)
	require.NoError(t, err)

	// Verify update
	fetchedUser, err := repo.GetByEmail(ctx, user.Email)
	require.NoError(t, err)
	assert.Equal(t, newName, fetchedUser.Name)
	assert.Equal(t, newEmailToken, fetchedUser.EmailToken)
	require.NotEqual(t, user.EmailTokenExpiry, fetchedUser.EmailTokenExpiry)
	assert.Equal(t, newEmailVerified, fetchedUser.EmailVerified)
	assert.Equal(t, newPassword, fetchedUser.Password)
}

func TestUserRepository_FindUserByID(t *testing.T) {
	repo, _, cleanup := setupUserRepo(t)
	defer cleanup()
	ctx := context.Background()

	// Seed user
	user := &models.User{
		Name:     gofakeit.Name(),
		Email:    gofakeit.Email(),
		Password: gofakeit.Password(true, true, true, true, true, 12),
		Provider: "local",
	}
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Test FindUserByID
	fetchedUser, err := repo.GetByID(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, user.ID, fetchedUser.ID)
	assert.Equal(t, user.Email, fetchedUser.Email)
}

func TestUserRepository_GetUserByEmailAndProvider(t *testing.T) {
	repo, _, cleanup := setupUserRepo(t)
	defer cleanup()
	ctx := context.Background()

	// Seed user
	user := &models.User{
		Name:     gofakeit.Name(),
		Email:    gofakeit.Email(),
		Password: gofakeit.Password(true, true, true, true, true, 12),
		Provider: "local",
	}
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Test GetUserByEmailAndProvider
	fetchedUser, err := repo.GetByEmailAndProvider(ctx, user.Email, "local")
	require.NoError(t, err)
	assert.Equal(t, user.Email, fetchedUser.Email)
	assert.Equal(t, user.Provider, fetchedUser.Provider)
}

func TestUserRepository_Delete(t *testing.T) {
	repo, transactor, cleanup := setupUserRepo(t)
	defer cleanup()
	ctx := context.Background()

	// Seed user
	user := &models.User{
		Name:     gofakeit.Name(),
		Email:    gofakeit.Email(),
		Password: gofakeit.Password(true, true, true, true, true, 12),
		Provider: "local",
	}
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Delete user
	tx, err := transactor.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deleteErr := repo.Delete(ctx, tx, user.ID)
	require.NoError(t, deleteErr)
	if commitErr := tx.Commit(); commitErr != nil {
		t.Fatal(commitErr)
	}

	// Verify user is deleted
	fetchedUser, err := repo.GetByEmail(ctx, user.Email)
	require.Error(t, err)
	assert.Empty(t, fetchedUser)
}

func TestUserRepository_QuestsComeLastEditedFirst(t *testing.T) {
	dbc, cleanup := setupDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := repositories.NewUserRepository(dbc)

	user := &models.User{ID: gofakeit.UUID(), Email: gofakeit.Email(), Provider: "local"}
	require.NoError(t, repo.Create(ctx, user))

	day := func(d int) time.Time { return time.Date(2026, time.January, d, 0, 0, 0, 0, time.UTC) }
	quests := []models.Quest{
		{ID: "old", UserID: user.ID, CreatedAt: day(1)},
		{ID: "new", UserID: user.ID, CreatedAt: day(3)},
		{ID: "edited", UserID: user.ID, CreatedAt: day(2)},
	}
	_, err := dbc.NewInsert().Model(&quests).Exec(ctx)
	require.NoError(t, err)
	_, err = dbc.NewInsert().Model(&models.QuestEdit{QuestID: "edited", CreatedAt: day(4)}).Exec(ctx)
	require.NoError(t, err)

	fetched, err := repo.GetByID(ctx, user.ID)
	require.NoError(t, err)

	ids := make([]string, len(fetched.Quests))
	for i, q := range fetched.Quests {
		ids[i] = q.ID
	}
	assert.Equal(t, []string{"edited", "new", "old"}, ids)
	assert.True(t, fetched.Quests[0].LastEdited.Equal(day(4)), "the last edit is read back")
	assert.True(t, fetched.Quests[1].LastEdited.IsZero(), "no history, no date")
}
