package usecase

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

var (
	ErrInvalidUserID     = errors.New("a valid user ID is required")
	ErrInvalidCategory   = errors.New("category must have 1 to 100 characters after normalization and contain no NUL")
	ErrInvalidLimitMinor = errors.New("limit_minor must be positive")
	userIDPattern        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

type Budgets struct {
	reader     BudgetReader
	transactor Transactor
}

func NewBudgets(reader BudgetReader, transactor Transactor) *Budgets {
	return &Budgets{reader: reader, transactor: transactor}
}

func (b *Budgets) Upsert(ctx context.Context, userID, category string, limitMinor int64) (domain.Budget, bool, error) {
	if !validUserID(userID) {
		return domain.Budget{}, false, ErrInvalidUserID
	}
	category, err := normalizeCategory(category)
	if err != nil {
		return domain.Budget{}, false, err
	}
	if limitMinor <= 0 {
		return domain.Budget{}, false, ErrInvalidLimitMinor
	}

	var budget domain.Budget
	var created bool
	err = b.transactor.WithinTransaction(ctx, func(writer TransactionWriter) error {
		var err error
		budget, created, err = writer.UpsertBudget(ctx, userID, category, limitMinor)
		return err
	})
	if err != nil {
		return domain.Budget{}, false, err
	}
	return budget, created, nil
}

func (b *Budgets) List(ctx context.Context, userID string) ([]domain.Budget, error) {
	if !validUserID(userID) {
		return nil, ErrInvalidUserID
	}
	return b.reader.ListBudgets(ctx, userID)
}

func validUserID(userID string) bool {
	return userIDPattern.MatchString(userID) && userID != "00000000-0000-0000-0000-000000000000"
}

func normalizeCategory(category string) (string, error) {
	if !utf8.ValidString(category) || strings.ContainsRune(category, 0) {
		return "", ErrInvalidCategory
	}
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "" || utf8.RuneCountInString(category) > 100 {
		return "", ErrInvalidCategory
	}
	return category, nil
}
