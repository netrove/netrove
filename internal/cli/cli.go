// Package cli implements the netrove command line: the server roles
// (controller, collector) and the kubectl-style client commands, all in one
// binary. Client commands only talk to the REST API through pkg/client.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/netrove/netrove/pkg/ext"
)

// Env is what a command can touch. Tests substitute their own.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	Ext    *ext.Registry
}

// Command is one node of the command tree.
type Command struct {
	Name    string
	Aliases []string
	Short   string // one line, shown in the parent's help
	Usage   string // arguments after the command path, e.g. "[flags] NAME"
	// Flags declares flags on fs; it runs before parsing.
	Flags func(fs *flag.FlagSet)
	// Run executes the command with the remaining positional arguments.
	Run func(ctx context.Context, env *Env, args []string) error
	Sub []*Command
}

// ErrUsage marks an error caused by wrong invocation; it exits with code 2.
var ErrUsage = errors.New("usage error")

func usageErrorf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, a...))
}

// Root returns the full command tree.
func Root() *Command {
	return &Command{
		Name:  "netrove",
		Short: "Network configuration backup and change tracking",
		Sub: []*Command{
			controllerCmd(),
			collectorCmd(),
			simulateDeviceCmd(),
			versionCmd(),
			healthcheckCmd(),
			adminCmd(),
			setupCmd(),
			loginCmd(),
			logoutCmd(),
			whoamiCmd(),
			getCmd(),
			createCmd(),
			setCmd(),
			deleteCmd(),
			applyCmd(),
			importCmd(),
			describeCmd(),
			backupCmd(),
			logsCmd(),
			showConfigCmd(),
			diffCmd(),
			devicePostCmd("reset-breaker", "Close a device's circuit breaker so scheduled backups resume", "reset-breaker", "circuit breaker reset"),
			devicePostCmd("forget-host-key", "Trust the SSH host key a device presents on its next backup", "forget-host-key", "host key forgotten; the next backup trusts the key it sees"),
		},
	}
}

// Main runs the command line and returns the process exit code.
func Main(ctx context.Context, env *Env, args []string) int {
	err := Root().execute(ctx, env, nil, args)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, ErrUsage):
		fmt.Fprintf(env.Stderr, "Error: %s\n", strings.TrimPrefix(err.Error(), ErrUsage.Error()+": "))
		return 2
	default:
		fmt.Fprintf(env.Stderr, "Error: %s\n", err)
		return 1
	}
}

func (c *Command) execute(ctx context.Context, env *Env, path []string, args []string) error {
	path = append(path, c.Name)
	if len(c.Sub) > 0 && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if args[0] == "help" {
			return c.help(env, path, args[1:])
		}
		if s := c.find(args[0]); s != nil {
			return s.execute(ctx, env, path, args[1:])
		}
		return usageErrorf("unknown command %q for %q; run '%s --help'", args[0], strings.Join(path, " "), strings.Join(path, " "))
	}

	fs := flag.NewFlagSet(strings.Join(path, " "), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if c.Flags != nil {
		c.Flags(fs)
	}
	// Flags may come before, between or after positional arguments, as in
	// "netrove create user alice --role admin". "--" ends flag parsing.
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				c.printHelp(env.Stdout, path, fs)
				return flag.ErrHelp
			}
			return usageErrorf("%s", err)
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		if args[0] == "--" {
			positional = append(positional, args[1:]...)
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	if c.Run == nil {
		c.printHelp(env.Stdout, path, fs)
		if len(positional) > 0 {
			return usageErrorf("unexpected arguments %q", positional)
		}
		return nil
	}
	return c.Run(ctx, env, positional)
}

func (c *Command) find(name string) *Command {
	for _, s := range c.Sub {
		if s.Name == name {
			return s
		}
		for _, a := range s.Aliases {
			if a == name {
				return s
			}
		}
	}
	return nil
}

func (c *Command) help(env *Env, path []string, args []string) error {
	cur := c
	for _, a := range args {
		next := cur.find(a)
		if next == nil {
			return usageErrorf("unknown help topic %q", strings.Join(args, " "))
		}
		cur = next
		path = append(path, a)
	}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	if cur.Flags != nil {
		cur.Flags(fs)
	}
	cur.printHelp(env.Stdout, path, fs)
	return nil
}

func (c *Command) printHelp(w io.Writer, path []string, fs *flag.FlagSet) {
	if c.Short != "" {
		fmt.Fprintf(w, "%s\n\n", c.Short)
	}
	fmt.Fprintf(w, "Usage:\n  %s", strings.Join(path, " "))
	switch {
	case c.Usage != "":
		fmt.Fprintf(w, " %s", c.Usage)
	case len(c.Sub) > 0:
		fmt.Fprint(w, " COMMAND")
	}
	fmt.Fprintln(w)
	if len(c.Sub) > 0 {
		fmt.Fprintln(w, "\nCommands:")
		tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		subs := append([]*Command(nil), c.Sub...)
		sort.Slice(subs, func(i, j int) bool { return subs[i].Name < subs[j].Name })
		for _, s := range subs {
			fmt.Fprintf(tw, "  %s\t%s\n", s.Name, s.Short)
		}
		_ = tw.Flush()
		fmt.Fprintf(w, "\nRun '%s COMMAND --help' for details on a command.\n", strings.Join(path, " "))
	}
	hasFlags := false
	fs.VisitAll(func(*flag.Flag) { hasFlags = true })
	if hasFlags {
		fmt.Fprintln(w, "\nFlags:")
		fs.SetOutput(w)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
}

// DefaultEnv returns an Env bound to the real process.
func DefaultEnv(reg *ext.Registry) *Env {
	return &Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv, Ext: reg}
}

// envDefault returns the environment variable's value, or def when unset.
func envDefault(env *Env, key, def string) string {
	if v := env.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(env *Env, key string) bool {
	switch strings.ToLower(env.Getenv(key)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
