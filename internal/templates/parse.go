package templates

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/validate"
)

var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// yamlLineErr matches yaml.v3 error lines such as
// "line 7: field promt not found in type templates.Spec".
var yamlLineErr = regexp.MustCompile(`^\s*line (\d+): (.*)$`)

// MaxSize is the largest template document accepted, in bytes.
const MaxSize = 64 << 10

// Parse decodes and validates a template. Errors are *validate.Errors
// carrying field paths and YAML line numbers.
func Parse(raw []byte, source string) (*Template, error) {
	t, err := Check(raw, source)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Check decodes and validates a template like Parse, but also returns the
// decoded template when only validation failed (for example a broken
// regular expression), so editors can show the document next to its
// problems. The template is nil when the document could not be decoded.
// A template returned together with an error cannot be rendered.
func Check(raw []byte, source string) (*Template, error) {
	if len(raw) > MaxSize {
		v := &validate.Errors{}
		v.Add("(document)", "is %d bytes; templates are limited to %d KiB", len(raw), MaxSize>>10)
		return nil, v
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, yamlError(err)
	}
	var t Template
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // a misspelled field is an error, not silently ignored
	if err := dec.Decode(&t); err != nil {
		if errors.Is(err, io.EOF) {
			v := &validate.Errors{}
			v.Add("(document)", "is empty; start with apiVersion: %s and kind: Template", APIVersion)
			return nil, v
		}
		return nil, yamlError(err)
	}
	t.Source, t.Raw = source, string(raw)
	if err := t.compile(); err != nil {
		var v *validate.Errors
		if errors.As(err, &v) {
			v.AddLines(&doc)
		}
		return &t, err
	}
	return &t, nil
}

// Valid reports whether the template passed validation and can be used.
func (t *Template) Valid() bool { return t.compiled != nil }

func yamlError(err error) error {
	v := &validate.Errors{}
	var te *yaml.TypeError
	if errors.As(err, &te) {
		for _, msg := range te.Errors {
			fe := validate.FieldError{Field: "(document)", Message: msg}
			if m := yamlLineErr.FindStringSubmatch(msg); m != nil {
				_, _ = fmt.Sscan(m[1], &fe.Line)
				fe.Message = m[2]
			}
			v.Fields = append(v.Fields, fe)
		}
		return v
	}
	fe := validate.FieldError{Field: "(document)", Message: strings.TrimPrefix(err.Error(), "yaml: ")}
	if m := yamlLineErr.FindStringSubmatch(fe.Message); m != nil {
		_, _ = fmt.Sscan(m[1], &fe.Line)
		fe.Message = m[2]
	}
	v.Fields = append(v.Fields, fe)
	return v
}

// compile validates the template and compiles its patterns.
func (t *Template) compile() error {
	v := &validate.Errors{}
	c := &compiled{}
	re := func(field, pattern string, required bool) *regexp.Regexp {
		if pattern == "" {
			if required {
				v.Add(field, "is required")
			}
			return nil
		}
		r, err := regexp.Compile(pattern)
		if err != nil {
			v.Add(field, "is not a valid regular expression: %s", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
			return nil
		}
		return r
	}

	if t.APIVersion != APIVersion {
		v.Add("apiVersion", "must be %q", APIVersion)
	}
	if t.Kind != "Template" {
		v.Add("kind", "must be \"Template\"")
	}
	if !nameRE.MatchString(t.Metadata.Name) {
		v.Add("metadata.name", "use 1 to 63 lowercase letters, digits and '-', starting and ending with a letter or digit")
	}
	s := &t.Spec
	if strings.TrimSpace(s.Vendor) == "" {
		v.Add("spec.vendor", "is required, e.g. Cisco")
	}
	c.prompt = re("spec.prompt", s.Prompt, true)
	if s.Enable != nil {
		c.enable = re("spec.enable.when", s.Enable.When, true)
		if strings.TrimSpace(s.Enable.Send) == "" {
			v.Add("spec.enable.send", "is required, e.g. enable")
		}
		c.enablePW = re("spec.enable.expect", s.Enable.Expect, false)
	}
	if len(s.Commands) == 0 {
		v.Add("spec.commands", "list at least one command that prints the configuration")
	}
	for i, cmd := range s.Commands {
		path := fmt.Sprintf("spec.commands[%d]", i)
		if strings.TrimSpace(cmd.Run) == "" {
			v.Add(path+".run", "is required")
		}
		var fs []compiledFilter
		for j, f := range cmd.Filters {
			fs = append(fs, compileFilter(v, fmt.Sprintf("%s.filters[%d]", path, j), f, re))
		}
		c.filters = append(c.filters, fs)
	}
	for i, e := range s.Errors {
		path := fmt.Sprintf("spec.errors[%d]", i)
		c.errors = append(c.errors, re(path+".match", e.Match, true))
		if !failure.Valid(e.Class) {
			v.Add(path+".class", "must be one of %s", classList())
		}
	}
	if s.Checks.MinBytes < 0 {
		v.Add("spec.checks.minBytes", "must not be negative")
	}
	c.mustMatch = re("spec.checks.mustMatch", s.Checks.MustMatch, false)
	if c.mustMatch != nil && !strings.HasPrefix(s.Checks.MustMatch, "(?m)") && strings.ContainsAny(s.Checks.MustMatch, "^$") {
		// Anchors almost always mean "a line", which needs multi-line mode.
		c.mustMatch = regexp.MustCompile("(?m)" + s.Checks.MustMatch)
	}
	if err := v.Err(); err != nil {
		return err
	}
	t.compiled = c
	return nil
}

func compileFilter(v *validate.Errors, path string, f Filter, re func(string, string, bool) *regexp.Regexp) compiledFilter {
	var cf compiledFilter
	set := 0
	if f.DropLines != nil {
		set++
		if len(f.DropLines) == 0 {
			v.Add(path+".dropLines", "list at least one pattern")
		}
		for k, p := range f.DropLines {
			if r := re(fmt.Sprintf("%s.dropLines[%d]", path, k), p, true); r != nil {
				cf.dropLines = append(cf.dropLines, r)
			}
		}
		if cf.dropLines == nil {
			cf.dropLines = []*regexp.Regexp{}
		}
	}
	if f.DropUntil != "" {
		set++
		cf.dropUntil = re(path+".dropUntil", f.DropUntil, true)
	}
	if f.DropAfter != "" {
		set++
		cf.dropAfter = re(path+".dropAfter", f.DropAfter, true)
	}
	if f.Replace != nil {
		set++
		cf.replace = re(path+".replace.pattern", f.Replace.Pattern, true)
		cf.with = f.Replace.With
	}
	if f.MaskSecrets != nil {
		set++
		var patterns []string
		if f.MaskSecrets.Preset != "" {
			preset, ok := secretPresets[f.MaskSecrets.Preset]
			if !ok {
				v.Add(path+".maskSecrets.preset", "unknown preset; use one of %s", presetList())
			}
			patterns = append(patterns, preset...)
		}
		if f.MaskSecrets.Preset == "" && len(f.MaskSecrets.Patterns) == 0 {
			v.Add(path+".maskSecrets", "set a preset or list patterns")
		}
		for k, p := range f.MaskSecrets.Patterns {
			field := fmt.Sprintf("%s.maskSecrets.patterns[%d]", path, k)
			r := re(field, p, true)
			if r != nil && r.SubexpIndex("secret") < 0 {
				v.Add(field, "needs a group named secret, e.g. 'community (?P<secret>\\S+)'")
				continue
			}
			patterns = append(patterns[:len(patterns):len(patterns)], p)
		}
		for _, p := range patterns {
			if r, err := regexp.Compile(p); err == nil && r.SubexpIndex("secret") >= 0 {
				cf.mask = append(cf.mask, r)
			}
		}
		if cf.mask == nil {
			cf.mask = []*regexp.Regexp{}
		}
	}
	if set != 1 {
		v.Add(path, "set exactly one of dropLines, dropUntil, dropAfter, replace or maskSecrets")
	}
	return cf
}

func classList() string {
	var s []string
	for _, c := range failure.All() {
		s = append(s, string(c))
	}
	return strings.Join(s, ", ")
}

func presetList() string {
	return strings.Join(MaskPresets(), ", ")
}

// MaskPresets returns the names of the built-in secret masking presets.
func MaskPresets() []string {
	out := make([]string, 0, len(secretPresets))
	for k := range secretPresets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
