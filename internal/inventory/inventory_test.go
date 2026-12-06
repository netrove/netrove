package inventory

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/secrets"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/validate"
)

func newService(t *testing.T, db *store.DB) *Service {
	t.Helper()
	box, _ := secrets.New(bytes.Repeat([]byte{1}, secrets.KeyLen))
	reg, err := templates.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(db, box, reg)
	if err := s.EnsureDefaults(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func ptr[T any](v T) *T { return &v }

func fields(err error) map[string]string {
	out := map[string]string{}
	var v *validate.Errors
	if errors.As(err, &v) {
		for _, f := range v.Fields {
			out[f.Field] = f.Message
		}
	}
	return out
}

func TestDefaultsAndDeviceReadiness(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := newService(t, db)
		if err := s.EnsureDefaults(ctx); err != nil {
			t.Fatalf("EnsureDefaults is not idempotent: %v", err)
		}

		d, created, err := s.PutDevice(ctx, Object[DeviceSpec]{Meta: Meta{Name: "core-sw01", Labels: map[string]string{"site": "chi"}},
			Spec: DeviceSpec{Address: "10.0.0.1", Template: "cisco-ios"}}, CreateOnly)
		if err != nil || !created {
			t.Fatalf("PutDevice: %v", err)
		}
		if d.Spec.AccessProfile != "default" || d.Spec.BackupGroup != "daily" || d.Spec.OutputGroup != "default" || !d.Spec.IsEnabled() {
			t.Fatalf("defaults not applied: %+v", d.Spec)
		}
		if d.Ready || len(d.Problems) != 1 || !strings.Contains(d.Problems[0], "no credentials") {
			t.Fatalf("readiness: %v %v", d.Ready, d.Problems)
		}

		pw := "s3cret!"
		if _, _, err := s.PutCredential(ctx, Object[CredentialSpec]{Meta: Meta{Name: "tacacs"}, Spec: CredentialSpec{Username: "backup"}},
			CredentialSecrets{Password: &pw, EnablePassword: ptr("en")}, CreateOnly); err != nil {
			t.Fatal(err)
		}
		ap, err := s.GetAccessProfile(ctx, "default")
		if err != nil {
			t.Fatal(err)
		}
		ap.Spec.Credentials = []string{"tacacs"}
		if _, _, err := s.PutAccessProfile(ctx, ap, Upsert); err != nil {
			t.Fatal(err)
		}
		d, err = s.GetDevice(ctx, "core-sw01")
		if err != nil || !d.Ready || d.Meta.Labels["site"] != "chi" {
			t.Fatalf("device after adding credential: %+v %v", d, err)
		}
	})
}

