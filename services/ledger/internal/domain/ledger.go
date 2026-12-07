package domain

import "time"

type Budget struct {
	UserID     string
	Category   string
	LimitMinor int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type Transaction struct {
	ID          string
	UserID      string
	AmountMinor int64
	Category    string
	Description string
	Date        time.Time
	CreatedAt   time.Time
}

type DateRange struct {
	From *time.Time
	To   *time.Time
}

type CategorySpending struct {
	Category          string
	SpentMinor        int64
	MonthlyLimitMinor *int64
}

type CategorySummary struct {
	Category     string
	SpentMinor   int64
	LimitMinor   *int64
	UsagePercent *float64
}

type Summary struct {
	TotalMinor int64
	Categories []CategorySummary
}
