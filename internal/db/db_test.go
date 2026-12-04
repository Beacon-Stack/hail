package db

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/beacon-stack/requests/internal/config"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(config.DatabaseConfig{Path: filepath.Join(t.TempDir(), "requests.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestOpen_RequiresPath(t *testing.T) {
	if _, err := Open(config.DatabaseConfig{}); err == nil {
		t.Fatal("expected an error for an empty database path")
	}
}

func TestMigrate_CreatesSchema(t *testing.T) {
	d := openTestDB(t)
	if err := Migrate(d.SQL); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Running again must be a no-op, as it is on every restart.
	if err := Migrate(d.SQL); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	rows, err := d.SQL.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name != 'goose_db_version'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	want := []string{"request_followers", "requests", "sessions", "settings", "users"}
	if len(got) != len(want) {
		t.Fatalf("tables = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tables = %v; want %v", got, want)
		}
	}
}

// The schema relies on these pragmas: foreign keys for the ON DELETE
// rules, WAL so pages can be read while something is being written.
func TestOpen_Pragmas(t *testing.T) {
	d := openTestDB(t)
	var fk int
	if err := d.SQL.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v; want 1", fk, err)
	}
	var mode string
	if err := d.SQL.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v; want wal", mode, err)
	}
}

func TestSchema_Constraints(t *testing.T) {
	d := openTestDB(t)
	if err := Migrate(d.SQL); err != nil {
		t.Fatal(err)
	}
	const now = "2026-01-01T00:00:00Z"
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.SQL.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustFail := func(why, q string, args ...any) {
		t.Helper()
		if _, err := d.SQL.Exec(q, args...); err == nil {
			t.Fatalf("%s: expected the insert to be rejected", why)
		}
	}

	mustExec(`INSERT INTO users (id, plex_account_id, name, role, created_at, last_seen_at) VALUES ('u1', 1, 'Olive', 'admin', ?, ?)`, now, now)
	mustFail("same Plex account twice",
		`INSERT INTO users (id, plex_account_id, name, created_at, last_seen_at) VALUES ('u2', 1, 'Olive again', ?, ?)`, now, now)
	mustFail("unknown role",
		`INSERT INTO users (id, plex_account_id, name, role, created_at, last_seen_at) VALUES ('u3', 3, 'x', 'owner', ?, ?)`, now, now)

	// A session does not outlive its person.
	mustExec(`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ('h1', 'u1', ?, ?)`, now, now)
	mustFail("a session for nobody",
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ('h2', 'nobody', ?, ?)`, now, now)
	mustExec(`DELETE FROM users WHERE id = 'u1'`)
	var n int
	if err := d.SQL.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sessions left after deleting their person = %d, %v; want 0", n, err)
	}

	// One request in progress per title; a declined one does not count.
	mustExec(`INSERT INTO users (id, plex_account_id, name, created_at, last_seen_at) VALUES ('u5', 5, 'Sam', ?, ?)`, now, now)
	mustExec(`INSERT INTO requests (id, user_id, kind, tmdb_id, title, created_at) VALUES ('r1', 'u5', 'movie', 949, 'Heat', ?)`, now)
	mustFail("a second open request for the same title",
		`INSERT INTO requests (id, user_id, kind, tmdb_id, title, created_at) VALUES ('r2', 'u5', 'movie', 949, 'Heat', ?)`, now)
	mustExec(`INSERT INTO requests (id, user_id, kind, tmdb_id, title, created_at) VALUES ('r3', 'u5', 'show', 949, 'A show with the same number', ?)`, now)
	mustFail("unknown status", `UPDATE requests SET status = 'lost' WHERE id = 'r1'`)
	mustExec(`UPDATE requests SET status = 'declined' WHERE id = 'r1'`)
	mustExec(`INSERT INTO requests (id, user_id, kind, tmdb_id, title, created_at) VALUES ('r4', 'u5', 'movie', 949, 'Heat', ?)`, now)

}

func TestMigrate_DownAndUp(t *testing.T) {
	d := openTestDB(t)
	if err := Migrate(d.SQL); err != nil {
		t.Fatal(err)
	}
	if err := goose.DownTo(d.SQL, "migrations", 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := Migrate(d.SQL); err != nil {
		t.Fatalf("up after down: %v", err)
	}
}

// The database holds provider passwords, so only its owner may read it,
// including a file left wide open by an earlier version.
func TestOpen_RestrictsFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(config.DatabaseConfig{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := Migrate(d.SQL); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			continue // not every journal file exists at every moment
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s has mode %o, want 600", filepath.Base(p), mode)
		}
	}
}
