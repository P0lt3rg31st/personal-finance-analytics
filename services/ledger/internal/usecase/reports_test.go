package usecase

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

type reportReaderFunc func(context.Context, string, time.Time, time.Time) ([]domain.CategorySpending, error)

func (f reportReaderFunc) CategorySpending(ctx context.Context, user string, from, to time.Time) ([]domain.CategorySpending, error) {
	return f(ctx, user, from, to)
}

func TestSummary(t *testing.T) {
	const user = "12345678-1234-4234-8234-123456789abc"
	monthly := int64(100)
	doubled := int64(200)
	maximum := int64(math.MaxInt64)
	half := int64(math.MaxInt64 / 2)
	doubledHalf := 2 * half
	zero, fractional, aboveLimit := 0.0, 12.5, 125.0

	for _, tc := range []struct {
		name, from, to string
		rows           []domain.CategorySpending
		want           domain.Summary
		wantErr        error
	}{
		{
			name: "partial month and ordered categories", from: "2024-02-28", to: "2024-02-29",
			rows: []domain.CategorySpending{
				{Category: "travel", SpentMinor: 3},
				{Category: "food", SpentMinor: 125, MonthlyLimitMinor: &monthly},
				{Category: "books", MonthlyLimitMinor: &monthly},
			},
			want: domain.Summary{TotalMinor: 128, Categories: []domain.CategorySummary{
				{Category: "books", LimitMinor: &monthly, UsagePercent: &zero},
				{Category: "food", SpentMinor: 125, LimitMinor: &monthly, UsagePercent: &aboveLimit},
				{Category: "travel", SpentMinor: 3},
			}},
		},
		{
			name: "across calendar years", from: "2023-12-31", to: "2024-01-01",
			rows: []domain.CategorySpending{{Category: "food", SpentMinor: 25, MonthlyLimitMinor: &monthly}},
			want: domain.Summary{TotalMinor: 25, Categories: []domain.CategorySummary{
				{Category: "food", SpentMinor: 25, LimitMinor: &doubled, UsagePercent: &fractional},
			}},
		},
		{
			name: "empty", from: "2024-02-29", to: "2024-02-29",
			want: domain.Summary{Categories: []domain.CategorySummary{}},
		},
		{
			name: "largest possible total", from: "0001-01-01", to: "9999-12-31",
			rows: []domain.CategorySpending{{Category: "a", SpentMinor: maximum - 1}, {Category: "b", SpentMinor: 1}},
			want: domain.Summary{TotalMinor: maximum, Categories: []domain.CategorySummary{
				{Category: "a", SpentMinor: maximum - 1}, {Category: "b", SpentMinor: 1},
			}},
		},
		{
			name: "large valid product", from: "2023-12-31", to: "2024-01-01",
			rows: []domain.CategorySpending{{Category: "food", MonthlyLimitMinor: &half}},
			want: domain.Summary{Categories: []domain.CategorySummary{
				{Category: "food", LimitMinor: &doubledHalf, UsagePercent: &zero},
			}},
		},
		{
			name: "total overflow", from: "2024-02-01", to: "2024-02-29",
			rows:    []domain.CategorySpending{{Category: "a", SpentMinor: maximum}, {Category: "b", SpentMinor: 1}},
			wantErr: ErrReportOverflow,
		},
		{
			name: "limit overflow", from: "2023-12-31", to: "2024-01-01",
			rows:    []domain.CategorySpending{{Category: "food", MonthlyLimitMinor: &maximum}},
			wantErr: ErrReportOverflow,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reports := NewReports(reportReaderFunc(func(_ context.Context, id string, from, to time.Time) ([]domain.CategorySpending, error) {
				if id != user || from.Format(time.DateOnly) != tc.from || to.Format(time.DateOnly) != tc.to {
					t.Fatalf("unexpected reader arguments: %s, %s, %s", id, from, to)
				}
				return tc.rows, nil
			}))
			got, err := reports.Summary(t.Context(), user, &tc.from, &tc.to)
			if !errors.Is(err, tc.wantErr) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Summary = %+v, %v; want %+v, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestSummaryValidation(t *testing.T) {
	const user = "12345678-1234-4234-8234-123456789abc"
	day, earlier, empty, badDay, shortMonth, yearZero := "2024-02-29", "2024-02-28", "", "2023-02-29", "2024-2-29", "0000-01-01"
	reports := NewReports(nil)
	for _, tc := range []struct {
		name, user string
		from, to   *string
		want       error
	}{
		{"invalid user", "other", &day, &day, ErrInvalidUserID},
		{"missing from", user, nil, &day, ErrInvalidPeriod},
		{"missing to", user, &day, nil, ErrInvalidPeriod},
		{"empty", user, &empty, &day, ErrInvalidPeriod},
		{"bad day", user, &badDay, &day, ErrInvalidPeriod},
		{"short month", user, &shortMonth, &day, ErrInvalidPeriod},
		{"year zero", user, &yearZero, &day, ErrInvalidPeriod},
		{"reversed", user, &day, &earlier, ErrInvalidPeriod},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := reports.Summary(t.Context(), tc.user, tc.from, tc.to); !errors.Is(err, tc.want) {
				t.Fatalf("Summary error = %v, want %v", err, tc.want)
			}
		})
	}
}
