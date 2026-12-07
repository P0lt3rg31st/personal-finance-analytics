package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
)

const rpcTimeout = 3 * time.Second

type Clients struct {
	Auth   authv1.AuthServiceClient
	Ledger ledgerv1.LedgerServiceClient

	authConn   *grpc.ClientConn
	ledgerConn *grpc.ClientConn
}

func New(authAddr, ledgerAddr string) (*Clients, error) {
	authConn, err := newConn(authAddr)
	if err != nil {
		return nil, fmt.Errorf("auth client: %w", err)
	}
	ledgerConn, err := newConn(ledgerAddr)
	if err != nil {
		authConn.Close()
		return nil, fmt.Errorf("ledger client: %w", err)
	}
	return &Clients{
		Auth:       authv1.NewAuthServiceClient(authConn),
		Ledger:     ledgerv1.NewLedgerServiceClient(ledgerConn),
		authConn:   authConn,
		ledgerConn: ledgerConn,
	}, nil
}

func (c *Clients) Close() error {
	return errors.Join(c.authConn.Close(), c.ledgerConn.Close())
}

func (c *Clients) Check(ctx context.Context) error {
	if err := check(ctx, c.authConn, authv1.AuthService_ServiceDesc.ServiceName); err != nil {
		return fmt.Errorf("auth health: %w", err)
	}
	if err := check(ctx, c.ledgerConn, ledgerv1.LedgerService_ServiceDesc.ServiceName); err != nil {
		return fmt.Errorf("ledger health: %w", err)
	}
	return nil
}

func check(ctx context.Context, conn *grpc.ClientConn, service string) error {
	response, err := healthv1.NewHealthClient(conn).Check(ctx, &healthv1.HealthCheckRequest{Service: service})
	if err != nil {
		return err
	}
	if response.GetStatus() != healthv1.HealthCheckResponse_SERVING {
		return fmt.Errorf("gRPC health status: %s", response.GetStatus())
	}
	return nil
}

func newConn(addr string) (*grpc.ClientConn, error) {
	// Compose keeps these plaintext connections on its internal network.
	return grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(withDeadline),
	)
}

func withDeadline(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	return invoke(ctx, method, req, reply, conn, opts...)
}
