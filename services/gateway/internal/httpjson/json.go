package httpjson

import (
	json "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
)

func ReadObject[T any](w http.ResponseWriter, r *http.Request, invalidMessage string) (T, bool) {
	var zero T
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		httperror.Write(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Expected application/json")
		return zero, false
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httperror.Write(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body exceeds 4096 bytes")
		return zero, false
	}
	var input *T
	if err != nil || json.Unmarshal(body, &input, json.RejectUnknownMembers(true)) != nil || input == nil {
		httperror.Write(w, http.StatusBadRequest, "INVALID_JSON", invalidMessage)
		return zero, false
	}
	return *input, true
}

func Write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.MarshalWrite(w, value)
}
