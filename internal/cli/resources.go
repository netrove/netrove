package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"go.yaml.in/yaml/v3"
)

// column is one table column, read from a dotted JSON path.
type column struct {
	header, path string
	wide         bool
	time         bool   // an RFC 3339 time, shown in local time
	missing      string // shown when the value is absent
}

// resource describes an inventory resource for the generic commands.
type resource struct {
	plural, singular string
	aliases          []string
	kind             string // for apply; empty when read-only
	path             string // API path
	columns          []column
}

var resources = []resource{
	{plural: "devices", singular: "device", aliases: []string{"dev"}, kind: "Device", path: "/devices", columns: []column{
		{header: "NAME", path: "metadata.name"}, {header: "ADDRESS", path: "spec.address"}, {header: "TEMPLATE", path: "spec.template"},
		{header: "READY", path: "status.ready"}, {header: "ACCESS PROFILE", path: "spec.accessProfile", wide: true},
		{header: "BACKUP GROUP", path: "spec.backupGroup"}, {header: "OUTPUT GROUP", path: "spec.outputGroup", wide: true},
		{header: "GROUP", path: "spec.group", wide: true}, {header: "VERSION", path: "status.latestVersion"},
		{header: "LAST SUCCESS", path: "status.lastSuccessAt", time: true}, {header: "LAST FAILURE", path: "status.lastFailureClass"},
		{header: "NEXT RUN", path: "status.nextRunAt", time: true, wide: true},
		{header: "BREAKER OPEN UNTIL", path: "status.breakerOpenUntil", time: true, wide: true},
		{header: "PROBLEMS", path: "status.problems", wide: true},
	}},
	{plural: "access-profiles", singular: "access-profile", aliases: []string{"ap"}, kind: "AccessProfile", path: "/access-profiles", columns: []column{
		{header: "NAME", path: "metadata.name"}, {header: "OWNER", path: "metadata.owner", missing: "(shared)"},
		{header: "PROTOCOL", path: "spec.protocol"}, {header: "PORT", path: "spec.port"},
		{header: "TELNET PORT", path: "spec.telnetPort", wide: true},
		{header: "CREDENTIALS", path: "spec.credentials"}, {header: "NODE POOL", path: "spec.nodePool", wide: true},
		{header: "LEGACY ALGORITHMS", path: "spec.legacyAlgorithms", wide: true}, {header: "DEVICES", path: "status.devices"},
	}},
	{plural: "backup-groups", singular: "backup-group", aliases: []string{"bg"}, kind: "BackupGroup", path: "/backup-groups", columns: []column{
		{header: "NAME", path: "metadata.name"}, {header: "EVERY", path: "spec.schedule.every"}, {header: "DAILY AT", path: "spec.schedule.dailyAt"}, {header: "CRON", path: "spec.schedule.cron"},
		{header: "TIMEZONE", path: "spec.schedule.timezone"}, {header: "CONCURRENCY", path: "spec.concurrency", wide: true},
		{header: "PRIORITY", path: "spec.priority", wide: true}, {header: "PAUSED", path: "spec.paused"}, {header: "DEVICES", path: "status.devices"},
	}},
	{plural: "output-groups", singular: "output-group", aliases: []string{"og"}, kind: "OutputGroup", path: "/output-groups", columns: []column{
		{header: "NAME", path: "metadata.name"}, {header: "TARGETS", path: "spec.targets.name"}, {header: "DEVICES", path: "status.devices"},
	}},
	{plural: "scopes", singular: "scope", kind: "Scope", path: "/scopes", columns: []column{
		{header: "NAME", path: "metadata.name"}, {header: "DEVICE GROUPS", path: "spec.deviceGroups"}, {header: "LABELS", path: "spec.labels"},
		{header: "OUTPUT GROUPS", path: "spec.outputGroups"}, {header: "DEVICES", path: "status.devices"}, {header: "USERS", path: "status.users"},
	}},
	{plural: "credentials", singular: "credential", aliases: []string{"cred"}, kind: "Credential", path: "/credentials", columns: []column{
		{header: "NAME", path: "metadata.name"}, {header: "OWNER", path: "metadata.owner", missing: "(shared)"},
		{header: "USERNAME", path: "spec.username"}, {header: "PASSWORD", path: "status.hasPassword"},
		{header: "KEY", path: "status.hasPrivateKey"}, {header: "ENABLE", path: "status.hasEnablePassword"}, {header: "USED BY", path: "status.usedBy"},
	}},
	{plural: "templates", singular: "template", aliases: []string{"tpl"}, kind: "Template", path: "/templates", columns: []column{
		{header: "NAME", path: "name"}, {header: "VENDOR", path: "vendor"}, {header: "PLATFORMS", path: "platforms"},
		{header: "SOURCE", path: "source"}, {header: "DEVICES", path: "devices"}, {header: "DESCRIPTION", path: "description", wide: true},
	}},
}

