package reporthttp

import (
	"context"
	"net/http"
	"net/url"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/authhttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httpjson"
	"google.golang.org/grpc"
)

type Client interface {
	GetSummary(context.Context, *ledgerv1.GetSummaryRequest, ...grpc.CallOption) (*ledgerv1.GetSummaryResponse, error)
}

type categorySummary struct {
	Category     string   `json:"category"`
	SpentMinor   int64    `json:"spent_minor"`
	LimitMinor   *int64   `json:"limit_minor"`
	UsagePercent *float64 `json:"usage_percent"`
}

type summary struct {
	TotalMinor int64             `json:"total_minor"`
	Categories []categorySummary `json:"categories"`
}

func RegisterRoutes(mux *http.ServeMux, client Client, verifier authhttp.TokenVerifier) {
	get := authhttp.RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params, err := url.ParseQuery(r.URL.RawQuery)
		from, to := params["from"], params["to"]
		if err != nil || len(params) != 2 || len(from) != 1 || len(to) != 1 {
			httperror.Write(w, http.StatusBadRequest, "INVALID_PERIOD", "Expected one from and one to date")
			return
		}
		result, err := client.GetSummary(r.Context(), &ledgerv1.GetSummaryRequest{
			UserId: authhttp.UserID(r.Context()),
			Period: &ledgerv1.DateRange{From: &from[0], To: &to[0]},
		})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		items := make([]categorySummary, 0, len(result.GetCategories()))
		for _, row := range result.GetCategories() {
			items = append(items, categorySummary{
				Category: row.GetCategory(), SpentMinor: row.GetSpentMinor(),
				LimitMinor: row.LimitMinor, UsagePercent: row.UsagePercent,
			})
		}
		httpjson.Write(w, http.StatusOK, summary{TotalMinor: result.GetTotalMinor(), Categories: items})
	}))

	mux.HandleFunc("/api/reports/summary", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			httperror.Write(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
			return
		}
		get.ServeHTTP(w, r)
	})
}
