package jwtauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

const testUserID = "be7de359-3a1f-4ad9-a484-556f788d58c0"

func testKey(size int) string {
	key := make([]byte, size)
	rand.Read(key)
	return hex.EncodeToString(key)
}

func TestIssueAndVerify(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	t.Setenv("JWT_SECRET", testKey(32))
	t.Setenv("JWT_TTL", "3s")
	tokens, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	tokens.now = func() time.Time { return now }
	token, err := tokens.Issue(testUserID)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if id, err := tokens.Verify(token); err != nil || id != testUserID {
		t.Fatalf("Verify() = %q, %v", id, err)
	}
	now = now.Add(time.Second)
	if _, err := tokens.Verify(token); err == nil {
		t.Fatal("accepted the token at its expiration time")
	}
	if _, err := tokens.Issue("invalid-user"); err == nil {
		t.Fatal("issued a token with an invalid subject")
	}
}

func TestVerifyRejectsInvalidToken(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	key := make([]byte, 32)
	rand.Read(key)
	tokens, err := newTokens(hex.EncodeToString(key), time.Hour, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	const header = `{"alg":"HS256","typ":"JWT"}`
	validClaims := fmt.Sprintf(`{"sub":%q,"iss":%q,"exp":%d}`, testUserID, issuer, now.Add(time.Hour).Unix())
	encode := base64.RawURLEncoding.EncodeToString
	signEncoded := func(message string) string {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(message))
		return message + "." + encode(mac.Sum(nil))
	}
	sign := func(header, payload string) string {
		return signEncoded(encode([]byte(header)) + "." + encode([]byte(payload)))
	}
	valid := sign(header, validClaims)
	if id, err := tokens.Verify(valid); err != nil || id != testUserID {
		t.Fatalf("independently signed HS256 token rejected, user = %q, error = %v", id, err)
	}
	headerPart, rest, _ := strings.Cut(valid, ".")
	_, signature, _ := strings.Cut(rest, ".")
	tamperedClaims := strings.Replace(validClaims, testUserID, "898cc76c-3f7c-4150-808c-18d748aa1730", 1)

	for _, tc := range []struct{ name, token string }{
		{"missing", ""},
		{"malformed", "abc.def"},
		{"too long", strings.Repeat("a", maxTokenSize+1)},
		{"extra segment", valid + ".extra"},
		{"line break", valid + "\n"},
		{"unsigned", encode([]byte(`{"alg":"none"}`)) + "." + encode([]byte(validClaims)) + "."},
		{"wrong signature", headerPart + "." + encode([]byte(validClaims)) + "." + encode(make([]byte, 32))},
		{"tampered subject", headerPart + "." + encode([]byte(tamperedClaims)) + "." + signature},
		{"different algorithm with valid HMAC", sign(`{"alg":"HS512"}`, validClaims)},
		{"duplicate algorithm", sign(`{"alg":"none","alg":"HS256"}`, validClaims)},
		{"unknown critical header", sign(`{"alg":"HS256","crit":["custom"],"custom":true}`, validClaims)},
		{"wrong issuer", sign(header, strings.Replace(validClaims, issuer, "wrong", 1))},
		{"duplicate subject", sign(header, strings.TrimSuffix(validClaims, "}")+`,"sub":"898cc76c-3f7c-4150-808c-18d748aa1730"}`)},
		{"missing issuer", sign(header, fmt.Sprintf(`{"sub":%q,"exp":%d}`, testUserID, now.Add(time.Hour).Unix()))},
		{"missing expiration", sign(header, fmt.Sprintf(`{"sub":%q,"iss":%q}`, testUserID, issuer))},
		{"null expiration", sign(header, fmt.Sprintf(`{"sub":%q,"iss":%q,"exp":null}`, testUserID, issuer))},
		{"string expiration", sign(header, fmt.Sprintf(`{"sub":%q,"iss":%q,"exp":"%d"}`, testUserID, issuer, now.Add(time.Hour).Unix()))},
		{"overflowing expiration", sign(header, fmt.Sprintf(`{"sub":%q,"iss":%q,"exp":9223372036854775808}`, testUserID, issuer))},
		{"expired with valid signature", sign(header, fmt.Sprintf(`{"sub":%q,"iss":%q,"exp":%d}`, testUserID, issuer, now.Add(-time.Second).Unix()))},
		{"padded payload", signEncoded(headerPart + "." + encode([]byte(validClaims)) + "=")},
		{"invalid subject", sign(header, strings.Replace(validClaims, testUserID, "not-a-uuid", 1))},
		{"nil UUID", sign(header, strings.Replace(validClaims, testUserID, "00000000-0000-0000-0000-000000000000", 1))},
		{"missing subject", sign(header, fmt.Sprintf(`{"iss":%q,"exp":%d}`, issuer, now.Add(time.Hour).Unix()))},
		{"unsupported claim", sign(header, strings.TrimSuffix(validClaims, "}")+`,"nbf":9999999999}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if id, err := tokens.Verify(tc.token); err == nil || id != "" {
				t.Fatalf("accepted an invalid token, user = %q", id)
			}
		})
	}
}

func TestTokenConfiguration(t *testing.T) {
	key := testKey(32)
	for _, tc := range []struct{ name, secret, ttl, invalidField string }{
		{"default TTL", key, "", ""},
		{"longer key", testKey(48), "", ""},
		{"minimum TTL", key, "1s", ""},
		{"maximum TTL", key, "24h", ""},
		{"empty secret", "", "1h", "JWT_SECRET"},
		{"demo secret", "change-me", "1h", "JWT_SECRET"},
		{"invalid hex", strings.Repeat("g", 64), "1h", "JWT_SECRET"},
		{"zero secret", strings.Repeat("00", 32), "1h", "JWT_SECRET"},
		{"repeated secret", strings.Repeat("01ab", 16), "1h", "JWT_SECRET"},
		{"short secret", key[:62], "1h", "JWT_SECRET"},
		{"invalid TTL", key, "tomorrow", "JWT_TTL"},
		{"short TTL", key, "1ms", "JWT_TTL"},
		{"long TTL", key, "25h", "JWT_TTL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JWT_SECRET", tc.secret)
			t.Setenv("JWT_TTL", tc.ttl)
			tokens, err := FromEnv()
			if tc.invalidField == "" {
				want := time.Hour
				if tc.ttl != "" {
					want, _ = time.ParseDuration(tc.ttl)
				}
				if err != nil || tokens.ttl != want {
					t.Fatalf("expected TTL %v, error = %v", want, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.invalidField) {
				t.Fatalf("expected a configuration error for %s, got %v", tc.invalidField, err)
			}
		})
	}
}
