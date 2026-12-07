package usecase

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/csvlimits"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

const (
	testHeader = "amount_minor,category,description,date\n"
	testRecord = "1,food,,2024-02-29\n"
)

type csvWriter struct {
	TransactionWriter
	expenses []domain.Transaction
	limit    int64
	spent    int64
	onCommit func()
}

func (w *csvWriter) WithinTransaction(_ context.Context, write func(TransactionWriter) error) error {
	if err := write(w); err != nil {
		return err
	}
	if w.onCommit != nil {
		w.onCommit()
	}
	return nil
}

func (*csvWriter) LockCategory(context.Context, string, string) error { return nil }

func (w *csvWriter) ExceedsBudget(_ context.Context, expense domain.Transaction, _, _ time.Time) (bool, error) {
	return w.limit > 0 && expense.AmountMinor > w.limit-w.spent, nil
}

func (w *csvWriter) CreateTransaction(_ context.Context, expense domain.Transaction) (domain.Transaction, error) {
	w.expenses = append(w.expenses, expense)
	w.spent += expense.AmountMinor
	return expense, nil
}

func TestImportCSVStructureAndLimits(t *testing.T) {
	headerAtLimit := testHeader + strings.Repeat("\n", csvlimits.FileBytes-len(testHeader))
	for _, tc := range []struct {
		name, data string
		want       error
		imported   int
	}{
		{name: "empty", want: ErrCSVHeader},
		{name: "wrong header", data: "amount,category,description,date\n" + testRecord, want: ErrCSVHeader},
		{name: "bad quoting after valid row", data: testHeader + testRecord + `1,food,"open`, want: ErrCSVFormat},
		{name: "not UTF-8", data: testHeader + testRecord + "\xff", want: ErrCSVFormat},
		{name: "header only", data: testHeader},
		{name: "BOM and CRLF", data: "\uFEFF" + strings.ReplaceAll(testHeader+testRecord, "\n", "\r\n"), imported: 1},
		{name: "byte limit", data: headerAtLimit},
		{name: "byte limit plus one", data: headerAtLimit + "\n", want: ErrCSVTooLarge},
		{name: "record limit", data: testHeader + strings.Repeat(testRecord, csvlimits.Records), imported: csvlimits.Records},
		{name: "record limit plus one", data: testHeader + strings.Repeat(testRecord, csvlimits.Records+1), want: ErrCSVTooMany},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := &csvWriter{}
			result, err := NewTransactions(nil, writer).ImportCSV(t.Context(), expenseUser, []byte(tc.data))
			if !errors.Is(err, tc.want) || result.Imported != tc.imported || result.Total != tc.imported ||
				len(result.Errors) != 0 || len(writer.expenses) != tc.imported {
				t.Fatalf("report = %+v, error = %v, stored = %d", result, err, len(writer.expenses))
			}
		})
	}
}

func TestImportCSVPartialSuccess(t *testing.T) {
	const description = "Обед, \"дома\"\nв воскресенье"
	data := testHeader + "60, Еда ,\"Обед, \"\"дома\"\"\nв воскресенье\",2024-02-29\n" +
		"9223372036854775808,еда,,2024-02-29\n" +
		"1, ,,2024-02-29\n" +
		"1,еда,\x00,2024-02-29\n" +
		"1,еда,,2023-02-29\n" +
		"1,еда,2024-02-29\n" +
		"60,еда,over budget,2024-02-29\n" +
		"40,еда,at limit,2024-02-29\n"
	writer := &csvWriter{limit: 100}
	result, err := NewTransactions(nil, writer).ImportCSV(t.Context(), expenseUser, []byte(data))
	want := []ImportRowError{
		{3, ErrCSVAmount}, {4, ErrInvalidCategory}, {5, ErrInvalidDescription},
		{6, ErrInvalidDate}, {7, ErrCSVColumns}, {8, ErrBudgetExceeded},
	}
	if err != nil || result.Total != 8 || result.Imported != 2 || !slices.Equal(result.Errors, want) {
		t.Fatalf("report = %+v, error = %v", result, err)
	}
	if len(writer.expenses) != 2 || writer.expenses[0].Description != description ||
		writer.expenses[0].UserID != expenseUser || writer.expenses[0].Category != "еда" ||
		writer.expenses[1].Description != "at limit" || writer.spent != 100 {
		t.Fatalf("unexpected expenses: %+v", writer.expenses)
	}
}

