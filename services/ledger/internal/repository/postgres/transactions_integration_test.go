//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMonthlyBudget(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	alice := createUser(t, pool, "alice@example.com")
	bob := createUser(t, pool, "bob@example.com")
	tx := usecase.NewTransactions(repo, repo)
	upsertBudget(t, repo, alice, "food", 100)
	upsertBudget(t, repo, alice, "max", math.MaxInt64)

	for _, tc := range []struct {
		user, category, date string
		amount               int64
		reject               bool
	}{
		{alice, "food", "2024-01-01", 100, false},
		{alice, "food", "2024-02-29", 60, false},
		{alice, " FOOD ", "2024-02-01", 41, true},
		{alice, "food", "2024-02-01", 40, false},
		{alice, "food", "2024-02-29", 1, true},
		{alice, "food", "2024-03-01", 100, false},
		{alice, "food", "2023-12-31", 100, false},
		{bob, "food", "2024-02-29", 200, false},
		{alice, "travel", "2024-02-29", math.MaxInt64, false},
		{alice, "travel", "2024-02-29", math.MaxInt64, false},
		{alice, "max", "9999-12-31", math.MaxInt64 - 1, false},
		{alice, "max", "9999-12-31", math.MaxInt64, true},
		{alice, "max", "9999-12-31", 1, false},
		{alice, "max", "9999-12-31", 1, true},
	} {
		expense, err := tx.Create(t.Context(), tc.user, tc.amount, tc.category, "", tc.date)
		if tc.reject {
			if !errors.Is(err, usecase.ErrBudgetExceeded) || expense.ID != "" {
				t.Fatalf("%+v: got expense %v and error %v, want budget rejection", tc, expense.ID, err)
			}
		} else if err != nil || expense.ID == "" || expense.AmountMinor != tc.amount || expense.Date.Format(time.DateOnly) != tc.date {
			t.Fatalf("%+v: got %+v and %v", tc, expense, err)
		}
	}
	upsertBudget(t, repo, alice, "travel", math.MaxInt64)
	if _, err := tx.Create(t.Context(), alice, 1, "travel", "", "2024-02-29"); !errors.Is(err, usecase.ErrBudgetExceeded) {
		t.Fatalf("historical total above MaxInt64: %v", err)
	}
	upsertBudget(t, repo, alice, "food", 99)
	if _, err := tx.Create(t.Context(), alice, 1, "food", "", "2024-02-29"); !errors.Is(err, usecase.ErrBudgetExceeded) {
		t.Fatalf("lowered budget: %v", err)
	}
	var count, sum int
	err := pool.QueryRow(t.Context(), `SELECT count(*), sum(amount_minor)::int FROM transactions
		WHERE user_id = $1 AND category = 'food' AND date BETWEEN '2024-02-01' AND '2024-02-29'`, alice).Scan(&count, &sum)
	if err != nil || count != 2 || sum != 100 {
		t.Fatalf("February food rows = %d, sum = %d, error = %v", count, sum, err)
	}
	assertExpenseCount(t, pool, 10)
}

func TestTransactionValidationAndPeriod(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	tx := usecase.NewTransactions(repo, repo)
	alice := createUser(t, pool, "alice@example.com")
	bob := createUser(t, pool, "bob@example.com")
	first, last := "2024-02-29", "2024-03-01"
	for _, tc := range []struct {
		amount                      int64
		category, description, date string
		want                        error
	}{
		{0, "food", "", first, usecase.ErrInvalidAmount},
		{-1, "food", "", first, usecase.ErrInvalidAmount},
		{1, " ", "", first, usecase.ErrInvalidCategory},
		{1, strings.Repeat("Е", 101), "", first, usecase.ErrInvalidCategory},
		{1, "food", strings.Repeat("я", 1001), first, usecase.ErrInvalidDescription},
		{1, "food", "", "2023-02-29", usecase.ErrInvalidDate},
		{1, "food", "", "2024/02/29", usecase.ErrInvalidDate},
	} {
		if _, err := tx.Create(t.Context(), alice, tc.amount, tc.category, tc.description, tc.date); !errors.Is(err, tc.want) {
			t.Fatalf("error = %v, want %v", err, tc.want)
		}
	}
	assertExpenseCount(t, pool, 0)
	description := strings.Repeat("я", 1000)
	for _, item := range []struct{ user, date string }{{alice, last}, {alice, first}, {bob, first}} {
		expense, err := tx.Create(t.Context(), item.user, math.MaxInt64, " "+strings.Repeat("Е", 100)+" ", description, item.date)
		if err != nil || expense.Description != description || expense.Category != strings.Repeat("е", 100) {
			t.Fatalf("create boundary expense: %+v, %v", expense, err)
		}
	}
	for _, tc := range []struct {
		from, to *string
		dates    string
	}{{nil, nil, first + " " + last}, {&first, &first, first}, {&last, nil, last}, {nil, &first, first}} {
		items, err := tx.List(t.Context(), alice, tc.from, tc.to)
		var dates []string
		for _, item := range items {
			if item.UserID != alice {
				t.Fatalf("foreign transaction: %s", item.ID)
			}
			dates = append(dates, item.Date.Format(time.DateOnly))
		}
		if err != nil || strings.Join(dates, " ") != tc.dates {
			t.Fatalf("dates = %v, want %q, error = %v", dates, tc.dates, err)
		}
	}
	malformed := "2024-02-30"
	empty := ""
	for _, bounds := range [][2]*string{{&last, &first}, {&malformed, nil}, {nil, &empty}} {
		if _, err := tx.List(t.Context(), alice, bounds[0], bounds[1]); !errors.Is(err, usecase.ErrInvalidPeriod) {
			t.Fatalf("invalid period: %v", err)
		}
	}
	assertExpenseCount(t, pool, 3)
}

