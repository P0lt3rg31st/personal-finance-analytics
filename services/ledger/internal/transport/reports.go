package transport

import (
	"context"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
)

func (s *LedgerServer) GetSummary(ctx context.Context, req *ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error) {
	period := req.GetPeriod()
	if period == nil {
		period = &ledgerv1.DateRange{}
	}
	summary, err := s.reports.Summary(ctx, req.GetUserId(), period.From, period.To)
	if err != nil {
		return nil, ledgerError(err)
	}
	categories := make([]*ledgerv1.CategorySummary, 0, len(summary.Categories))
	for _, row := range summary.Categories {
		categories = append(categories, &ledgerv1.CategorySummary{
			Category: row.Category, SpentMinor: row.SpentMinor,
			LimitMinor: row.LimitMinor, UsagePercent: row.UsagePercent,
		})
	}
	return &ledgerv1.GetSummaryResponse{TotalMinor: summary.TotalMinor, Categories: categories}, nil
}
