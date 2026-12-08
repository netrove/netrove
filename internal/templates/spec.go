// Package templates defines device templates: declarative YAML files that
// say how to log in to a kind of device, which commands to run, and how to
// clean their output before it is stored. Supporting a new platform means
// writing one YAML file and recorded test sessions, without Go code.
package templates

import (
	"regexp"
	"time"

	"github.com/netrove/netrove/internal/failure"
)

// APIVersion is the apiVersion of template documents.
const APIVersion = "netrove.io/v1alpha1"

// Template sources.
const (
	SourceBuiltin = "builtin"
	SourceCustom  = "custom"
)

// Template is a parsed and validated template document.
type Template struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       Spec     `yaml:"spec" json:"spec"`

	// Source is where the template came from: SourceBuiltin or SourceCustom.
	Source string `yaml:"-" json:"-"`
	// Raw is the original YAML.
	Raw string `yaml:"-" json:"-"`
	// Version and UpdatedAt identify a stored revision of a custom
	// template; they are zero for built-in ones.
	Version   int64     `yaml:"-" json:"-"`
	UpdatedAt time.Time `yaml:"-" json:"-"`
	// Problem says why a stored custom template is invalid; empty when it
	// is valid.
	Problem string `yaml:"-" json:"-"`

	compiled *compiled
}

// Metadata names the template.
type Metadata struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

// Spec is the behavior of a template.
type Spec struct {
	Vendor    string   `yaml:"vendor" json:"vendor"`
	Platforms []string `yaml:"platforms,omitempty" json:"platforms,omitempty"`
	// Prompt matches the device's command prompt at the end of the output.
	Prompt string `yaml:"prompt" json:"prompt"`
	// Enable enters privileged mode when the prompt shows it is needed.
	Enable *Enable `yaml:"enable,omitempty" json:"enable,omitempty"`
	// Setup commands run first and their output is discarded, e.g. to turn
	// off paging.
	Setup []string `yaml:"setup,omitempty" json:"setup,omitempty"`
	// Commands produce the backup, in order.
	Commands []Command `yaml:"commands" json:"commands"`
	// Errors fail the run when any command output matches.
	Errors []ErrorRule `yaml:"errors,omitempty" json:"errors,omitempty"`
	// Exit is sent to close the session politely.
	Exit string `yaml:"exit,omitempty" json:"exit,omitempty"`
	// CommentPrefix starts each line of comment sections.
	CommentPrefix string `yaml:"commentPrefix,omitempty" json:"commentPrefix,omitempty"`
	// Checks guard against saving empty or truncated configurations.
	Checks Checks `yaml:"checks,omitempty" json:"checks,omitempty"`
}

// Enable describes how to enter privileged mode.
type Enable struct {
	// When is matched against the prompt; if it matches, Send is sent.
	When string `yaml:"when" json:"when"`
	Send string `yaml:"send" json:"send"`
	// Expect is the password prompt; the credential's enable password
	// is sent when it appears.
	Expect string `yaml:"expect,omitempty" json:"expect,omitempty"`
}

// Command is one backup command.
type Command struct {
	Run string `yaml:"run" json:"run"`
	// Comment writes the output as comment lines, for context such as
	// `show version` that should not be mistaken for configuration.
	Comment bool     `yaml:"comment,omitempty" json:"comment,omitempty"`
	Filters []Filter `yaml:"filters,omitempty" json:"filters,omitempty"`
}

// Filter is one cleaning step. Exactly one field is set.
type Filter struct {
	// DropLines removes lines matching any pattern, e.g. uptime counters
	// that would otherwise look like a change on every backup.
	DropLines []string `yaml:"dropLines,omitempty" json:"dropLines,omitempty"`
	// DropUntil removes lines before the first line that matches.
	DropUntil string `yaml:"dropUntil,omitempty" json:"dropUntil,omitempty"`
	// DropAfter removes lines after the first line that matches.
	DropAfter string `yaml:"dropAfter,omitempty" json:"dropAfter,omitempty"`
	// Replace rewrites matches of a pattern.
	Replace *Replace `yaml:"replace,omitempty" json:"replace,omitempty"`
	// MaskSecrets replaces passwords, keys and communities with <redacted>.
	MaskSecrets *MaskSecrets `yaml:"maskSecrets,omitempty" json:"maskSecrets,omitempty"`
}

// Replace rewrites text matching Pattern with With ($1 expands groups).
type Replace struct {
	Pattern string `yaml:"pattern" json:"pattern"`
	With    string `yaml:"with" json:"with"`
}

// MaskSecrets selects built-in secret patterns and adds custom ones. Each
// pattern must have a group named "secret"; only that group is replaced.
type MaskSecrets struct {
	Preset   string   `yaml:"preset,omitempty" json:"preset,omitempty"`
	Patterns []string `yaml:"patterns,omitempty" json:"patterns,omitempty"`
}

// ErrorRule fails a run when output matches.
type ErrorRule struct {
	Match string        `yaml:"match" json:"match"`
	Class failure.Class `yaml:"class" json:"class"`
}

// Checks validate the final configuration before it is saved.
type Checks struct {
	// MinBytes is the smallest plausible configuration.
	MinBytes int `yaml:"minBytes,omitempty" json:"minBytes,omitempty"`
	// MustMatch must match somewhere in the configuration, e.g. the final
	// "end" line, which proves the output was not cut short.
	MustMatch string `yaml:"mustMatch,omitempty" json:"mustMatch,omitempty"`
}

// compiled holds the template's regular expressions.
type compiled struct {
	prompt    *regexp.Regexp
	enable    *regexp.Regexp
	enablePW  *regexp.Regexp
	errors    []*regexp.Regexp
	mustMatch *regexp.Regexp
	filters   [][]compiledFilter // per command
}
