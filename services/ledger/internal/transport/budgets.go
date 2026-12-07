package transport

import (
	"context"
	"errors"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type LedgerServer struct {
	ledgerv1.UnimplementedLedgerServiceServer
	budgets      *usecase.Budgets
	transactions *usecase.Transactions
	reports      *usecase.Reports
}

func NewLedgerServer(budgets *usecase.Budgets, transactions *usecase.Transactions, reports *usecase.Reports) *LedgerServer {
	return &LedgerServer{budgets: budgets, transactions: transactions, reports: reports}
}

func (s *LedgerServer) UpsertBudget(ctx context.Context, request *ledgerv1.UpsertBudgetRequest) (*ledgerv1.UpsertBudgetResponse, error) {
	budget, created, err := s.budgets.Upsert(ctx, request.GetUserId(), request.GetCategory(), request.GetLimitMinor())
	if err != nil {
		return nil, ledgerError(err)
	}
	return &ledgerv1.UpsertBudgetResponse{Budget: toProtoBudget(budget), Created: created}, nil
}

func (s *LedgerServer) ListBudgets(ctx context.Context, request *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error) {
	budgets, err := s.budgets.List(ctx, request.GetUserId())
	if err != nil {
		return nil, ledgerError(err)
	}
	result := make([]*ledgerv1.Budget, 0, len(budgets))
	for _, budget := range budgets {
		result = append(result, toProtoBudget(budget))
	}
	return &ledgerv1.ListBudgetsResponse{Budgets: result}, nil
}

func toProtoBudget(budget domain.Budget) *ledgerv1.Budget {
	return &ledgerv1.Budget{
		Category:   budget.Category,
		LimitMinor: budget.LimitMinor,
		CreatedAt:  timestamppb.New(budget.CreatedAt),
		UpdatedAt:  timestamppb.New(budget.UpdatedAt),
	}
}

func ledgerError(err error) error {
	code, reason := ledgerProblem(err)
	if reason == "" {
		switch {
		case errors.Is(err, usecase.ErrInvalidUserID):
			return status.Error(codes.Unauthenticated, usecase.ErrInvalidUserID.Error())
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return status.FromContextError(err).Err()
		default:
			return status.Error(codes.Internal, "ledger service error")
		}
	}
	rpcStatus := status.New(code, err.Error())
	withDetails, detailErr := rpcStatus.WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: "ledger"})
	if detailErr != nil {
		return rpcStatus.Err()
	}
	return withDetails.Err()
}

func ledgerProblem(err error) (codes.Code, string) {
	switch {
	case errors.Is(err, usecase.ErrInvalidCategory):
		return codes.InvalidArgument, "INVALID_CATEGORY"
	case errors.Is(err, usecase.ErrInvalidLimitMinor):
		return codes.InvalidArgument, "INVALID_LIMIT_MINOR"
	case errors.Is(err, usecase.ErrInvalidAmount), errors.Is(err, usecase.ErrCSVAmount):
		return codes.InvalidArgument, "INVALID_AMOUNT_MINOR"
	case errors.Is(err, usecase.ErrInvalidDescription):
		return codes.InvalidArgument, "INVALID_DESCRIPTION"
	case errors.Is(err, usecase.ErrInvalidDate):
		return codes.InvalidArgument, "INVALID_DATE"
	case errors.Is(err, usecase.ErrInvalidPeriod):
		return codes.InvalidArgument, "INVALID_PERIOD"
	case errors.Is(err, usecase.ErrBudgetExceeded):
		return codes.FailedPrecondition, "BUDGET_EXCEEDED"
	case errors.Is(err, usecase.ErrCSVHeader):
		return codes.InvalidArgument, "INVALID_CSV_HEADER"
	case errors.Is(err, usecase.ErrCSVFormat):
		return codes.InvalidArgument, "INVALID_CSV"
	case errors.Is(err, usecase.ErrCSVColumns):
		return codes.InvalidArgument, "INVALID_CSV_COLUMNS"
	case errors.Is(err, usecase.ErrCSVTooLarge):
		return codes.ResourceExhausted, "CSV_TOO_LARGE"
	case errors.Is(err, usecase.ErrCSVTooMany):
		return codes.ResourceExhausted, "CSV_TOO_MANY_RECORDS"
	default:
		return codes.Internal, ""
	}
}
