package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// postObject creates an object and prints its name.
func postObject(ctx context.Context, env *Env, cf *clientFlags, res resource, name string, spec map[string]any, labels map[string]string, description string) error {
	r, err := cf.resolve(env)
	if err != nil {
		return err
	}
	meta := map[string]any{"name": name}
	if len(labels) > 0 {
		meta["labels"] = labels
	}
	if description != "" {
		meta["description"] = description
	}
	var out map[string]any
	if _, err := apiDo(ctx, r, http.MethodPost, res.path, map[string]any{"kind": res.kind, "metadata": meta, "spec": spec}, &out); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "%s/%s created\n", res.singular, name)
	if problems, ok := lookup(out, "status.problems").([]any); ok && len(problems) > 0 {
		fmt.Fprintln(env.Stdout, "Not ready yet:")
		for _, p := range problems {
			fmt.Fprintf(env.Stdout, "  - %s\n", p)
		}
	}
	return nil
}

type labelFlag map[string]string

func (l labelFlag) String() string { return "" }
func (l labelFlag) Set(v string) error {
	k, val, ok := strings.Cut(v, "=")
	if !ok || k == "" {
		return fmt.Errorf("use key=value")
	}
	l[k] = val
	return nil
}

func mustRes(name string) resource {
	r, ok := findResource(name)
	if !ok {
		panic("unknown resource " + name)
	}
	return r
}

func createDeviceCmd() *Command {
	var cf clientFlags
	var address, template, accessProfile, backupGroup, outputGroup, group, description string
	var port int
	var disabled bool
	labels := labelFlag{}
	return &Command{
		Name:  "device",
		Short: "Add a device to back up",
		Usage: "NAME --address ADDR --template TEMPLATE [flags]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&address, "address", "", "hostname or IP address (required)")
			fs.StringVar(&template, "template", "", "template, e.g. cisco-ios (see 'netrove get templates')")
			fs.StringVar(&accessProfile, "access-profile", "", "access profile (default \"default\")")
			fs.StringVar(&backupGroup, "backup-group", "", "backup group (default \"daily\")")
			fs.StringVar(&outputGroup, "output-group", "", "output group (default \"default\")")
			fs.StringVar(&group, "group", "", "device group, used by scopes and by git layouts with groups")
			fs.IntVar(&port, "port", 0, "port, overriding the access profile's")
			fs.BoolVar(&disabled, "disabled", false, "add the device with backups disabled")
			fs.Var(labels, "label", "label key=value (repeatable)")
			fs.StringVar(&description, "description", "", "description")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a device name"); err != nil {
				return err
			}
			spec := map[string]any{"address": address, "template": template}
			for k, v := range map[string]string{"accessProfile": accessProfile, "backupGroup": backupGroup, "outputGroup": outputGroup, "group": group} {
				if v != "" {
					spec[k] = v
				}
			}
			if port != 0 {
				spec["port"] = port
			}
			if disabled {
				spec["enabled"] = false
			}
			return postObject(ctx, env, &cf, mustRes("devices"), args[0], spec, labels, description)
		},
	}
}

func readFileFlag(path string) (*string, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path) //nolint:gosec // the user's own file
	if err != nil {
		return nil, err
	}
	s := strings.TrimRight(string(b), "\r\n")
	if strings.Contains(s, "PRIVATE KEY") {
		s += "\n" // keys need their final newline
	}
	return &s, nil
}

func createCredentialCmd() *Command {
	var cf clientFlags
	var username, passwordFile, keyFile, passphraseFile, enableFile, description string
	var passwordStdin bool
	return &Command{
		Name:  "credential",
		Short: "Store device login details, encrypted",
		Usage: "NAME --username USER [--password-stdin | --password-file F] [--private-key-file F] [--enable-password-file F]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&username, "username", "", "login username")
			fs.BoolVar(&passwordStdin, "password-stdin", false, "read the password from stdin")
			fs.StringVar(&passwordFile, "password-file", "", "read the password from a file")
			fs.StringVar(&keyFile, "private-key-file", "", "SSH private key file")
			fs.StringVar(&passphraseFile, "private-key-passphrase-file", "", "file with the private key's passphrase")
			fs.StringVar(&enableFile, "enable-password-file", "", "file with the enable password")
			fs.StringVar(&description, "description", "", "description")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a credential name"); err != nil {
				return err
			}
			spec := map[string]any{"username": username}
			if passwordStdin {
				pw, err := readSecret(env, "Password", true)
				if err != nil {
					return err
				}
				spec["password"] = pw
			}
			for field, path := range map[string]string{"password": passwordFile, "privateKey": keyFile, "privateKeyPassphrase": passphraseFile, "enablePassword": enableFile} {
				v, err := readFileFlag(path)
				if err != nil {
					return err
				}
				if v != nil {
					spec[field] = *v
				}
			}
			if spec["password"] == nil && spec["privateKey"] == nil {
				return usageErrorf("give a password (--password-stdin or --password-file) or a key (--private-key-file)")
			}
			return postObject(ctx, env, &cf, mustRes("credentials"), args[0], spec, nil, description)
		},
	}
}

