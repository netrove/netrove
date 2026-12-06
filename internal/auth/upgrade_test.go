package auth

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
)

// TestAllDevicesUpgrade runs the backfill of migration 0010 again on users
// created afterwards: users without scopes keep seeing every device, while
// admins and scoped users are left alone.
func TestAllDevicesUpgrade(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := NewService(db)
		for _, u := range []struct {
			name string
			role Role
		}{{"admin", Admin}, {"old-viewer", Viewer}, {"scoped", Operator}} {
			if _, err := s.CreateUser(ctx, u.name, goodPassword, u.role); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO scopes (name, description, labels, spec, created_at, updated_at, resource_version) VALUES ('east', '', '{}', '{}', 0, 0, 1)"); err != nil {
			t.Fatal(err)
		}
		if err := s.SetDeviceAccess(ctx, "scoped", false, []string{"east"}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile("../store/migrations/" + string(db.Dialect()) + "/0010_user_all_devices.sql")
		if err != nil {
			t.Fatal(err)
		}
		stmt := string(raw)[strings.Index(string(raw), "UPDATE users"):]
		if _, err := db.ExecContext(ctx, strings.TrimSuffix(strings.TrimSpace(stmt), ";")); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"admin": false, "old-viewer": true, "scoped": false} {
			u, err := s.GetUser(ctx, name)
			if err != nil || u.AllDevices != want {
				t.Errorf("%s: AllDevices = %v, want %v (%v)", name, u.AllDevices, want, err)
			}
		}
	})
}
