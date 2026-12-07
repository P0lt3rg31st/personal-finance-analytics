package transport

import (
	"context"
	"errors"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/usecase"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type AuthServer struct {
	authv1.UnimplementedAuthServiceServer
	auth *usecase.Auth
}

func NewAuthServer(auth *usecase.Auth) *AuthServer {
	return &AuthServer{auth: auth}
}

func (s *AuthServer) Register(ctx context.Context, request *authv1.RegisterRequest) (*authv1.RegisterResponse, error) {
	user, err := s.auth.Register(ctx, request.GetEmail(), request.GetPassword())
	if err != nil {
		return nil, authError(err)
	}
	return &authv1.RegisterResponse{UserId: user.ID, Email: user.Email}, nil
}

func (s *AuthServer) Login(ctx context.Context, request *authv1.LoginRequest) (*authv1.LoginResponse, error) {
	token, err := s.auth.Login(ctx, request.GetEmail(), request.GetPassword())
	if err != nil {
		return nil, authError(err)
	}
	return &authv1.LoginResponse{AccessToken: token}, nil
}

func authError(err error) error {
	var code codes.Code
	var reason string
	var message string
	switch {
	case errors.Is(err, usecase.ErrInvalidEmail):
		code, reason, message = codes.InvalidArgument, "INVALID_EMAIL", usecase.ErrInvalidEmail.Error()
	case errors.Is(err, usecase.ErrInvalidPassword):
		code, reason, message = codes.InvalidArgument, "INVALID_PASSWORD", usecase.ErrInvalidPassword.Error()
	case errors.Is(err, usecase.ErrEmailTaken):
		code, reason, message = codes.AlreadyExists, "EMAIL_TAKEN", usecase.ErrEmailTaken.Error()
	case errors.Is(err, usecase.ErrInvalidCredentials):
		code, reason, message = codes.Unauthenticated, "INVALID_CREDENTIALS", usecase.ErrInvalidCredentials.Error()
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "request deadline exceeded")
	default:
		return status.Error(codes.Internal, "authentication service error")
	}
	s := status.New(code, message)
	withDetails, err := s.WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: "auth"})
	if err != nil {
		return s.Err()
	}
	return withDetails.Err()
}
