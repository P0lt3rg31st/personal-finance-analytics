package usecase

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

const expenseUser = "be7de359-3a1f-4ad9-a484-556f788d58c0"

func TestCreateTransactionValidation(t *testing.T) {
	uc := NewTransactions(nil, nil)
	for _, tc := range []struct {
		name, category, description, date string
		amount                            int64
		want                              error
	}{
		{"zero", "food", "", "2024-02-29", 0, ErrInvalidAmount},
		{"negative", "food", "", "2024-02-29", -1, ErrInvalidAmount},
		{"blank category", " \t", "", "2024-02-29", 1, ErrInvalidCategory},
		{"long category", strings.Repeat("Е", 101), "", "2024-02-29", 1, ErrInvalidCategory},
		{"long description", "food", strings.Repeat("я", 1001), "2024-02-29", 1, ErrInvalidDescription},
		{"NUL", "food", "\x00", "2024-02-29", 1, ErrInvalidDescription},
		{"invalid UTF-8", "food", "\xff", "2024-02-29", 1, ErrInvalidDescription},
		{"short date", "food", "", "2024-2-9", 1, ErrInvalidDate},
		{"timestamp", "food", "", "2024-02-29T00:00:00Z", 1, ErrInvalidDate},
		{"non-leap year", "food", "", "2023-02-29", 1, ErrInvalidDate},
		{"year zero", "food", "", "0000-01-01", 1, ErrInvalidDate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := uc.Create(t.Context(), expenseUser, tc.amount, tc.category, tc.description, tc.date); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

type expenseWriter struct {
	TransactionWriter
	steps   []string
	exceeds bool
	t       *testing.T
}

func (w *expenseWriter) WithinTransaction(_ context.Context, write func(TransactionWriter) error) error {
	w.steps = append(w.steps, "begin")
	return write(w)
}
func (w *expenseWriter) LockCategory(_ context.Context, userID, category string) error {
	w.steps = append(w.steps, "lock")
	if userID != expenseUser || category != strings.Repeat("е", 100) {
		w.t.Fatalf("unexpected lock pair %q %q", userID, category)
	}
	return nil
}
func (w *expenseWriter) ExceedsBudget(_ context.Context, expense domain.Transaction, start, next time.Time) (bool, error) {
	w.steps = append(w.steps, "check")
	if expense.AmountMinor != math.MaxInt64 || expense.Date.Format(time.DateOnly) != "2024-02-29" ||
		start.Format(time.DateOnly) != "2024-02-01" || next.Format(time.DateOnly) != "2024-03-01" {
		w.t.Fatalf("unexpected expense or month bounds: %+v %v %v", expense, start, next)
	}
	return w.exceeds, nil
}
func (w *expenseWriter) CreateTransaction(_ context.Context, expense domain.Transaction) (domain.Transaction, error) {
	w.steps = append(w.steps, "insert")
	expense.ID = "stored"
	return expense, nil
}

func TestCreateTransactionBudgetFlow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exceeds bool
		wantID  string
		wantErr error
		steps   []string
	}{
		{"allowed", false, "stored", nil, []string{"begin", "lock", "check", "insert"}},
		{"exceeds", true, "", ErrBudgetExceeded, []string{"begin", "lock", "check"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := &expenseWriter{t: t, exceeds: tc.exceeds}
			got, err := NewTransactions(nil, writer).Create(t.Context(), expenseUser, math.MaxInt64,
				" "+strings.Repeat("Е", 100)+" ", strings.Repeat("я", 1000), "2024-02-29")
			if !errors.Is(err, tc.wantErr) || got.ID != tc.wantID || !slices.Equal(writer.steps, tc.steps) {
				t.Fatalf("expense = %+v, error = %v, steps = %v", got, err, writer.steps)
			}
		})
	}
}
