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
	if err != nil || version != 3 {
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

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	var businessTables int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()
		AND table_name IN ('users', 'budgets', 'transactions')`).Scan(&businessTables)
	if err != nil || businessTables != 0 {
		t.Fatalf("tables after DownTo(0) = %d, error = %v", businessTables, err)
	}
	if applied, err = provider.Up(ctx); err != nil || len(applied) != 3 {
		t.Fatalf("Up after rollback = %v, error = %v", applied, err)
	}
}
