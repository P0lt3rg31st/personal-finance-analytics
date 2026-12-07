package main

import (
	"context"
	"log"
	"log/slog"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/grpcserver"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/cache/redis"
	repository "github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/transport"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("ledger: %v", err)
	}
}

func run() error {
	var pool *pgxpool.Pool
	defer func() {
		if pool != nil {
			pool.Close()
		}
	}()
	var cache *redis.Cache
	return grpcserver.Run(":50052", func(ctx context.Context) error {
		var err error
		cache, err = redis.FromEnv()
		if err != nil {
			return err
		}
		pool, err = postgres.Open(ctx)
		return err
	}, func(server *grpc.Server) {
		repo := repository.New(pool)
		budgets := usecase.NewBudgets(repo, repo)
		transactions := usecase.NewTransactions(repo, repo)
		reports := usecase.NewCachedReports(repo, cache, slog.Default())
		ledgerv1.RegisterLedgerServiceServer(server, transport.NewLedgerServer(budgets, transactions, reports))
	})
}
