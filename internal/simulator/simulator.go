// Package simulator runs a simulated Cisco IOS-XE switch for trying
// Netrove without real devices. It serves SSH and optionally Telnet, and
// reads its running configuration from a file on every "show
// running-config", so editing the file produces a configuration change.
package simulator

import (
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/netrove/netrove/internal/collect/fakedevice"
)

//go:embed running-config.txt
var defaultConfig string

// Config configures the simulated device.
type Config struct {
	Hostname       string
	SSHAddr        string // e.g. ":2222"
	TelnetAddr     string // empty disables Telnet
	Username       string
	Password       string
	EnablePassword string        // empty starts sessions privileged
	Dir            string        // keeps the host key and running-config.txt
	Delay          time.Duration // added before each command's output
	Log            io.Writer
}

// ConfigFile is the running configuration the device serves.
func (c Config) ConfigFile() string { return filepath.Join(c.Dir, "running-config.txt") }

// Run serves until a listener fails.
func Run(c Config) error {
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(c.ConfigFile()); errors.Is(err, fs.ErrNotExist) {
		cfg := strings.ReplaceAll(defaultConfig, "{{hostname}}", c.Hostname)
		if err := os.WriteFile(c.ConfigFile(), []byte(cfg), 0o600); err != nil {
			return err
		}
	}
	key, err := hostKey(filepath.Join(c.Dir, "ssh_host_ed25519_key"))
	if err != nil {
		return err
	}
	started := time.Now()
	dev := fakedevice.Device{
		Hostname:       c.Hostname,
		Users:          map[string]string{c.Username: c.Password},
		EnablePassword: c.EnablePassword,
		Paging:         24,
		Delay:          c.Delay,
		Banner:         "Netrove simulated device. Authorized access only.",
		OnCommand:      func(cmd string) { fmt.Fprintf(c.Log, "%s %s: %s\n", time.Now().Format(time.TimeOnly), c.Hostname, cmd) },
		Output: func(cmd string) (string, bool) {
			switch cmd {
			case "terminal width 0":
				return "", true
			case "show version":
				up := time.Since(started).Round(time.Minute)
				return fmt.Sprintf("Cisco IOS XE Software, Version 17.09.04a\nCisco IOS Software [Cupertino], Catalyst L3 Switch Software (CAT9K_IOSXE)\n%s uptime is %s\nSystem image file is \"flash:packages.conf\"\ncisco C9300-48P (X86) processor with 1419044K/6147K bytes of memory.\nConfiguration register is 0x102", c.Hostname, up), true
			case "show inventory":
				return `NAME: "c93xx Stack", DESCR: "c93xx Stack"` + "\n" + `PID: C9300-48P         , VID: V02  , SN: FOC2233X0AB`, true
			case "show running-config":
				b, err := os.ReadFile(c.ConfigFile())
				if err != nil {
					return "% Error reading configuration", true
				}
				return strings.ReplaceAll(strings.TrimRight(string(b), "\n"), "\r", ""), true
			}
			return "", false
		},
	}
	ln, err := net.Listen("tcp", c.SSHAddr)
	if err != nil {
		return fmt.Errorf("SSH listener: %w", err)
	}
	if _, err := fakedevice.Serve(ln, dev, key); err != nil {
		return err
	}
	fmt.Fprintf(c.Log, "simulated device %s: SSH on %s, user %q\n", c.Hostname, ln.Addr(), c.Username)
	if c.TelnetAddr != "" {
		tl, err := net.Listen("tcp", c.TelnetAddr)
		if err != nil {
			return fmt.Errorf("telnet listener: %w", err)
		}
		fakedevice.ServeTelnet(tl, dev)
		fmt.Fprintf(c.Log, "simulated device %s: Telnet on %s\n", c.Hostname, tl.Addr())
	}
	fmt.Fprintf(c.Log, "running configuration: %s (edit it to simulate a change)\n", c.ConfigFile())
	select {}
}

// Change edits the running configuration the way an engineer might: it
// moves an access port to the next desk and adds or removes an NTP server.
// It returns a summary of the edit.
func Change(c Config) (string, error) {
	path := c.ConfigFile()
	b, err := os.ReadFile(path) //nolint:gosec // path is under the simulator's own directory
	if err != nil {
		return "", fmt.Errorf("%w; start the simulator once first", err)
	}
	cfg := string(b)
	var done []string
	if m := deskRE.FindStringSubmatch(cfg); m != nil {
		n, _ := strconv.Atoi(m[1])
		cfg = strings.Replace(cfg, m[0], fmt.Sprintf("description office desk %d", n+1), 1)
		done = append(done, fmt.Sprintf("GigabitEthernet1/0/2 description: desk %d -> desk %d", n, n+1))
	}
	const extra = "ntp server 10.0.0.54\n"
	if strings.Contains(cfg, extra) {
		cfg = strings.Replace(cfg, extra, "", 1)
		done = append(done, "removed ntp server 10.0.0.54")
	} else if i := strings.Index(cfg, "ntp server 10.0.0.53\n"); i >= 0 {
		i += len("ntp server 10.0.0.53\n")
		cfg = cfg[:i] + extra + cfg[i:]
		done = append(done, "added ntp server 10.0.0.54")
	}
	if len(done) == 0 {
		return "", errors.New("nothing to change: the configuration no longer has the expected lines; delete it and restart the simulator to reset it")
	}
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil { //nolint:gosec // path is under the simulator's own directory
		return "", err
	}
	return strings.Join(done, "; "), nil
}

var deskRE = regexp.MustCompile(`description office desk (\d+)`)

// hostKey loads the host key, creating it on first use so the device
// keeps its identity across restarts.
func hostKey(path string) (ssh.Signer, error) {
	if b, err := os.ReadFile(path); err == nil { //nolint:gosec // path is under the simulator's own directory
		return ssh.ParsePrivateKey(b)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}
