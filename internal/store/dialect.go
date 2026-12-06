package store

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Dialect identifies one of the supported databases.
type Dialect string

// The supported databases. Only SQL that all three accept is written by
// hand; the differences are kept in this package.
const (
	SQLite   Dialect = "sqlite"
	Postgres Dialect = "postgres"
	MySQL    Dialect = "mysql"
)

// target is a parsed database URL.
type target struct {
	dialect    Dialect
	driverName string // database/sql driver
	dsn        string // driver-specific data source name
	redacted   string // URL safe to log
}

// parseURL turns a user-facing database URL into a driver and DSN.
//
//	sqlite:///data/netrove.db         (absolute path)
//	sqlite:data/netrove.db            (relative path)
//	postgres://user:pass@host:5432/netrove?sslmode=require
//	mysql://user:pass@host:3306/netrove
func parseURL(raw string) (target, error) {
	scheme, _, ok := strings.Cut(raw, ":")
	if !ok {
		return target{}, fmt.Errorf("database URL %q has no scheme; use sqlite:, postgres:// or mysql://", raw)
	}
	switch strings.ToLower(scheme) {
	case "sqlite", "sqlite3":
		return parseSQLite(raw)
	case "postgres", "postgresql":
		u, err := url.Parse(raw)
		if err != nil {
			return target{}, fmt.Errorf("invalid PostgreSQL URL: %w", err)
		}
		return target{dialect: Postgres, driverName: "pgx", dsn: raw, redacted: u.Redacted()}, nil
	case "mysql":
		return parseMySQL(raw)
	default:
		return target{}, fmt.Errorf("unsupported database %q; use sqlite, postgres or mysql", scheme)
	}
}

func parseSQLite(raw string) (target, error) {
	rest := raw[strings.Index(raw, ":")+1:]
	rest = strings.TrimPrefix(rest, "//") // sqlite:///abs/path -> /abs/path
	path, query, _ := strings.Cut(rest, "?")
	if path == "" {
		return target{}, fmt.Errorf("database URL %q has no file path, e.g. sqlite:///data/netrove.db", raw)
	}
	params := url.Values{}
	// WAL lets readers run while the scheduler writes; IMMEDIATE transactions
	// take the write lock up front, which is how SQLite claims tasks safely.
	params.Add("_pragma", "busy_timeout(10000)")
	params.Add("_pragma", "journal_mode(WAL)")
	params.Add("_pragma", "foreign_keys(1)")
	params.Add("_pragma", "synchronous(NORMAL)")
	params.Set("_txlock", "immediate")
	if query != "" {
		extra, err := url.ParseQuery(query)
		if err != nil {
			return target{}, fmt.Errorf("invalid SQLite URL options: %w", err)
		}
		for k, vs := range extra {
			for _, v := range vs {
				params.Add(k, v)
			}
		}
	}
	return target{
		dialect:    SQLite,
		driverName: "sqlite",
		dsn:        "file:" + path + "?" + params.Encode(),
		redacted:   "sqlite:" + path,
	}, nil
}

func parseMySQL(raw string) (target, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return target{}, fmt.Errorf("invalid MySQL URL: %w", err)
	}
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" {
		return target{}, fmt.Errorf("MySQL URL %q has no database name, e.g. mysql://user:pass@host:3306/netrove", u.Redacted())
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "3306")
	}
	q := u.Query()
	q.Set("parseTime", "true")
	q.Set("loc", "UTC")
	// Report matched rather than changed rows, as PostgreSQL and SQLite do,
	// so a conditional UPDATE that rewrites the same value still counts.
	q.Set("clientFoundRows", "true")
	if q.Get("charset") == "" && q.Get("collation") == "" {
		q.Set("collation", "utf8mb4_bin")
	}
	var userinfo string
	if u.User != nil {
		userinfo = u.User.Username()
		if p, ok := u.User.Password(); ok {
			userinfo += ":" + p
		}
		userinfo += "@"
	}
	return target{
		dialect:    MySQL,
		driverName: "mysql",
		dsn:        userinfo + "tcp(" + host + ")/" + db + "?" + q.Encode(),
		redacted:   u.Redacted(),
	}, nil
}

// Rebind converts a query written with ? placeholders to the dialect's
// placeholder style. Queries must not contain literal question marks.
func (d Dialect) Rebind(query string) string {
	if d != Postgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}
