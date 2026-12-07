package postgres

import (
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	settings := map[string]string{
		"PGHOST":     "postgres",
		"PGPORT":     "5433",
		"PGDATABASE": "finance",
		"PGUSER":     "finance",
		"PGPASSWORD": "test password @:/",
		"PGSSLMODE":  "disable",
		"PGSERVICE":  "",
	}
	for name, value := range settings {
		t.Setenv(name, value)
	}
	for _, name := range []string{"PGHOST", "PGDATABASE", "PGUSER"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "")
			if _, err := Config(); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("error = %v, want missing %s", err, name)
			}
		})
	}
	config, err := Config()
	if err != nil {
		t.Fatal(err)
	}
	conn := config.ConnConfig
	if conn.Host != "postgres" || conn.Port != 5433 || conn.Database != "finance" || conn.User != "finance" ||
		conn.Password != settings["PGPASSWORD"] || conn.TLSConfig != nil {
		t.Fatal("connection settings differ from environment")
	}

	t.Setenv("PGPORT", "invalid")
	if _, err := Config(); err == nil || strings.Contains(err.Error(), settings["PGPASSWORD"]) {
		t.Fatalf("expected a configuration error without credentials, got %v", err)
	}
}