func findResource(name string) (resource, bool) {
	for _, r := range resources {
		if name == r.plural || name == r.singular {
			return r, true
		}
		for _, a := range r.aliases {
			if name == a {
				return r, true
			}
		}
	}
	return resource{}, false
}

func resourceForKind(kind string) (resource, bool) {
	for _, r := range resources {
		if r.kind != "" && r.kind == kind {
			return r, true
		}
	}
	return resource{}, false
}

// apiDo sends a JSON request to the API and decodes a JSON response into out.
func apiDo(ctx context.Context, r resolved, method, path string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.server+"/api/v1"+path, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	resp, err := httpClient(r.insecure).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, apiError(resp.Status, nil, raw)
	}
	if out != nil && len(raw) > 0 {
		return resp.StatusCode, json.Unmarshal(raw, out)
	}
	return resp.StatusCode, nil
}

// lookup reads a dotted path from decoded JSON. Lists are joined with commas;
// a path through a list of objects collects the field from each.
func lookup(v any, path string) any {
	if path == "" {
		return v
	}
	key, rest, _ := strings.Cut(path, ".")
	switch t := v.(type) {
	case map[string]any:
		return lookup(t[key], rest)
	case []any:
		var out []any
		for _, item := range t {
			out = append(out, lookup(item, path))
		}
		return out
	}
	return nil
}

