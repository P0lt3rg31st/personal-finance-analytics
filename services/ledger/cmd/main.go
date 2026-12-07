package main

import (
	"log"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/grpcserver"
	"google.golang.org/grpc"
)

func main() {
	if err := grpcserver.Run(":50052", func(server *grpc.Server) {
		ledgerv1.RegisterLedgerServiceServer(server, ledgerv1.UnimplementedLedgerServiceServer{})
	}); err != nil {
		log.Fatalf("ledger: %v", err)
	}
}
