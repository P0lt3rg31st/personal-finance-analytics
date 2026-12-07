package transactionhttp

import (
	"context"
	"net/http"
	"net/url"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/authhttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httpjson"
	"google.golang.org/grpc"
)

type Client interface {
	CreateTransaction(context.Context, *ledgerv1.CreateTransactionRequest, ...grpc.CallOption) (*ledgerv1.CreateTransactionResponse, error)
	ListTransactions(context.Context, *ledgerv1.ListTransactionsRequest, ...grpc.CallOption) (*ledgerv1.ListTransactionsResponse, error)
}

type transactionInput struct {
	AmountMinor *int64  `json:"amount_minor"`
	Category    *string `json:"category"`
	Description string  `json:"description"`
	Date        *string `json:"date"`
}

type transaction struct {
	ID          string    `json:"id"`
	AmountMinor int64     `json:"amount_minor"`
	Category    string    `json:"category"`
	Description string    `json:"description"`
	Date        string    `json:"date"`
	CreatedAt   time.Time `json:"created_at"`
}

type transactionList struct {
	Transactions []transaction `json:"transactions"`
}

func RegisterRoutes(mux *http.ServeMux, client Client, verifier authhttp.TokenVerifier) {
	create := authhttp.RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const invalidBody = "Expected one JSON object with amount_minor, category and date"
		input, ok := httpjson.ReadObject[transactionInput](w, r, invalidBody)
		if !ok {
			return
		}
		if input.AmountMinor == nil || input.Category == nil || input.Date == nil {
			httperror.Write(w, http.StatusBadRequest, "INVALID_JSON", invalidBody)
			return
		}
		result, err := client.CreateTransaction(r.Context(), &ledgerv1.CreateTransactionRequest{
			UserId: authhttp.UserID(r.Context()), AmountMinor: *input.AmountMinor,
			Category: *input.Category, Description: input.Description, Date: *input.Date,
		})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		httpjson.Write(w, http.StatusCreated, fromProto(result.GetTransaction()))
	}))

	list := authhttp.RequireBearer(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		period, ok := readPeriod(w, r)
		if !ok {
			return
		}
		result, err := client.ListTransactions(r.Context(), &ledgerv1.ListTransactionsRequest{
			UserId: authhttp.UserID(r.Context()), Period: period,
		})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		items := make([]transaction, 0, len(result.GetTransactions()))
		for _, item := range result.GetTransactions() {
			items = append(items, fromProto(item))
		}
		httpjson.Write(w, http.StatusOK, transactionList{Transactions: items})
	}))

	mux.HandleFunc("/api/transactions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodPost:
			create.ServeHTTP(w, r)
		case http.MethodGet:
			list.ServeHTTP(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			httperror.Write(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		}
	})
}

func fromProto(item *ledgerv1.Transaction) transaction {
	return transaction{
		ID: item.GetId(), AmountMinor: item.GetAmountMinor(), Category: item.GetCategory(),
		Description: item.GetDescription(), Date: item.GetDate(), CreatedAt: item.GetCreatedAt().AsTime(),
	}
}

func readPeriod(w http.ResponseWriter, r *http.Request) (*ledgerv1.DateRange, bool) {
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		httperror.Write(w, http.StatusBadRequest, "INVALID_PERIOD", "Expected optional from and to dates")
		return nil, false
	}
	period := &ledgerv1.DateRange{}
	for key, values := range params {
		if len(values) != 1 || (key != "from" && key != "to") {
			httperror.Write(w, http.StatusBadRequest, "INVALID_PERIOD", "Expected optional from and to dates")
			return nil, false
		}
		if key == "from" {
			period.From = &values[0]
		} else {
			period.To = &values[0]
		}
	}
	return period, true
}
