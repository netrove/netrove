package simulator

import (
	"os"
	"strings"
	"testing"
)

func TestChangeAlternates(t *testing.T) {
	c := Config{Hostname: "sw", Dir: t.TempDir()}
	if err := os.WriteFile(c.ConfigFile(), []byte(strings.ReplaceAll(defaultConfig, "{{hostname}}", "sw")), 0o600); err != nil {
		t.Fatal(err)
	}
	what, err := Change(c)
	if err != nil || !strings.Contains(what, "desk 12 -> desk 13") || !strings.Contains(what, "added ntp") {
		t.Fatalf("first change: %q %v", what, err)
	}
	what, err = Change(c)
	if err != nil || !strings.Contains(what, "desk 13 -> desk 14") || !strings.Contains(what, "removed ntp") {
		t.Fatalf("second change: %q %v", what, err)
	}
	if _, err := Change(Config{Dir: t.TempDir()}); err == nil {
		t.Fatal("Change without a configuration succeeded")
	}
}
