package cli

import (
	"strings"
	"testing"
)

func TestImportDevices(t *testing.T) {
	h := newHarness(t)
	csv := "name,address,template,group,labels,port\n" +
		"# comment lines are skipped\n" +
		"core-sw01,10.0.0.1,cisco-ios,core,site=chi;role=core,\n" +
		"edge-rt1,10.0.0.2,junos,edge,,2222\n"
	out := h.ok(csv, "import", "devices", "-", "--dry-run")
	if !strings.Contains(out, "2 devices parsed") {
		t.Fatalf("dry run:\n%s", out)
	}
	out = h.ok(csv, "import", "devices", "-")
	if !strings.Contains(out, "2 created, 0 updated, 0 failed") {
		t.Fatalf("import:\n%s", out)
	}
	if out := h.ok(csv, "import", "devices", "-"); !strings.Contains(out, "0 created, 2 updated") {
		t.Fatalf("re-import:\n%s", out)
	}
	out = h.ok("", "get", "devices", "edge-rt1", "-o", "json")
	if !strings.Contains(out, `"port": 2222`) || !strings.Contains(out, `"group": "edge"`) {
		t.Fatalf("imported device:\n%s", out)
	}
	if out := h.ok("", "get", "devices", "core-sw01", "-o", "json"); !strings.Contains(out, `"site": "chi"`) {
		t.Fatalf("labels:\n%s", out)
	}

	// Problems are reported with line numbers and nothing is imported.
	bad := "name,address,port\nx1,10.0.0.9,abc\nx1,10.0.0.9,22\n"
	code, _, errOut := h.run(bad, "import", "devices", "-")
	if code != 1 || !strings.Contains(errOut, `line 2: port "abc" is not a number`) || !strings.Contains(errOut, "nothing was imported") {
		t.Fatalf("bad csv: %d %s", code, errOut)
	}
	if code, _, errOut := h.run("name,addr\n", "import", "devices", "-"); code != 1 || !strings.Contains(errOut, `unknown column "addr"`) {
		t.Fatalf("bad header: %d %s", code, errOut)
	}

	// Oxidized router.db, with a default access profile for every row.
	db := "Core-SW02:ios:core\nfw1.example.com:asa\nweird:procurve\n"
	code, _, errOut = h.run(db, "import", "devices", "-", "--format", "oxidized")
	if code != 1 || !strings.Contains(errOut, `line 3: Oxidized model "procurve"`) {
		t.Fatalf("router.db with an unsupported model: %d %s", code, errOut)
	}
	out = h.ok("Core-SW02:ios:core\nfw1.example.com:asa\n", "import", "devices", "-", "--format", "oxidized", "--access-profile", "default")
	if !strings.Contains(out, "2 created") {
		t.Fatalf("router.db import:\n%s", out)
	}
	if out := h.ok("", "get", "devices", "core-sw02", "-o", "json"); !strings.Contains(out, `"address": "Core-SW02"`) || !strings.Contains(out, `"template": "cisco-ios"`) {
		t.Fatalf("router.db device:\n%s", out)
	}
}
