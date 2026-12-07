// Package jwtauth issues and verifies the application's HS256 access tokens.
package jwtauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	issuer       = "personal-finance-analytics/auth"
	maxTokenSize = 4096
	hs256        = "HS256"
)

var (
	userIDPattern   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	errInvalidToken = errors.New("invalid access token")
)

type Tokens struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

type protectedHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
}

type claims struct {
	Subject   string `json:"sub"`
	Issuer    string `json:"iss"`
	ExpiresAt int64  `json:"exp"`
}

func FromEnv() (*Tokens, error) {
	ttl := os.Getenv("JWT_TTL")
	if ttl == "" {
		ttl = "1h"
	}
	duration, err := time.ParseDuration(ttl)
	if err != nil {
		return nil, errors.New("JWT_TTL must be a duration between 1s and 24h")
	}
	return newTokens(os.Getenv("JWT_SECRET"), duration, time.Now)
}

func newTokens(secret string, ttl time.Duration, now func() time.Time) (*Tokens, error) {
	key, err := hex.DecodeString(secret)
	if err != nil || len(key) < 32 {
		return nil, errors.New("JWT_SECRET must be at least 32 random bytes encoded in hex")
	}
	// Reject obvious repeated values. Generate the key with a CSPRNG.
	distinct := make(map[byte]struct{}, len(key))
	for _, value := range key {
		distinct[value] = struct{}{}
	}
	if len(distinct) < 8 {
		return nil, errors.New("JWT_SECRET must contain random bytes")
	}
	if ttl < time.Second || ttl > 24*time.Hour {
		return nil, errors.New("JWT_TTL must be a duration between 1s and 24h")
	}
	return &Tokens{key: key, ttl: ttl, now: now}, nil
}

func validUserID(id string) bool {
	return userIDPattern.MatchString(id) && id != "00000000-0000-0000-0000-000000000000"
}

func (t *Tokens) Issue(userID string) (string, error) {
	if !validUserID(userID) {
		return "", errors.New("invalid user ID")
	}
	header, err := json.Marshal(protectedHeader{Algorithm: hs256, Type: "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims{Subject: userID, Issuer: issuer, ExpiresAt: t.now().Add(t.ttl).Unix()})
	if err != nil {
		return "", err
	}
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	return message + "." + base64.RawURLEncoding.EncodeToString(t.sign(message)), nil
}

func (t *Tokens) Verify(token string) (string, error) {
	if len(token) > maxTokenSize || strings.ContainsAny(token, "\r\n") {
		return "", errInvalidToken
	}
	header, rest, ok := strings.Cut(token, ".")
	payload, signature, complete := strings.Cut(rest, ".")
	if !ok || !complete {
		return "", errInvalidToken
	}

	encoding := base64.RawURLEncoding.Strict()
	got, err := encoding.DecodeString(signature)
	if err != nil || !hmac.Equal(got, t.sign(header+"."+payload)) {
		return "", errInvalidToken
	}

	headerJSON, err := encoding.DecodeString(header)
	if err != nil {
		return "", errInvalidToken
	}
	var metadata protectedHeader
	if err := json.Unmarshal(headerJSON, &metadata, json.RejectUnknownMembers(true)); err != nil {
		return "", errInvalidToken
	}
	if metadata.Algorithm != hs256 || (metadata.Type != "" && metadata.Type != "JWT") {
		return "", errInvalidToken
	}

	payloadJSON, err := encoding.DecodeString(payload)
	if err != nil {
		return "", errInvalidToken
	}
	// Access tokens use only these three claims. Reject unsupported claims such
	// as nbf or aud instead of accepting a token without enforcing them.
	var c claims
	if err := json.Unmarshal(payloadJSON, &c, json.RejectUnknownMembers(true)); err != nil {
		return "", errInvalidToken
	}
	if !validUserID(c.Subject) || c.Issuer != issuer || c.ExpiresAt <= 0 || c.ExpiresAt <= t.now().Unix() {
		return "", errInvalidToken
	}
	return c.Subject, nil
}

func (t *Tokens) sign(message string) []byte {
	mac := hmac.New(sha256.New, t.key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}
