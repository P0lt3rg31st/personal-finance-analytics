package httperror

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestWriteGRPC(t *testing.T) {
	for _, tc := range []struct {
		name       string
		code       codes.Code
		reason     string
		httpStatus int
		publicCode string
		message    string
	}{
		{name: "invalid argument", code: codes.InvalidArgument, httpStatus: 400, publicCode: "INVALID_ARGUMENT"},
		{name: "unauthenticated", code: codes.Unauthenticated, httpStatus: 401, publicCode: "UNAUTHENTICATED"},
		{name: "permission denied", code: codes.PermissionDenied, httpStatus: 403, publicCode: "PERMISSION_DENIED"},
		{name: "not found", code: codes.NotFound, httpStatus: 404, publicCode: "NOT_FOUND"},
		{name: "already exists", code: codes.AlreadyExists, httpStatus: 409, publicCode: "ALREADY_EXISTS"},
		{name: "failed precondition", code: codes.FailedPrecondition, httpStatus: 409, publicCode: "FAILED_PRECONDITION"},
		{name: "budget exceeded", code: codes.FailedPrecondition, reason: "BUDGET_EXCEEDED", httpStatus: 409, publicCode: "BUDGET_EXCEEDED", message: "Budget limit exceeded"},
		{name: "malformed reason", code: codes.InvalidArgument, reason: "private value", httpStatus: 400, publicCode: "INVALID_ARGUMENT"},
		{name: "resource exhausted", code: codes.ResourceExhausted, httpStatus: 429, publicCode: "RESOURCE_EXHAUSTED"},
		{name: "unavailable", code: codes.Unavailable, httpStatus: 503, publicCode: "UNAVAILABLE"},
		{name: "deadline exceeded", code: codes.DeadlineExceeded, httpStatus: 504, publicCode: "DEADLINE_EXCEEDED"},
		{name: "unimplemented", code: codes.Unimplemented, httpStatus: 501, publicCode: "UNIMPLEMENTED"},
		{name: "internal", code: codes.Internal, reason: "STORAGE_FAILURE", httpStatus: 500, publicCode: "INTERNAL"},
		{name: "unknown", code: codes.Unknown, httpStatus: 500, publicCode: "INTERNAL"},
		{name: "non gRPC error", httpStatus: 500, publicCode: "INTERNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const privateMessage = "private upstream message"
			var err error = errors.New(privateMessage)
			if tc.code != codes.OK {
				rpcStatus := status.New(tc.code, privateMessage)
				if tc.reason != "" {
					rpcStatus, err = rpcStatus.WithDetails(&errdetails.ErrorInfo{Reason: tc.reason})
					if err != nil {
						t.Fatal(err)
					}
				}
				err = rpcStatus.Err()
			}

			response := httptest.NewRecorder()
			WriteGRPC(response, err)
			if response.Code != tc.httpStatus {
				t.Errorf("HTTP status = %d, want %d", response.Code, tc.httpStatus)
			}
			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			var body errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			message := tc.message
			if message == "" {
				message = http.StatusText(tc.httpStatus)
			}
			want := apiError{Code: tc.publicCode, Message: message}
			if body.Error != want {
				t.Errorf("API error = %+v, want %+v", body.Error, want)
			}
		})
	}
}