type csvListFunc func(context.Context, string, domain.DateRange) ([]domain.Transaction, error)

func (f csvListFunc) ListTransactions(ctx context.Context, user string, period domain.DateRange) ([]domain.Transaction, error) {
	return f(ctx, user, period)
}

func TestExportCSV(t *testing.T) {
	date := "2024-02-29"
	for _, empty := range []bool{false, true} {
		description := "Обед, \"дома\"\nв воскресенье"
		reader := csvListFunc(func(_ context.Context, user string, period domain.DateRange) ([]domain.Transaction, error) {
			if user != expenseUser || period.From == nil || period.From.Format(time.DateOnly) != date || period.To != nil {
				t.Fatalf("unexpected list request: %s %+v", user, period)
			}
			if empty {
				return nil, nil
			}
			return []domain.Transaction{{AmountMinor: 503, Category: "еда", Description: description, Date: *period.From}}, nil
		})
		data, err := NewTransactions(reader, nil).ExportCSV(t.Context(), expenseUser, &date, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
		want := [][]string{csvHeader()}
		if !empty {
			want = append(want, []string{"503", "еда", description, date})
		}
		if err != nil || !slices.EqualFunc(got, want, slices.Equal[[]string]) {
			t.Fatalf("CSV = %q, error = %v, want %q", got, err, want)
		}
	}
}

func TestCSVFormulaEscapingRoundTrip(t *testing.T) {
	date, err := time.Parse(time.DateOnly, "2024-02-29")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, input, exported string
	}{
		{"formula", "=1+2", "'=1+2"},
		{"literal apostrophe", "'=1+2", "''=1+2"},
		{"plus", "+1", "'+1"},
		{"minus", "-1", "'-1"},
		{"at", "@sum(1)", "'@sum(1)"},
		{"leading space in description", "  =1+2", "'  =1+2"},
		{"leading tab", "\ttext", "'\ttext"},
		{"leading line break", "\ntext", "'\ntext"},
		{"fullwidth", "＝1", "'＝1"},
		{"quoted and multiline", "=1,\"abc\"\nline", "'=1,\"abc\"\nline"},
		{"normal", "tea & cake", "tea & cake"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const category = "=category"
			reader := csvListFunc(func(context.Context, string, domain.DateRange) ([]domain.Transaction, error) {
				return []domain.Transaction{{AmountMinor: 1, Category: category, Description: tc.input, Date: date}}, nil
			})
			writer := &csvWriter{}
			transactions := NewTransactions(reader, writer)
			data, err := transactions.ExportCSV(t.Context(), expenseUser, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
			want := [][]string{csvHeader(), {"1", "'=category", tc.exported, "2024-02-29"}}
			if err != nil || !slices.EqualFunc(rows, want, slices.Equal[[]string]) {
				t.Fatalf("CSV = %q, error = %v, want %q", rows, err, want)
			}
			result, err := transactions.ImportCSV(t.Context(), expenseUser, data)
			if err != nil || result.Imported != 1 || len(writer.expenses) != 1 ||
				writer.expenses[0].Category != category || writer.expenses[0].Description != tc.input {
				t.Fatalf("import = %+v, error = %v, stored = %+v", result, err, writer.expenses)
			}
		})
	}
}

