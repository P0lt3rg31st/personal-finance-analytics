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
)

type transactionRepo struct {
	usecase.TransactionWriter
	exceeds bool
}

func (r transactionRepo) WithinTransaction(_ context.Context, work func(usecase.TransactionWriter) error) error {
	return work(r)
}

func (r transactionRepo) LockCategory(context.Context, string, string) error { return nil }

func (r transactionRepo) ExceedsBudget(context.Context, domain.Transaction, time.Time, time.Time) (bool, error) {
	return r.exceeds, nil
}

func (r transactionRepo) CreateTransaction(_ context.Context, expense domain.Transaction) (domain.Transaction, error) {
	expense.ID = "stored"
	expense.CreatedAt = expense.Date.Add(time.Hour)
	return expense, nil
}

func TestTransactionRPCs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		amount  int64
		date    string
		exceeds bool
		code    codes.Code
		reason  string
	}{
		{"created", 1, "2024-02-29", false, codes.OK, ""},
		{"nonpositive", 0, "2024-02-29", false, codes.InvalidArgument, "INVALID_AMOUNT_MINOR"},
		{"invalid date", 1, "2023-02-29", false, codes.InvalidArgument, "INVALID_DATE"},
		{"budget exceeded", 1, "2024-02-29", true, codes.FailedPrecondition, "BUDGET_EXCEEDED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := NewLedgerServer(nil, usecase.NewTransactions(nil, transactionRepo{exceeds: tc.exceeds}), nil)
			result, err := server.CreateTransaction(t.Context(), &ledgerv1.CreateTransactionRequest{
				UserId: budgetUser, AmountMinor: tc.amount, Category: " Food ", Date: tc.date, Description: "Lunch",
			})
			if status.Code(err) != tc.code {
				t.Fatalf("error = %v, want %s", err, tc.code)
			}
			if tc.code != codes.OK {
				details := status.Convert(err).Details()
				if len(details) != 1 {
					t.Fatalf("unexpected error details: %v", details)
				}
				info, ok := details[0].(*errdetails.ErrorInfo)
				if !ok || info.GetReason() != tc.reason || result != nil {
					t.Fatalf("unexpected reply: %v, error details = %v", result, details)
				}
				return
			}
			got := result.GetTransaction()
			if got.GetId() != "stored" || got.GetAmountMinor() != tc.amount || got.GetDate() != tc.date ||
				got.GetCategory() != "food" || got.GetDescription() != "Lunch" ||
				got.GetCreatedAt().AsTime().Format(time.RFC3339) != "2024-02-29T01:00:00Z" {
				t.Fatalf("unexpected expense reply: %v", got)
			}
		})
	}
}
