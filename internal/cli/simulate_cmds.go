package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/netrove/netrove/internal/simulator"
)

func simulateDeviceCmd() *Command {
	var c simulator.Config
	var dataDir string
	var change bool
	return &Command{
		Name:  "simulate-device",
		Short: "Run a simulated Cisco IOS-XE switch to try Netrove without real devices",
		Usage: "[--hostname lab-sw01] [--ssh :2222] [--telnet :2323] [--username lab --password lab-password] | --change",
		Flags: func(fs *flag.FlagSet) {
			fs.StringVar(&c.Hostname, "hostname", "lab-sw01", "device hostname")
			fs.StringVar(&c.SSHAddr, "ssh", ":2222", "SSH listen address")
			fs.StringVar(&c.TelnetAddr, "telnet", ":2323", "Telnet listen address; empty disables Telnet")
			fs.StringVar(&c.Username, "username", "lab", "login username")
			fs.StringVar(&c.Password, "password", "lab-password", "login password")
			fs.StringVar(&c.EnablePassword, "enable-password", "", "require 'enable' with this password (default: log in privileged)")
			fs.DurationVar(&c.Delay, "delay", 0, "wait this long before each command's output, to watch a backup's progress live, e.g. 3s")
			fs.BoolVar(&change, "change", false, "edit the running simulator's configuration (next desk number, add or remove an NTP server) and exit")
			fs.StringVar(&dataDir, "data-dir", "", "keeps the simulator's host key and running-config.txt under simulator/HOSTNAME (env NETROVE_DATA_DIR, default \"/data\")")
		},
		Run: func(_ context.Context, env *Env, args []string) error {
			if len(args) > 0 {
				return usageErrorf("simulate-device takes no arguments, got %q", args)
			}
			if dataDir == "" {
				dataDir = envDefault(env, "NETROVE_DATA_DIR", "/data")
			}
			c.Dir = filepath.Join(dataDir, "simulator", c.Hostname)
			c.Log = env.Stdout
			if change {
				what, err := simulator.Change(c)
				if err != nil {
					return err
				}
				fmt.Fprintf(env.Stdout, "%s: %s\n", c.Hostname, what)
				return nil
			}
			return simulator.Run(c)
		},
	}
}
