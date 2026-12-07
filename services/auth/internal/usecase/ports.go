package usecase

import (
	"context"
	"errors"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/domain"
)

var (
	ErrEmailTaken   = errors.New("email already registered")
	ErrUserNotFound = errors.New("user not found")
)

// UserRepository stores users by normalized email.
type UserRepository interface {
	Create(ctx context.Context, email, passwordHash string) (domain.User, error)
	FindByEmail(ctx context.Context, email string) (domain.User, error)
}
