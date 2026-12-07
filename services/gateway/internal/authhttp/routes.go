package authhttp

import (
	json "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
)

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type account struct {
	UserID string `json:"user_id"`
	Email  string `json:"email,omitempty"`
}

type accessToken struct {
	AccessToken string `json:"access_token"`
}

func RegisterRoutes(mux *http.ServeMux, client authv1.AuthServiceClient, verifier TokenVerifier) {
	mux.Handle("/api/auth/register", method(http.MethodPost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, ok := readCredentials(w, r)
		if !ok {
			return
		}
		result, err := client.Register(r.Context(), &authv1.RegisterRequest{Email: input.Email, Password: input.Password})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, account{UserID: result.GetUserId(), Email: result.GetEmail()})
	})))
	mux.Handle("/api/auth/login", method(http.MethodPost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, ok := readCredentials(w, r)
		if !ok {
			return
		}
		result, err := client.Login(r.Context(), &authv1.LoginRequest{Email: input.Email, Password: input.Password})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		writeJSON(w, http.StatusOK, accessToken{AccessToken: result.GetAccessToken()})
	})))
	mux.Handle("/api/auth/me", method(http.MethodGet, RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, account{UserID: UserID(r.Context())})
	}))))
}

func method(allowed string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != allowed {
			w.Header().Set("Allow", allowed)
			httperror.Write(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func readCredentials(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		httperror.Write(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Expected application/json")
		return credentials{}, false
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httperror.Write(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body exceeds 4096 bytes")
		return credentials{}, false
	}
	var input *credentials
	if err != nil || json.Unmarshal(body, &input, json.RejectUnknownMembers(true)) != nil || input == nil {
		httperror.Write(w, http.StatusBadRequest, "INVALID_JSON", "Expected one JSON object with email and password")
		return credentials{}, false
	}
	return *input, true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.MarshalWrite(w, value)
}
