package reporthttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type summaryClientFunc func(*ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error)

func (f summaryClientFunc) GetSummary(_ context.Context, req *ledgerv1.GetSummaryRequest, _ ...grpc.CallOption) (*ledgerv1.GetSummaryResponse, error) {
	return f(req)
}

func TestSummaryRoute(t *testing.T) {
	const (
		user  = "12345678-1234-4234-8234-123456789abc"
		other = "12345678-1234-4234-8234-123456789abd"
		valid = "?from=2024-02-01&to=2024-02-29"
	)
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("JWT_SECRET", hex.EncodeToString(key))
	t.Setenv("JWT_TTL", "1h")
	tokens, err := jwtauth.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	token, err := tokens.Issue(user)
	if err != nil {
		t.Fatal(err)
	}
	invalidPeriod, err := status.New(codes.InvalidArgument, "invalid date").WithDetails(&errdetails.ErrorInfo{Reason: "INVALID_PERIOD"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, query, token string
		code                       int
		body                       string
		result                     *ledgerv1.GetSummaryResponse
		rpcErr                     error
	}{
		{"success", "GET", valid, token, 200, `{"total_minor":7,"categories":[{"category":"books","spent_minor":0,"limit_minor":50,"usage_percent":0},{"category":"travel","spent_minor":7,"limit_minor":null,"usage_percent":null}]}`,
			&ledgerv1.GetSummaryResponse{TotalMinor: 7, Categories: []*ledgerv1.CategorySummary{
				{Category: "books", LimitMinor: proto.Int64(50), UsagePercent: proto.Float64(0)},
				{Category: "travel", SpentMinor: 7},
			}}, nil},
		{"empty", "GET", valid, token, 200, `{"total_minor":0,"categories":[]}`, &ledgerv1.GetSummaryResponse{}, nil},
		{"no token", "GET", valid, "", 401, "UNAUTHENTICATED", nil, nil},
		{"invalid token", "GET", valid, token + "x", 401, "UNAUTHENTICATED", nil, nil},
		{"missing date", "GET", "?from=2024-02-01", token, 400, "INVALID_PERIOD", nil, nil},
		{"malformed query", "GET", valid + "%zz", token, 400, "INVALID_PERIOD", nil, nil},
		{"duplicate date", "GET", valid + "&from=2024-02-02", token, 400, "INVALID_PERIOD", nil, nil},
		{"spoof query", "GET", valid + "&user_id=" + other, token, 400, "INVALID_PERIOD", nil, nil},
		{"invalid date", "GET", "?from=2024-02-01&to=2024-02-30", token, 400, "INVALID_PERIOD", nil, invalidPeriod.Err()},
		{"overflow", "GET", valid, token, 500, `{"error":{"code":"INTERNAL","message":"Internal Server Error"}}`, nil, status.Error(codes.Internal, "private error")},
		{"bad method", "POST", valid, token, 405, "METHOD_NOT_ALLOWED", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			calls := 0
			RegisterRoutes(mux, summaryClientFunc(func(req *ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error) {
				calls++
				period := req.GetPeriod()
				if req.GetUserId() != user || "?from="+period.GetFrom()+"&to="+period.GetTo() != tc.query {
					t.Fatalf("unexpected RPC request: %v", req)
				}
				return tc.result, tc.rpcErr
			}), tokens)
			req := httptest.NewRequest(tc.method, "/api/reports/summary"+tc.query, nil)
			req.Header.Set("X-User-ID", other)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.body) {
				t.Fatalf("response = %d %s, want %d containing %s", w.Code, w.Body.String(), tc.code, tc.body)
			}
			wantCalls := 0
			if tc.result != nil || tc.rpcErr != nil {
				wantCalls = 1
			}
			if calls != wantCalls || w.Header().Get("Cache-Control") != "no-store" ||
				(tc.code == 401 && w.Header().Get("WWW-Authenticate") != "Bearer") ||
				(tc.code == 405 && w.Header().Get("Allow") != "GET") {
				t.Fatalf("unexpected calls or headers: %d %v", calls, w.Header())
			}
		})
	}
}
