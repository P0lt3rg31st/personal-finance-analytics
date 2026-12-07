package usecase

import (
	"errors"
	"strings"
	"testing"
)

func TestEmailValidation(t *testing.T) {
	label := strings.Repeat("a", 63)
	maxEmail := label + "@" + label + "." + label + "." + strings.Repeat("b", 62)
	for _, tc := range []struct {
		name, input, normalized string
	}{
		{"maximum 254 bytes after trimming", " " + strings.ToUpper(maxEmail) + "\t", maxEmail},
		{"255 bytes", maxEmail + "b", ""},
		{"whitespace only", " \t", ""},
		{"multiple addresses", "alice@example.com,bob@example.com", ""},
		{"Unicode address", "алиса@example.com", ""},
		{"line break", "alice@exa\nmple.com", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeEmail(tc.input)
			if tc.normalized == "" {
				if !errors.Is(err, ErrInvalidEmail) {
					t.Fatalf("error = %v, want ErrInvalidEmail", err)
				}
				return
			}
			if got != tc.normalized || err != nil {
				t.Fatalf("normalized email = %q, error = %v", got, err)
			}
		})
	}
}

func TestPasswordByteLimits(t *testing.T) {
	for _, tc := range []struct {
		name, password string
		valid          bool
	}{
		{"7 bytes", " abcde ", false},
		{"8 bytes with spaces", " abcdef ", true},
		{"8 UTF-8 bytes", "яяяя", true},
		{"72 UTF-8 bytes", strings.Repeat("я", 36), true},
		{"73 UTF-8 bytes", strings.Repeat("я", 36) + "a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validPassword(tc.password); got != tc.valid {
				t.Fatalf("validPassword() = %t, want %t", got, tc.valid)
			}
		})
	}
}
