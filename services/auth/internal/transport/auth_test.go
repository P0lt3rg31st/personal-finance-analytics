package transport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/password"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/auth/internal/usecase"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const userID = "be7de359-3a1f-4ad9-a484-556f788d58c0"

type userStore struct {
	user domain.User
	err  error
}

func (s *userStore) Create(_ context.Context, email, hash string) (domain.User, error) {
	if s.user.Email == email {
		return domain.User{}, usecase.ErrEmailTaken
	}
	s.user = domain.User{ID: userID, Email: email, PasswordHash: hash}
	return s.user, nil
}

func (s *userStore) FindByEmail(_ context.Context, email string) (domain.User, error) {
	if s.err != nil {
		return domain.User{}, s.err
	}
	if s.user.Email != email {
		return domain.User{}, usecase.ErrUserNotFound
	}
	return s.user, nil
}

func TestAuthRPC(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("JWT_SECRET", hex.EncodeToString(key))
	t.Setenv("JWT_TTL", "1h")
	tokens, err := jwtauth.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	store := &userStore{}
	auth, err := usecase.NewAuth(store, password.Bcrypt{}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	server := NewAuthServer(auth)
	ctx := t.Context()
	const email = "alice@example.com"
	const pass = " password with spaces "
	registered, err := server.Register(ctx, &authv1.RegisterRequest{Email: " Alice@Example.com ", Password: pass})
	if err != nil || registered.GetUserId() != userID || registered.GetEmail() != email {
		t.Fatalf("Register() failed to return the normalized account, error = %v", err)
	}
	if store.user.Email != email || store.user.PasswordHash == pass {
		t.Fatal("account was improperly stored")
	}
	cost, err := bcrypt.Cost([]byte(store.user.PasswordHash))
	if err != nil || cost != bcrypt.DefaultCost || bcrypt.CompareHashAndPassword([]byte(store.user.PasswordHash), []byte(pass)) != nil {
		t.Fatal("stored value is not the expected bcrypt hash")
	}
	loggedIn, err := server.Login(ctx, &authv1.LoginRequest{Email: "ALICE@example.com ", Password: pass})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Verify(loggedIn.GetAccessToken()); err != nil || got != userID {
		t.Fatalf("token subject = %q, error = %v", got, err)
	}

	for _, tc := range []struct {
		name, email, password string
		code                  codes.Code
		reason                string
	}{
		{"duplicate normalized email", " ALICE@example.com ", pass, codes.AlreadyExists, "EMAIL_TAKEN"},
		{"invalid email", "Alice <sample@example.com>", pass, codes.InvalidArgument, "INVALID_EMAIL"},
		{"short password", "bob@example.com", "short", codes.InvalidArgument, "INVALID_PASSWORD"},
		{"bcrypt byte limit", "bob@example.com", strings.Repeat("я", 37), codes.InvalidArgument, "INVALID_PASSWORD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := server.Register(ctx, &authv1.RegisterRequest{Email: tc.email, Password: tc.password})
			if result != nil {
				t.Fatal("returned an account on failure")
			}
			assertError(t, err, tc.code, tc.reason)
		})
	}

	var failedLogins []string
	for _, input := range []*authv1.LoginRequest{
		{Email: email, Password: strings.TrimSpace(pass)},
		{Email: "unknown@example.com", Password: pass},
	} {
		result, err := server.Login(ctx, input)
		if result != nil {
			t.Fatal("issued a token on failed login")
		}
		assertError(t, err, codes.Unauthenticated, "INVALID_CREDENTIALS")
		failedLogins = append(failedLogins, status.Convert(err).Message())
	}
	if failedLogins[0] != failedLogins[1] {
		t.Fatal("the response reveals whether the email exists")
	}
	store.err = errors.New("private PostgreSQL error")
	_, err = server.Login(ctx, &authv1.LoginRequest{Email: email, Password: pass})
	if status.Code(err) != codes.Internal || strings.Contains(err.Error(), store.err.Error()) {
		t.Fatalf("unexpected storage error mapping: %v", err)
	}
}

func assertError(t *testing.T, err error, code codes.Code, reason string) {
	t.Helper()
	s := status.Convert(err)
	if s.Code() != code {
		t.Fatalf("status = %v, want %v", s.Code(), code)
	}
	for _, detail := range s.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetReason() == reason {
			return
		}
	}
	t.Fatalf("missing error reason %q", reason)
}
