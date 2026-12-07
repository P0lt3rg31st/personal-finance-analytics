package transport

import (
	"context"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
)

func (s *LedgerServer) ExportCSV(ctx context.Context, req *ledgerv1.ExportCSVRequest) (*ledgerv1.ExportCSVResponse, error) {
	period := req.GetPeriod()
	if period == nil {
		period = &ledgerv1.DateRange{}
	}
	data, err := s.transactions.ExportCSV(ctx, req.GetUserId(), period.From, period.To)
	if err != nil {
		return nil, ledgerError(err)
	}
	return &ledgerv1.ExportCSVResponse{Csv: data}, nil
}

func (s *LedgerServer) ImportCSV(ctx context.Context, req *ledgerv1.ImportCSVRequest) (*ledgerv1.ImportCSVResponse, error) {
	result, err := s.transactions.ImportCSV(ctx, req.GetUserId(), req.GetCsv())
	if err != nil {
		return nil, ledgerError(err)
	}
	response := &ledgerv1.ImportCSVResponse{
		Total: int32(result.Total), Imported: int32(result.Imported), Rejected: int32(len(result.Errors)),
	}
	for _, row := range result.Errors {
		_, reason := ledgerProblem(row.Err)
		response.Errors = append(response.Errors, &ledgerv1.ImportRowError{
			Record: int32(row.Record), Code: reason, Message: row.Err.Error(),
		})
	}
	return response, nil
}