func TestFailedTransactionInsertReleasesLock(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	user := createUser(t, pool, "rollback@example.com")
	upsertBudget(t, repo, user, "food", 60)
	_, err := pool.Exec(t.Context(), `
		CREATE FUNCTION fail_expense() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.description = 'fail' THEN
				RAISE EXCEPTION 'test insert failure';
			END IF;
			RETURN NEW;
		END; $$;
		CREATE TRIGGER fail_expense AFTER INSERT ON transactions
		FOR EACH ROW EXECUTE FUNCTION fail_expense();
	`)
	if err != nil {
		t.Fatal(err)
	}
	tx := usecase.NewTransactions(repo, repo)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err = tx.Create(ctx, user, 60, "food", "fail", "2024-02-29")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "P0001" {
		t.Fatalf("expected failure from insert trigger: %v", err)
	}
	assertExpenseCount(t, pool, 0)
	if _, err := tx.Create(ctx, user, 60, "food", "", "2024-02-29"); err != nil {
		t.Fatalf("create after rollback: %v", err)
	}
	assertExpenseCount(t, pool, 1)
}

// Pause the real transaction between its final SQL statement and commit.
type pausedTransaction struct {
	usecase.Transactor
	ready, release chan struct{}
}

func (p pausedTransaction) WithinTransaction(ctx context.Context, work func(usecase.TransactionWriter) error) error {
	return p.Transactor.WithinTransaction(ctx, func(w usecase.TransactionWriter) error {
		if err := work(w); err != nil {
			return err
		}
		close(p.ready)
		select {
		case <-p.release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

func TestConcurrentTransactionAndBudget(t *testing.T) {
	for _, scenario := range []string{"two expenses", "upsert then expense", "expense then upsert"} {
		t.Run(scenario, func(t *testing.T) {
			pool, _ := postgrestest.Open(t)
			repo := postgres.New(pool)
			user := createUser(t, pool, "concurrent@example.com")
			other := createUser(t, pool, "independent@example.com")
			upsertBudget(t, repo, user, "food", 100)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			paused := pausedTransaction{repo, make(chan struct{}), make(chan struct{})}
			create := func(transactor usecase.Transactor, id, category string, amount int64) error {
				_, err := usecase.NewTransactions(repo, transactor).Create(ctx, id, amount, category, "", "2024-02-29")
				return err
			}
			lower := func(transactor usecase.Transactor) error {
				_, _, err := usecase.NewBudgets(repo, transactor).Upsert(ctx, user, "food", 50)
				return err
			}
			checkVersion := func(id, want string) {
				t.Helper()
				got, err := repo.ReportVersion(ctx, id)
				if err != nil || got != want {
					t.Fatalf("report version = %q, error = %v; want %q", got, err, want)
				}
			}
			first, second := make(chan error, 1), make(chan error, 1)
			go func() {
				if scenario == "upsert then expense" {
					first <- lower(paused)
				} else {
					first <- create(paused, user, "food", 60)
				}
			}()
			select {
			case <-paused.ready:
			case err := <-first:
				t.Fatalf("first transaction finished early: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			go func() {
				if scenario == "expense then upsert" {
					second <- lower(repo)
				} else {
					second <- create(repo, user, "food", 60)
				}
			}()
			waitForCategoryWaiter(t, ctx, pool, user)
			checkVersion(user, "1")
			for _, pair := range [][2]string{{other, "food"}, {user, "travel"}} {
				if err := create(repo, pair[0], pair[1], 1); err != nil {
					t.Fatalf("independent pair was blocked: %v", err)
				}
			}
			// Travel commits first, while the food write remains uncommitted.
			checkVersion(user, "2")
			checkVersion(other, "1")
			close(paused.release)
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			want := usecase.ErrBudgetExceeded
			if scenario == "expense then upsert" {
				want = nil
			}
			if err := <-second; !errors.Is(err, want) {
				t.Fatalf("second operation = %v, want %v", err, want)
			}

			wantCount, wantSpent := 1, 60
			if scenario == "upsert then expense" {
				wantCount, wantSpent = 0, 0
			}
			if scenario == "expense then upsert" {
				if err := create(repo, user, "food", 1); !errors.Is(err, usecase.ErrBudgetExceeded) {
					t.Fatalf("expense after lowering below existing spend: %v", err)
				}
				checkVersion(user, "4")
			} else {
				checkVersion(user, "3")
			}
			checkVersion(other, "1")
			var count, spent int
			err := pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(amount_minor), 0)::int FROM transactions
				WHERE user_id = $1 AND category = 'food'`, user).Scan(&count, &spent)
			if err != nil || count != wantCount || spent != wantSpent {
				t.Fatalf("database count = %d, sum = %d, error = %v", count, spent, err)
			}
		})
	}
}

func waitForCategoryWaiter(t *testing.T, ctx context.Context, pool *pgxpool.Pool, user string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := pool.QueryRow(ctx, `
			WITH key AS (SELECT hashtextextended($1::text || ':food', 0) AS value)
			SELECT EXISTS (
				SELECT 1 FROM pg_locks, key WHERE locktype = 'advisory' AND NOT granted AND objsubid = 1
				AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
				AND classid::bigint = ((key.value >> 32) & 4294967295)
				AND objid::bigint = (key.value & 4294967295)
			)`, user).Scan(&waiting)
		if err != nil {
			t.Fatal(fmt.Errorf("wait for category lock: %w", err))
		}
		if waiting {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("same pair did not wait for its advisory lock")
		case <-ticker.C:
		}
	}
}

func assertExpenseCount(t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM transactions").Scan(&count); err != nil || count != want {
		t.Fatalf("transaction count = %d, want %d, error = %v", count, want, err)
	}
}
