package httperror

import (
	"encoding/json"
	"net/http"
	"regexp"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errorReason = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,62}$`)

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorResponse struct {
	Error apiError `json:"error"`
}

// WriteGRPC writes the public JSON error for a failed gRPC call.
func WriteGRPC(w http.ResponseWriter, err error) {
	rpcStatus := status.Convert(err)
	httpStatus, code := mapCode(rpcStatus.Code())
	if httpStatus >= 400 && httpStatus < 500 {
		for _, detail := range rpcStatus.Details() {
			if info, ok := detail.(*errdetails.ErrorInfo); ok && errorReason.MatchString(info.GetReason()) {
				code = info.GetReason()
				break
			}
		}
	}

	// Status messages from upstream can contain infrastructure or user data.
	message := http.StatusText(httpStatus)
	if rpcStatus.Code() == codes.FailedPrecondition && code == "BUDGET_EXCEEDED" {
		message = "Budget limit exceeded"
	}
	Write(w, httpStatus, code, message)
}

func Write(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(errorResponse{Error: apiError{Code: code, Message: message}})
}

func mapCode(code codes.Code) (int, string) {
	switch code {
	case codes.InvalidArgument:
		return http.StatusBadRequest, "INVALID_ARGUMENT"
	case codes.Unauthenticated:
		return http.StatusUnauthorized, "UNAUTHENTICATED"
	case codes.PermissionDenied:
		return http.StatusForbidden, "PERMISSION_DENIED"
	case codes.NotFound:
		return http.StatusNotFound, "NOT_FOUND"
	case codes.AlreadyExists:
		return http.StatusConflict, "ALREADY_EXISTS"
	case codes.FailedPrecondition:
		return http.StatusConflict, "FAILED_PRECONDITION"
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests, "RESOURCE_EXHAUSTED"
	case codes.Unavailable:
		return http.StatusServiceUnavailable, "UNAVAILABLE"
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout, "DEADLINE_EXCEEDED"
	case codes.Unimplemented:
		return http.StatusNotImplemented, "UNIMPLEMENTED"
	default:
		return http.StatusInternalServerError, "INTERNAL"
	}
}
