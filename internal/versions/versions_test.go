package versions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
)

func config(n int, extra ...string) string {
	var b strings.Builder
	b.WriteString("hostname core1\n")
	for i := range n {
		fmt.Fprintf(&b, "interface Ethernet%d\n description port %d\n", i, i)
	}
	for _, e := range extra {
		b.WriteString(e + "\n")
	}
	return b.String()
}

func TestSaveDedupeAndDiff(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := New(db)

		r1, err := s.Save(ctx, SaveRequest{Device: "core1", Template: "cisco-ios", RunID: "r1", Config: config(20)})
		if err != nil {
			t.Fatal(err)
		}
		if !r1.Changed || r1.Version.Number != 1 || r1.Previous != nil || r1.Version.LinesAdded != 41 {
			t.Fatalf("first save: %+v", r1)
		}

		r2, err := s.Save(ctx, SaveRequest{Device: "core1", RunID: "r2", Config: config(20)})
		if err != nil {
			t.Fatal(err)
		}
		if r2.Changed || r2.Version.ID != r1.Version.ID {
			t.Fatalf("unchanged config made a version: %+v", r2)
		}

		r3, err := s.Save(ctx, SaveRequest{Device: "core1", RunID: "r3", Config: config(20, "ntp server 10.0.0.1")})
		if err != nil {
			t.Fatal(err)
		}
		if !r3.Changed || r3.Version.Number != 2 || r3.Version.LinesAdded != 1 || r3.Version.LinesRemoved != 0 {
			t.Fatalf("third save: %+v", r3.Version)
		}
		if r3.Previous == nil || r3.Previous.Number != 1 {
			t.Fatalf("previous = %+v", r3.Previous)
		}

		// Another device with the same content shares the blob.
		if _, err := s.Save(ctx, SaveRequest{Device: "core2", Config: config(20)}); err != nil {
			t.Fatal(err)
		}
		var blobs int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM config_blobs").Scan(&blobs); err != nil {
			t.Fatal(err)
		}
		if blobs != 2 {
			t.Fatalf("blobs = %d, want 2", blobs)
		}

		latest, err := s.Get(ctx, "core1", -1)
		if err != nil || latest.Number != 2 {
			t.Fatalf("Get(-1) = %+v, %v", latest, err)
		}
		content, err := s.Content(ctx, latest)
		if err != nil || content != config(20, "ntp server 10.0.0.1") {
			t.Fatalf("content mismatch: %v", err)
		}

		d, err := s.Diff(ctx, "core1", -2, -1)
		if err != nil {
			t.Fatal(err)
		}
		if d.LinesAdded != 1 || d.LinesRemoved != 0 || !strings.Contains(d.Unified, "+ntp server 10.0.0.1") ||
			!strings.Contains(d.Unified, "--- core1@1") || !strings.Contains(d.Unified, "+++ core1@2") {
			t.Fatalf("diff:\n%s", d.Unified)
		}

		list, err := s.List(ctx, "core1", ListOptions{})
		if err != nil || len(list) != 2 || list[0].Number != 2 {
			t.Fatalf("List = %+v, %v", list, err)
		}
		list, err = s.List(ctx, "core1", ListOptions{Before: 2})
		if err != nil || len(list) != 1 || list[0].Number != 1 {
			t.Fatalf("List before 2 = %+v, %v", list, err)
		}
		if _, err := s.Get(ctx, "core1", 9); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get missing: %v", err)
		}
		if _, err := s.Get(ctx, "nobody", -1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get missing device: %v", err)
		}
	})
}

func TestShrinkGuard(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := New(db)
		if _, err := s.Save(ctx, SaveRequest{Device: "edge1", Config: config(30)}); err != nil {
			t.Fatal(err)
		}
		_, err := s.Save(ctx, SaveRequest{Device: "edge1", Config: config(5)})
		var se *ShrinkError
		if !errors.As(err, &se) || se.Previous != 61 || se.New != 11 {
			t.Fatalf("want ShrinkError, got %v", err)
		}
		if !strings.Contains(err.Error(), "probably truncated") {
			t.Fatalf("message: %v", err)
		}
		if v, _ := s.Latest(ctx, "edge1"); v.Number != 1 {
			t.Fatalf("rejected config was stored as version %d", v.Number)
		}
		// A disabled guard or Force accepts it.
		if _, err := s.Save(ctx, SaveRequest{Device: "edge1", Config: config(5), ShrinkGuard: -1}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Save(ctx, SaveRequest{Device: "edge2", Config: config(30)}); err != nil {
			t.Fatal(err)
		}
		r, err := s.Save(ctx, SaveRequest{Device: "edge2", Config: config(5), Force: true})
		if err != nil || r.Version.LinesRemoved != 50 {
			t.Fatalf("forced save: %+v, %v", r, err)
		}
	})
}

func TestConcurrentSavesNumberSequentially(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := New(db)
		const n = 8
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				dev := fmt.Sprintf("dev%d", i%2)
				_, err := s.Save(ctx, SaveRequest{Device: dev, Config: config(1, fmt.Sprint(i))})
				errs <- err
			}()
		}
		wg.Wait()
		close(errs)
		var failed int
		for err := range errs {
			if err != nil {
				failed++ // PostgreSQL and MySQL may reject a racing duplicate number
			}
		}
		for _, dev := range []string{"dev0", "dev1"} {
			list, err := s.List(ctx, dev, ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range list {
				if v.Number != int64(len(list)-i) {
					t.Fatalf("%s numbers not sequential: %+v", dev, list)
				}
			}
		}
		if db.Dialect() == store.SQLite && failed > 0 {
			t.Fatalf("%d saves failed on SQLite", failed)
		}
	})
}

func TestCorruptBlobIsDetected(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := New(db)
		r, err := s.Save(ctx, SaveRequest{Device: "x", Config: "hostname x\n"})
		if err != nil {
			t.Fatal(err)
		}
		other := s.enc.EncodeAll([]byte("hostname y\n"), nil)
		if _, err := db.ExecContext(ctx, db.Rebind("UPDATE config_blobs SET content = ? WHERE hash = ?"), other, r.Version.Hash); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Content(ctx, &r.Version); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Fatalf("want corruption error, got %v", err)
		}
	})
}
