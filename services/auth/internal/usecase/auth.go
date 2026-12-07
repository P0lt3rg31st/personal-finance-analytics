package usecase

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/domain"
)

var (
	ErrInvalidEmail       = errors.New("invalid email")
	ErrInvalidPassword    = errors.New("password must be between 8 and 72 bytes")
	ErrInvalidCredentials = errors.New("invalid credentials")
)

type PasswordHasher interface {
	Hash(password string) (string, error)
	Matches(hash, password string) bool
}

type TokenIssuer interface {
	Issue(userID string) (string, error)
}

type Auth struct {
	users     UserRepository
	passwords PasswordHasher
	tokens    TokenIssuer
	dummyHash string
}

func NewAuth(users UserRepository, passwords PasswordHasher, tokens TokenIssuer) (*Auth, error) {
	// Keep the bcrypt cost comparable for an unknown email and a wrong password.
	dummyHash, err := passwords.Hash("unused password for unknown accounts")
	if err != nil {
		return nil, fmt.Errorf("initialize password hashing: %w", err)
	}
	return &Auth{users: users, passwords: passwords, tokens: tokens, dummyHash: dummyHash}, nil
}

func (a *Auth) Register(ctx context.Context, email, password string) (domain.User, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return domain.User{}, err
	}
	if !validPassword(password) {
		return domain.User{}, ErrInvalidPassword
	}
	hash, err := a.passwords.Hash(password)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash password: %w", err)
	}
	return a.users.Create(ctx, email, hash)
}

func (a *Auth) Login(ctx context.Context, email, password string) (string, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return "", err
	}
	if !validPassword(password) {
		return "", ErrInvalidPassword
	}
	user, err := a.users.FindByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		a.passwords.Matches(a.dummyHash, password)
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}
	if !a.passwords.Matches(user.PasswordHash, password) {
		return "", ErrInvalidCredentials
	}
	return a.tokens.Issue(user.ID)
}

func normalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if len(email) == 0 || len(email) > 254 {
		return "", ErrInvalidEmail
	}
	for _, ch := range email {
		if ch < '!' || ch > '~' {
			return "", ErrInvalidEmail
		}
	}
	email = strings.ToLower(email)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return "", ErrInvalidEmail
	}
	return email, nil
}

func validPassword(password string) bool {
	return len(password) >= 8 && len(password) <= 72
}
