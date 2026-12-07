package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

var ErrReportOverflow = errors.New("report amount exceeds int64 range")

type Reports struct {
	reader    ReportReader
	versioned VersionedReportReader
	cache     ReportCache
	logger    *slog.Logger
}

func NewReports(reader ReportReader) *Reports {
	return &Reports{reader: reader}
}

func NewCachedReports(reader VersionedReportReader, cache ReportCache, logger *slog.Logger) *Reports {
	return &Reports{reader: reader, versioned: reader, cache: cache, logger: logger}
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
	if r.cache == nil {
		return r.calculate(ctx, userID, start, end)
	}

	// Read the version before aggregating. A concurrent commit can supersede
	// this key, but a delayed fill can never populate the new version's key.
	version, err := r.versioned.ReportVersion(ctx, userID)
	if err != nil {
		return domain.Summary{}, err
	}
	key := fmt.Sprintf("report:summary:v1:%s:%s:%s:%d", strings.ToLower(userID), start.Format(time.DateOnly), end.Format(time.DateOnly), version)
	result, hit, cacheErr := r.cache.Get(ctx, key)
	switch {
	case cacheErr != nil:
		r.logger.WarnContext(ctx, "report cache unavailable", "operation", "get")
	case hit:
		r.logger.InfoContext(ctx, "report cache hit")
		return result, nil
	default:
		r.logger.InfoContext(ctx, "report cache miss")
	}

	result, err = r.calculate(ctx, userID, start, end)
	if err == nil && cacheErr == nil {
		if err := r.cache.Set(ctx, key, result); err != nil {
			r.logger.WarnContext(ctx, "report cache unavailable", "operation", "set")
		}
	}
	return result, err
}

func (r *Reports) calculate(ctx context.Context, userID string, start, end time.Time) (domain.Summary, error) {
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
