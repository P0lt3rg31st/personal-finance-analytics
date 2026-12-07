//go:build integration

package postgres_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
)

func TestReportSummaryPostgres(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	alice := createUser(t, pool, "alice@example.com")
	bob := createUser(t, pool, "bob@example.com")
	empty := createUser(t, pool, "empty@example.com")
	tx, reports := usecase.NewTransactions(repo, repo), usecase.NewReports(repo)
	upsertBudget(t, repo, alice, "food", 100)
	upsertBudget(t, repo, alice, "books", 20)
	upsertBudget(t, repo, bob, "foreign", 100)
	for _, row := range []struct {
		user, category, date string
		amount               int64
	}{
		{alice, "food", "2023-12-30", 20},
		{alice, "food", "2023-12-31", 75},
		{alice, "food", "2024-01-01", 50},
		{alice, "food", "2024-01-02", 20},
		{alice, "travel", "2024-01-01", 5},
		{bob, "food", "2024-01-01", 40},
		{bob, "foreign", "2024-01-01", 60},
	} {
		if _, err := tx.Create(t.Context(), row.user, row.amount, row.category, "", row.date); err != nil {
			t.Fatalf("create expense: %v", err)
		}
	}
	upsertBudget(t, repo, alice, "food", 50)

	booksOneMonth, booksTwoMonths := int64(20), int64(40)
	foodOneMonth, foodTwoMonths, foreignTwoMonths := int64(50), int64(100), int64(200)
	zero, janUsage, crossYearUsage, foreignUsage := 0.0, 100.0, 125.0, 30.0
	for _, tc := range []struct {
		name, user, from, to string
		want                 domain.Summary
	}{
		{"both boundaries across years", alice, "2023-12-31", "2024-01-01", domain.Summary{
			TotalMinor: 130, Categories: []domain.CategorySummary{
				{Category: "books", LimitMinor: &booksTwoMonths, UsagePercent: &zero},
				{Category: "food", SpentMinor: 125, LimitMinor: &foodTwoMonths, UsagePercent: &crossYearUsage},
				{Category: "travel", SpentMinor: 5},
			},
		}},
		{"single day", alice, "2024-01-01", "2024-01-01", domain.Summary{
			TotalMinor: 55, Categories: []domain.CategorySummary{
				{Category: "books", LimitMinor: &booksOneMonth, UsagePercent: &zero},
				{Category: "food", SpentMinor: 50, LimitMinor: &foodOneMonth, UsagePercent: &janUsage},
				{Category: "travel", SpentMinor: 5},
			},
		}},
		{"other user", bob, "2023-12-31", "2024-01-01", domain.Summary{
			TotalMinor: 100, Categories: []domain.CategorySummary{
				{Category: "food", SpentMinor: 40},
				{Category: "foreign", SpentMinor: 60, LimitMinor: &foreignTwoMonths, UsagePercent: &foreignUsage},
			},
		}},
		{"no matching spending", alice, "2024-01-03", "2024-01-04", domain.Summary{
			Categories: []domain.CategorySummary{
				{Category: "books", LimitMinor: &booksOneMonth, UsagePercent: &zero},
				{Category: "food", LimitMinor: &foodOneMonth, UsagePercent: &zero},
			},
		}},
		{"empty", empty, "2023-12-31", "2024-01-01", domain.Summary{Categories: []domain.CategorySummary{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := reports.Summary(t.Context(), tc.user, &tc.from, &tc.to)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Summary = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestReportOverflowPostgres(t *testing.T) {
	pool, _ := postgrestest.Open(t)
	repo := postgres.New(pool)
	tx, reports := usecase.NewTransactions(repo, repo), usecase.NewReports(repo)
	for _, tc := range []struct {
		name, extraCategory, to string
	}{
		{"category overflow", "food", "2024-01-01"},
		{"total overflow", "travel", "2024-01-01"},
		{"limit overflow", "", "2024-02-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := createUser(t, pool, tc.to+tc.extraCategory+"@example.com")
			from := "2024-01-01"
			upsertBudget(t, repo, user, "food", math.MaxInt64)
			if _, err := tx.Create(t.Context(), user, math.MaxInt64, "food", "", from); err != nil {
				t.Fatal(err)
			}
			got, err := reports.Summary(t.Context(), user, &from, &from)
			if err != nil || got.TotalMinor != math.MaxInt64 || len(got.Categories) != 1 ||
				got.Categories[0].SpentMinor != math.MaxInt64 || *got.Categories[0].LimitMinor != math.MaxInt64 ||
				*got.Categories[0].UsagePercent != 100 {
				t.Fatalf("largest valid summary = %+v, %v", got, err)
			}
			if tc.extraCategory != "" {
				if _, err := pool.Exec(t.Context(), `INSERT INTO transactions (user_id, category, amount_minor, date)
					VALUES ($1, $2, 1, '2024-01-01')`, user, tc.extraCategory); err != nil {
					t.Fatal(err)
				}
			}
			got, err = reports.Summary(t.Context(), user, &from, &tc.to)
			if !errors.Is(err, usecase.ErrReportOverflow) || got.TotalMinor != 0 || got.Categories != nil {
				t.Fatalf("overflow summary = %+v, %v", got, err)
			}
		})
	}
}
