//go:build integration

package migrations_test

import (
	"testing"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/postgrestest"
)

func TestMigrations(t *testing.T) {
	pool, provider := postgrestest.Open(t)
	ctx := t.Context()
	version, err := provider.GetDBVersion(ctx)
	if err != nil || version != 5 {
		t.Fatalf("migration version = %d, error = %v", version, err)
	}
	applied, err := provider.Up(ctx)
	if err != nil || len(applied) != 0 {
		t.Fatalf("repeated Up = %v, error = %v", applied, err)
	}

	var indexes int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema()
		AND tablename = 'transactions' AND indexname IN ('transactions_user_date_idx', 'transactions_user_category_date_idx')`).Scan(&indexes)
	if err != nil || indexes != 2 {
		t.Fatalf("transaction indexes = %d, error = %v", indexes, err)
	}

	if _, err := provider.DownTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	var userID string
	err = pool.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('existing@example.test', 'fixture')
		RETURNING id::text`).Scan(&userID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO budgets (user_id, category, limit_minor) VALUES ($1, 'food', 100)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO transactions (user_id, category, amount_minor, date)
		VALUES ($1, 'food', 50, '2024-02-29')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET report_version = 7 WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if applied, err = provider.Up(ctx); err != nil || len(applied) != 1 {
		t.Fatalf("Up from previous stage = %v, error = %v", applied, err)
	}
	var reportVersion, limit, spent int64
	err = pool.QueryRow(ctx, `SELECT u.report_version_base, b.limit_minor, t.amount_minor
		FROM users u JOIN budgets b ON b.user_id = u.id JOIN transactions t ON t.user_id = u.id
		WHERE u.id = $1`, userID).Scan(&reportVersion, &limit, &spent)
	if err != nil || reportVersion != 7 || limit != 100 || spent != 50 {
		t.Fatalf("after upgrade: version = %d, budget = %d, expense = %d, error = %v", reportVersion, limit, spent, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO report_category_versions (user_id, category, version)
		VALUES ($1, 'food', 2), ($1, 'travel', 1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `SELECT report_version FROM users WHERE id = $1`, userID).Scan(&reportVersion)
	if err != nil || reportVersion != 10 {
		t.Fatalf("version after rollback to 4 = %d, error = %v", reportVersion, err)
	}
	if applied, err = provider.Up(ctx); err != nil || len(applied) != 1 {
		t.Fatalf("Up after rollback to 4 = %v, error = %v", applied, err)
	}
	err = pool.QueryRow(ctx, `SELECT report_version_base FROM users WHERE id = $1`, userID).Scan(&reportVersion)
	if err != nil || reportVersion != 10 {
		t.Fatalf("version after reapplying migration 5 = %d, error = %v", reportVersion, err)
	}

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	var businessTables int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()
		AND table_name IN ('users', 'budgets', 'transactions', 'report_category_versions')`).Scan(&businessTables)
	if err != nil || businessTables != 0 {
		t.Fatalf("tables after DownTo(0) = %d, error = %v", businessTables, err)
	}
	if applied, err = provider.Up(ctx); err != nil || len(applied) != 5 {
		t.Fatalf("Up after rollback = %v, error = %v", applied, err)
	}
}
