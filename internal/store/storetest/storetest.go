// Package storetest opens throwaway databases for tests.
//
// SQLite always runs. PostgreSQL and MySQL run when NETROVE_TEST_POSTGRES_URL
// or NETROVE_TEST_MYSQL_URL point at a server where the user may create
// databases; each test gets its own freshly created database.
package storetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/store"
)

// Target is a database a test can run against.
type Target struct {
	Name string // sqlite, postgres or mysql
	URL  string
}

// Targets returns the databases available for testing. SQLite is always
// included; PostgreSQL and MySQL only when configured.
func Targets(t testing.TB) []Target {
	t.Helper()
	out := []Target{{Name: "sqlite", URL: "sqlite://" + filepath.Join(t.TempDir(), "netrove.db")}}
	if u := os.Getenv("NETROVE_TEST_POSTGRES_URL"); u != "" {
		out = append(out, Target{Name: "postgres", URL: freshDatabase(t, "pgx", u)})
	}
	if u := os.Getenv("NETROVE_TEST_MYSQL_URL"); u != "" {
		out = append(out, Target{Name: "mysql", URL: freshDatabase(t, "mysql", u)})
	}
	return out
}

// ForEach runs fn as a subtest against every available database, after
// opening it. Migrations are not applied.
func ForEach(t *testing.T, fn func(t *testing.T, db *store.DB)) {
	t.Helper()
	for _, tgt := range Targets(t) {
		t.Run(tgt.Name, func(t *testing.T) {
			db, err := store.Open(context.Background(), tgt.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			fn(t, db)
		})
	}
}

// ForEachMigrated is ForEach with all migrations applied.
func ForEachMigrated(t *testing.T, fn func(t *testing.T, db *store.DB)) {
	t.Helper()
	ForEach(t, func(t *testing.T, db *store.DB) {
		if _, err := db.Migrate(context.Background()); err != nil {
			t.Fatal(err)
		}
		fn(t, db)
	})
}

// freshDatabase creates a uniquely named database on the server at base and
// returns a URL for it. The database is dropped when the test ends.
func freshDatabase(t testing.TB, driver, base string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("invalid test database URL: %v", err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "netrove_t_" + hex.EncodeToString(b)

	adminURL, dsn := *u, ""
	switch driver {
	case "pgx":
		adminURL.Path = "/postgres"
		dsn = adminURL.String()
	case "mysql":
		pw, _ := u.User.Password()
		dsn = u.User.Username() + ":" + pw + "@tcp(" + hostPort(u, "3306") + ")/"
	}
	admin, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil { //nolint:gosec // name is generated above
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		a, err := sql.Open(driver, dsn)
		if err != nil {
			return
		}
		defer a.Close()
		stmt := "DROP DATABASE IF EXISTS " + name //nolint:gosec // name is generated above
		if driver == "pgx" {
			stmt += " WITH (FORCE)"
		}
		if _, err := a.Exec(stmt); err != nil {
			t.Logf("drop test database %s: %v", name, err)
		}
	})
	out := *u
	out.Path = "/" + name
	return out.String()
}

func hostPort(u *url.URL, def string) string {
	if u.Port() != "" {
		return u.Host
	}
	return strings.TrimSuffix(u.Host, ":") + ":" + def
}
