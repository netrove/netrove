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
	want := []string{"arista-eos", "aruba-aoscx", "checkpoint-gaia", "cisco-asa", "cisco-ios", "cisco-iosxr", "cisco-nxos",
		"dell-os10", "extreme-exos", "f5-bigip", "fortinet-fortios", "junos", "linux", "mikrotik-routeros", "paloalto-panos"}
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
		{"panos", "      phash $5$abcdef;", "      phash <redacted>;"},
		{"panos", "        pre-shared-key -AQ==xyz=;", "        pre-shared-key <redacted>;"},
		{"panos", "    key-exchange ike;", "    key-exchange ike;"},
		{"fortios", "        set password ENC SH2abc==", "        set password ENC <redacted>"},
		{"fortios", "        set psksecret ENC xyz", "        set psksecret ENC <redacted>"},
		{"fortios", "        set inter-controller-key ENC xyz", "        set inter-controller-key ENC <redacted>"},
		{"fortios", "        set keepalive 10", "        set keepalive 10"},
		{"fortios", "        set private-key \"-----BEGIN ENCRYPTED PRIVATE KEY-----\nMIIabc\n-----END ENCRYPTED PRIVATE KEY-----\"",
			"        set private-key \"<redacted>\""},
		{"aoscx", "user admin group administrators password ciphertext AQBapQ==", "user admin group administrators password ciphertext <redacted>"},
		{"aoscx", "radius-server host 10.0.0.5 key plaintext s3cr3t", "radius-server host 10.0.0.5 key plaintext <redacted>"},
		{"f5", "            passphrase $M$abc", "            passphrase <redacted>"},
		{"f5", "    key /Common/default.key", "    key /Common/default.key"},
		{"gaia", "set user admin password-hash $6$abc", "set user admin password-hash <redacted>"},
		{"gaia", "set snmp community public read-only", "set snmp community <redacted> read-only"},
		{"exos", `configure account admin encrypted "xyz"`, `configure account admin encrypted "<redacted>"`},
		{"exos", `configure radius 1 server 10.0.0.1 1812 client-ip 10.0.0.2 shared-secret encrypted "abc"`, `configure radius 1 server 10.0.0.1 1812 client-ip 10.0.0.2 shared-secret encrypted "<redacted>"`},
		{"routeros", "add name=home security-profile=x wpa2-pre-shared-key=hunter22", "add name=home security-profile=x wpa2-pre-shared-key=<redacted>"},
		{"routeros", `add name=ppp1 password="a b"`, `add name=ppp1 password=<redacted>`},
		{"linux", "      password: \"wifi-pass\"", "      password: \"<redacted>\""},
		{"linux", "HostKey /etc/ssh/ssh_host_rsa_key", "HostKey /etc/ssh/ssh_host_rsa_key"},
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
	in := "\x1b[1;32ma\x1b[0m  \r\n--More--\b\b\b\b\b\b\b\b        \b\b\b\b\b\b\b\bline\r\nprogress\rdone\n"
	if got := normalize(in); got != "a\nline\ndone\n" {
		t.Fatalf("normalize = %q", got)
	}
}

