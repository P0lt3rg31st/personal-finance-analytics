package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
}

var (
	_ usecase.Reader     = (*Repository)(nil)
	_ usecase.Transactor = (*Repository)(nil)
)

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) WithinTransaction(ctx context.Context, write func(usecase.TransactionWriter) error) error {
	return pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return write(transactionWriter{tx: tx})
	})
}

const budgetColumns = `user_id::text, category, limit_minor, created_at, updated_at`

func (r *Repository) ListBudgets(ctx context.Context, userID string) ([]domain.Budget, error) {
	const query = `SELECT ` + budgetColumns + ` FROM budgets WHERE user_id = $1 ORDER BY category`
	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list budgets: %w", err)
	}
	budgets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.Budget])
	if err != nil {
		return nil, fmt.Errorf("read budgets: %w", err)
	}
	return budgets, nil
}

const transactionColumns = `id::text, user_id::text, amount_minor, category, description, date, created_at`

func (r *Repository) ListTransactions(ctx context.Context, userID string, period domain.DateRange) ([]domain.Transaction, error) {
	const query = `SELECT ` + transactionColumns + ` FROM transactions
		WHERE user_id = $1 AND ($2::date IS NULL OR date >= $2) AND ($3::date IS NULL OR date <= $3)
		ORDER BY date, created_at, id`
	rows, err := r.pool.Query(ctx, query, userID, period.From, period.To)
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	expenses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.Transaction])
	if err != nil {
		return nil, fmt.Errorf("read transactions: %w", err)
	}
	return expenses, nil
}

type transactionWriter struct {
	tx pgx.Tx
}

func (w transactionWriter) LockCategory(ctx context.Context, userID, category string) error {
	const query = `SELECT pg_advisory_xact_lock(hashtextextended(($1::text::uuid)::text || ':' || $2::text, 0))`
	if _, err := w.tx.Exec(ctx, query, userID, category); err != nil {
		return fmt.Errorf("lock budget category: %w", err)
	}
	return nil
}

func (w transactionWriter) UpsertBudget(ctx context.Context, userID, category string, limitMinor int64) (domain.Budget, bool, error) {
	if err := w.LockCategory(ctx, userID, category); err != nil {
		return domain.Budget{}, false, err
	}
	const insert = `INSERT INTO budgets (user_id, category, limit_minor) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, category) DO NOTHING RETURNING ` + budgetColumns
	budget, err := scanBudget(w.tx.QueryRow(ctx, insert, userID, category, limitMinor))
	if err == nil {
		return budget, true, w.advanceReportVersion(ctx, userID, category)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Budget{}, false, fmt.Errorf("insert budget: %w", err)
	}

	const update = `UPDATE budgets SET limit_minor = $3, updated_at = GREATEST(updated_at, clock_timestamp())
		WHERE user_id = $1 AND category = $2 RETURNING ` + budgetColumns
	budget, err = scanBudget(w.tx.QueryRow(ctx, update, userID, category, limitMinor))
	if err != nil {
		return domain.Budget{}, false, fmt.Errorf("update budget: %w", err)
	}
	return budget, false, w.advanceReportVersion(ctx, userID, category)
}

func scanBudget(row pgx.Row) (domain.Budget, error) {
	var budget domain.Budget
	err := row.Scan(&budget.UserID, &budget.Category, &budget.LimitMinor, &budget.CreatedAt, &budget.UpdatedAt)
	return budget, err
}

func (w transactionWriter) ExceedsBudget(ctx context.Context, expense domain.Transaction, monthStart, nextMonth time.Time) (bool, error) {
	// SUM(bigint) returns numeric. Keep the addition in numeric even if the
	// existing expenses alone exceed MaxInt64 (possible without a budget).
	const query = `SELECT COALESCE((
		SELECT $3::bigint + COALESCE((
			SELECT SUM(amount_minor) FROM transactions
			WHERE user_id = $1 AND category = $2 AND date >= $4 AND date < $5
		), 0) > limit_minor FROM budgets WHERE user_id = $1 AND category = $2
	), false)`
	var exceeds bool
	err := w.tx.QueryRow(ctx, query, expense.UserID, expense.Category, expense.AmountMinor, monthStart, nextMonth).Scan(&exceeds)
	if err != nil {
		return false, fmt.Errorf("check monthly budget: %w", err)
	}
	return exceeds, nil
}

func (w transactionWriter) CreateTransaction(ctx context.Context, expense domain.Transaction) (domain.Transaction, error) {
	const query = `INSERT INTO transactions (user_id, amount_minor, category, description, date)
		VALUES ($1, $2, $3, $4, $5) RETURNING ` + transactionColumns
	row := w.tx.QueryRow(ctx, query, expense.UserID, expense.AmountMinor, expense.Category, expense.Description, expense.Date)
	var stored domain.Transaction
	err := row.Scan(&stored.ID, &stored.UserID, &stored.AmountMinor, &stored.Category, &stored.Description, &stored.Date, &stored.CreatedAt)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("insert transaction: %w", err)
	}
	return stored, w.advanceReportVersion(ctx, expense.UserID, expense.Category)
}

func (w transactionWriter) advanceReportVersion(ctx context.Context, userID, category string) error {
	const query = `INSERT INTO report_category_versions (user_id, category, version)
		VALUES ($1, $2, 1)
		ON CONFLICT (user_id, category) DO UPDATE SET version = report_category_versions.version + 1`
	if _, err := w.tx.Exec(ctx, query, userID, category); err != nil {
		return fmt.Errorf("advance report version: %w", err)
	}
	return nil
}
