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