// TestRenderVendorTemplates feeds each template short, realistic output and
// checks that volatile lines go, secrets are masked and the result passes
// the template's own checks.
func TestRenderVendorTemplates(t *testing.T) {
	tests := []struct {
		name    string
		outputs []string
		gone    []string
		kept    []string
	}{
		{"paloalto-panos", []string{
			"hostname: fw1\nuptime: 12 days, 1:02:03\nsw-version: 11.1.2\nthreat-version: 8800-8000\napp-release-date: 2026/12/05\n",
			"config {\n  mgt-config {\n    users {\n      admin {\n        phash $5$abcdefgh;\n      }\n    }\n  }\n  deviceconfig {\n    system {\n      hostname fw1;\n      timezone US/Eastern;\n    }\n  }\n}\n",
		}, []string{"uptime", "threat-version", "app-release-date", "$5$abcdefgh"}, []string{"# sw-version: 11.1.2", "phash <redacted>;", "hostname fw1;"}},
		{"fortinet-fortios", []string{
			"Version: FortiGate-60F v7.2.8,build1639,240313 (GA.M)\nIPS-DB: 27.00751(2026-12-05 21:22)\nSystem time: Sat Dec  6 04:00:00 2026\nHostname: fgt1\n",
			"#config-version=FGT60F-7.2.8-FW-build1639-240313:opmode=0:vdom=0:user=netrove\n#conf_file_ver=1234567890\n#buildno=1639\nconfig system global\n    set hostname \"fgt1\"\nend\nconfig system admin\n    edit \"admin\"\n        set password ENC SH2abcdef\n    next\nend\n",
		}, []string{"IPS-DB", "System time", "conf_file_ver", "user=netrove", "SH2abcdef"}, []string{"#Hostname: fgt1", "#config-version=FGT60F-7.2.8-FW-build1639-240313:opmode=0:vdom=0\n", "set password ENC <redacted>"}},
		{"aruba-aoscx", []string{
			"ArubaOS-CX\nVersion      : FL.10.13.1000\nUp Time      : 5 days\n",
			"Current configuration:\n!\n!Version ArubaOS-CX FL.10.13.1000\n!export-password: default\nhostname cx1\nuser admin group administrators password ciphertext AQBapQ==\ninterface 1/1/1\n    no shutdown\n",
		}, []string{"Up Time", "Current configuration", "AQBapQ=="}, []string{"hostname cx1", "password ciphertext <redacted>"}},
		{"f5-bigip", []string{
			"Sys::Version\nMain Package\n  Product     BIG-IP\n  Version     17.1.1\n",
			"sys global-settings {\n    hostname bigip1.example.com\n}\nauth user admin {\n    encrypted-password $6$abcdef\n    role admin\n}\nltm pool /Common/web {\n    members {\n        /Common/10.0.0.10:80 { }\n    }\n}\n",
		}, []string{"$6$abcdef"}, []string{"#   Version     17.1.1", "encrypted-password <redacted>", "ltm pool /Common/web {"}},
		{"checkpoint-gaia", []string{
			"Product version Check Point Gaia R81.20\nOS build 631\n",
			"#\n# Configuration of gw1\n# Language version: 15.4v1\n#\n# Exported by admin on Sat Dec  6 04:00:00 2026\n#\nset hostname gw1\nset user admin password-hash $6$abc\nset snmp community public read-only\n" + strings.Repeat("set interface eth1 state on\n", 5),
		}, []string{"Exported by", "$6$abc", "public"}, []string{"set hostname gw1", "password-hash <redacted>"}},
		{"dell-os10", []string{
			"Dell SmartFabric OS10 Enterprise\nOS Version: 10.5.6.0\nUp Time: 3 weeks 1 day 02:03:04\n",
			"NAME: Chassis\n",
			"! Version 10.5.6.0\n! Last configuration change at Dec  06 04:00:00 2026\n!\nhostname leaf1\nusername admin password $6$q9QBeY role sysadmin priv-lvl 15\nsystem-user linuxadmin password $6$xyz\ninterface ethernet1/1/1\n no shutdown\n",
		}, []string{"Up Time", "$6$q9QBeY", "$6$xyz", "! Version"}, []string{"hostname leaf1", "username admin password <redacted> role sysadmin", "system-user linuxadmin password <redacted>"}},
		{"extreme-exos", []string{
			"Switch      : 800616-00-06 SN1234 Rev 6.0\nImage   : ExtremeXOS version 32.6.1.4\nSystem uptime: 10 days\n",
			"#\n# Module devmgr configuration.\n#\nconfigure snmp sysName \"x460\"\n#\n# Module aaa configuration.\n#\nconfigure account admin encrypted \"$5$abcdef\"\n",
		}, []string{"uptime", "$5$abcdef"}, []string{"configure snmp sysName \"x460\"", "encrypted \"<redacted>\""}},
		{"mikrotik-routeros", []string{
			"       routerboard: yes\n             model: RB5009UG+S+\n",
			"# 2026-12-06 04:00:00 by RouterOS 7.16.1\n# software id = ABCD-1234\n#\n/interface bridge\nadd name=bridge\n/ppp secret\nadd name=vpn1 password=hunter22\n/system identity\nset name=rtr1\n",
		}, []string{"2026-12-06 04:00:00", "hunter22"}, []string{"# RouterOS 7.16.1", "password=<redacted>", "set name=rtr1"}},
		{"linux", []string{
			"NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\n",
			"Linux 6.8.0-49-generic x86_64\n",
			"lo UNKNOWN 127.0.0.1/8\neth0 UP 10.0.0.5/24\n",
			"default via 10.0.0.1 dev eth0\n",
			"==> /etc/hostname <==\nsrv1\n\n==> /etc/netplan/50-cloud-init.yaml <==\nnetwork:\n  wifis:\n    wlan0:\n      access-points:\n        home:\n          password: \"wifi-pass\"\n",
		}, []string{"wifi-pass"}, []string{"# eth0 UP 10.0.0.5/24", "==> /etc/hostname <==", "password: \"<redacted>\""}},
	}
	r, _ := NewRegistry()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, ok := r.Get(tt.name)
			if !ok {
				t.Fatal("template missing")
			}
			out, err := tpl.Render(tt.outputs)
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range tt.gone {
				if strings.Contains(out, g) {
					t.Errorf("output still contains %q:\n%s", g, out)
				}
			}
			for _, k := range tt.kept {
				if !strings.Contains(out, k) {
					t.Errorf("output lacks %q:\n%s", k, out)
				}
			}
			if err := tpl.Validate(out); err != nil {
				t.Errorf("Validate: %v\n%s", err, out)
			}
		})
	}
}

// TestVendorPrompts checks each template's prompt against real prompts.
func TestVendorPrompts(t *testing.T) {
	tests := map[string][]string{
		"paloalto-panos":    {"admin@PA-3220> ", "admin@fw1(active)> ", "admin@fw1#"},
		"fortinet-fortios":  {"FGT60F # ", "FGT60F (root) # ", "fgt-01 $ "},
		"aruba-aoscx":       {"cx1# ", "cx1(config)# ", "cx1> "},
		"f5-bigip":          {"admin@(bigip1)(cfg-sync Standalone)(Active)(/Common)(tmos)# "},
		"checkpoint-gaia":   {"gw1> ", "gw1:TP> "},
		"dell-os10":         {"OS10# ", "leaf1(config)# "},
		"extreme-exos":      {"X460G2-48t.1 # ", "* X460G2-48t.12 # ", "(Slot-1) stack.3 # "},
		"mikrotik-routeros": {"[admin@MikroTik] > ", "[admin@rtr1] /interface> "},
		"linux":             {"user@srv1:~$ ", "[root@srv1 ~]# ", "srv1:/etc# "},
	}
	r, _ := NewRegistry()
	for name, prompts := range tests {
		tpl, _ := r.Get(name)
		for _, p := range prompts {
			if !tpl.compiled.prompt.MatchString(p) {
				t.Errorf("%s prompt does not match %q", name, p)
			}
		}
	}
}
