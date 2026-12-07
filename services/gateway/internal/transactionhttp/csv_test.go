package transactionhttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/csvlimits"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const uploadHeader = "amount_minor,category,description,date\n"

type csvClientStub struct {
	export func(context.Context, *ledgerv1.ExportCSVRequest) (*ledgerv1.ExportCSVResponse, error)
	load   func(context.Context, *ledgerv1.ImportCSVRequest) (*ledgerv1.ImportCSVResponse, error)
}

func (c csvClientStub) ExportCSV(ctx context.Context, req *ledgerv1.ExportCSVRequest, _ ...grpc.CallOption) (*ledgerv1.ExportCSVResponse, error) {
	return c.export(ctx, req)
}

func (c csvClientStub) ImportCSV(ctx context.Context, req *ledgerv1.ImportCSVRequest, _ ...grpc.CallOption) (*ledgerv1.ImportCSVResponse, error) {
	return c.load(ctx, req)
}

func csvRPCError(t *testing.T, code codes.Code, reason string) error {
	t.Helper()
	s, err := status.New(code, "internal detail").WithDetails(&errdetails.ErrorInfo{Reason: reason})
	if err != nil {
		t.Fatal(err)
	}
	return s.Err()
}

func TestCSVExportRoute(t *testing.T) {
	for _, tc := range []struct {
		query, token, reason string
		status               int
		rpcErr               error
	}{
		{"?from=2024-02-29&to=2024-02-29", "valid", "", 200, nil},
		{"?from=2024-02-29&to=2024-02-29", "", "UNAUTHENTICATED", 401, nil},
		{"?from=2024-02-29&to=2024-02-29", "bad", "UNAUTHENTICATED", 401, nil},
		{"?user_id=other", "valid", "INVALID_PERIOD", 400, nil},
		{"?to=a&to=b", "valid", "INVALID_PERIOD", 400, nil},
		{"?from=2024-03-01&to=2024-02-29", "valid", "INVALID_PERIOD", 400, csvRPCError(t, codes.InvalidArgument, "INVALID_PERIOD")},
	} {
		t.Run(fmt.Sprintf("%s/%s/%d", tc.query, tc.token, tc.status), func(t *testing.T) {
			mux := http.NewServeMux()
			RegisterCSVRoutes(mux, csvClientStub{export: func(_ context.Context, req *ledgerv1.ExportCSVRequest) (*ledgerv1.ExportCSVResponse, error) {
				if (tc.status != 200 && tc.rpcErr == nil) || req.GetUserId() != "authenticated-user" ||
					req.GetPeriod().GetTo() != "2024-02-29" || req.GetPeriod().GetFrom() == "" {
					t.Fatalf("unexpected request: %v", req)
				}
				return &ledgerv1.ExportCSVResponse{Csv: []byte(uploadHeader)}, tc.rpcErr
			}}, verifier{})
			req := httptest.NewRequest(http.MethodGet, "/api/transactions/export.csv"+tc.query, nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("X-User-ID", "other")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Header().Get("Cache-Control") != "no-store" ||
				strings.Contains(rec.Body.String(), "internal detail") || !strings.Contains(rec.Body.String(), tc.reason) {
				t.Fatalf("HTTP %d, %s, %v", rec.Code, rec.Body, rec.Header())
			}
			if tc.status == 200 && (rec.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
				rec.Header().Get("Content-Disposition") != `attachment; filename="transactions.csv"` ||
				rec.Body.String() != uploadHeader) {
				t.Fatalf("invalid download: %v %q", rec.Header(), rec.Body)
			}
		})
	}
}

func csvUpload(t *testing.T, fields []string, data string) (string, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range fields {
		part, err := writer.CreateFormFile(field, "expenses.csv")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.String(), writer.FormDataContentType()
}

func TestCSVImportRoute(t *testing.T) {
	atLimit := uploadHeader + strings.Repeat("\n", csvlimits.FileBytes-len(uploadHeader))
	for _, tc := range []struct {
		name, data, token string
		fields            []string
		transform         func(string) string
		rpcErr            error
		response          string
		code              int
	}{
		{name: "partial success", data: uploadHeader + "0,еда,,2024-02-29\n", token: "valid", fields: []string{"file"}, code: 200,
			response: `{"total":2,"imported":1,"rejected":1,"errors":[{"record":2,"code":"INVALID_AMOUNT_MINOR","message":"positive amount required"}]}`},
		{name: "empty report", data: uploadHeader, token: "valid", fields: []string{"file"}, code: 200,
			response: `{"total":0,"imported":0,"rejected":0,"errors":[]}`},
		{name: "bytes at limit", data: atLimit, token: "valid", fields: []string{"file"}, code: 200},
		{name: "file too large", data: atLimit + "\n", token: "valid", fields: []string{"file"}, code: 413, response: "CSV_TOO_LARGE"},
		{name: "request over limit", data: atLimit, token: "valid", fields: []string{"file"}, code: 413, response: "BODY_TOO_LARGE",
			transform: func(s string) string { return s + strings.Repeat("x", csvlimits.MultipartBytes-len(s)+1) }},
		{name: "request at limit", data: atLimit, token: "valid", fields: []string{"file"}, code: 200,
			transform: func(s string) string { return s + strings.Repeat("x", csvlimits.MultipartBytes-len(s)) }},
		{name: "missing", token: "valid", fields: []string{"wrong"}, code: 400, response: "INVALID_MULTIPART"},
		{name: "duplicate", token: "valid", fields: []string{"file", "file"}, code: 400, response: "INVALID_MULTIPART"},
		{name: "truncated", token: "valid", fields: []string{"file"}, code: 400, response: "INVALID_MULTIPART",
			transform: func(s string) string { return s[:strings.LastIndex(s, "\r\n--")] }},
		{name: "unsupported type", token: "valid", code: 415, response: "UNSUPPORTED_MEDIA_TYPE"},
		{name: "unauthorized", fields: []string{"file"}, code: 401, response: "UNAUTHENTICATED"},
		{name: "invalid CSV", token: "valid", fields: []string{"file"}, code: 400, response: "INVALID_CSV",
			rpcErr: csvRPCError(t, codes.InvalidArgument, "INVALID_CSV")},
		{name: "record limit", token: "valid", fields: []string{"file"}, code: 429, response: "CSV_TOO_MANY_RECORDS",
			rpcErr: csvRPCError(t, codes.ResourceExhausted, "CSV_TOO_MANY_RECORDS")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, contentType := csvUpload(t, tc.fields, tc.data)
			if tc.transform != nil {
				body = tc.transform(body)
			}
			if tc.fields == nil {
				contentType = "text/csv"
			}
			mux := http.NewServeMux()
			RegisterCSVRoutes(mux, csvClientStub{load: func(_ context.Context, req *ledgerv1.ImportCSVRequest) (*ledgerv1.ImportCSVResponse, error) {
				if (tc.code != 200 && tc.rpcErr == nil) || req.GetUserId() != "authenticated-user" || string(req.GetCsv()) != tc.data {
					t.Fatalf("unexpected RPC: user %q, CSV length %d", req.GetUserId(), len(req.GetCsv()))
				}
				if tc.name == "partial success" {
					return &ledgerv1.ImportCSVResponse{Total: 2, Imported: 1, Rejected: 1, Errors: []*ledgerv1.ImportRowError{
						{Record: 2, Code: "INVALID_AMOUNT_MINOR", Message: "positive amount required"},
					}}, nil
				}
				return &ledgerv1.ImportCSVResponse{}, tc.rpcErr
			}}, verifier{})
			req := httptest.NewRequest(http.MethodPost, "/api/transactions/import.csv?user_id=other", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("Content-Type", contentType)
			req.Header.Set("X-User-ID", "other")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.response) || strings.Contains(rec.Body.String(), "internal detail") ||
				rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("HTTP %d, %s, %v", rec.Code, rec.Body, rec.Header())
			}
		})
	}
}

func TestCSVImportRouteContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	body, contentType := csvUpload(t, []string{"file"}, uploadHeader)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/transactions/import.csv", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer valid")
	req.Header.Set("Content-Type", contentType)
	mux := http.NewServeMux()
	called := false
	RegisterCSVRoutes(mux, csvClientStub{load: func(ctx context.Context, _ *ledgerv1.ImportCSVRequest) (*ledgerv1.ImportCSVResponse, error) {
		called = true
		cancel()
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal("RPC context did not inherit HTTP cancellation")
		}
		return nil, status.FromContextError(ctx.Err()).Err()
	}}, verifier{})
	mux.ServeHTTP(httptest.NewRecorder(), req)
	if !called {
		t.Fatal("import RPC was not invoked")
	}
}
