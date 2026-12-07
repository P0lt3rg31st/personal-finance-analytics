//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBudgetUpsert(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	first := createUser(t, pool, "first@example.com")
	second := createUser(t, pool, "second@example.com")

	initial, created := upsertBudget(t, repo, first, "food", 500)
	if !created || initial.UserID != first || initial.Category != "food" || initial.LimitMinor != 500 || initial.CreatedAt.IsZero() {
		t.Fatalf("initial budget = %+v, created = %t", initial, created)
	}
	updated, created := upsertBudget(t, repo, first, "food", math.MaxInt64)
	if created || updated.LimitMinor != math.MaxInt64 || !updated.CreatedAt.Equal(initial.CreatedAt) || updated.UpdatedAt.Before(initial.UpdatedAt) {
		t.Fatalf("updated budget = %+v, created = %t", updated, created)
	}
	other, created := upsertBudget(t, repo, second, "food", 200)
	if !created {
		t.Fatal("same category for a second user did not create a budget")
	}
	for _, want := range []domain.Budget{updated, other} {
		got, err := repo.ListBudgets(t.Context(), want.UserID)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Fatalf("budgets = %+v, want %+v, error = %v", got, want, err)
		}
	}
	additional, created := upsertBudget(t, repo, first, "books", 1)
	got, err := repo.ListBudgets(t.Context(), first)
	if !created || err != nil || len(got) != 2 || got[0] != additional || got[1] != updated {
		t.Fatalf("budgets ordered by category = %+v, error = %v", got, err)
	}
}

func TestConcurrentBudgetUpsert(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	budgets := usecase.NewBudgets(repo, repo)
	user := createUser(t, pool, "concurrent@example.com")
	ctx := t.Context()
	start := make(chan struct{})
	type result struct {
		budget  domain.Budget
		created bool
		err     error
	}
	results := make(chan result, 2)
	for i, category := range []string{" Food ", "food"} {
		limit := int64(i+1) * 500
		go func() {
			<-start
			budget, created, err := budgets.Upsert(ctx, user, category, limit)
			if err == nil && (budget.UserID != user || budget.Category != "food" || budget.LimitMinor != limit) {
				err = fmt.Errorf("unexpected saved budget for limit %d: %+v", limit, budget)
			}
			results <- result{budget: budget, created: created, err: err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.created == b.created {
		t.Fatalf("concurrent upserts = %+v and %+v, want one insert and one update", a, b)
	}
	if !a.created {
		a, b = b, a
	}
	got, err := budgets.List(ctx, user)
	if err != nil || len(got) != 1 || got[0] != b.budget ||
		!b.budget.CreatedAt.Equal(a.budget.CreatedAt) || b.budget.UpdatedAt.Before(a.budget.UpdatedAt) {
		t.Fatalf("budgets after concurrent upserts = %+v, error = %v", got, err)
	}
}

func TestBudgetUpsertHoldsCategoryLockUntilTransactionEnds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rollback bool
	}{
		{name: "commit"},
		{name: "rollback", rollback: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkCategoryLock(t, tc.rollback)
		})
	}
}

