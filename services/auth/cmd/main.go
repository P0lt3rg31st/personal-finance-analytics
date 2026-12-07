package main

import (
	"log"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/grpcserver"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgres"
	"google.golang.org/grpc"
)

func main() {
	if err := grpcserver.Run(":50051", postgres.Check, func(server *grpc.Server) {
		authv1.RegisterAuthServiceServer(server, authv1.UnimplementedAuthServiceServer{})
	}); err != nil {
		log.Fatalf("auth: %v", err)
	}
}
