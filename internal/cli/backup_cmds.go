package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// Commands for backups, runs and configuration history.

func shortTime(v any) string {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return cell(v)
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func durationMs(v any) string {
	f, ok := v.(float64)
	if !ok {
		return "-"
	}
	return (time.Duration(f) * time.Millisecond).Round(time.Millisecond * 10).String()
}

func runTerminal(state any) bool {
	switch state {
	case "succeeded", "failed", "skipped":
		return true
	}
	return false
}

func backupCmd() *Command {
	var cf clientFlags
	var force, wait, logs bool
	var timeout time.Duration
	return &Command{
		Name:  "backup",
		Short: "Back up devices now, ahead of their schedule",
		Usage: "DEVICE... [--wait] [--force]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.BoolVar(&wait, "wait", false, "wait for the backups to finish and exit non-zero if any failed")
			fs.BoolVar(&force, "force", false, "store the configuration even if it shrank so much that it looks truncated")
			fs.DurationVar(&timeout, "timeout", 10*time.Minute, "how long --wait waits")
			fs.BoolVar(&logs, "logs", false, "with --wait, print each run's log as it happens")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) == 0 {
				return usageErrorf("name at least one device")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			ids := map[string]string{}
			for _, dev := range args {
				var run map[string]any
				status, err := apiDo(ctx, r, http.MethodPost, "/devices/"+url.PathEscape(dev)+"/backup", map[string]any{"force": force}, &run)
				if err != nil {
					return fmt.Errorf("%s: %w", dev, err)
				}
				id := cell(run["id"])
				ids[dev] = id
				if status == http.StatusOK {
					fmt.Fprintf(env.Stdout, "%s: a backup is already %s (run %s)\n", dev, cell(run["state"]), id)
				} else {
					fmt.Fprintf(env.Stdout, "%s: backup queued (run %s)\n", dev, id)
				}
			}
			if !wait {
				return nil
			}
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			failed := 0
			for _, dev := range args {
				if logs {
					fmt.Fprintf(env.Stdout, "--- %s (run %s)\n", dev, ids[dev])
					if _, err := followLog(ctx, r, env.Stdout, ids[dev]); err != nil {
						return fmt.Errorf("%s: %w", dev, err)
					}
				}
				run, err := waitRun(ctx, r, ids[dev])
				if err != nil {
					return fmt.Errorf("%s: %w", dev, err)
				}
				line := fmt.Sprintf("%s: %s", dev, cell(run["state"]))
				if c, ok := run["failureClass"]; ok {
					line += " " + cell(c)
				}
				if m, ok := run["message"]; ok {
					line += ": " + cell(m)
				}
				fmt.Fprintln(env.Stdout, line)
				if run["state"] != "succeeded" {
					failed++
					if a, ok := run["advice"]; ok {
						fmt.Fprintf(env.Stdout, "  advice: %s\n", cell(a))
					}
				}
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d backups did not succeed; see 'netrove describe run ID'", failed, len(args))
			}
			return nil
		},
	}
}

