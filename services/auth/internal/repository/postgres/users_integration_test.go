//go:build integration

package postgres_test

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/password"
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

func TestAuthWithPostgres(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("JWT_SECRET", hex.EncodeToString(key))
	t.Setenv("JWT_TTL", "1h")
	tokens, err := jwtauth.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	hasher := password.Bcrypt{}
	auth, err := usecase.NewAuth(repo, hasher, tokens)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	const loginPassword = "test-account-password"
	alice, err := auth.Register(ctx, " Alice@example.com ", loginPassword)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := auth.Register(ctx, "bob@example.com", loginPassword)
	if err != nil {
		t.Fatal(err)
	}
	if alice.ID == bob.ID || alice.PasswordHash == bob.PasswordHash {
		t.Fatal("accounts share an ID or a password hash")
	}
	if _, err := auth.Register(ctx, "ALICE@example.com", "different-password"); !errors.Is(err, usecase.ErrEmailTaken) {
		t.Fatalf("normalized duplicate error: %v", err)
	}
	found, err := repo.FindByEmail(ctx, "alice@example.com")
	if err != nil || found.Email != "alice@example.com" || found.PasswordHash == loginPassword || !hasher.Matches(found.PasswordHash, loginPassword) {
		t.Fatal("the database did not preserve the normalized account and bcrypt hash")
	}
	for _, account := range []struct{ email, id string }{{alice.Email, alice.ID}, {bob.Email, bob.ID}} {
		token, err := auth.Login(ctx, account.email, loginPassword)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := tokens.Verify(token); err != nil || id != account.id {
			t.Fatalf("unexpected identity for %s, error = %v", account.email, err)
		}
	}
}
