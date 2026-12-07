package budgethttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	aliceID = "be7de359-3a1f-4ad9-a484-556f788d58c0"
	bobID   = "898cc76c-3f7c-4150-808c-18d748aa1730"
)

type testClient struct {
	upsert func(*ledgerv1.UpsertBudgetRequest) (*ledgerv1.UpsertBudgetResponse, error)
	list   func(*ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error)
}

func (c testClient) UpsertBudget(_ context.Context, request *ledgerv1.UpsertBudgetRequest, _ ...grpc.CallOption) (*ledgerv1.UpsertBudgetResponse, error) {
	return c.upsert(request)
}

func (c testClient) ListBudgets(_ context.Context, request *ledgerv1.ListBudgetsRequest, _ ...grpc.CallOption) (*ledgerv1.ListBudgetsResponse, error) {
	return c.list(request)
}

func TestBudgetRoutes(t *testing.T) {
	created := false
	stamp := timestamppb.New(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	const max = 9223372036854775807
	stored := &ledgerv1.Budget{Category: "food", LimitMinor: max, CreatedAt: stamp, UpdatedAt: stamp}
	client := testClient{
		upsert: func(request *ledgerv1.UpsertBudgetRequest) (*ledgerv1.UpsertBudgetResponse, error) {
			if request.GetUserId() != aliceID || request.GetCategory() != " Food " || request.GetLimitMinor() != max {
				t.Fatalf("unexpected upsert request: %v", request)
			}
			out := &ledgerv1.UpsertBudgetResponse{Budget: stored, Created: !created}
			created = true
			return out, nil
		},
		list: func(request *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error) {
			switch request.GetUserId() {
			case aliceID:
				return &ledgerv1.ListBudgetsResponse{Budgets: []*ledgerv1.Budget{stored}}, nil
			case bobID:
				return &ledgerv1.ListBudgetsResponse{}, nil
			default:
				t.Fatalf("unexpected list request: %v", request)
				return nil, nil
			}
		},
	}
	mux, alice, bob := budgetMux(t, client)
	const body = `{"category":" Food ","limit_minor":9223372036854775807}`
	const storedJSON = `{"category":"food","limit_minor":9223372036854775807,"created_at":"2026-12-01T12:00:00Z","updated_at":"2026-12-01T12:00:00Z"}`
	for _, tc := range []struct {
		name, method, token, body string
		status                    int
		want                      string
	}{
		{"create at body size limit", "POST", alice, body + strings.Repeat(" ", 4096-len(body)), 201, storedJSON},
		{"update", "POST", alice, body, 200, storedJSON},
		{"list", "GET", alice, "", 200, `{"budgets":[` + storedJSON + `]}`},
		{"empty list", "GET", bob, "", 200, `{"budgets":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := budgetRequest(mux, tc.method, tc.token, "application/json; charset=utf-8", tc.body)
			if response.Code != tc.status || response.Body.String() != tc.want ||
				response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("response = %d %s, headers = %v", response.Code, response.Body, response.Header())
			}
		})
	}
}

func TestBudgetRouteErrors(t *testing.T) {
	invalid, err := status.New(codes.InvalidArgument, "private upstream detail").
		WithDetails(&errdetails.ErrorInfo{Reason: "INVALID_LIMIT_MINOR", Domain: "ledger"})
	if err != nil {
		t.Fatal(err)
	}
	client := testClient{
		upsert: func(request *ledgerv1.UpsertBudgetRequest) (*ledgerv1.UpsertBudgetResponse, error) {
			if request.GetUserId() != aliceID || request.GetLimitMinor() != 0 {
				t.Fatalf("unexpected upsert request: %v", request)
			}
			return nil, invalid.Err()
		},
		list: func(request *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error) {
			if request.GetUserId() != aliceID {
				t.Fatalf("unexpected list request: %v", request)
			}
			return nil, status.Error(codes.DeadlineExceeded, "private upstream detail")
		},
	}
	mux, alice, _ := budgetMux(t, client)
	const jsonType = "application/json"
	for _, tc := range []struct {
		name, method, token, media, body string
		status                           int
		code                             string
	}{
		{"missing token", "POST", "", jsonType, `{}`, 401, "UNAUTHENTICATED"},
		{"invalid token", "GET", "invalid.jwt.token", "", "", 401, "UNAUTHENTICATED"},
		{"wrong method", "DELETE", alice, "", "", 405, "METHOD_NOT_ALLOWED"},
		{"wrong media", "POST", alice, "text/plain", `{}`, 415, "UNSUPPORTED_MEDIA_TYPE"},
		{"oversize", "POST", alice, jsonType, strings.Repeat(" ", 4097), 413, "BODY_TOO_LARGE"},
		{"malformed", "POST", alice, jsonType, `{"category":`, 400, "INVALID_JSON"},
		{"array", "POST", alice, jsonType, `[]`, 400, "INVALID_JSON"},
		{"null", "POST", alice, jsonType, `null`, 400, "INVALID_JSON"},
		{"missing field", "POST", alice, jsonType, `{"category":"food"}`, 400, "INVALID_JSON"},
		{"null field", "POST", alice, jsonType, `{"category":null,"limit_minor":1}`, 400, "INVALID_JSON"},
		{"injected ID", "POST", alice, jsonType, `{"category":"food","limit_minor":1,"user_id":"` + bobID + `"}`, 400, "INVALID_JSON"},
		{"duplicate field", "POST", alice, jsonType, `{"category":"food","limit_minor":1,"limit_minor":2}`, 400, "INVALID_JSON"},
		{"extra object", "POST", alice, jsonType, `{"category":"food","limit_minor":1}{}`, 400, "INVALID_JSON"},
		{"string limit", "POST", alice, jsonType, `{"category":"food","limit_minor":"1"}`, 400, "INVALID_JSON"},
		{"fraction", "POST", alice, jsonType, `{"category":"food","limit_minor":1.5}`, 400, "INVALID_JSON"},
		{"overflow", "POST", alice, jsonType, `{"category":"food","limit_minor":9223372036854775808}`, 400, "INVALID_JSON"},
		{"underflow", "POST", alice, jsonType, `{"category":"food","limit_minor":-9223372036854775809}`, 400, "INVALID_JSON"},
		{"invalid limit", "POST", alice, jsonType, `{"category":"food","limit_minor":0}`, 400, "INVALID_LIMIT_MINOR"},
		{"Ledger timeout", "GET", alice, "", "", 504, "DEADLINE_EXCEEDED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := budgetRequest(mux, tc.method, tc.token, tc.media, tc.body)
			var payload struct {
				Error struct{ Code, Message string }
			}
			err := json.Unmarshal(response.Body.Bytes(), &payload)
			if err != nil || response.Code != tc.status || payload.Error.Code != tc.code || payload.Error.Message == "" ||
				strings.Contains(response.Body.String(), "private upstream detail") {
				t.Fatalf("response = %d %s, decode error = %v", response.Code, response.Body, err)
			}
			if tc.status == 405 && response.Header().Get("Allow") != "GET, POST" {
				t.Error("wrong Allow header")
			}
			if tc.status == 401 && response.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("missing Bearer challenge")
			}
		})
	}
}

func budgetMux(t *testing.T, client Client) (http.Handler, string, string) {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("JWT_SECRET", hex.EncodeToString(key))
	t.Setenv("JWT_TTL", "1h")
	tokens, err := jwtauth.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	alice, err := tokens.Issue(aliceID)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := tokens.Issue(bobID)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, client, tokens)
	return mux, alice, bob
}

func budgetRequest(handler http.Handler, method, token, media, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/api/budgets?user_id="+bobID, strings.NewReader(body))
	request.Header.Set("X-User-ID", bobID)
	request.Header.Set("Content-Type", media)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
