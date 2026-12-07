//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/usecase"
)

func TestUserRepository(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	ctx := t.Context()
	const email = "test@example.com"
	const hash = "test-hash"
	if _, err := repo.FindByEmail(ctx, email); !errors.Is(err, usecase.ErrUserNotFound) {
		t.Fatalf("find missing user: %v", err)
	}
	user, err := repo.Create(ctx, email, hash)
	if err != nil {
		t.Fatal(err)
	}
	if user.ID == "" || user.CreatedAt.IsZero() || user.Email != email || user.PasswordHash != hash {
		t.Fatalf("unexpected stored user: %+v", user)
	}
	if _, err := repo.Create(ctx, email, "different-test-hash"); !errors.Is(err, usecase.ErrEmailTaken) {
		t.Fatalf("create duplicate user: %v", err)
	}
	if found, err := repo.FindByEmail(ctx, email); err != nil || found != user {
		t.Fatalf("found user = %+v, error = %v", found, err)
	}
	if _, err := repo.Create(ctx, " Test@example.com ", hash); err == nil {
		t.Fatal("stored an unnormalized email")
	}
}
