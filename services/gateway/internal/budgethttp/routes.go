package budgethttp

import (
	"context"
	"net/http"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/authhttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httpjson"
	"google.golang.org/grpc"
)

type Client interface {
	UpsertBudget(context.Context, *ledgerv1.UpsertBudgetRequest, ...grpc.CallOption) (*ledgerv1.UpsertBudgetResponse, error)
	ListBudgets(context.Context, *ledgerv1.ListBudgetsRequest, ...grpc.CallOption) (*ledgerv1.ListBudgetsResponse, error)
}

type budgetInput struct {
	Category   *string `json:"category"`
	LimitMinor *int64  `json:"limit_minor"`
}

type budget struct {
	Category   string    `json:"category"`
	LimitMinor int64     `json:"limit_minor"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type budgetList struct {
	Budgets []budget `json:"budgets"`
}

func RegisterRoutes(mux *http.ServeMux, client Client, verifier authhttp.TokenVerifier) {
	upsert := authhttp.RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const invalidBody = "Expected one JSON object with category and limit_minor"
		input, ok := httpjson.ReadObject[budgetInput](w, r, invalidBody)
		if !ok {
			return
		}
		if input.Category == nil || input.LimitMinor == nil {
			httperror.Write(w, http.StatusBadRequest, "INVALID_JSON", invalidBody)
			return
		}
		result, err := client.UpsertBudget(r.Context(), &ledgerv1.UpsertBudgetRequest{
			UserId:     authhttp.UserID(r.Context()),
			Category:   *input.Category,
			LimitMinor: *input.LimitMinor,
		})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		code := http.StatusOK
		if result.GetCreated() {
			code = http.StatusCreated
		}
		httpjson.Write(w, code, fromProtoBudget(result.GetBudget()))
	}))

	list := authhttp.RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result, err := client.ListBudgets(r.Context(), &ledgerv1.ListBudgetsRequest{UserId: authhttp.UserID(r.Context())})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		budgets := make([]budget, 0, len(result.GetBudgets()))
		for _, item := range result.GetBudgets() {
			budgets = append(budgets, fromProtoBudget(item))
		}
		httpjson.Write(w, http.StatusOK, budgetList{Budgets: budgets})
	}))

	mux.HandleFunc("/api/budgets", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodPost:
			upsert.ServeHTTP(w, r)
		case http.MethodGet:
			list.ServeHTTP(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			httperror.Write(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		}
	})
}

func fromProtoBudget(item *ledgerv1.Budget) budget {
	return budget{
		Category:   item.GetCategory(),
		LimitMinor: item.GetLimitMinor(),
		CreatedAt:  item.GetCreatedAt().AsTime(),
		UpdatedAt:  item.GetUpdatedAt().AsTime(),
	}
}
