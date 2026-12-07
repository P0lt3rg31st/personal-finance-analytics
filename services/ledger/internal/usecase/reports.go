package usecase

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

var ErrReportOverflow = errors.New("report amount exceeds int64 range")

type Reports struct {
	reader ReportReader
}

func NewReports(reader ReportReader) *Reports {
	return &Reports{reader: reader}
}

func (r *Reports) Summary(ctx context.Context, userID string, from, to *string) (domain.Summary, error) {
	if !validUserID(userID) {
		return domain.Summary{}, ErrInvalidUserID
	}
	if from == nil || to == nil {
		return domain.Summary{}, ErrInvalidPeriod
	}
	period, err := parsePeriod(from, to)
	if err != nil {
		return domain.Summary{}, err
	}
	start, end := *period.From, *period.To
	spending, err := r.reader.CategorySpending(ctx, userID, start, end)
	if err != nil {
		return domain.Summary{}, err
	}
	months := int64((end.Year()-start.Year())*12 + int(end.Month()-start.Month()) + 1)
	result := domain.Summary{Categories: make([]domain.CategorySummary, 0, len(spending))}
	for _, row := range spending {
		if row.SpentMinor > math.MaxInt64-result.TotalMinor {
			return domain.Summary{}, ErrReportOverflow
		}
		result.TotalMinor += row.SpentMinor
		category := domain.CategorySummary{Category: row.Category, SpentMinor: row.SpentMinor}
		if row.MonthlyLimitMinor != nil {
			if *row.MonthlyLimitMinor > math.MaxInt64/months {
				return domain.Summary{}, ErrReportOverflow
			}
			limit := *row.MonthlyLimitMinor * months
			usage := 100 * float64(row.SpentMinor) / float64(limit)
			category.LimitMinor, category.UsagePercent = &limit, &usage
		}
		result.Categories = append(result.Categories, category)
	}
	slices.SortFunc(result.Categories, func(a, b domain.CategorySummary) int {
		return cmp.Compare(a.Category, b.Category)
	})
	return result, nil
}