func checkCategoryLock(t *testing.T, rollback bool) {
	t.Helper()
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	user := createUser(t, pool, "lock@example.com")
	other := createUser(t, pool, "other@example.com")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lock := func(ctx context.Context, userID, category string) error {
		return repo.WithinTransaction(ctx, func(writer usecase.TransactionWriter) error {
			return writer.LockCategory(ctx, userID, category)
		})
	}
	var wantErr error
	if rollback {
		wantErr = errors.New("rollback after lock check")
	}
	err := repo.WithinTransaction(ctx, func(writer usecase.TransactionWriter) error {
		if _, _, err := writer.UpsertBudget(ctx, user, "food", 500); err != nil {
			return err
		}
		if err := lock(ctx, other, "food"); err != nil {
			return err
		}
		if err := lock(ctx, user, "transport"); err != nil {
			return err
		}
		wait, stop := context.WithTimeout(ctx, 250*time.Millisecond)
		defer stop()
		if err := lock(wait, user, "food"); !errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("same category lock = %v, want deadline exceeded", err)
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("transaction error = %v, want %v", err, wantErr)
	}
	if err := lock(ctx, user, "food"); err != nil {
		t.Fatalf("acquire category lock after transaction ended: %v", err)
	}
}

func TestTransactionsAndRollback(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	first := createUser(t, pool, "first@example.com")
	second := createUser(t, pool, "second@example.com")
	ctx := t.Context()
	day := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	previous := day.AddDate(0, 0, -1)
	expense := domain.Transaction{UserID: first, Category: "food", AmountMinor: math.MaxInt64, Date: day, Description: "test expense"}
	var stored domain.Transaction
	err := repo.WithinTransaction(ctx, func(writer usecase.TransactionWriter) error {
		var err error
		stored, err = writer.CreateTransaction(ctx, expense)
		if err != nil {
			return err
		}
		older := expense
		older.Date = previous
		if _, err := writer.CreateTransaction(ctx, older); err != nil {
			return err
		}
		other := expense
		other.UserID = second
		_, err = writer.CreateTransaction(ctx, other)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID == "" || stored.CreatedAt.IsZero() || stored.UserID != first || stored.AmountMinor != expense.AmountMinor ||
		stored.Category != expense.Category || stored.Description != expense.Description || !stored.Date.Equal(day) {
		t.Fatalf("unexpected stored transaction: %+v", stored)
	}

	rollback := errors.New("rollback test")
	err = repo.WithinTransaction(ctx, func(writer usecase.TransactionWriter) error {
		if _, _, err := writer.UpsertBudget(ctx, first, "food", 1000); err != nil {
			return err
		}
		if _, err := writer.CreateTransaction(ctx, expense); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want %v", err, rollback)
	}
	if got, err := repo.ListBudgets(ctx, first); err != nil || len(got) != 0 {
		t.Fatalf("budgets after rollback = %+v, error = %v", got, err)
	}

	for _, tt := range []struct {
		name   string
		period domain.DateRange
		count  int
		last   time.Time
	}{
		{name: "unfiltered", count: 2, last: day},
		{name: "from", period: domain.DateRange{From: &day}, count: 1, last: day},
		{name: "to", period: domain.DateRange{To: &previous}, count: 1, last: previous},
		{name: "inclusive", period: domain.DateRange{From: &day, To: &day}, count: 1, last: day},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.ListTransactions(t.Context(), first, tt.period)
			if err != nil || len(got) != tt.count || !got[len(got)-1].Date.Equal(tt.last) {
				t.Fatalf("transactions = %+v, error = %v", got, err)
			}
			for _, expense := range got {
				if expense.UserID != first {
					t.Fatalf("transaction belongs to another user: %+v", expense)
				}
			}
		})
	}
}

func TestLedgerConstraints(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	ctx := t.Context()
	user := createUser(t, pool, "test@example.com")
	for _, tt := range []struct {
		name   string
		query  string
		userID string
		code   string
	}{
		{"zero budget", `INSERT INTO budgets (user_id, category, limit_minor) VALUES ($1, 'food', 0)`, user, "23514"},
		{"budget without user", `INSERT INTO budgets (user_id, category, limit_minor) VALUES ($1, 'food', 1)`, "00000000-0000-0000-0000-000000000000", "23503"},
		{"unnormalized category", `INSERT INTO budgets (user_id, category, limit_minor) VALUES ($1, ' Food ', 100)`, user, "23514"},
		{"negative transaction", `INSERT INTO transactions (user_id, category, amount_minor, date) VALUES ($1, 'food', -1, CURRENT_DATE)`, user, "23514"},
		{"empty transaction category", `INSERT INTO transactions (user_id, category, amount_minor, date) VALUES ($1, '', 1, CURRENT_DATE)`, user, "23514"},
		{"overlong description", `INSERT INTO transactions (user_id, category, amount_minor, date, description) VALUES ($1, 'food', 1, CURRENT_DATE, repeat('a', 1001))`, user, "22001"},
		{"unsupported date", `INSERT INTO transactions (user_id, category, amount_minor, date) VALUES ($1, 'food', 1, DATE 'infinity')`, user, "23514"},
		{"missing user", `INSERT INTO transactions (user_id, category, amount_minor, date) VALUES ($1, 'food', 1, CURRENT_DATE)`, "00000000-0000-0000-0000-000000000000", "23503"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tt.query, tt.userID)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code {
				t.Fatalf("constraint error = %v, want SQLSTATE %s", err, tt.code)
			}
		})
	}
}

func createUser(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `INSERT INTO users (email, password_hash) VALUES ($1, 'test-hash') RETURNING id::text`, email).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func upsertBudget(t *testing.T, repo *postgres.Repository, user, category string, limit int64) (domain.Budget, bool) {
	t.Helper()
	ctx := t.Context()
	var budget domain.Budget
	var created bool
	err := repo.WithinTransaction(ctx, func(writer usecase.TransactionWriter) error {
		var err error
		budget, created, err = writer.UpsertBudget(ctx, user, category, limit)
		return err
	})
	if err != nil {
		t.Fatalf("upsert budget: %v", err)
	}
	return budget, created
}
