package authhttp

import (
	"net/http"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httpjson"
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
		httpjson.Write(w, http.StatusCreated, account{UserID: result.GetUserId(), Email: result.GetEmail()})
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
		httpjson.Write(w, http.StatusOK, accessToken{AccessToken: result.GetAccessToken()})
	})))
	mux.Handle("/api/auth/me", method(http.MethodGet, RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpjson.Write(w, http.StatusOK, account{UserID: UserID(r.Context())})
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
	return httpjson.ReadObject[credentials](w, r, "Expected one JSON object with email and password")
}
