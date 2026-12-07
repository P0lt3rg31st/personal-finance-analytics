package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var _ usecase.VersionedReportReader = (*Repository)(nil)

func (r *Repository) ReportVersion(ctx context.Context, userID string) (string, error) {
	// One MVCC snapshot counts every committed change regardless of the order
	// in which independent categories commit. SUM(bigint) returns numeric.
	const query = `SELECT (
		COALESCE((SELECT report_version_base FROM users WHERE id = $1), 0) +
		COALESCE((SELECT SUM(version) FROM report_category_versions WHERE user_id = $1), 0)
	)::text`
	var version string
	if err := r.pool.QueryRow(ctx, query, userID).Scan(&version); err != nil {
		return "", fmt.Errorf("read report version: %w", err)
	}
	return version, nil
}

func (r *Repository) CategorySpending(ctx context.Context, userID string, from, to time.Time) ([]domain.CategorySpending, error) {
	// Use one snapshot for spending and budgets. SUM(bigint) accumulates in
	// numeric, and the final bigint cast rejects out-of-range category totals.
	const query = `
		WITH spending AS (
			SELECT category, SUM(amount_minor)::bigint AS spent_minor
			FROM transactions
			WHERE user_id = $1 AND date BETWEEN $2 AND $3
			GROUP BY category
		), user_budgets AS (
			SELECT category, limit_minor FROM budgets WHERE user_id = $1
		)
		SELECT category, COALESCE(spent_minor, 0), limit_minor
		FROM spending FULL JOIN user_budgets USING (category)`
	rows, err := r.pool.Query(ctx, query, userID, from, to)
	if err == nil {
		var spending []domain.CategorySpending
		spending, err = pgx.CollectRows(rows, pgx.RowToStructByPos[domain.CategorySpending])
		if err == nil {
			return spending, nil
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22003" {
		return nil, usecase.ErrReportOverflow
	}
	return nil, fmt.Errorf("read category spending: %w", err)
}
