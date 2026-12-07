package authhttp

import (
	"context"
	"net/http"
	"strings"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
)

type TokenVerifier interface {
	Verify(token string) (string, error)
}

type userIDKey struct{}

func UserID(ctx context.Context) string {
	id, _ := ctx.Value(userIDKey{}).(string)
	return id
}

func RequireBearer(verifier TokenVerifier, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		if len(headers) == 1 {
			parts := strings.Fields(headers[0])
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				userID, err := verifier.Verify(parts[1])
				if err == nil && userID != "" {
					ctx := context.WithValue(r.Context(), userIDKey{}, userID)
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
			}
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		httperror.Write(w, http.StatusUnauthorized, "UNAUTHENTICATED", "A valid Bearer token is required")
	})
}
