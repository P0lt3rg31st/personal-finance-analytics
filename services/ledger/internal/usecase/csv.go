package usecase

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/csvlimits"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

const csvWorkers = 4

var (
	ErrCSVHeader   = errors.New("expected CSV header amount_minor,category,description,date")
	ErrCSVFormat   = errors.New("CSV must be well-formed UTF-8")
	ErrCSVTooLarge = errors.New("CSV file exceeds 1048576 bytes")
	ErrCSVTooMany  = errors.New("CSV file exceeds 1000 data records")
	ErrCSVColumns  = errors.New("expected 4 CSV columns")
	ErrCSVAmount   = errors.New("amount_minor must be a positive 64-bit integer")
)

func csvHeader() []string {
	return []string{"amount_minor", "category", "description", "date"}
}

type ImportResult struct {
	Total    int
	Imported int
	Errors   []ImportRowError
}

type ImportRowError struct {
	Record int
	Err    error
}

func (t *Transactions) ExportCSV(ctx context.Context, userID string, from, to *string) ([]byte, error) {
	expenses, err := t.List(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}

	var output bytes.Buffer
	writer := csv.NewWriter(&output)
	if err := writer.Write(csvHeader()); err != nil {
		return nil, err
	}
	for _, expense := range expenses {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := writer.Write([]string{
			strconv.FormatInt(expense.AmountMinor, 10), escapeCSVText(expense.Category), escapeCSVText(expense.Description),
			expense.Date.Format(time.DateOnly),
		}); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return output.Bytes(), ctx.Err()
}

func (t *Transactions) ImportCSV(ctx context.Context, userID string, data []byte) (ImportResult, error) {
	if !validUserID(userID) {
		return ImportResult{}, ErrInvalidUserID
	}
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	if len(data) > csvlimits.FileBytes {
		return ImportResult{}, ErrCSVTooLarge
	}
	if !utf8.Valid(data) {
		return ImportResult{}, ErrCSVFormat
	}
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	return t.importCSV(ctx, bytes.NewReader(data), func(_ context.Context, fields []string) (domain.Transaction, error) {
		if len(fields) != len(csvHeader()) {
			return domain.Transaction{}, ErrCSVColumns
		}
		amount, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return domain.Transaction{}, ErrCSVAmount
		}
		return validateTransaction(userID, amount, unescapeCSVText(fields[1]), unescapeCSVText(fields[2]), fields[3])
	})
}

// Quote text that a spreadsheet could interpret as a formula. Quoting a
// literal leading apostrophe lets imports recover the original text as well.
func escapeCSVText(value string) string {
	if needsCSVTextEscape(value) {
		return "'" + value
	}
	return value
}

func unescapeCSVText(value string) string {
	if text, ok := strings.CutPrefix(value, "'"); ok && needsCSVTextEscape(text) {
		return text
	}
	return value
}

func needsCSVTextEscape(value string) bool {
	if strings.HasPrefix(value, "'") {
		return true
	}
	for _, char := range value {
		if strings.ContainsRune("=+-@＝＋－＠\t\r\n", char) {
			return true
		}
		if !unicode.IsSpace(char) && char != '\uFEFF' {
			return false
		}
	}
	return false
}

type csvValidator func(context.Context, []string) (domain.Transaction, error)

type csvRecord struct {
	index  int
	fields []string
}

type validatedRecord struct {
	expense domain.Transaction
	err     error
}

func (t *Transactions) importCSV(ctx context.Context, input io.Reader, validate csvValidator) (ImportResult, error) {
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	reader := csv.NewReader(input)
	// A readable record with missing or extra columns can be rejected on its own.
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	switch {
	case ctx.Err() != nil:
		return ImportResult{}, ctx.Err()
	case err != nil && err != io.EOF:
		return ImportResult{}, ErrCSVFormat
	case !slices.Equal(header, csvHeader()):
		return ImportResult{}, ErrCSVHeader
	}

	rows, err := validateCSV(ctx, reader, validate)
	if err != nil {
		return ImportResult{}, err
	}

	// Complete structural checks before writing. Each accepted record takes
	// budget in file order through the same atomic write path as Create.
	result := ImportResult{Total: len(rows)}
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return ImportResult{}, err
		}
		err := row.err
		if err == nil {
			_, err = t.createValidated(ctx, row.expense)
			if err != nil && !errors.Is(err, ErrBudgetExceeded) {
				return ImportResult{}, err
			}
		}
		if err != nil {
			result.Errors = append(result.Errors, ImportRowError{Record: i + 2, Err: err})
		} else {
			result.Imported++
		}
	}
	return result, ctx.Err()
}

func validateCSV(ctx context.Context, reader *csv.Reader, validate csvValidator) ([]validatedRecord, error) {
	ctx, cancel := context.WithCancel(ctx)
	jobs := make(chan csvRecord, csvWorkers)
	rows := make([]validatedRecord, csvlimits.Records)
	var workers sync.WaitGroup
	defer cancel()

	for range csvWorkers {
		workers.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				expense, err := validate(ctx, job.fields)
				rows[job.index] = validatedRecord{expense: expense, err: err}
			}
		})
	}

	count, err := readCSVRecords(ctx, reader, jobs)
	if err != nil {
		cancel()
	}
	close(jobs)
	workers.Wait()
	if err != nil {
		return nil, err
	}
	return rows[:count], ctx.Err()
}

func readCSVRecords(ctx context.Context, reader *csv.Reader, jobs chan<- csvRecord) (int, error) {
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		fields, err := reader.Read()
		switch {
		case ctx.Err() != nil:
			return 0, ctx.Err()
		case err == io.EOF:
			return i, nil
		case err != nil:
			return 0, ErrCSVFormat
		case i == csvlimits.Records:
			return 0, ErrCSVTooMany
		}
		select {
		case jobs <- csvRecord{index: i, fields: fields}:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}
