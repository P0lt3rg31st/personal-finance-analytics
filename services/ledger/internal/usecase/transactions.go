package usecase

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

var (
	ErrInvalidAmount      = errors.New("amount_minor must be positive")
	ErrInvalidDescription = errors.New("description must have at most 1000 characters and contain no NUL")
	ErrInvalidDate        = errors.New("date must be a valid calendar date in YYYY-MM-DD format")
	ErrInvalidPeriod      = errors.New("from and to must be valid YYYY-MM-DD dates with from no later than to")
	ErrBudgetExceeded     = errors.New("Budget limit exceeded")
)

type Transactions struct {
	reader     TransactionReader
	transactor Transactor
}

func NewTransactions(reader TransactionReader, transactor Transactor) *Transactions {
	return &Transactions{reader: reader, transactor: transactor}
}

func (t *Transactions) Create(ctx context.Context, userID string, amount int64, category, description, date string) (domain.Transaction, error) {
	if !validUserID(userID) {
		return domain.Transaction{}, ErrInvalidUserID
	}
	expense, err := validateTransaction(userID, amount, category, description, date)
	if err != nil {
		return domain.Transaction{}, err
	}
	return t.createValidated(ctx, expense)
}

func validateTransaction(userID string, amount int64, category, description, date string) (domain.Transaction, error) {
	if amount <= 0 {
		return domain.Transaction{}, ErrInvalidAmount
	}
	category, err := normalizeCategory(category)
	if err != nil {
		return domain.Transaction{}, err
	}
	if !utf8.ValidString(description) || strings.ContainsRune(description, 0) || utf8.RuneCountInString(description) > 1000 {
		return domain.Transaction{}, ErrInvalidDescription
	}
	day, err := parseDate(date)
	if err != nil {
		return domain.Transaction{}, err
	}
	return domain.Transaction{UserID: userID, AmountMinor: amount, Category: category, Description: description, Date: day}, nil
}

func (t *Transactions) createValidated(ctx context.Context, expense domain.Transaction) (domain.Transaction, error) {
	if err := ctx.Err(); err != nil {
		return domain.Transaction{}, err
	}
	day := expense.Date
	start := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	var stored domain.Transaction
	err := t.transactor.WithinTransaction(ctx, func(writer TransactionWriter) error {
		if err := writer.LockCategory(ctx, expense.UserID, expense.Category); err != nil {
			return err
		}
		exceeds, err := writer.ExceedsBudget(ctx, expense, start, start.AddDate(0, 1, 0))
		if err != nil {
			return err
		}
		if exceeds {
			return ErrBudgetExceeded
		}
		stored, err = writer.CreateTransaction(ctx, expense)
		return err
	})
	if err != nil {
		return domain.Transaction{}, err
	}
	return stored, nil
}

func (t *Transactions) List(ctx context.Context, userID string, from, to *string) ([]domain.Transaction, error) {
	if !validUserID(userID) {
		return nil, ErrInvalidUserID
	}
	period, err := parsePeriod(from, to)
	if err != nil {
		return nil, err
	}
	return t.reader.ListTransactions(ctx, userID, period)
}

func parsePeriod(from, to *string) (domain.DateRange, error) {
	var period domain.DateRange
	if from != nil {
		start, err := parseDate(*from)
		if err != nil {
			return domain.DateRange{}, ErrInvalidPeriod
		}
		period.From = &start
	}
	if to != nil {
		end, err := parseDate(*to)
		if err != nil || period.From != nil && end.Before(*period.From) {
			return domain.DateRange{}, ErrInvalidPeriod
		}
		period.To = &end
	}
	return period, nil
}

func parseDate(value string) (time.Time, error) {
	day, err := time.Parse(time.DateOnly, value)
	if err != nil || day.Year() < 1 || day.Format(time.DateOnly) != value {
		return time.Time{}, ErrInvalidDate
	}
	return day, nil
}
