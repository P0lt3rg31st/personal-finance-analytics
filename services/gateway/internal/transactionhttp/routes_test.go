package transactionhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type verifier struct{}

func (verifier) Verify(token string) (string, error) {
	if token == "valid" {
		return "authenticated-user", nil
	}
	return "", status.Error(codes.Unauthenticated, "invalid token")
}

type stubClient struct {
	Client
	create func(*ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error)
	list   func(*ledgerv1.ListTransactionsRequest) (*ledgerv1.ListTransactionsResponse, error)
}

func (c stubClient) CreateTransaction(_ context.Context, req *ledgerv1.CreateTransactionRequest, _ ...grpc.CallOption) (*ledgerv1.CreateTransactionResponse, error) {
	return c.create(req)
}
func (c stubClient) ListTransactions(_ context.Context, req *ledgerv1.ListTransactionsRequest, _ ...grpc.CallOption) (*ledgerv1.ListTransactionsResponse, error) {
	return c.list(req)
}

func TestTransactionRoutes(t *testing.T) {
	const valid = `{"amount_minor":9223372036854775807,"category":" Food ","date":"2024-02-29"}`
	for _, tc := range []struct {
		name, method, query, body, token string
		status                           int
		response                         string
	}{
		{"create", "POST", "", valid, "valid", 201, `"amount_minor":9223372036854775807`},
		{"over budget", "POST", "", strings.Replace(valid, "9223372036854775807", "1", 1), "valid", 409, `"code":"BUDGET_EXCEEDED","message":"Budget limit exceeded"`},
		{"list", "GET", "?from=2024-02-29", "", "valid", 200, `{"transactions":[]}`},
		{"get without token", "GET", "", "", "", 401, "UNAUTHENTICATED"},
		{"post without token", "POST", "", valid, "", 401, "UNAUTHENTICATED"},
		{"bad token", "GET", "", "", "bad", 401, "UNAUTHENTICATED"},
		{"spoof query", "GET", "?user_id=other", "", "valid", 400, "INVALID_PERIOD"},
		{"duplicate query", "GET", "?to=2024-02-29&to=2024-03-01", "", "valid", 400, "INVALID_PERIOD"},
		{"spoof body", "POST", "", valid[:len(valid)-1] + `,"user_id":"other"}`, "valid", 400, "INVALID_JSON"},
		{"unknown field", "POST", "", valid[:len(valid)-1] + `,"extra":1}`, "valid", 400, "INVALID_JSON"},
		{"fraction", "POST", "", strings.Replace(valid, "9223372036854775807", "1.5", 1), "valid", 400, "INVALID_JSON"},
		{"overflow", "POST", "", strings.Replace(valid, "9223372036854775807", "9223372036854775808", 1), "valid", 400, "INVALID_JSON"},
		{"missing date", "POST", "", `{"amount_minor":1,"category":"food"}`, "valid", 400, "INVALID_JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			RegisterRoutes(mux, stubClient{
				create: func(req *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error) {
					if (tc.status != 201 && tc.status != 409) || req.UserId != "authenticated-user" ||
						req.Category != " Food " || req.Date != "2024-02-29" || req.Description != "" {
						t.Fatalf("unexpected create request: %v", req)
					}
					if tc.status == 409 {
						err, detailErr := status.New(codes.FailedPrecondition, "private detail").WithDetails(&errdetails.ErrorInfo{Reason: "BUDGET_EXCEEDED"})
						if detailErr != nil {
							t.Fatal(detailErr)
						}
						return nil, err.Err()
					}
					return &ledgerv1.CreateTransactionResponse{Transaction: &ledgerv1.Transaction{
						Id: "stored", AmountMinor: req.AmountMinor, Date: req.Date, Category: "food", CreatedAt: timestamppb.Now(),
					}}, nil
				},
				list: func(req *ledgerv1.ListTransactionsRequest) (*ledgerv1.ListTransactionsResponse, error) {
					if tc.status != 200 || req.UserId != "authenticated-user" || req.Period.GetFrom() != "2024-02-29" || req.Period.To != nil {
						t.Fatalf("unexpected list request: %v", req)
					}
					return &ledgerv1.ListTransactionsResponse{}, nil
				},
			}, verifier{})
			req := httptest.NewRequest(tc.method, "/api/transactions"+tc.query, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-User-ID", "spoofed-user")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			res := httptest.NewRecorder()
			mux.ServeHTTP(res, req)
			if res.Code != tc.status || !strings.Contains(res.Body.String(), tc.response) || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("response = %d %s", res.Code, res.Body.String())
			}
		})
	}
}
