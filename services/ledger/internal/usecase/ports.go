package usecase

import (
	"context"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

type Reader interface {
	BudgetReader
	TransactionReader
}

type TransactionReader interface {
	ListTransactions(ctx context.Context, userID string, period domain.DateRange) ([]domain.Transaction, error)
}

type BudgetReader interface {
	ListBudgets(ctx context.Context, userID string) ([]domain.Budget, error)
}

type ReportReader interface {
	CategorySpending(ctx context.Context, userID string, from, to time.Time) ([]domain.CategorySpending, error)
}

type VersionedReportReader interface {
	ReportReader
	ReportVersion(ctx context.Context, userID string) (string, error)
}

type ReportCache interface {
	Get(ctx context.Context, key string) (domain.Summary, bool, error)
	Set(ctx context.Context, key string, summary domain.Summary) error
}

// TransactionWriter is valid only during the callback passed to WithinTransaction.
type TransactionWriter interface {
	// LockCategory serializes writes for the same user and normalized category
	// until the transaction ends. UpsertBudget acquires it before writing.
	LockCategory(ctx context.Context, userID, category string) error
	UpsertBudget(ctx context.Context, userID, category string, limitMinor int64) (budget domain.Budget, created bool, err error)
	ExceedsBudget(ctx context.Context, expense domain.Transaction, monthStart, nextMonth time.Time) (bool, error)
	CreateTransaction(ctx context.Context, expense domain.Transaction) (domain.Transaction, error)
}

type Transactor interface {
	WithinTransaction(ctx context.Context, write func(TransactionWriter) error) error
}
