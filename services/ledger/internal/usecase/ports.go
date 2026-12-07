package usecase

import (
	"context"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

type Reader interface {
	ListBudgets(ctx context.Context, userID string) ([]domain.Budget, error)
	ListTransactions(ctx context.Context, userID string, period domain.DateRange) ([]domain.Transaction, error)
}

// TransactionWriter is valid only during the callback passed to WithinTransaction.
type TransactionWriter interface {
	UpsertBudget(ctx context.Context, userID, category string, limitMinor int64) (budget domain.Budget, created bool, err error)
	CreateTransaction(ctx context.Context, expense domain.Transaction) (domain.Transaction, error)
}

type Transactor interface {
	WithinTransaction(ctx context.Context, write func(TransactionWriter) error) error
}
