package transport

import (
	"context"
	"testing"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type summaryReader struct{}

func (summaryReader) CategorySpending(_ context.Context, _ string, from, _ time.Time) ([]domain.CategorySpending, error) {
	if from.Day() == 1 {
		return nil, usecase.ErrReportOverflow
	}
	return []domain.CategorySpending{
		{Category: "books", MonthlyLimitMinor: proto.Int64(50)},
		{Category: "travel", SpentMinor: 7},
	}, nil
}

func TestGetSummaryRPC(t *testing.T) {
	server := NewLedgerServer(nil, nil, usecase.NewReports(summaryReader{}))
	const user = "12345678-1234-4234-8234-123456789abc"
	for _, tc := range []struct {
		name, user string
		period     *ledgerv1.DateRange
		code       codes.Code
		reason     string
	}{
		{"success", user, &ledgerv1.DateRange{From: proto.String("2024-02-29"), To: proto.String("2024-02-29")}, codes.OK, ""},
		{"missing period", user, nil, codes.InvalidArgument, "INVALID_PERIOD"},
		{"invalid identity", "", nil, codes.Unauthenticated, ""},
		{"overflow", user, &ledgerv1.DateRange{From: proto.String("2024-02-01"), To: proto.String("2024-02-29")}, codes.Internal, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := server.GetSummary(t.Context(), &ledgerv1.GetSummaryRequest{UserId: tc.user, Period: tc.period})
			if status.Code(err) != tc.code {
				t.Fatalf("GetSummary error = %v, want %v", err, tc.code)
			}
			if tc.reason != "" {
				details := status.Convert(err).Details()
				if len(details) != 1 {
					t.Fatalf("GetSummary error details = %v", details)
				}
				info, ok := details[0].(*errdetails.ErrorInfo)
				if !ok || info.GetReason() != tc.reason {
					t.Fatalf("GetSummary error details = %v, want %q", details, tc.reason)
				}
			}
			if tc.code == codes.OK {
				want := &ledgerv1.GetSummaryResponse{TotalMinor: 7, Categories: []*ledgerv1.CategorySummary{
					{Category: "books", LimitMinor: proto.Int64(50), UsagePercent: proto.Float64(0)},
					{Category: "travel", SpentMinor: 7},
				}}
				if !proto.Equal(got, want) {
					t.Fatalf("GetSummary = %v, want %v", got, want)
				}
			}
		})
	}
}
