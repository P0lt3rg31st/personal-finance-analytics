package grpcclient

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/grpcserver"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGRPCSmoke(t *testing.T) {
	authAddr := startServer(t, func(server *grpc.Server) {
		authv1.RegisterAuthServiceServer(server, authv1.UnimplementedAuthServiceServer{})
	})
	ledgerAddr := startServer(t, func(server *grpc.Server) {
		ledgerv1.RegisterLedgerServiceServer(server, ledgerv1.UnimplementedLedgerServiceServer{})
	})

	clients, err := New(authAddr, ledgerAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clients.Close() })

	ctx := t.Context()
	if err := clients.Check(ctx); err != nil {
		t.Fatal(err)
	}

	t.Run("Register", func(t *testing.T) {
		_, err := clients.Auth.Register(ctx, &authv1.RegisterRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("Login", func(t *testing.T) {
		_, err := clients.Auth.Login(ctx, &authv1.LoginRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("UpsertBudget", func(t *testing.T) {
		_, err := clients.Ledger.UpsertBudget(ctx, &ledgerv1.UpsertBudgetRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("ListBudgets", func(t *testing.T) {
		_, err := clients.Ledger.ListBudgets(ctx, &ledgerv1.ListBudgetsRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("CreateTransaction", func(t *testing.T) {
		_, err := clients.Ledger.CreateTransaction(ctx, &ledgerv1.CreateTransactionRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("ListTransactions", func(t *testing.T) {
		_, err := clients.Ledger.ListTransactions(ctx, &ledgerv1.ListTransactionsRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("GetSummary", func(t *testing.T) {
		_, err := clients.Ledger.GetSummary(ctx, &ledgerv1.GetSummaryRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("ExportCSV", func(t *testing.T) {
		_, err := clients.Ledger.ExportCSV(ctx, &ledgerv1.ExportCSVRequest{})
		assertUnimplemented(t, err)
	})
	t.Run("ImportCSV", func(t *testing.T) {
		_, err := clients.Ledger.ImportCSV(ctx, &ledgerv1.ImportCSVRequest{})
		assertUnimplemented(t, err)
	})
}

func TestDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
	}{
		{name: "default"},
		{name: "earlier caller deadline", timeout: time.Second},
		{name: "later caller deadline", timeout: time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.Context()
			if tc.timeout != 0 {
				ctx, cancel := context.WithTimeout(parent, tc.timeout)
				defer cancel()
				parent = ctx
			}
			start := time.Now()
			var callCtx context.Context
			invoke := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
				callCtx = ctx
				deadline, ok := ctx.Deadline()
				if !ok {
					t.Fatal("RPC context has no deadline")
				}
				if parentDeadline, ok := parent.Deadline(); ok && parentDeadline.Before(start.Add(rpcTimeout)) {
					if !deadline.Equal(parentDeadline) {
						t.Errorf("deadline = %v, want caller deadline %v", deadline, parentDeadline)
					}
				} else if deadline.Before(start.Add(rpcTimeout)) || deadline.After(time.Now().Add(rpcTimeout)) {
					t.Errorf("deadline = %v, want a timeout of %v", deadline, rpcTimeout)
				}
				return nil
			}

			if err := withDeadline(parent, "/test/Call", nil, nil, nil, invoke); err != nil {
				t.Fatal(err)
			}
			if callCtx.Err() != context.Canceled {
				t.Errorf("RPC context error after invocation = %v, want canceled", callCtx.Err())
			}
		})
	}
}

func startServer(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, _ := grpcserver.New(register)
	t.Cleanup(server.Stop)
	t.Cleanup(func() { listener.Close() })
	go server.Serve(listener)
	return listener.Addr().String()
}

func assertUnimplemented(t *testing.T, err error) {
	t.Helper()
	result := status.Convert(err)
	if result.Code() != codes.Unimplemented || !strings.HasPrefix(result.Message(), "method ") {
		t.Fatalf("RPC error = %v, want Unimplemented from the registered method", err)
	}
}
