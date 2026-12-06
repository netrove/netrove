package output

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"

	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/secrets"
	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/versions"
)

func TestLocation(t *testing.T) {
	for _, tt := range []struct {
		layout, group, repo, file string
	}{
		{inventory.LayoutFlat, "core", "configs.git", "sw1"},
		{inventory.LayoutSingleRepoGroups, "core", "configs.git", "core/sw1"},
		{inventory.LayoutSingleRepoGroups, "", "configs.git", "default/sw1"},
		{inventory.LayoutRepoPerGroup, "core", "configs/core.git", "sw1"},
	} {
		repo, file := Location(inventory.GitTarget{Repository: "configs", Layout: tt.layout}, "sw1", tt.group)
		if repo != tt.repo || file != tt.file {
			t.Errorf("%s/%s: got %s %s, want %s %s", tt.layout, tt.group, repo, file, tt.repo, tt.file)
		}
	}
	if u := RemoteURL(inventory.GitTarget{Remote: "git@example.com:acme/{group}.git"}, "edge"); u != "git@example.com:acme/edge.git" {
		t.Fatal(u)
	}
}

type env struct {
	inv *inventory.Service
	vs  *versions.Store
	out *Service
	dir string
}

func newEnv(t *testing.T, db *store.DB, layout, remote string) *env {
	t.Helper()
	ctx := context.Background()
	box, _ := secrets.New(bytes.Repeat([]byte{1}, secrets.KeyLen))
	reg, _ := templates.NewRegistry()
	inv := inventory.NewService(db, box, reg)
	if err := inv.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	og, _ := inv.GetOutputGroup(ctx, "default")
	og.Spec.Targets[0].Git.Layout = layout
	og.Spec.Targets[0].Git.Remote = remote
	if _, _, err := inv.PutOutputGroup(ctx, og, inventory.Upsert); err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct{ name, group string }{{"sw1", "core"}, {"sw2", "edge"}} {
		if _, _, err := inv.PutDevice(ctx, inventory.Object[inventory.DeviceSpec]{
			Meta: inventory.Meta{Name: d.name},
			Spec: inventory.DeviceSpec{Address: "192.0.2.1", Template: "cisco-ios", Group: d.group},
		}, inventory.CreateOnly); err != nil {
			t.Fatal(err)
		}
	}
	vs := versions.New(db)
	dir := t.TempDir()
	return &env{inv: inv, vs: vs, out: New(db, inv, vs, dir, nil), dir: dir}
}

