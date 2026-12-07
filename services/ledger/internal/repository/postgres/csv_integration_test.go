//go:build integration

package postgres_test

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/csvlimits"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/cache/redis"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
)

const integrationCSVHeader = "amount_minor,category,description,date\n"

func TestCSVImportPostgresRedis(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Fatal("REDIS_ADDR must point to a test Redis server")
	}
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	alice := createUser(t, pool, "csv-alice@example.com")
	bob := createUser(t, pool, "csv-bob@example.com")
	upsertBudget(t, repo, alice, "еда", 100)
	upsertBudget(t, repo, bob, "еда", 200)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start, end := "2024-02-01", "2024-02-29"
	reader := &countingReportReader{Repository: repo}
	reports := usecase.NewCachedReports(reader, redis.New(addr, time.Minute), slog.New(slog.NewTextHandler(io.Discard, nil)))
	transactions := usecase.NewTransactions(repo, repo)
	if _, err := transactions.Create(ctx, bob, 7, "еда", "private", end); err != nil {
		t.Fatal(err)
	}
	checkSummary := func(user string, total, queries int64) {
		t.Helper()
		summary, err := reports.Summary(ctx, user, &start, &end)
		if err != nil || summary.TotalMinor != total || reader.queries.Load() != queries {
			t.Fatalf("total = %d, queries = %d, error = %v; want %d/%d", summary.TotalMinor, reader.queries.Load(), err, total, queries)
		}
	}
	checkSummary(alice, 0, 1)
	checkSummary(alice, 0, 1)
	checkSummary(bob, 7, 2)

	row := "60,еда,,2024-02-29\n"
	atLimit := integrationCSVHeader + row + strings.Repeat("\n", csvlimits.FileBytes-len(integrationCSVHeader)-len(row))
	for _, tc := range []struct {
		data string
		want error
	}{
		{"amount,date\n" + row, usecase.ErrCSVHeader},
		{integrationCSVHeader + row + `1,еда,"open`, usecase.ErrCSVFormat},
		{atLimit + "\n", usecase.ErrCSVTooLarge},
		{integrationCSVHeader + strings.Repeat(row, csvlimits.Records+1), usecase.ErrCSVTooMany},
	} {
		if _, err := transactions.ImportCSV(ctx, alice, []byte(tc.data)); !errors.Is(err, tc.want) {
			t.Fatalf("import error = %v, want %v", err, tc.want)
		}
	}
	empty, err := transactions.List(ctx, alice, nil, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("invalid files wrote transactions: count = %d, error = %v", len(empty), err)
	}
	checkSummary(alice, 0, 2)
	checkSummary(bob, 7, 2)

	for _, date := range []string{end, "2024-03-31"} {
		mixed := integrationCSVHeader + "60, ЕДА ,\"Чай, \"\"чёрный\"\"\nс лимоном\"," + date + "\n" +
			strings.Repeat("60,еда,over limit,"+date+"\n", 5) + "0,еда,invalid," + date + "\n40,еда,at limit," + date + "\n"
		got, err := transactions.ImportCSV(ctx, alice, []byte(mixed))
		want := []usecase.ImportRowError{
			{Record: 3, Err: usecase.ErrBudgetExceeded}, {Record: 4, Err: usecase.ErrBudgetExceeded},
			{Record: 5, Err: usecase.ErrBudgetExceeded}, {Record: 6, Err: usecase.ErrBudgetExceeded},
			{Record: 7, Err: usecase.ErrBudgetExceeded}, {Record: 8, Err: usecase.ErrInvalidAmount},
		}
		if err != nil || got.Total != 8 || got.Imported != 2 || !slices.Equal(got.Errors, want) {
			t.Fatalf("import = %+v, error = %v", got, err)
		}
		data, err := transactions.ExportCSV(ctx, alice, &date, &date)
		if err != nil {
			t.Fatal(err)
		}
		records, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
		wantRows := [][]string{
			{"amount_minor", "category", "description", "date"},
			{"60", "еда", "Чай, \"чёрный\"\nс лимоном", date},
			{"40", "еда", "at limit", date},
		}
		if err != nil || !slices.EqualFunc(records, wantRows, slices.Equal[[]string]) {
			t.Fatalf("export = %q, error = %v", records, err)
		}
	}
	checkSummary(alice, 100, 3)
	checkSummary(alice, 100, 3)
	checkSummary(bob, 7, 3)

	// A different month admits a valid file at the exact byte limit.
	boundary := strings.Replace(atLimit, end, "2024-04-30", 1)
	got, err := transactions.ImportCSV(ctx, alice, []byte(boundary))
	if err != nil || got.Total != 1 || got.Imported != 1 {
		t.Fatalf("boundary import = %+v, error = %v", got, err)
	}
}

type cancelAfterCommit struct {
	usecase.Transactor
	cancel context.CancelFunc
}

func (r cancelAfterCommit) WithinTransaction(ctx context.Context, write func(usecase.TransactionWriter) error) error {
	err := r.Transactor.WithinTransaction(ctx, write)
	if err == nil {
		r.cancel()
	}
	return err
}

func TestCSVImportCancellationAfterCommit(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	user := createUser(t, pool, "csv-cancel@example.com")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transactions := usecase.NewTransactions(repo, cancelAfterCommit{Transactor: repo, cancel: cancel})
	_, err := transactions.ImportCSV(ctx, user, []byte(integrationCSVHeader+
		"1,food,first,2024-02-29\n1,food,second,2024-02-29\n"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("import error = %v", err)
	}
	stored, err := transactions.List(t.Context(), user, nil, nil)
	if err != nil || len(stored) != 1 || stored[0].Description != "first" {
		t.Fatalf("stored = %+v, error = %v", stored, err)
	}
}

func TestCSVImportCompetesWithCreate(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	user := createUser(t, pool, "csv-race@example.com")
	upsertBudget(t, repo, user, "food", 100)
	transactions := usecase.NewTransactions(repo, repo)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := transactions.Create(ctx, user, 60, "food", "direct", "2024-02-29")
		results <- err
	}()
	go func() {
		<-start
		result, err := transactions.ImportCSV(ctx, user, []byte(integrationCSVHeader+"60,food,import,2024-02-29\n"))
		if err == nil && result.Imported != 1 {
			if len(result.Errors) == 1 {
				err = result.Errors[0].Err
			} else {
				err = errors.New("unexpected import report")
			}
		}
		results <- err
	}()
	close(start)
	var successes, rejections int
	for range 2 {
		select {
		case err := <-results:
			switch {
			case err == nil:
				successes++
			case errors.Is(err, usecase.ErrBudgetExceeded):
				rejections++
			default:
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	stored, err := transactions.List(ctx, user, nil, nil)
	if successes != 1 || rejections != 1 || err != nil || len(stored) != 1 || stored[0].AmountMinor != 60 {
		t.Fatalf("accepted/rejected = %d/%d, transactions = %+v, error = %v", successes, rejections, stored, err)
	}
}