// waitRun polls a run until it finishes, following retries.
func waitRun(ctx context.Context, r resolved, id string) (map[string]any, error) {
	for {
		var run map[string]any
		if _, err := apiDo(ctx, r, http.MethodGet, "/runs/"+url.PathEscape(id), nil, &run); err != nil {
			return nil, err
		}
		if runTerminal(run["state"]) {
			// A retry is a new run; follow it while it is pending.
			if run["state"] == "failed" {
				var next map[string]any
				q := "/runs?limit=1&device=" + url.QueryEscape(cell(run["device"]))
				if _, err := apiDo(ctx, r, http.MethodGet, q, nil, &next); err == nil {
					if items, _ := next["items"].([]any); len(items) == 1 {
						latest := items[0].(map[string]any)
						if latest["reason"] == "retry" && latest["id"] != id && !runTerminal(latest["state"]) {
							id = cell(latest["id"])
							continue
						}
					}
				}
			}
			return run, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("gave up waiting for run %s: %w", id, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func getRunsCmd() *Command {
	var cf clientFlags
	var out outputFlag
	var device, state, class string
	var limit int
	return &Command{
		Name:    "runs",
		Aliases: []string{"run"},
		Short:   "List backup runs, newest first",
		Usage:   "[--device NAME] [--state STATE] [--failure-class CLASS] [--limit N]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			out.register(fs)
			fs.StringVar(&device, "device", "", "only this device")
			fs.StringVar(&state, "state", "", "queued, running, succeeded, failed or skipped")
			fs.StringVar(&class, "failure-class", "", "e.g. AUTH_FAILED")
			fs.IntVar(&limit, "limit", 50, "how many runs to show")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := out.validate(); err != nil {
				return err
			}
			if len(args) > 0 {
				return usageErrorf("use 'netrove describe run ID' to show one run")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			for k, v := range map[string]string{"device": device, "state": state, "failureClass": class} {
				if v != "" {
					q.Set(k, v)
				}
			}
			var list map[string]any
			if _, err := apiDo(ctx, r, http.MethodGet, "/runs?"+q.Encode(), nil, &list); err != nil {
				return err
			}
			items, _ := list["items"].([]any)
			return out.print(env.Stdout, list, func(tw *tabwriter.Writer) {
				fmt.Fprintln(tw, "ID\tDEVICE\tSTATE\tREASON\tATTEMPT\tQUEUED\tDURATION\tRESULT")
				for _, it := range items {
					m := it.(map[string]any)
					result := cell(m["message"])
					if c, ok := m["failureClass"]; ok {
						result = cell(c) + ": " + result
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", cell(m["id"]), cell(m["device"]), cell(m["state"]),
						cell(m["reason"]), cell(m["attempt"]), shortTime(m["queuedAt"]), durationMs(m["durationMs"]), result)
				}
			})
		},
	}
}

func getVersionsCmd() *Command {
	var cf clientFlags
	var out outputFlag
	var limit int
	return &Command{
		Name:    "versions",
		Aliases: []string{"version", "history"},
		Short:   "List a device's configuration versions",
		Usage:   "DEVICE [--limit N]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			out.register(fs)
			fs.IntVar(&limit, "limit", 50, "how many versions to show")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := out.validate(); err != nil {
				return err
			}
			if err := exactArgs(args, 1, "a device name"); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			var list map[string]any
			path := fmt.Sprintf("/devices/%s/versions?limit=%d", url.PathEscape(args[0]), limit)
			if _, err := apiDo(ctx, r, http.MethodGet, path, nil, &list); err != nil {
				return err
			}
			items, _ := list["items"].([]any)
			return out.print(env.Stdout, list, func(tw *tabwriter.Writer) {
				fmt.Fprintln(tw, "VERSION\tCREATED\tLINES\tCHANGE\tSIZE\tRUN")
				for _, it := range items {
					m := it.(map[string]any)
					fmt.Fprintf(tw, "%s\t%s\t%s\t+%s -%s\t%s\t%s\n", cell(m["number"]), shortTime(m["createdAt"]), cell(m["lines"]),
						cell(m["linesAdded"]), cell(m["linesRemoved"]), cell(m["size"]), cell(m["runId"]))
				}
			})
		},
	}
}

func showConfigCmd() *Command {
	var cf clientFlags
	var version int64
	return &Command{
		Name:  "show-config",
		Short: "Print a device's stored configuration",
		Usage: "DEVICE [--version N]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.Int64Var(&version, "version", -1, "version number; negative counts back from the latest")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a device name"); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			var v map[string]any
			path := fmt.Sprintf("/devices/%s/versions/%d", url.PathEscape(args[0]), version)
			if _, err := apiDo(ctx, r, http.MethodGet, path, nil, &v); err != nil {
				return err
			}
			_, err = io.WriteString(env.Stdout, cell(v["config"]))
			return err
		},
	}
}

func diffCmd() *Command {
	var cf clientFlags
	return &Command{
		Name:  "diff",
		Short: "Show what changed between two versions of a device",
		Usage: "DEVICE [FROM [TO]]   (default: the previous version against the latest)",
		Flags: cf.register,
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(args) < 1 || len(args) > 3 {
				return usageErrorf("expected DEVICE [FROM [TO]]")
			}
			q := url.Values{}
			for i, name := range []string{"from", "to"} {
				if len(args) > i+1 {
					if _, err := strconv.ParseInt(args[i+1], 10, 64); err != nil {
						return usageErrorf("%s must be a version number, got %q", name, args[i+1])
					}
					q.Set(name, args[i+1])
				}
			}
			if len(args) == 2 {
				q.Set("to", "-1")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			var d map[string]any
			if _, err := apiDo(ctx, r, http.MethodGet, "/devices/"+url.PathEscape(args[0])+"/diff?"+q.Encode(), nil, &d); err != nil {
				return err
			}
			if cell(d["unified"]) == "-" {
				fmt.Fprintf(env.Stdout, "versions %s and %s are identical\n",
					cell(lookup(d, "from.number")), cell(lookup(d, "to.number")))
				return nil
			}
			_, err = io.WriteString(env.Stdout, d["unified"].(string))
			return err
		},
	}
}

func describeCmd() *Command {
	return &Command{Name: "describe", Short: "Show details of a resource", Sub: []*Command{describeRunCmd()}}
}

func describeRunCmd() *Command {
	var cf clientFlags
	return &Command{
		Name:  "run",
		Short: "Show a run's step-by-step trace, result and deliveries",
		Usage: "ID",
		Flags: cf.register,
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a run ID"); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			var m map[string]any
			if _, err := apiDo(ctx, r, http.MethodGet, "/runs/"+url.PathEscape(args[0]), nil, &m); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
			field := func(name string, v any) {
				if s := cell(v); s != "-" {
					fmt.Fprintf(tw, "%s:\t%s\n", name, s)
				}
			}
			field("Run", m["id"])
			field("Device", m["device"])
			field("State", m["state"])
			field("Reason", fmt.Sprintf("%s (attempt %s)", cell(m["reason"]), cell(m["attempt"])))
			field("Requested by", m["requestedBy"])
			field("Backup group", m["backupGroup"])
			field("Collector", m["collector"])
			field("Queued", shortTime(m["queuedAt"]))
			if _, ok := m["startedAt"]; ok {
				field("Started", shortTime(m["startedAt"]))
			}
			field("Duration", durationMs(m["durationMs"]))
			field("Current step", m["currentStep"])
			field("Credential", m["credentialUsed"])
			field("Failure class", m["failureClass"])
			field("Result", m["message"])
			field("Advice", m["advice"])
			field("Version", m["versionNumber"])
			if err := tw.Flush(); err != nil {
				return err
			}
			if steps, _ := m["steps"].([]any); len(steps) > 0 {
				fmt.Fprintln(env.Stdout, "\nSteps:")
				tw = tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
				for _, s := range steps {
					st := s.(map[string]any)
					mark := "ok"
					if st["ok"] != true {
						mark = "FAILED"
					}
					fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", mark, cell(st["name"]), durationMs(st["durationMs"]), strings.TrimSpace(cell(st["detail"])))
				}
				if err := tw.Flush(); err != nil {
					return err
				}
			}
			if ds, _ := m["deliveries"].([]any); len(ds) > 0 {
				fmt.Fprintln(env.Stdout, "\nDeliveries:")
				for _, d := range ds {
					dm := d.(map[string]any)
					line := fmt.Sprintf("  %s/%s: %s", cell(dm["outputGroup"]), cell(dm["target"]), cell(dm["state"]))
					if e, ok := dm["lastError"]; ok {
						line += " (" + cell(e) + ")"
					}
					fmt.Fprintln(env.Stdout, line)
				}
			}
			return nil
		},
	}
}

