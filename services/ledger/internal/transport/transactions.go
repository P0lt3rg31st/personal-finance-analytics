package transport

import (
	"context"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *LedgerServer) CreateTransaction(ctx context.Context, req *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error) {
	expense, err := s.transactions.Create(ctx, req.GetUserId(), req.GetAmountMinor(), req.GetCategory(), req.GetDescription(), req.GetDate())
	if err != nil {
		return nil, ledgerError(err)
	}
	return &ledgerv1.CreateTransactionResponse{Transaction: toProtoTransaction(expense)}, nil
}

func (s *LedgerServer) ListTransactions(ctx context.Context, req *ledgerv1.ListTransactionsRequest) (*ledgerv1.ListTransactionsResponse, error) {
	period := req.GetPeriod()
	if period == nil {
		period = &ledgerv1.DateRange{}
	}
	expenses, err := s.transactions.List(ctx, req.GetUserId(), period.From, period.To)
	if err != nil {
		return nil, ledgerError(err)
	}
	result := make([]*ledgerv1.Transaction, 0, len(expenses))
	for _, expense := range expenses {
		result = append(result, toProtoTransaction(expense))
	}
	return &ledgerv1.ListTransactionsResponse{Transactions: result}, nil
}

func toProtoTransaction(expense domain.Transaction) *ledgerv1.Transaction {
	return &ledgerv1.Transaction{
		Id: expense.ID, AmountMinor: expense.AmountMinor, Category: expense.Category,
		Description: expense.Description, Date: expense.Date.Format(time.DateOnly),
		CreatedAt: timestamppb.New(expense.CreatedAt),
	}
}
