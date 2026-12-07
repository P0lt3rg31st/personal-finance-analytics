//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/cache/redis"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
)

type countingReportReader struct {
	*postgres.Repository
	queries atomic.Int64
}

func (r *countingReportReader) CategorySpending(ctx context.Context, user string, from, to time.Time) ([]domain.CategorySpending, error) {
	r.queries.Add(1)
	return r.Repository.CategorySpending(ctx, user, from, to)
}

type delayedReportFill struct {
	usecase.ReportCache
	ready   chan struct{}
	release chan struct{}
	written chan error
}

func (c delayedReportFill) Set(ctx context.Context, key string, summary domain.Summary) error {
	close(c.ready)
	select {
	case <-c.release:
		err := c.ReportCache.Set(ctx, key, summary)
		c.written <- err
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestReportCachePostgresRedis(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Fatal("REDIS_ADDR must point to a test Redis server")
	}
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	alice := createUser(t, pool, "alice@example.com")
	bob := createUser(t, pool, "bob@example.com")
	start, end, march := "2024-02-01", "2024-02-29", "2024-03-01"
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	reader := &countingReportReader{Repository: repo}
	cache := redis.New(addr, time.Minute)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	reports := usecase.NewCachedReports(reader, cache, logger)
	expenses := usecase.NewTransactions(repo, repo)
	upsertBudget(t, repo, alice, "food", 100)
	upsertBudget(t, repo, bob, "food", 200)

	check := func(reports *usecase.Reports, user, from, to string, total, limit int64, queries int64) {
		t.Helper()
		got, err := reports.Summary(ctx, user, &from, &to)
		if err != nil || got.TotalMinor != total || len(got.Categories) != 1 ||
			got.Categories[0].LimitMinor == nil || *got.Categories[0].LimitMinor != limit || reader.queries.Load() != queries {
			t.Fatalf("summary = %+v, error = %v, queries = %d; want total %d, limit %d, queries %d",
				got, err, reader.queries.Load(), total, limit, queries)
		}
	}
	check(reports, alice, start, end, 0, 100, 1)
	check(reports, alice, start, end, 0, 100, 1)
	check(reports, alice, march, march, 0, 100, 2)
	check(reports, bob, start, end, 0, 200, 3)

	upsertBudget(t, repo, alice, "food", 110)
	check(reports, alice, start, end, 0, 110, 4)
	check(reports, alice, march, march, 0, 110, 5)
	check(reports, bob, start, end, 0, 200, 5)

	rollback := errors.New("roll back report version")
	err := repo.WithinTransaction(ctx, func(writer usecase.TransactionWriter) error {
		if _, _, err := writer.UpsertBudget(ctx, alice, "food", 120); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if _, err := expenses.Create(ctx, alice, 111, "food", "", start); !errors.Is(err, usecase.ErrBudgetExceeded) {
		t.Fatalf("overspend error = %v", err)
	}
	check(reports, alice, start, end, 0, 110, 5)

	// Hold the old report after aggregation and let it fill its key only
	// after a financial commit and a fresh report on another request.
	gate := delayedReportFill{
		ReportCache: cache, ready: make(chan struct{}), release: make(chan struct{}), written: make(chan error, 1),
	}
	oldReports := usecase.NewCachedReports(reader, gate, logger)
	done := make(chan error, 1)
	go func() {
		got, err := oldReports.Summary(ctx, alice, &start, &start)
		if err == nil && got.TotalMinor != 0 {
			err = errors.New("delayed request did not read the old report")
		}
		done <- err
	}()
	select {
	case <-gate.ready:
	case err := <-done:
		t.Fatalf("delayed request did not reach cache fill: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := expenses.Create(ctx, alice, 30, "food", "", start); err != nil {
		t.Fatal(err)
	}
	check(reports, alice, start, start, 30, 110, 7)
	close(gate.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-gate.written:
		if err != nil {
			t.Fatalf("write delayed fill to Redis: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check(reports, alice, start, start, 30, 110, 7)
	check(reports, alice, start, end, 30, 110, 8)
	check(reports, bob, start, end, 0, 200, 8)

	unavailable := usecase.NewCachedReports(reader, redis.New("127.0.0.1:0", time.Minute), logger)
	check(unavailable, alice, start, end, 30, 110, 9)
	if _, err := expenses.Create(ctx, alice, 20, "food", "", start); err != nil {
		t.Fatal(err)
	}
	check(unavailable, alice, start, end, 50, 110, 10)
	check(reports, alice, start, end, 50, 110, 11)

	shortCache := redis.New(addr, time.Second)
	shortReports := usecase.NewCachedReports(reader, shortCache, logger)
	check(shortReports, alice, march, march, 0, 110, 12)
	check(shortReports, alice, march, march, 0, 110, 12)
	time.Sleep(1100 * time.Millisecond)
	check(shortReports, alice, march, march, 0, 110, 13)
}
