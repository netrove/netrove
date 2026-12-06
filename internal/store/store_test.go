package store_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"

	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
)

func TestMigrate(t *testing.T) {
	storetest.ForEach(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		before, err := db.MigrationStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(before.Applied) != 0 || len(before.Pending) == 0 {
			t.Fatalf("fresh database status = %d applied, %d pending", len(before.Applied), len(before.Pending))
		}
		applied, err := db.Migrate(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(applied) == 0 {
			t.Fatal("expected migrations to be applied on an empty database")
		}
		again, err := db.Migrate(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(again) != 0 {
			t.Fatalf("second Migrate applied %d migrations, want 0", len(again))
		}
		st, err := db.MigrationStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Pending) != 0 || len(st.Applied) != len(applied) {
			t.Fatalf("status = %d applied, %d pending", len(st.Applied), len(st.Pending))
		}
	})
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		if _, err := db.ExecContext(ctx, db.Rebind("INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)"), 9999, "from_the_future", 0); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Migrate(ctx); err == nil {
			t.Fatal("Migrate accepted a database with an unknown newer schema version")
		}
	})
}

func TestConcurrentMigrate(t *testing.T) {
	for _, tgt := range storetest.Targets(t) {
		if tgt.Name == "sqlite" {
			continue // one control plane per SQLite file
		}
		t.Run(tgt.Name, func(t *testing.T) {
			ctx := context.Background()
			var wg sync.WaitGroup
			errs := make(chan error, 4)
			for range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					db, err := store.Open(ctx, tgt.URL, nil)
					if err != nil {
						errs <- err
						return
					}
					defer db.Close()
					_, err = db.Migrate(ctx)
					errs <- err
				}()
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestSettings(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		if _, err := db.GetSetting(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("GetSetting(missing) err = %v, want ErrNotFound", err)
		}
		if err := db.SetSetting(ctx, "k", "v1"); err != nil {
			t.Fatal(err)
		}
		if err := db.SetSetting(ctx, "k", "v2"); err != nil {
			t.Fatal(err)
		}
		if v, err := db.GetSetting(ctx, "k"); err != nil || v != "v2" {
			t.Fatalf("GetSetting = %q, %v; want v2", v, err)
		}
		first, err := db.SetSettingIfAbsent(ctx, "id", "a")
		if err != nil || first != "a" {
			t.Fatalf("SetSettingIfAbsent = %q, %v; want a", first, err)
		}
		second, err := db.SetSettingIfAbsent(ctx, "id", "b")
		if err != nil || second != "a" {
			t.Fatalf("SetSettingIfAbsent second = %q, %v; want a", second, err)
		}
	})
}

func TestInTxRollsBack(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		boom := errors.New("boom")
		err := db.InTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, db.Rebind("INSERT INTO settings (name, value, updated_at) VALUES (?, ?, ?)"), "tx", "x", 0); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("InTx err = %v, want boom", err)
		}
		if _, err := db.GetSetting(ctx, "tx"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("row survived rollback: %v", err)
		}
	})
}
