package main

import (
	"context"
	"log"
	"os"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/httpserver"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/authhttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/budgethttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/grpcclient"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/reporthttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/transactionhttp"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("gateway: %v", err)
	}
}

func run() error {
	tokens, err := jwtauth.FromEnv()
	if err != nil {
		return err
	}
	authAddr := os.Getenv("AUTH_GRPC_ADDR")
	if authAddr == "" {
		authAddr = "127.0.0.1:50051"
	}
	ledgerAddr := os.Getenv("LEDGER_GRPC_ADDR")
	if ledgerAddr == "" {
		ledgerAddr = "127.0.0.1:50052"
	}
	clients, err := grpcclient.New(authAddr, ledgerAddr)
	if err != nil {
		return err
	}
	defer clients.Close()

	if err := clients.Check(context.Background()); err != nil {
		return err
	}
	mux := httpserver.NewMux()
	authhttp.RegisterRoutes(mux, clients.Auth, tokens)
	budgethttp.RegisterRoutes(mux, clients.Ledger, tokens)
	transactionhttp.RegisterRoutes(mux, clients.Ledger, tokens)
	transactionhttp.RegisterCSVRoutes(mux, clients.Ledger, tokens)
	reporthttp.RegisterRoutes(mux, clients.Ledger, tokens)
	return httpserver.Run("gateway", ":8080", mux)
}