func cell(v any) string {
	switch t := v.(type) {
	case nil:
		return "-"
	case string:
		if t == "" {
			return "-"
		}
		return t
	case float64:
		return fmt.Sprintf("%g", t)
	case []any:
		var parts []string
		for _, x := range t {
			if s := cell(x); s != "-" {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return "-"
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(t)
	}
}

func printTable(w io.Writer, res resource, items []any, wide bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	var headers []string
	for _, c := range res.columns {
		if !c.wide || wide {
			headers = append(headers, c.header)
		}
	}
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, it := range items {
		var cells []string
		for _, c := range res.columns {
			if !c.wide || wide {
				v := lookup(it, c.path)
				switch {
				case c.time && v != nil:
					cells = append(cells, shortTime(v))
				case v == nil && c.missing != "":
					cells = append(cells, c.missing)
				default:
					cells = append(cells, cell(v))
				}
			}
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

func printObjects(env *Env, format string, res resource, v any, items []any) error {
	switch format {
	case "json", "yaml":
		return (&outputFlag{format: format}).print(env.Stdout, v, nil)
	case "wide":
		return printTable(env.Stdout, res, items, true)
	default:
		return printTable(env.Stdout, res, items, false)
	}
}

// genericGetCmd implements "get RESOURCE [NAME]" for inventory resources.
func genericGetCmd(res resource) *Command {
	var cf clientFlags
	var format string
	return &Command{
		Name:    res.plural,
		Aliases: append([]string{res.singular}, res.aliases...),
		Short:   "List " + strings.ReplaceAll(res.plural, "-", " ") + ", or show one",
		Usage:   "[NAME] [-o table|wide|json|yaml]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&format, "o", "table", "output format: table, wide, json or yaml")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if format != "table" && format != "wide" && format != "json" && format != "yaml" {
				return usageErrorf("unknown output format %q; use table, wide, json or yaml", format)
			}
			if len(args) > 1 {
				return usageErrorf("expected at most one name")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			if r.server == "" {
				_, err := newAPIClient(r)
				return err
			}
			if len(args) == 1 {
				var obj any
				if _, err := apiDo(ctx, r, http.MethodGet, res.path+"/"+url.PathEscape(args[0]), nil, &obj); err != nil {
					return err
				}
				// A template's YAML is most useful verbatim.
				if res.plural == "templates" && format == "yaml" {
					_, err := io.WriteString(env.Stdout, cell(lookup(obj, "yaml")))
					return err
				}
				return printObjects(env, format, res, obj, []any{obj})
			}
			var list map[string]any
			if _, err := apiDo(ctx, r, http.MethodGet, res.path, nil, &list); err != nil {
				return err
			}
			items, _ := list["items"].([]any)
			return printObjects(env, format, res, list, items)
		},
	}
}

func genericDeleteCmd(res resource) *Command {
	var cf clientFlags
	return &Command{
		Name:    res.singular,
		Aliases: append([]string{res.plural}, res.aliases...),
		Short:   "Delete a " + strings.ReplaceAll(res.singular, "-", " "),
		Usage:   "NAME",
		Flags:   cf.register,
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := exactArgs(args, 1, "a name"); err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			if _, err := apiDo(ctx, r, http.MethodDelete, res.path+"/"+url.PathEscape(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "%s %q deleted\n", res.singular, args[0])
			return nil
		},
	}
}

// applyCmd creates or replaces every object in YAML or JSON files.
func applyCmd() *Command {
	var cf clientFlags
	var files multiFlag
	var dryRun bool
	return &Command{
		Name:  "apply",
		Short: "Create or update objects from YAML files (use - for stdin)",
		Usage: "-f FILE|DIR|- [-f ...]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.Var(&files, "f", "file, directory of .yaml/.yml/.json files, or - for stdin (repeatable)")
			fs.BoolVar(&dryRun, "dry-run", false, "only parse and list the objects")
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if len(files) == 0 || len(args) > 0 {
				return usageErrorf("give one or more files with -f")
			}
			docs, err := readDocuments(env, files)
			if err != nil {
				return err
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			// Apply in dependency order so references resolve.
			order := map[string]int{"Credential": 0, "AccessProfile": 1, "BackupGroup": 2, "OutputGroup": 3, "Template": 4, "Scope": 5, "Device": 6}
			sort.SliceStable(docs, func(i, j int) bool { return order[docs[i].kind] < order[docs[j].kind] })
			failed := 0
			for _, d := range docs {
				res, _ := resourceForKind(d.kind)
				label := fmt.Sprintf("%s/%s", res.singular, d.name)
				if dryRun {
					fmt.Fprintf(env.Stdout, "%s (dry run)\n", label)
					continue
				}
				status, err := apiDo(ctx, r, http.MethodPut, res.path+"/"+url.PathEscape(d.name), d.body, nil)
				if err != nil {
					failed++
					fmt.Fprintf(env.Stderr, "%s (%s): %s\n", label, d.source, err)
					continue
				}
				verb := "configured"
				if status == http.StatusCreated {
					verb = "created"
				}
				fmt.Fprintf(env.Stdout, "%s %s\n", label, verb)
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d objects failed", failed, len(docs))
			}
			return nil
		},
	}
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

type document struct {
	kind, name, source string
	body               map[string]any
}

func readDocuments(env *Env, files []string) ([]document, error) {
	var docs []document
	for _, f := range files {
		var paths []string
		if f == "-" {
			paths = []string{"-"}
		} else if fi, err := os.Stat(f); err == nil && fi.IsDir() {
			entries, err := os.ReadDir(f)
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				ext := filepath.Ext(e.Name())
				if !e.IsDir() && (ext == ".yaml" || ext == ".yml" || ext == ".json") {
					paths = append(paths, filepath.Join(f, e.Name()))
				}
			}
		} else {
			paths = []string{f}
		}
		for _, p := range paths {
			var data []byte
			var err error
			if p == "-" {
				data, err = io.ReadAll(env.Stdin)
			} else {
				data, err = os.ReadFile(p) //nolint:gosec // reading the user's own files is the point
			}
			if err != nil {
				return nil, err
			}
			ds, err := parseDocuments(data, p)
			if err != nil {
				return nil, err
			}
			docs = append(docs, ds...)
		}
	}
	return docs, nil
}

func parseDocuments(data []byte, source string) ([]document, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []document
	for i := 1; ; i++ {
		var node yaml.Node
		if err := dec.Decode(&node); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", source, err)
		}
		var m map[string]any
		if err := node.Decode(&m); err != nil {
			return nil, fmt.Errorf("%s document %d: %w", source, i, err)
		}
		if m == nil {
			continue
		}
		where := fmt.Sprintf("%s:%d", source, node.Line)
		// Accept a List of items, as produced by `get -o yaml`.
		if items, ok := m["items"].([]any); ok && m["kind"] == nil {
			for _, it := range items {
				obj, _ := it.(map[string]any)
				d, err := toDocument(obj, where)
				if err != nil {
					return nil, err
				}
				out = append(out, d)
			}
			continue
		}
		d, err := toDocument(m, where)
		if err != nil {
			return nil, err
		}
		if d.kind == "Template" {
			// The API takes a template as its YAML document; send it as
			// written, comments included.
			b, err := yaml.Marshal(&node)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", where, err)
			}
			d.body = map[string]any{"yaml": string(b)}
		}
		out = append(out, d)
	}
}

func toDocument(m map[string]any, where string) (document, error) {
	kind, _ := m["kind"].(string)
	if _, ok := resourceForKind(kind); !ok {
		return document{}, fmt.Errorf("%s: kind %q is not one of Credential, AccessProfile, BackupGroup, OutputGroup, Template, Scope, Device", where, kind)
	}
	name, _ := lookup(m, "metadata.name").(string)
	if name == "" {
		return document{}, fmt.Errorf("%s: metadata.name is required", where)
	}
	delete(m, "status")
	if meta, ok := m["metadata"].(map[string]any); ok {
		// Exported objects carry server-managed fields; drop them so that a
		// re-apply does not trip over a stale version.
		for _, k := range []string{"createdAt", "updatedAt", "resourceVersion"} {
			delete(meta, k)
		}
	}
	return document{kind: kind, name: name, source: where, body: m}, nil
}