func devicePostCmd(name, short, action, done string) *Command {
	var cf clientFlags
	return &Command{
		Name:  name,
		Short: short,
		Usage: "DEVICE",
		Flags: cf.register,
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a device name"); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			if _, err := apiDo(ctx, r, http.MethodPost, "/devices/"+url.PathEscape(args[0])+"/"+action, nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "%s: %s\n", args[0], done)
			return nil
		},
	}
}

// printLog prints a run's log lines after seq and returns the last seq
// and the run's state.
func printLog(ctx context.Context, r resolved, w io.Writer, runID string, after int) (int, string, error) {
	var page map[string]any
	if _, err := apiDo(ctx, r, http.MethodGet, fmt.Sprintf("/runs/%s/log?after=%d", url.PathEscape(runID), after), nil, &page); err != nil {
		return after, "", err
	}
	items, _ := page["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		level := strings.ToUpper(cell(m["level"]))
		fmt.Fprintf(w, "%s %-5s %-10s %s\n", logTime(m["at"]), level, cell(m["source"]), cell(m["message"]))
		if f, ok := m["seq"].(float64); ok {
			after = int(f)
		}
	}
	return after, cell(page["state"]), nil
}

func logTime(v any) string {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return cell(v)
	}
	return t.Local().Format("2006-01-02 15:04:05.000")
}

// followLog prints a run's log until the run and its follow-up retries
// finish. Deliveries to outputs may add lines shortly after.
func followLog(ctx context.Context, r resolved, w io.Writer, runID string) (string, error) {
	after := 0
	for {
		var state string
		var err error
		after, state, err = printLog(ctx, r, w, runID, after)
		if err != nil {
			return "", err
		}
		if runTerminal(state) {
			// Pick up delivery lines written right after the run ended.
			time.Sleep(1500 * time.Millisecond)
			_, _, err = printLog(ctx, r, w, runID, after)
			return runID, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func logsCmd() *Command {
	var cf clientFlags
	var follow bool
	var device string
	return &Command{
		Name:  "logs",
		Short: "Show a backup run's log: connection, login, commands, version and git delivery",
		Usage: "RUN_ID | --device NAME [-f]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.BoolVar(&follow, "f", false, "follow a running backup until it finishes")
			fs.StringVar(&device, "device", "", "show the latest run of this device")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if (len(args) == 1) == (device != "") || len(args) > 1 {
				return usageErrorf("give a run ID or --device NAME")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			id := ""
			if len(args) == 1 {
				id = args[0]
			} else {
				var list map[string]any
				if _, err := apiDo(ctx, r, http.MethodGet, "/runs?limit=1&device="+url.QueryEscape(device), nil, &list); err != nil {
					return err
				}
				items, _ := list["items"].([]any)
				if len(items) == 0 {
					return fmt.Errorf("device %s has no backup runs yet", device)
				}
				id = cell(items[0].(map[string]any)["id"])
			}
			if follow {
				_, err := followLog(ctx, r, env.Stdout, id)
				return err
			}
			_, _, err = printLog(ctx, r, env.Stdout, id, 0)
			return err
		},
	}
}
