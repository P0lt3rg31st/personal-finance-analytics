package main

import (
	"context"
	"fmt"
	"log"
	"time"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/grpcserver"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/password"
	users "github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/repository/postgres"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/transport"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/usecase"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("auth: %v", err)
	}
}

func run() error {
	var pool *pgxpool.Pool
	var auth *usecase.Auth
	defer func() {
		if pool != nil {
			pool.Close()
		}
	}()
	return grpcserver.Run(":50051", func(ctx context.Context) error {
		tokens, err := jwtauth.FromEnv()
		if err != nil {
			return err
		}
		config, err := postgres.Config()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		pool, err = pgxpool.NewWithConfig(ctx, config)
		if err != nil {
			return fmt.Errorf("initialize PostgreSQL pool: %w", err)
		}
		if err := pool.Ping(ctx); err != nil {
			return fmt.Errorf("connect to PostgreSQL: %w", err)
		}
		auth, err = usecase.NewAuth(users.New(pool), password.Bcrypt{}, tokens)
		return err
	}, func(server *grpc.Server) {
		authv1.RegisterAuthServiceServer(server, transport.NewAuthServer(auth))
	})
}
