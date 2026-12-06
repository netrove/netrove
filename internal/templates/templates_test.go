package templates

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/validate"
)

func TestBuiltinsLoad(t *testing.T) {
	r, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"arista-eos", "cisco-asa", "cisco-ios", "cisco-iosxr", "cisco-nxos", "junos"}
	if got := strings.Join(r.Names(), ","); got != strings.Join(want, ",") {
		t.Fatalf("built-in templates = %s", got)
	}
}

func TestParseReportsAllErrorsWithLines(t *testing.T) {
	src := `apiVersion: netrove.io/v1alpha1
kind: Template
metadata:
  name: Bad_Name
spec:
  vendor: Acme
  prompt: '[unclosed'
  commands:
    - run: show config
      filters:
        - dropLines: ['(']
          dropUntil: x
        - maskSecrets:
            patterns: ['password (\S+)']
  errors:
    - match: oops
      class: SOMETHING
`
	_, err := Parse([]byte(src), "custom")
	var v *validate.Errors
	if !errors.As(err, &v) {
		t.Fatalf("err = %v", err)
	}
	want := map[string]int{
		"metadata.name": 4,
		"spec.prompt":   7,
		"spec.commands[0].filters[0].dropLines[0]":            11,
		"spec.commands[0].filters[0]":                         11,
		"spec.commands[0].filters[1].maskSecrets.patterns[0]": 14,
		"spec.errors[0].class":                                17,
	}
	got := map[string]int{}
	for _, f := range v.Fields {
		got[f.Field] = f.Line
	}
	for field, line := range want {
		if got[field] != line {
			t.Errorf("%s: line %d, want %d (all errors: %v)", field, got[field], line, v)
		}
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	src := "apiVersion: netrove.io/v1alpha1\nkind: Template\nmetadata:\n  name: x\nspec:\n  vendor: A\n  promt: '#'\n"
	_, err := Parse([]byte(src), "custom")
	var v *validate.Errors
	if !errors.As(err, &v) || v.Fields[0].Line != 7 || !strings.Contains(v.Fields[0].Message, "promt") {
		t.Fatalf("err = %v", err)
	}
}

func TestRenderCiscoIOS(t *testing.T) {
	r, _ := NewRegistry()
	tpl, _ := r.Get("cisco-ios")
	raw, err := os.ReadFile("testdata/cisco-ios.raw.txt")
	if err != nil {
		t.Fatal(err)
	}
	version := "Cisco IOS XE Software, Version 17.09.04a\r\ncore-sw01 uptime is 3 weeks, 2 days\r\nSystem image file is \"flash:packages.conf\"\r\nConfiguration register is 0x102\r\nextra line after register\r\n"
	out, err := tpl.Render([]string{version, "NAME: \"Chassis\", DESCR: \"C9300\"", string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"uptime is", "Last configuration change", "NVRAM config", "ntp clock-period", "Building configuration",
		"$9$abcdefghijkl", "$9$zzzz", "public", "s3cr3t", "0822455D0A16", "045802150C2E", "\r", "extra line after register"} {
		if strings.Contains(out, gone) {
			t.Errorf("output still contains %q:\n%s", gone, out)
		}
	}
	for _, kept := range []string{"! Cisco IOS XE Software", "! NAME: \"Chassis\"", "hostname core-sw01", "enable secret 9 <redacted>",
		"snmp-server community <redacted> RO", " key 7 <redacted>", " password 7 <redacted>", " description uplink"} {
		if !strings.Contains(out, kept) {
			t.Errorf("output lacks %q:\n%s", kept, out)
		}
	}
	if err := tpl.Validate(out); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := tpl.Validate(strings.Replace(out, "\nend\n", "\n", 1)); err == nil {
		t.Fatal("Validate accepted a configuration without its final 'end'")
	}
	if _, err := tpl.Render([]string{"only one"}); err == nil {
		t.Fatal("Render accepted the wrong number of outputs")
	}
}

func TestMaskPresets(t *testing.T) {
	tests := []struct{ preset, in, want string }{
		{"cisco", "username bob privilege 15 secret 5 $1$abc", "username bob privilege 15 secret 5 <redacted>"},
		{"cisco", " neighbor 10.0.0.2 password 7 1234ABCD", " neighbor 10.0.0.2 password 7 <redacted>"},
		{"cisco", "crypto isakmp key MyKey address 0.0.0.0", "crypto isakmp key <redacted> address 0.0.0.0"},
		{"cisco", "username admin role network-admin password 5 $5$xyz", "username admin role network-admin password 5 <redacted>"},
		{"cisco", "username admin secret sha512 $6$abc", "username admin secret sha512 <redacted>"},
		{"junos", `set system root-authentication encrypted-password "$6$abc"`, `set system root-authentication encrypted-password "<redacted>"`},
		{"junos", "        encrypted-password \"$6$x\"; ## SECRET-DATA", "        encrypted-password \"<redacted>\"; ## SECRET-DATA"},
		{"junos", "    community public {", "    community <redacted> {"},
		{"asa", "enable password 8Ry2YjIyt7RRXU24 encrypted", "enable password <redacted> encrypted"},
		{"asa", " ikev1 pre-shared-key *****", " ikev1 pre-shared-key <redacted>"},
	}
	for _, tt := range tests {
		var res = compileFilter(&validate.Errors{}, "f", Filter{MaskSecrets: &MaskSecrets{Preset: tt.preset}}, nil)
		if got := applyFilters(tt.in, []compiledFilter{res}); got != tt.want {
			t.Errorf("%s %q\n got %q\nwant %q", tt.preset, tt.in, got, tt.want)
		}
	}
}

func TestCheckError(t *testing.T) {
	r, _ := NewRegistry()
	tpl, _ := r.Get("cisco-ios")
	cls, _, ok := tpl.CheckError("show running-config\n                 ^\n% Invalid input detected at '^' marker.")
	if !ok || cls != failure.CommandRejected {
		t.Fatalf("CheckError = %v %v", cls, ok)
	}
	if _, _, ok := tpl.CheckError("hostname r1\nend"); ok {
		t.Fatal("CheckError matched clean output")
	}
}

func TestNormalize(t *testing.T) {
	in := "a  \r\n--More--\b\b\b\b\b\b\b\b        \b\b\b\b\b\b\b\bline\r\nprogress\rdone\n"
	if got := normalize(in); got != "a\nline\ndone\n" {
		t.Fatalf("normalize = %q", got)
	}
}
