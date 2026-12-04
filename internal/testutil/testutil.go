// Package testutil holds helpers shared by tests in several packages.
package testutil

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/beacon-stack/requests/internal/config"
	"github.com/beacon-stack/requests/internal/db"
)

// DB opens a migrated database in a temp folder.
func DB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(config.DatabaseConfig{Path: filepath.Join(t.TempDir(), "requests.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := db.Migrate(d.SQL); err != nil {
		t.Fatal(err)
	}
	return d.SQL
}