func TestValidationAndReferences(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := newService(t, db)
		_, _, err := s.PutDevice(ctx, Object[DeviceSpec]{Meta: Meta{Name: "Bad Name"},
			Spec: DeviceSpec{Address: "10.0.0.1:22", Template: "cisco-iox", AccessProfile: "nope", BackupGroup: "hourly", Port: 70000}}, CreateOnly)
		got := fields(err)
		for _, f := range []string{"metadata.name", "spec.address", "spec.template", "spec.accessProfile", "spec.backupGroup", "spec.port"} {
			if got[f] == "" {
				t.Errorf("no error for %s; got %v", f, got)
			}
		}
		if !strings.Contains(got["spec.template"], "cisco-ios") || !strings.Contains(got["spec.backupGroup"], "daily") {
			t.Errorf("errors do not suggest valid choices: %v", got)
		}

		_, _, err = s.PutBackupGroup(ctx, Object[BackupGroupSpec]{Meta: Meta{Name: "x"},
			Spec: BackupGroupSpec{Schedule: Schedule{Every: "1m", Timezone: "Mars/Olympus"}, Retry: RetryPolicy{InitialBackoff: "5m", MaxBackoff: "1m"}}}, CreateOnly)
		got = fields(err)
		for _, f := range []string{"spec.schedule.every", "spec.schedule.timezone", "spec.retry.maxBackoff"} {
			if got[f] == "" {
				t.Errorf("no error for %s; got %v", f, got)
			}
		}

		for expr, want := range map[string]string{
			"0 2 * *":               "five-field",
			"CRON_TZ=UTC 0 2 * * *": "timezone",
			"@every 1h":             "every",
			"* * * * *":             "at least 5m0s apart",
			"0 0 30 2 *":            "never",
		} {
			_, _, err = s.PutBackupGroup(ctx, Object[BackupGroupSpec]{Meta: Meta{Name: "c"}, Spec: BackupGroupSpec{Schedule: Schedule{Cron: expr}}}, CreateOnly)
			if msg := fields(err)["spec.schedule.cron"]; !strings.Contains(msg, want) {
				t.Errorf("cron %q: got %q, want %q", expr, msg, want)
			}
		}
		_, _, err = s.PutBackupGroup(ctx, Object[BackupGroupSpec]{Meta: Meta{Name: "c"}, Spec: BackupGroupSpec{Schedule: Schedule{Cron: "@daily", DailyAt: "02:00"}}}, CreateOnly)
		if fields(err)["spec.schedule"] == "" {
			t.Errorf("cron and dailyAt together accepted: %v", err)
		}
		for _, expr := range []string{"0 */4 * * *", "15 2 * * MON-FRI", "@weekly", "*/5 * * * *"} {
			if _, _, err := s.PutBackupGroup(ctx, Object[BackupGroupSpec]{Meta: Meta{Name: "ok"}, Spec: BackupGroupSpec{Schedule: Schedule{Cron: expr, Timezone: "Europe/Berlin"}}}, Upsert); err != nil {
				t.Errorf("cron %q rejected: %v", expr, err)
			}
		}

		_, _, err = s.PutAccessProfile(ctx, Object[AccessProfileSpec]{Meta: Meta{Name: "dmz"}, Spec: AccessProfileSpec{Credentials: []string{"ghost"}}}, CreateOnly)
		if fields(err)["spec.credentials[0]"] == "" {
			t.Errorf("missing credential not reported: %v", err)
		}
		_, _, err = s.PutOutputGroup(ctx, Object[OutputGroupSpec]{Meta: Meta{Name: "sec"}, Spec: OutputGroupSpec{Targets: []OutputTarget{
			{Name: "a", Git: &GitTarget{Repository: "r", Layout: "weird"}}, {Name: "a"}}}}, CreateOnly)
		got = fields(err)
		for _, f := range []string{"spec.targets[0].git.layout", "spec.targets[1].name", "spec.targets[1]"} {
			if got[f] == "" {
				t.Errorf("no error for %s; got %v", f, got)
			}
		}
	})
}

func TestConflictsAndDeletes(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := newService(t, db)
		bg := Object[BackupGroupSpec]{Meta: Meta{Name: "hourly"}, Spec: BackupGroupSpec{Schedule: Schedule{Every: "1h"}}}
		got, created, err := s.PutBackupGroup(ctx, bg, CreateOnly)
		if err != nil || !created || got.Meta.Version != 1 {
			t.Fatalf("create: %+v %v", got.Meta, err)
		}
		if _, _, err := s.PutBackupGroup(ctx, bg, CreateOnly); !errors.Is(err, ErrExists) {
			t.Fatalf("duplicate create: %v", err)
		}
		got.Spec.Concurrency = 4
		got2, created, err := s.PutBackupGroup(ctx, got, Upsert)
		if err != nil || created || got2.Meta.Version != 2 {
			t.Fatalf("update: %+v %v", got2.Meta, err)
		}
		if _, _, err := s.PutBackupGroup(ctx, got, Upsert); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale update: %v", err)
		}

		if _, _, err := s.PutDevice(ctx, Object[DeviceSpec]{Meta: Meta{Name: "r1"}, Spec: DeviceSpec{Address: "r1.example.com", Template: "junos", BackupGroup: "hourly"}}, CreateOnly); err != nil {
			t.Fatal(err)
		}
		var inUse *InUseError
		if err := s.DeleteBackupGroup(ctx, "hourly"); !errors.As(err, &inUse) || inUse.UsedBy[0] != "device r1" {
			t.Fatalf("deleting a used group: %v", err)
		}
		counts, err := s.BackupGroupDeviceCounts(ctx)
		if err != nil || counts["hourly"] != 1 {
			t.Fatalf("counts: %v %v", counts, err)
		}
		devs, err := s.ListDevices(ctx, DeviceFilter{BackupGroup: "hourly"})
		if err != nil || len(devs) != 1 {
			t.Fatalf("filtered list: %v %v", devs, err)
		}
		if err := s.DeleteDevice(ctx, "r1"); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteBackupGroup(ctx, "hourly"); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteBackupGroup(ctx, "hourly"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second delete: %v", err)
		}
	})
}

