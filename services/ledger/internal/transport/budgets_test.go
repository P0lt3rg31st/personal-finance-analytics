package transport

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const budgetUser = "be7de359-3a1f-4ad9-a484-556f788d58c0"

type budgetRepo struct {
	usecase.TransactionWriter
	upsert func(userID, category string, limit int64) (domain.Budget, bool, error)
	list   func(userID string) ([]domain.Budget, error)
	txErr  error
}

func (r budgetRepo) UpsertBudget(_ context.Context, userID, category string, limit int64) (domain.Budget, bool, error) {
	return r.upsert(userID, category, limit)
}

func (r budgetRepo) ListBudgets(_ context.Context, userID string) ([]domain.Budget, error) {
	return r.list(userID)
}

func (r budgetRepo) WithinTransaction(_ context.Context, work func(usecase.TransactionWriter) error) error {
	if err := work(r); err != nil {
		return err
	}
	return r.txErr
}

func TestUpsertBudgetValidation(t *testing.T) {
	server := NewLedgerServer(usecase.NewBudgets(nil, nil), nil, nil)
	for _, tc := range []struct {
		name, user, category string
		limit                int64
		code                 codes.Code
		reason               string
	}{
		{"missing user", "", "food", 1, codes.Unauthenticated, ""},
		{"invalid UUID", "wrong", "food", 1, codes.Unauthenticated, ""},
		{"zero UUID", "00000000-0000-0000-0000-000000000000", "food", 1, codes.Unauthenticated, ""},
		{"empty category", budgetUser, "", 1, codes.InvalidArgument, "INVALID_CATEGORY"},
		{"whitespace category", budgetUser, " \t\u00a0", 1, codes.InvalidArgument, "INVALID_CATEGORY"},
		{"long category", budgetUser, strings.Repeat("Е", 101), 1, codes.InvalidArgument, "INVALID_CATEGORY"},
		{"NUL category", budgetUser, "food\x00", 1, codes.InvalidArgument, "INVALID_CATEGORY"},
		{"invalid UTF-8", budgetUser, "\xff", 1, codes.InvalidArgument, "INVALID_CATEGORY"},
		{"zero limit", budgetUser, "food", 0, codes.InvalidArgument, "INVALID_LIMIT_MINOR"},
		{"negative limit", budgetUser, "food", -1, codes.InvalidArgument, "INVALID_LIMIT_MINOR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := server.UpsertBudget(t.Context(), &ledgerv1.UpsertBudgetRequest{
				UserId: tc.user, Category: tc.category, LimitMinor: tc.limit,
			})
			rpcStatus := status.Convert(err)
			if rpcStatus.Code() != tc.code {
				t.Fatalf("error = %v, want %v", err, tc.code)
			}
			if tc.reason != "" {
				details := rpcStatus.Details()
				if len(details) != 1 {
					t.Fatalf("unexpected error details: %v", details)
				}
				info, ok := details[0].(*errdetails.ErrorInfo)
				if !ok || info.GetReason() != tc.reason {
					t.Fatalf("error details = %v, want %s", details, tc.reason)
				}
			}
		})
	}
	if _, err := server.ListBudgets(t.Context(), nil); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("list without user = %v, want Unauthenticated", err)
	}
}

func TestBudgetRPCs(t *testing.T) {
	stamp := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	category := strings.Repeat("е", 100)
	stored := domain.Budget{UserID: budgetUser, Category: category, LimitMinor: math.MaxInt64, CreatedAt: stamp, UpdatedAt: stamp}
	request := &ledgerv1.UpsertBudgetRequest{UserId: budgetUser, Category: "\t" + strings.ToUpper(category) + "\u00a0", LimitMinor: math.MaxInt64}
	repo := budgetRepo{
		upsert: func(user, name string, limit int64) (domain.Budget, bool, error) {
			if user != budgetUser || name != category || limit != math.MaxInt64 {
				t.Fatalf("unexpected upsert args: %q %q %d", user, name, limit)
			}
			return stored, true, nil
		},
		list: func(user string) ([]domain.Budget, error) {
			if user != budgetUser {
				t.Fatalf("unexpected list user: %q", user)
			}
			return []domain.Budget{stored}, nil
		},
	}
	server := NewLedgerServer(usecase.NewBudgets(repo, repo), nil, nil)
	upsert, err := server.UpsertBudget(t.Context(), request)
	if err != nil || !upsert.GetCreated() {
		t.Fatalf("upsert = %v, error = %v", upsert, err)
	}
	list, err := server.ListBudgets(t.Context(), &ledgerv1.ListBudgetsRequest{UserId: budgetUser})
	if err != nil || len(list.GetBudgets()) != 1 {
		t.Fatalf("list = %v, error = %v", list, err)
	}
	for _, got := range []*ledgerv1.Budget{upsert.GetBudget(), list.GetBudgets()[0]} {
		if got.GetCategory() != category || got.GetLimitMinor() != math.MaxInt64 ||
			!got.GetCreatedAt().AsTime().Equal(stamp) || !got.GetUpdatedAt().AsTime().Equal(stamp) {
			t.Fatalf("unexpected budget: %v", got)
		}
	}

	repo.txErr = errors.New("private database detail")
	server = NewLedgerServer(usecase.NewBudgets(repo, repo), nil, nil)
	upsert, err = server.UpsertBudget(t.Context(), request)
	if upsert != nil || status.Code(err) != codes.Internal || strings.Contains(err.Error(), "private") {
		t.Fatalf("failed commit = %v, error = %v", upsert, err)
	}
}