func (e *env) save(t *testing.T, device, cfg string) *versions.Version {
	t.Helper()
	r, err := e.vs.Save(context.Background(), versions.SaveRequest{Device: device, RunID: "run-" + device, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.out.Enqueue(context.Background(), device, &r.Version); err != nil {
		t.Fatal(err)
	}
	return &r.Version
}

func readRepo(t *testing.T, path, file string) string {
	t.Helper()
	repo, err := git.PlainOpen(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := readFile(repo, file)
	if err != nil {
		t.Fatalf("%s:%s: %v", path, file, err)
	}
	return s
}

func gitCLI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	out, err := exec.Command("git", append([]string{"--git-dir", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestFlatLayoutCommitsAndSupersedes(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		e := newEnv(t, db, inventory.LayoutFlat, "")
		e.save(t, "sw1", "hostname sw1\n")
		e.save(t, "sw2", "hostname sw2\n")
		if n, err := e.out.ProcessDue(ctx); err != nil || n != 2 {
			t.Fatalf("ProcessDue = %d, %v", n, err)
		}
		repo := filepath.Join(e.out.RepoDir(), "default.git")
		if got := readRepo(t, repo, "sw1"); got != "hostname sw1\n" {
			t.Fatalf("sw1 = %q", got)
		}
		e.save(t, "sw1", "hostname sw1\nntp server 10.0.0.1\n")
		if _, err := e.out.ProcessDue(ctx); err != nil {
			t.Fatal(err)
		}
		if got := readRepo(t, repo, "sw1"); !strings.Contains(got, "ntp server") {
			t.Fatalf("sw1 after change = %q", got)
		}
		// The repository is valid for the real git, with one commit per version.
		log := gitCLI(t, repo, "log", "--format=%an <%ae>|%s", "main")
		lines := strings.Split(strings.TrimSpace(log), "\n")
		if len(lines) != 3 || lines[0] != "Netrove <netrove@localhost>|sw1: version 2 (+1 -0)" {
			t.Fatalf("git log:\n%s", log)
		}
		gitCLI(t, repo, "fsck", "--strict")

		ds, err := e.out.ListDeliveries(ctx, DeliveryFilter{Device: "sw1"})
		if err != nil || len(ds) != 2 || ds[0].State != StateDelivered || ds[0].DeliveredAt.IsZero() {
			t.Fatalf("deliveries: %+v %v", ds, err)
		}

		// An old delivery that arrives after a newer one is superseded.
		v1, _ := e.vs.Get(ctx, "sw1", 1)
		if err := e.out.Enqueue(ctx, "sw1", v1); err != nil {
			t.Fatal(err)
		}
		if _, err := e.out.ProcessDue(ctx); err != nil {
			t.Fatal(err)
		}
		ds, _ = e.out.ListDeliveries(ctx, DeliveryFilter{Device: "sw1", Limit: 1})
		if ds[0].State != StateSuperseded {
			t.Fatalf("old delivery: %+v", ds[0])
		}
		if got := readRepo(t, repo, "sw1"); !strings.Contains(got, "ntp server") {
			t.Fatal("old version overwrote the new one")
		}
	})
}

func TestGroupLayoutsAndPush(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		remotes := t.TempDir()
		for _, g := range []string{"core", "edge"} {
			if _, err := git.PlainInit(filepath.Join(remotes, g+".git"), true); err != nil {
				t.Fatal(err)
			}
		}
		e := newEnv(t, db, inventory.LayoutRepoPerGroup, "file://"+remotes+"/{group}.git")
		e.save(t, "sw1", "hostname sw1\n")
		e.save(t, "sw2", "hostname sw2\n")
		if _, err := e.out.ProcessDue(ctx); err != nil {
			t.Fatal(err)
		}
		if got := readRepo(t, filepath.Join(e.out.RepoDir(), "default", "core.git"), "sw1"); got != "hostname sw1\n" {
			t.Fatalf("local core repo: %q", got)
		}
		if got := readRepo(t, filepath.Join(remotes, "edge.git"), "sw2"); got != "hostname sw2\n" {
			t.Fatalf("pushed edge repo: %q", got)
		}
		ds, _ := e.out.ListDeliveries(ctx, DeliveryFilter{})
		for _, d := range ds {
			if d.State != StateDelivered {
				t.Fatalf("delivery: %+v", d)
			}
		}
	})
}

func TestSingleRepoGroupsAndFailedPushRetries(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		missing := "file://" + filepath.Join(t.TempDir(), "nope.git")
		e := newEnv(t, db, inventory.LayoutSingleRepoGroups, missing)
		clock := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		e.out.now = func() time.Time { return clock }
		e.save(t, "sw1", "hostname sw1\n")
		e.save(t, "sw2", "hostname sw2\n")
		if _, err := e.out.ProcessDue(ctx); err != nil {
			t.Fatal(err)
		}
		repo := filepath.Join(e.out.RepoDir(), "default.git")
		if got := readRepo(t, repo, "edge/sw2"); got != "hostname sw2\n" {
			t.Fatalf("edge/sw2 = %q", got)
		}
		ds, _ := e.out.ListDeliveries(ctx, DeliveryFilter{State: StatePending})
		if len(ds) != 2 || ds[0].Attempts != 1 || !strings.Contains(ds[0].LastError, "push to") {
			t.Fatalf("after failed push: %+v", ds)
		}
		if !ds[0].NextAttemptAt.Equal(clock.Add(30 * time.Second)) {
			t.Fatalf("next attempt at %v", ds[0].NextAttemptAt)
		}
		// Not due yet.
		if n, _ := e.out.ProcessDue(ctx); n != 0 {
			t.Fatalf("processed %d before the backoff", n)
		}
		// Retrying commits nothing new; once the remote exists the push succeeds.
		if _, err := git.PlainInit(strings.TrimPrefix(missing, "file://"), true); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		if n, err := e.out.ProcessDue(ctx); err != nil || n != 2 {
			t.Fatalf("retry: %d %v", n, err)
		}
		if c := strings.Count(gitCLI(t, repo, "log", "--oneline", "main"), "\n"); c != 2 {
			t.Fatalf("%d commits, want 2", c)
		}
		if ds, _ := e.out.ListDeliveries(ctx, DeliveryFilter{State: StateDelivered}); len(ds) != 2 {
			t.Fatalf("delivered: %d", len(ds))
		}
	})
}