func createAccessProfileCmd() *Command {
	var cf clientFlags
	var credentials, nodePool, description, protocol string
	var port, telnetPort, connectTimeout, commandTimeout int
	var legacy bool
	return &Command{
		Name:  "access-profile",
		Short: "Define how to connect to a set of devices",
		Usage: "NAME --credentials CRED[,CRED...] [flags]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&credentials, "credentials", "", "credential names to try in order, comma-separated")
			fs.StringVar(&protocol, "protocol", "", "ssh, telnet, or ssh-then-telnet to use Telnet only where SSH is unavailable (default ssh); Telnet is unencrypted")
			fs.IntVar(&port, "port", 0, "SSH port, or the Telnet port with --protocol telnet (default 22, or 23 for telnet)")
			fs.IntVar(&telnetPort, "telnet-port", 0, "Telnet port for ssh-then-telnet (default 23)")
			fs.BoolVar(&legacy, "legacy-algorithms", false, "also offer old SSH algorithms for old devices")
			fs.IntVar(&connectTimeout, "connect-timeout", 0, "connect timeout in seconds (default 15)")
			fs.IntVar(&commandTimeout, "command-timeout", 0, "per-command timeout in seconds (default 120)")
			fs.StringVar(&nodePool, "node-pool", "", "collector node pool (default \"default\")")
			fs.StringVar(&description, "description", "", "description")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "an access profile name"); err != nil {
				return err
			}
			spec := map[string]any{"credentials": splitList(credentials), "legacyAlgorithms": legacy}
			if protocol != "" {
				spec["protocol"] = protocol
			}
			setIf(spec, "port", port)
			setIf(spec, "telnetPort", telnetPort)
			setIf(spec, "connectTimeoutSeconds", connectTimeout)
			setIf(spec, "commandTimeoutSeconds", commandTimeout)
			if nodePool != "" {
				spec["nodePool"] = nodePool
			}
			return postObject(ctx, env, &cf, mustRes("access-profiles"), args[0], spec, nil, description)
		},
	}
}

func createScopeCmd() *Command {
	var cf clientFlags
	var groups, labels, outputs, description string
	return &Command{
		Name:  "scope",
		Short: "Define a set of devices that restricted users may see (admin)",
		Usage: "NAME [--device-groups G1,G2] [--labels k=v,...] [--output-groups O1,O2]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&groups, "device-groups", "", "devices whose group is one of these, comma-separated")
			fs.StringVar(&labels, "labels", "", "devices with all of these labels, as key=value pairs, comma-separated")
			fs.StringVar(&outputs, "output-groups", "", "output groups the scope's devices may use, comma-separated (default any)")
			fs.StringVar(&description, "description", "", "description")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a scope name"); err != nil {
				return err
			}
			spec := map[string]any{}
			if groups != "" {
				spec["deviceGroups"] = splitList(groups)
			}
			if labels != "" {
				m := map[string]string{}
				for _, kv := range splitList(labels) {
					k, v, ok := strings.Cut(kv, "=")
					if !ok {
						return usageErrorf("--labels takes key=value pairs, got %q", kv)
					}
					m[k] = v
				}
				spec["labels"] = m
			}
			if outputs != "" {
				spec["outputGroups"] = splitList(outputs)
			}
			return postObject(ctx, env, &cf, mustRes("scopes"), args[0], spec, nil, description)
		},
	}
}

func createBackupGroupCmd() *Command {
	var cf clientFlags
	var every, dailyAt, cronExpr, timezone, description string
	var concurrency, priority int
	return &Command{
		Name:  "backup-group",
		Short: "Define when a set of devices is backed up",
		Usage: "NAME (--every 4h | --daily-at 02:00 | --cron '0 2,14 * * 1-5') [--timezone America/Chicago] [flags]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&every, "every", "", "interval such as 1h or 4h")
			fs.StringVar(&dailyAt, "daily-at", "", "daily time HH:MM")
			fs.StringVar(&cronExpr, "cron", "", "cron expression (minute hour day-of-month month day-of-week) or @daily")
			fs.StringVar(&timezone, "timezone", "", "IANA time zone (default UTC)")
			fs.IntVar(&concurrency, "concurrency", 0, "maximum backups at once (default 16)")
			fs.IntVar(&priority, "priority", 0, "higher runs first when collectors are busy")
			fs.StringVar(&description, "description", "", "description")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a backup group name"); err != nil {
				return err
			}
			sched := map[string]any{}
			for k, v := range map[string]string{"every": every, "dailyAt": dailyAt, "cron": cronExpr, "timezone": timezone} {
				if v != "" {
					sched[k] = v
				}
			}
			spec := map[string]any{"schedule": sched, "priority": priority}
			setIf(spec, "concurrency", concurrency)
			return postObject(ctx, env, &cf, mustRes("backup-groups"), args[0], spec, nil, description)
		},
	}
}

func createOutputGroupCmd() *Command {
	var cf clientFlags
	var repo, layout, remote, remoteBranch, remoteCredential, description string
	return &Command{
		Name:  "output-group",
		Short: "Define where new configuration versions go",
		Usage: "NAME --git REPOSITORY [--layout flat|single-repo-groups|repo-per-group] [--remote URL]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&repo, "git", "", "local git repository name (required)")
			fs.StringVar(&layout, "layout", "", "flat, single-repo-groups or repo-per-group (default flat)")
			fs.StringVar(&remote, "remote", "", "remote URL to push to")
			fs.StringVar(&remoteBranch, "remote-branch", "", "remote branch (default main)")
			fs.StringVar(&remoteCredential, "remote-credential", "", "credential for pushing")
			fs.StringVar(&description, "description", "", "description")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "an output group name"); err != nil {
				return err
			}
			if repo == "" {
				return usageErrorf("--git is required")
			}
			git := map[string]any{"repository": repo}
			for k, v := range map[string]string{"layout": layout, "remote": remote, "remoteBranch": remoteBranch, "remoteCredential": remoteCredential} {
				if v != "" {
					git[k] = v
				}
			}
			spec := map[string]any{"targets": []any{map[string]any{"name": "git", "git": git}}}
			return postObject(ctx, env, &cf, mustRes("output-groups"), args[0], spec, nil, description)
		},
	}
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func setIf(m map[string]any, key string, v int) {
	if v != 0 {
		m[key] = v
	}
}
