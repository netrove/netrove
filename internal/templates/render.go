package templates

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/netrove/netrove/internal/failure"
)

// Name returns the template's name.
func (t *Template) Name() string { return t.Metadata.Name }

// Prompt returns the compiled prompt pattern.
func (t *Template) Prompt() *regexp.Regexp { return t.compiled.prompt }

// EnableWhen returns the pattern that triggers enable mode, or nil.
func (t *Template) EnableWhen() *regexp.Regexp { return t.compiled.enable }

// EnablePasswordPrompt returns the enable password prompt pattern, or nil.
func (t *Template) EnablePasswordPrompt() *regexp.Regexp { return t.compiled.enablePW }

// CheckError returns the failure class of the first error rule that output
// matches, and the matching text.
func (t *Template) CheckError(output string) (failure.Class, string, bool) {
	for i, re := range t.compiled.errors {
		if m := re.FindString(output); m != "" {
			return t.Spec.Errors[i].Class, m, true
		}
	}
	return "", "", false
}

// Render cleans each command's output and joins them into the stored
// configuration. outputs[i] is the raw output of Spec.Commands[i], with the
// echoed command and trailing prompt already removed.
func (t *Template) Render(outputs []string) (string, error) {
	if len(outputs) != len(t.Spec.Commands) {
		return "", fmt.Errorf("template %s has %d commands but got %d outputs", t.Name(), len(t.Spec.Commands), len(outputs))
	}
	var b strings.Builder
	for i, out := range outputs {
		text := normalize(out)
		text = applyFilters(text, t.compiled.filters[i])
		text = strings.Trim(text, "\n")
		if text == "" {
			continue
		}
		if t.Spec.Commands[i].Comment {
			prefix := t.Spec.CommentPrefix
			if prefix == "" {
				prefix = "! "
			}
			lines := strings.Split(text, "\n")
			for j, l := range lines {
				lines[j] = strings.TrimRight(prefix+l, " ")
			}
			text = strings.Join(lines, "\n")
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(text)
		b.WriteString("\n")
	}
	return b.String(), nil
}

// normalize converts line endings, removes trailing whitespace and the
// backspace and carriage-return artifacts some devices emit when paging.
// ansiRE matches terminal escape sequences such as colors.
var ansiRE = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|[()][A-Za-z0-9]|[=>78])`)

func normalize(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			l = l[j+1:] // a bare CR overwrites the line on a terminal
		}
		for strings.Contains(l, "\b") {
			k := strings.IndexByte(l, '\b')
			if k == 0 {
				l = l[1:]
			} else {
				l = l[:k-1] + l[k+1:]
			}
		}
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}

// Validate applies the template's checks to a rendered configuration and
// explains why it looks incomplete.
func (t *Template) Validate(config string) error {
	if strings.TrimSpace(config) == "" {
		return fmt.Errorf("the configuration is empty")
	}
	if min := t.Spec.Checks.MinBytes; min > 0 && len(config) < min {
		return fmt.Errorf("the configuration is %d bytes, less than the %d bytes template %s expects", len(config), min, t.Name())
	}
	if re := t.compiled.mustMatch; re != nil && !re.MatchString(config) {
		return fmt.Errorf("the configuration does not contain %q, so it is probably truncated", t.Spec.Checks.MustMatch)
	}
	return nil
}