func TestCredentialSecrets(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := newService(t, db)
		c, _, err := s.PutCredential(ctx, Object[CredentialSpec]{Meta: Meta{Name: "local"}, Spec: CredentialSpec{Username: "admin"}},
			CredentialSecrets{Password: ptr("pw1"), PrivateKey: ptr("KEY")}, CreateOnly)
		if err != nil || !c.HasPassword || !c.HasPrivateKey || c.HasEnablePassword {
			t.Fatalf("create: %+v %v", c, err)
		}
		var raw string
		if err := db.QueryRowContext(ctx, db.Rebind("SELECT secrets FROM credentials WHERE name = ?"), "local").Scan(&raw); err != nil || strings.Contains(raw, "pw1") {
			t.Fatalf("secret stored in clear text: %s", raw)
		}
		// Omitted secrets are kept; empty strings remove them.
		c.Spec.Username = "admin2"
		if _, _, err := s.PutCredential(ctx, c.Object, CredentialSecrets{PrivateKey: ptr("")}, Upsert); err != nil {
			t.Fatal(err)
		}
		spec, sec, err := s.CredentialSecrets(ctx, "local")
		if err != nil || spec.Username != "admin2" || sec.Password == nil || *sec.Password != "pw1" || sec.PrivateKey != nil {
			t.Fatalf("after update: %+v %+v %v", spec, sec, err)
		}

		ap := Object[AccessProfileSpec]{Meta: Meta{Name: "lab"}, Spec: AccessProfileSpec{Credentials: []string{"local"}}}
		if _, _, err := s.PutAccessProfile(ctx, ap, CreateOnly); err != nil {
			t.Fatal(err)
		}
		var inUse *InUseError
		if err := s.DeleteCredential(ctx, "local"); !errors.As(err, &inUse) {
			t.Fatalf("deleting a used credential: %v", err)
		}
		got, err := s.GetCredential(ctx, "local")
		if err != nil || len(got.UsedBy) != 1 || got.UsedBy[0] != "access profile lab" {
			t.Fatalf("usedBy: %+v %v", got.UsedBy, err)
		}
	})
}

func TestScopeMatches(t *testing.T) {
	d := Object[DeviceSpec]{Meta: Meta{Name: "sw1", Labels: map[string]string{"site": "nyc", "tier": "core"}}, Spec: DeviceSpec{Group: "dc-east", OutputGroup: "default"}}
	tests := []struct {
		spec ScopeSpec
		want bool
	}{
		{ScopeSpec{DeviceGroups: []string{"dc-east"}}, true},
		{ScopeSpec{DeviceGroups: []string{"dc-west"}}, false},
		{ScopeSpec{Labels: map[string]string{"site": "nyc"}}, true},
		{ScopeSpec{Labels: map[string]string{"site": "nyc", "tier": "edge"}}, false},
		{ScopeSpec{DeviceGroups: []string{"dc-east", "dc-west"}, Labels: map[string]string{"tier": "core"}}, true},
		{ScopeSpec{DeviceGroups: []string{"dc-east"}, Labels: map[string]string{"owner": "x"}}, false},
	}
	for i, tt := range tests {
		if got := tt.spec.Matches(d); got != tt.want {
			t.Errorf("case %d: Matches = %v", i, got)
		}
	}
	if !(ScopeSpec{}).AllowsOutput("x") || (ScopeSpec{OutputGroups: []string{"a"}}).AllowsOutput("b") {
		t.Fatal("AllowsOutput")
	}
}