func TestImportCSVWorkerOrder(t *testing.T) {
	for range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		writer := &csvWriter{limit: 100}
		var active, peak, entered atomic.Int32
		early := make(chan struct{})
		allActive := make(chan struct{})
		laterDone := make(chan struct{}, csvWorkers)
		done := make(chan struct{})
		var result ImportResult
		var err error
		go func() {
			defer close(done)
			input := testHeader + "60,food,first,2024-02-29\n" + strings.Repeat("60,food,later,2024-02-29\n", csvWorkers*2)
			result, err = NewTransactions(nil, writer).importCSV(ctx, strings.NewReader(input),
				func(ctx context.Context, fields []string) (domain.Transaction, error) {
					n := active.Add(1)
					for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
					}
					defer active.Add(-1)
					if entered.Add(1) == csvWorkers {
						close(allActive)
					}
					select {
					case <-allActive:
					case <-ctx.Done():
						return domain.Transaction{}, ctx.Err()
					}
					if fields[2] == "first" {
						select {
						case <-early:
						case <-ctx.Done():
							return domain.Transaction{}, ctx.Err()
						}
					}
					expense, err := validateTransaction(expenseUser, 60, fields[1], fields[2], fields[3])
					if fields[2] != "first" {
						select {
						case laterDone <- struct{}{}:
						default:
						}
					}
					return expense, err
				})
		}()
		select {
		case <-laterDone:
		case <-ctx.Done():
			t.Fatal("later validation did not finish while first was held")
		}
		close(early)
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("import did not finish")
		}
		if err != nil || peak.Load() != csvWorkers ||
			result.Imported != 1 || len(result.Errors) != csvWorkers*2 || len(writer.expenses) != 1 ||
			writer.expenses[0].Description != "first" || result.Errors[0] != (ImportRowError{3, ErrBudgetExceeded}) {
			t.Fatalf("report = %+v, error = %v, worker peak = %d, expenses = %+v", result, err, peak.Load(), writer.expenses)
		}
	}
}

// Each read supplies exactly one record so a test can synchronize with the producer.
type csvReadFunc func([]byte) (int, error)

func (f csvReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestImportCSVCancellation(t *testing.T) {
	for _, stage := range []string{"reading", "validating", "queue full", "after commit"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writer := &csvWriter{}
			if stage == "after commit" {
				writer.onCommit = cancel
			}
			signal := make(chan struct{})
			var reads int
			input := csvReadFunc(func(p []byte) (int, error) {
				reads++
				switch {
				case reads == 1:
					return copy(p, testHeader), nil
				case stage == "reading" && reads == 3, stage == "queue full" && reads == 2*csvWorkers+2:
					close(signal)
					if stage == "reading" {
						<-ctx.Done()
						return 0, ctx.Err()
					}
				case stage != "queue full" && reads > 3:
					return 0, io.EOF
				}
				return copy(p, testRecord), nil
			})
			var started, exited atomic.Int32
			done := make(chan error, 1)
			go func() {
				_, err := NewTransactions(nil, writer).importCSV(ctx, input,
					func(ctx context.Context, _ []string) (domain.Transaction, error) {
						n := started.Add(1)
						defer exited.Add(1)
						if stage == "queue full" || stage == "validating" {
							if stage == "validating" && n == 1 {
								close(signal)
							}
							<-ctx.Done()
							return domain.Transaction{}, ctx.Err()
						}
						return validateTransaction(expenseUser, 1, "food", "", "2024-02-29")
					})
				done <- err
			}()
			deadline := time.After(3 * time.Second)
			if stage != "after commit" {
				select {
				case <-signal:
					cancel()
				case <-deadline:
					t.Fatal("import did not reach the cancellation point")
				}
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error = %v", err)
				}
			case <-deadline:
				t.Fatal("canceled import still running")
			}
			want := 0
			if stage == "after commit" {
				want = 1
			}
			if len(writer.expenses) != want || started.Load() != exited.Load() {
				t.Fatalf("stored = %d, workers started/exited = %d/%d", len(writer.expenses), started.Load(), exited.Load())
			}
		})
	}
}
