package db

import (
	"strings"
	"testing"
)

func TestEmbeddedMigrations(t *testing.T) {
	migrations, err := embeddedMigrations()
	if err != nil {
		t.Fatalf("embeddedMigrations: %v", err)
	}
	if len(migrations) != 1 || migrations[0].version != 1 {
		t.Fatalf("migrations = %+v, want one version-1 migration", migrations)
	}
	for _, table := range []string{"users", "contests", "problems", "test_cases", "submissions"} {
		if !strings.Contains(migrations[0].sql, "CREATE TABLE "+table) {
			t.Fatalf("migration does not create %s", table)
		}
	}
}
