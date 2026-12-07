package authhttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	authv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/auth/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/jwtauth"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	aliceID = "be7de359-3a1f-4ad9-a484-556f788d58c0"
	bobID   = "898cc76c-3f7c-4150-808c-18d748aa1730"
)

type testClient struct {
	authv1.AuthServiceClient
	register func(*authv1.RegisterRequest) (*authv1.RegisterResponse, error)
	login    func(*authv1.LoginRequest) (*authv1.LoginResponse, error)
}

func (c testClient) Register(_ context.Context, request *authv1.RegisterRequest, _ ...grpc.CallOption) (*authv1.RegisterResponse, error) {
	return c.register(request)
}

func (c testClient) Login(_ context.Context, request *authv1.LoginRequest, _ ...grpc.CallOption) (*authv1.LoginResponse, error) {
	return c.login(request)
}

func TestPublicAuthRoutes(t *testing.T) {
	const body = `{"email":"alice@example.com","password":"test-password"}`
	client := testClient{
		register: func(request *authv1.RegisterRequest) (*authv1.RegisterResponse, error) {
			if request.GetEmail() != "alice@example.com" || request.GetPassword() != "test-password" {
				t.Error("wrong registration credentials sent to Auth")
			}
			return &authv1.RegisterResponse{UserId: aliceID, Email: request.GetEmail()}, nil
		},
		login: func(request *authv1.LoginRequest) (*authv1.LoginResponse, error) {
			if request.GetEmail() != "alice@example.com" || request.GetPassword() != "test-password" {
				t.Error("wrong login credentials sent to Auth")
			}
			return &authv1.LoginResponse{AccessToken: "fixture-token"}, nil
		},
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, client, nil)
	for _, tc := range []struct {
		path     string
		code     int
		response string
	}{
		{"/api/auth/register", 201, `{"user_id":"` + aliceID + `","email":"alice@example.com"}`},
		{"/api/auth/login", 200, `{"access_token":"fixture-token"}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json; charset=utf-8")
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != tc.code || response.Body.String() != tc.response || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("response = %d %s, headers = %v", response.Code, response.Body, response.Header())
			}
		})
	}
}

func TestPublicAuthErrors(t *testing.T) {
	mux := http.NewServeMux()
	client := testClient{login: func(_ *authv1.LoginRequest) (*authv1.LoginResponse, error) {
		rpcStatus, err := status.New(codes.Unauthenticated, "private upstream detail").
			WithDetails(&errdetails.ErrorInfo{Reason: "INVALID_CREDENTIALS", Domain: "auth"})
		if err != nil {
			t.Fatal(err)
		}
		return nil, rpcStatus.Err()
	}}
	RegisterRoutes(mux, client, nil)
	for _, tc := range []struct {
		name, method, media, body string
		status                    int
		code                      string
	}{
		{"unknown field", "POST", "application/json", `{"user_id":"forged"}`, 400, "INVALID_JSON"},
		{"wrong field case", "POST", "application/json", `{"Email":"alice@example.com"}`, 400, "INVALID_JSON"},
		{"duplicate field", "POST", "application/json", `{"email":"a","email":"b"}`, 400, "INVALID_JSON"},
		{"wrong type", "POST", "application/json", `{"password":123}`, 400, "INVALID_JSON"},
		{"malformed", "POST", "application/json", `{"password":`, 400, "INVALID_JSON"},
		{"null body", "POST", "application/json", `null`, 400, "INVALID_JSON"},
		{"trailing object", "POST", "application/json", `{} {}`, 400, "INVALID_JSON"},
		{"unsupported media", "POST", "text/plain", `{}`, 415, "UNSUPPORTED_MEDIA_TYPE"},
		{"oversize", "POST", "application/json", strings.Repeat(" ", 4097), 413, "BODY_TOO_LARGE"},
		{"wrong method", "GET", "", "", 405, "METHOD_NOT_ALLOWED"},
		{"upstream rejection", "POST", "application/json", `{"email":"a@example.com","password":"test-password"}`, 401, "INVALID_CREDENTIALS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, "/api/auth/login", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", tc.media)
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			assertHTTPError(t, response, tc.status, tc.code)
			if tc.status == 405 && response.Header().Get("Allow") != "POST" {
				t.Error("wrong Allow header")
			}
		})
	}
}

func TestProtectedIdentity(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("JWT_SECRET", hex.EncodeToString(key))
	t.Setenv("JWT_TTL", "1h")
	tokens, err := jwtauth.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	aliceToken, err := tokens.Issue(aliceID)
	if err != nil {
		t.Fatal(err)
	}
	bobToken, err := tokens.Issue(bobID)
	if err != nil {
		t.Fatal(err)
	}
	rand.Read(key)
	t.Setenv("JWT_SECRET", hex.EncodeToString(key))
	otherTokens, err := jwtauth.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	forged, err := otherTokens.Issue(bobID)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, nil, tokens)
	for _, tc := range []struct {
		name   string
		auth   []string
		wantID string
	}{
		{name: "Alice", auth: []string{"Bearer " + aliceToken}, wantID: aliceID},
		{name: "Bob", auth: []string{"bearer " + bobToken}, wantID: bobID},
		{name: "missing"},
		{name: "wrong scheme", auth: []string{"Basic " + aliceToken}},
		{name: "ambiguous headers", auth: []string{"Bearer " + aliceToken, "Bearer " + bobToken}},
		{name: "invalid format", auth: []string{"Bearer token extra"}},
		{name: "wrong signing key", auth: []string{"Bearer " + forged}},
		{name: "Alice after Bob", auth: []string{"Bearer " + aliceToken}, wantID: aliceID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/auth/me?user_id="+bobID, nil)
			request.Header.Set("X-User-ID", bobID)
			for _, value := range tc.auth {
				request.Header.Add("Authorization", value)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if tc.wantID == "" {
				assertHTTPError(t, response, 401, "UNAUTHENTICATED")
				if response.Header().Get("WWW-Authenticate") != "Bearer" {
					t.Error("missing Bearer challenge")
				}
				return
			}
			if response.Code != 200 || response.Body.String() != `{"user_id":"`+tc.wantID+`"}` {
				t.Fatalf("response = %d %s", response.Code, response.Body)
			}
		})
	}
}

func assertHTTPError(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if response.Code != wantStatus || response.Header().Get("Content-Type") != "application/json" ||
		json.Unmarshal(response.Body.Bytes(), &body) != nil || body.Error.Code != wantCode ||
		body.Error.Message == "" || strings.Contains(response.Body.String(), "private upstream detail") {
		t.Fatalf("response = %d %s, want %d/%s", response.Code, response.Body, wantStatus, wantCode)
	}
}
