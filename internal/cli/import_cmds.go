package cli

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// oxidizedModels maps Oxidized model names to Netrove templates.
var oxidizedModels = map[string]string{
	"ios": "cisco-ios", "iosxe": "cisco-ios", "nxos": "cisco-nxos", "iosxr": "cisco-iosxr",
	"asa": "cisco-asa", "junos": "junos", "eos": "arista-eos",
	"panos": "paloalto-panos", "fortios": "fortinet-fortios", "aoscx": "aruba-aoscx", "tmos": "f5-bigip",
	"gaiaos": "checkpoint-gaia", "os10": "dell-os10", "xos": "extreme-exos", "routeros": "mikrotik-routeros",
	"linuxgeneric": "linux",
}

// csvColumns are the columns import understands; only name and address
// are required.
var csvColumns = []string{"name", "address", "port", "template", "access_profile", "backup_group",
	"output_group", "group", "labels", "description", "enabled"}

type importRow struct {
	line int
	name string
	body map[string]any
}

func importCmd() *Command {
	return &Command{Name: "import", Short: "Import objects from other formats", Sub: []*Command{importDevicesCmd()}}
}

func importDevicesCmd() *Command {
	var cf clientFlags
	var format, template, accessProfile, backupGroup, outputGroup string
	var dryRun bool
	return &Command{
		Name:  "devices",
		Short: "Create or update devices from a CSV file or an Oxidized router.db",
		Usage: "FILE|- [--format csv|oxidized] [--dry-run] [--template T] [--access-profile AP] ...",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&format, "format", "csv", "csv (with a header row) or oxidized (router.db, name:model[:group])")
			fs.BoolVar(&dryRun, "dry-run", false, "check the file and show what would change, without changing anything")
			fs.StringVar(&template, "template", "", "template for rows that do not set one")
			fs.StringVar(&accessProfile, "access-profile", "", "access profile for rows that do not set one")
			fs.StringVar(&backupGroup, "backup-group", "", "backup group for rows that do not set one")
			fs.StringVar(&outputGroup, "output-group", "", "output group for rows that do not set one")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a file name or - for stdin"); err != nil {
				return err
			}
			in := env.Stdin
			if args[0] != "-" {
				f, err := os.Open(args[0])
				if err != nil {
					return err
				}
				defer func() { _ = f.Close() }()
				in = f
			}
			var rows []importRow
			var problems []string
			var err error
			switch format {
			case "csv":
				rows, problems, err = parseDeviceCSV(in)
			case "oxidized":
				rows, problems, err = parseRouterDB(in)
			default:
				return usageErrorf("--format must be csv or oxidized")
			}
			if err != nil {
				return err
			}
			defaults := map[string]string{"template": template, "accessProfile": accessProfile, "backupGroup": backupGroup, "outputGroup": outputGroup}
			for _, r := range rows {
				spec := r.body["spec"].(map[string]any)
				for k, v := range defaults {
					if _, set := spec[k]; !set && v != "" {
						spec[k] = v
					}
				}
			}
			for _, p := range problems {
				fmt.Fprintln(env.Stderr, p)
			}
			if len(problems) > 0 {
				return fmt.Errorf("%d rows have problems; nothing was imported. Fix them and run again", len(problems))
			}
			if dryRun {
				for _, r := range rows {
					fmt.Fprintf(env.Stdout, "line %d: device/%s (dry run)\n", r.line, r.name)
				}
				fmt.Fprintf(env.Stdout, "%d devices parsed; nothing was changed\n", len(rows))
				return nil
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			created, updated, failed := 0, 0, 0
			for _, row := range rows {
				status, err := apiDo(ctx, r, http.MethodPut, "/devices/"+url.PathEscape(row.name), row.body, nil)
				switch {
				case err != nil:
					failed++
					fmt.Fprintf(env.Stderr, "line %d: device/%s: %s\n", row.line, row.name, err)
				case status == http.StatusCreated:
					created++
					fmt.Fprintf(env.Stdout, "line %d: device/%s created\n", row.line, row.name)
				default:
					updated++
					fmt.Fprintf(env.Stdout, "line %d: device/%s updated\n", row.line, row.name)
				}
			}
			fmt.Fprintf(env.Stdout, "%d created, %d updated, %d failed\n", created, updated, failed)
			if failed > 0 {
				return fmt.Errorf("%d of %d devices were not imported", failed, len(rows))
			}
			return nil
		},
	}
}

func newDeviceBody(name string) map[string]any {
	return map[string]any{"kind": "Device", "metadata": map[string]any{"name": name}, "spec": map[string]any{}}
}

