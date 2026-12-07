package main

import (
	"context"
	"log"
	"os"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/httpserver"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/grpcclient"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("gateway: %v", err)
	}
}

func run() error {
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
	return httpserver.Run("gateway", ":8080")
}
