package inventory

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/templates"
)

const customTemplate = `apiVersion: netrove.io/v1alpha1
kind: Template
metadata:
  name: acme-os
  description: Acme switches # comments are kept
spec:
  vendor: Acme
  prompt: '[>#]\s?$'
  commands:
    - run: show config
`

func TestCustomTemplates(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := newService(t, db)

		tpl, created, err := s.PutTemplate(ctx, []byte(customTemplate), "", 0, CreateOnly)
		if err != nil || !created || tpl.Version != 1 || !tpl.Valid() {
			t.Fatalf("create: %+v %v", tpl, err)
		}
		if _, _, err := s.PutTemplate(ctx, []byte(customTemplate), "", 0, CreateOnly); !errors.Is(err, ErrExists) {
			t.Fatalf("duplicate create: %v", err)
		}
		got, err := s.Template(ctx, "acme-os")
		if err != nil || got.Raw != customTemplate || got.Spec.Vendor != "Acme" {
			t.Fatalf("get: %+v %v", got, err)
		}

		changed := strings.Replace(customTemplate, "show config", "show running-config", 1)
		tpl, created, err = s.PutTemplate(ctx, []byte(changed), "acme-os", 1, Upsert)
		if err != nil || created || tpl.Version != 2 {
			t.Fatalf("update: %+v %v", tpl, err)
		}
		if _, _, err := s.PutTemplate(ctx, []byte(changed), "acme-os", 1, Upsert); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale update: %v", err)
		}
		if got, _ := s.Template(ctx, "acme-os"); got.Spec.Commands[0].Run != "show running-config" {
			t.Fatalf("cached copy was not refreshed: %+v", got.Spec.Commands)
		}
		if _, _, err := s.PutTemplate(ctx, []byte(changed), "other", 0, Upsert); fields(err)["metadata.name"] == "" {
			t.Fatalf("name mismatch: %v", err)
		}
		builtin := strings.Replace(customTemplate, "acme-os", "cisco-ios", 1)
		if _, _, err := s.PutTemplate(ctx, []byte(builtin), "", 0, Upsert); !strings.Contains(fields(err)["metadata.name"], "built-in") {
			t.Fatalf("overwriting a built-in: %v", err)
		}
		if err := s.DeleteTemplate(ctx, "cisco-ios"); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("deleting a built-in: %v", err)
		}

		all, err := s.ListTemplates(ctx)
		if err != nil || !strings.Contains(strings.Join(templateNames(all), ","), "acme-os,arista-eos") {
			t.Fatalf("list: %v %v", templateNames(all), err)
		}

		// Devices can use it, and it cannot be deleted while they do.
		if _, _, err := s.PutDevice(ctx, Object[DeviceSpec]{Meta: Meta{Name: "sw1"}, Spec: DeviceSpec{Address: "10.0.0.9", Template: "acme-os"}}, CreateOnly); err != nil {
			t.Fatal(err)
		}
		var inUse *InUseError
		if err := s.DeleteTemplate(ctx, "acme-os"); !errors.As(err, &inUse) {
			t.Fatalf("deleting a used template: %v", err)
		}

		// A stored template that stops validating (for example after an
		// upgrade) stays listed and makes its devices not ready.
		if _, err := db.ExecContext(ctx, db.Rebind("UPDATE templates SET yaml = ?, resource_version = 3 WHERE name = ?"), strings.Replace(changed, "prompt:", "promt:", 1), "acme-os"); err != nil {
			t.Fatal(err)
		}
		bad, err := s.Template(ctx, "acme-os")
		if err == nil || bad == nil || bad.Valid() || !strings.Contains(bad.Problem, "promt") {
			t.Fatalf("invalid stored template: %+v %v", bad, err)
		}
		d, err := s.GetDevice(ctx, "sw1")
		if err != nil || d.Ready || !strings.Contains(strings.Join(d.Problems, ";"), `template "acme-os" is invalid`) {
			t.Fatalf("device with an invalid template: %+v %v", d.Problems, err)
		}

		if err := s.DeleteDevice(ctx, "sw1"); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteTemplate(ctx, "acme-os"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Template(ctx, "acme-os"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
		if _, _, err := s.PutDevice(ctx, Object[DeviceSpec]{Meta: Meta{Name: "sw2"}, Spec: DeviceSpec{Address: "10.0.0.9", Template: "acme-os"}}, CreateOnly); fields(err)["spec.template"] == "" {
			t.Fatalf("device naming a deleted template: %v", err)
		}
	})
}

func TestCheckTemplateReturnsInvalidDefinitions(t *testing.T) {
	reg, err := templates.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{templates: reg}
	tpl, err := s.CheckTemplate([]byte(strings.Replace(customTemplate, `'[>#]\s?$'`, `'[unclosed'`, 1)))
	if tpl == nil || tpl.Spec.Vendor != "Acme" || fields(err)["spec.prompt"] == "" {
		t.Fatalf("check: %+v %v", tpl, err)
	}
	if tpl, err := s.CheckTemplate([]byte("spec: [")); tpl != nil || err == nil {
		t.Fatalf("undecodable: %+v %v", tpl, err)
	}
}