func parseDeviceCSV(in io.Reader) ([]importRow, []string, error) {
	cr := csv.NewReader(in)
	cr.TrimLeadingSpace = true
	cr.FieldsPerRecord = -1
	cr.Comment = '#'
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, errors.New("the file is empty; the first row must name the columns, e.g. name,address,template")
	}
	if err != nil {
		return nil, nil, err
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(h, "-", "_")))
		h = strings.TrimPrefix(h, "\ufeff")
		known := false
		for _, c := range csvColumns {
			if c == h {
				known = true
			}
		}
		if !known {
			return nil, nil, fmt.Errorf("unknown column %q; use %s", header[i], strings.Join(csvColumns, ", "))
		}
		col[h] = i
	}
	for _, req := range []string{"name", "address"} {
		if _, ok := col[req]; !ok {
			return nil, nil, fmt.Errorf("the header has no %q column", req)
		}
	}
	var rows []importRow
	var problems []string
	seen := map[string]int{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line, _ := cr.FieldPos(0)
		if err != nil {
			problems = append(problems, fmt.Sprintf("line %d: %v", line, err))
			continue
		}
		get := func(c string) string {
			if i, ok := col[c]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		name := get("name")
		if name == "" {
			problems = append(problems, fmt.Sprintf("line %d: name is empty", line))
			continue
		}
		if prev, dup := seen[name]; dup {
			problems = append(problems, fmt.Sprintf("line %d: device %s is also on line %d", line, name, prev))
			continue
		}
		seen[name] = line
		body := newDeviceBody(name)
		spec := body["spec"].(map[string]any)
		meta := body["metadata"].(map[string]any)
		spec["address"] = get("address")
		for c, key := range map[string]string{"template": "template", "access_profile": "accessProfile",
			"backup_group": "backupGroup", "output_group": "outputGroup", "group": "group"} {
			if v := get(c); v != "" {
				spec[key] = v
			}
		}
		if v := get("port"); v != "" {
			p, err := strconv.Atoi(v)
			if err != nil {
				problems = append(problems, fmt.Sprintf("line %d: port %q is not a number", line, v))
				continue
			}
			spec["port"] = p
		}
		if v := get("enabled"); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				problems = append(problems, fmt.Sprintf("line %d: enabled %q must be true or false", line, v))
				continue
			}
			spec["enabled"] = b
		}
		if v := get("description"); v != "" {
			meta["description"] = v
		}
		if v := get("labels"); v != "" {
			labels := map[string]string{}
			bad := false
			for _, kv := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '|' }) {
				k, val, ok := strings.Cut(strings.TrimSpace(kv), "=")
				if !ok || k == "" {
					problems = append(problems, fmt.Sprintf("line %d: label %q must look like key=value; separate labels with ';'", line, kv))
					bad = true
					break
				}
				labels[strings.TrimSpace(k)] = strings.TrimSpace(val)
			}
			if bad {
				continue
			}
			meta["labels"] = labels
		}
		rows = append(rows, importRow{line: line, name: name, body: body})
	}
	return rows, problems, nil
}

// parseRouterDB reads Oxidized's router.db: name:model[:group], where name
// is also the address. Names are lowercased to be valid Netrove names.
func parseRouterDB(in io.Reader) ([]importRow, []string, error) {
	b, err := io.ReadAll(in)
	if err != nil {
		return nil, nil, err
	}
	var rows []importRow
	var problems []string
	seen := map[string]int{}
	for i, raw := range strings.Split(string(b), "\n") {
		line := i + 1
		text := strings.TrimSpace(raw)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		parts := strings.Split(text, ":")
		if len(parts) < 2 {
			problems = append(problems, fmt.Sprintf("line %d: expected name:model[:group]", line))
			continue
		}
		host, model := strings.TrimSpace(parts[0]), strings.ToLower(strings.TrimSpace(parts[1]))
		tmpl, ok := oxidizedModels[model]
		if !ok {
			problems = append(problems, fmt.Sprintf("line %d: Oxidized model %q has no Netrove template yet; supported: ios, iosxe, nxos, iosxr, asa, junos, eos", line, model))
			continue
		}
		name := strings.ToLower(host)
		if prev, dup := seen[name]; dup {
			problems = append(problems, fmt.Sprintf("line %d: device %s is also on line %d", line, name, prev))
			continue
		}
		seen[name] = line
		body := newDeviceBody(name)
		spec := body["spec"].(map[string]any)
		spec["address"], spec["template"] = host, tmpl
		if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
			spec["group"] = strings.TrimSpace(parts[2])
		}
		rows = append(rows, importRow{line: line, name: name, body: body})
	}
	return rows, problems, nil
}
