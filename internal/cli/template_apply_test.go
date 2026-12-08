package cli

import (
	"strings"
	"testing"
)

func TestApplySendsTemplatesAsYAML(t *testing.T) {
	src := `apiVersion: netrove.io/v1alpha1
kind: Template
metadata:
  name: acme-os # our switches
spec:
  vendor: Acme
  prompt: '[>#]\s?$'
  commands:
    - run: show config
---
kind: Device
metadata: {name: sw1}
spec: {address: 10.0.0.9, template: acme-os}
`
	docs, err := parseDocuments([]byte(src), "t.yaml")
	if err != nil || len(docs) != 2 {
		t.Fatalf("parse: %v %v", docs, err)
	}
	d := docs[0]
	if d.kind != "Template" || d.name != "acme-os" {
		t.Fatalf("document: %+v", d)
	}
	y, _ := d.body["yaml"].(string)
	if len(d.body) != 1 || !strings.Contains(y, "# our switches") || !strings.Contains(y, `prompt: '[>#]\s?$'`) {
		t.Fatalf("template body: %#v", d.body)
	}
	if _, ok := docs[1].body["spec"]; !ok {
		t.Fatalf("device body: %#v", docs[1].body)
	}
}
