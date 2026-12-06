package store

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseURL(t *testing.T) {
	tests := []struct {
		in       string
		dialect  Dialect
		dsnHas   []string
		redacted string
		wantErr  string
	}{
		{in: "sqlite:///data/netrove.db", dialect: SQLite, dsnHas: []string{"file:/data/netrove.db?", "_txlock=immediate", "journal_mode%28WAL%29"}, redacted: "sqlite:/data/netrove.db"},
		{in: "sqlite:rel/n.db?_pragma=cache_size(-2000)", dialect: SQLite, dsnHas: []string{"file:rel/n.db?", "cache_size"}, redacted: "sqlite:rel/n.db"},
		{in: "postgres://u:secret@db:5432/netrove?sslmode=disable", dialect: Postgres, dsnHas: []string{"postgres://u:secret@db:5432/netrove"}, redacted: "postgres://u:xxxxx@db:5432/netrove?sslmode=disable"},
		{in: "postgresql://db/netrove", dialect: Postgres},
		{in: "mysql://u:secret@db/netrove", dialect: MySQL, dsnHas: []string{"u:secret@tcp(db:3306)/netrove?", "parseTime=true"}, redacted: "mysql://u:xxxxx@db/netrove"},
		{in: "mysql://u@db:3307/n?tls=true", dialect: MySQL, dsnHas: []string{"u@tcp(db:3307)/n?", "tls=true"}},
		{in: "mysql://u@db/", wantErr: "no database name"},
		{in: "sqlite://", wantErr: "no file path"},
		{in: "oracle://x", wantErr: "unsupported database"},
		{in: "/data/netrove.db", wantErr: "no scheme"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseURL(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.dialect != tt.dialect {
				t.Errorf("dialect = %s, want %s", got.dialect, tt.dialect)
			}
			for _, s := range tt.dsnHas {
				if !strings.Contains(got.dsn, s) {
					t.Errorf("dsn %q does not contain %q", got.dsn, s)
				}
			}
			if tt.redacted != "" && got.redacted != tt.redacted {
				t.Errorf("redacted = %q, want %q", got.redacted, tt.redacted)
			}
			if strings.Contains(got.redacted, "secret") {
				t.Errorf("redacted URL leaks the password: %q", got.redacted)
			}
		})
	}
}

func TestRebind(t *testing.T) {
	q := "SELECT a FROM t WHERE b = ? AND c IN (?, ?)"
	if got := Postgres.Rebind(q); got != "SELECT a FROM t WHERE b = $1 AND c IN ($2, $3)" {
		t.Errorf("postgres: %s", got)
	}
	if got := MySQL.Rebind(q); got != q {
		t.Errorf("mysql: %s", got)
	}
}

func TestStatements(t *testing.T) {
	in := "-- comment\nCREATE TABLE a (\n  x INT\n);\n\nCREATE INDEX i ON a (x);\nINSERT INTO a VALUES (1)"
	want := []string{"CREATE TABLE a (\n  x INT\n)", "CREATE INDEX i ON a (x)", "INSERT INTO a VALUES (1)"}
	if got := statements(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

// Every migration must exist for every dialect with the same name, so the
// three schemas cannot drift apart.
func TestMigrationsMatchAcrossDialects(t *testing.T) {
	names := map[Dialect][]string{}
	for _, d := range []Dialect{SQLite, Postgres, MySQL} {
		ms, err := migrations(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			names[d] = append(names[d], m.Name)
		}
	}
	if !reflect.DeepEqual(names[SQLite], names[Postgres]) || !reflect.DeepEqual(names[SQLite], names[MySQL]) {
		t.Fatalf("migrations differ across dialects: %v", names)
	}
}
